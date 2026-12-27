package facts

import (
	"bytes"
	"context"
	"strings"
	"unicode"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var _ rule.Target = (*CatalogLanguage)(nil)

// TagState says what the catalog Lang entry holds, read as a language identifier
// (ISO 32000-1, 14.9.2.2). Whether the language exists is not part of it.
type TagState int

const (
	TagUnknown TagState = iota
	// TagAbsent means absent, null or a reference to an undefined object.
	TagAbsent
	// TagEmpty is the empty text string, which says that the language is unknown.
	TagEmpty
	TagWellFormed
	TagMalformed
)

// Why a Lang string is not a language tag.
const (
	TagNotDecodable  = "not-decodable"
	TagNotASCII      = "non-ascii"
	TagWhiteSpace    = "white-space"
	TagUnderscore    = "underscore"
	TagBadCharacter  = "other-character"
	TagEmptySubtag   = "empty-subtag"
	TagLongSubtag    = "subtag-too-long"
	TagPrimaryDigits = "digit-in-primary-subtag"
)

// CatalogLanguage is the Lang entry of the document catalog. The text of the entry
// is not retained, so that it cannot reach a report.
type CatalogLanguage struct {
	State TagState
	// CatalogUnknown is true when the catalog itself could not be read, so that
	// Why and ValueKind are about it and not about its Lang entry.
	CatalogUnknown bool
	Why            string
	ValueKind      string
	// Primary is the first subtag of a well-formed tag, in lower case: at most
	// eight ASCII letters.
	Primary string
	// HasSubtags is true when a well-formed tag goes on after the primary subtag.
	HasSubtags bool
	// Problem is why a malformed entry is not a tag.
	Problem string
	// Bytes is the length of the stored string of a malformed entry.
	Bytes int

	blank       bool
	declaredWhy string
	catalogRef  *pdf.Ref
}

// IsBlankText reports whether s is empty or contains only NUL runes and Unicode
// White_Space characters (ISO 32000-1 / RFC 3066 blank language and text checks).
func IsBlankText(s string) bool {
	for _, r := range s {
		if r != 0 && !unicode.Is(unicode.White_Space, r) {
			return false
		}
	}
	return true
}

// isAllPDFDocBlankOrNul reports whether raw is a non-BOM PDFDocEncoding byte
// string consisting solely of NUL bytes (0x00) and PDFDocEncoding whitespace.
func isAllPDFDocBlankOrNul(raw []byte) bool {
	if bytes.HasPrefix(raw, []byte{0xfe, 0xff}) || bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		return false
	}
	for _, b := range raw {
		if b == 0 {
			continue
		}
		r, ok := pdf.PDFDocRune(b)
		if !ok || !unicode.Is(unicode.White_Space, r) {
			return false
		}
	}
	return true
}

// Declared reports whether the catalog Lang entry declares a non-blank language
// (ISO 32000-1, 14.9.2). Syntax validity and ISO 639 membership are checked by
// separate rules.
func (c *CatalogLanguage) Declared() State {
	if c == nil {
		return Unknown
	}
	switch c.State {
	case TagAbsent, TagEmpty:
		return Absent
	case TagWellFormed:
		return Present
	case TagMalformed:
		if c.Problem == TagNotDecodable || c.declaredWhy != "" {
			return Unknown
		}
		if c.blank {
			return Absent
		}
		return Present
	default:
		return Unknown
	}
}

// DeclaredWhy returns why Declared() is Unknown when State is TagMalformed
// (for example undecodable bytes or a UTF-8 inline language escape).
func (c *CatalogLanguage) DeclaredWhy() string {
	if c == nil {
		return WhyMissing
	}
	if c.declaredWhy != "" {
		return c.declaredWhy
	}
	return c.Why
}

// EmptyOrBlank reports whether the catalog Lang entry is present but empty or
// contains only white space.
func (c *CatalogLanguage) EmptyOrBlank() bool {
	return c != nil && (c.State == TagEmpty || (c.State == TagMalformed && c.blank))
}

// Locate names the catalog object. The identity does not depend on the value, so a
// finding keeps its ID when the entry changes.
func (c *CatalogLanguage) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	identity := rule.Identity{Type: "catalog-lang", Content: "lang", N: 1}
	return rule.Location{On: rule.OnDocument, Object: outlineObjectName(c.catalogRef)}, identity, nil
}

// CatalogLanguage reads the document catalog Lang entry. The only error is a
// context cancellation or deadline, and nothing is remembered then.
func (d *Document) CatalogLanguage(ctx context.Context) (*CatalogLanguage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil {
		return &CatalogLanguage{CatalogUnknown: true, Why: WhyMissing}, nil
	}
	if d.catalogLanguage != nil {
		return d.catalogLanguage, nil
	}
	language, err := readCatalogLanguage(ctx, d.PDF)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.catalogLanguage = language
	return language, nil
}

func readCatalogLanguage(ctx context.Context, doc *pdf.Document) (*CatalogLanguage, error) {
	if doc == nil || doc.CatalogRef == nil {
		return &CatalogLanguage{CatalogUnknown: true, Why: WhyMissing}, nil
	}
	src := &source{ctx: ctx, doc: doc}
	why := src.catalogNamed()
	if err := src.stopped(); err != nil {
		return nil, err
	}
	if why != "" {
		return &CatalogLanguage{CatalogUnknown: true, Why: why}, nil
	}
	catalog, why := src.resolve(reference(*doc.CatalogRef))
	if err := src.stopped(); err != nil {
		return nil, err
	}
	ref := cloneRef(catalog.ref)
	switch {
	case why == "" && catalog.Kind == "":
		why = WhyMissing
	case why == "" && catalog.Kind != "dictionary":
		why = WhyWrongType
	}
	if why != "" {
		out := &CatalogLanguage{CatalogUnknown: true, Why: why, catalogRef: ref}
		if why == WhyWrongType {
			out.ValueKind = catalog.Kind
		}
		return out, nil
	}

	entry := lookupOutlineEntry(src, src.newDict(catalog), "Lang", "string")
	if err := src.stopped(); err != nil {
		return nil, err
	}
	var out CatalogLanguage
	switch entry.state {
	case OutlineEntryAbsent, OutlineEntryNull:
		out.State = TagAbsent
	case OutlineEntryPresent:
		out = classifyLanguage(entry.val.Bytes)
	default:
		out.Why, out.ValueKind = entry.why, entry.valueKind
	}
	out.catalogRef = ref
	return &out, nil
}

// catalogNamed returns why it is not known which catalog the file names, or how to
// decrypt its strings: a reader may take either value of a repeated Root or Encrypt
// entry or cross-reference key, in any trailer that it reaches.
func (s *source) catalogNamed() string {
	trailers, err := s.doc.SyntaxTrailers(s.ctx)
	if err != nil {
		s.note(err)
		return WhyUnreadable
	}
	for _, trailer := range trailers {
		repeated := s.newDict(value{SyntaxValue: trailer}).duplicates
		if pdf.RepeatsXRefChainKey(trailer) || repeated["Root"] || repeated["Encrypt"] {
			return WhyDuplicateKey
		}
	}
	return ""
}

// classifyLanguage reads the stored bytes of a Lang string as a language
// identifier.
func classifyLanguage(raw []byte) CatalogLanguage {
	if len(raw) > maxOutlineLangBytes {
		return CatalogLanguage{Why: WhyOutlineLangLimit}
	}
	// A tag is ASCII, which PDFDocEncoding stores as itself. Any other byte breaks
	// the syntax whatever character it stands for.
	text := string(raw)
	isBlank := false
	declaredWhy := ""
	if bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		decoded, err := pdf.DecodeTextString(raw)
		switch {
		case err != nil:
			return CatalogLanguage{State: TagMalformed, Problem: TagNotDecodable, Bytes: len(raw)}
		case len(decoded.Languages) > 0:
			// A language escape is no part of a tag, but ISO 32000-1 does not say
			// whether this entry may carry one.
			return CatalogLanguage{Why: WhyOutlineLangEscape}
		}
		text = decoded.Text
		isBlank = IsBlankText(text)
	} else if decoded, err := pdf.DecodeTextString(raw); err == nil {
		if len(decoded.Languages) > 0 {
			declaredWhy = WhyOutlineLangEscape
		} else {
			isBlank = IsBlankText(decoded.Text)
		}
	} else if isAllPDFDocBlankOrNul(raw) {
		isBlank = true
	} else if !strings.ContainsFunc(decodeDamaged(raw), readable) {
		declaredWhy = WhyBadText
	}
	if text == "" {
		return CatalogLanguage{State: TagEmpty, blank: true}
	}
	primary, problem := parseLanguageTag(text)
	if problem != "" {
		return CatalogLanguage{State: TagMalformed, Problem: problem, Bytes: len(raw), blank: isBlank, declaredWhy: declaredWhy}
	}
	return CatalogLanguage{State: TagWellFormed, Primary: primary, HasSubtags: strings.Contains(text, "-")}
}

// parseLanguageTag checks the syntax of RFC 3066, 2.1: a primary subtag of one to
// eight ASCII letters, then subtags of one to eight ASCII letters or digits, each
// after a hyphen. It returns the primary subtag in lower case, or what is wrong.
func parseLanguageTag(text string) (primary, problem string) {
	for _, r := range text {
		switch {
		case r > 0x7f:
			return "", TagNotASCII
		case r == ' ' || r >= '\t' && r <= '\r':
			return "", TagWhiteSpace
		case r == '_':
			return "", TagUnderscore
		case r != '-' && !isDigit(r) && !isLetter(r):
			return "", TagBadCharacter
		}
	}
	for i, part := range strings.Split(text, "-") {
		switch {
		case part == "":
			return "", TagEmptySubtag
		case len(part) > 8:
			return "", TagLongSubtag
		case i == 0 && strings.ContainsFunc(part, isDigit):
			return "", TagPrimaryDigits
		case i == 0:
			primary = strings.ToLower(part)
		}
	}
	return primary, ""
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

func isLetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }
