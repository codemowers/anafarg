import json
import time
import unittest
from http.cookies import SimpleCookie
from unittest.mock import Mock, patch

from cryptography.fernet import Fernet
from joserfc import jwk, jwt

from server import Handler
from oidc import AuthFailure, FLOW_COOKIE, OIDC, SESSION_COOKIE, local_return_path


class OIDCTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.key = jwk.RSAKey.generate_key(2048, parameters={"kid": "test"})

    def setUp(self):
        self.auth = OIDC("https://identity.example", "client", "high-entropy-client-secret", "https://anafarg.example/auth/callback")
        self.metadata = {"issuer": self.auth.issuer, "authorization_endpoint": "https://identity.example/auth",
                         "token_endpoint": "https://identity.example/token", "jwks_uri": "https://identity.example/jwks"}
        self.auth.document = lambda url, **kwargs: self.metadata if "openid-configuration" in url else {"keys": [self.key.as_dict(private=False)]}

    def token(self, **changes):
        now = int(time.time())
        claims = {"iss": self.auth.issuer, "aud": "client", "sub": "alice", "iat": now, "exp": now + 900, "nonce": "nonce"}
        claims.update(changes)
        return jwt.encode({"alg": "RS256", "kid": "test"}, claims, self.key)

    def test_id_token_verifies_issuer_audience_nonce_and_expiry(self):
        self.assertEqual(self.auth.validate_id_token(self.token(), "nonce")["sub"], "alice")
        for changes in ({"iss": "https://other.example"}, {"aud": "other"}, {"nonce": "wrong"}, {"exp": int(time.time()) - 100}):
            with self.assertRaises(AuthFailure):
                self.auth.validate_id_token(self.token(**changes), "nonce")

    def test_untrusted_signature_is_rejected(self):
        other = jwk.RSAKey.generate_key(2048, parameters={"kid": "test"})
        token = jwt.encode({"alg": "RS256", "kid": "test"}, {"iss": self.auth.issuer}, other)
        with self.assertRaises(AuthFailure):
            self.auth.validate_id_token(token, "nonce")

    def test_pkce_flow_is_encrypted_and_state_bound(self):
        url, cookie = self.auth.begin("/hello#metric")
        self.assertIn("code_challenge_method=S256", url)
        self.assertIn("HttpOnly", cookie)
        self.assertIn("Secure", cookie)
        self.assertIn("SameSite=Lax", cookie)
        with self.assertRaises(AuthFailure):
            self.auth.complete({"code": "code", "state": "wrong"}, cookie)

    def test_complete_flow_and_replica_session_are_stateless(self):
        _, flow_cookie = self.auth.begin("/hello#metric")
        encrypted = self.auth.read_cookie(flow_cookie, FLOW_COOKIE)
        flow = json.loads(self.auth.flow_cipher.decrypt(encrypted.encode()))
        with patch("oidc.OAuth2Session.fetch_token", return_value={"id_token": self.token(nonce=flow["nonce"]), "access_token": "never-in-browser"}):
            return_to, session_cookie = self.auth.complete({"code": "one-use-code", "state": flow["state"]}, flow_cookie)
        self.assertEqual(return_to, "/hello#metric")
        session = self.auth.session(session_cookie)
        self.assertEqual(session["sub"], "alice")
        self.assertNotIn("access_token", session)
        self.assertNotIn("id_token", session)
        replica = OIDC(self.auth.issuer, "client", "high-entropy-client-secret", self.auth.redirect_uri)
        self.assertEqual(replica.session(session_cookie)["sub"], "alice")
        changed = OIDC(self.auth.issuer, "client", "rotated-secret", self.auth.redirect_uri)
        self.assertIsNone(changed.session(session_cookie))
        self.assertTrue(self.auth.logout_allowed(session, session["csrf"], self.auth.origin))
        self.assertFalse(self.auth.logout_allowed(session, "wrong", self.auth.origin))
        self.assertFalse(self.auth.logout_allowed(session, session["csrf"], "https://attacker.example"))

    def test_expired_or_corrupted_sessions_are_rejected(self):
        now = int(time.time())
        data = {"iss": self.auth.issuer, "sub": "alice", "exp": now - 1}
        cookie = self.auth.cookie(SESSION_COOKIE, self.auth.session_cipher.encrypt(json.dumps(data).encode()).decode(), 3600)
        self.assertIsNone(self.auth.session(cookie))
        self.assertIsNone(self.auth.session(SESSION_COOKIE + "=broken"))

    def test_private_http_endpoints_do_not_call_discovery_without_session(self):
        handler = object.__new__(Handler)
        handler.auth, handler.auth_error = self.auth, AuthFailure
        handler.headers, handler.path = {}, '/api/catalog'
        handler.send, handler.redirect = Mock(), Mock()
        handler.discovery = Mock()
        handler.do_GET()
        self.assertEqual(handler.send.call_args.args[0], 401)
        handler.discovery.discover.assert_not_called()
        handler.path = '/'
        handler.do_GET()
        self.assertTrue(handler.redirect.call_args.args[0].startswith('/auth/login?'))

    def test_health_is_public_but_logout_requires_csrf(self):
        handler = object.__new__(Handler)
        handler.auth, handler.auth_error = self.auth, AuthFailure
        handler.headers, handler.path = {}, '/healthz'
        handler.send = Mock()
        handler.do_GET()
        self.assertEqual(handler.send.call_args.args[0], 200)
        handler.path = '/auth/logout'
        handler.do_POST()
        self.assertEqual(handler.send.call_args.args[0], 403)

    def test_return_paths_and_config_reject_open_redirects(self):
        for path in ("https://evil.example", "//evil.example", "/\\evil.example", "/\nLocation:bad"):
            self.assertEqual(local_return_path(path), "/")
        self.assertEqual(local_return_path("/foo?q=1#chart"), "/foo?q=1#chart")
        with self.assertRaises(ValueError):
            OIDC("http://identity.example", "client", "secret", self.auth.redirect_uri)


if __name__ == "__main__":
    unittest.main()
