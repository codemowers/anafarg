package linktoken

import (
	"strings"
	"testing"
)

func TestToken(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	a := Token(key, "DashboardLink", "uid-1", "")
	if !Valid(a) {
		t.Fatalf("token %q is not valid", a)
	}
	if a != Token(key, "DashboardLink", "uid-1", "") {
		t.Fatal("token is not deterministic")
	}
	for _, other := range []string{
		Token(key, "DashboardLink", "uid-1", "1"),
		Token(key, "DashboardLink", "uid-2", ""),
		Token(key, "ClusterDashboardLink", "uid-1", ""),
		Token([]byte(strings.Repeat("x", 32)), "DashboardLink", "uid-1", ""),
	} {
		if other == a {
			t.Fatalf("token did not change: %s", a)
		}
	}
	if strings.ContainsAny(a, "0OIl") {
		t.Fatalf("token %q has an ambiguous character", a)
	}
}

func TestValid(t *testing.T) {
	for _, s := range []string{"", "123456789ABCDEF", "123456789ABCDEFGH", "0234567890ABCDEF", "l234567890ABCDEF", "12345678-ABCDEFG"} {
		if Valid(s) {
			t.Errorf("Valid(%q) = true", s)
		}
	}
	if !Valid("123456789ABCDEFG") {
		t.Error("a 16-character Base58 token is valid")
	}
}
