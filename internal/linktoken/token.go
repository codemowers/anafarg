// Package linktoken derives unlisted dashboard link tokens. A token is an
// HMAC of the link's kind, UID and rotation under an installation key, so
// Anafarg needs no stored secret per link, edits that keep the UID keep the
// URL, and a recreated object never revives an old URL.
package linktoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"math/big"
)

// Alphabet is Base58: digits and letters without 0, O, I and l.
const Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// Length is the token length; 58^16 is about 2^93.7.
const Length = 16

// MinKeyLength is the shortest accepted key.
const MinKeyLength = 32

// Token derives the token of one link.
func Token(key []byte, kind, uid, rotation string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("anafarg-link\x00" + kind + "\x00" + uid + "\x00" + rotation))
	n := new(big.Int).SetBytes(mac.Sum(nil))
	base := big.NewInt(int64(len(Alphabet)))
	digit := new(big.Int)
	out := make([]byte, Length)
	for i := range out {
		n.DivMod(n, base, digit)
		out[i] = Alphabet[digit.Int64()]
	}
	return string(out)
}

// Valid reports whether s has the shape of a token.
func Valid(s string) bool {
	if len(s) != Length {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !inAlphabet(s[i]) {
			return false
		}
	}
	return true
}

func inAlphabet(c byte) bool {
	switch {
	case c >= '1' && c <= '9':
		return true
	case c >= 'A' && c <= 'Z':
		return c != 'I' && c != 'O'
	case c >= 'a' && c <= 'z':
		return c != 'l'
	}
	return false
}
