package janitor

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type fakeS3 struct {
	pages   []*s3.ListObjectsV2Output
	lists   []s3.ListObjectsV2Input
	deletes []s3.DeleteObjectsInput
	out     s3.DeleteObjectsOutput
	err     error
}

func (f *fakeS3) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	f.lists = append(f.lists, *in)
	if f.err != nil {
		return nil, f.err
	}
	return f.pages[len(f.lists)-1], nil
}

func (f *fakeS3) DeleteObjects(_ context.Context, in *s3.DeleteObjectsInput, _ ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error) {
	f.deletes = append(f.deletes, *in)
	return &f.out, f.err
}

func TestS3Bucket_ListsEveryPage(t *testing.T) {
	at := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	client := &fakeS3{pages: []*s3.ListObjectsV2Output{
		{Contents: []types.Object{{Key: aws.String("inbound/a"), LastModified: &at}}, IsTruncated: aws.Bool(true), NextContinuationToken: aws.String("next")},
		{Contents: []types.Object{{Key: aws.String("inbound/b"), LastModified: &at}}},
	}}
	var got []Object

	err := S3Bucket{Client: client, Name: "store"}.List(context.Background(), "inbound/", func(page []Object) error {
		got = append(got, page...)
		return nil
	})

	if err != nil || !reflect.DeepEqual(got, []Object{{"inbound/a", at}, {"inbound/b", at}}) {
		t.Errorf("List = %v, %v", got, err)
	}
	if aws.ToString(client.lists[0].Bucket) != "store" || aws.ToString(client.lists[0].Prefix) != "inbound/" || aws.ToString(client.lists[1].ContinuationToken) != "next" {
		t.Errorf("asked %+v", client.lists)
	}

	stop := errors.New("stop")
	client.lists = nil
	if err := (S3Bucket{Client: client}).List(context.Background(), "", func([]Object) error { return stop }); !errors.Is(err, stop) || len(client.lists) != 1 {
		t.Errorf("List = %v after %d pages, want it ended by the visitor", err, len(client.lists))
	}
	client.err = errors.New("down")
	if err := (S3Bucket{Client: client}).List(context.Background(), "", nil); !errors.Is(err, client.err) {
		t.Errorf("List = %v", err)
	}
}

func TestS3Bucket_DeletesAndReportsWhatFailed(t *testing.T) {
	client := &fakeS3{}
	bucket := S3Bucket{Client: client, Name: "store"}
	if err := bucket.Delete(context.Background(), nil); err != nil || len(client.deletes) != 0 {
		t.Errorf("deleting nothing: %v, %d requests", err, len(client.deletes))
	}

	if err := bucket.Delete(context.Background(), []string{"inbound/a", "parsed/a.json"}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	in := client.deletes[0]
	if aws.ToString(in.Bucket) != "store" || len(in.Delete.Objects) != 2 || aws.ToString(in.Delete.Objects[1].Key) != "parsed/a.json" || in.Delete.Objects[0].VersionId != nil {
		t.Errorf("asked %+v", in.Delete)
	}

	client.out.Errors = []types.Error{{Key: aws.String("inbound/a"), Code: aws.String("AccessDenied"), Message: aws.String("arn:aws:iam::111122223333:role/x")}}
	if err := bucket.Delete(context.Background(), []string{"inbound/a"}); err == nil || !strings.Contains(err.Error(), "AccessDenied") || strings.Contains(err.Error(), "arn:") {
		t.Errorf("Delete = %v, want the code and not the message", err)
	}
	client.err = errors.New("down")
	if err := bucket.Delete(context.Background(), []string{"inbound/a"}); !errors.Is(err, client.err) {
		t.Errorf("Delete = %v", err)
	}
}
