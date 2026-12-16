package outbound

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// MaxAttachments caps the files of one message.
	MaxAttachments = 20
	// MaxAttachmentBytes caps the files of one message together (#18). In
	// base64 they grow by a third, which keeps the whole message under the
	// 40 MB SES (API v2) sends.
	MaxAttachmentBytes = 25 << 20
	// maxFilenameBytes is what most file systems allow.
	maxFilenameBytes = 255
	maxForwardParts  = MaxAttachments
)

// Attachment is a file sent with a message. Ref names where it came from (an
// upload, or a part of a forwarded message) and stands for its data in the
// message's fingerprint; Data is filled in just before the message is built.
type Attachment struct {
	Filename    string
	ContentType string
	// Charset is set on text whose charset must be declared, as on a
	// forwarded text file, which was read as UTF-8.
	Charset string
	Ref     string
	Data    []byte `json:"-"`
}

// Forward names a message of the user's whose attachments, the parts given,
// go with this one.
type Forward struct {
	Folder string
	UID    int64
	Parts  []string
}

var (
	// contentTypePattern is a bare type/subtype (RFC 2045 tokens), no
	// parameters.
	contentTypePattern = regexp.MustCompile(`^[a-z0-9!#$&^_.+-]{1,127}/[a-z0-9!#$&^_.+-]{1,127}$`)
	partPattern        = regexp.MustCompile(`^[1-9][0-9]{0,3}(\.[1-9][0-9]{0,3}){0,9}$`)
	// blockedExtensions are the files SES refuses to send.
	blockedExtensions = toSet(strings.Fields(`ade adp app asp bas bat cer chm cmd com cpl crt csh der exe fxp
		gadget hlp hta inf ins isp its js jse ksh lib lnk mad maf mag mam maq mar mas mat mau mav maw mda mdb mde
		mdt mdw mdz msc msh msh1 msh2 mshxml msh1xml msh2xml msi msp mst ops pcd pif plg prf prg reg scf scr sct
		shb shs sys ps1 ps1xml ps2 ps2xml psc1 psc2 tmp url vb vbe vbs vps vsmacros vss vst vsw vxd ws wsc wsf
		wsh xnk`))
)

func toSet(list []string) map[string]bool {
	set := make(map[string]bool, len(list))
	for _, s := range list {
		set[s] = true
	}
	return set
}

// CheckAttachment checks a file's name and type: a plain one-line name, no
// path, an extension SES sends, and a bare lowercase media type.
func CheckAttachment(filename, contentType string) error {
	if filename == "" || strings.ContainsAny(filename, `/\`) {
		return invalid("attachment name is empty or has a path")
	}
	if err := checkHeaderText(filename, maxFilenameBytes, maxFilenameBytes); err != nil {
		return invalid("attachment name: %v", err)
	}
	// Readers drop trailing dots and spaces, so "a.exe." is an .exe.
	trimmed := strings.TrimRight(filename, ". ")
	if i := strings.LastIndex(trimmed, "."); i >= 0 && blockedExtensions[strings.ToLower(trimmed[i+1:])] {
		return invalid("files of type .%s cannot be sent", strings.ToLower(trimmed[i+1:]))
	}
	if !contentTypePattern.MatchString(contentType) {
		return invalid("attachment type is not a media type")
	}
	// These hold parts of their own: they would be written as they are,
	// not in base64.
	if holdsParts(contentType) {
		return invalid("attachment type cannot be %s", contentType)
	}
	return nil
}

func holdsParts(contentType string) bool {
	return strings.HasPrefix(contentType, "multipart/") || strings.HasPrefix(contentType, "message/")
}

// checkAttachmentRefs checks the files a message names, before they are
// read: how many, and the names and types the user gave.
func (m Message) checkAttachmentRefs() error {
	n := len(m.Attachments)
	if m.Forward != nil {
		if err := m.Forward.check(); err != nil {
			return err
		}
		n += len(m.Forward.Parts)
	}
	if n > MaxAttachments {
		return invalid("%d attachments; at most %d", n, MaxAttachments)
	}
	refs := make(map[string]bool, len(m.Attachments))
	for _, a := range m.Attachments {
		if refs[a.Ref] {
			return invalid("the same file is attached twice")
		}
		refs[a.Ref] = true
		if err := CheckAttachment(a.Filename, a.ContentType); err != nil {
			return err
		}
	}
	return nil
}

func (f Forward) check() error {
	if f.UID < 1 || f.Folder == "" || strings.Contains(f.Folder, "#") || !utf8.ValidString(f.Folder) {
		return invalid("forwarded message is not a message")
	}
	if len(f.Parts) == 0 || len(f.Parts) > maxForwardParts {
		return invalid("forwarded attachments: 1 to %d parts", maxForwardParts)
	}
	for _, p := range f.Parts {
		if !partPattern.MatchString(p) {
			return invalid("forwarded attachment is not a part")
		}
	}
	return nil
}

// CheckLoaded checks the files once read: each again, as a forwarded one
// brings the name and type of the message it came from, and all together
// within MaxAttachmentBytes.
func (m Message) CheckLoaded() error {
	if len(m.Attachments) > MaxAttachments {
		return invalid("%d attachments; at most %d", len(m.Attachments), MaxAttachments)
	}
	total := 0
	for _, a := range m.Attachments {
		if err := CheckAttachment(a.Filename, a.ContentType); err != nil {
			return err
		}
		total += len(a.Data)
	}
	if total > MaxAttachmentBytes {
		return invalid("attachments are over %d MB together", MaxAttachmentBytes>>20)
	}
	return nil
}
