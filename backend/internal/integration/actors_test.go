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

// systemActorName matches a call, and also the function passed on as a value.
var systemActorName = regexp.MustCompile(`\bstore\.SystemActor\b|\bfunc SystemActor\(`)

// checkerActorUsers may act as the domain checker, which can only move a
// domain through its onboarding (store.SetOnboardingStatus).
var checkerActorUsers = []string{"internal/onboarding/", "internal/store/"}

var checkerActorName = regexp.MustCompile(`\bDomainCheckerActor\b`)

// TestTenantIsolation_OnlyTrustedCodeActsAsTheSystem reads every source file:
// a system actor skips the store's check of the admin, so no code that serves
// a request may make one (#78).
func TestTenantIsolation_OnlyTrustedCodeActsAsTheSystem(t *testing.T) {
	onlyIn(t, systemActorName, systemActorUsers)
	onlyIn(t, checkerActorName, checkerActorUsers)
}

// onlyIn fails for each source file outside the allowed directories that
// matches name, and when no file matches: the name has changed then.
func onlyIn(t *testing.T, name *regexp.Regexp, allowed []string) {
	t.Helper()
	root := os.DirFS(filepath.Join("..", ".."))
	found := 0
	err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := fs.ReadFile(root, path)
		if err != nil || !name.Match(src) {
			return err
		}
		found++
		for _, dir := range allowed {
			if strings.HasPrefix(path, dir) {
				return nil
			}
		}
		t.Errorf("%s uses %s; only %v may", path, name, allowed)
		return nil
	})
	if err != nil || found == 0 {
		t.Fatalf("read the sources: %v, %d files use %s", err, found, name)
	}
}
