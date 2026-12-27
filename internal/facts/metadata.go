package facts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/xmlsyntax"
)

// Why the catalog metadata stream or its XML content is not known, besides
// the object reasons in tree.go. Each code is kebab-case so a rule can report
// it directly.
const (
	WhyMetadataLimit          = "metadata-byte-limit"
	WhyMetadataSubtype        = "metadata-subtype-unsupported"
	WhyMetadataFilter         = "metadata-filter-unsupported"
	WhyMetadataCryptFilter    = "metadata-crypt-filter-unsupported"
	WhyMetadataExternal       = "external-metadata-stream"
	WhyMetadataDecode         = "metadata-decode-failed"
	WhyMetadataXMLEncoding    = "metadata-xml-encoding-unsupported"
	WhyMetadataXMLDTD         = "metadata-xml-dtd-unsupported"
	WhyMetadataXMLDepth       = "metadata-xml-depth-limit"
	WhyMetadataXMLVersion     = "metadata-xml-version-unsupported"
	WhyMetadataXMLUnsupported = "metadata-xml-unsupported"
	WhyTitleRepeated          = "title-repeated"
	WhyTitleForm              = "title-form-unsupported"
)

const (
	rdfNamespace = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	dcNamespace  = "http://purl.org/dc/elements/1.1/"
	xmpNamespace = "adobe:ns:meta/"
)

// MetadataDeclState describes a required entry in the metadata stream
// dictionary (ISO 32000-1, 14.3.2 Table 315: Type /Metadata, Subtype /XML).
type MetadataDeclState int

const (
	MetadataDeclUnknown MetadataDeclState = iota
	MetadataDeclValid
	MetadataDeclMissing // absent, null, or proven-undefined reference
	MetadataDeclWrong   // present with a value other than the required name
)

// Metadata holds the catalog XMP metadata stream state and the conformance facts
// extracted from its XML packet (ISO 32000-1, Table 28 and 14.3.2; ISO 14289-1,
// clause 5 and 7.1). Of the document's own text only the title is retained.
type Metadata struct {
	// NoCatalog is true when the document catalog itself could not be read.
	NoCatalog bool
	// State is Present when the catalog Metadata entry resolved to a stream,
	// Absent when the Metadata entry is absent, null or a proven-undefined
	// reference (ISO 32000-1, 7.3.7, 7.3.9, 7.3.10), and Unknown otherwise.
	State State
	// Why is the kebab-case reason when State is Unknown.
	Why string

	// TypeState and TypeWhy describe the stream dictionary's required Type
	// entry (ISO 32000-1, Table 315: shall be /Metadata).
	TypeState MetadataDeclState
	TypeWhy   string
	// SubtypeState and SubtypeWhy describe the stream dictionary's required
	// Subtype entry (ISO 32000-1, Table 315: shall be /XML).
	SubtypeState MetadataDeclState
	SubtypeWhy   string

	// StreamReadable is true when the metadata stream bytes were decoded within
	// reader limits. StreamWhy names why decoding did not succeed when
	// State == Present and !StreamReadable.
	StreamReadable bool
	StreamWhy      string

	// XMLWellFormed is true when the decoded metadata bytes passed strict
	// UTF-8 XML 1.0 + Namespaces well-formedness checking and parsed to EOF.
	// XMLWhy is set to a kebab-case undecided code when XML parsing did not
	// run because the packet uses an excluded well-formed feature (non-UTF-8
	// encoding, XML 1.1, DOCTYPE/DTD, depth > 64, or byte limit).
	XMLWellFormed bool
	XMLWhy        string
	// HasRDF is true when an rdf:RDF element was found in the XML.
	HasRDF bool

	// Identification holds the PDF/UA identification schema facts (clause 5).
	Identification PDFUAIdentification
	// Title holds the Dublin Core title facts (clause 7.1).
	Title MetadataTitle
	// Language holds the natural-language declaration facts for XMP
	// language-alternative (rdf:Alt) properties and dc:title (clause 7.2).
	Language MetadataLang
}

// MetadataLang holds what the first rdf:RDF element states about natural
// language declarations on XMP language-alternative text (dc:title,
// dc:description, dc:rights, xmpRights:UsageTerms, and any other rdf:Alt
// carrying plain-text rdf:li items).
type MetadataLang struct {
	// HasText is true when at least one non-blank language-alternative or
	// dc:title text item was seen.
	HasText bool
	// State is Present when every non-blank item has a well-formed specific
	// xml:lang (not x-default or und, or an x-default item in an rdf:Alt whose
	// text matches a valid specific-language item in that rdf:Alt), Absent when
	// any item lacks a valid specific xml:lang, and Unknown when dc:title uses
	// an unsupported structure that prevents reading its language attributes.
	State State
	// Malformed is true when any non-blank checked item carries an xml:lang
	// value that is not a well-formed RFC 3066 language tag (other than
	// x-default).
	Malformed bool
}

// PDFUAIdentification holds what the first rdf:RDF element states in the
// PDF/UA identification schema (http://www.aiim.org/pdfua/ns/id/).
type PDFUAIdentification struct {
	// HasPart is true when at least one direct part property in the
	// identification namespace was seen on a top-level rdf:Description.
	HasPart bool
	// PartSet is true when Part parsed as a valid XMP integer with no schema
	// error (wrong prefix, repeated property, conflicting rdf:about, or
	// non-integer value form).
	PartSet bool
	// Part is the parsed integer value of pdfuaid:part when PartSet is true.
	Part int
	// Unclear is true when the XML structure, RDF subject, xml:base, or
	// qualified value form prevents establishing that Part unambiguously
	// identifies the whole document.
	Unclear bool
	// WrongPrefix is true when part, amd or corr in the identification
	// namespace used a prefix other than "pdfuaid".
	WrongPrefix bool
	// RepeatedProperty is true when part, amd or corr appeared more than once.
	RepeatedProperty bool
	// ConflictingSubject is true when descriptions in the first rdf:RDF had
	// distinct non-empty rdf:about values.
	ConflictingSubject bool
	// InvalidValue is true when a direct part property was seen whose value was
	// not a valid integer.
	InvalidValue bool
}

// MetadataTitle holds what the first rdf:RDF element states about dc:title.
type MetadataTitle struct {
	// ElementSeen is true when at least one direct dc:title element was seen.
	ElementSeen bool
	// AttributeSeen is true when a dc:title attribute was seen on an
	// rdf:Description (not a valid XMP Lang Alt element).
	AttributeSeen bool
	// HasText is true when at least one direct dc:title element contained
	// non-whitespace character data.
	HasText bool
	// Text is the title of the first dc:title element that has one: its x-default
	// item, else its first item that is not blank, or its plain value when it has
	// no items. It is empty when no element gives a title.
	Text string
	// Why says that Text cannot stand for the title: WhyTitleRepeated when two
	// elements give different titles, WhyTitleForm when a title is written as an
	// attribute or an element is not one plain value or one array of plain values.
	Why string
}

// Metadata reads and caches the document catalog's XMP metadata facts once per
// document. A canceled or timed-out call returns that error and caches nothing,
// so a later call with a live context reads cleanly.
func (d *Document) Metadata(ctx context.Context) (Metadata, error) {
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	if d.metadata != nil {
		return *d.metadata, nil
	}
	meta, err := d.readMetadata(ctx)
	if err != nil {
		return Metadata{}, err
	}
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	d.metadata = &meta
	return meta, nil
}

func (d *Document) readMetadata(ctx context.Context) (Metadata, error) {
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	if d == nil || d.PDF == nil || d.PDF.CatalogRef == nil {
		return Metadata{NoCatalog: true, State: Unknown, Why: WhyMissing}, nil
	}
	src := &source{ctx: ctx, doc: d.PDF}
	catalog, why := src.resolve(reference(*d.PDF.CatalogRef), "dictionary")
	if err := src.stopped(); err != nil {
		return Metadata{}, err
	}
	// Every file has a catalog, which is a dictionary. Nothing found in its
	// place does not show that the catalog has no Metadata entry.
	switch {
	case why == "" && catalog.Kind == "":
		return Metadata{NoCatalog: true, State: Unknown, Why: WhyMissing}, nil
	case why == WhyWrongType:
		return Metadata{NoCatalog: true, State: Unknown, Why: WhyUnreadable}, nil
	case why != "":
		return Metadata{NoCatalog: true, State: Unknown, Why: why}, nil
	}

	entry, why := src.get(src.newDict(catalog), "Metadata", "stream")
	if err := src.stopped(); err != nil {
		return Metadata{}, err
	}
	if why != "" {
		return Metadata{State: Unknown, Why: why}, nil
	}
	if entry.Kind == "" {
		return Metadata{State: Absent}, nil
	}

	meta := Metadata{State: Present}
	streamDict := src.newDict(entry)

	// ISO 32000-1, 14.3.2 Table 315: Type /Metadata and Subtype /XML are required.
	meta.TypeState, meta.TypeWhy = resolveMetadataDecl(src, streamDict, "Type", "Metadata")
	if err := src.stopped(); err != nil {
		return Metadata{}, err
	}
	meta.SubtypeState, meta.SubtypeWhy = resolveMetadataDecl(src, streamDict, "Subtype", "XML")
	if err := src.stopped(); err != nil {
		return Metadata{}, err
	}

	// Reject duplicate stream-decoding keys while ignoring unrelated duplicates.
	// Duplicate Type is tracked separately in TypeWhy so identification and title
	// checks can still inspect readable XML when unencrypted. FFilter/FDecodeParms
	// apply only when F is present (ISO 32000-1 Table 5).
	for _, key := range []string{"Subtype", "Length", "Filter", "DecodeParms", "F"} {
		if streamDict.duplicates[key] {
			meta.StreamWhy = WhyDuplicateKey
			return meta, nil
		}
	}

	// Only extract XML from a stream whose Subtype is proven /XML (ISO 32000-1 Table 315).
	switch meta.SubtypeState {
	case MetadataDeclMissing, MetadataDeclWrong:
		meta.StreamWhy = WhyMetadataSubtype
		return meta, nil
	case MetadataDeclUnknown:
		meta.StreamWhy = meta.SubtypeWhy
		return meta, nil
	}
	if entry.ref == nil {
		meta.StreamWhy = WhyUnreadable
		return meta, nil
	}

	rawBytes, ok, diag, err := d.PDF.StrictMetadataStreamBytes(ctx, *entry.ref)
	if err != nil {
		src.note(err)
	}
	if stop := src.stopped(); stop != nil {
		return Metadata{}, stop
	}
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	if err != nil {
		meta.StreamWhy = WhyUnreadable
		return meta, nil
	}
	if !ok {
		meta.StreamWhy = metadataDiagnosticReason(diag)
		return meta, nil
	}

	meta.StreamReadable = true
	if checkErr := xmlsyntax.Check(ctx, rawBytes); checkErr != nil {
		if errors.Is(checkErr, context.Canceled) || errors.Is(checkErr, context.DeadlineExceeded) {
			return Metadata{}, checkErr
		}
		if err := ctx.Err(); err != nil {
			return Metadata{}, err
		}
		switch {
		case errors.Is(checkErr, xmlsyntax.ErrSize):
			meta.XMLWhy = WhyMetadataLimit
		case errors.Is(checkErr, xmlsyntax.ErrDepth):
			meta.XMLWhy = WhyMetadataXMLDepth
		case errors.Is(checkErr, xmlsyntax.ErrDoctype):
			meta.XMLWhy = WhyMetadataXMLDTD
		case errors.Is(checkErr, xmlsyntax.ErrVersion):
			ok, stop := hasCredibleXMLAfterXMLDecl(ctx, rawBytes, true)
			if stop != nil {
				return Metadata{}, stop
			}
			if ok {
				meta.XMLWhy = WhyMetadataXMLVersion
			}
		default:
			unsupported, encStop := isUnsupportedXMLEncoding(ctx, rawBytes)
			if encStop != nil {
				return Metadata{}, encStop
			}
			if unsupported {
				meta.XMLWhy = WhyMetadataXMLEncoding
			}
		}
		// Metadata stream presence is independent of XMP XML extraction.
		return meta, nil
	}
	parsed, xmlErr, stopErr := inspectMetadataXML(ctx, rawBytes)
	if stopErr != nil {
		return Metadata{}, stopErr
	}
	if xmlErr != nil {
		// xmlsyntax.Check already proved the packet is well-formed UTF-8 XML 1.0
		// (for example using Fifth Edition NameStartChar/NameChar characters that
		// encoding/xml rejects). Report named undecided rather than malformed.
		meta.XMLWhy = WhyMetadataXMLUnsupported
		return meta, nil
	}
	meta.XMLWellFormed = true
	meta.HasRDF = parsed.hasRDF
	hasLangText := parsed.metaLang.hasText || parsed.titleHasText
	metaLangState := Absent
	if hasLangText {
		switch {
		case parsed.metaLang.anyMalformed:
			metaLangState = Absent
		case parsed.metaLang.anyMissing:
			metaLangState = Absent
		case parsed.title.why == WhyTitleForm:
			metaLangState = Unknown
		case parsed.metaLang.hasText:
			metaLangState = Present
		}
	}
	meta.Language = MetadataLang{
		HasText:   hasLangText,
		State:     metaLangState,
		Malformed: parsed.metaLang.anyMalformed,
	}
	meta.Title = MetadataTitle{
		ElementSeen:   parsed.titleElementSeen,
		AttributeSeen: parsed.titleAttributeSeen,
		HasText:       parsed.titleHasText,
		Text:          parsed.title.text,
		Why:           parsed.title.why,
	}
	id := PDFUAIdentification{
		HasPart:            parsed.hasPart,
		Unclear:            parsed.unclear,
		WrongPrefix:        parsed.wrongPrefix,
		RepeatedProperty:   parsed.repeatedProperty,
		ConflictingSubject: parsed.conflictingSubject,
	}
	if parsed.hasPart {
		part, err := strconv.Atoi(parsed.part) // XMP allows a sign and leading zeros, but no white space.
		if err == nil && !parsed.wrongIdentification {
			id.PartSet = true
			id.Part = part
		} else if !parsed.wrongPrefix && !parsed.repeatedProperty && !parsed.conflictingSubject {
			id.InvalidValue = true
		}
	}
	meta.Identification = id
	return meta, nil
}

func resolveMetadataDecl(src *source, d dict, key, wantName string) (MetadataDeclState, string) {
	v, why := src.get(d, key)
	if why != "" {
		return MetadataDeclUnknown, why
	}
	if v.Kind == "" {
		return MetadataDeclMissing, ""
	}
	if v.Kind == "name" && v.Name == wantName {
		return MetadataDeclValid, ""
	}
	return MetadataDeclWrong, ""
}

func metadataDiagnosticReason(diagnostic string) string {
	switch diagnostic {
	case "metadata_byte_limit":
		return WhyMetadataLimit
	case "metadata_subtype_unsupported":
		return WhyMetadataSubtype
	case "metadata_filter_unsupported":
		return WhyMetadataFilter
	case "metadata_crypt_filter_unsupported":
		return WhyMetadataCryptFilter
	case "encryption_dictionary_unverified":
		return WhyEncryptionUnverified
	case "external_metadata_stream":
		return WhyMetadataExternal
	case "metadata_decode_failed":
		return WhyMetadataDecode
	case "duplicate_key":
		return WhyDuplicateKey
	default:
		return WhyUnreadable
	}
}

// isUnsupportedXMLEncoding reports whether data credibly represents XML in a
// character encoding other than UTF-8 (UTF-16 or UTF-32 in either byte order,
// with or without BOM, or a well-formed XML declaration naming a non-UTF-8
// encoding). It never transcodes data and rejects NUL-damaged UTF-8, bare or
// truncated BOMs, invalid code units, lone surrogates, and non-XML payloads.
func isUnsupportedXMLEncoding(ctx context.Context, data []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Check 4-byte UTF-32 BOMs before 2-byte UTF-16 BOMs because UTF-32LE starts with FF FE 00 00.
	if len(data) >= 4 {
		switch {
		case data[0] == 0x00 && data[1] == 0x00 && data[2] == 0xFE && data[3] == 0xFF:
			return credibleUTF32XML(ctx, data[4:], true)
		case data[0] == 0xFF && data[1] == 0xFE && data[2] == 0x00 && data[3] == 0x00:
			return credibleUTF32XML(ctx, data[4:], false)
		}
	}
	if len(data) >= 2 {
		switch {
		case data[0] == 0xFE && data[1] == 0xFF:
			return credibleUTF16XML(ctx, data[2:], true)
		case data[0] == 0xFF && data[1] == 0xFE:
			return credibleUTF16XML(ctx, data[2:], false)
		}
	}
	// BOM-less UTF-32 (XML 1.0 Appendix F.1).
	if len(data) >= 16 && len(data)%4 == 0 {
		if data[0] == 0 && data[1] == 0 && data[2] == 0 && isASCIIXMLStartOrSpace(data[3]) {
			if ok, err := credibleUTF32XML(ctx, data, true); err != nil || ok {
				return ok, err
			}
		}
		if isASCIIXMLStartOrSpace(data[0]) && data[1] == 0 && data[2] == 0 && data[3] == 0 {
			if ok, err := credibleUTF32XML(ctx, data, false); err != nil || ok {
				return ok, err
			}
		}
	}
	// BOM-less UTF-16 (XML 1.0 Appendix F.1).
	if len(data) >= 8 && len(data)%2 == 0 {
		if data[0] == 0 && isASCIIXMLStartOrSpace(data[1]) && data[2] == 0 {
			if ok, err := credibleUTF16XML(ctx, data, true); err != nil || ok {
				return ok, err
			}
		}
		if isASCIIXMLStartOrSpace(data[0]) && data[1] == 0 && data[3] == 0 {
			if ok, err := credibleUTF16XML(ctx, data, false); err != nil || ok {
				return ok, err
			}
		}
	}
	return hasUnsupportedXMLDecl(ctx, data)
}

func isASCIIXMLStartOrSpace(b byte) bool {
	return b == '<' || b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

// isXMLChar reports whether r matches XML 1.0 Fifth Edition [2] Char.
// NUL (U+0000), surrogates, U+FFFE, U+FFFF, and out-of-range values are rejected.
func isXMLChar(r rune) bool {
	return r == 0x09 || r == 0x0A || r == 0x0D ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

func isXMLOpenSecond(r rune) bool {
	return r == '?' || r == '!' || r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r >= 0xC0
}

func credibleUTF32XML(ctx context.Context, data []byte, bigEndian bool) (bool, error) {
	if len(data) < 12 || len(data)%4 != 0 {
		return false, nil
	}
	var first, second rune
	hasGT := false
	for i := 0; i < len(data); i += 4 {
		if i&4095 == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		var u uint32
		if bigEndian {
			u = binary.BigEndian.Uint32(data[i:])
		} else {
			u = binary.LittleEndian.Uint32(data[i:])
		}
		if u > 0x10FFFF || !isXMLChar(rune(u)) {
			return false, nil
		}
		r := rune(u)
		if first == 0 {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				continue
			}
			if r != '<' {
				return false, nil
			}
			first = r
		} else if second == 0 {
			if !isXMLOpenSecond(r) {
				return false, nil
			}
			second = r
		}
		if r == '>' {
			hasGT = true
		}
	}
	return first == '<' && second != 0 && hasGT, nil
}

func credibleUTF16XML(ctx context.Context, data []byte, bigEndian bool) (bool, error) {
	if len(data) < 6 || len(data)%2 != 0 {
		return false, nil
	}
	readUnit := func(at int) uint16 {
		if bigEndian {
			return binary.BigEndian.Uint16(data[at:])
		}
		return binary.LittleEndian.Uint16(data[at:])
	}
	var first, second rune
	hasGT := false
	for i := 0; i < len(data); i += 2 {
		if i&4095 == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		u := readUnit(i)
		var r rune
		switch {
		case u >= 0xD800 && u <= 0xDBFF:
			if i+2 >= len(data) {
				return false, nil
			}
			low := readUnit(i + 2)
			if low < 0xDC00 || low > 0xDFFF {
				return false, nil
			}
			r = 0x10000 + (rune(u)-0xD800)<<10 + (rune(low) - 0xDC00)
			i += 2
		case u >= 0xDC00 && u <= 0xDFFF:
			return false, nil
		default:
			r = rune(u)
		}
		if !isXMLChar(r) {
			return false, nil
		}
		if first == 0 {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				continue
			}
			if r != '<' {
				return false, nil
			}
			first = r
		} else if second == 0 {
			if !isXMLOpenSecond(r) {
				return false, nil
			}
			second = r
		}
		if r == '>' {
			hasGT = true
		}
	}
	return first == '<' && second != 0 && hasGT, nil
}

// hasCredibleXMLAfterXMLDecl checks that a stream with a valid leading XMLDecl
// is followed by XML markup (skipping XML 1.0 whitespace and XML 1.1 §2.11
// UTF-8 U+0085 / U+2028 line ends, with no 256-byte declaration cap).
func hasCredibleXMLAfterXMLDecl(ctx context.Context, data []byte, allowXML11LineEnds bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	end := bytes.Index(data, []byte("?>"))
	if end < 0 {
		return false, nil
	}
	rest := data[end+2:]
	for steps := 0; len(rest) > 0; steps++ {
		if steps&4095 == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		switch {
		case isXMLSpaceByte(rest[0]):
			rest = rest[1:]
		case allowXML11LineEnds && len(rest) >= 2 && rest[0] == 0xC2 && rest[1] == 0x85: // XML 1.1 U+0085 NEL
			rest = rest[2:]
		case allowXML11LineEnds && len(rest) >= 3 && rest[0] == 0xE2 && rest[1] == 0x80 && rest[2] == 0xA8: // XML 1.1 U+2028 LS
			rest = rest[3:]
		default:
			return len(rest) >= 3 && rest[0] == '<' && isXMLOpenSecond(rune(rest[1])) && bytes.IndexByte(rest, '>') > 0, nil
		}
	}
	return false, nil
}

// hasUnsupportedXMLDecl checks for a well-formed XMLDecl ([23]) at byte zero
// (after an optional UTF-8 BOM) declaring a valid non-UTF-8 EncName ([81]),
// with no NUL bytes and XML markup starting after the declaration.
func hasUnsupportedXMLDecl(ctx context.Context, data []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return false, nil
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(data) < 6 || !bytes.HasPrefix(data, []byte("<?xml")) || !isXMLSpaceByte(data[5]) {
		return false, nil
	}
	end := bytes.Index(data, []byte("?>"))
	if end < 0 {
		return false, nil
	}
	decl := string(data[5:end])
	enc, ok := parseXMLDeclEncoding(decl)
	if !ok || enc == "" || strings.EqualFold(enc, "utf-8") {
		return false, nil
	}
	return hasCredibleXMLAfterXMLDecl(ctx, data, false)
}

func isXMLSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func parseXMLDeclEncoding(s string) (string, bool) {
	pos := 0
	skipSpace := func() bool {
		start := pos
		for pos < len(s) && isXMLSpaceByte(s[pos]) {
			pos++
		}
		return pos > start
	}
	readPseudo := func() (string, string, bool) {
		start := pos
		for pos < len(s) && ((s[pos] >= 'a' && s[pos] <= 'z') || (s[pos] >= 'A' && s[pos] <= 'Z')) {
			pos++
		}
		if pos == start {
			return "", "", false
		}
		name := s[start:pos]
		skipSpace()
		if pos >= len(s) || s[pos] != '=' {
			return "", "", false
		}
		pos++
		skipSpace()
		if pos >= len(s) || (s[pos] != '"' && s[pos] != '\'') {
			return "", "", false
		}
		quote := s[pos]
		pos++
		vStart := pos
		for pos < len(s) && s[pos] != quote {
			pos++
		}
		if pos >= len(s) {
			return "", "", false
		}
		val := s[vStart:pos]
		pos++
		return name, val, true
	}

	stage := 0
	encoding := ""
	for {
		hadSpace := skipSpace()
		if pos == len(s) {
			return encoding, stage >= 1
		}
		if !hadSpace {
			return "", false
		}
		name, val, ok := readPseudo()
		if !ok {
			return "", false
		}
		switch {
		case stage == 0 && name == "version" && isXML1xVersion(val):
			stage = 1
		case stage == 1 && name == "encoding" && isXMLEncName(val):
			encoding = val
			stage = 2
		case (stage == 1 || stage == 2) && name == "standalone" && (val == "yes" || val == "no"):
			stage = 3
		default:
			return "", false
		}
	}
}

func isXML1xVersion(s string) bool {
	if len(s) < 3 || s[0] != '1' || s[1] != '.' {
		return false
	}
	for i := 2; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isXMLEncName matches XML 1.0 [81] EncName ::= [A-Za-z] ([A-Za-z0-9._] | '-')*.
func isXMLEncName(s string) bool {
	if len(s) == 0 {
		return false
	}
	if !((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type metadataXMLFacts struct {
	hasRDF              bool
	part                string
	hasPart             bool
	about               string
	subjects            map[string]bool // Every rdf:about, also an empty one.
	seen                map[string]bool
	wrongIdentification bool
	wrongPrefix         bool
	repeatedProperty    bool
	conflictingSubject  bool
	unclear             bool
	titleElementSeen    bool
	titleAttributeSeen  bool
	titleHasText        bool
	title               xmpTitle
	metaLang            xmpMetaLang
}

type xmlLangKind uint8

const (
	xmlLangEmpty     xmlLangKind = iota // empty or whitespace-only
	xmlLangDefault                      // "x-default" (case-insensitive)
	xmlLangUnd                          // "und" or "und-*" (indeterminate language)
	xmlLangMalformed                    // fails RFC 3066 language tag syntax
	xmlLangValid                        // well-formed specific natural language tag
)

func classifyXMLLang(lang string) xmlLangKind {
	trimmed := strings.TrimSpace(lang)
	if IsBlankText(trimmed) {
		return xmlLangEmpty
	}
	if strings.EqualFold(trimmed, "x-default") {
		return xmlLangDefault
	}
	primary, problem := parseLanguageTag(trimmed)
	if problem != "" {
		return xmlLangMalformed
	}
	if primary == "und" {
		return xmlLangUnd
	}
	return xmlLangValid
}

// altState tracks one active rdf:Alt language-alternative container.
type altState struct {
	depth        int
	itemDepth    int
	itemResource bool
	itemLang     string
	itemText     []byte
	specific     map[string]bool
	defaults     []string
	missing      bool
	malformed    bool
}

// xmpMetaLang tracks natural-language declarations across all XMP rdf:Alt
// language-alternative containers (including nested ones inside structured
// rdf:Alt items) and plain/Seq/Bag dc:title values.
type xmpMetaLang struct {
	hasText      bool
	anyMissing   bool
	anyMalformed bool
	alts         []altState
}

func (m *xmpMetaLang) top() *altState {
	if len(m.alts) == 0 {
		return nil
	}
	return &m.alts[len(m.alts)-1]
}

func (m *xmpMetaLang) openAlt(depth int) {
	m.alts = append(m.alts, altState{depth: depth, itemDepth: -1})
}

func (m *xmpMetaLang) openAltItem(depth int, lang string, resource bool) {
	top := m.top()
	top.itemDepth = depth
	top.itemLang = lang
	top.itemResource = resource
	top.itemText = top.itemText[:0]
}

func (m *xmpMetaLang) closeAltItem() {
	top := m.top()
	if !top.itemResource {
		val := string(top.itemText)
		if !IsBlankText(val) {
			m.hasText = true
			trimmed := strings.TrimSpace(val)
			switch classifyXMLLang(top.itemLang) {
			case xmlLangEmpty, xmlLangUnd:
				top.missing = true
			case xmlLangDefault:
				top.defaults = append(top.defaults, trimmed)
			case xmlLangMalformed:
				top.malformed = true
			case xmlLangValid:
				if top.specific == nil {
					top.specific = map[string]bool{}
				}
				top.specific[trimmed] = true
			}
		}
	}
	top.itemDepth = -1
	top.itemResource = false
	top.itemText = top.itemText[:0]
}

func (m *xmpMetaLang) closeAlt() {
	top := m.top()
	if top.malformed {
		m.anyMalformed = true
	}
	if top.missing {
		m.anyMissing = true
	}
	for _, dt := range top.defaults {
		if !top.specific[dt] {
			m.anyMissing = true
			break
		}
	}
	m.alts = m.alts[:len(m.alts)-1]
}

// noteNonAltText records one non-rdf:Alt text item (such as plain dc:title or
// an rdf:Seq/rdf:Bag item inside dc:title), where x-default has no alias
// semantics.
func (m *xmpMetaLang) noteNonAltText(val, lang string) {
	if IsBlankText(val) {
		return
	}
	m.hasText = true
	switch classifyXMLLang(lang) {
	case xmlLangValid:
	case xmlLangMalformed:
		m.anyMalformed = true
	default:
		m.anyMissing = true
	}
}

// xmpTitle collects the value of dc:title elements, one element at a time.
type xmpTitle struct {
	text, why string // Over all elements.

	plain, item, preferred, first strings.Builder // Of the open element.
	items, inPreferred            bool
	arrays                        int
	elemLang, itemLang            string
	isAlt                         bool
}

func (t *xmpTitle) open(lang string) {
	t.plain.Reset()
	t.preferred.Reset()
	t.first.Reset()
	t.items = false
	t.arrays = 0
	t.elemLang = lang
	t.itemLang = ""
	t.isAlt = false
}

// attributes rejects those that can carry the value or change what it means. Some
// tools write lang without the xml prefix, which can do neither.
func (t *xmpTitle) attributes(raw []xml.Attr) {
	if slices.ContainsFunc(raw, func(a xml.Attr) bool { return !xmlNoContentAttr(a.Name) && a.Name != xml.Name{Local: "lang"} }) {
		t.why = WhyTitleForm
	}
}

func (t *xmpTitle) openItem(attrs []xml.Attr, lang string) {
	t.items = true
	t.item.Reset()
	t.itemLang = lang
	t.inPreferred = slices.ContainsFunc(attrs, func(a xml.Attr) bool {
		return a.Name == xml.Name{Space: "xml", Local: "lang"} && strings.EqualFold(a.Value, "x-default")
	})
}

func (t *xmpTitle) closeItem(ml *xmpMetaLang) {
	value := t.item.String()
	if !t.isAlt {
		ml.noteNonAltText(value, t.itemLang)
	}
	if strings.TrimSpace(value) == "" {
		return
	}
	if t.inPreferred && t.preferred.Len() == 0 {
		t.preferred.WriteString(value)
	}
	if t.first.Len() == 0 {
		t.first.WriteString(value)
	}
}

func (t *xmpTitle) close(ml *xmpMetaLang) {
	if !t.items {
		ml.noteNonAltText(t.plain.String(), t.elemLang)
	}
	value := t.preferred.String()
	if value == "" {
		value = t.first.String()
	}
	if !t.items {
		value = t.plain.String()
	}
	if t.arrays > 0 && !xmlBlank(t.plain.String()) {
		t.why = WhyTitleForm
	}
	switch {
	case strings.TrimSpace(value) == "":
	case t.text == "":
		t.text = value
	case t.text != value:
		t.why = WhyTitleRepeated
	}
}

// identification notes a property of the PDF/UA identification schema and reports
// whether it is the part. The values of amd and corr are not checked: whether a
// file must carry them is not written in the file (ISO 14289-1, clause 5 Table 1).
func (f *metadataXMLFacts) identification(raw, resolved xml.Name) bool {
	if resolved.Space != pdfuaNamespace {
		return false
	}
	switch resolved.Local {
	case "part", "amd", "corr":
		if raw.Space != "pdfuaid" {
			f.wrongPrefix = true
			f.wrongIdentification = true
		}
		if f.seen[resolved.Local] {
			f.repeatedProperty = true
			f.wrongIdentification = true
		}
		f.seen[resolved.Local] = true
		if resolved.Local == "part" {
			f.hasPart = true
		}
	}
	return resolved.Local == "part"
}

// xmlNoContentAttr reports whether an attribute can stand beside a plain value:
// it is a namespace declaration or xml:lang.
func xmlNoContentAttr(raw xml.Name) bool {
	return raw.Space == "xmlns" || raw == xml.Name{Local: "xmlns"} || raw == xml.Name{Space: "xml", Local: "lang"}
}

func xmlHasBase(raw []xml.Attr) bool {
	return slices.ContainsFunc(raw, func(attr xml.Attr) bool { return attr.Name == xml.Name{Space: "xml", Local: "base"} })
}

// xmlRepeatedAttr reports whether two attributes on one element share a name,
// which XML forbids and encoding/xml does not reject.
func xmlRepeatedAttr(attrs []xml.Attr) bool {
	names := make(map[xml.Name]bool, len(attrs))
	for _, attr := range attrs {
		names[attr.Name] = true
	}
	return len(names) < len(attrs)
}

func xmlBlank(text string) bool { return strings.Trim(text, " \t\r\n\ufeff") == "" }

// inspectMetadataXML reads prefixes with one decoder while a second verifies
// matching XML tags and supplies namespaces. It returns stopErr only when ctx
// is canceled or hits its deadline.
func inspectMetadataXML(ctx context.Context, data []byte) (metadataXMLFacts, error, error) {
	if err := ctx.Err(); err != nil {
		return metadataXMLFacts{}, nil, err
	}
	facts := metadataXMLFacts{seen: map[string]bool{}, subjects: map[string]bool{}}
	raw := xml.NewDecoder(bytes.NewReader(data))
	checked := xml.NewDecoder(bytes.NewReader(data))
	var stack []xml.Name
	var langStack []string
	rdfSelected, rdfDepth := false, -1
	descriptionDepth, titleDepth, partDepth := -1, -1, -1
	itemDepth := -1
	// A part with qualifiers has its value in an rdf:value element.
	valueParent, valueDepth := -1, -1
	rootSeen, rdfSeen, valueSeen := false, false, false
	rdfName := func(name xml.Name, local string) bool { return name == xml.Name{Space: rdfNamespace, Local: local} }
	var text strings.Builder
	tokens := 0

	for {
		if tokens&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return metadataXMLFacts{}, nil, err
			}
		}
		tokens++
		token, rawErr := raw.RawToken()
		checkedToken, checkedErr := checked.Token()
		if rawErr == io.EOF {
			if checkedErr != io.EOF || len(stack) != 0 {
				return metadataXMLFacts{}, io.ErrUnexpectedEOF, nil
			}
			return facts, nil, nil
		}
		if rawErr != nil {
			return metadataXMLFacts{}, rawErr, nil
		}
		if checkedErr != nil {
			return metadataXMLFacts{}, checkedErr, nil
		}

		switch token := token.(type) {
		case xml.StartElement:
			resolved, ok := checkedToken.(xml.StartElement)
			if !ok || len(resolved.Attr) != len(token.Attr) {
				return metadataXMLFacts{}, io.ErrUnexpectedEOF, nil
			}
			// XMP has one RDF element, which holds only Descriptions. It is the root or
			// directly in the root. There one with an undeclared prefix counts too: its
			// name still has the prefix as the namespace.
			undeclared := token.Name.Space != "" && token.Name == resolved.Name
			isRDF := rdfName(resolved.Name, "RDF") || undeclared && len(stack) <= 1 && resolved.Name.Local == "RDF"
			switch {
			// A base can turn rdf:about into the name of something else than the document.
			case (len(stack) == 0 || isRDF || len(stack) == rdfDepth) && xmlHasBase(token.Attr):
				facts.unclear = true
			case len(stack) == 0 && (rootSeen || !isRDF && resolved.Name.Space != xmpNamespace),
				isRDF && (rdfSeen || len(stack) > 1),
				len(stack) == rdfDepth && !rdfName(resolved.Name, "Description"),
				xmlRepeatedAttr(resolved.Attr):
				facts.unclear = true
			}
			rootSeen, rdfSeen = true, rdfSeen || isRDF
			curLang := ""
			if len(langStack) > 0 {
				curLang = langStack[len(langStack)-1]
			}
			for _, attr := range token.Attr {
				if attr.Name == (xml.Name{Space: "xml", Local: "lang"}) {
					curLang = attr.Value
				}
			}
			// Track every rdf:Alt language-alternative container inside the first rdf:RDF,
			// including nested rdf:Alt containers inside structured rdf:li items.
			if descriptionDepth >= 0 && len(stack) > descriptionDepth {
				top := facts.metaLang.top()
				if top != nil && top.itemDepth > 0 && len(stack) >= top.itemDepth {
					top.itemResource = true
				}
				switch {
				case rdfName(resolved.Name, "Alt"):
					facts.metaLang.openAlt(len(stack) + 1)
				case top != nil && len(stack) == top.depth && rdfName(resolved.Name, "li"):
					isResource := slices.ContainsFunc(resolved.Attr, func(a xml.Attr) bool {
						return (rdfName(a.Name, "parseType") && a.Value == "Resource") || rdfName(a.Name, "resource")
					})
					facts.metaLang.openAltItem(len(stack)+1, curLang, isResource)
				}
			}
			// A title is a plain value or an array of items with plain values.
			if titleDepth > 0 {
				array := rdfName(resolved.Name, "Alt") || rdfName(resolved.Name, "Seq") || rdfName(resolved.Name, "Bag")
				switch {
				case len(stack) == titleDepth && array:
					if facts.title.arrays++; facts.title.arrays > 1 {
						facts.title.why = WhyTitleForm
					}
					if rdfName(resolved.Name, "Alt") {
						facts.title.isAlt = true
					}
					facts.title.attributes(token.Attr)
				case len(stack) == titleDepth+1 && rdfName(resolved.Name, "li"):
					itemDepth = len(stack) + 1
					facts.title.openItem(token.Attr, curLang)
					facts.title.attributes(token.Attr)
				default:
					facts.title.why = WhyTitleForm
				}
			}
			if partDepth > 0 {
				switch {
				case len(stack) == valueParent && rdfName(resolved.Name, "value"):
					valueDepth = len(stack) + 1
					facts.unclear = facts.unclear || valueSeen
					valueSeen = true
					for _, attr := range token.Attr {
						facts.unclear = facts.unclear || !xmlNoContentAttr(attr.Name)
					}
				case len(stack) == partDepth && valueParent < 0 && rdfName(resolved.Name, "Description"):
					valueParent = len(stack) + 1
					facts.unclear = facts.unclear || !xmlBlank(text.String())
					for _, attr := range resolved.Attr {
						facts.unclear = facts.unclear || attr.Name.Space == rdfNamespace
					}
					text.Reset()
				case valueParent < 0 || valueDepth > 0:
					facts.wrongIdentification = true // An array, not an integer.
				case len(stack) == partDepth && valueParent > partDepth:
					facts.unclear = true // Something beside the Description.
				}
			} else if !rdfSelected && rdfName(resolved.Name, "RDF") {
				rdfSelected, rdfDepth = true, len(stack)+1
				facts.hasRDF = true
			} else if rdfDepth > 0 && descriptionDepth < 0 && len(stack) == rdfDepth && rdfName(resolved.Name, "Description") {
				descriptionDepth = len(stack) + 1
				named := false
				for i, attr := range token.Attr {
					if rdfName(resolved.Attr[i].Name, "about") {
						named, facts.subjects[attr.Value] = true, true
					} else if resolved.Attr[i].Name.Space == rdfNamespace {
						facts.unclear = true // Such as rdf:nodeID, which names something else.
					}
					if facts.identification(attr.Name, resolved.Attr[i].Name) {
						facts.part = attr.Value
					}
					if resolved.Attr[i].Name == (xml.Name{Space: dcNamespace, Local: "title"}) {
						facts.titleAttributeSeen = true
						facts.title.why = WhyTitleForm
					}
					if about := attr.Value; about != "" && rdfName(resolved.Attr[i].Name, "about") {
						if facts.about != "" && facts.about != about {
							facts.conflictingSubject = true
							facts.wrongIdentification = true
						}
						facts.about = about
					}
				}
				facts.unclear = facts.unclear || !named || len(facts.subjects) > 1
			} else if descriptionDepth >= 0 && len(stack) == descriptionDepth {
				if facts.identification(token.Name, resolved.Name) {
					partDepth, valueParent, valueSeen = len(stack)+1, -1, false
					text.Reset()
					for i, attr := range resolved.Attr {
						if rdfName(attr.Name, "parseType") && attr.Value == "Resource" {
							valueParent = partDepth
						} else if !xmlNoContentAttr(token.Attr[i].Name) {
							facts.unclear = true
						}
						// A reference to a resource is not an integer.
						facts.wrongIdentification = facts.wrongIdentification || rdfName(attr.Name, "resource")
					}
				} else if resolved.Name == (xml.Name{Space: dcNamespace, Local: "title"}) {
					titleDepth = len(stack) + 1
					facts.titleElementSeen = true
					facts.title.open(curLang)
					facts.title.attributes(token.Attr)
					text.Reset()
				}
			}
			stack = append(stack, token.Name)
			langStack = append(langStack, curLang)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1] != token.Name {
				return metadataXMLFacts{}, io.ErrUnexpectedEOF, nil
			}
			if valueDepth == len(stack) {
				valueDepth = -1
			}
			if partDepth == len(stack) {
				facts.part = text.String()
				partDepth, valueParent = -1, -1
			}
			if titleDepth == len(stack) {
				// Any direct dc:title element with non-whitespace text satisfies
				// presence, so a later blank dc:title does not clear an earlier one.
				if strings.TrimSpace(text.String()) != "" {
					facts.titleHasText = true
				}
				facts.title.close(&facts.metaLang)
				titleDepth = -1
			}
			if itemDepth == len(stack) {
				facts.title.closeItem(&facts.metaLang)
				itemDepth = -1
			}
			if top := facts.metaLang.top(); top != nil {
				if top.itemDepth == len(stack) {
					facts.metaLang.closeAltItem()
				}
				if top.depth == len(stack) {
					facts.metaLang.closeAlt()
				}
			}
			if descriptionDepth == len(stack) {
				descriptionDepth = -1
			}
			if rdfDepth == len(stack) {
				rdfDepth = 0
			}
			stack = stack[:len(stack)-1]
			langStack = langStack[:len(langStack)-1]
		case xml.CharData:
			switch len(stack) {
			case 0, rdfDepth, descriptionDepth, valueParent: // Only elements belong here.
				facts.unclear = facts.unclear || !xmlBlank(string(token))
			case partDepth:
				facts.unclear = facts.unclear || valueParent > 0 && !xmlBlank(string(token))
			}
			if top := facts.metaLang.top(); top != nil && top.itemDepth == len(stack) && !top.itemResource {
				top.itemText = append(top.itemText, token...)
			}
			switch {
			case itemDepth == len(stack):
				facts.title.item.Write(token)
			case titleDepth == len(stack):
				facts.title.plain.Write(token)
			case titleDepth > 0 && len(stack) == titleDepth+1 && !xmlBlank(string(token)):
				facts.title.why = WhyTitleForm // Text in an array, outside its items.
			}
			if titleDepth > 0 || valueDepth > 0 || partDepth > 0 && valueParent < 0 {
				text.Write(token)
			}
		}
	}
}
