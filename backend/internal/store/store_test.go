package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// Integration tests against DynamoDB Local. Run it with:
//
//	docker run --rm -p 8000:8000 amazon/dynamodb-local -jar DynamoDBLocal.jar -inMemory
//	DYNAMODB_ENDPOINT=http://localhost:8000 go test ./internal/store/
const endpointEnv = "DYNAMODB_ENDPOINT"

var tableCounter atomic.Int64

func newTestStore(t *testing.T) (*Store, *dynamodb.Client) {
	t.Helper()
	endpoint := os.Getenv(endpointEnv)
	if endpoint == "" {
		t.Skipf("%s not set; skipping DynamoDB integration test", endpointEnv)
	}
	client := dynamodb.New(dynamodb.Options{
		Region:       "ap-southeast-1",
		BaseEndpoint: aws.String(endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider("local", "local", ""),
	})
	table := fmt.Sprintf("test-%d-%d", time.Now().UnixNano(), tableCounter.Add(1))
	createTable(t, client, table)
	t.Cleanup(func() {
		_, _ = client.DeleteTable(context.Background(), &dynamodb.DeleteTableInput{TableName: aws.String(table)})
	})

	ids := atomic.Int64{}
	s := New(client, table)
	s.now = func() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC) }
	s.newID = func() string { return fmt.Sprintf("id-%03d", ids.Add(1)) }
	return s, client
}

// createTable mirrors the CDK DataStack schema (infra/lib/data-stack.ts).
func createTable(t *testing.T, client *dynamodb.Client, name string) {
	t.Helper()
	keys := func(pk, sk string) []types.KeySchemaElement {
		return []types.KeySchemaElement{
			{AttributeName: aws.String(pk), KeyType: types.KeyTypeHash},
			{AttributeName: aws.String(sk), KeyType: types.KeyTypeRange},
		}
	}
	var attrs []types.AttributeDefinition
	for _, a := range []string{"PK", "SK", "GSI1PK", "GSI1SK", "GSI2PK", "GSI2SK"} {
		attrs = append(attrs, types.AttributeDefinition{AttributeName: aws.String(a), AttributeType: types.ScalarAttributeTypeS})
	}
	all := &types.Projection{ProjectionType: types.ProjectionTypeAll}
	_, err := client.CreateTable(context.Background(), &dynamodb.CreateTableInput{
		TableName:            aws.String(name),
		BillingMode:          types.BillingModePayPerRequest,
		AttributeDefinitions: attrs,
		KeySchema:            keys("PK", "SK"),
		GlobalSecondaryIndexes: []types.GlobalSecondaryIndex{
			{IndexName: aws.String("GSI1"), KeySchema: keys("GSI1PK", "GSI1SK"), Projection: all},
			{IndexName: aws.String("GSI2"), KeySchema: keys("GSI2PK", "GSI2SK"), Projection: all},
		},
	})
	if err != nil {
		t.Fatalf("create table: %v", err)
	}
}

func getItem(t *testing.T, client *dynamodb.Client, table, pk, sk string) map[string]types.AttributeValue {
	t.Helper()
	out, err := client.GetItem(context.Background(), &dynamodb.GetItemInput{
		TableName: aws.String(table),
		Key:       map[string]types.AttributeValue{"PK": &types.AttributeValueMemberS{Value: pk}, "SK": &types.AttributeValueMemberS{Value: sk}},
	})
	if err != nil {
		t.Fatalf("GetItem %s/%s: %v", pk, sk, err)
	}
	return out.Item
}

func number(t *testing.T, item map[string]types.AttributeValue, attr string) string {
	t.Helper()
	n, ok := item[attr].(*types.AttributeValueMemberN)
	if !ok {
		t.Fatalf("attribute %s is %T, want a number", attr, item[attr])
	}
	return n.Value
}

func delivery(userID, sesID, messageID string, parents ...string) Delivery {
	return Delivery{
		UserID:       userID,
		Folder:       routing.FolderInbox,
		SESMessageID: sesID,
		BlobKey:      "inbound/" + sesID,
		Size:         1000,
		InternalDate: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC),
		Message: &mailparse.Message{
			MessageID:  messageID,
			References: parents,
			Subject:    "Hello " + sesID,
			From:       []mailparse.Address{{Name: "Alice", Email: "alice@example.com"}},
			To:         []mailparse.Address{{Email: "bob@company-a.com"}},
			Text:       "body of " + sesID,
			Snippet:    "body of " + sesID,
		},
	}
}

func TestDirectory_RoundTripAndMissing(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	domain := routing.Domain{Name: "company-a.com", Status: routing.DomainActive, Type: routing.DomainPrimary, CatchAll: "info@company-a.com"}
	alias := routing.AddressEntry{Email: "team@company-a.com", Type: routing.AddressAlias, Targets: []string{"alice@company-a.com"}}

	if err := s.CreateDomain(ctx, testActor, domain); err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}
	if err := s.PutAlias(ctx, testActor, alias.Email, alias.Targets); err != nil {
		t.Fatalf("PutAlias: %v", err)
	}
	gotDomain, err := s.GetDomain(ctx, "company-a.com")
	if err != nil || !reflect.DeepEqual(gotDomain, &domain) {
		t.Errorf("GetDomain() = %+v, %v; want %+v", gotDomain, err, domain)
	}
	gotAlias, err := s.GetAddress(ctx, "team@company-a.com")
	if err != nil || !reflect.DeepEqual(gotAlias, &alias) {
		t.Errorf("GetAddress() = %+v, %v; want %+v", gotAlias, err, alias)
	}
	if d, err := s.GetDomain(ctx, "nope.com"); d != nil || err != nil {
		t.Errorf("GetDomain(missing) = %+v, %v; want nil, nil", d, err)
	}
	if a, err := s.GetAddress(ctx, "nobody@company-a.com"); a != nil || err != nil {
		t.Errorf("GetAddress(missing) = %+v, %v; want nil, nil", a, err)
	}
}

func TestCreateUser_CreatesAddressStateAndSystemFolders(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()

	user, err := s.CreateUser(ctx, testActor, NewUser{Email: "Alice@Company-A.com", QuotaBytes: 5000})

	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	entry, _ := s.GetAddress(ctx, "alice@company-a.com")
	if entry == nil || entry.Type != routing.AddressUser || entry.UserID != user.ID {
		t.Errorf("address entry = %+v, want USER %s", entry, user.ID)
	}
	if got := number(t, getItem(t, client, s.table, "USR#"+user.ID, "#STATE"), "quotaBytes"); got != "5000" {
		t.Errorf("quotaBytes = %s", got)
	}
	for _, folder := range SystemFolders() {
		if item := getItem(t, client, s.table, "USR#"+user.ID, "FLD#"+string(folder)); item == nil {
			t.Errorf("system folder %s missing", folder)
		}
	}
	if _, err := s.CreateUser(ctx, testActor, NewUser{Email: "alice@company-a.com"}); !errors.Is(err, ErrAddressTaken) {
		t.Errorf("second CreateUser error = %v, want ErrAddressTaken", err)
	}
}

func TestDeliver_AllocatesUIDsAndModseqAndUpdatesCounters(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com", QuotaBytes: 1 << 20})

	first, err := s.Deliver(ctx, delivery(user.ID, "ses-1", "m1@example.com"))
	if err != nil {
		t.Fatalf("Deliver 1: %v", err)
	}
	second, err := s.Deliver(ctx, delivery(user.ID, "ses-2", "m2@example.com"))
	if err != nil {
		t.Fatalf("Deliver 2: %v", err)
	}

	if first.UID != 1 || second.UID != 2 {
		t.Errorf("UIDs = %d, %d; want 1, 2", first.UID, second.UID)
	}
	if second.ModSeq <= first.ModSeq {
		t.Errorf("modseq did not increase: %d then %d", first.ModSeq, second.ModSeq)
	}
	folder := getItem(t, client, s.table, "USR#"+user.ID, "FLD#inbox")
	if number(t, folder, "total") != "2" || number(t, folder, "unseen") != "2" || number(t, folder, "lastUid") != "2" {
		t.Errorf("folder counters = %v", folder)
	}
	if got := number(t, getItem(t, client, s.table, "USR#"+user.ID, "#STATE"), "usedBytes"); got != "2000" {
		t.Errorf("usedBytes = %s, want 2000", got)
	}
	msg := getItem(t, client, s.table, "USR#"+user.ID, "MSG#inbox#0000000001")
	if msg == nil {
		t.Fatal("message item MSG#inbox#0000000001 missing")
	}
	for attr, want := range map[string]string{
		"subject": "Hello ses-1", "blobKey": "inbound/ses-1", "snippet": "body of ses-1",
		"GSI2PK": "USR#" + user.ID, "GSI1PK": "THR#" + user.ID + "#" + first.ThreadID,
	} {
		if got, _ := msg[attr].(*types.AttributeValueMemberS); got == nil || got.Value != want {
			t.Errorf("message %s = %v, want %q", attr, msg[attr], want)
		}
	}
}

func TestDeliver_SameSESMessageTwiceIsADuplicate(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com"})

	if _, err := s.Deliver(ctx, delivery(user.ID, "ses-1", "m1@example.com")); err != nil {
		t.Fatalf("first Deliver: %v", err)
	}
	again, err := s.Deliver(ctx, delivery(user.ID, "ses-1", "m1@example.com"))

	if err != nil || !again.Duplicate {
		t.Errorf("second Deliver = %+v, %v; want Duplicate", again, err)
	}
	if got := number(t, getItem(t, client, s.table, "USR#"+user.ID, "FLD#inbox"), "total"); got != "1" {
		t.Errorf("total = %s after a duplicate, want 1", got)
	}
}

func TestDeliver_RejectsMessagesOverQuota(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com", QuotaBytes: 1500})

	if _, err := s.Deliver(ctx, delivery(user.ID, "ses-1", "m1@example.com")); err != nil {
		t.Fatalf("first Deliver: %v", err)
	}
	_, err := s.Deliver(ctx, delivery(user.ID, "ses-2", "m2@example.com"))

	if !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("Deliver over quota error = %v, want ErrQuotaExceeded", err)
	}
	if item := getItem(t, client, s.table, "USR#"+user.ID, "MSG#inbox#0000000002"); item != nil {
		t.Error("message over quota was stored")
	}
}

func TestDeliver_ThreadsRepliesByReferences(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com"})

	root, _ := s.Deliver(ctx, delivery(user.ID, "ses-1", "root@example.com"))
	reply, _ := s.Deliver(ctx, delivery(user.ID, "ses-2", "reply@example.com", "root@example.com"))
	other, _ := s.Deliver(ctx, delivery(user.ID, "ses-3", "other@example.com", "unknown@example.com"))

	if reply.ThreadID != root.ThreadID {
		t.Errorf("reply thread = %s, want root thread %s", reply.ThreadID, root.ThreadID)
	}
	if other.ThreadID == root.ThreadID {
		t.Error("unrelated message joined the root thread")
	}
}

func TestDeliver_CountsBlobReferencesAcrossMailboxes(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, testActor, NewUser{Email: "alice@company-a.com"})
	bob, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com"})

	for _, id := range []string{alice.ID, bob.ID} {
		if _, err := s.Deliver(ctx, delivery(id, "ses-shared", "m@example.com")); err != nil {
			t.Fatalf("Deliver to %s: %v", id, err)
		}
	}

	if got := number(t, getItem(t, client, s.table, "BLOB#inbound/ses-shared", "#"), "refs"); got != "2" {
		t.Errorf("blob refs = %s, want 2", got)
	}
}

func TestDeliver_RecreatesAMissingSystemFolder(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com"})
	if _, err := client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName: aws.String(s.table),
		Key:       map[string]types.AttributeValue{"PK": &types.AttributeValueMemberS{Value: "USR#" + user.ID}, "SK": &types.AttributeValueMemberS{Value: "FLD#junk"}},
	}); err != nil {
		t.Fatalf("delete folder: %v", err)
	}
	d := delivery(user.ID, "ses-1", "m@example.com")
	d.Folder = routing.FolderJunk

	got, err := s.Deliver(ctx, d)

	if err != nil || got.UID != 1 {
		t.Fatalf("Deliver = %+v, %v", got, err)
	}
	if item := getItem(t, client, s.table, "USR#"+user.ID, "FLD#junk"); item == nil {
		t.Error("junk folder was not recreated")
	}
}

func TestDeliver_UnknownUserCreatesNothing(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()

	_, err := s.Deliver(ctx, delivery("ghost-user", "ses-1", "m@example.com"))

	if !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("Deliver error = %v, want ErrNoSuchUser", err)
	}
	for _, sk := range []string{"#STATE", "FLD#inbox", "MSG#inbox#0000000001", "DLV#ses-1"} {
		if item := getItem(t, client, s.table, "USR#ghost-user", sk); item != nil {
			t.Errorf("item %s was created for an unknown user", sk)
		}
	}
}

func TestDeliver_DuplicateNearQuotaIsADuplicateNotQuotaError(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com", QuotaBytes: 1500})
	if _, err := s.Deliver(ctx, delivery(user.ID, "ses-1", "m1@example.com")); err != nil {
		t.Fatalf("first Deliver: %v", err)
	}

	again, err := s.Deliver(ctx, delivery(user.ID, "ses-1", "m1@example.com"))

	if err != nil || !again.Duplicate {
		t.Errorf("redelivery = %+v, %v; want Duplicate", again, err)
	}
}

func TestDeliver_ConcurrentDeliveriesGetGapFreeOrderedIDs(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com"})
	const n = 8

	var wg sync.WaitGroup
	results := make([]Delivered, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			results[i], errs[i] = s.Deliver(ctx, delivery(user.ID, "ses-"+strconv.Itoa(i), "m"+strconv.Itoa(i)+"@example.com"))
		})
	}
	wg.Wait()

	var uids, modseqs []int
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("Deliver %d: %v", i, errs[i])
		}
		uids = append(uids, int(results[i].UID))
		modseqs = append(modseqs, int(results[i].ModSeq))
	}
	sort.Ints(uids)
	sort.Ints(modseqs)
	for i := range n {
		if uids[i] != i+1 || modseqs[i] != i+1 {
			t.Fatalf("UIDs %v and modseqs %v are not 1..%d", uids, modseqs, n)
		}
	}
	if got := number(t, getItem(t, client, s.table, "USR#"+user.ID, "FLD#inbox"), "total"); got != strconv.Itoa(n) {
		t.Errorf("total = %s, want %d", got, n)
	}
}

func TestDeliver_RejectsInvalidKeys(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com"})
	tests := map[string]func(*Delivery){
		"empty folder":   func(d *Delivery) { d.Folder = "" },
		"folder with #":  func(d *Delivery) { d.Folder = "in#box" },
		"empty SES id":   func(d *Delivery) { d.SESMessageID = "" },
		"SES id with #":  func(d *Delivery) { d.SESMessageID = "a#b" },
		"empty blob key": func(d *Delivery) { d.BlobKey = "" },
		"negative size":  func(d *Delivery) { d.Size = -1 },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			d := delivery(user.ID, "ses-x", "m@example.com")
			mutate(&d)

			if _, err := s.Deliver(ctx, d); !errors.Is(err, ErrInvalidDelivery) {
				t.Errorf("Deliver error = %v, want ErrInvalidDelivery", err)
			}
		})
	}
}

func TestDeliver_CapsLargeAddressLists(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user, _ := s.CreateUser(ctx, testActor, NewUser{Email: "bob@company-a.com"})
	d := delivery(user.ID, "ses-1", "m@example.com")
	for i := range 100 {
		d.Message.To = append(d.Message.To, mailparse.Address{Name: fmt.Sprintf("%0500d", i), Email: fmt.Sprintf("u%d@example.com", i)})
	}

	if _, err := s.Deliver(ctx, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	to, _ := getItem(t, client, s.table, "USR#"+user.ID, "MSG#inbox#0000000001")["to"].(*types.AttributeValueMemberL)
	if to == nil || len(to.Value) > maxStoredAddresses {
		t.Errorf("stored %v recipients, limit %d", to, maxStoredAddresses)
	}
}

func TestMarkerTTLOutlivesSQSRetention(t *testing.T) {
	if markerTTL < 15*24*time.Hour {
		t.Errorf("markerTTL = %v, want at least 15 days (SQS keeps messages up to 14)", markerTTL)
	}
}

func TestIngestMarker(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	before, err := s.WasIngested(ctx, "ses-9")
	if err != nil || before {
		t.Fatalf("WasIngested before = %v, %v", before, err)
	}
	if err := s.MarkIngested(ctx, "ses-9"); err != nil {
		t.Fatalf("MarkIngested: %v", err)
	}
	after, err := s.WasIngested(ctx, "ses-9")
	if err != nil || !after {
		t.Errorf("WasIngested after = %v, %v", after, err)
	}
}

func TestClaimBounce_IsAtMostOnce(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	first, err := s.ClaimBounce(ctx, "ses-7")
	if err != nil || !first {
		t.Fatalf("first ClaimBounce = %v, %v; want true", first, err)
	}
	second, err := s.ClaimBounce(ctx, "ses-7")
	if err != nil || second {
		t.Errorf("second ClaimBounce = %v, %v; want false", second, err)
	}
}
