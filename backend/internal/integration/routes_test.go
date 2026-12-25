package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// covered lists every API route and the isolation test that covers it. A
// new route fails TestTenantIsolation_EveryRouteIsCovered until it is added
// here, with a test that shows it stays in the caller's tenant.
var covered = map[string]string{
	"GET /api/me":                                                   "SettingsAreTheCallersOwn",
	"GET /api/identities":                                           "SettingsAreTheCallersOwn",
	"GET /api/settings/signature":                                   "SettingsAreTheCallersOwn",
	"GET /api/settings/vacation":                                    "SettingsAreTheCallersOwn",
	"GET /api/settings/forwarding":                                  "SettingsAreTheCallersOwn",
	"PUT /api/settings/signature":                                   "SettingsAreTheCallersOwn",
	"PUT /api/settings/sender-name":                                 "SettingsAreTheCallersOwn",
	"PUT /api/settings/vacation":                                    "SettingsAreTheCallersOwn",
	"PUT /api/settings/forwarding":                                  "SettingsAreTheCallersOwn",
	"POST /api/settings/forwarding/verify":                          "SettingsAreTheCallersOwn",
	"DELETE /api/settings/forwarding":                               "SettingsAreTheCallersOwn",
	"GET /api/settings/notifications":                               "SettingsAreTheCallersOwn",
	"PUT /api/settings/notifications":                               "SettingsAreTheCallersOwn",
	"POST /api/settings/notifications/devices":                      "SettingsAreTheCallersOwn",
	"DELETE /api/settings/notifications/devices/{device}":           "SettingsAreTheCallersOwn",
	"GET /api/settings/recovery":                                    "ARecoveryCodeIsGoodForItsOwnAccount",
	"PUT /api/settings/recovery":                                    "ARecoveryCodeIsGoodForItsOwnAccount",
	"POST /api/settings/recovery/verify":                            "ARecoveryCodeIsGoodForItsOwnAccount",
	"DELETE /api/settings/recovery":                                 "ARecoveryCodeIsGoodForItsOwnAccount",
	"POST /api/recovery/code":                                       "ARecoveryCodeIsGoodForItsOwnAccount",
	"POST /api/recovery/password":                                   "ARecoveryCodeIsGoodForItsOwnAccount",
	"GET /api/folders":                                              "ListsAndSearchShowOnlyTheCallersMail",
	"GET /api/folders/{folder}/messages":                            "ListsAndSearchShowOnlyTheCallersMail",
	"GET /api/folders/{folder}/search":                              "ListsAndSearchShowOnlyTheCallersMail",
	"GET /api/changes":                                              "ListsAndSearchShowOnlyTheCallersMail",
	"GET /api/messages/{folder}/{uid}":                              "AUIDOnlyBobHasIsNotFoundForAlice, ASharedUIDNamesTheCallersOwnMessage",
	"GET /api/messages/{folder}/{uid}/raw":                          "AUIDOnlyBobHasIsNotFoundForAlice, ASharedUIDNamesTheCallersOwnMessage",
	"GET /api/messages/{folder}/{uid}/parts/{part}":                 "AUIDOnlyBobHasIsNotFoundForAlice, ASharedUIDNamesTheCallersOwnMessage",
	"PATCH /api/messages/{folder}/{uid}":                            "AUIDOnlyBobHasIsNotFoundForAlice, ASharedUIDNamesTheCallersOwnMessage",
	"POST /api/messages/{folder}/{uid}/move":                        "AUIDOnlyBobHasIsNotFoundForAlice, ASharedUIDNamesTheCallersOwnMessage",
	"DELETE /api/messages/{folder}/{uid}":                           "AUIDOnlyBobHasIsNotFoundForAlice, ASharedUIDNamesTheCallersOwnMessage",
	"POST /api/messages/{folder}/bulk":                              "ASharedUIDNamesTheCallersOwnMessage",
	"POST /api/drafts":                                              "SendsAndDraftsUseOnlyTheCallersAddressesAndFiles",
	"DELETE /api/drafts/{uid}":                                      "AUIDOnlyBobHasIsNotFoundForAlice",
	"POST /api/send":                                                "SendsAndDraftsUseOnlyTheCallersAddressesAndFiles",
	"POST /api/uploads":                                             "UploadsGoUnderTheCallersOwnPrefix",
	"GET /api/admin/domains":                                        "ADomainAdminListsOnlyTheirDomain",
	"POST /api/admin/domains":                                       "OnlyASuperAdminAddsOrProvisionsDomains",
	"GET /api/admin/domains/{domain}":                               "ADomainAdminCannotReachAnotherDomain",
	"PATCH /api/admin/domains/{domain}":                             "ADomainAdminCannotReachAnotherDomain, OnlyASuperAdminAddsOrProvisionsDomains",
	"DELETE /api/admin/domains/{domain}":                            "OnlyASuperAdminAddsOrProvisionsDomains",
	"POST /api/admin/domains/{domain}/identity":                     "OnlyASuperAdminAddsOrProvisionsDomains",
	"POST /api/admin/domains/{domain}/check":                        "ADomainAdminCannotReachAnotherDomain",
	"GET /api/admin/domains/{domain}/users":                         "ADomainAdminCannotReachAnotherDomain",
	"POST /api/admin/domains/{domain}/users":                        "ADomainAdminCannotReachAnotherDomain",
	"POST /api/admin/domains/{domain}/users/{local}/invite":         "ADomainAdminCannotReachAnotherDomain",
	"POST /api/admin/domains/{domain}/users/{local}/password-reset": "ADomainAdminCannotReachAnotherDomain",
	"POST /api/admin/domains/{domain}/users/{local}/totp-reset":     "ADomainAdminCannotReachAnotherDomain",
	"PATCH /api/admin/domains/{domain}/users/{local}":               "ADomainAdminCannotReachAnotherDomain",
	"DELETE /api/admin/domains/{domain}/users/{local}":              "ADomainAdminCannotReachAnotherDomain, ADeletedMailboxIsClosedAtOnce",
	"GET /api/admin/domains/{domain}/aliases":                       "ADomainAdminCannotReachAnotherDomain",
	"PUT /api/admin/domains/{domain}/aliases/{local}":               "ADomainAdminCannotReachAnotherDomain, ADomainAdminCannotPointAnAliasAtAnotherDomain",
	"DELETE /api/admin/domains/{domain}/aliases/{local}":            "ADomainAdminCannotReachAnotherDomain",
	"GET /api/admin/domains/{domain}/audit":                         "ADomainAdminCannotReachAnotherDomain",
}

var routePattern = regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+ /[^"]*)"`)

// TestTenantIsolation_EveryRouteIsCovered reads the routes the API registers
// and fails on any that no isolation test covers.
func TestTenantIsolation_EveryRouteIsCovered(t *testing.T) {
	sources := os.DirFS(filepath.Join("..", "api"))
	files, err := fs.Glob(sources, "*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("find the api sources: %v", err)
	}
	var routes []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := fs.ReadFile(sources, f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		for _, m := range routePattern.FindAllStringSubmatch(string(src), -1) {
			routes = append(routes, m[1])
		}
	}
	if len(routes) < len(covered)/2 {
		t.Fatalf("found only %d routes; the pattern no longer matches the sources", len(routes))
	}
	for _, r := range routes {
		if _, ok := covered[r]; !ok {
			t.Errorf("route %q has no tenant-isolation test; add one and list it in covered", r)
		}
	}
	for r := range covered {
		if !slices.Contains(routes, r) {
			t.Errorf("covered lists %q, which the API no longer serves", r)
		}
	}
}
