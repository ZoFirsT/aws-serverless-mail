package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// Delivery states of one recipient of an outbound message (#20), as SES
// reports them. A stronger state is never replaced by a weaker one, since
// SES events may arrive in any order.
const (
	DeliveryDelayed    = "delayed"
	DeliveryDelivered  = "delivered"
	DeliveryBounced    = "bounced"
	DeliveryRejected   = "rejected"
	DeliveryComplained = "complained"
)

// deliveryRank orders the states; a missing state ranks 0.
var deliveryRank = map[string]int{
	DeliveryDelayed: 1, DeliveryDelivered: 2, DeliveryBounced: 3, DeliveryRejected: 3, DeliveryComplained: 4,
}

const (
	// maxDeliveryDetailBytes caps the remote server's words kept per
	// recipient, so 50 recipients stay far below the item limit.
	maxDeliveryDetailBytes = 200
	// eventMarkerTTL outlives the 14 days SQS keeps a retried event.
	eventMarkerTTL = 15 * 24 * time.Hour
	// eventCounterTTL keeps a day's counts past any window the events use.
	eventCounterTTL = 32 * 24 * time.Hour
	// maxEventWindowDays bounds DomainEventTotals to what the counters keep.
	maxEventWindowDays = 30
	// maxSentRecipients matches the most recipients a message may have.
	maxSentRecipients = 50
)

// SentCopyName names the sender's Sent copy of an outbound message among
// the copies in its mailbox (Delivery.Copy); its marker finds the copy.
const SentCopyName = "sent"

// ErrNoSentCopy means the sender kept no Sent copy of an outbound message,
// or has not kept it yet.
var ErrNoSentCopy = errors.New("store: no Sent copy of the message")

// SentRecord is what the sender records once SES takes an outbound message:
// the events of that message find who sent it, to whom and when here, and
// trust nothing else they say about it. SentAt is set by the store.
type SentRecord struct {
	ID           string
	SESMessageID string
	UserID       string
	Domain       string
	Recipients   []string
	// Kind says what sent the message, if not the user.
	Kind   SentKind
	SentAt time.Time
}

// SentKind tells mail the platform sends for a user from mail they wrote
// (empty), which alone has a Sent copy and gets delivery reports.
type SentKind string

// The kinds of mail no user wrote (#23).
const (
	SentReply   SentKind = "reply"   // an automatic reply
	SentForward SentKind = "forward" // a copy to their forwarding address
	SentCode    SentKind = "code"    // a confirmation code
)

type sentItem struct {
	SESMessageID string    `dynamodbav:"sesMessageId"`
	UserID       string    `dynamodbav:"userId"`
	Domain       string    `dynamodbav:"domain"`
	Recipients   []string  `dynamodbav:"recipients,omitempty"`
	Kind         SentKind  `dynamodbav:"kind,omitempty"`
	SentAt       time.Time `dynamodbav:"sentAt,omitempty"`
}

// MarkSent records that SES took an outbound message: for whom, to which
// recipients (those SES got), and now.
func (s *Store) MarkSent(ctx context.Context, r SentRecord) error {
	if !validKeyPart(r.ID) || !validKeyPart(r.UserID) || !validKeyPart(r.Domain) || r.SESMessageID == "" ||
		len(r.Recipients) == 0 || len(r.Recipients) > maxSentRecipients {
		return fmt.Errorf("%w: sent record of %q", ErrInvalidKey, r.ID)
	}
	item, err := attributevalue.MarshalMap(sentItem{
		SESMessageID: r.SESMessageID, UserID: r.UserID, Domain: r.Domain, Recipients: r.Recipients, Kind: r.Kind, SentAt: s.now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("store: encode sent record %s: %w", r.ID, err)
	}
	item["PK"], item["SK"], item["expiresAt"] = str("SNT#"+r.ID), str("#"), num(s.expiresAt())
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("store: mark sent %s: %w", r.ID, err)
	}
	return nil
}

// GetSent returns what MarkSent recorded for an outbound message.
func (s *Store) GetSent(ctx context.Context, id string) (SentRecord, bool, error) {
	if !validKeyPart(id) {
		return SentRecord{}, false, fmt.Errorf("%w: outbound ID %q", ErrInvalidKey, id)
	}
	var item sentItem
	found, err := s.get(ctx, "SNT#"+id, "#", &item)
	if err != nil || !found {
		return SentRecord{}, false, err
	}
	return SentRecord{
		ID: id, SESMessageID: item.SESMessageID, UserID: item.UserID, Domain: item.Domain,
		Recipients: item.Recipients, Kind: item.Kind, SentAt: item.SentAt,
	}, true, nil
}

// RecipientState is how far one recipient's copy got.
type RecipientState struct {
	Status string    `dynamodbav:"status" json:"status"`
	At     time.Time `dynamodbav:"at" json:"at"`
	// Detail is the remote server's reply, such as "5.1.1 user unknown".
	Detail string `dynamodbav:"detail,omitempty" json:"detail,omitempty"`
}

// RecordDelivery merges recipients' states into the Sent copy of an outbound
// message, keeping each recipient's strongest state. The message's and the
// user's modseq go up together, so clients that sync see it; a merge that
// changes nothing writes nothing. The copy is found through its delivery
// marker: ErrNoSentCopy if there is none, ErrNoSuchMessage if the user has
// moved or deleted it since.
func (s *Store) RecordDelivery(ctx context.Context, userID, outboundID string, states map[string]RecipientState) (Message, error) {
	if !validKeyPart(userID) || !validKeyPart(outboundID) {
		return Message{}, fmt.Errorf("%w: user %q, outbound ID %q", ErrInvalidKey, userID, outboundID)
	}
	clean, err := cleanStates(states)
	if err != nil {
		return Message{}, err
	}
	folder, uid, err := s.sentCopy(ctx, userID, outboundID)
	if err != nil {
		return Message{}, err
	}
	var result Message
	err = s.retryChange(ctx, userID, func() (bool, error) {
		snap, err := s.snapshot(ctx, userID, folder, uid)
		if err != nil {
			return false, err
		}
		merged, changed := mergeStates(snap.msg.Delivery, clean)
		if !changed {
			result = snap.msg
			return true, nil
		}
		encoded, err := attributevalue.Marshal(merged)
		if err != nil {
			return false, fmt.Errorf("store: encode delivery states: %w", err)
		}
		next := snap.stateModSeq + 1
		update := s.update(itemKey("USR#"+userID, messageSK(folder, uid)), "SET modseq = :new, GSI2SK = :gsi, delivery = :delivery", nil,
			map[string]types.AttributeValue{":new": num(next), ":gsi": str("MOD#" + pad(next)), ":old": num(snap.msg.ModSeq), ":delivery": encoded})
		update.Update.ConditionExpression = aws.String("modseq = :old")
		done, err := s.commit(ctx, []types.TransactWriteItem{s.stateBump(userID, snap.stateModSeq, next, 0), update}, nil)
		if done && err == nil {
			result = snap.msg
			result.Delivery, result.ModSeq = merged, next
		}
		return done, err
	})
	return result, err
}

// sentCopy reads where the sender put its copy of an outbound message.
func (s *Store) sentCopy(ctx context.Context, userID, outboundID string) (string, int64, error) {
	var marker struct {
		Folder string `dynamodbav:"folderId"`
		UID    int64  `dynamodbav:"uid"`
	}
	found, err := s.get(ctx, "USR#"+userID, "DLV#"+outboundID+":"+SentCopyName, &marker)
	if err != nil {
		return "", 0, err
	}
	// A marker from before markers kept the place is as good as none.
	if !found || marker.Folder == "" || marker.UID <= 0 {
		return "", 0, fmt.Errorf("%w: %s", ErrNoSentCopy, outboundID)
	}
	return marker.Folder, marker.UID, nil
}

func cleanStates(states map[string]RecipientState) (map[string]RecipientState, error) {
	if len(states) == 0 {
		return nil, fmt.Errorf("%w: no recipients", ErrInvalidChange)
	}
	clean := make(map[string]RecipientState, len(states))
	for rcpt, st := range states {
		if rcpt == "" || len(rcpt) > maxAddressBytes {
			return nil, fmt.Errorf("%w: bad recipient", ErrInvalidChange)
		}
		if deliveryRank[st.Status] == 0 {
			return nil, fmt.Errorf("%w: delivery status %q", ErrInvalidChange, st.Status)
		}
		st.At, st.Detail = st.At.UTC(), cleanDetail(st.Detail)
		clean[strings.ToLower(rcpt)] = st
	}
	return clean, nil
}

// cleanDetail keeps a remote reply printable, on one line, and short.
func cleanDetail(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
	return cutBytes(strings.Join(strings.Fields(s), " "), maxDeliveryDetailBytes)
}

// mergeStates returns current with each update that is stronger than the
// recipient's state, and whether any was.
func mergeStates(current, updates map[string]RecipientState) (map[string]RecipientState, bool) {
	merged := maps.Clone(current)
	if merged == nil {
		merged = map[string]RecipientState{}
	}
	changed := false
	for rcpt, st := range updates {
		if deliveryRank[st.Status] > deliveryRank[merged[rcpt].Status] {
			merged[rcpt], changed = st, true
		}
	}
	return merged, changed
}

// DomainEvents counts a domain's recipients by what SES reported: sent
// through SES, bounced for good, and complained about.
type DomainEvents struct {
	Sent       int64 `dynamodbav:"sent"`
	Bounced    int64 `dynamodbav:"bounced"`
	Complained int64 `dynamodbav:"complained"`
}

// CountEvent adds one SES event's counts to its domain's day, once per event
// ID: false means the event was counted before.
func (s *Store) CountEvent(ctx context.Context, eventID, domain string, day time.Time, c DomainEvents) (bool, error) {
	if !validKeyPart(eventID) || !validKeyPart(domain) {
		return false, fmt.Errorf("%w: event %q, domain %q", ErrInvalidKey, eventID, domain)
	}
	if c.Sent < 0 || c.Bounced < 0 || c.Complained < 0 {
		return false, fmt.Errorf("%w: negative counts", ErrInvalidChange)
	}
	now := s.now()
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: &types.Put{
			TableName:           aws.String(s.table),
			Item:                map[string]types.AttributeValue{"PK": str("EVT#" + eventID), "SK": str("#"), "expiresAt": num(now.Add(eventMarkerTTL).Unix())},
			ConditionExpression: aws.String("attribute_not_exists(PK)"),
		}},
		s.update(itemKey("EVC#"+domain, day.UTC().Format(time.DateOnly)),
			"ADD sent :sent, bounced :bounced, complained :complained SET expiresAt = if_not_exists(expiresAt, :expires)", nil,
			map[string]types.AttributeValue{
				":sent": num(c.Sent), ":bounced": num(c.Bounced), ":complained": num(c.Complained),
				":expires": num(now.Add(eventCounterTTL).Unix()),
			}),
	}})
	if cancellationCode(err, 0) == conditionFailed {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: count event for %s: %w", domain, err)
	}
	return true, nil
}

// DomainEventTotals sums a domain's counts over the last days UTC days,
// today included.
func (s *Store) DomainEventTotals(ctx context.Context, domain string, days int) (DomainEvents, error) {
	if !validKeyPart(domain) {
		return DomainEvents{}, fmt.Errorf("%w: domain %q", ErrInvalidKey, domain)
	}
	if days < 1 || days > maxEventWindowDays {
		return DomainEvents{}, fmt.Errorf("%w: window of %d days", ErrInvalidChange, days)
	}
	first := s.now().UTC().AddDate(0, 0, 1-days).Format(time.DateOnly)
	out, err := s.db.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("PK = :pk AND SK >= :first"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": str("EVC#" + domain), ":first": str(first),
		},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return DomainEvents{}, fmt.Errorf("store: read event counts of %s: %w", domain, err)
	}
	var total DomainEvents
	for _, item := range out.Items {
		var day DomainEvents
		if err := attributevalue.UnmarshalMap(item, &day); err != nil {
			return DomainEvents{}, fmt.Errorf("store: decode event counts of %s: %w", domain, err)
		}
		total.Sent += day.Sent
		total.Bounced += day.Bounced
		total.Complained += day.Complained
	}
	return total, nil
}
