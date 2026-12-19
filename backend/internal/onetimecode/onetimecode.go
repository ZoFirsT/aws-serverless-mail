// Package onetimecode makes the codes the platform mails to an address to
// prove that someone reads it. A code carries 60 random bits: trying them all
// against its hash in the table takes far longer than the hour it is good
// for, so no server secret (a pepper) has to be kept for it.
package onetimecode

import (
	"crypto/rand"
	"strings"
)

const (
	// alphabet is Crockford's base 32: no I, L, O or U to misread.
	alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	// Length is how many characters a code has, without its dashes.
	Length    = 12
	groupSize = 4
	// maxTyped bounds what Parse reads: a code with a separator after each character.
	maxTyped = 2 * Length
)

// New returns a random code, without dashes.
func New() string {
	b := make([]byte, Length)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)] // 256 is a multiple of 32: no bias
	}
	return string(b)
}

// Format is the code as a person reads it: 01AB-CD23-WXYZ.
func Format(code string) string {
	var groups []string
	for len(code) > groupSize {
		groups, code = append(groups, code[:groupSize]), code[groupSize:]
	}
	return strings.Join(append(groups, code), "-")
}

// Parse reads a code as a person types it, in either case, with or without
// dashes and spaces, and with the letters O, I and L for the digits they
// look like.
func Parse(typed string) (string, bool) {
	typed = strings.TrimSpace(typed)
	if len(typed) > maxTyped {
		return "", false
	}
	code := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' { // ASCII only: ToUpper makes an I of a dotless ı
			r += 'A' - 'a'
		}
		switch r {
		case ' ', '-':
			return -1
		case 'O':
			return '0'
		case 'I', 'L':
			return '1'
		}
		return r
	}, typed)
	if len(code) != Length || strings.Trim(code, alphabet) != "" {
		return "", false
	}
	return code, true
}
