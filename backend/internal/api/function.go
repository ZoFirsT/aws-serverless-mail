package api

import (
	"errors"
	"fmt"
	"strings"
)

// Function is one of the Lambda functions that serve the API, each with its
// own role and routes.
type Function string

// The functions (backend/cmd).
const (
	WebmailFunction      Function = "webmail"
	MailboxFunction      Function = "mailbox"
	SubmitFunction       Function = "submit"
	AdminUsersFunction   Function = "admin-users"
	AdminDomainsFunction Function = "admin-domains"
	RecoveryFunction     Function = "recovery"
)

// ErrIncomplete means a function's server lacks something its routes need.
var ErrIncomplete = errors.New("api: incomplete server")

// part is something a server must have, and whether it has it.
type part struct {
	name string
	set  bool
}

// Check reports what the server lacks to serve as f. Handler leaves out the
// routes of a part that is not set, so a function checks itself when it
// starts: a part forgotten in its wiring then fails the deploy's first start,
// not one feature in silence.
func (s Server) Check(f Function) error {
	parts := map[Function][]part{
		WebmailFunction: {
			{"Mailbox", s.Mailbox != nil}, {"Blobs", s.Blobs != nil}, {"Parts", s.Parts != nil}, {"Search", s.Search != nil},
			{"Feed", s.Feed != nil}, {"Admin", s.Admin != nil}, {"SendAs", s.SendAs != nil}, {"Signatures", s.Signatures != nil},
			{"Vacations", s.Vacations != nil}, {"Forwardings", s.Forwardings != nil},
		},
		MailboxFunction: {
			{"Changes", s.Changes != nil}, {"SignatureEdits", s.SignatureEdits != nil},
			{"SenderNameEdits", s.SenderNameEdits != nil}, {"VacationEdits", s.VacationEdits != nil},
			{"Forwardings", s.Forwardings != nil}, {"ForwardingEdits", s.ForwardingEdits != nil},
			{"Codes", s.Codes.Outbox != nil && s.Codes.NewID != nil && s.Codes.Now != nil}, {"Drafts", s.Drafts != nil},
			{"Notifications", s.Notifications != nil}, {"PushPublicKey", s.PushPublicKey != ""},
		},
		SubmitFunction:     {{"Sends", s.Sends != nil}, {"Uploads", s.Uploads != nil}},
		AdminUsersFunction: {{"Admin", s.Admin != nil}, {"Users", s.Users != nil}, {"Logins", s.Logins != nil}},
		AdminDomainsFunction: {
			{"Admin", s.Admin != nil}, {"Domains", s.Domains != nil}, {"Identities", s.Identities != nil},
			{"Checks", s.Checks != nil}, {"Region", s.Region != ""},
		},
		RecoveryFunction: {
			{"Recoveries", s.Recoveries != nil}, {"Logins", s.Logins != nil}, {"Mail", s.Mail != nil}, {"RecoveryTime", s.RecoveryTime > 0},
		},
	}
	needs, known := parts[f]
	if !known {
		return fmt.Errorf("%w: no function %q", ErrIncomplete, f)
	}
	needs = append(needs, part{"Principals", s.Principals != nil}, part{"ClientID", s.ClientID != ""},
		part{"Issuer", s.Issuer != ""}, part{"Log", s.Log != nil})
	var missing []string
	for _, p := range needs {
		if !p.set {
			missing = append(missing, p.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s has no %s", ErrIncomplete, f, strings.Join(missing, ", "))
	}
	return nil
}
