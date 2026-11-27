// Package auth identifies callers. Modes mirror Driftmower:
//
//   - rbac: verified OIDC identities are mapped to Kubernetes users and
//     groups exactly as kube-apiserver maps them, and every read is
//     authorized with SubjectAccessReview.
//   - oidc: any verified OIDC identity may read everything.
//   - anonymous: everyone may read everything; no identity provider.
//
// Browsers use a backend-for-frontend session (Authorization Code + PKCE,
// tokens never leave the backend, encrypted HttpOnly cookie). Embedders such
// as Driftmower send a bearer access token issued for Anafarg's audience.
// A failed verification is an error, never a fallback to anonymous.
package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	ModeRBAC      = "rbac"
	ModeOIDC      = "oidc"
	ModeAnonymous = "anonymous"

	SessionCookie = "__Host-anafarg-session"
	FlowCookie    = "__Host-anafarg-login"
)

// Identity is a verified caller.
type Identity struct {
	// Kubernetes username and groups (rbac mode).
	User   string   `json:"user,omitempty"`
	Groups []string `json:"groups,omitempty"`
	// Display name.
	Name string `json:"name,omitempty"`
	// ReadAll skips authorization (oidc and anonymous modes).
	ReadAll   bool `json:"readAll,omitempty"`
	Anonymous bool `json:"anonymous,omitempty"`
}

// Key identifies the subject for caches.
func (i *Identity) Key() string {
	if i == nil {
		return ""
	}
	g := slices.Clone(i.Groups)
	slices.Sort(g)
	for n := range g {
		g[n] = strconv.Quote(g[n])
	}
	return strconv.Quote(i.User) + "\x00" + strings.Join(g, ",") + "\x00" + strconv.FormatBool(i.ReadAll)
}

// ErrUnauthenticated means no credentials were presented.
var ErrUnauthenticated = errors.New("sign-in required")

// Mapping reproduces kube-apiserver's OIDC claim mapping.
type Mapping struct {
	UsernameClaim  string
	UsernamePrefix string
	GroupsClaim    string
	GroupsPrefix   string
}

// Config configures OIDC.
type Config struct {
	Mode         string
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	Scopes       []string
	// Audience accepted on bearer tokens; normally the public origin.
	Audience         string
	AllowedClientIDs []string
	SessionSecret    string
	Mapping          Mapping
}

type Authenticator struct {
	cfg      Config
	provider *oidc.Provider
	idTokens *oidc.IDTokenVerifier
	access   *oidc.IDTokenVerifier
	oauth    *oauth2.Config
	session  cipher.AEAD
	flow     cipher.AEAD
	origin   string
}

// New validates configuration and discovers the provider. OIDC modes fail
// when settings are missing; they never fall back to anonymous.
func New(ctx context.Context, cfg Config) (*Authenticator, error) {
	a := &Authenticator{cfg: cfg}
	switch cfg.Mode {
	case ModeAnonymous:
		return a, nil
	case ModeRBAC, ModeOIDC:
	default:
		return nil, fmt.Errorf("AUTH_MODE must be rbac, oidc or anonymous")
	}
	if cfg.Issuer == "" || cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.RedirectURI == "" {
		return nil, fmt.Errorf("%s mode requires OIDC_IDP_URI, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET and OIDC_CLIENT_URI", cfg.Mode)
	}
	ru, err := url.Parse(cfg.RedirectURI)
	if err != nil || ru.Scheme != "https" || ru.Host == "" {
		return nil, fmt.Errorf("OIDC redirect URI must be an https URL")
	}
	a.origin = ru.Scheme + "://" + ru.Host
	if !slices.Contains(cfg.Scopes, oidc.ScopeOpenID) {
		cfg.Scopes = append([]string{oidc.ScopeOpenID}, cfg.Scopes...)
		a.cfg.Scopes = cfg.Scopes
	}
	a.provider, err = oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discover OIDC provider: %w", err)
	}
	a.idTokens = a.provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	audience := cfg.Audience
	if audience == "" {
		audience = a.origin
	}
	a.access = a.provider.Verifier(&oidc.Config{ClientID: audience})
	a.oauth = &oauth2.Config{
		ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: cfg.RedirectURI,
		Endpoint: a.provider.Endpoint(), Scopes: cfg.Scopes,
	}
	secret := cfg.SessionSecret
	if secret == "" {
		secret = cfg.ClientSecret
	}
	if a.session, err = aead("anafarg-session-v1", secret); err != nil {
		return nil, err
	}
	if a.flow, err = aead("anafarg-flow-v1", secret); err != nil {
		return nil, err
	}
	return a, nil
}

func aead(purpose, secret string) (cipher.AEAD, error) {
	key := sha256.Sum256([]byte(purpose + "\x00" + secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func seal(c cipher.AEAD, v any) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, c.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(c.Seal(nonce, nonce, plain, nil)), nil
}

func open(c cipher.AEAD, s string, into any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) < c.NonceSize() {
		return errors.New("invalid cookie")
	}
	plain, err := c.Open(nil, b[:c.NonceSize()], b[c.NonceSize():], nil)
	if err != nil {
		return errors.New("invalid cookie")
	}
	return json.Unmarshal(plain, into)
}

func (a *Authenticator) Mode() string { return a.cfg.Mode }

type session struct {
	Issuer  string   `json:"iss"`
	Subject string   `json:"sub"`
	User    string   `json:"user,omitempty"`
	Groups  []string `json:"groups,omitempty"`
	Name    string   `json:"name"`
	Expiry  int64    `json:"exp"`
	CSRF    string   `json:"csrf"`
}

type flowState struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	Return   string `json:"return"`
	Expiry   int64  `json:"exp"`
}

// Identify returns the caller, ErrUnauthenticated when no credentials were
// presented, or a verification error.
func (a *Authenticator) Identify(r *http.Request) (*Identity, error) {
	if a.cfg.Mode == ModeAnonymous {
		return &Identity{User: "system:anonymous", Groups: []string{"system:unauthenticated"}, Name: "anonymous", ReadAll: true, Anonymous: true}, nil
	}
	if h := r.Header.Get("Authorization"); h != "" {
		token, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || token == "" {
			return nil, errors.New("malformed Authorization header")
		}
		return a.verifyAccessToken(r.Context(), token)
	}
	s, err := a.readSession(r)
	if err != nil {
		return nil, ErrUnauthenticated
	}
	id := &Identity{User: s.User, Groups: s.Groups, Name: s.Name}
	if a.cfg.Mode == ModeOIDC {
		id.ReadAll = true
		id.User = "oidc:" + s.Subject
	}
	return id, nil
}

func (a *Authenticator) readSession(r *http.Request) (*session, error) {
	if a.session == nil {
		return nil, ErrUnauthenticated
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return nil, err
	}
	var s session
	if err := open(a.session, c.Value, &s); err != nil {
		return nil, err
	}
	if s.Issuer != a.cfg.Issuer || s.Subject == "" || time.Now().Unix() >= s.Expiry {
		return nil, errors.New("expired session")
	}
	return &s, nil
}

func (a *Authenticator) verifyAccessToken(ctx context.Context, raw string) (*Identity, error) {
	tok, err := a.access.Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("invalid bearer token: %w", err)
	}
	var claims map[string]any
	if err := tok.Claims(&claims); err != nil {
		return nil, fmt.Errorf("invalid bearer token claims: %w", err)
	}
	client, _ := claims["azp"].(string)
	if client == "" {
		client, _ = claims["client_id"].(string)
	}
	if len(a.cfg.AllowedClientIDs) > 0 && !slices.Contains(a.cfg.AllowedClientIDs, client) {
		return nil, errors.New("bearer token was issued to a client Anafarg does not accept")
	}
	return a.mapClaims(tok.Subject, claims)
}

func (a *Authenticator) mapClaims(subject string, claims map[string]any) (*Identity, error) {
	name, _ := claims["name"].(string)
	if name == "" {
		name, _ = claims["email"].(string)
	}
	if name == "" {
		name = subject
	}
	if a.cfg.Mode == ModeOIDC {
		return &Identity{User: "oidc:" + subject, Name: name, ReadAll: true}, nil
	}
	m := a.cfg.Mapping
	username := claimString(claims[m.UsernameClaim])
	if m.UsernameClaim == "sub" {
		username = subject
	}
	if username == "" {
		return nil, fmt.Errorf("token carries no %q claim for the Kubernetes username", m.UsernameClaim)
	}
	if m.UsernameClaim == "email" {
		if v, ok := claims["email_verified"].(bool); ok && !v {
			return nil, errors.New("email is not verified")
		}
	}
	user := m.UsernamePrefix + username
	if strings.HasPrefix(user, "system:") {
		return nil, errors.New("OIDC identities cannot map to system: users")
	}
	groups := []string{"system:authenticated"}
	if items, ok := claims[m.GroupsClaim].([]any); ok {
		for _, it := range items {
			g, ok := it.(string)
			if !ok {
				continue
			}
			g = m.GroupsPrefix + g
			if strings.HasPrefix(g, "system:") || slices.Contains(groups, g) {
				continue
			}
			groups = append(groups, g)
		}
	}
	return &Identity{User: user, Groups: groups, Name: name}, nil
}

func claimString(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// LocalPath accepts only same-origin absolute paths.
func LocalPath(p string) string {
	if p == "" || len(p) > 1024 || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n\t") {
		return "/"
	}
	return p
}

func cookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge}
}

// Login starts Authorization Code with PKCE.
func (a *Authenticator) Login(w http.ResponseWriter, r *http.Request) {
	a.startLogin(w, r, r.URL.Query().Get("return"))
}

func (a *Authenticator) startLogin(w http.ResponseWriter, r *http.Request, returnPath string) {
	if a.oauth == nil {
		http.NotFound(w, r)
		return
	}
	f := flowState{State: randomString(), Nonce: randomString(), Verifier: oauth2.GenerateVerifier(),
		Return: LocalPath(returnPath), Expiry: time.Now().Add(5 * time.Minute).Unix()}
	sealed, err := seal(a.flow, f)
	if err != nil {
		http.Error(w, "login unavailable", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, cookie(FlowCookie, sealed, 300))
	u := a.oauth.AuthCodeURL(f.State, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u, http.StatusFound)
}

// Callback completes the login and sets the session cookie.
func (a *Authenticator) Callback(w http.ResponseWriter, r *http.Request) {
	fail := func(msg string) {
		w.Header().Set("Cache-Control", "no-store")
		http.SetCookie(w, cookie(FlowCookie, "", -1))
		http.Error(w, msg, http.StatusBadRequest)
	}
	if a.oauth == nil {
		http.NotFound(w, r)
		return
	}
	c, err := r.Cookie(FlowCookie)
	var f flowState
	if err != nil || open(a.flow, c.Value, &f) != nil {
		a.startLogin(w, r, "/")
		return
	}
	if time.Now().Unix() > f.Expiry {
		a.startLogin(w, r, f.Return)
		return
	}
	q := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(f.State)) != 1 {
		a.startLogin(w, r, f.Return)
		return
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		fail("The identity provider did not authorize this login.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	tok, err := a.oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		fail("OIDC code exchange failed.")
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		fail("The identity provider returned no ID token.")
		return
	}
	idt, err := a.idTokens.Verify(ctx, raw)
	if err != nil || subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(f.Nonce)) != 1 {
		fail("The ID token could not be verified.")
		return
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		fail("The ID token claims are invalid.")
		return
	}
	id, err := a.mapClaims(idt.Subject, claims)
	if err != nil {
		fail("Your identity cannot be mapped to Kubernetes: " + err.Error())
		return
	}
	expiry := time.Now().Add(8 * time.Hour)
	if idt.Expiry.After(time.Now()) && idt.Expiry.Before(expiry) && a.cfg.Mode == ModeRBAC {
		// Group membership is only as fresh as the token it came from.
		expiry = idt.Expiry
	}
	s := session{Issuer: a.cfg.Issuer, Subject: idt.Subject, User: id.User, Groups: id.Groups, Name: id.Name, Expiry: expiry.Unix(), CSRF: randomString()}
	if len(s.Groups) > 200 {
		s.Groups = s.Groups[:200]
	}
	sealed, err := seal(a.session, s)
	if err != nil {
		fail("Session could not be created.")
		return
	}
	http.SetCookie(w, cookie(FlowCookie, "", -1))
	http.SetCookie(w, cookie(SessionCookie, sealed, int(time.Until(expiry).Seconds())))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, LocalPath(f.Return), http.StatusFound)
}

// Logout clears the session; it requires the session's CSRF token and a
// same-origin request.
func (a *Authenticator) Logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s, err := a.readSession(r)
	if err == nil && (r.Header.Get("Origin") != a.origin || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.CSRF)) != 1) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	http.SetCookie(w, cookie(SessionCookie, "", -1))
	w.WriteHeader(http.StatusNoContent)
}

// SessionInfo describes the caller for the UI.
func (a *Authenticator) SessionInfo(r *http.Request) map[string]any {
	out := map[string]any{"mode": a.cfg.Mode}
	id, err := a.Identify(r)
	out["authenticated"] = err == nil
	if err == nil {
		out["name"] = id.Name
		out["user"] = id.User
	}
	if s, err := a.readSession(r); err == nil {
		out["csrf"] = s.CSRF
	}
	return out
}
