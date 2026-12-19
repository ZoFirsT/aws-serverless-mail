package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
)

const (
	// partCachePrefix keeps extracted attachments a day (the tmp/ lifecycle),
	// so a file downloaded again is not extracted again (ADR-005).
	partCachePrefix = "tmp/attachments/"
	// maxPartBytes is the largest message the platform takes in.
	maxPartBytes = 40 << 20
	// cacheNameBytes of the blob key's hash name its cached parts.
	cacheNameBytes = 16
	// genericFileType is served for any type a browser might show or run.
	genericFileType = "application/octet-stream"
)

var (
	// keptTypes are served as they are: none of them is a page or a script,
	// or a format a browser parses as markup. The webmail shows the images
	// among them inside a message (web/src/mail/inlineImages.ts).
	keptTypes = regexp.MustCompile(`^(application/pdf|image/(png|jpe?g|gif|webp)|text/(plain|csv))$`)
	// partPathPattern is a part path as Parse writes it; nothing else names
	// a cached copy.
	partPathPattern = regexp.MustCompile(`^[1-9][0-9]{0,3}(\.[1-9][0-9]{0,3}){0,9}$`)
)

// Parts serves a message's attachments for download (#85).
type Parts interface {
	PresignPart(ctx context.Context, blobKey string, part mailparse.Attachment) (string, error)
}

// PartObjects is the part of the S3 client S3Parts uses.
type PartObjects interface {
	S3API
	HeadObject(ctx context.Context, in *s3.HeadObjectInput, opts ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

// S3Parts extracts an attachment from a raw message once, keeps the copy in
// tmp/attachments/, and signs a short-lived link that downloads it.
type S3Parts struct {
	Client    PartObjects
	Presigner Presigner
	Bucket    string
}

// PresignPart implements Parts.
func (p S3Parts) PresignPart(ctx context.Context, blobKey string, part mailparse.Attachment) (string, error) {
	if !partPathPattern.MatchString(part.PartPath) {
		return "", mailparse.ErrNoSuchPart
	}
	sum := sha256.Sum256([]byte(blobKey))
	key := partCachePrefix + hex.EncodeToString(sum[:cacheNameBytes]) + "/" + part.PartPath
	cached, err := p.exists(ctx, key)
	if err != nil {
		return "", err
	}
	if !cached {
		if err := p.extract(ctx, blobKey, part.PartPath, key); err != nil {
			return "", err
		}
	}
	req, err := p.Presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     aws.String(p.Bucket),
		Key:                        aws.String(key),
		ResponseContentType:        aws.String(servedType(part.ContentType)),
		ResponseContentDisposition: aws.String(attachmentDisposition(part.Filename)),
	}, s3.WithPresignExpires(downloadTTL))
	if err != nil {
		return "", fmt.Errorf("api: presign part: %w", err)
	}
	return req.URL, nil
}

// exists reports whether the copy is there. Without ListBucket, S3 answers a
// missing key with 403, which means the same here.
func (p S3Parts) exists(ctx context.Context, key string) (bool, error) {
	_, err := p.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(p.Bucket), Key: aws.String(key)})
	switch {
	case err == nil:
		return true, nil
	case isMissing(err):
		return false, nil
	default:
		return false, fmt.Errorf("api: look for part copy: %w", err)
	}
}

// isMissing reports S3's answers for a key that is not there; without
// ListBucket, which this role has not, that is 403 too.
func isMissing(err error) bool {
	var noKey *types.NoSuchKey
	var notFound *types.NotFound
	var apiErr smithy.APIError
	return errors.As(err, &noKey) || errors.As(err, &notFound) ||
		errors.As(err, &apiErr) && (apiErr.ErrorCode() == "Forbidden" || apiErr.ErrorCode() == "AccessDenied")
}

func (p S3Parts) extract(ctx context.Context, blobKey, path, key string) error {
	out, err := p.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(p.Bucket), Key: aws.String(blobKey)})
	if isMissing(err) {
		return mailparse.ErrNoSuchPart
	}
	if err != nil {
		return fmt.Errorf("api: read message for part: %w", err)
	}
	defer func() { _ = out.Body.Close() }()
	parts, err := mailparse.ExtractParts(out.Body, []string{path}, maxPartBytes)
	if err != nil {
		return err
	}
	_, err = p.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(p.Bucket), Key: aws.String(key), Body: bytes.NewReader(parts[0].Data),
		ContentType: aws.String(genericFileType),
	})
	if err != nil {
		return fmt.Errorf("api: keep part copy: %w", err)
	}
	return nil
}

func servedType(contentType string) string {
	if keptTypes.MatchString(contentType) {
		return contentType
	}
	return genericFileType
}

// attachmentDisposition always downloads, never shows, and names the file in
// UTF-8 (RFC 6266), with an ASCII name for old clients.
func attachmentDisposition(filename string) string {
	if filename == "" {
		filename = "attachment"
	}
	ascii := strings.Map(func(r rune) rune {
		// Some clients percent-decode the plain name, so % goes too.
		if r < ' ' || r > '~' || r == '"' || r == '\\' || r == '%' {
			return '_'
		}
		return r
	}, filename)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, encodeExtValue(filename))
}

// encodeExtValue percent-encodes every byte that is not an RFC 5987
// attr-char.
func encodeExtValue(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if isAttrChar(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isAttrChar(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}

// part answers a link to one of the message's attachments, as raw does.
func (s Server) part(w http.ResponseWriter, r *http.Request) {
	m, ok := s.findMessage(w, r)
	if !ok {
		return
	}
	file, found := s.listedPart(w, r, m.SESMessageID, r.PathValue("part"))
	if !found {
		return
	}
	link, err := s.Parts.PresignPart(r.Context(), m.BlobKey, file)
	switch {
	case errors.Is(err, mailparse.ErrNoSuchPart):
		writeError(w, http.StatusNotFound, "not_found", "no such attachment")
		return
	case errors.Is(err, mailparse.ErrPartsTooLarge), errors.Is(err, mailparse.ErrTooComplex):
		// The same every time: a retry would only read the message again.
		writeError(w, http.StatusUnprocessableEntity, "cannot_extract", "this attachment cannot be taken out of the message; download the original instead")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: map[string]any{"url": link, "expiresIn": int(downloadTTL.Seconds())}})
}

// listedPart finds an attachment the parsed message lists, or answers 404.
func (s Server) listedPart(w http.ResponseWriter, r *http.Request, sesMessageID, path string) (mailparse.Attachment, bool) {
	body, err := s.Blobs.ReadParsed(r.Context(), "parsed/"+sesMessageID+".json")
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrTooLarge) {
		s.fail(w, r, err)
		return mailparse.Attachment{}, false
	}
	var parsed struct {
		Attachments []mailparse.Attachment `json:"attachments"`
	}
	if err == nil {
		if err := json.Unmarshal(body, &parsed); err != nil {
			s.fail(w, r, fmt.Errorf("api: parsed message is not valid JSON: %w", err))
			return mailparse.Attachment{}, false
		}
	}
	for _, a := range parsed.Attachments {
		if a.PartPath == path {
			return a, true
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "no such attachment")
	return mailparse.Attachment{}, false
}
