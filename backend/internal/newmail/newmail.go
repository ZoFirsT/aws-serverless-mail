// Package newmail offers each new Inbox delivery to the user's automatic
// reply and forwarding (#23), and to the devices that show new mail (#28).
// Ingest offers mail from outside; the sender offers mail a user of the
// platform sent to another, so both kinds of mail are treated the same way.
package newmail

import (
	"context"
	"log/slog"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/autoreply"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/forwarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/metrics"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// noticeTimeout is how long mail waits for the queue of notifications.
const noticeTimeout = 2 * time.Second

// Replies answers a delivered message for a user who is away.
type Replies interface {
	Respond(ctx context.Context, userID string, in autoreply.Incoming) (autoreply.Outcome, error)
}

// Forwards sends a copy of a delivered message to the user's verified
// outside address.
type Forwards interface {
	Forward(ctx context.Context, userID string, in forwarding.Incoming) (forwarding.Outcome, error)
}

// Notices tells the user's devices of a delivered message.
type Notices interface {
	Notify(ctx context.Context, userID string, folder routing.Folder, uid int64) error
}

// Offers hands new deliveries to the features that are set. Service names
// the function in the metrics it writes ("Ingest", "Sender").
type Offers struct {
	Replies  Replies
	Forwards Forwards
	Notices  Notices
	Service  string
}

// Offer gives an Inbox delivery to the user's devices, then to the automatic
// reply, then to forwarding.
// A suspended user's mail is only kept: an account taken over must not go on
// sending through either.
//
// An error means the copy to forward is not on its way: the caller tries the
// message again later and offers the delivery once more, though it is stored
// already (Again): forwarding sends a message once, so that is safe. A failed
// automatic reply is only logged and never tried again: it would answer mail
// that came a while ago, maybe before the user turned the reply on. So is a
// notification: mail must not wait for it.
func (o Offers) Offer(ctx context.Context, a routing.Arrival, log *slog.Logger) error {
	if a.Target.Folder != routing.FolderInbox || a.Target.Suspended {
		return nil
	}
	if !a.Again {
		o.notify(ctx, a, log)
		o.reply(ctx, a, log)
	}
	return o.forward(ctx, a, log)
}

func (o Offers) notify(ctx context.Context, a routing.Arrival, log *slog.Logger) {
	if o.Notices == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, noticeTimeout)
	defer cancel()
	if err := o.Notices.Notify(ctx, a.Target.UserID, a.Target.Folder, a.UID); err != nil {
		log.Warn("notification not queued", "userId", a.Target.UserID, "error", err.Error())
	}
}

func (o Offers) reply(ctx context.Context, a routing.Arrival, log *slog.Logger) {
	if o.Replies == nil {
		return
	}
	userID := a.Target.UserID
	outcome, err := o.Replies.Respond(ctx, userID, autoreply.Incoming{
		Recipient: a.Target.Recipient, Folder: a.Target.Folder, ReturnPath: a.ReturnPath,
		Verdicts: a.Verdicts, Message: a.Message,
	})
	switch {
	case err != nil:
		log.Warn("automatic reply failed", "userId", userID, "error", err.Error())
	case outcome == autoreply.Sent:
		log.Info("automatic reply queued", "userId", userID)
		metrics.Emit(ctx, log, o.Service, metrics.Count("AutoReplies", 1))
	case outcome != autoreply.Off:
		log.Info("no automatic reply", "userId", userID, "reason", string(outcome))
	}
}

func (o Offers) forward(ctx context.Context, a routing.Arrival, log *slog.Logger) error {
	if o.Forwards == nil {
		return nil
	}
	userID := a.Target.UserID
	outcome, err := o.Forwards.Forward(ctx, userID, forwarding.Incoming{
		Mailbox: a.Target.Email, Folder: a.Target.Folder, Verdicts: a.Verdicts, Message: a.Message,
		RawKey: a.RawKey, SESMessageID: a.MessageID,
	})
	switch {
	case err != nil:
		log.Warn("forwarding failed", "userId", userID, "error", err.Error())
		metrics.Emit(ctx, log, o.Service, metrics.Count("ForwardFailures", 1))
		return err
	case outcome == forwarding.Sent:
		log.Info("copy queued for forwarding", "userId", userID)
		metrics.Emit(ctx, log, o.Service, metrics.Count("Forwards", 1))
	case outcome != forwarding.Off:
		log.Info("not forwarded", "userId", userID, "reason", string(outcome))
	}
	return nil
}
