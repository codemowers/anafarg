"""Authorization Code + PKCE with encrypted, stateless browser sessions."""

import base64
import hashlib
import hmac
import json
import os
import secrets
import threading
import time
import urllib.parse
from http.cookies import CookieError, SimpleCookie

import requests
from authlib.common.errors import AuthlibBaseError
from authlib.integrations.requests_client import OAuth2Session
from authlib.oidc.core import CodeIDToken
from cryptography.fernet import Fernet, InvalidToken
from joserfc import jwk, jwt
from joserfc.errors import JoseError


SESSION_COOKIE = "__Host-anafarg-session"
FLOW_COOKIE = "__Host-anafarg-login"


class AuthFailure(Exception):
    pass


def local_return_path(value):
    if not value or len(value) > 1024 or not value.startswith("/") or value.startswith("//") or "\\" in value or any(ord(c) < 32 for c in value):
        return "/"
    return value


class OIDC:
    def __init__(self, issuer, client_id, client_secret, redirect_uri, scopes="openid profile email", session_key=None):
        for value in (issuer, redirect_uri):
            url = urllib.parse.urlsplit(value)
            if url.scheme != "https" or not url.netloc or url.username or url.password or url.fragment:
                raise ValueError("OIDC issuer and callback must be fixed HTTPS URLs")
        if not client_id or not client_secret:
            raise ValueError("OIDC client ID and client secret are required")
        self.issuer, self.client_id, self.client_secret = issuer, client_id, client_secret
        self.redirect_uri, self.scopes = redirect_uri, scopes.replace(",", " ")
        if "openid" not in self.scopes.split():
            raise ValueError("OIDC scopes must include openid")
        parsed = urllib.parse.urlsplit(redirect_uri)
        self.origin = f"{parsed.scheme}://{parsed.netloc}"
        secret = (session_key or client_secret).encode()
        self.session_cipher = Fernet(base64.urlsafe_b64encode(hashlib.sha256(b"anafarg-session-v1\0" + secret).digest()))
        self.flow_cipher = Fernet(base64.urlsafe_b64encode(hashlib.sha256(b"anafarg-flow-v1\0" + secret).digest()))
        self.lock = threading.Lock()
        self.documents = {}

    @classmethod
    def from_environment(cls):
        issuer = os.environ.get("OIDC_ISSUER_URL") or os.environ.get("OIDC_IDP_URI", "")
        redirect = os.environ.get("OIDC_REDIRECT_URI") or os.environ.get("OIDC_REDIRECT_URIS", "").split(",")[0]
        if not redirect and os.environ.get("OIDC_CLIENT_URI"):
            redirect = os.environ["OIDC_CLIENT_URI"].rstrip("/") + "/auth/callback"
        return cls(issuer, os.environ.get("OIDC_CLIENT_ID", ""), os.environ.get("OIDC_CLIENT_SECRET", ""), redirect,
                   os.environ.get("OIDC_AVAILABLE_SCOPES", "openid profile email"), os.environ.get("SESSION_KEY"))

    def document(self, url, refresh=False):
        if urllib.parse.urlsplit(url).scheme != "https":
            raise AuthFailure("OIDC endpoints must use HTTPS")
        with self.lock:
            cached = self.documents.get(url)
        if cached and not refresh and time.time() - cached[0] < 3600:
            return cached[1]
        try:
            response = requests.get(url, timeout=15, allow_redirects=False)
            response.raise_for_status()
            if response.is_redirect:
                raise AuthFailure("OIDC endpoint unexpectedly redirected")
            data = response.json()
        except (requests.RequestException, ValueError) as exc:
            raise AuthFailure("OIDC provider is unavailable or returned an invalid document") from exc
        with self.lock:
            self.documents[url] = (time.time(), data)
        return data

    def metadata(self):
        data = self.document(self.issuer.rstrip("/") + "/.well-known/openid-configuration")
        if data.get("issuer") != self.issuer:
            raise AuthFailure("OIDC discovery issuer does not match the configured issuer")
        for key in ("authorization_endpoint", "token_endpoint", "jwks_uri"):
            if urllib.parse.urlsplit(data.get(key, "")).scheme != "https":
                raise AuthFailure("OIDC discovery contains an invalid endpoint")
        return data

    @staticmethod
    def cookie(name, value, max_age):
        cookie = SimpleCookie()
        cookie[name] = value
        cookie[name]["path"] = "/"
        cookie[name]["secure"] = True
        cookie[name]["httponly"] = True
        cookie[name]["samesite"] = "Lax"
        cookie[name]["max-age"] = str(max_age)
        return cookie[name].OutputString()

    @staticmethod
    def read_cookie(header, name):
        cookie = SimpleCookie()
        try:
            cookie.load(header or "")
        except CookieError:
            return ""
        return cookie[name].value if name in cookie else ""

    def session(self, cookie_header):
        value = self.read_cookie(cookie_header, SESSION_COOKIE)
        if not value:
            return None
        try:
            data = json.loads(self.session_cipher.decrypt(value.encode(), ttl=3600))
        except (InvalidToken, ValueError, UnicodeError):
            return None
        if data.get("iss") != self.issuer or not data.get("sub") or not isinstance(data.get("exp"), (int, float)) or data["exp"] <= time.time():
            return None
        return data

    def begin(self, return_to="/"):
        metadata = self.metadata()
        state, nonce, verifier = (secrets.token_urlsafe(32) for _ in range(3))
        with OAuth2Session(self.client_id, self.client_secret, scope=self.scopes, redirect_uri=self.redirect_uri,
                           state=state, code_challenge_method="S256", token_endpoint_auth_method="client_secret_basic") as client:
            url, _ = client.create_authorization_url(metadata["authorization_endpoint"], state=state, nonce=nonce, code_verifier=verifier)
        flow = {"state": state, "nonce": nonce, "verifier": verifier, "return_to": local_return_path(return_to)}
        encrypted = self.flow_cipher.encrypt(json.dumps(flow).encode()).decode()
        return url, self.cookie(FLOW_COOKIE, encrypted, 300)

    def validate_id_token(self, token, nonce, access_token=None):
        metadata = self.metadata()
        key_set = jwk.KeySet.import_key_set(self.document(metadata["jwks_uri"]))
        try:
            decoded = jwt.decode(token, key_set, algorithms=["RS256", "PS256", "ES256"])
        except JoseError:
            key_set = jwk.KeySet.import_key_set(self.document(metadata["jwks_uri"], refresh=True))
            try:
                decoded = jwt.decode(token, key_set, algorithms=["RS256", "PS256", "ES256"])
            except JoseError as exc:
                raise AuthFailure("OIDC ID token signature could not be verified") from exc
        options = {"iss": {"essential": True, "value": self.issuer}, "sub": {"essential": True},
                   "aud": {"essential": True, "value": self.client_id}, "exp": {"essential": True}, "iat": {"essential": True}}
        claims = CodeIDToken(decoded.claims, decoded.header, options=options,
                             params={"client_id": self.client_id, "nonce": nonce, "access_token": access_token})
        try:
            claims.validate(leeway=30)
        except (AuthlibBaseError, JoseError, ValueError, TypeError) as exc:
            raise AuthFailure("OIDC ID token claims are invalid") from exc
        return claims

    def complete(self, params, cookie_header):
        value = self.read_cookie(cookie_header, FLOW_COOKIE)
        try:
            flow = json.loads(self.flow_cipher.decrypt(value.encode(), ttl=300))
        except (InvalidToken, ValueError, UnicodeError) as exc:
            raise AuthFailure("Login expired; please start again") from exc
        if not params.get("state") or not hmac.compare_digest(params["state"], flow["state"]):
            raise AuthFailure("Login state did not match this browser")
        if params.get("error") or not params.get("code"):
            raise AuthFailure("The identity provider did not authorize this login")
        metadata = self.metadata()
        try:
            with OAuth2Session(self.client_id, self.client_secret, scope=self.scopes, redirect_uri=self.redirect_uri,
                               state=flow["state"], code_challenge_method="S256", token_endpoint_auth_method="client_secret_basic") as client:
                token = client.fetch_token(metadata["token_endpoint"], grant_type="authorization_code", code=params["code"],
                                           code_verifier=flow["verifier"], timeout=15)
        except (AuthlibBaseError, requests.RequestException) as exc:
            raise AuthFailure("OIDC code exchange failed") from exc
        if not token.get("id_token"):
            raise AuthFailure("OIDC provider returned no ID token")
        claims = self.validate_id_token(token["id_token"], flow["nonce"], token.get("access_token"))
        now = int(time.time())
        expiry = min(now + 3600, int(claims["exp"]))
        if expiry <= now:
            raise AuthFailure("OIDC login has already expired")
        session = {"iss": self.issuer, "sub": claims["sub"], "name": str(claims.get("name") or claims.get("email") or claims["sub"])[:200],
                   "exp": expiry, "csrf": secrets.token_urlsafe(24)}
        encrypted = self.session_cipher.encrypt(json.dumps(session).encode()).decode()
        return local_return_path(flow["return_to"]), self.cookie(SESSION_COOKIE, encrypted, expiry - now)

    def logout_allowed(self, session, csrf, origin):
        return bool(session and origin == self.origin and csrf and hmac.compare_digest(session["csrf"], csrf))
