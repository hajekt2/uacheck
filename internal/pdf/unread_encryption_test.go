package pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// TestReadRefusesEncryptionItDoesNotFollow covers every place an encryption
// dictionary can be written in, and damage that makes the parser lose a reference to
// it, beside files that are not encrypted.
func TestReadRefusesEncryptionItDoesNotFollow(t *testing.T) {
	const direct = "/Encrypt << /Filter /Standard /V 1 /R 2 /P -4 >>"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R >>",
		pdftest.Stream("", "q Q"),
	}
	add := func(data []byte, entry string) []byte {
		at := bytes.LastIndex(data, []byte("/Root 1 0 R"))
		return append(append(bytes.Clone(data[:at]), entry+" "...), data[at:]...)
	}
	plain := pdftest.Serialize(objects)
	inTrailer := func(entry string) []byte { return add(plain, entry) }
	update := func(data []byte) []byte {
		return pdftest.IncrementalUpdate(data, 5, pdftest.UpdateObject{Number: 3, Body: objects[2]})
	}
	inStream := add(pdftest.CompressedDocument(objects, 1, 2), direct)
	// A key that stands twice leaves the trailer open.
	unknown := func(data []byte) []byte { return add(data, "/X 1 /X 1") }
	tail := func(data []byte) []byte { return append(bytes.Clone(data), "\ntail"...) }
	encrypted, err := pdftest.EncryptWithAESPasswords(context.Background(), plain, "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	change := func(data []byte, old, replacement string) []byte {
		if bytes.Count(data, []byte(old)) != 1 {
			t.Fatalf("%q stands in the file %d times, want once", old, bytes.Count(data, []byte(old)))
		}
		return bytes.Replace(data, []byte(old), []byte(replacement), 1)
	}
	withoutEnd := func(data []byte) []byte { return bytes.Clone(data[:bytes.LastIndex(data, []byte("startxref"))]) }
	encryptedStream := withXRefStream(encrypted)
	// One file with the objects of two, the second without its end. A damaged section
	// of the first makes the parser repair the file and read the objects of the second.
	both := func(first, second []byte, end string) []byte {
		return append(append(bytes.Clone(first), withoutEnd(second)[len("%PDF-1.4\n"):]...), end...)
	}
	withoutW := change(withXRefStream(plain), "/W [", "/w [")
	offset := string(withoutW[bytes.LastIndex(withoutW, []byte("startxref")):])
	// Offset 0 leads past the header to a plain section. The parser goes back to the
	// offset before it, where the encryption is.
	zero := pdftest.Serialize([]string{
		pdftest.Stream("/Type /XRef /W [1 4 2] /Size 1 /Root 2 0 R", "\x00\x00\x00\x00\x00\x00\x00"),
		"<< /Type /Catalog /Pages 3 0 R >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 3 0 R /MediaBox [0 0 100 100] >>",
	})
	zero = change(zero, "/Root 1 0 R", "/Root 2 0 R "+direct)
	zero = fmt.Appendf(zero, "%%%s\nstartxref\n0\n%%%%EOF\n", strings.Repeat("x", 600))
	type readCase struct {
		name    string
		data    []byte
		refused bool
	}
	cases := []readCase{
		{"no entry", plain, false},
		{"null", inTrailer("/Encrypt null"), false},
		{"reference", encrypted, false},
		{"dictionary in another entry", inTrailer("/X << " + direct + " >>"), false},
		{"dictionary in a string", inTrailer("/X (" + direct + ")"), false},
		{"trailer", inTrailer(direct), true},
		{"escaped key", inTrailer("/#45ncr#79pt << /Filter /Standard >>"), true},
		{"no dictionary", inTrailer("/Encrypt 5"), true},
		{"cross-reference stream", inStream, true},
		{"older trailer only", update(inTrailer(direct)), true},
		{"newer trailer only", add(update(plain), direct), true},
		{"repeated key", inTrailer(direct + " /Encrypt null"), true},
		{"unknown trailers, no entry", unknown(plain), false},
		{"unknown trailers, reference", unknown(encrypted), false},
		{"unknown trailers, trailer", unknown(inTrailer(direct)), true},
		{"unknown trailers, cross-reference stream", unknown(inStream), true},
		{"unknown trailers, escaped key and comments", unknown(inTrailer("/#45ncr#79pt%a\n %b\n<< /Filter /Standard >>")), true},
		{"unknown trailers, percent sign in a string before the trailer entry", unknown(inTrailer("/T (/Encrypt%) " + direct)), true},
		{"unknown trailers, dictionary in a string", unknown(inTrailer("/T (/Encrypt << >>)")), true},
		{"unknown trailers, dictionary in a string beside a reference", unknown(change(encrypted, "/Encrypt ", "/T (/Encrypt << >>) /Encrypt ")), false},
		{"unknown trailers, every byte of the key escaped", unknown(inTrailer("/#45#6e#63#72#79#70#74 5")), true},
		{"unknown trailers, longer key", unknown(inTrailer("/EncryptMetadata true")), false},
		{"unknown trailers, null after white space", unknown(inTrailer("/Encrypt\x00\t\n\f\r null")), false},
		{"unknown trailers, null before a comment", unknown(inTrailer("/Encrypt null%\n")), false},
		{"unknown trailers, longer word than null", unknown(inTrailer("/T (/Encrypt nullx)")), true},
		{"bytes after the end, plain", tail(plain), false},
		{"bytes after the end, name in them", append(tail(plain), " /Encrypt 4 0 R"...), true},
		{"bytes after the end, dictionary in a string", tail(inTrailer("/T (/Encrypt << >>)")), true},
		{"bytes after the end, reference", tail(encrypted), false},
		{"bytes after the end, trailer", tail(inTrailer(direct)), true},
		{"bytes after the end, cross-reference stream", tail(inStream), true},
		{"encrypted file behind a damaged one", both(withoutW, encrypted, ""), true},
		{"encrypted file behind a damaged one, offset in a comment", both(withoutW, encrypted, "% "+strings.ReplaceAll(offset, "\n", " ")), true},
		{"encrypted file behind a damaged one, offset at the end", both(withoutW, inTrailer(direct), offset), true},
		{"trailer over an older reference, wrong size", change(add(update(encrypted), direct), "/Size 5 ", "/Size 1 "), true},
		{"last offset 0", zero, true},
		{"key at the end of the file", append(withoutEnd(plain), "/Encrypt"...), true},
		{"part of a value at the end of the file", append(withoutEnd(plain), "/Encrypt null"...), true},
		{"no startxref, plain", withoutEnd(plain), false},
		{"no startxref", withoutEnd(encrypted), true},
		{"startxref 0, cross-reference stream", append(withoutEnd(encryptedStream), "startxref\n0\n%%EOF\n"...), true},
		{"intact cross-reference stream", encryptedStream, false},
		{"cross-reference stream without W", change(encryptedStream, "/W [", "/w ["), true},
		{"trailer behind bytes before the header", shifted(plain, inTrailer(direct)), true},
		{"plain trailers behind bytes before the header", shifted(plain, plain), false},
	}
	// A null offset is no offset, so these trailers are all known. What stands in a
	// string beside it neither hides an encryption dictionary nor counts as one.
	for _, link := range []string{"/Prev null", "/XRefStm null"} {
		for _, text := range []string{"/T (/Encrypt%)", "/T (/Encrypt << >>)"} {
			for _, file := range []readCase{{"plain", plain, false}, {"reference", encrypted, false}, {"trailer", inTrailer(direct), true}, {"cross-reference stream", inStream, true}} {
				at := bytes.LastIndex(file.data, []byte("/Root "))
				data := append(append(bytes.Clone(file.data[:at]), link+" "+text+" "...), file.data[at:]...)
				cases = append(cases, readCase{file.name + " with " + link + " " + text, data, file.refused})
			}
		}
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := Read(t.Context(), test.data)
			if !test.refused {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if refusal := new(readerRefusal); !errors.As(err, &refusal) || refusal.code != "encryption_not_followed" {
				t.Fatalf("error %v, want the encryption refused", err)
			}
		})
	}
}

// TestIncompleteTrailerWalkIsNotKnown stops the walk at offset 0, where the header
// stands, and searches the file for the name when a walk stopped.
func TestIncompleteTrailerWalkIsNotKnown(t *testing.T) {
	plain := pdftest.Serialize([]string{
		pdftest.Stream("/Type /XRef /W [1 4 2] /Size 1 /Root 2 0 R", "\x00\x00\x00\x00\x00\x00\x00"),
		"<< /Type /Catalog /Pages 3 0 R >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 3 0 R /MediaBox [0 0 100 100] >>",
	})
	plain = bytes.Replace(plain, []byte("/Root 1 0 R"), []byte("/Root 2 0 R"), 1)
	doc, err := Read(t.Context(), fmt.Appendf(plain, "%%%s\nstartxref\n0\n%%%%EOF\n", strings.Repeat("x", 600)))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Facts.XRefChainComplete || doc.Facts.XRefSectionsSeen != 0 {
		t.Fatalf("offset 0 was read as a section: %+v", doc.Facts)
	}
	doc, err = Read(t.Context(), pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R /X (/Encrypt 4 0 R) >>", "<< /Type /Pages /Kids [] /Count 0 >>"}))
	if err != nil {
		t.Fatal(err)
	}
	doc.Facts.XRefChainComplete = false
	if doc.refuseUnreadEncryption(t.Context()) == nil {
		t.Fatal("a file was read whose trailer walk stopped")
	}
}

// withXRefStream replaces the only cross-reference table of a file with a stream.
func withXRefStream(data []byte) []byte {
	at := bytes.LastIndex(data, []byte("\nxref\n")) + 1
	table, rest, _ := bytes.Cut(data[at:], []byte("trailer\n<<"))
	entries, _, _ := bytes.Cut(rest, []byte(">>\nstartxref"))
	rows := [][]byte{{0, 0, 0, 0, 0, 0xff, 0xff}}
	for _, line := range append(bytes.Split(table, []byte("\n"))[3:], fmt.Appendf(nil, "%010d", at)) {
		var offset uint32
		if _, err := fmt.Sscanf(string(line), "%d", &offset); err == nil {
			rows = append(rows, append(binary.BigEndian.AppendUint32([]byte{1}, offset), 0, 0))
		}
	}
	entries, _, _ = bytes.Cut(entries, []byte("/Size"))
	stream := pdftest.Stream(fmt.Sprintf("/Type /XRef /W [1 4 2] /Size %d %s", len(rows), entries), string(bytes.Join(rows, nil)))
	return fmt.Appendf(bytes.Clone(data[:at]), "%d 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", len(rows)-1, stream, at)
}

// shifted returns a file with bytes before its header and with the last sections of
// both files. The one of first stands at the last offset counted from the start of the
// file, and the one of second at the same offset counted from the header.
func shifted(first, second []byte) []byte {
	section := func(data []byte) []byte {
		return data[bytes.LastIndex(data, []byte("\nxref\n"))+1 : bytes.LastIndex(data, []byte("startxref"))]
	}
	size := len(section(first))
	data := append(bytes.Repeat([]byte("x"), size-1), '\n')
	data = append(data, first[:bytes.LastIndex(first, []byte("\nxref\n"))+1]...)
	offset := len(data)
	data = append(append(data, section(first)...), section(second)...)
	return fmt.Appendf(data, "startxref\n%d\n%%%%EOF\n", offset)
}

// TestLexersEndATokenAtADelimiter reads the same tokens with the object and the
// content reader (ISO 32000-1, 7.2.2 and 7.3.5).
func TestLexersEndATokenAtADelimiter(t *testing.T) {
	for _, test := range []struct {
		data string
		// rest is what follows the first token, bad the token that is none.
		name, rest string
		bad        bool
	}{
		{"/A", "A", "", false},
		{"/A(b)", "A", "(b)", false},
		{"/A{1", "A", "{1", false},
		{"/A}1", "A", "}1", false},
		{"/A#7B1", "A{1", "", false},
		{"/ A", "", " A", false},
		{"/\x00A", "", "\x00A", false},
		{"/%c\nA", "", "%c\nA", false},
		{"/#20A", " A", "", false},
		{"/", "", "", false},
		{"/{A", "", "{A", false},
		{"//A", "", "/A", false},
		{"{A", "", "", true},
		{"}", "", "", true},
	} {
		t.Run(fmt.Sprintf("%q", test.data), func(t *testing.T) {
			w := &walker{ctx: t.Context(), limits: DefaultLimits()}
			object := objectRawLexer{w: w, data: []byte(test.data)}
			node, err := object.value(0)
			content := contentLexer{data: []byte(test.data), charge: func(int) bool { return true }}
			operand, contentErr := content.value(0)
			if test.bad {
				if err == nil || contentErr == nil {
					t.Fatalf("errors %v and %v, want both", err, contentErr)
				}
				return
			}
			if err != nil || contentErr != nil {
				t.Fatal(err, contentErr)
			}
			value, err := syntaxValue(w, node, 0)
			if err != nil {
				t.Fatal(err)
			}
			for reader, got := range map[string][3]string{
				"object":  {value.Kind, value.Name, test.data[object.pos:]},
				"content": {operand.Kind, operand.Name, test.data[content.pos:]},
			} {
				if got != [3]string{"name", test.name, test.rest} {
					t.Errorf("%s reader: %q, want the name %q before %q", reader, got, test.name, test.rest)
				}
			}
		})
	}
}

// TestDictionaryEntryAfterAnEmptyName finds an entry behind an empty key.
func TestDictionaryEntryAfterAnEmptyName(t *testing.T) {
	w := &walker{ctx: t.Context(), limits: DefaultLimits()}
	node, found, err := readerTopLevelEntry(t.Context(), w, []byte("<< / 1 /B 2 >>"), "B")
	if err != nil || !found || string(node.data) != "2" {
		t.Fatalf("entry %q, found %v, %v", node.data, found, err)
	}
}
