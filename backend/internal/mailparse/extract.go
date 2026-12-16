package mailparse

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
)

var (
	// ErrNoSuchPart means a message has no attachment at a path asked for.
	ErrNoSuchPart = errors.New("mailparse: no such attachment")
	// ErrPartsTooLarge means the parts asked for are over the limit together.
	ErrPartsTooLarge = errors.New("mailparse: attachments too large")
)

// unnamedFile names an attachment that came without a name.
const unnamedFile = "attachment"

// Part is one attachment of a message, decoded.
type Part struct {
	Path        string
	Filename    string
	ContentType string
	Data        []byte
}

// ExtractParts returns the attachments of a raw message at the given part
// paths (as Parse numbers them), in that order, decoded, with clean names,
// reading at most maxBytes of them together. The text of the message is not
// an attachment (ErrNoSuchPart).
func ExtractParts(r io.Reader, paths []string, maxBytes int64) ([]Part, error) {
	entity, err := message.Read(bufio.NewReader(io.LimitReader(r, maxMessageBytes)))
	if err != nil && !isRecoverable(err) {
		return nil, fmt.Errorf("mailparse: read message: %w", err)
	}
	found := map[string]Part{}
	budget := maxBytes
	visited := 0
	err = entity.Walk(func(path []int, part *message.Entity, err error) error {
		if err != nil && !isRecoverable(err) {
			return err
		}
		if visited++; visited > maxParts || len(path) > maxDepth {
			return ErrTooComplex
		}
		where := partPath(path)
		if !slices.Contains(paths, where) {
			return nil
		}
		p, ok, err := readFilePart(part, where, budget)
		if err != nil || !ok {
			return err
		}
		budget -= int64(len(p.Data))
		found[where] = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]Part, 0, len(paths))
	for _, path := range paths {
		p, ok := found[path]
		if !ok {
			return nil, fmt.Errorf("%w: part %s", ErrNoSuchPart, path)
		}
		out = append(out, p)
	}
	return out, nil
}

// readFilePart reads a leaf that is an attachment; containers and the
// message's text are not (ok false).
func readFilePart(part *message.Entity, path string, budget int64) (Part, bool, error) {
	mediaType, params, _ := part.Header.ContentType()
	if strings.HasPrefix(mediaType, "multipart/") && params["boundary"] != "" {
		return Part{}, false, nil
	}
	if mediaType == "" {
		mediaType = defaultMediaType
	}
	disposition, _, _ := part.Header.ContentDisposition()
	rawName, _ := (&mail.AttachmentHeader{Header: part.Header}).Filename()
	if disposition != "attachment" && rawName == "" && (mediaType == "text/plain" || mediaType == "text/html") {
		return Part{}, false, nil
	}
	data, err := io.ReadAll(io.LimitReader(part.Body, budget+1))
	if err != nil {
		return Part{}, false, fmt.Errorf("mailparse: read part %s: %w", path, err)
	}
	if int64(len(data)) > budget {
		return Part{}, false, ErrPartsTooLarge
	}
	name := cleanFilename(rawName)
	if name == "" {
		name = unnamedFile
	}
	return Part{Path: path, Filename: name, ContentType: strings.ToLower(mediaType), Data: data}, true, nil
}
