package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnonymousIgnoresSessionCookie(t *testing.T) {
	a, err := New(context.Background(), Config{Mode: ModeAnonymous})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	r.AddCookie(&http.Cookie{Name: SessionCookie, Value: "AA"})
	if info := a.SessionInfo(r); info["authenticated"] != true || info["mode"] != ModeAnonymous {
		t.Fatalf("unexpected anonymous session: %v", info)
	}
	w := httptest.NewRecorder()
	r.Method = http.MethodPost
	a.Logout(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("logout status: %d", w.Code)
	}
}

func TestIdentityKeySeparatesGroupNames(t *testing.T) {
	a := &Identity{User: "alice", Groups: []string{"a", "b"}}
	b := &Identity{User: "alice", Groups: []string{"a,b"}}
	if a.Key() == b.Key() {
		t.Fatal("distinct group memberships must not share authorization caches")
	}
	b.Groups = []string{"b", "a"}
	if a.Key() != b.Key() {
		t.Fatal("group order must not change the identity key")
	}
}

func TestMapClaims(t *testing.T) {
	a := &Authenticator{cfg: Config{Mode: ModeRBAC, Mapping: Mapping{UsernameClaim: "email", GroupsClaim: "groups", GroupsPrefix: "oidc:"}}}
	id, err := a.mapClaims("sub-1", map[string]any{"email": "alice@example.com", "email_verified": true, "groups": []any{"devs", "system:masters", "devs"}})
	if err != nil {
		t.Fatal(err)
	}
	// A prefix keeps IdP groups out of the system: namespace.
	if id.User != "alice@example.com" || len(id.Groups) != 3 || id.Groups[0] != "system:authenticated" || id.Groups[1] != "oidc:devs" || id.Groups[2] != "oidc:system:masters" || id.ReadAll {
		t.Fatalf("unexpected identity %+v", id)
	}
	a.cfg.Mapping.GroupsPrefix = ""
	id, _ = a.mapClaims("sub-1", map[string]any{"email": "alice@example.com", "groups": []any{"devs", "system:masters"}})
	if len(id.Groups) != 2 || id.Groups[1] != "devs" {
		t.Fatalf("unprefixed system: groups must be dropped: %+v", id.Groups)
	}
	if _, err := a.mapClaims("s", map[string]any{"email": "a@b", "email_verified": false}); err == nil {
		t.Fatal("unverified email must be rejected")
	}
	a.cfg.Mapping = Mapping{UsernameClaim: "preferred_username"}
	if _, err := a.mapClaims("s", map[string]any{"preferred_username": "system:admin"}); err == nil {
		t.Fatal("system: usernames must be rejected")
	}
	a.cfg.Mode = ModeOIDC
	id, _ = a.mapClaims("s", map[string]any{})
	if !id.ReadAll || id.User != "oidc:s" {
		t.Fatalf("oidc mode reads everything: %+v", id)
	}
}

func TestLocalPath(t *testing.T) {
	for in, want := range map[string]string{"/dashboards/x?y=1": "/dashboards/x?y=1", "//evil": "/", "https://evil": "/", "/a\\b": "/", "": "/"} {
		if got := LocalPath(in); got != want {
			t.Errorf("LocalPath(%q) = %q", in, got)
		}
	}
}
