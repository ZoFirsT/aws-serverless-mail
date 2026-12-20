package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// SendAsDirectory lists the aliases a user may send as, and reads the name
// their mail goes out under.
type SendAsDirectory interface {
	ListAliases(ctx context.Context, domain string) ([]store.Alias, error)
	GetSenderName(ctx context.Context, userID string) (string, error)
}

// identityView is an address the user may put in From.
type identityView struct {
	Address string `json:"address"`
	// Kind is "mailbox" (the user's own address) or "alias".
	Kind string `json:"kind"`
	// Name is the user's sender name, the same on every address.
	Name string `json:"name,omitempty"`
}

// identities lists the addresses the user may send as: their mailbox, then
// the aliases on its domain that forward to it, sorted. It follows
// outbound.MaySendAs, which the send API checks again. MaySendAs resolves an
// alias's targets to users; comparing them with the user's address is the
// same, since a user has exactly one mailbox address (USR#/MBX#). Every
// identity is on the user's domain, so when that domain is not active none
// can send, and the send API says why.
func (s Server) identities(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	aliases, err := s.SendAs.ListAliases(r.Context(), p.Domain)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name, err := s.SendAs.GetSenderName(r.Context(), p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	own := strings.ToLower(p.Email)
	var forwarding []string
	for _, a := range aliases {
		if forwardsToAddress(a.Targets, own) {
			forwarding = append(forwarding, strings.ToLower(a.Email))
		}
	}
	slices.Sort(forwarding)
	views := []identityView{{Address: own, Kind: "mailbox", Name: name}}
	for _, address := range forwarding {
		views = append(views, identityView{Address: address, Kind: "alias", Name: name})
	}
	writeJSON(w, http.StatusOK, envelope{Data: views})
}

func forwardsToAddress(targets []string, address string) bool {
	for _, t := range targets {
		if strings.ToLower(strings.TrimSpace(t)) == address {
			return true
		}
	}
	return false
}
