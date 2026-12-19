package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
)

const parsedWithFiles = `{"subject":"alice-1","text":"hello","attachments":[` +
	`{"part":"2","filename":"report.pdf","contentType":"application/pdf","size":4},` +
	`{"part":"3","filename":"รายงาน \"Q3\".xlsx","contentType":"text/html","size":2}]}`

type fakeParts struct {
	asked []mailparse.Attachment
	keys  []string
	err   error
}

func (f *fakeParts) PresignPart(_ context.Context, blobKey string, part mailparse.Attachment) (string, error) {
	f.asked = append(f.asked, part)
	f.keys = append(f.keys, blobKey)
	if f.err != nil {
		return "", f.err
	}
	return "https://bucket.example/part?sig=x", nil
}

func partsFixture() (*fakeParts, http.Handler) {
	return partsFixtureOf(newFixture())
}

func partsFixtureOf(f *fixture) (*fakeParts, http.Handler) {
	f.blobs.parsed["parsed/ses-alice-1.json"] = parsedWithFiles
	parts := &fakeParts{}
	h := Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Mailbox: f.mailbox, Blobs: f.blobs, Parts: parts,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
	return parts, h
}

func getPart(t *testing.T, h http.Handler, path, sub string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req = req.WithContext(WithClaims(req.Context(), accessClaims(sub)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPart_GivesALinkToAnAttachmentTheMessageLists(t *testing.T) {
	parts, h := partsFixture()

	rec := getPart(t, h, "/api/messages/inbox/1/parts/2", "sub-alice")

	data, _ := decode(t, rec)["data"].(map[string]any)
	if rec.Code != http.StatusOK || data["url"] != "https://bucket.example/part?sig=x" || data["expiresIn"] != float64(300) {
		t.Fatalf("got %d %v", rec.Code, data)
	}
	if len(parts.asked) != 1 || parts.asked[0].Filename != "report.pdf" || parts.keys[0] != "inbound/ses-alice-1" {
		t.Errorf("asked %+v for %v", parts.asked, parts.keys)
	}
}

func TestPart_OnlyListedPartsOfTheUsersOwnMessages(t *testing.T) {
	parts, h := partsFixture()
	for path, sub := range map[string]string{
		"/api/messages/inbox/1/parts/1": "sub-alice", // the text, not a file
		"/api/messages/inbox/1/parts/9": "sub-alice",
		"/api/messages/inbox/2/parts/2": "sub-bob", // alice's message
		"/api/messages/inbox/1/parts/x": "sub-alice",
	} {
		if rec := getPart(t, h, path, sub); rec.Code != http.StatusNotFound {
			t.Errorf("%s as %s: status %d, want 404", path, sub, rec.Code)
		}
	}
	if len(parts.asked) != 0 {
		t.Errorf("asked %+v, want nothing", parts.asked)
	}
}

func TestPart_SaysWhenThePartCannotBeRead(t *testing.T) {
	parts, h := partsFixture()
	parts.err = mailparse.ErrNoSuchPart
	if rec := getPart(t, h, "/api/messages/inbox/1/parts/2", "sub-alice"); rec.Code != http.StatusNotFound {
		t.Errorf("missing part: status %d, want 404", rec.Code)
	}
	parts.err = errors.New("s3 down")
	if rec := getPart(t, h, "/api/messages/inbox/1/parts/2", "sub-alice"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("S3 down: status %d, want 503", rec.Code)
	}
}

// fakeObjects is S3 for S3Parts: a map of keys, a missing one AccessDenied.
type fakeObjects struct {
	objects map[string]string
	puts    []string
	putType string
}

func (f *fakeObjects) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	body, ok := f.objects[*in.Key]
	if !ok {
		return nil, &smithy.GenericAPIError{Code: "AccessDenied"}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(body)), ContentLength: aws.Int64(int64(len(body)))}, nil
}

func (f *fakeObjects) HeadObject(_ context.Context, in *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	if _, ok := f.objects[*in.Key]; !ok {
		return nil, &types.NotFound{}
	}
	return &s3.HeadObjectOutput{}, nil
}

func (f *fakeObjects) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(in.Body); err != nil {
		return nil, err
	}
	f.objects[*in.Key] = buf.String()
	f.puts = append(f.puts, *in.Key)
	f.putType = aws.ToString(in.ContentType)
	return &s3.PutObjectOutput{}, nil
}

type recordingPresigner struct{ in *s3.GetObjectInput }

func (p *recordingPresigner) PresignGetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error) {
	p.in = in
	return &v4.PresignedHTTPRequest{URL: "https://bucket.example/" + *in.Key + "?sig=x"}, nil
}

const rawWithFile = "From: a@example.com\r\nSubject: files\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=b1\r\n\r\n" +
	"--b1\r\nContent-Type: text/plain\r\n\r\nSee attached.\r\n" +
	"--b1\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"report.pdf\"\r\n\r\n%PDF\r\n" +
	"--b1--\r\n"

func TestS3Parts_ExtractsOnceThenServesTheCopy(t *testing.T) {
	objects := &fakeObjects{objects: map[string]string{"inbound/m1": rawWithFile}}
	presigner := &recordingPresigner{}
	parts := S3Parts{Client: objects, Presigner: presigner, Bucket: "mail-bucket"}
	file := mailparse.Attachment{PartPath: "2", Filename: "report.pdf", ContentType: "application/pdf"}

	for range 2 {
		if _, err := parts.PresignPart(context.Background(), "inbound/m1", file); err != nil {
			t.Fatalf("PresignPart: %v", err)
		}
	}

	if len(objects.puts) != 1 || !strings.HasPrefix(objects.puts[0], "tmp/attachments/") || !strings.HasSuffix(objects.puts[0], "/2") {
		t.Fatalf("puts = %v, want one copy under tmp/attachments/", objects.puts)
	}
	if objects.objects[objects.puts[0]] != "%PDF" || objects.putType != "application/octet-stream" {
		t.Errorf("copy = %q as %q", objects.objects[objects.puts[0]], objects.putType)
	}
	if aws.ToString(presigner.in.Key) != objects.puts[0] || aws.ToString(presigner.in.ResponseContentType) != "application/pdf" ||
		aws.ToString(presigner.in.ResponseContentDisposition) != `attachment; filename="report.pdf"; filename*=UTF-8''report.pdf` {
		t.Errorf("presigned %+v", presigner.in)
	}
}

func TestS3Parts_DownloadsEveryFileAsAFile(t *testing.T) {
	objects := &fakeObjects{objects: map[string]string{"inbound/m1": rawWithFile}}
	presigner := &recordingPresigner{}
	parts := S3Parts{Client: objects, Presigner: presigner, Bucket: "mail-bucket"}
	// A page or a script is never shown by the browser: it downloads, as plain bytes.
	file := mailparse.Attachment{PartPath: "2", Filename: "รายงาน \"Q3\".html", ContentType: "text/html"}

	if _, err := parts.PresignPart(context.Background(), "inbound/m1", file); err != nil {
		t.Fatalf("PresignPart: %v", err)
	}

	disposition := aws.ToString(presigner.in.ResponseContentDisposition)
	want := fmt.Sprintf(`attachment; filename="______ _Q3_.html"; filename*=UTF-8''%s`, url.PathEscape(`รายงาน "Q3".html`))
	if disposition != want || aws.ToString(presigner.in.ResponseContentType) != "application/octet-stream" {
		t.Errorf("disposition %q (want %q), type %q", disposition, want, aws.ToString(presigner.in.ResponseContentType))
	}
}

func TestS3Parts_AMissingPartIsNotFound(t *testing.T) {
	objects := &fakeObjects{objects: map[string]string{"inbound/m1": rawWithFile}}
	parts := S3Parts{Client: objects, Presigner: &recordingPresigner{}, Bucket: "mail-bucket"}

	_, err := parts.PresignPart(context.Background(), "inbound/m1", mailparse.Attachment{PartPath: "7", Filename: "x", ContentType: "text/plain"})

	if !errors.Is(err, mailparse.ErrNoSuchPart) {
		t.Errorf("PresignPart = %v, want ErrNoSuchPart", err)
	}
}

func TestPart_AFileTooLargeOrComplexIsNotWorthRetrying(t *testing.T) {
	parts, h := partsFixture()
	for _, err := range []error{mailparse.ErrPartsTooLarge, mailparse.ErrTooComplex} {
		parts.err = err

		rec := getPart(t, h, "/api/messages/inbox/1/parts/2", "sub-alice")

		if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "cannot_extract" {
			t.Errorf("%v: status %d, body %s; want 422 cannot_extract", err, rec.Code, rec.Body)
		}
	}
}

func TestS3Parts_AMessageThatIsGoneIsNotFound(t *testing.T) {
	parts := S3Parts{Client: &fakeObjects{objects: map[string]string{}}, Presigner: &recordingPresigner{}, Bucket: "mail-bucket"}

	_, err := parts.PresignPart(context.Background(), "inbound/gone", mailparse.Attachment{PartPath: "2", Filename: "a", ContentType: "text/plain"})

	if !errors.Is(err, mailparse.ErrNoSuchPart) {
		t.Errorf("PresignPart = %v, want ErrNoSuchPart", err)
	}
}

func TestS3Parts_NeverBuildsAKeyFromAStrangePath(t *testing.T) {
	objects := &fakeObjects{objects: map[string]string{"inbound/m1": rawWithFile}}
	parts := S3Parts{Client: objects, Presigner: &recordingPresigner{}, Bucket: "mail-bucket"}
	for _, path := range []string{"../x", "2/../../inbound/m1", "", "2.x"} {
		if _, err := parts.PresignPart(context.Background(), "inbound/m1", mailparse.Attachment{PartPath: path}); !errors.Is(err, mailparse.ErrNoSuchPart) {
			t.Errorf("PresignPart(%q) = %v, want ErrNoSuchPart", path, err)
		}
	}
	if len(objects.puts) != 0 {
		t.Errorf("puts = %v, want none", objects.puts)
	}
}

func TestAttachmentDisposition_EncodesEveryNameSafely(t *testing.T) {
	for name, want := range map[string]string{
		"report.pdf":        `attachment; filename="report.pdf"; filename*=UTF-8''report.pdf`,
		"a b'(1)*;x=%.txt":  `attachment; filename="a b'(1)*;x=_.txt"; filename*=UTF-8''a%20b%27%281%29%2A%3Bx%3D%25.txt`,
		"line\r\nbreak.txt": `attachment; filename="line__break.txt"; filename*=UTF-8''line%0D%0Abreak.txt`,
		"ไฟล์.pdf":          `attachment; filename="____.pdf"; filename*=UTF-8''%E0%B9%84%E0%B8%9F%E0%B8%A5%E0%B9%8C.pdf`,
		"":                  `attachment; filename="attachment"; filename*=UTF-8''attachment`,
	} {
		if got := attachmentDisposition(name); got != want {
			t.Errorf("attachmentDisposition(%q) =\n %s\nwant\n %s", name, got, want)
		}
	}
}

func TestServedType_KeepsOnlyTypesThatCannotRun(t *testing.T) {
	for in, want := range map[string]string{
		"application/pdf": "application/pdf", "image/png": "image/png", "image/jpg": "image/jpg", "text/csv": "text/csv",
		"text/html": genericFileType, "image/svg+xml": genericFileType, "application/vnd.foo+xml": genericFileType,
		"video/mp4": genericFileType, "text/plain\n": genericFileType,
	} {
		if got := servedType(in); got != want {
			t.Errorf("servedType(%q) = %q, want %q", in, got, want)
		}
	}
}

// A link outlives the cached principal, so a suspended user gets no new one,
// while the messages already allowed stay readable until the cache expires.
func TestLinks_ReadThePrincipalAgain(t *testing.T) {
	f := newFixture()
	parts, h := partsFixtureOf(f)
	if rec := getPart(t, h, "/api/messages/inbox/1", "sub-alice"); rec.Code != http.StatusOK {
		t.Fatalf("message before the suspension = %d", rec.Code)
	}
	f.dir.principals["sub-alice"].Status = auth.StatusSuspended

	if rec := getPart(t, h, "/api/messages/inbox/1", "sub-alice"); rec.Code != http.StatusOK {
		t.Errorf("a cached read = %d, want 200 until the cache expires", rec.Code)
	}
	for _, path := range []string{"/api/messages/inbox/1/parts/2", "/api/messages/inbox/1/raw"} {
		if rec := getPart(t, h, path, "sub-alice"); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s after the suspension = %d, want 403", path, rec.Code)
		}
	}
	if len(parts.asked) != 0 {
		t.Errorf("links made for %+v, want none", parts.asked)
	}
}
