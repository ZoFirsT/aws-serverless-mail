package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	// A user's devices are one item in a partition of its own, so that the
	// notifier, which removes the dead ones, may write nowhere near mail, and
	// a reset forgets them all in one step.
	pushPKPrefix = "PUSH#"
	pushSK       = "#DEVICES"

	notificationsSK = "SET#notifications"

	// MaxPushDevices is how many browsers may notify one user.
	MaxPushDevices = 10

	deviceIDBytes = 16
	clockLayout   = "15:04"
)

var (
	// ErrTooManyDevices is returned for a device above MaxPushDevices.
	ErrTooManyDevices = errors.New("store: too many devices")
	// ErrSessionReset is returned to a session from before the last reset.
	ErrSessionReset = errors.New("store: the sign-in was reset after this session began")
)

// PushDevice is a browser that shows the user's new mail (Web Push). The API
// checks its values; whoever has them, and the platform's key, can notify it.
type PushDevice struct {
	// ID is a hash of the endpoint: a browser that subscribes again with the
	// same one stays one device.
	ID       string
	Endpoint string
	P256dh   string
	Auth     string
	// Name tells the user's devices apart ("Safari on iPhone").
	Name    string
	AddedAt time.Time
}

type pushDeviceItem struct {
	Endpoint string `dynamodbav:"endpoint"`
	P256dh   string `dynamodbav:"p256dh"`
	Auth     string `dynamodbav:"auth"`
	Name     string `dynamodbav:"name"`
	AddedAt  string `dynamodbav:"addedAt"`
}

func pushKey(userID string) map[string]types.AttributeValue {
	return itemKey(pushPKPrefix+userID, pushSK)
}

// forgetDevices is the part of a reset that removes every device: whoever knew
// the old password may have turned notifications on. It notes the time, since
// an access token from before the reset goes on working for some minutes.
func (s *Store) forgetDevices(userID string) types.TransactWriteItem {
	return types.TransactWriteItem{Update: &types.Update{
		TableName: aws.String(s.table), Key: pushKey(userID),
		UpdateExpression:          aws.String("SET resetAt = :now REMOVE devices"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":now": num(s.now().Unix())},
	}}
}

// PushDevices lists the user's devices, oldest first.
func (s *Store) PushDevices(ctx context.Context, userID string) ([]PushDevice, error) {
	if !validKeyPart(userID) {
		return nil, ErrInvalidKey
	}
	var item struct {
		Devices map[string]pushDeviceItem `dynamodbav:"devices"`
	}
	if _, err := s.get(ctx, pushPKPrefix+userID, pushSK, &item); err != nil {
		return nil, err
	}
	list := make([]PushDevice, 0, len(item.Devices))
	for id, d := range item.Devices {
		list = append(list, PushDevice{ID: id, Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth, Name: d.Name, AddedAt: parseTime(d.AddedAt)})
	}
	slices.SortFunc(list, func(a, b PushDevice) int {
		if c := a.AddedAt.Compare(b.AddedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return list, nil
}

// AddPushDevice adds a device, or replaces the one with the same endpoint,
// and returns it with its ID. The session that adds it must have signed in
// after the user's last reset.
func (s *Store) AddPushDevice(ctx context.Context, userID string, signedInAt time.Time, d PushDevice) (PushDevice, error) {
	if !validKeyPart(userID) || d.Endpoint == "" {
		return PushDevice{}, ErrInvalidKey
	}
	sum := sha256.Sum256([]byte(d.Endpoint))
	d.ID, d.AddedAt = hex.EncodeToString(sum[:deviceIDBytes]), s.now().UTC()
	value, err := attributevalue.Marshal(pushDeviceItem{
		Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth, Name: d.Name, AddedAt: d.AddedAt.Format(time.RFC3339Nano),
	})
	if err != nil {
		return PushDevice{}, fmt.Errorf("encode device: %w", err)
	}
	// A device goes into a map that must exist; the limit and the new device are
	// one step. A reset between the two removes the map, so the second one fails.
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: pushKey(userID),
		UpdateExpression:    aws.String("SET devices = if_not_exists(devices, :none)"),
		ConditionExpression: aws.String("attribute_not_exists(resetAt) OR resetAt <= :signedIn"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":none":     &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{}},
			":signedIn": num(signedInAt.Unix()),
		},
	})
	var refused *types.ConditionalCheckFailedException
	if errors.As(err, &refused) {
		return PushDevice{}, ErrSessionReset
	}
	if err != nil {
		return PushDevice{}, fmt.Errorf("store: add a device: %w", err)
	}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: pushKey(userID),
		UpdateExpression:          aws.String("SET devices.#id = :device"),
		ConditionExpression:       aws.String("attribute_exists(devices.#id) OR size(devices) < :max"),
		ExpressionAttributeNames:  map[string]string{"#id": d.ID},
		ExpressionAttributeValues: map[string]types.AttributeValue{":device": value, ":max": num(MaxPushDevices)},
	})
	if errors.As(err, &refused) {
		return PushDevice{}, ErrTooManyDevices
	}
	if err != nil {
		return PushDevice{}, fmt.Errorf("store: add a device: %w", err)
	}
	return d, nil
}

// RemovePushDevice forgets a device; one that is gone already is fine.
func (s *Store) RemovePushDevice(ctx context.Context, userID, id string) error {
	if !validKeyPart(userID) || id == "" {
		return ErrInvalidKey
	}
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: pushKey(userID),
		UpdateExpression:         aws.String("REMOVE devices.#id"),
		ConditionExpression:      aws.String("attribute_exists(devices.#id)"),
		ExpressionAttributeNames: map[string]string{"#id": id},
	})
	var gone *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &gone) {
		return fmt.Errorf("store: remove a device: %w", err)
	}
	return nil
}

// NotificationSettings is which new mail the user's devices show, and how.
// The zero value shows all of it.
type NotificationSettings struct {
	// HideSubject shows only that there is new mail, not from whom or what.
	HideSubject bool `dynamodbav:"hideSubject"`
	// OnlyFrom limits it to these senders: addresses, or domains as "@example.com".
	OnlyFrom []string   `dynamodbav:"onlyFrom,omitempty"`
	Quiet    QuietHours `dynamodbav:"quiet"`
}

// QuietHours is a time of each day without notifications, which may go past
// midnight. From and To are "15:04" in Zone (an IANA name); empty is none.
type QuietHours struct {
	From string `dynamodbav:"from,omitempty"`
	To   string `dynamodbav:"to,omitempty"`
	Zone string `dynamodbav:"zone,omitempty"`
}

// At says whether t is in the quiet hours. Hours that cannot be read are none.
func (q QuietHours) At(t time.Time) bool {
	zone, err := time.LoadLocation(q.Zone)
	if err != nil || q.From == "" || q.To == "" {
		return false
	}
	now := t.In(zone).Format(clockLayout)
	if q.From <= q.To {
		return q.From <= now && now < q.To
	}
	return q.From <= now || now < q.To
}

// Wants says whether the user wants to hear of mail from sender.
func (n NotificationSettings) Wants(sender string) bool {
	if len(n.OnlyFrom) == 0 {
		return true
	}
	sender = strings.ToLower(sender)
	at := strings.LastIndexByte(sender, '@')
	return at >= 0 && (slices.Contains(n.OnlyFrom, sender) || slices.Contains(n.OnlyFrom, sender[at:]))
}

// GetNotificationSettings reads the user's settings; a user who never set any has the zero value.
func (s *Store) GetNotificationSettings(ctx context.Context, userID string) (NotificationSettings, error) {
	if !validKeyPart(userID) {
		return NotificationSettings{}, ErrInvalidKey
	}
	var settings NotificationSettings
	_, err := s.get(ctx, "USR#"+userID, notificationsSK, &settings)
	return settings, err
}

// PutNotificationSettings replaces the user's settings.
func (s *Store) PutNotificationSettings(ctx context.Context, userID string, settings NotificationSettings) error {
	if !validKeyPart(userID) {
		return ErrInvalidKey
	}
	item, err := attributevalue.MarshalMap(settings)
	if err != nil {
		return fmt.Errorf("encode notification settings: %w", err)
	}
	for k, v := range itemKey("USR#"+userID, notificationsSK) {
		item[k] = v
	}
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("put notification settings: %w", err)
	}
	return nil
}
