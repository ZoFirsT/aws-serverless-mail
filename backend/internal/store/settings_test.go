package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func TestSignature_IsEmptyUntilSetThenReadBack(t *testing.T) {
	s, _ := newTestStore(t)
	user := createTestUser(t, s, "alice@company-a.com")
	ctx := context.Background()

	empty, err := s.GetSignature(ctx, user.ID)
	if err != nil || empty.Text != "" || !empty.UpdatedAt.IsZero() {
		t.Fatalf("GetSignature before set = %+v, %v; want empty", empty, err)
	}

	saved, err := s.PutSignature(ctx, user.ID, "Alice\nCompany A")
	if err != nil {
		t.Fatalf("PutSignature: %v", err)
	}
	got, err := s.GetSignature(ctx, user.ID)
	if err != nil || got.Text != "Alice\nCompany A" || !got.UpdatedAt.Equal(saved.UpdatedAt) || got.UpdatedAt.IsZero() {
		t.Fatalf("GetSignature = %+v, %v; want the saved text at %v", got, err, saved.UpdatedAt)
	}
}

func TestSignature_IsEachUsersOwn(t *testing.T) {
	s, _ := newTestStore(t)
	alice := createTestUser(t, s, "alice@company-a.com")
	bob := createTestUser(t, s, "bob@company-a.com")
	ctx := context.Background()

	if _, err := s.PutSignature(ctx, alice.ID, "Alice"); err != nil {
		t.Fatalf("PutSignature: %v", err)
	}
	got, err := s.GetSignature(ctx, bob.ID)

	if err != nil || got.Text != "" {
		t.Errorf("bob's signature = %+v, %v; want none", got, err)
	}
}

func TestSignature_ClearingLeavesItEmpty(t *testing.T) {
	s, _ := newTestStore(t)
	user := createTestUser(t, s, "alice@company-a.com")
	ctx := context.Background()

	if _, err := s.PutSignature(ctx, user.ID, "Alice"); err != nil {
		t.Fatalf("PutSignature: %v", err)
	}
	if _, err := s.PutSignature(ctx, user.ID, ""); err != nil {
		t.Fatalf("PutSignature empty: %v", err)
	}
	got, err := s.GetSignature(ctx, user.ID)

	if err != nil || got.Text != "" {
		t.Errorf("GetSignature after clearing = %+v, %v; want empty", got, err)
	}
}

func TestSenderName_IsEmptyUntilSetAndEachUsersOwn(t *testing.T) {
	s, _ := newTestStore(t)
	alice := createTestUser(t, s, "alice@company-a.com")
	bob := createTestUser(t, s, "bob@company-a.com")
	ctx := context.Background()

	if name, err := s.GetSenderName(ctx, alice.ID); err != nil || name != "" {
		t.Fatalf("GetSenderName before set = %q, %v; want empty", name, err)
	}
	if _, err := s.PutSignature(ctx, alice.ID, "my signature"); err != nil {
		t.Fatalf("PutSignature: %v", err)
	}
	if err := s.PutSenderName(ctx, alice.ID, "อลิซ ใจดี"); err != nil {
		t.Fatalf("PutSenderName: %v", err)
	}

	if name, err := s.GetSenderName(ctx, alice.ID); err != nil || name != "อลิซ ใจดี" {
		t.Errorf("GetSenderName = %q, %v; want the saved name", name, err)
	}
	if sig, err := s.GetSignature(ctx, alice.ID); err != nil || sig.Text != "my signature" {
		t.Errorf("signature = %+v, %v; the name must not replace it", sig, err)
	}
	if name, err := s.GetSenderName(ctx, bob.ID); err != nil || name != "" {
		t.Errorf("bob's name = %q, %v; want none", name, err)
	}

	if err := s.PutSenderName(ctx, alice.ID, ""); err != nil {
		t.Fatalf("PutSenderName empty: %v", err)
	}
	if name, err := s.GetSenderName(ctx, alice.ID); err != nil || name != "" {
		t.Errorf("GetSenderName after clearing = %q, %v; want empty", name, err)
	}
}

func TestSenderName_ErrorsAndBadUserIDsAreReturned(t *testing.T) {
	s := New(failingSettingsDB{&conflictDB{}}, "t")
	ctx := context.Background()

	if _, err := s.GetSenderName(ctx, "u1"); !errors.Is(err, errSettingsDown) {
		t.Errorf("GetSenderName error = %v, want the store's", err)
	}
	if err := s.PutSenderName(ctx, "u1", "x"); !errors.Is(err, errSettingsDown) {
		t.Errorf("PutSenderName error = %v, want the store's", err)
	}
	if _, err := s.GetSenderName(ctx, "u1#MSG"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("GetSenderName error = %v, want ErrInvalidKey", err)
	}
	if err := s.PutSenderName(ctx, "", "x"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("PutSenderName error = %v, want ErrInvalidKey", err)
	}
}

// failingSettingsDB fails every read and write; it needs no DynamoDB.
type failingSettingsDB struct {
	*conflictDB
}

var errSettingsDown = errors.New("dynamodb down")

func (failingSettingsDB) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return nil, errSettingsDown
}

func (failingSettingsDB) PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	return nil, errSettingsDown
}

func TestSignature_StoreErrorsAreReturned(t *testing.T) {
	s := New(failingSettingsDB{&conflictDB{}}, "t")
	ctx := context.Background()

	if _, err := s.GetSignature(ctx, "u1"); !errors.Is(err, errSettingsDown) {
		t.Errorf("GetSignature error = %v, want the store's", err)
	}
	if _, err := s.PutSignature(ctx, "u1", "x"); !errors.Is(err, errSettingsDown) {
		t.Errorf("PutSignature error = %v, want the store's", err)
	}
}

func TestSignature_RefusesAUserIDThatWouldChangeTheKey(t *testing.T) {
	s := New(failingSettingsDB{&conflictDB{}}, "t")
	ctx := context.Background()

	if _, err := s.GetSignature(ctx, "u1#MSG"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("GetSignature error = %v, want ErrInvalidKey", err)
	}
	if _, err := s.PutSignature(ctx, "", "x"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("PutSignature error = %v, want ErrInvalidKey", err)
	}
}
