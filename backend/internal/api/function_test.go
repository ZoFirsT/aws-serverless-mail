package api

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestCheck_NamesWhatAFunctionLacks(t *testing.T) {
	for f, want := range map[Function]string{
		WebmailFunction:      "Vacations, Forwardings",
		MailboxFunction:      "SignatureEdits, SenderNameEdits, VacationEdits, Forwardings, ForwardingEdits, Codes, Drafts, Notifications, PushPublicKey",
		SubmitFunction:       "Sends, Uploads",
		AdminUsersFunction:   "Users, Logins",
		AdminDomainsFunction: "Identities, Checks, Region",
		RecoveryFunction:     "Recoveries, Logins, Mail, RecoveryTime",
	} {
		err := Server{}.Check(f)
		if !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "Principals, ClientID, Issuer, Log") {
			t.Errorf("Check(%s) of an empty server = %v, want it to name %s", f, err, want)
		}
	}
	if err := (Server{}).Check("other"); !errors.Is(err, ErrIncomplete) {
		t.Errorf("Check of an unknown function = %v", err)
	}
}

func TestCheck_AcceptsACompleteServer(t *testing.T) {
	f := newFixture()
	s := Server{
		Principals: NewPrincipalCache(f.dir, 0), Sends: &fakeSends{}, Uploads: S3Uploads{},
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.DiscardHandler),
	}

	if err := s.Check(SubmitFunction); err != nil {
		t.Errorf("Check = %v, want nothing missing", err)
	}
}
