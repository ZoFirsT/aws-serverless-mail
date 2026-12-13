package mailparse

import (
	"strings"
	"unicode/utf8"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
)

// htmlPolicy removes scripts, styles, event handlers, frames and unsafe URLs.
// Relative and protocol-relative URLs are removed too: inside the webmail they
// would resolve against our own origin. cid: stays so inline images resolve.
// Remote images stay in the markup so the reader can choose to load them; the
// webmail iframe's CSP blocks them by default (#17).
var htmlPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowRelativeURLs(false)
	p.AllowURLSchemes("cid")
	p.AddTargetBlankToFullyQualifiedLinks(true)
	p.RequireNoReferrerOnLinks(true)
	return p
}()

// blockTags end a line when converting HTML to text.
var blockTags = map[string]bool{
	"br": true, "p": true, "div": true, "li": true, "tr": true, "table": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"blockquote": true, "pre": true, "hr": true,
}

// skipContentTags hold text that is never shown to the reader.
var skipContentTags = map[string]bool{"script": true, "style": true, "head": true, "title": true}

func sanitizeHTML(raw string) string {
	return strings.TrimSpace(htmlPolicy.Sanitize(raw))
}

// htmlToText extracts readable text, one line per block element.
func htmlToText(doc string) string {
	tokens := html.NewTokenizer(strings.NewReader(doc))
	var b strings.Builder
	skipDepth := 0
	for {
		tokenType := tokens.Next()
		switch tokenType {
		case html.ErrorToken:
			return normalizeLines(b.String())
		case html.TextToken:
			if skipDepth == 0 {
				b.Write(tokens.Text())
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := tokens.TagName()
			// A self-closing <script/> has no content to skip.
			if skipContentTags[string(name)] && tokenType == html.StartTagToken {
				skipDepth++
			}
			if blockTags[string(name)] {
				b.WriteByte('\n')
			}
		case html.EndTagToken:
			name, _ := tokens.TagName()
			if skipContentTags[string(name)] && skipDepth > 0 {
				skipDepth--
			}
			if blockTags[string(name)] {
				b.WriteByte('\n')
			}
		}
	}
}

// normalizeLines collapses spaces inside each line and drops empty lines.
func normalizeLines(text string) string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		if compact := strings.Join(strings.Fields(line), " "); compact != "" {
			lines = append(lines, compact)
		}
	}
	return strings.Join(lines, "\n")
}

// snippet is the first snippetRunes characters of text on one line.
func snippet(text string) string {
	compact := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(compact) <= snippetRunes {
		return compact
	}
	runes := []rune(compact)
	return string(runes[:snippetRunes])
}

// truncateBytes cuts s to at most n bytes without splitting a character.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
