package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
)

const (
	// uploadTTL is how long a signed upload link works; the file itself
	// stays a day (the bucket's lifecycle of tmp/).
	uploadTTL = 15 * time.Minute
	// maxUploadRequestBytes is ample for a file's name, type and size.
	maxUploadRequestBytes = 4 << 10
)

// Uploads lets a user upload a file to send (#18).
type Uploads interface {
	Start(ctx context.Context, userID string, req UploadRequest) (Upload, error)
}

// UploadRequest describes the file a user is about to upload.
type UploadRequest struct {
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
}

// Upload is where to put the file: a PUT to URL with Headers, before
// ExpiresAt. ID names it in a send.
type Upload struct {
	ID        string            `json:"id"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt time.Time         `json:"expiresAt"`
}

// PutPresigner signs upload links.
type PutPresigner interface {
	PresignPutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error)
}

// S3Uploads signs PUTs of one file each into the user's own uploads. The
// signature covers the size and type, so the file put is the one checked.
type S3Uploads struct {
	Presigner PutPresigner
	Bucket    string
	NewID     func() string
	Now       func() time.Time
}

// Start implements Uploads.
func (u S3Uploads) Start(ctx context.Context, userID string, req UploadRequest) (Upload, error) {
	if err := outbound.CheckAttachment(req.Filename, req.ContentType); err != nil {
		return Upload{}, err
	}
	if req.Size < 1 || req.Size > outbound.MaxAttachmentBytes {
		return Upload{}, fmt.Errorf("%w: a file is 1 byte to %d MB", outbound.ErrInvalidMessage, outbound.MaxAttachmentBytes>>20)
	}
	id := u.NewID()
	signed, err := u.Presigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(u.Bucket),
		Key:           aws.String(outbound.UploadKey(userID, id)),
		ContentLength: aws.Int64(req.Size),
		ContentType:   aws.String(req.ContentType),
	}, s3.WithPresignExpires(uploadTTL))
	if err != nil {
		return Upload{}, fmt.Errorf("api: presign upload: %w", err)
	}
	return Upload{
		ID: id, URL: signed.URL, Headers: map[string]string{"Content-Type": req.ContentType},
		ExpiresAt: u.Now().UTC().Add(uploadTTL),
	}, nil
}

// startUpload answers where to upload a file the user is attaching.
func (s Server) startUpload(w http.ResponseWriter, r *http.Request) {
	var req UploadRequest
	if !readBodyUpTo(w, r, &req, maxUploadRequestBytes) {
		return
	}
	upload, err := s.Uploads.Start(r.Context(), principalFrom(r.Context()).UserID, req)
	if errors.Is(err, outbound.ErrInvalidMessage) {
		writeError(w, http.StatusBadRequest, "bad_request", strings.TrimPrefix(err.Error(), "outbound: "))
		return
	}
	if err != nil {
		s.Log.ErrorContext(r.Context(), "upload not started", "requestId", RequestIDFrom(r.Context()),
			"userId", principalFrom(r.Context()).UserID, "error", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "the file cannot be uploaded now; try again")
		return
	}
	writeJSON(w, http.StatusCreated, envelope{Data: upload})
}
