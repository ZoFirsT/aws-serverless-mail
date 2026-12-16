package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// UploadPrefix holds the files users upload to send (#18); the bucket's
// lifecycle deletes them after a day.
const UploadPrefix = "tmp/uploads/"

// genericType is what a file goes as when its own type cannot.
const genericType = "application/octet-stream"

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
func (f S3Files) Upload(ctx context.Context, userID, id string, budget int64) ([]byte, error) {
	if !ValidUploadID(id) {
		return nil, invalid("attachment is not an upload")
	}
	body, size, err := f.open(ctx, UploadKey(userID, id))
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	if size > budget {
		return nil, tooLarge()
	}
	data, err := io.ReadAll(io.LimitReader(body, budget+1))
	if err != nil {
		return nil, fmt.Errorf("outbound: read upload: %w", err)
	}
	if int64(len(data)) > budget {
		return nil, tooLarge()
	}
	return data, nil
}

// Forwarded reads the parts of a message of the user's being forwarded.
func (f S3Files) Forwarded(ctx context.Context, userID string, fwd Forward, budget int64) ([]Attachment, error) {
	msg, err := f.Messages.GetMessage(ctx, userID, fwd.Folder, fwd.UID)
	if errors.Is(err, store.ErrInvalidKey) {
		return nil, invalid("forwarded message is not a message")
	}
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
	parts, err := mailparse.ExtractParts(body, fwd.Parts, budget)
	switch {
	case errors.Is(err, mailparse.ErrNoSuchPart):
		return nil, ErrAttachmentGone
	case errors.Is(err, mailparse.ErrPartsTooLarge):
		return nil, tooLarge()
	case err != nil:
		return nil, fmt.Errorf("outbound: read forwarded message: %w", err)
	}
	files := make([]Attachment, len(parts))
	for i, p := range parts {
		ref := "part:" + fwd.Folder + "/" + strconv.FormatInt(fwd.UID, 10) + "/" + p.Path
		contentType := p.ContentType
		if holdsParts(contentType) {
			// A message attached to the original goes on as a file.
			contentType = genericType
		}
		files[i] = Attachment{Filename: p.Filename, ContentType: contentType, Charset: p.Charset, Ref: ref, Data: p.Data}
	}
	return files, nil
}

func tooLarge() error {
	return invalid("attachments are over %d MB together", MaxAttachmentBytes>>20)
}

func (f S3Files) open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	body, size, err := f.Blobs.Get(ctx, key)
	var missing *types.NoSuchKey
	var apiErr smithy.APIError
	switch {
	// Without ListBucket, which this role need not have, S3 answers a
	// missing key with AccessDenied; these keys are all the role's to read.
	case errors.As(err, &missing), errors.As(err, &apiErr) && apiErr.ErrorCode() == "AccessDenied":
		return nil, 0, ErrAttachmentGone
	case err != nil:
		return nil, 0, fmt.Errorf("outbound: read attachment: %w", err)
	}
	return body, size, nil
}
