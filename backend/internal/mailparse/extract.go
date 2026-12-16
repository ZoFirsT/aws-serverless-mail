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

// Part is one attachment of a message, decoded. Charset is "utf-8" when
// the part named a charset: its text was converted to UTF-8 on reading.
type Part struct {
	Path        string
	Filename    string
	ContentType string
	Charset     string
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
	var roles bodyRoles
	var partErr error
	err = entity.Walk(func(path []int, part *message.Entity, err error) error {
		if err != nil && !isRecoverable(err) {
			return err
		}
		if visited++; visited > maxParts || len(path) > maxDepth {
			return ErrTooComplex
		}
		if isContainer(part) {
			return nil
		}
		// Every leaf takes its role in order, so the text is the text Parse found.
		mediaType, isBody := roles.leaf(part)
		where := partPath(path)
		if isBody || !slices.Contains(paths, where) {
			return nil
		}
		p, err := readFilePart(part, where, mediaType, budget)
		if err != nil {
			partErr = err
			return err
		}
		budget -= int64(len(p.Data))
		found[where] = p
		return nil
	})
	switch {
	case partErr != nil:
		return nil, partErr
	case errors.Is(err, ErrTooComplex):
		return nil, err
	}
	// Otherwise the structure may have ended early, as Parse allows: the
	// parts found before it are there.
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

// readFilePart reads an attachment leaf, within budget.
func readFilePart(part *message.Entity, path, mediaType string, budget int64) (Part, error) {
	data, err := io.ReadAll(io.LimitReader(part.Body, budget+1))
	if err != nil {
		return Part{}, fmt.Errorf("mailparse: read part %s: %w", path, err)
	}
	if int64(len(data)) > budget {
		return Part{}, ErrPartsTooLarge
	}
	rawName, _ := (&mail.AttachmentHeader{Header: part.Header}).Filename()
	name := cleanFilename(rawName)
	if name == "" {
		name = unnamedFile
	}
	p := Part{Path: path, Filename: name, ContentType: strings.ToLower(mediaType), Data: data}
	if _, params, _ := part.Header.ContentType(); params["charset"] != "" {
		p.Charset = "utf-8"
	}
	return p, nil
}
