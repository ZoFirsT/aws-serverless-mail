package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestBlobUse_TellsKeptFromReleasedRawMail(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	kept, released := delivery(uid, "ses-1", "").BlobKey, delivery(uid, "ses-2", "").BlobKey
	if err := s.ExpungeMessage(ctx, uid, "inbox", 2); err != nil {
		t.Fatal(err)
	}

	use, err := s.BlobUse(ctx, client)

	if err != nil {
		t.Fatalf("BlobUse: %v", err)
	}
	if !use.Kept[kept] || use.Kept[released] || len(use.Kept) != 1 {
		t.Errorf("kept = %v, want only %s", use.Kept, kept)
	}
	if use.Refs[kept] != 1 || use.Refs[released] != 0 || len(use.Refs) != 2 {
		t.Errorf("refs = %v", use.Refs)
	}
}

// TestBlobUse_RefusesAMessageItCannotRead: whoever deletes by this answer
// must not take raw mail for unused because its message was not understood.
func TestBlobUse_RefusesAMessageItCannotRead(t *testing.T) {
	s, client, uid := mailbox(t)
	_, err := client.UpdateItem(context.Background(), &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey("USR#"+uid, messageSK("inbox", 1)), UpdateExpression: aws.String("REMOVE blobKey"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.BlobUse(context.Background(), client); !errors.Is(err, ErrNoBlobKey) {
		t.Errorf("BlobUse = %v, want ErrNoBlobKey", err)
	}
}

type pagedScanner struct {
	pages []*dynamodb.ScanOutput
	in    []dynamodb.ScanInput
	err   error
}

func (p *pagedScanner) Scan(_ context.Context, in *dynamodb.ScanInput, _ ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error) {
	p.in = append(p.in, *in)
	if p.err != nil {
		return nil, p.err
	}
	return p.pages[len(p.in)-1], nil
}

func TestBlobUse_ReadsEveryPageAndOnlyFourAttributes(t *testing.T) {
	next := itemKey("BLOB#inbound/a", "#")
	blob := itemKey("BLOB#inbound/a", "#")
	blob["refs"] = num(2)
	message := itemKey("USR#u1", messageSK("inbox", 1))
	message["blobKey"] = str("inbound/a")
	scanner := &pagedScanner{pages: []*dynamodb.ScanOutput{
		{Items: []map[string]types.AttributeValue{blob, itemKey("USR#u1", "#STATE")}, LastEvaluatedKey: next},
		{Items: []map[string]types.AttributeValue{message}},
	}}

	use, err := New(nil, "table").BlobUse(context.Background(), scanner)

	if err != nil || use.Refs["inbound/a"] != 2 || !use.Kept["inbound/a"] {
		t.Fatalf("BlobUse = %+v, %v", use, err)
	}
	// The function's role allows a scan of exactly these attributes.
	in := scanner.in[0]
	if aws.ToString(in.ProjectionExpression) != "PK, SK, blobKey, refs" || in.Select != types.SelectSpecificAttributes || in.FilterExpression != nil {
		t.Errorf("scan = %+v", in)
	}
	if len(scanner.in) != 2 || scanner.in[1].ExclusiveStartKey == nil {
		t.Errorf("%d scans, want the second page read", len(scanner.in))
	}

	busy := errors.New("table busy")
	if _, err := New(nil, "table").BlobUse(context.Background(), &pagedScanner{err: busy}); !errors.Is(err, busy) {
		t.Errorf("BlobUse = %v, want the scan's error", err)
	}
}

func TestForgetBlob_RemovesOnlyARecordNobodyUses(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	kept, released := delivery(uid, "ses-1", "").BlobKey, delivery(uid, "ses-2", "").BlobKey
	if err := s.ExpungeMessage(ctx, uid, "inbox", 2); err != nil {
		t.Fatal(err)
	}

	for key, want := range map[string]bool{kept: false, released: true, "inbound/never-counted": true} {
		for range 2 { // a repeat says the same
			if gone, err := s.ForgetBlob(ctx, key); err != nil || gone != want {
				t.Errorf("ForgetBlob(%s) = %v, %v; want %v", key, gone, err, want)
			}
		}
	}

	if getItem(t, client, s.table, "BLOB#"+kept, "#") == nil {
		t.Error("the record of mail in use is gone")
	}
	if getItem(t, client, s.table, "BLOB#"+released, "#") != nil {
		t.Error("the record of unused mail is still there")
	}
	if _, err := s.ForgetBlob(ctx, ""); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("ForgetBlob of no key = %v", err)
	}
}
