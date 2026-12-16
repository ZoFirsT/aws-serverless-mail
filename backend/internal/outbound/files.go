package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// UploadPrefix holds the files users upload to send (#18); the bucket's
// lifecycle deletes them after a day.
const UploadPrefix = "tmp/uploads/"

// UploadRefPrefix marks an attachment's Ref as an upload's ID.
const UploadRefPrefix = "upload:"

// ErrAttachmentGone means a file to send is no longer there: its upload
// expired, or the forwarded message or its part was deleted.
var ErrAttachmentGone = errors.New("outbound: an attachment is no longer there")

// uploadIDPattern is a ULID, the IDs uploads are given.
var uploadIDPattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

// UploadKey is where a user's upload is kept: under the user's ID, so one
// user's ID never reaches another's file.
func UploadKey(userID, id string) string {
	return UploadPrefix + userID + "/" + id
}

// ValidUploadID reports whether id can name an upload.
func ValidUploadID(id string) bool {
	return uploadIDPattern.MatchString(id)
}

// Blobs reads objects of the mail bucket.
type Blobs interface {
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
}

// MessageLookup finds a message of the user's.
type MessageLookup interface {
	GetMessage(ctx context.Context, userID, folder string, uid int64) (*store.Message, error)
}

// S3Files reads the files a message sends from the mail bucket.
type S3Files struct {
	Blobs    Blobs
	Messages MessageLookup
}

// Upload reads one of the user's uploads.
func (f S3Files) Upload(ctx context.Context, userID, id string) ([]byte, error) {
	if !ValidUploadID(id) {
		return nil, invalid("attachment is not an upload")
	}
	body, size, err := f.open(ctx, UploadKey(userID, id))
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	if size > MaxAttachmentBytes {
		return nil, invalid("attachments are over %d MB together", MaxAttachmentBytes>>20)
	}
	data, err := io.ReadAll(io.LimitReader(body, MaxAttachmentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("outbound: read upload: %w", err)
	}
	return data, nil
}

// Forwarded reads the parts of a message of the user's being forwarded.
func (f S3Files) Forwarded(ctx context.Context, userID string, fwd Forward) ([]Attachment, error) {
	msg, err := f.Messages.GetMessage(ctx, userID, fwd.Folder, fwd.UID)
	if err != nil {
		return nil, fmt.Errorf("outbound: look up forwarded message: %w", err)
	}
	if msg == nil || msg.BlobKey == "" {
		return nil, ErrAttachmentGone
	}
	body, _, err := f.open(ctx, msg.BlobKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	parts, err := mailparse.ExtractParts(body, fwd.Parts, MaxAttachmentBytes)
	switch {
	case errors.Is(err, mailparse.ErrNoSuchPart):
		return nil, ErrAttachmentGone
	case errors.Is(err, mailparse.ErrPartsTooLarge):
		return nil, invalid("attachments are over %d MB together", MaxAttachmentBytes>>20)
	case err != nil:
		return nil, fmt.Errorf("outbound: read forwarded message: %w", err)
	}
	files := make([]Attachment, len(parts))
	for i, p := range parts {
		ref := "part:" + fwd.Folder + "/" + strconv.FormatInt(fwd.UID, 10) + "/" + p.Path
		files[i] = Attachment{Filename: p.Filename, ContentType: p.ContentType, Ref: ref, Data: p.Data}
	}
	return files, nil
}

func (f S3Files) open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	body, size, err := f.Blobs.Get(ctx, key)
	var missing *types.NoSuchKey
	switch {
	case errors.As(err, &missing):
		return nil, 0, ErrAttachmentGone
	case err != nil:
		return nil, 0, fmt.Errorf("outbound: read attachment: %w", err)
	}
	return body, size, nil
}
