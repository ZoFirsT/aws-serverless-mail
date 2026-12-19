package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// systemActorUsers are the only packages that may act without a signed-in
// admin: the operator CLI, the scheduled and event-driven changes, and the
// local test stack.
var systemActorUsers = []string{"cmd/mailctl/", "internal/sesevents/", "internal/store/", "internal/e2e/"}

var systemActorCall = regexp.MustCompile(`\bSystemActor\(`)

// TestTenantIsolation_OnlyTrustedCodeActsAsTheSystem reads every source file:
// a system actor skips the store's check of the admin, so no code that serves
// a request may make one (#78).
func TestTenantIsolation_OnlyTrustedCodeActsAsTheSystem(t *testing.T) {
	root := os.DirFS(filepath.Join("..", ".."))
	found := 0
	err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := fs.ReadFile(root, path)
		if err != nil || !systemActorCall.Match(src) {
			return err
		}
		found++
		for _, allowed := range systemActorUsers {
			if strings.HasPrefix(path, allowed) {
				return nil
			}
		}
		t.Errorf("%s makes a system actor; only %v may", path, systemActorUsers)
		return nil
	})
	if err != nil || found == 0 {
		t.Fatalf("read the sources: %v, %d files make a system actor", err, found)
	}
}
