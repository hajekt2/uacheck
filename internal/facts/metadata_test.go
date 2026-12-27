package facts

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

func openMetaDoc(t *testing.T, data []byte) *Document {
	t.Helper()
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func metaPDF(entry string, metaObj string, extra ...string) []byte {
	objects := pdftest.DocumentFlagObjects(entry, "")
	if metaObj != "" {
		objects = append(objects, metaObj)
	}
	objects = append(objects, extra...)
	return pdftest.Serialize(objects)
}

func deflateBytes(t *testing.T, data []byte) string {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func encodeUTF16(s string, bigEndian, bom bool) []byte {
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

func encodeUTF32(s string, bigEndian, bom bool) []byte {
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

func TestMetadataCacheAndCancellationRetry(t *testing.T) {
	data := pdftest.Catalog(pdftest.CatalogXMP)
	stops := 0
	for after := 0; ; after++ {
		doc := openMetaDoc(t, data)
		_, err := doc.Metadata(&stopAfter{Context: t.Context(), left: after})
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("after %d: error = %v, want canceled", after, err)
			}
			if doc.metadata != nil {
				t.Fatalf("after %d: canceled call cached partial metadata", after)
			}
			stops++
		}
		got, retryErr := doc.Metadata(t.Context())
		if retryErr != nil {
			t.Fatalf("after %d: retry error = %v", after, retryErr)
		}
		if got.State != Present || got.TypeState != MetadataDeclValid || got.SubtypeState != MetadataDeclValid || !got.StreamReadable || !got.XMLWellFormed || !got.HasRDF || !got.Identification.PartSet || got.Identification.Part != 1 || !got.Title.HasText {
			t.Fatalf("after %d: retry metadata = %+v", after, got)
		}
		if doc.metadata == nil {
			t.Fatalf("after %d: live call did not cache metadata", after)
		}
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := doc.Metadata(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("cached canceled call: err = %v", err)
		}
		if err == nil {
			break
		}
	}
	if stops == 0 {
		t.Fatal("no metadata call was stopped")
	}
}

func TestMetadataCatalogAndStreamStates(t *testing.T) {
	compressed := deflateBytes(t, []byte(pdftest.CatalogXMP))
	overLimit := strings.Repeat(" ", (1<<20)+1)
	for _, tc := range []struct {
		name         string
		data         []byte
		noCatalog    bool
		state        State
		why          string
		typeState    MetadataDeclState
		typeWhy      string
		subtypeState MetadataDeclState
		subtypeWhy   string
		readable     bool
		streamWhy    string
	}{
		{"present uncompressed", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"present FlateDecode", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode", compressed)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"present indirect Type", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type 7 0 R /Subtype /XML", pdftest.CatalogXMP), "/Metadata"), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"present indirect Subtype", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype 7 0 R", pdftest.CatalogXMP), "/XML"), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"present Crypt Identity FlateDecode", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter [/Crypt /FlateDecode] /DecodeParms [<< /Name /Identity >> null]", compressed)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"present escaped catalog key", metaPDF("/Meta#64ata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"present unrelated duplicate catalog key", metaPDF("/PageMode /UseNone /PageMode /UseNone /Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"present unrelated duplicate stream key", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Other 1 /Other 2", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"present Crypt Identity", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /Identity >>", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"missing Type with readable XML", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Subtype /XML", pdftest.CatalogXMP)), false, Present, "", MetadataDeclMissing, "", MetadataDeclValid, "", true, ""},
		{"wrong Type with readable XML", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Foo /Subtype /XML", pdftest.CatalogXMP)), false, Present, "", MetadataDeclWrong, "", MetadataDeclValid, "", true, ""},
		{"duplicate Type with readable XML", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Type /Other /Subtype /XML", pdftest.CatalogXMP)), false, Present, "", MetadataDeclUnknown, WhyDuplicateKey, MetadataDeclValid, "", true, ""},
		{"absent key", metaPDF("", ""), false, Absent, "", MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"null value", metaPDF("/Metadata null", ""), false, Absent, "", MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"indirect null value", metaPDF("/Metadata 6 0 R", "null"), false, Absent, "", MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"proven undefined ref", metaPDF("/Metadata 90 0 R", ""), false, Absent, "", MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"proven wrong generation", metaPDF("/Metadata 6 1 R", pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)), false, Absent, "", MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"wrong type direct dict", metaPDF("/Metadata << /Type /Metadata /Subtype /XML >>", ""), false, Unknown, WhyWrongType, MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"wrong type indirect dict", metaPDF("/Metadata 6 0 R", "<< /Type /Metadata /Subtype /XML >>"), false, Unknown, WhyWrongType, MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"wrong type number", metaPDF("/Metadata 42", ""), false, Unknown, WhyWrongType, MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"duplicate Metadata key", metaPDF("/Metadata 6 0 R /Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)), false, Unknown, WhyDuplicateKey, MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"duplicate Subtype key in stream", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Subtype /XML", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclUnknown, WhyDuplicateKey, false, WhyDuplicateKey},
		{"duplicate Filter key in stream", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Filter /FlateDecode", compressed)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", false, WhyDuplicateKey},
		{"reference loop", metaPDF("/Metadata 6 0 R", "7 0 R", "6 0 R"), false, Unknown, WhyUnreadable, MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
		{"missing Subtype", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclMissing, "", false, WhyMetadataSubtype},
		{"wrong Subtype", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /Other", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclWrong, "", false, WhyMetadataSubtype},
		{"unsupported filter", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /DCTDecode", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", false, WhyMetadataFilter},
		{"unsupported Crypt filter", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /Unknown >>", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", false, WhyMetadataCryptFilter},
		{"external stream", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /F (ext.xmp)", "")), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", false, WhyMetadataExternal},
		{"direct F null omitted", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /F null", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"FFilter without F ignored", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter /FlateDecode", pdftest.CatalogXMP)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", true, ""},
		{"corrupt FlateDecode", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode", "not-valid-zlib")), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", false, WhyMetadataDecode},
		{"exceeds 1 MiB byte limit", metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", overLimit)), false, Present, "", MetadataDeclValid, "", MetadataDeclValid, "", false, WhyMetadataLimit},
		{"catalog wrong generation", bytes.Replace(metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)), []byte("/Root 1 0 R"), []byte("/Root 1 1 R"), 1), true, Unknown, WhyMissing, MetadataDeclUnknown, "", MetadataDeclUnknown, "", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := openMetaDoc(t, tc.data).Metadata(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got.NoCatalog != tc.noCatalog || got.State != tc.state || got.Why != tc.why ||
				got.TypeState != tc.typeState || got.TypeWhy != tc.typeWhy ||
				got.SubtypeState != tc.subtypeState || got.SubtypeWhy != tc.subtypeWhy ||
				got.StreamReadable != tc.readable || got.StreamWhy != tc.streamWhy {
				t.Errorf("got  NoCatalog=%t State=%v Why=%q Type=(%v,%q) Subtype=(%v,%q) Readable=%t StreamWhy=%q\nwant NoCatalog=%t State=%v Why=%q Type=(%v,%q) Subtype=(%v,%q) Readable=%t StreamWhy=%q",
					got.NoCatalog, got.State, got.Why, got.TypeState, got.TypeWhy, got.SubtypeState, got.SubtypeWhy, got.StreamReadable, got.StreamWhy,
					tc.noCatalog, tc.state, tc.why, tc.typeState, tc.typeWhy, tc.subtypeState, tc.subtypeWhy, tc.readable, tc.streamWhy)
			}
		})
	}
}

func TestMetadataUnsupportedXMLEncodingDetection(t *testing.T) {
	xpacket := "<?xpacket begin=\"\ufeff\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n" + pdftest.CatalogXMP + "\n<?xpacket end=\"w\"?>"
	withDecl := func(enc string) string {
		return fmt.Sprintf("<?xml version=\"1.0\" encoding=\"%s\"?>\n%s", enc, pdftest.CatalogXMP)
	}

	for _, tc := range []struct {
		name        string
		payload     []byte
		wellFormed  bool
		unsupported bool
	}{
		{"valid UTF-8 BOM", append([]byte{0xEF, 0xBB, 0xBF}, []byte(pdftest.CatalogXMP)...), true, false},
		{"valid UTF-8 with decl", []byte(withDecl("UTF-8")), true, false},
		{"UTF-16LE BOM", encodeUTF16(pdftest.CatalogXMP, false, true), false, true},
		{"UTF-16BE BOM", encodeUTF16(pdftest.CatalogXMP, true, true), false, true},
		{"UTF-16LE BOM xpacket", encodeUTF16(xpacket, false, true), false, true},
		{"UTF-16BE BOM xpacket", encodeUTF16(xpacket, true, true), false, true},
		{"UTF-16LE BOM-less decl", encodeUTF16(withDecl("UTF-16"), false, false), false, true},
		{"UTF-16BE BOM-less decl", encodeUTF16(withDecl("UTF-16"), true, false), false, true},
		{"UTF-16LE BOM-less element", encodeUTF16(pdftest.CatalogXMP, false, false), false, true},
		{"UTF-16BE BOM-less element", encodeUTF16(pdftest.CatalogXMP, true, false), false, true},
		{"UTF-32LE BOM", encodeUTF32(pdftest.CatalogXMP, false, true), false, true},
		{"UTF-32BE BOM", encodeUTF32(pdftest.CatalogXMP, true, true), false, true},
		{"UTF-32LE BOM xpacket", encodeUTF32(xpacket, false, true), false, true},
		{"UTF-32BE BOM xpacket", encodeUTF32(xpacket, true, true), false, true},
		{"UTF-32LE BOM-less decl", encodeUTF32(withDecl("UTF-32"), false, false), false, true},
		{"UTF-32BE BOM-less decl", encodeUTF32(withDecl("UTF-32"), true, false), false, true},
		{"ISO-8859-1 decl", []byte(strings.Replace(withDecl("ISO-8859-1"), "Original", "Caf\xe9", 1)), false, true},
		{"Windows-1252 decl with UTF-8 BOM", append([]byte{0xEF, 0xBB, 0xBF}, []byte(withDecl("Windows-1252"))...), false, true},

		// Negative controls: malformed XML and NUL damage must NOT be treated as unsupported encoding.
		{"malformed UTF-8", []byte("<owned>"), false, false},
		{"malformed UTF-8 BOM", append([]byte{0xEF, 0xBB, 0xBF}, []byte("<owned>")...), false, false},
		{"UTF-8 decl with malformed body", []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?><owned>"), false, false},
		{"NUL inside UTF-8 XMP", []byte(pdftest.CatalogXMP[:20] + "\x00" + pdftest.CatalogXMP[20:]), false, false},
		{"leading NUL before UTF-8 XMP", append([]byte{0x00}, []byte(pdftest.CatalogXMP)...), false, false},
		{"NUL-damaged ISO-8859-1 decl", []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\x00<x:xmpmeta/>"), false, false},
		{"ISO-8859-1 decl with non-XML body", []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>not xml"), false, false},
		{"unclosed ISO-8859-1 decl", []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"<x/>"), false, false},
		{"invalid encoding name", []byte("<?xml version=\"1.0\" encoding=\"123bad\"?><x/>"), false, false},
		{"bare UTF-16LE BOM", []byte{0xFF, 0xFE}, false, false},
		{"bare UTF-32LE BOM", []byte{0xFF, 0xFE, 0x00, 0x00}, false, false},
		{"odd-length UTF-16LE BOM", append([]byte{0xFF, 0xFE}, '<', 0, 'x', 0, '>'), false, false},
		{"UTF-16LE non-XML text", encodeUTF16("plain text", false, true), false, false},
		{"UTF-16LE with NUL code unit", append(encodeUTF16("<x/>", false, true), 0x00, 0x00), false, false},
		{"UTF-32LE with NUL code unit", append(encodeUTF32("<x/>", false, true), 0, 0, 0, 0), false, false},
		{"UTF-16LE lone high surrogate", []byte{0xFF, 0xFE, '<', 0, 'x', 0, '>', 0, 0x00, 0xD8}, false, false},
		{"UTF-16LE lone low surrogate", []byte{0xFF, 0xFE, '<', 0, 'x', 0, '>', 0, 0x00, 0xDC}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", string(tc.payload)))
			got, err := openMetaDoc(t, data).Metadata(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantWhy := ""
			if tc.unsupported {
				wantWhy = WhyMetadataXMLEncoding
			}
			if got.State != Present || !got.StreamReadable || got.XMLWellFormed != tc.wellFormed || got.XMLWhy != wantWhy {
				t.Errorf("got State=%v Readable=%t WellFormed=%t XMLWhy=%q, want Present true %t %q",
					got.State, got.StreamReadable, got.XMLWellFormed, got.XMLWhy, tc.wellFormed, wantWhy)
			}
		})
	}
}

func TestMetadataXMLWellFormednessAndExcludedFeatures(t *testing.T) {
	deep := strings.Repeat("<a>", 65) + strings.Repeat("</a>", 65)
	for _, tc := range []struct {
		name       string
		payload    string
		wellFormed bool
		xmlWhy     string
	}{
		// Malformed XML must fail XMLWellFormed with empty XMLWhy (never pass).
		{"duplicate xmlns attribute", strings.Replace(pdftest.CatalogXMP, `xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"`, `xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/"`, 1), false, ""},
		{"duplicate rdf:about attribute", strings.Replace(pdftest.CatalogXMP, `rdf:about=""`, `rdf:about="" rdf:about=""`, 1), false, ""},
		{"multiple roots joined packets", pdftest.CatalogXMP + pdftest.CatalogXMP, false, ""},
		{"text before root", "junk" + pdftest.CatalogXMP, false, ""},
		{"text after root", pdftest.CatalogXMP + "junk", false, ""},
		{"misplaced xml decl after space", " <?xml version=\"1.0\"?>\n" + pdftest.CatalogXMP, false, ""},
		{"misplaced xml decl after xpacket", "<?xpacket begin=\"\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?><?xml version=\"1.0\"?>" + pdftest.CatalogXMP, false, ""},
		{"undeclared prefix", strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<bad:x/> </rdf:Description>", 1), false, ""},
		{"unclosed XML 1.1 decl", "<?xml version=\"1.1\"" + pdftest.CatalogXMP, false, ""},
		{"XML 2.0 decl", "<?xml version=\"2.0\"?>" + pdftest.CatalogXMP, false, ""},
		{"leading space before XML 1.1 decl", " <?xml version=\"1.1\"?>" + pdftest.CatalogXMP, false, ""},
		{"XML 1.1 decl with non-XML body", "<?xml version=\"1.1\"?>not xml", false, ""},

		// Excluded well-formed XML features yield named undecided (XMLWhy != "").
		{"XML 1.1 UTF-8", "<?xml version=\"1.1\"?>\n" + pdftest.CatalogXMP, false, WhyMetadataXMLVersion},
		{"XML 1.1 explicit UTF-8", "<?xml version=\"1.1\" encoding=\"UTF-8\"?>\n" + pdftest.CatalogXMP, false, WhyMetadataXMLVersion},
		{"XML 1.2 UTF-8", "<?xml version=\"1.2\"?>\n" + pdftest.CatalogXMP, false, WhyMetadataXMLVersion},
		{"XML 1.10 UTF-8", "<?xml version=\"1.10\"?>\n" + pdftest.CatalogXMP, false, WhyMetadataXMLVersion},
		{"XML 1.1 300-space padded decl", "<?xml" + strings.Repeat(" ", 300) + "version=\"1.1\"?>\n" + pdftest.CatalogXMP, false, WhyMetadataXMLVersion},
		{"XML 1.1 with U+0085 line end", "<?xml version=\"1.1\"?>\u0085" + pdftest.CatalogXMP, false, WhyMetadataXMLVersion},
		{"XML 1.1 with U+2028 line end", "<?xml version=\"1.1\"?>\u2028" + pdftest.CatalogXMP, false, WhyMetadataXMLVersion},
		{"ISO-8859-1 300-space padded decl", "<?xml" + strings.Repeat(" ", 300) + "version=\"1.0\" encoding=\"ISO-8859-1\"?>\n" + pdftest.CatalogXMP, false, WhyMetadataXMLEncoding},
		{"XML 1.1 ISO-8859-1", "<?xml version=\"1.1\" encoding=\"ISO-8859-1\"?>\n" + pdftest.CatalogXMP, false, WhyMetadataXMLEncoding},
		{"XML 1.0 Fifth Ed element name <e:ሀ>", strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<e:ሀ xmlns:e=\"urn:e\"/></rdf:Description>", 1), false, WhyMetadataXMLUnsupported},
		{"XML 1.0 Fifth Ed attribute name e:Ƞ", strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<e:x xmlns:e=\"urn:e\" e:Ƞ=\"1\"/></rdf:Description>", 1), false, WhyMetadataXMLUnsupported},
		{"XML 1.0 Fifth Ed PI target <?ሀ x?>", "<?ሀ x?>\n" + pdftest.CatalogXMP, false, WhyMetadataXMLUnsupported},
		{"DTD with internal entity", "<?xml version=\"1.0\"?><!DOCTYPE x [<!ENTITY fmt \"application/pdf\">]>" + strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<dc:format>&fmt;</dc:format></rdf:Description>", 1), false, WhyMetadataXMLDTD},
		{"nesting depth over 64", deep, false, WhyMetadataXMLDepth},
		{"malformed version 1.", "<?xml version=\"1.\"?>" + pdftest.CatalogXMP, false, ""},
		{"malformed version 1.a", "<?xml version=\"1.a\"?>" + pdftest.CatalogXMP, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := metaPDF("/Metadata 6 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", tc.payload))
			got, err := openMetaDoc(t, data).Metadata(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got.State != Present || !got.StreamReadable || got.XMLWellFormed != tc.wellFormed || got.XMLWhy != tc.xmlWhy {
				t.Errorf("got State=%v Readable=%t WellFormed=%t XMLWhy=%q, want Present true %t %q",
					got.State, got.StreamReadable, got.XMLWellFormed, got.XMLWhy, tc.wellFormed, tc.xmlWhy)
			}
		})
	}
}

func TestMetadataDefinedCryptFilter(t *testing.T) {
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /StdCF >>", pdftest.CatalogXMP)
	var encrypted bytes.Buffer
	conf := model.NewAESConfiguration("", "owned-fixture-owner", 128)
	if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.SerializeWithInfo(objects, 14)), &encrypted, conf); err != nil {
		t.Fatal(err)
	}
	got, err := openMetaDoc(t, encrypted.Bytes()).Metadata(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.State != Present || !got.StreamReadable || !got.Identification.PartSet || got.Identification.Part != 1 || !got.Title.HasText {
		t.Errorf("encrypted metadata = %+v", got)
	}
}

func TestMetadataSharedObjects(t *testing.T) {
	compressed := deflateBytes(t, []byte(pdftest.CatalogXMP))
	objects := pdftest.DocumentFlagObjects("/Metadata 6 0 R", "")
	objects[2] = strings.Replace(objects[2], ">>", "/Metadata 6 0 R >>", 1)
	stream := fmt.Sprintf("<< /Type /Metadata /Subtype /XML /Filter 8 0 R /Length 7 0 R >>\nstream\n%s\nendstream", compressed)
	objects = append(objects, stream, fmt.Sprint(len(compressed)), "/FlateDecode")
	got, err := openMetaDoc(t, pdftest.Serialize(objects)).Metadata(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.State != Present || !got.StreamReadable || !got.Identification.PartSet || got.Identification.Part != 1 || !got.Title.HasText {
		t.Errorf("shared object metadata = %+v", got)
	}
}

// Header ClaimedPDFUAPart remains distinct from conformance Metadata.Identification:
// the header accepts whitespace around a part number, whereas conformance does not.
func TestHeaderVsConformanceEvidenceDistinct(t *testing.T) {
	xmp := strings.Replace(pdftest.CatalogXMP, "<pdfuaid:part>1</pdfuaid:part>", "<pdfuaid:part> 1 </pdfuaid:part>", 1)
	doc := openWith(t, xmp, "")
	part, ok := doc.ClaimedPDFUAPart(t.Context())
	if !ok || part != 1 {
		t.Fatalf("header ClaimedPDFUAPart = (%d, %t), want (1, true)", part, ok)
	}
	meta, err := doc.Metadata(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if meta.State != Present || meta.Identification.PartSet || !meta.Identification.InvalidValue {
		t.Errorf("conformance Metadata = %+v, want PartSet=false InvalidValue=true", meta)
	}
}

// A real canceling or timed-out context (whose Done channel closes) must return
// the context error without poisoning Document.Metadata's cache so an immediate
// retry with context.Background succeeds cleanly.
func TestMetadataRealCancelAndTimeoutRetryNoCachePoisoning(t *testing.T) {
	var extraKeys strings.Builder
	for i := range 4000 {
		fmt.Fprintf(&extraKeys, " /K%d %d", i, i)
	}
	cryptObjects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	cryptObjects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt"+extraKeys.String()+" /DecodeParms << /Name /Identity >>", pdftest.CatalogXMP)
	cryptPDF := pdftest.SerializeWithInfo(cryptObjects, 14)

	encObjects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	encObjects[14] = pdftest.Stream("/Type 18 0 R /Subtype /XML"+extraKeys.String(), pdftest.CatalogXMP)
	encryption := "<< /Filter /Standard /V 4 /R 4 /Length 128 /P -4 /CF << /StdCF << /CFM /AESV2 /Length 16 >> >> /StmF /Identity /StrF /Identity /EncryptMetadata false" +
		" /O <1111111111111111111111111111111111111111111111111111111111111111> /U <2af3ccf774d562dc59abc906dbcf9cd500000000000000000000000000000000> >>"
	encObjects = append(encObjects, encryption)
	for i := range 20 {
		encObjects = append(encObjects, fmt.Sprintf("%d 0 R", 19+i))
	}
	encObjects = append(encObjects, "/Metadata")
	trailer := "/Info 14 0 R /Encrypt 17 0 R /ID [<22222222222222222222222222222222> <22222222222222222222222222222222>]"
	encPDF := bytes.Replace(pdftest.SerializeWithInfo(encObjects, 14), []byte("/Info 14 0 R"), []byte(trailer), 1)

	checkGood := func(t *testing.T, label string, m Metadata) {
		t.Helper()
		if m.State != Present || !m.StreamReadable || !m.XMLWellFormed || !m.Identification.PartSet || m.Identification.Part != 1 || !m.Title.HasText {
			t.Fatalf("%s: Metadata = %+v, want readable valid part 1 + title", label, m)
		}
	}

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"Crypt Identity with 4000 unrelated keys", cryptPDF},
		{"encrypted EncryptMetadata=false with indirect Type chain", encPDF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probeDoc := openMetaDoc(t, tc.data)
			t0 := time.Now()
			baseMeta, err := probeDoc.Metadata(context.Background())
			baseline := time.Since(t0)
			if err != nil {
				t.Fatal(err)
			}
			checkGood(t, "baseline", baseMeta)

			// 1. Timeout sweep across [baseline/25 .. baseline] with real context.WithTimeout.
			steps := 25
			for i := range steps {
				doc := openMetaDoc(t, tc.data)
				d := time.Duration(i+1) * max(baseline/time.Duration(steps), time.Microsecond)
				ctx, cancel := context.WithTimeout(context.Background(), d)
				got, err := doc.Metadata(ctx)
				cancel()
				if err != nil {
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("timeout %v: err = %v, want DeadlineExceeded", d, err)
					}
					retry, rErr := doc.Metadata(context.Background())
					if rErr != nil {
						t.Fatalf("retry after timeout %v: err = %v", d, rErr)
					}
					checkGood(t, fmt.Sprintf("retry after timeout %v", d), retry)
					continue
				}
				checkGood(t, fmt.Sprintf("completed within timeout %v", d), got)
			}

			// 2. Concurrent real context.WithCancel closing Done() mid-flight.
			for i := range 15 {
				doc := openMetaDoc(t, tc.data)
				ctx, cancel := context.WithCancel(context.Background())
				d := time.Duration(i+1) * max(baseline/15, time.Microsecond)
				timer := time.AfterFunc(d, cancel)
				got, err := doc.Metadata(ctx)
				timer.Stop()
				cancel()
				if err != nil {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("cancel %v: err = %v, want Canceled", d, err)
					}
					retry, rErr := doc.Metadata(context.Background())
					if rErr != nil {
						t.Fatalf("retry after cancel %v: err = %v", d, rErr)
					}
					checkGood(t, fmt.Sprintf("retry after cancel %v", d), retry)
					continue
				}
				checkGood(t, fmt.Sprintf("completed before cancel %v", d), got)
			}
		})
	}
}

type stopAfter struct {
	context.Context
	left int
}

func (c *stopAfter) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}
