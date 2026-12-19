package onetimecode

import (
	"regexp"
	"strings"
	"testing"
)

func TestNew_IsTwelveUnambiguousCharactersAndNeverTheSame(t *testing.T) {
	shape := regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{12}$`)
	seen := map[string]bool{}
	for range 200 {
		code := New()
		if !shape.MatchString(code) {
			t.Fatalf("New() = %q, want 12 characters without I, L, O and U", code)
		}
		if seen[code] {
			t.Fatalf("New() made %q twice", code)
		}
		seen[code] = true
	}
}

func TestParse_TakesACodeHoweverItIsTyped(t *testing.T) {
	const code = "01ABCD23WXYZ"
	for _, typed := range []string{code, Format(code), " 01ab-cd23 wxyz\n", "oiabcd23wxyz", "OLABCD23WXYZ"} {
		if got, ok := Parse(typed); !ok || got != code {
			t.Errorf("Parse(%q) = %q, %v; want %q", typed, got, ok, code)
		}
	}
}

func TestParse_RefusesWhatCannotBeACode(t *testing.T) {
	for _, typed := range []string{"", "01ABCD23WXY", "01ABCD23WXYZ0", "01ABCD23WXU!", "01ABCD23WXYU", "กขคงจฉชซฌญฎฏ", "0\u0131ABCD23WXY", "\u017fABCD23WXYZ0", strings.Repeat("A", 10_000)} {
		if got, ok := Parse(typed); ok {
			t.Errorf("Parse(%.20q) = %q, want it refused", typed, got)
		}
	}
}

func TestFormat_GroupsTheCodeForReading(t *testing.T) {
	if got := Format("01ABCD23WXYZ"); got != "01AB-CD23-WXYZ" {
		t.Errorf("Format = %q, want 01AB-CD23-WXYZ", got)
	}
}
