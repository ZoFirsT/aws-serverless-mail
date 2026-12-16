package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const uploadID = "01JFQ8Z5T3E6V9W2X4Y7A1B0CD"

// fakeBlobs answers Get from a map, as S3 does: a missing key is NoSuchKey.
type fakeBlobs map[string]string

func (b fakeBlobs) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	body, ok := b[key]
	if !ok {
		return nil, 0, fmt.Errorf("s3 get %s: %w", key, &types.NoSuchKey{})
	}
	return io.NopCloser(strings.NewReader(body)), int64(len(body)), nil
}

type fakeMessages map[string]*store.Message

func (m fakeMessages) GetMessage(_ context.Context, userID, folder string, uid int64) (*store.Message, error) {
	return m[fmt.Sprintf("%s/%s/%d", userID, folder, uid)], nil
}

const forwarded = "From: a@example.com\r\nSubject: files\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=b1\r\n\r\n" +
	"--b1\r\nContent-Type: text/plain\r\n\r\nSee attached.\r\n" +
	"--b1\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"report.pdf\"\r\n\r\n%PDF\r\n" +
	"--b1--\r\n"

func newFiles() S3Files {
	return S3Files{
		Blobs: fakeBlobs{
			UploadKey("u-hello", uploadID): "file bytes",
			"inbound/m1":                   forwarded,
		},
		Messages: fakeMessages{"u-hello/inbox/7": {BlobKey: "inbound/m1"}},
	}
}

func TestUpload_ReadsTheUsersOwnUpload(t *testing.T) {
	data, err := newFiles().Upload(context.Background(), "u-hello", uploadID, MaxAttachmentBytes)

	if err != nil || string(data) != "file bytes" {
		t.Errorf("Upload = %q, %v", data, err)
	}
	// Another user's upload is not found under their own name.
	if _, err := newFiles().Upload(context.Background(), "u-other", uploadID, MaxAttachmentBytes); !errors.Is(err, ErrAttachmentGone) {
		t.Errorf("Upload by another user = %v, want ErrAttachmentGone", err)
	}
}

func TestUpload_RefusesIDsThatAreNotUploads(t *testing.T) {
	for _, id := range []string{"", "../x", "01JFILE000000000000000000/", "u-hello/" + uploadID} {
		if _, err := newFiles().Upload(context.Background(), "u-hello", id, MaxAttachmentBytes); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("Upload(%q) = %v, want ErrInvalidMessage", id, err)
		}
	}
}

func TestForwarded_ReadsTheOriginalsAttachments(t *testing.T) {
	files, err := newFiles().Forwarded(context.Background(), "u-hello", Forward{Folder: "inbox", UID: 7, Parts: []string{"2"}}, MaxAttachmentBytes)

	if err != nil || len(files) != 1 {
		t.Fatalf("Forwarded = %+v, %v", files, err)
	}
	if f := files[0]; f.Filename != "report.pdf" || f.ContentType != "application/pdf" || string(f.Data) != "%PDF" || f.Ref != "part:inbox/7/2" {
		t.Errorf("file = %+v", f)
	}
}

func TestForwarded_SaysWhenTheOriginalOrItsPartIsGone(t *testing.T) {
	for _, fwd := range []Forward{
		{Folder: "inbox", UID: 8, Parts: []string{"2"}},
		{Folder: "inbox", UID: 7, Parts: []string{"5"}},
	} {
		if _, err := newFiles().Forwarded(context.Background(), "u-hello", fwd, MaxAttachmentBytes); !errors.Is(err, ErrAttachmentGone) {
			t.Errorf("Forwarded(%+v) = %v, want ErrAttachmentGone", fwd, err)
		}
	}
}

func TestUpload_StopsAtTheBudgetLeft(t *testing.T) {
	if _, err := newFiles().Upload(context.Background(), "u-hello", uploadID, 4); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("Upload over the budget = %v, want ErrInvalidMessage", err)
	}
	if _, err := newFiles().Forwarded(context.Background(), "u-hello", Forward{Folder: "inbox", UID: 7, Parts: []string{"2"}}, 2); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("Forwarded over the budget = %v, want ErrInvalidMessage", err)
	}
}

type deniedBlobs struct{}

func (deniedBlobs) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	return nil, 0, fmt.Errorf("s3 get %s: %w", key, &smithy.GenericAPIError{Code: "AccessDenied"})
}

// Without ListBucket, S3 answers a missing key with AccessDenied.
func TestUpload_AMissingFileIsGoneEvenWhenS3SaysDenied(t *testing.T) {
	files := S3Files{Blobs: deniedBlobs{}}

	if _, err := files.Upload(context.Background(), "u-hello", uploadID, MaxAttachmentBytes); !errors.Is(err, ErrAttachmentGone) {
		t.Errorf("Upload = %v, want ErrAttachmentGone", err)
	}
}

func TestForwarded_SendsAnAttachedMessageAsAFile(t *testing.T) {
	raw := strings.Replace(forwarded, "Content-Type: application/pdf", "Content-Type: message/rfc822", 1)
	files := S3Files{Blobs: fakeBlobs{"inbound/m1": raw}, Messages: fakeMessages{"u-hello/inbox/7": {BlobKey: "inbound/m1"}}}

	got, err := files.Forwarded(context.Background(), "u-hello", Forward{Folder: "inbox", UID: 7, Parts: []string{"2"}}, MaxAttachmentBytes)

	if err != nil || len(got) != 1 || got[0].ContentType != "application/octet-stream" {
		t.Errorf("Forwarded = %+v, %v; want the message as application/octet-stream", got, err)
	}
}

type badKeyMessages struct{}

func (badKeyMessages) GetMessage(context.Context, string, string, int64) (*store.Message, error) {
	return nil, store.ErrInvalidKey
}

func TestForwarded_AFolderThatCannotBeIsABadRequest(t *testing.T) {
	files := S3Files{Blobs: fakeBlobs{}, Messages: badKeyMessages{}}

	if _, err := files.Forwarded(context.Background(), "u-hello", Forward{Folder: "x", UID: 1, Parts: []string{"2"}}, 10); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("Forwarded = %v, want ErrInvalidMessage", err)
	}
}
