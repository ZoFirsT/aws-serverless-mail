package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/webpush"
)

const (
	maxOnlyFrom        = 50
	maxSenderBytes     = 254
	maxDeviceNameChars = 60
	clockLayout        = "15:04"
)

// senderPattern is an address, or a domain as "@example.com".
var senderPattern = regexp.MustCompile(`^[^\s@<>",;]*@[^\s@<>",;.]+(?:\.[^\s@<>",;.]+)+$`)

// Notifications keeps which devices show the user's new mail, and how (#28).
// The mailbox function has it, reads too: they need the public key.
type Notifications interface {
	PushDevices(ctx context.Context, userID string) ([]store.PushDevice, error)
	AddPushDevice(ctx context.Context, userID string, signedInAt time.Time, d store.PushDevice) (store.PushDevice, error)
	RemovePushDevice(ctx context.Context, userID, id string) error
	GetNotificationSettings(ctx context.Context, userID string) (store.NotificationSettings, error)
	PutNotificationSettings(ctx context.Context, userID string, settings store.NotificationSettings) error
}

// registerNotifications serves the user's own notification settings.
func (s Server) registerNotifications(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/notifications", s.notifications)
	mux.HandleFunc("PUT /api/settings/notifications", s.setNotifications)
	mux.HandleFunc("POST /api/settings/notifications/devices", s.addDevice)
	mux.HandleFunc("DELETE /api/settings/notifications/devices/{device}", s.removeDevice)
}

type quietView struct {
	From string `json:"from"`
	To   string `json:"to"`
	Zone string `json:"zone"`
}

// notificationRules is the request, and a part of the answer.
type notificationRules struct {
	HideSubject bool `json:"hideSubject"`
	// OnlyFrom is empty for every sender.
	OnlyFrom []string `json:"onlyFrom"`
	// Quiet is null for no quiet hours.
	Quiet *quietView `json:"quiet"`
}

// deviceView leaves out the endpoint and keys: they are only for the notifier.
type deviceView struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	AddedAt time.Time `json:"addedAt"`
}

type notificationsView struct {
	notificationRules
	// PublicKey is what a browser subscribes with.
	PublicKey string       `json:"publicKey"`
	Devices   []deviceView `json:"devices"`
}

type deviceRequest struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
	Name     string `json:"name"`
}

func viewRules(n store.NotificationSettings) notificationRules {
	v := notificationRules{HideSubject: n.HideSubject, OnlyFrom: append([]string{}, n.OnlyFrom...)}
	if n.Quiet != (store.QuietHours{}) {
		v.Quiet = &quietView{From: n.Quiet.From, To: n.Quiet.To, Zone: n.Quiet.Zone}
	}
	return v
}

func viewDevice(d store.PushDevice) deviceView {
	return deviceView{ID: d.ID, Name: d.Name, AddedAt: d.AddedAt.UTC()}
}

func (s Server) notifications(w http.ResponseWriter, r *http.Request) {
	userID := principalFrom(r.Context()).UserID
	settings, err := s.Notifications.GetNotificationSettings(r.Context(), userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	devices, err := s.Notifications.PushDevices(r.Context(), userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	view := notificationsView{notificationRules: viewRules(settings), PublicKey: s.PushPublicKey, Devices: make([]deviceView, 0, len(devices))}
	for _, d := range devices {
		view.Devices = append(view.Devices, viewDevice(d))
	}
	writeJSON(w, http.StatusOK, envelope{Data: view})
}

func (s Server) setNotifications(w http.ResponseWriter, r *http.Request) {
	var req notificationRules
	if !readBody(w, r, &req) {
		return
	}
	settings, ok := req.clean()
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request",
			"notifications come from at most 50 senders, each an address or @domain; quiet hours have two different times (HH:MM) and a time zone")
		return
	}
	if err := s.Notifications.PutNotificationSettings(r.Context(), principalFrom(r.Context()).UserID, settings); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: viewRules(settings)})
}

// clean tidies the settings as the notifier compares them: senders in lower
// case, times with two digits.
func (req notificationRules) clean() (store.NotificationSettings, bool) {
	settings := store.NotificationSettings{HideSubject: req.HideSubject}
	for _, raw := range req.OnlyFrom {
		sender := strings.ToLower(strings.TrimSpace(raw))
		if len(sender) > maxSenderBytes || !senderPattern.MatchString(sender) || strings.ContainsFunc(sender, hiddenRune) {
			return settings, false
		}
		if !slices.Contains(settings.OnlyFrom, sender) {
			settings.OnlyFrom = append(settings.OnlyFrom, sender)
		}
	}
	if len(settings.OnlyFrom) > maxOnlyFrom {
		return settings, false
	}
	if req.Quiet == nil {
		return settings, true
	}
	from, fromErr := time.Parse(clockLayout, req.Quiet.From)
	to, toErr := time.Parse(clockLayout, req.Quiet.To)
	_, zoneErr := time.LoadLocation(req.Quiet.Zone)
	// "" and "Local" are the server's own zone.
	if errors.Join(fromErr, toErr, zoneErr) != nil || from.Equal(to) || req.Quiet.Zone == "" || req.Quiet.Zone == "Local" {
		return settings, false
	}
	settings.Quiet = store.QuietHours{From: from.Format(clockLayout), To: to.Format(clockLayout), Zone: req.Quiet.Zone}
	return settings, true
}

func (s Server) addDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceRequest
	if !readBody(w, r, &req) {
		return
	}
	name := strings.Join(strings.Fields(req.Name), " ")
	if name == "" || utf8.RuneCountInString(name) > maxDeviceNameChars || strings.ContainsFunc(name, hiddenRune) {
		writeError(w, http.StatusBadRequest, "bad_request", "a device has a name of at most 60 characters, with no hidden ones")
		return
	}
	if !(webpush.Subscription{Endpoint: req.Endpoint, P256dh: req.P256dh, Auth: req.Auth}).Valid() {
		writeError(w, http.StatusBadRequest, "push_not_supported", "this browser's push service is not one the platform can use")
		return
	}
	added, err := s.Notifications.AddPushDevice(r.Context(), principalFrom(r.Context()).UserID, signedInAt(r.Context()),
		store.PushDevice{Endpoint: req.Endpoint, P256dh: req.P256dh, Auth: req.Auth, Name: name})
	if errors.Is(err, store.ErrSessionReset) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "the sign-in was reset; sign in again")
		return
	}
	if errors.Is(err, store.ErrTooManyDevices) {
		writeError(w, http.StatusConflict, "too_many_devices", "at most 10 devices can show your new mail; remove one first")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, envelope{Data: viewDevice(added)})
}

// signedInAt is when the session began, which a refreshed token keeps; long
// ago if the token does not say.
func signedInAt(ctx context.Context) time.Time {
	// A float, because JSON numbers may be written as one.
	seconds, err := strconv.ParseFloat(ClaimsFrom(ctx)["auth_time"], 64)
	if err != nil {
		return time.Unix(0, 0)
	}
	return time.Unix(int64(seconds), 0)
}

func (s Server) removeDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.Notifications.RemovePushDevice(r.Context(), principalFrom(r.Context()).UserID, r.PathValue("device")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
