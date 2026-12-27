package document

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

const (
	metaPass           = "pass"
	metaStreamMissing  = "fail metadata-stream-missing"
	metaTypeMissing    = "fail metadata-type-missing"
	metaTypeInvalid    = "fail metadata-type-invalid"
	metaSubtypeMissing = "fail metadata-subtype-missing"
	metaSubtypeInvalid = "fail metadata-subtype-invalid"
	metaTypeSubInvalid = "fail metadata-type-and-subtype-invalid"
	metaXMLMalformed   = "fail metadata-xml-malformed"
	metaRDFMissing     = "fail metadata-rdf-missing"
	metaPartMissing    = "fail pdf-ua-identifier-missing"
	metaPartInvalid    = "fail pdf-ua-identifier-invalid"
	metaPartPrefix     = "fail pdf-ua-identifier-wrong-prefix"
	metaPartRepeated   = "fail pdf-ua-identifier-repeated"
	metaPartSubject    = "fail pdf-ua-identifier-subject-conflict"
	metaPart2          = "fail identified-as-pdf-ua-2"
	metaTitleMissing   = "fail document-title-missing"
	metaTitleEmpty     = "fail document-title-empty"
	metaTitleAttr      = "fail document-title-attribute"
	metaWrongType      = "undecided wrong-type"
	metaUnread         = "undecided object-unreadable"
	metaLost           = "undecided object-missing"
	metaTwice          = "undecided duplicate-key"
	metaLimit          = "undecided metadata-byte-limit"
	metaSubtype        = "undecided metadata-subtype-unsupported"
	metaFilter         = "undecided metadata-filter-unsupported"
	metaCryptFilter    = "undecided metadata-crypt-filter-unsupported"
	metaExternal       = "undecided external-metadata-stream"
	metaDecode         = "undecided metadata-decode-failed"
	metaEncodingUnsup  = "undecided metadata-xml-encoding-unsupported"
	metaVersionUnsup   = "undecided metadata-xml-version-unsupported"
	metaDTDUnsup       = "undecided metadata-xml-dtd-unsupported"
	metaDepthLimit     = "undecided metadata-xml-depth-limit"
	metaXMLUnsup       = "undecided metadata-xml-unsupported"
)

func metaDocWithXML(t *testing.T, xmp string, present bool) *facts.Document {
	t.Helper()
	if !present {
		return open(t, pdftest.TitleV2(nil, nil))
	}
	return open(t, pdftest.TitleV2(nil, &xmp))
}

func metaFileWithEntry(entry string, objects ...string) []byte {
	return pdftest.Serialize(append(pdftest.DocumentFlagObjects(entry, ""), objects...))
}

func utf16Bytes(s string, bigEndian, bom bool) []byte {
	units := utf16.Encode([]rune(s))
	var out bytes.Buffer
	if bom {
		if bigEndian {
			out.Write([]byte{0xFE, 0xFF})
		} else {
			out.Write([]byte{0xFF, 0xFE})
		}
	}
	order := binary.ByteOrder(binary.LittleEndian)
	if bigEndian {
		order = binary.BigEndian
	}
	for _, u := range units {
		var buf [2]byte
		order.PutUint16(buf[:], u)
		out.Write(buf[:])
	}
	return out.Bytes()
}

func utf32Bytes(s string, bigEndian, bom bool) []byte {
	var out bytes.Buffer
	if bom {
		if bigEndian {
			out.Write([]byte{0x00, 0x00, 0xFE, 0xFF})
		} else {
			out.Write([]byte{0xFF, 0xFE, 0x00, 0x00})
		}
	}
	order := binary.ByteOrder(binary.LittleEndian)
	if bigEndian {
		order = binary.BigEndian
	}
	for _, r := range s {
		var buf [4]byte
		order.PutUint32(buf[:], uint32(r))
		out.Write(buf[:])
	}
	return out.Bytes()
}

func TestMetadataStreamAndFields(t *testing.T) {
	const (
		rdf   = `xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"`
		ua    = `xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"`
		dc    = `xmlns:dc="http://purl.org/dc/elements/1.1/"`
		title = `<dc:title>Example title</dc:title>`
	)
	for _, tc := range []struct {
		name     string
		check    func(context.Context, *facts.Document) (rule.Result, error)
		xml      string
		present  bool
		expected string
	}{
		{"part-attribute", PDFUAIdentifier, `<rdf:RDF ` + rdf + ` ` + ua + `><rdf:Description pdfuaid:part="1"/></rdf:RDF>`, true, metaPass},
		{"part-element", PDFUAIdentifier, `<rdf:RDF ` + rdf + ` ` + ua + `><rdf:Description><pdfuaid:part>1</pdfuaid:part></rdf:Description></rdf:RDF>`, true, metaPass},
		{"empty-part", PDFUAIdentifier, `<rdf:RDF ` + rdf + ` ` + ua + `><rdf:Description pdfuaid:part=""/></rdf:RDF>`, true, metaPartInvalid},
		{"other-namespace", PDFUAIdentifier, `<rdf:RDF ` + rdf + ` xmlns:pdfuaid="urn:uaid"><rdf:Description pdfuaid:part="1"/></rdf:RDF>`, true, metaPartMissing},
		{"part-no-rdf", PDFUAIdentifier, `<wrapper/>`, true, metaRDFMissing},
		{"part-no-part", PDFUAIdentifier, `<rdf:RDF ` + rdf + `><rdf:Description/></rdf:RDF>`, true, metaPartMissing},
		{"part-malformed", PDFUAIdentifier, `<wrapper>`, true, metaXMLMalformed},
		{"part-no-stream", PDFUAIdentifier, "", false, metaStreamMissing},
		{"part-nested", PDFUAIdentifier, `<rdf:RDF ` + rdf + ` ` + ua + `><rdf:Description><wrapper><pdfuaid:part>1</pdfuaid:part></wrapper></rdf:Description></rdf:RDF>`, true, metaPartMissing},
		{"part-alias-prefix", PDFUAIdentifier, `<rdf:RDF ` + rdf + ` xmlns:p="http://www.aiim.org/pdfua/ns/id/"><rdf:Description p:part="1"/></rdf:RDF>`, true, metaPartPrefix},
		{"part-first-rdf-only", PDFUAIdentifier, `<root ` + rdf + ` ` + ua + `><rdf:RDF><rdf:Description/></rdf:RDF><rdf:RDF><rdf:Description pdfuaid:part="1"/></rdf:RDF></root>`, true, metaPartMissing},

		{"title-text", MetadataTitle, `<rdf:RDF ` + rdf + ` ` + dc + `><rdf:Description>` + title + `</rdf:Description></rdf:RDF>`, true, metaPass},
		{"title-no-rdf", MetadataTitle, `<wrapper/>`, true, metaRDFMissing},
		{"title-no-title", MetadataTitle, `<rdf:RDF ` + rdf + `><rdf:Description/></rdf:RDF>`, true, metaTitleMissing},
		{"title-empty", MetadataTitle, `<rdf:RDF ` + rdf + ` ` + dc + `><rdf:Description><dc:title/></rdf:Description></rdf:RDF>`, true, metaTitleEmpty},
		{"title-attribute", MetadataTitle, `<rdf:RDF ` + rdf + ` ` + dc + `><rdf:Description dc:title="Example title"/></rdf:RDF>`, true, metaTitleAttr},
		{"title-nested", MetadataTitle, `<rdf:RDF ` + rdf + ` ` + dc + `><rdf:Description><wrapper>` + title + `</wrapper></rdf:Description></rdf:RDF>`, true, metaTitleMissing},
		{"title-first-rdf-only", MetadataTitle, `<root ` + rdf + ` ` + dc + `><rdf:RDF><rdf:Description/></rdf:RDF><rdf:RDF><rdf:Description>` + title + `</rdf:Description></rdf:RDF></root>`, true, metaTitleMissing},
		{"title-malformed", MetadataTitle, `<wrapper>`, true, metaXMLMalformed},
		{"title-no-stream", MetadataTitle, "", false, metaStreamMissing},
		{"title-whitespace", MetadataTitle, "<rdf:RDF " + rdf + " " + dc + "><rdf:Description><dc:title> \t\n </dc:title></rdf:Description></rdf:RDF>", true, metaTitleEmpty},
		{"title-second-empty-passes", MetadataTitle, `<rdf:RDF ` + rdf + ` ` + dc + `><rdf:Description>` + title + `<dc:title/></rdf:Description></rdf:RDF>`, true, metaPass},
		{"title-second-whitespace-passes", MetadataTitle, `<rdf:RDF ` + rdf + ` ` + dc + `><rdf:Description>` + title + `<dc:title> </dc:title></rdf:Description></rdf:RDF>`, true, metaPass},
		{"title-second-description-blank-passes", MetadataTitle, `<rdf:RDF ` + rdf + ` ` + dc + `><rdf:Description>` + title + `</rdf:Description><rdf:Description><dc:title/></rdf:Description></rdf:RDF>`, true, metaPass},

		{"stream-present", MetadataStreamPresent, `<wrapper/>`, true, metaPass},
		{"stream-malformed-xml-passes", MetadataStreamPresent, `<wrapper>`, true, metaPass},
		{"stream-empty-bytes-passes", MetadataStreamPresent, "", true, metaPass},
		{"stream-absent", MetadataStreamPresent, "", false, metaStreamMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := metaDocWithXML(t, tc.xml, tc.present)
			if got := answer(t, doc, tc.check); got != tc.expected {
				t.Errorf("answer = %q, want %q", got, tc.expected)
			}
		})
	}
}

// TestMetadataStreamTable315Declarations verifies ISO 32000-1 14.3.2 Table 315:
// Type /Metadata and Subtype /XML are required on the metadata stream dictionary,
// while identification and title keep proven XML field judgments independently.
func TestMetadataStreamTable315Declarations(t *testing.T) {
	part2XMP := strings.Replace(pdftest.CatalogXMP, "<pdfuaid:part>1</pdfuaid:part>", "<pdfuaid:part>2</pdfuaid:part>", 1)
	for _, tc := range []struct {
		name               string
		header             string
		xmp                string
		extra              []string
		damaged            bool
		stream, part, titl string
	}{
		{"direct valid Type and Subtype", "/Type /Metadata /Subtype /XML", pdftest.CatalogXMP, nil, false, metaPass, metaPass, metaPass},
		{"indirect valid Type", "/Type 7 0 R /Subtype /XML", pdftest.CatalogXMP, []string{"/Metadata"}, false, metaPass, metaPass, metaPass},
		{"indirect valid Subtype", "/Type /Metadata /Subtype 7 0 R", pdftest.CatalogXMP, []string{"/XML"}, false, metaPass, metaPass, metaPass},
		{"missing Type keeps valid part and title", "/Subtype /XML", pdftest.CatalogXMP, nil, false, metaTypeMissing, metaPass, metaPass},
		{"null Type keeps valid part and title", "/Type null /Subtype /XML", pdftest.CatalogXMP, nil, false, metaTypeMissing, metaPass, metaPass},
		{"indirect null Type keeps valid part and title", "/Type 7 0 R /Subtype /XML", pdftest.CatalogXMP, []string{"null"}, false, metaTypeMissing, metaPass, metaPass},
		{"proven undefined Type (wrong gen) fails stream keeps XML", "/Type 7 1 R /Subtype /XML", pdftest.CatalogXMP, []string{"/Metadata"}, false, metaTypeMissing, metaPass, metaPass},
		{"wrong Type /Foo keeps valid part and title", "/Type /Foo /Subtype /XML", pdftest.CatalogXMP, nil, false, metaTypeInvalid, metaPass, metaPass},
		{"wrong Type /Foo keeps clear PDF/UA-2", "/Type /Foo /Subtype /XML", part2XMP, nil, false, metaTypeInvalid, metaPart2, metaPass},
		{"indirect wrong Type /Foo", "/Type 7 0 R /Subtype /XML", pdftest.CatalogXMP, []string{"/Foo"}, false, metaTypeInvalid, metaPass, metaPass},
		{"Type over 32 reference hops undecided stream", "/Type 7 0 R /Subtype /XML", pdftest.CatalogXMP, references(7, 33, "/Metadata"), false, metaUnread, metaPass, metaPass},
		{"duplicate Type undecided stream keeps part and title", "/Type /Metadata /Type /Other /Subtype /XML", pdftest.CatalogXMP, nil, false, metaTwice, metaPass, metaPass},
		{"missing Subtype fails stream, undecided part and title", "/Type /Metadata", pdftest.CatalogXMP, nil, false, metaSubtypeMissing, metaSubtype, metaSubtype},
		{"null Subtype fails stream, undecided part and title", "/Type /Metadata /Subtype null", pdftest.CatalogXMP, nil, false, metaSubtypeMissing, metaSubtype, metaSubtype},
		{"indirect null Subtype fails stream", "/Type /Metadata /Subtype 7 0 R", pdftest.CatalogXMP, []string{"null"}, false, metaSubtypeMissing, metaSubtype, metaSubtype},
		{"proven undefined Subtype fails stream", "/Type /Metadata /Subtype 90 0 R", pdftest.CatalogXMP, nil, false, metaSubtypeMissing, metaSubtype, metaSubtype},
		{"wrong Subtype /Other fails stream", "/Type /Metadata /Subtype /Other", pdftest.CatalogXMP, nil, false, metaSubtypeInvalid, metaSubtype, metaSubtype},
		{"wrong Subtype string fails stream", "/Type /Metadata /Subtype (XML)", pdftest.CatalogXMP, nil, false, metaSubtypeInvalid, metaSubtype, metaSubtype},
		{"indirect wrong Subtype /Other fails stream", "/Type /Metadata /Subtype 7 0 R", pdftest.CatalogXMP, []string{"/Other"}, false, metaSubtypeInvalid, metaSubtype, metaSubtype},
		{"duplicate Subtype undecided all", "/Type /Metadata /Subtype /XML /Subtype /XML", pdftest.CatalogXMP, nil, false, metaTwice, metaTwice, metaTwice},
		{"both missing Type and Subtype", "", pdftest.CatalogXMP, nil, false, metaTypeSubInvalid, metaSubtype, metaSubtype},
		{"both wrong Type and Subtype", "/Type /Foo /Subtype /Bar", pdftest.CatalogXMP, nil, false, metaTypeSubInvalid, metaSubtype, metaSubtype},
		{"wrong Type with unsupported filter still fails stream", "/Type /Foo /Subtype /XML /Filter /DCTDecode", pdftest.CatalogXMP, nil, false, metaTypeInvalid, metaFilter, metaFilter},
		{"Type reference loop undecided stream keeps XML", "/Type 7 0 R /Subtype /XML", pdftest.CatalogXMP, []string{"8 0 R", "7 0 R"}, false, metaUnread, metaPass, metaPass},
		{"Subtype reference loop undecided all", "/Type /Metadata /Subtype 7 0 R", pdftest.CatalogXMP, []string{"8 0 R", "7 0 R"}, false, metaUnread, metaUnread, metaUnread},
		{"damaged file unresolved Type (wrong gen) stays undecided on stream", "/Type 7 1 R /Subtype /XML", pdftest.CatalogXMP, []string{"/Metadata"}, true, metaLost, metaPass, metaPass},
		{"damaged file unresolved Subtype stays undecided", "/Type /Metadata /Subtype 90 0 R", pdftest.CatalogXMP, nil, true, metaLost, metaLost, metaLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := metaFileWithEntry("/Metadata 6 0 R", append([]string{pdftest.Stream(tc.header, tc.xmp)}, tc.extra...)...)
			if tc.damaged {
				data = needsRepair(data)
			}
			doc := open(t, data)
			if got := answer(t, doc, MetadataStreamPresent); got != tc.stream {
				t.Errorf("stream = %q, want %q", got, tc.stream)
			}
			if got := answer(t, doc, PDFUAIdentifier); got != tc.part {
				t.Errorf("part = %q, want %q", got, tc.part)
			}
			if got := answer(t, doc, MetadataTitle); got != tc.titl {
				t.Errorf("title = %q, want %q", got, tc.titl)
			}
		})
	}
}

// TestMetadataXMLEncodingsAndNegativeControls verifies that credible non-UTF-8
// XML encodings yield named undecided for part/title while stream presence stays
// independent, and that malformed UTF-8 and NUL damage remain failures.
func TestMetadataXMLEncodingsAndNegativeControls(t *testing.T) {
	xpacket := "<?xpacket begin=\"\ufeff\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n" + pdftest.CatalogXMP + "\n<?xpacket end=\"w\"?>"
	withDecl := func(enc string) string {
		return fmt.Sprintf("<?xml version=\"1.0\" encoding=\"%s\"?>\n%s", enc, pdftest.CatalogXMP)
	}
	for _, tc := range []struct {
		name               string
		payload            []byte
		stream, part, titl string
	}{
		{"valid UTF-8 BOM passes all", append([]byte{0xEF, 0xBB, 0xBF}, []byte(pdftest.CatalogXMP)...), metaPass, metaPass, metaPass},
		{"UTF-16LE BOM", utf16Bytes(pdftest.CatalogXMP, false, true), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"UTF-16BE BOM", utf16Bytes(pdftest.CatalogXMP, true, true), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"UTF-16LE BOM xpacket", utf16Bytes(xpacket, false, true), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"UTF-16LE BOM-less", utf16Bytes(withDecl("UTF-16"), false, false), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"UTF-16BE BOM-less", utf16Bytes(withDecl("UTF-16"), true, false), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"UTF-32LE BOM", utf32Bytes(pdftest.CatalogXMP, false, true), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"UTF-32BE BOM", utf32Bytes(pdftest.CatalogXMP, true, true), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"UTF-32LE BOM-less", utf32Bytes(withDecl("UTF-32"), false, false), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"UTF-32BE BOM-less", utf32Bytes(withDecl("UTF-32"), true, false), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"ISO-8859-1 decl", []byte(strings.Replace(withDecl("ISO-8859-1"), "Original", "Caf\xe9", 1)), metaPass, metaEncodingUnsup, metaEncodingUnsup},

		// Negative controls: no blanket NUL exemption; true malformed XML stays fail.
		{"malformed UTF-8", []byte("<wrapper>"), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"malformed UTF-8 BOM", append([]byte{0xEF, 0xBB, 0xBF}, []byte("<wrapper>")...), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"UTF-8 NUL damage", []byte(pdftest.CatalogXMP[:20] + "\x00" + pdftest.CatalogXMP[20:]), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"leading NUL before UTF-8", append([]byte{0x00}, []byte(pdftest.CatalogXMP)...), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"UTF-16LE NUL code unit", append(utf16Bytes("<x/>", false, true), 0, 0), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"UTF-32LE NUL code unit", append(utf32Bytes("<x/>", false, true), 0, 0, 0, 0), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"ISO-8859-1 decl with NUL damage", []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\x00<x/>"), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"bare UTF-16LE BOM", []byte{0xFF, 0xFE}, metaPass, metaXMLMalformed, metaXMLMalformed},
		{"UTF-16LE plain non-XML", utf16Bytes("not xml", false, true), metaPass, metaXMLMalformed, metaXMLMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, metaFileWithEntry("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", string(tc.payload))))
			if got := answer(t, doc, MetadataStreamPresent); got != tc.stream {
				t.Errorf("stream = %q, want %q", got, tc.stream)
			}
			if got := answer(t, doc, PDFUAIdentifier); got != tc.part {
				t.Errorf("part = %q, want %q", got, tc.part)
			}
			if got := answer(t, doc, MetadataTitle); got != tc.titl {
				t.Errorf("title = %q, want %q", got, tc.titl)
			}
			if tc.part == metaEncodingUnsup {
				res, err := PDFUAIdentifier(t.Context(), doc)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(res.Findings[0].Message, "set pdfuaid:part to 1") {
					t.Errorf("unsupported-encoding part message must not advise relabelling: %q", res.Findings[0].Message)
				}
			}
		})
	}
}

// Info dictionary is never a substitute for the catalog Metadata stream or dc:title
// (ISO 14289-1, 7.1: "an ISO 14289-1 conforming reader shall ignore it").
func TestMetadataInfoIsNotASubstitute(t *testing.T) {
	info := "Title Only In Info"
	doc := open(t, pdftest.TitleV2(&info, nil))
	for _, tc := range []struct {
		name  string
		check func(context.Context, *facts.Document) (rule.Result, error)
		want  string
	}{
		{"stream", MetadataStreamPresent, metaStreamMissing},
		{"part", PDFUAIdentifier, metaStreamMissing},
		{"title", MetadataTitle, metaStreamMissing},
	} {
		if got := answer(t, doc, tc.check); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
	noTitleXMP := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"><pdfuaid:part>1</pdfuaid:part></rdf:Description></rdf:RDF></x:xmpmeta>`
	docWithStream := open(t, pdftest.TitleV2(&info, &noTitleXMP))
	if got := answer(t, docWithStream, MetadataStreamPresent); got != metaPass {
		t.Errorf("stream = %q, want pass", got)
	}
	if got := answer(t, docWithStream, PDFUAIdentifier); got != metaPass {
		t.Errorf("part = %q, want pass", got)
	}
	if got := answer(t, docWithStream, MetadataTitle); got != metaTitleMissing {
		t.Errorf("title = %q, want %q", got, metaTitleMissing)
	}
}

// TestMetadataSiblingIndependence ensures a broken or unreadable sibling property
// does not mask a known title or PDF/UA identification verdict, and stream presence
// stays independent of XML extraction.
func TestMetadataSiblingIndependence(t *testing.T) {
	const (
		part  = "<pdfuaid:part>1</pdfuaid:part>"
		title = "<dc:title><rdf:Alt><rdf:li xml:lang=\"x-default\">Original test document</rdf:li></rdf:Alt></dc:title>"
	)
	replace := func(pairs ...string) *facts.Document {
		xmp := pdftest.CatalogXMP
		for i := 0; i < len(pairs); i += 2 {
			if !strings.Contains(xmp, pairs[i]) {
				t.Fatalf("missing %q in fixture", pairs[i])
			}
			xmp = strings.Replace(xmp, pairs[i], pairs[i+1], 1)
		}
		return open(t, pdftest.Catalog(xmp))
	}

	for _, tc := range []struct {
		name               string
		doc                *facts.Document
		stream, part, titl string
	}{
		{
			"clear part 2 with valid title",
			replace(part, "<pdfuaid:part>2</pdfuaid:part>"),
			metaPass, metaPart2, metaPass,
		},
		{
			"wrong prefix on part with valid title",
			replace("xmlns:pdfuaid=", "xmlns:ua=", part, "<ua:part>1</ua:part>"),
			metaPass, metaPartPrefix, metaPass,
		},
		{
			"default namespace on part with valid title",
			replace(`xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"`, "", part, `<part xmlns="http://www.aiim.org/pdfua/ns/id/">1</part>`),
			metaPass, metaPartPrefix, metaPass,
		},
		{
			"repeated part with valid title",
			replace(part, part+part),
			metaPass, metaPartRepeated, metaPass,
		},
		{
			"conflicting rdf:about with valid title",
			replace(`rdf:about=""`, `rdf:about="urn:a"`, "</rdf:RDF>", `<rdf:Description rdf:about="urn:b"/></rdf:RDF>`),
			metaPass, metaPartSubject, metaPass,
		},
		{
			"valid part 1 with empty localized title array",
			replace("Original test document", "   "),
			metaPass, metaPass, metaTitleEmpty,
		},
		{
			"valid part 1 with localized empty x-default and nonempty en title",
			replace(`<rdf:li xml:lang="x-default">Original test document</rdf:li>`, `<rdf:li xml:lang="x-default"></rdf:li><rdf:li xml:lang="en">English Title</rdf:li>`),
			metaPass, metaPass, metaPass,
		},
		{
			"valid part 1 with localized nonempty x-default and empty de title",
			replace(`<rdf:li xml:lang="x-default">Original test document</rdf:li>`, `<rdf:li xml:lang="x-default">Main Title</rdf:li><rdf:li xml:lang="de"></rdf:li>`),
			metaPass, metaPass, metaPass,
		},
		{
			"valid part 1 with all localized entries blank",
			replace(`<rdf:li xml:lang="x-default">Original test document</rdf:li>`, `<rdf:li xml:lang="x-default"></rdf:li><rdf:li xml:lang="en">  &#x09;&#x0A; </rdf:li>`),
			metaPass, metaPass, metaTitleEmpty,
		},
		{
			"valid part 1 with comment-only dc:title",
			replace(title, "<dc:title><!-- comment --></dc:title>"),
			metaPass, metaPass, metaTitleEmpty,
		},
		{
			"valid part 1 with CDATA dc:title",
			replace("Original test document", "<![CDATA[Real Title]]>"),
			metaPass, metaPass, metaPass,
		},
		{
			"valid part 1 with alternate dc prefix (recommended, not required)",
			replace(`xmlns:dc=`, `xmlns:d=`, `<dc:title>`, `<d:title>`, `</dc:title>`, `</d:title>`),
			metaPass, metaPass, metaPass,
		},
		{
			"valid part 1 with foreign dc namespace",
			replace(`http://purl.org/dc/elements/1.1/`, `http://example.com/dc/`),
			metaPass, metaPass, metaTitleMissing,
		},
		{
			"valid part 1 with attribute dc:title",
			replace(title, "", `rdf:about=""`, `rdf:about="" dc:title="Attr Title"`),
			metaPass, metaPass, metaTitleAttr,
		},
		{
			"clear part 2 with xml:base on dc:title stays clear",
			replace(part, "<pdfuaid:part>2</pdfuaid:part>", `<dc:title>`, `<dc:title xml:base="https://example.org/other.pdf">`),
			metaPass, metaPart2, metaPass,
		},
		{
			"part 2 with xml:base on Description suppresses part 2 explanation but keeps title",
			replace(part, "<pdfuaid:part>2</pdfuaid:part>", `rdf:about=""`, `rdf:about="" xml:base="https://example.org/other.pdf"`),
			metaPass, metaPartInvalid, metaPass,
		},
		{"malformed XML fails part and title while stream still passes", open(t, pdftest.Catalog("<x:xmpmeta><broken>")), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"duplicate xmlns:pdfuaid fails part and title while stream passes", open(t, pdftest.Catalog(strings.Replace(pdftest.CatalogXMP, `xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"`, `xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"`, 1))), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"duplicate rdf:about fails part and title while stream passes", open(t, pdftest.Catalog(strings.Replace(pdftest.CatalogXMP, `rdf:about=""`, `rdf:about="" rdf:about=""`, 1))), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"multiple roots joined packets fails part and title", open(t, pdftest.Catalog(pdftest.CatalogXMP+pdftest.CatalogXMP)), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"text before root fails part and title", open(t, pdftest.Catalog("junk"+pdftest.CatalogXMP)), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"text after root fails part and title", open(t, pdftest.Catalog(pdftest.CatalogXMP+"junk")), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"misplaced xml decl fails part and title", open(t, pdftest.Catalog(" <?xml version=\"1.0\"?>"+pdftest.CatalogXMP)), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"undeclared prefix fails part and title", open(t, pdftest.Catalog(strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<bad:x/></rdf:Description>", 1))), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"XML 1.1 UTF-8 yields undecided version on part and title while stream passes", open(t, pdftest.Catalog("<?xml version=\"1.1\"?>\n"+pdftest.CatalogXMP)), metaPass, metaVersionUnsup, metaVersionUnsup},
		{"XML 1.1 300-space padded decl yields undecided version", open(t, pdftest.Catalog("<?xml"+strings.Repeat(" ", 300)+"version=\"1.1\"?>\n"+pdftest.CatalogXMP)), metaPass, metaVersionUnsup, metaVersionUnsup},
		{"XML 1.1 U+0085 line end yields undecided version", open(t, pdftest.Catalog("<?xml version=\"1.1\"?>\u0085"+pdftest.CatalogXMP)), metaPass, metaVersionUnsup, metaVersionUnsup},
		{"XML 1.1 U+2028 line end yields undecided version", open(t, pdftest.Catalog("<?xml version=\"1.1\"?>\u2028"+pdftest.CatalogXMP)), metaPass, metaVersionUnsup, metaVersionUnsup},
		{"XML 1.2 yields undecided version", open(t, pdftest.Catalog("<?xml version=\"1.2\"?>\n"+pdftest.CatalogXMP)), metaPass, metaVersionUnsup, metaVersionUnsup},
		{"XML 1.10 yields undecided version", open(t, pdftest.Catalog("<?xml version=\"1.10\"?>\n"+pdftest.CatalogXMP)), metaPass, metaVersionUnsup, metaVersionUnsup},
		{"ISO-8859-1 300-space padded decl yields undecided encoding", open(t, pdftest.Catalog("<?xml"+strings.Repeat(" ", 300)+"version=\"1.0\" encoding=\"ISO-8859-1\"?>\n"+pdftest.CatalogXMP)), metaPass, metaEncodingUnsup, metaEncodingUnsup},
		{"XML 1.0 Fifth Ed element name yields undecided unsupported", open(t, pdftest.Catalog(strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<e:ሀ xmlns:e=\"urn:e\"/></rdf:Description>", 1))), metaPass, metaXMLUnsup, metaXMLUnsup},
		{"XML 1.0 Fifth Ed attr name yields undecided unsupported", open(t, pdftest.Catalog(strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<e:x xmlns:e=\"urn:e\" e:Ƞ=\"1\"/></rdf:Description>", 1))), metaPass, metaXMLUnsup, metaXMLUnsup},
		{"XML 1.0 Fifth Ed PI target yields undecided unsupported", open(t, pdftest.Catalog("<?ሀ x?>\n"+pdftest.CatalogXMP)), metaPass, metaXMLUnsup, metaXMLUnsup},
		{"DTD internal entity yields undecided dtd on part and title while stream passes", open(t, pdftest.Catalog("<?xml version=\"1.0\"?><!DOCTYPE x [<!ENTITY fmt \"application/pdf\">]>"+strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<dc:format>&fmt;</dc:format></rdf:Description>", 1))), metaPass, metaDTDUnsup, metaDTDUnsup},
		{"depth over 64 yields undecided depth on part and title while stream passes", open(t, pdftest.Catalog(strings.Repeat("<a>", 65)+strings.Repeat("</a>", 65))), metaPass, metaDepthLimit, metaDepthLimit},
		{"malformed XML 1.1 decl fails part and title", open(t, pdftest.Catalog("<?xml version=\"1.1\""+pdftest.CatalogXMP)), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"XML 2.0 decl fails part and title", open(t, pdftest.Catalog("<?xml version=\"2.0\"?>"+pdftest.CatalogXMP)), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"XML 1. decl fails part and title", open(t, pdftest.Catalog("<?xml version=\"1.\"?>"+pdftest.CatalogXMP)), metaPass, metaXMLMalformed, metaXMLMalformed},
		{"F null passes all three rules", open(t, metaFileWithEntry("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /F null", pdftest.CatalogXMP))), metaPass, metaPass, metaPass},
		{"FFilter without F passes all three rules", open(t, metaFileWithEntry("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter /FlateDecode", pdftest.CatalogXMP))), metaPass, metaPass, metaPass},
		{"undefined indirect FFilter without F passes all three rules", open(t, metaFileWithEntry("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter 99 0 R", pdftest.CatalogXMP))), metaPass, metaPass, metaPass},
		{"cyclic FFilter without F passes all three rules", open(t, metaFileWithEntry("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter 7 0 R", pdftest.CatalogXMP), "8 0 R", "7 0 R")), metaPass, metaPass, metaPass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := answer(t, tc.doc, MetadataStreamPresent); got != tc.stream {
				t.Errorf("stream = %q, want %q", got, tc.stream)
			}
			if got := answer(t, tc.doc, PDFUAIdentifier); got != tc.part {
				t.Errorf("part = %q, want %q", got, tc.part)
			}
			if got := answer(t, tc.doc, MetadataTitle); got != tc.titl {
				t.Errorf("title = %q, want %q", got, tc.titl)
			}
		})
	}
}

// TestMetadataStrictStreamControls verifies strict physical extent and filter
// decoding on the catalog Metadata stream (ISO 32000-1 7.3.8.1-2, Table 5,
// 7.4.3-4): contradictory Length, truncated/trailing Flate, and overflow ASCII85
// yield named undecided on all three rules (while preserving proven Table 315
// failures and preventing false PDF/UA-2 claims from damaged bytes).
func TestMetadataStrictStreamControls(t *testing.T) {
	compress := func(data []byte) []byte {
		var buf bytes.Buffer
		w := zlib.NewWriter(&buf)
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	rawObj := func(dict string, body []byte) string {
		return "<< " + dict + " >>\nstream\n" + string(body) + "\nendstream"
	}
	xmp := []byte(pdftest.CatalogXMP)
	part2 := []byte(strings.Replace(pdftest.CatalogXMP, "<pdfuaid:part>1</pdfuaid:part>", "<pdfuaid:part>2</pdfuaid:part>", 1))
	fl := compress(xmp)
	flPart2 := compress(part2)

	for _, tc := range []struct {
		name               string
		obj                string
		extra              []string
		stream, part, titl string
	}{
		{"Length 9999 on valid packet", rawObj("/Type /Metadata /Subtype /XML /Length 9999", xmp), nil, metaUnread, metaUnread, metaUnread},
		{"Length -5 on valid packet", rawObj("/Type /Metadata /Subtype /XML /Length -5", xmp), nil, metaUnread, metaUnread, metaUnread},
		{"Length 5 plain", rawObj("/Type /Metadata /Subtype /XML /Length 5", xmp), nil, metaUnread, metaUnread, metaUnread},
		{"Length 10 Flate", rawObj("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length 10", fl), nil, metaUnread, metaUnread, metaUnread},
		{"truncated zlib last 4 bytes stripped", rawObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length %d", len(fl)-4), fl[:len(fl)-4]), nil, metaDecode, metaDecode, metaDecode},
		{"zlib with trailing XXXXX", rawObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length %d", len(fl)+5), append(bytes.Clone(fl), []byte("XXXXX")...)), nil, metaDecode, metaDecode, metaDecode},
		{"invalid ASCII85 overflow uuuuu~>", rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 7", []byte("uuuuu~>")), nil, metaDecode, metaDecode, metaDecode},
		{"invalid ASCII85 single-char group a~>", rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 3", []byte("a~>")), nil, metaDecode, metaDecode, metaDecode},
		{"invalid ASCII85 out-of-range digit v~>", rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 3", []byte("v~>")), nil, metaDecode, metaDecode, metaDecode},
		{"invalid ASCII85 missing EOD", rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 10", []byte("9999999999")), nil, metaDecode, metaDecode, metaDecode},
		{"invalid ASCII85 trailing garbage", rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 11", []byte("99999~>XXXX")), nil, metaDecode, metaDecode, metaDecode},
		{"valid ASCII85 9999999999~> decodes to non-XML bytes", rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 12", []byte("9999999999~>")), nil, metaPass, metaXMLMalformed, metaXMLMalformed},
		{"damaged part-2 Flate never claims PDF/UA-2", rawObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length %d", len(flPart2)-4), flPart2[:len(flPart2)-4]), nil, metaDecode, metaDecode, metaDecode},
		{"wrong Type with contradictory Length still fails stream", rawObj("/Type /Foo /Subtype /XML /Length 9999", xmp), nil, metaTypeInvalid, metaUnread, metaUnread},
		{"intact FlateDecode passes all", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode", string(fl)), nil, metaPass, metaPass, metaPass},
		{"intact Crypt Identity + FlateDecode passes all", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter [/Crypt /FlateDecode] /DecodeParms [<< /Name /Identity >> null]", string(fl)), nil, metaPass, metaPass, metaPass},
		{"intact indirect Length passes all", rawObj("/Type /Metadata /Subtype /XML /Length 7 0 R", xmp), []string{fmt.Sprint(len(xmp))}, metaPass, metaPass, metaPass},
		{"intact stream with malformed UTF-8 XML still fails field checks", pdftest.Stream("/Type /Metadata /Subtype /XML", "<wrapper>"), nil, metaPass, metaXMLMalformed, metaXMLMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, metaFileWithEntry("/Metadata 6 0 R", append([]string{tc.obj}, tc.extra...)...))
			if got := answer(t, doc, MetadataStreamPresent); got != tc.stream {
				t.Errorf("stream = %q, want %q", got, tc.stream)
			}
			if got := answer(t, doc, PDFUAIdentifier); got != tc.part {
				t.Errorf("part = %q, want %q", got, tc.part)
			}
			if got := answer(t, doc, MetadataTitle); got != tc.titl {
				t.Errorf("title = %q, want %q", got, tc.titl)
			}
		})
	}
}

func TestMetadataCatalogAndStreamErrors(t *testing.T) {
	goodStream := pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)
	overLimit := pdftest.Stream("/Type /Metadata /Subtype /XML", strings.Repeat(" ", (1<<20)+1))

	for _, tc := range []struct {
		name    string
		entry   string
		objects []string
		want    string
	}{
		{"valid stream", "/Metadata 6 0 R", []string{goodStream}, metaPass},
		{"absent Metadata", "", nil, metaStreamMissing},
		{"null Metadata", "/Metadata null", nil, metaStreamMissing},
		{"indirect null Metadata", "/Metadata 6 0 R", []string{"null"}, metaStreamMissing},
		{"proven undefined Metadata", "/Metadata 90 0 R", nil, metaStreamMissing},
		{"wrong generation Metadata", "/Metadata 6 1 R", []string{goodStream}, metaStreamMissing},
		{"wrong type direct dict", "/Metadata << /Type /Metadata /Subtype /XML >>", nil, metaWrongType},
		{"wrong type indirect dict", "/Metadata 6 0 R", []string{"<< /Type /Metadata /Subtype /XML >>"}, metaWrongType},
		{"wrong type array", "/Metadata [6 0 R]", []string{goodStream}, metaWrongType},
		{"duplicate Metadata key", "/Metadata 6 0 R /Metadata 6 0 R", []string{goodStream}, metaTwice},
		{"duplicate Metadata key escaped", "/Metadata 6 0 R /Meta#64ata null", []string{goodStream}, metaTwice},
		{"unrelated duplicate catalog key", "/PageMode /UseNone /PageMode /UseNone /Metadata 6 0 R", []string{goodStream}, metaPass},
		{"unrelated duplicate stream key", "/Metadata 6 0 R", []string{pdftest.Stream("/Type /Metadata /Subtype /XML /Custom 1 /Custom 2", pdftest.CatalogXMP)}, metaPass},
		{"duplicate Subtype key", "/Metadata 6 0 R", []string{pdftest.Stream("/Type /Metadata /Subtype /XML /Subtype /XML", pdftest.CatalogXMP)}, metaTwice},
		{"reference loop", "/Metadata 6 0 R", []string{"7 0 R", "6 0 R"}, metaUnread},
		{"over 32 reference hops", "/Metadata 6 0 R", references(6, 33, goodStream), metaUnread},
		{"unsupported filter", "/Metadata 6 0 R", []string{pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /DCTDecode", pdftest.CatalogXMP)}, metaFilter},
		{"unsupported Crypt filter", "/Metadata 6 0 R", []string{pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /Bad >>", pdftest.CatalogXMP)}, metaCryptFilter},
		{"external stream", "/Metadata 6 0 R", []string{pdftest.Stream("/Type /Metadata /Subtype /XML /F (external.xml)", "")}, metaExternal},
		{"decode failed", "/Metadata 6 0 R", []string{pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode", "bad-zlib")}, metaDecode},
		{"over byte limit", "/Metadata 6 0 R", []string{overLimit}, metaLimit},
		{"unrelated broken sibling in catalog", "/StructTreeRoot 7 0 R /ViewerPreferences 42 /Metadata 6 0 R", []string{goodStream, "7 0 R"}, metaPass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, metaFileWithEntry(tc.entry, tc.objects...))
			for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MetadataStreamPresent, PDFUAIdentifier, MetadataTitle} {
				if got := answer(t, doc, check); got != tc.want {
					t.Errorf("answer = %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestMetadataCatalogNotRead(t *testing.T) {
	goodStream := pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)
	base := metaFileWithEntry("/Metadata 6 0 R", goodStream)
	replaceCatalog := func(object string) []byte {
		at := bytes.LastIndex(base, []byte("\nxref\n")) + 1
		return needsRepair(slices.Concat(base[:at], []byte("1 0 obj\n"+object+"\nendobj\n"), base[at:]))
	}
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"trailer names another generation", bytes.Replace(base, []byte("/Root 1 0 R"), []byte("/Root 1 1 R"), 1), metaLost},
		{"catalog replaced by number", replaceCatalog("42"), metaUnread},
		{"catalog replaced by stream", replaceCatalog(pdftest.Stream("", "")), metaUnread},
		{"catalog replaced by null", replaceCatalog("null"), metaLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, tc.data)
			for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MetadataStreamPresent, PDFUAIdentifier, MetadataTitle} {
				if got := answer(t, doc, check); got != tc.want {
					t.Errorf("answer = %q, want %q", got, tc.want)
				}
				res, err := check(t.Context(), doc)
				if err != nil {
					t.Fatal(err)
				}
				if len(res.Findings) != 1 || !strings.Contains(res.Findings[0].Message, "document catalog") || strings.Contains(res.Findings[0].Message, "damaged") {
					t.Errorf("unexpected catalog-not-read finding: %+v", res.Findings)
				}
			}
		})
	}
}

func TestMetadataDamagedFile(t *testing.T) {
	goodStream := pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)
	for _, tc := range []struct {
		name    string
		entry   string
		objects []string
		want    string
	}{
		{"valid stream in repaired file", "/Metadata 6 0 R", []string{goodStream}, metaPass},
		{"absent Metadata in repaired file", "", nil, metaStreamMissing},
		{"explicit null in repaired file", "/Metadata null", nil, metaStreamMissing},
		{"indirect null in repaired file", "/Metadata 6 0 R", []string{"null"}, metaStreamMissing},
		{"lost undefined ref in repaired file", "/Metadata 90 0 R", nil, metaLost},
		{"lost wrong generation in repaired file", "/Metadata 6 1 R", []string{goodStream}, metaLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, needsRepair(metaFileWithEntry(tc.entry, tc.objects...)))
			for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MetadataStreamPresent, PDFUAIdentifier, MetadataTitle} {
				if got := answer(t, doc, check); got != tc.want {
					t.Errorf("answer = %q, want %q", got, tc.want)
				}
			}
		})
	}
}

// An incremental update replaces the Metadata stream (ISO 32000-1, 7.5.6).
func TestMetadataNewestRevision(t *testing.T) {
	badXMP := strings.Replace(pdftest.CatalogXMP, "<pdfuaid:part>1</pdfuaid:part>", "<pdfuaid:part>2</pdfuaid:part>", 1)
	data := metaFileWithEntry("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", badXMP))
	at := bytes.LastIndex(data, []byte("startxref\n")) + len("startxref\n")
	previous, _, _ := bytes.Cut(data[at:], []byte("\n"))
	updated := bytes.NewBuffer(bytes.Clone(data))
	object := updated.Len()
	fmt.Fprintf(updated, "6 0 obj\n%s\nendobj\n", pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP))
	xref := updated.Len()
	fmt.Fprintf(updated, "xref\n6 1\n%010d 00000 n \ntrailer\n<< /Size 7 /Root 1 0 R /Prev %s >>\nstartxref\n%d\n%%%%EOF\n", object, previous, xref)

	doc := open(t, updated.Bytes())
	for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MetadataStreamPresent, PDFUAIdentifier, MetadataTitle} {
		if got := answer(t, doc, check); got != metaPass {
			t.Errorf("answer = %q, want pass", got)
		}
	}
}

// Private document text in XMP (such as a secret title or part text) must never
// be echoed in any finding message or facts.
func TestMetadataNoRawPrivateDisclosure(t *testing.T) {
	const secret = "TOP_SECRET_PRIVATE_INPUT_987654"
	xmp := strings.NewReplacer(
		"<pdfuaid:part>1</pdfuaid:part>", "<pdfuaid:part>"+secret+"</pdfuaid:part>",
		"Original test document", "",
	).Replace(pdftest.CatalogXMP)
	xmp = strings.Replace(xmp, "</rdf:Description>", "<dc:description>"+secret+"</dc:description></rdf:Description>", 1)
	doc := open(t, pdftest.Catalog(xmp))
	for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MetadataStreamPresent, PDFUAIdentifier, MetadataTitle} {
		res, err := check(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res.Findings {
			if strings.Contains(f.Message, secret) || strings.Contains(fmt.Sprint(f.Facts), secret) {
				t.Errorf("%s leaked raw private input: %+v", res.RuleID, f)
			}
		}
	}
}

func TestMetadataRulesStoppedAndRetry(t *testing.T) {
	goodStream := pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)
	var flBuf bytes.Buffer
	zw := zlib.NewWriter(&flBuf)
	_, _ = zw.Write([]byte(pdftest.CatalogXMP))
	_ = zw.Close()
	fl := flBuf.Bytes()
	flIndirectStream := fmt.Sprintf("<< /Type /Metadata /Subtype 7 0 R /Filter /FlateDecode /Length 8 0 R >>\nstream\n%s\nendstream", fl)
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"valid stream", metaFileWithEntry("/Metadata 6 0 R", goodStream), metaPass},
		{"flate stream with indirect Subtype and Length", metaFileWithEntry("/Metadata 6 0 R", flIndirectStream, "/XML", fmt.Sprint(len(fl))), metaPass},
		{"proven undefined", metaFileWithEntry("/Metadata 90 0 R"), metaStreamMissing},
		{"catalog wrong gen", bytes.Replace(metaFileWithEntry("/Metadata 6 0 R", goodStream), []byte("/Root 1 0 R"), []byte("/Root 1 1 R"), 1), metaLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stops := 0
			for after := 0; ; after++ {
				doc := open(t, tc.data)
				_, err := PDFUAIdentifier(&stopAfter{Context: t.Context(), left: after}, doc)
				for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MetadataStreamPresent, PDFUAIdentifier, MetadataTitle} {
					if got := answer(t, doc, check); got != tc.want {
						t.Fatalf("after %d: answer = %q, want %q", after, got, tc.want)
					}
				}
				if err == nil {
					break
				}
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("after %d: error = %v, want canceled", after, err)
				}
				stops++
			}
			if stops == 0 {
				t.Error("no run was stopped")
			}
		})
	}
}

// The trailers of a file with bytes before it do not prove which encryption dictionary
// is in force, so that is what the rules report, and not its crypt filters.
func TestMetadataOfUnverifiedEncryption(t *testing.T) {
	data, err := pdftest.EncryptPermissions(t.Context(), pdftest.Catalog(pdftest.CatalogXMP), 4, true, 0xfffffffc)
	if err != nil {
		t.Fatal(err)
	}
	doc := open(t, append([]byte("junk\n"), data...))
	for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){MetadataStreamPresent, PDFUAIdentifier, MetadataTitle, MetadataLanguage} {
		if got := answer(t, doc, check); got != unverified {
			t.Errorf("answer = %q, want %q", got, unverified)
		}
		if res, err := check(t.Context(), doc); err != nil || !strings.Contains(res.Findings[0].Message, "encryption dictionary") {
			t.Errorf("got %+v, %v", res.Findings, err)
		}
	}
}

func TestMetadataLanguage(t *testing.T) {
	wrapXMP := func(descAttrs, body string) string {
		return `<x:xmpmeta xmlns:x="adobe:ns:meta/">` +
			`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
			`<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/" xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmlns:xmpRights="http://ns.adobe.com/xap/1.0/rights/" xmlns:e="http://example.com/ns/" ` + descAttrs + `>` +
			`<pdfuaid:part>1</pdfuaid:part>` + body +
			`</rdf:Description></rdf:RDF></x:xmpmeta>`
	}
	makeFile := func(catLang, xmp string) []byte {
		return metaFileWithEntry("/Metadata 6 0 R "+catLang, pdftest.Stream("/Type /Metadata /Subtype /XML", xmp))
	}

	const (
		xDefaultTitle         = `<dc:title><rdf:Alt><rdf:li xml:lang="x-default">Report</rdf:li></rdf:Alt></dc:title>`
		upperDefaultTitle     = `<dc:title><rdf:Alt><rdf:li xml:lang="X-DEFAULT">Report</rdf:li></rdf:Alt></dc:title>`
		upperMatchedDefault   = `<dc:title><rdf:Alt><rdf:li xml:lang="X-DEFAULT">Report</rdf:li><rdf:li xml:lang="en">Report</rdf:li></rdf:Alt></dc:title>`
		enTitle               = `<dc:title><rdf:Alt><rdf:li xml:lang="en">Report</rdf:li></rdf:Alt></dc:title>`
		matchedDefault        = `<dc:title><rdf:Alt><rdf:li xml:lang="x-default">Report</rdf:li><rdf:li xml:lang="en-US">Report</rdf:li></rdf:Alt></dc:title>`
		mismatchedDefault     = `<dc:title><rdf:Alt><rdf:li xml:lang="x-default">Report</rdf:li><rdf:li xml:lang="fr">Rapport</rdf:li></rdf:Alt></dc:title>`
		plainTitle            = `<dc:title>Report</dc:title>`
		plainEnTitle          = `<dc:title xml:lang="en">Report</dc:title>`
		untaggedLiTitle       = `<dc:title><rdf:Alt><rdf:li>Report</rdf:li></rdf:Alt></dc:title>`
		mixedLiTitle          = `<dc:title><rdf:Alt><rdf:li xml:lang="en">Report</rdf:li><rdf:li>Other</rdf:li></rdf:Alt></dc:title>`
		seqDefaultTitle       = `<dc:title><rdf:Seq><rdf:li xml:lang="x-default">Report</rdf:li><rdf:li xml:lang="en">Report</rdf:li></rdf:Seq></dc:title>`
		blankTitle            = `<dc:title><rdf:Alt><rdf:li xml:lang="x-default">   </rdf:li></rdf:Alt></dc:title>`
		blankDefaultAndEn     = `<dc:title><rdf:Alt><rdf:li xml:lang="x-default">   </rdf:li><rdf:li xml:lang="en">Report</rdf:li></rdf:Alt></dc:title>`
		nonXMLPrefixLang      = `<dc:title><rdf:Alt><rdf:li lang="en">Report</rdf:li></rdf:Alt></dc:title>`
		emptyOverride         = `<dc:title><rdf:Alt><rdf:li xml:lang="">Report</rdf:li></rdf:Alt></dc:title>`
		nestedUnsupported     = `<dc:title><rdf:Description><rdf:value>Report</rdf:value></rdf:Description></dc:title>`
		xDefaultDesc          = `<dc:description><rdf:Alt><rdf:li xml:lang="x-default">Summary</rdf:li></rdf:Alt></dc:description>`
		enDesc                = `<dc:description><rdf:Alt><rdf:li xml:lang="en">Summary</rdf:li></rdf:Alt></dc:description>`
		matchedDesc           = `<dc:description><rdf:Alt><rdf:li xml:lang="x-default">Summary</rdf:li><rdf:li xml:lang="en">Summary</rdf:li></rdf:Alt></dc:description>`
		untaggedDesc          = `<dc:description><rdf:Alt><rdf:li>Summary</rdf:li></rdf:Alt></dc:description>`
		xDefaultRights        = `<dc:rights><rdf:Alt><rdf:li xml:lang="x-default">All rights reserved</rdf:li></rdf:Alt></dc:rights>`
		xDefaultUsageTerms    = `<xmpRights:UsageTerms><rdf:Alt><rdf:li xml:lang="x-default">Internal use only</rdf:li></rdf:Alt></xmpRights:UsageTerms>`
		resourceAltThumbnail  = `<xmp:Thumbnails><rdf:Alt><rdf:li rdf:parseType="Resource"><xmp:width>256</xmp:width></rdf:li></rdf:Alt></xmp:Thumbnails>`
		nestedAltDescDefault  = `<e:items><rdf:Alt><rdf:li rdf:parseType="Resource"><dc:description><rdf:Alt><rdf:li xml:lang="x-default">Different</rdf:li></rdf:Alt></dc:description></rdf:li></rdf:Alt></e:items>`
		nestedAltDescEn       = `<e:items><rdf:Alt><rdf:li rdf:parseType="Resource"><dc:description><rdf:Alt><rdf:li xml:lang="en">Different</rdf:li></rdf:Alt></dc:description></rdf:li></rdf:Alt></e:items>`
		nestedAltRightsDef    = `<e:items><rdf:Alt><rdf:li rdf:parseType="Resource"><dc:rights><rdf:Alt><rdf:li xml:lang="x-default">Reserved</rdf:li></rdf:Alt></dc:rights></rdf:li></rdf:Alt></e:items>`
		nestedAltDescImplicit = `<e:items><rdf:Alt><rdf:li><rdf:Description><dc:description><rdf:Alt><rdf:li xml:lang="x-default">Nested</rdf:li></rdf:Alt></dc:description></rdf:Description></rdf:li></rdf:Alt></e:items>`
		badLangQuestion       = `<dc:title><rdf:Alt><rdf:li xml:lang="???">Report</rdf:li></rdf:Alt></dc:title>`
		badLangBang           = `<dc:title><rdf:Alt><rdf:li xml:lang="!!not a tag!!">Report</rdf:li></rdf:Alt></dc:title>`
		badLangDigits         = `<dc:title><rdf:Alt><rdf:li xml:lang="12345">Report</rdf:li></rdf:Alt></dc:title>`
		badLangDesc           = `<dc:description><rdf:Alt><rdf:li xml:lang="???">Summary</rdf:li></rdf:Alt></dc:description>`
		undLangLower          = `<dc:title><rdf:Alt><rdf:li xml:lang="und">Report</rdf:li></rdf:Alt></dc:title>`
		undLangUpper          = `<dc:title><rdf:Alt><rdf:li xml:lang="UND">Report</rdf:li></rdf:Alt></dc:title>`
	)

	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		// Pass cases.
		{"catalog Lang covers x-default title", makeFile("/Lang (en-US)", wrapXMP("", xDefaultTitle)), metaPass},
		{"catalog Lang covers plain title without xml:lang", makeFile("/Lang (de)", wrapXMP("", plainTitle)), metaPass},
		{"specific xml:lang on rdf:li passes without catalog Lang", makeFile("", wrapXMP("", enTitle)), metaPass},
		{"x-default with matching specific xml:lang in rdf:Alt passes without catalog Lang", makeFile("", wrapXMP("", matchedDefault)), metaPass},
		{"uppercase X-DEFAULT with matching specific xml:lang passes", makeFile("", wrapXMP("", upperMatchedDefault)), metaPass},
		{"plain dc:title with xml:lang passes without catalog Lang", makeFile("", wrapXMP("", plainEnTitle)), metaPass},
		{"inherited xml:lang on rdf:Description covers plain title", makeFile("", wrapXMP(`xml:lang="fr"`, plainTitle)), metaPass},
		{"inherited xml:lang on rdf:Description covers untagged rdf:li", makeFile("", wrapXMP(`xml:lang="fr"`, untaggedLiTitle)), metaPass},
		{"blank x-default beside specific xml:lang passes without catalog Lang", makeFile("", wrapXMP("", blankDefaultAndEn)), metaPass},
		{"specific xml:lang passes even when catalog Lang is empty", makeFile("/Lang ()", wrapXMP("", enTitle)), metaPass},
		{"specific xml:lang passes even when catalog Lang is unreadable", makeFile("/Lang 5", wrapXMP("", enTitle)), metaPass},
		{"catalog Lang covers unsupported dc:title form", makeFile("/Lang (en)", wrapXMP("", nestedUnsupported)), metaPass},
		{"dc:description alone with specific xml:lang passes", makeFile("", wrapXMP("", enDesc)), metaPass},
		{"dc:description alone with x-default and catalog Lang passes", makeFile("/Lang (en)", wrapXMP("", xDefaultDesc)), metaPass},
		{"en dc:title with matched x-default dc:description passes", makeFile("", wrapXMP("", enTitle+matchedDesc)), metaPass},
		{"en dc:title with x-default dc:description and catalog Lang passes", makeFile("/Lang (en)", wrapXMP("", enTitle+xDefaultDesc)), metaPass},
		{"structured rdf:Alt resource item (xmp:Thumbnails) ignored beside en title", makeFile("", wrapXMP("", enTitle+resourceAltThumbnail)), metaPass},
		{"nested rdf:Alt inside structured rdf:Alt passes with specific xml:lang", makeFile("", wrapXMP("", enTitle+nestedAltDescEn)), metaPass},
		{"nested rdf:Alt inside structured rdf:Alt passes with catalog Lang", makeFile("/Lang (en)", wrapXMP("", nestedAltDescDefault)), metaPass},
		{"catalog Lang covers und xml:lang", makeFile("/Lang (en)", wrapXMP("", undLangLower)), metaPass},

		// Fail cases.
		{"x-default only without catalog Lang fails", makeFile("", wrapXMP("", xDefaultTitle)), "fail language-missing"},
		{"uppercase X-DEFAULT only without catalog Lang fails", makeFile("", wrapXMP("", upperDefaultTitle)), "fail language-missing"},
		{"x-default only with null catalog Lang fails", makeFile("/Lang null", wrapXMP("", xDefaultTitle)), "fail language-missing"},
		{"x-default only with empty catalog Lang fails", makeFile("/Lang ()", wrapXMP("", xDefaultTitle)), "fail language-empty"},
		{"x-default only with whitespace catalog Lang fails", makeFile("/Lang (   )", wrapXMP("", xDefaultTitle)), "fail language-empty"},
		{"plain title without xml:lang or catalog Lang fails", makeFile("", wrapXMP("", plainTitle)), "fail language-missing"},
		{"untagged rdf:li without catalog Lang fails", makeFile("", wrapXMP("", untaggedLiTitle)), "fail language-missing"},
		{"mismatched x-default in rdf:Alt without catalog Lang fails", makeFile("", wrapXMP("", mismatchedDefault)), "fail language-missing"},
		{"one untagged rdf:li beside tagged one without catalog Lang fails", makeFile("", wrapXMP("", mixedLiTitle)), "fail language-missing"},
		{"x-default in rdf:Seq without catalog Lang fails", makeFile("", wrapXMP("", seqDefaultTitle)), "fail language-missing"},
		{"lang attribute without xml prefix does not count", makeFile("", wrapXMP("", nonXMLPrefixLang)), "fail language-missing"},
		{"inner x-default overrides outer xml:lang on rdf:Description", makeFile("", wrapXMP(`xml:lang="en"`, xDefaultTitle)), "fail language-missing"},
		{"inner empty xml:lang clears outer xml:lang on rdf:Description", makeFile("", wrapXMP(`xml:lang="en"`, emptyOverride)), "fail language-missing"},
		{"second dc:title lacking language fails", makeFile("", wrapXMP("", enTitle+xDefaultTitle)), "fail language-missing"},
		{"second dc:title rdf:Seq after rdf:Alt resets isAlt and fails", makeFile("", wrapXMP("", enTitle+seqDefaultTitle)), "fail language-missing"},
		{"en dc:title followed by untagged dc:description rdf:Alt fails", makeFile("", wrapXMP("", enTitle+untaggedDesc)), "fail language-missing"},
		{"en dc:title with x-default dc:description fails without catalog Lang", makeFile("", wrapXMP("", enTitle+xDefaultDesc)), "fail language-missing"},
		{"en dc:title with x-default dc:rights fails without catalog Lang", makeFile("", wrapXMP("", enTitle+xDefaultRights)), "fail language-missing"},
		{"en dc:title with x-default xmpRights:UsageTerms fails without catalog Lang", makeFile("", wrapXMP("", enTitle+xDefaultUsageTerms)), "fail language-missing"},
		{"dc:description alone with x-default fails without catalog Lang", makeFile("", wrapXMP("", xDefaultDesc)), "fail language-missing"},
		{"dc:rights alone with x-default fails without catalog Lang", makeFile("", wrapXMP("", xDefaultRights)), "fail language-missing"},
		{"nested dc:description rdf:Alt inside structured rdf:Alt fails beside en title", makeFile("", wrapXMP("", enTitle+nestedAltDescDefault)), "fail language-missing"},
		{"nested dc:description rdf:Alt inside structured rdf:Alt fails alone", makeFile("", wrapXMP("", nestedAltDescDefault)), "fail language-missing"},
		{"nested dc:rights rdf:Alt inside structured rdf:Alt fails beside en title", makeFile("", wrapXMP("", enTitle+nestedAltRightsDef)), "fail language-missing"},
		{"nested dc:rights rdf:Alt inside structured rdf:Alt fails alone", makeFile("", wrapXMP("", nestedAltRightsDef)), "fail language-missing"},
		{"nested dc:description rdf:Alt inside implicit structured rdf:li fails", makeFile("", wrapXMP("", enTitle+nestedAltDescImplicit)), "fail language-missing"},
		{"malformed xml:lang ??? fails", makeFile("", wrapXMP("", badLangQuestion)), "fail language-malformed"},
		{"malformed xml:lang ??? fails even with catalog Lang", makeFile("/Lang (en)", wrapXMP("", badLangQuestion)), "fail language-malformed"},
		{"malformed xml:lang with bangs and spaces fails", makeFile("", wrapXMP("", badLangBang)), "fail language-malformed"},
		{"malformed xml:lang digits fails", makeFile("", wrapXMP("", badLangDigits)), "fail language-malformed"},
		{"malformed xml:lang on dc:description beside en title fails", makeFile("", wrapXMP("", enTitle+badLangDesc)), "fail language-malformed"},
		{"indeterminate xml:lang und fails without catalog Lang", makeFile("", wrapXMP("", undLangLower)), "fail language-missing"},
		{"indeterminate xml:lang UND fails without catalog Lang", makeFile("", wrapXMP("", undLangUpper)), "fail language-missing"},
		{"indeterminate xml:lang und with empty catalog Lang fails", makeFile("/Lang ()", wrapXMP("", undLangLower)), "fail language-empty"},

		// Not applicable cases.
		{"no metadata stream is not applicable", metaFileWithEntry(""), "not_applicable"},
		{"no natural-language XMP text is not applicable", makeFile("", wrapXMP("", "")), "not_applicable"},
		{"only structured resource rdf:Alt is not applicable", makeFile("", wrapXMP("", resourceAltThumbnail)), "not_applicable"},
		{"blank dc:title is not applicable", makeFile("", wrapXMP("", blankTitle)), "not_applicable"},
		{"malformed XML is not applicable", makeFile("", "<x:xmpmeta><broken"), "not_applicable"},

		// Undecided cases.
		{"unreadable catalog Lang wrong type", makeFile("/Lang 5", wrapXMP("", xDefaultTitle)), "undecided catalog-lang-wrong-type"},
		{"unreadable catalog Lang duplicate key", makeFile("/Lang (en) /Lang (fr)", wrapXMP("", xDefaultTitle)), "undecided catalog-lang-duplicate-key"},
		{"unreadable catalog Lang undecodable bytes", makeFile("/Lang <FEFF00>", wrapXMP("", xDefaultTitle)), "undecided catalog-lang-undecodable"},
		{"catalog Lang with UTF-16BE language escape is undecided", makeFile("/Lang <FEFF001B656E001B0065006E>", wrapXMP("", xDefaultTitle)), "undecided catalog-lang-escape"},
		{"catalog Lang with UTF-8 language escape is undecided", makeFile("/Lang <EFBBBF1B656E1B656E>", wrapXMP("", xDefaultTitle)), "undecided catalog-lang-escape"},
		{"unsupported dc:title form without catalog Lang", makeFile("", wrapXMP("", nestedUnsupported)), "undecided " + facts.WhyTitleForm},
		{"unreadable metadata stream filter", metaFileWithEntry("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Bogus", wrapXMP("", enTitle))), "undecided " + facts.WhyMetadataFilter},
		{"unsupported XML encoding", makeFile("", "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>"+wrapXMP("", xDefaultTitle)), "undecided " + facts.WhyMetadataXMLEncoding},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := open(t, tc.data)
			if got := answer(t, doc, MetadataLanguage); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
