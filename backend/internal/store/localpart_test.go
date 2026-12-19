package store

import "testing"

func TestValidLocalPart(t *testing.T) {
	for local, want := range map[string]bool{
		"alice": true, "sales.th": true, "alice+news": true, "mail-probe": true,
		// Ingest deletes what it takes for a probe, so nobody may own such an address.
		"mail-probe+x": false,
		"":             false, "Alice": false, "a..b": false, "a b": false, "-a": false,
	} {
		if got := ValidLocalPart(local); got != want {
			t.Errorf("ValidLocalPart(%q) = %v, want %v", local, got, want)
		}
	}
}
