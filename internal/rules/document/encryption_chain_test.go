package document

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
)

// The builders below write small files of the standard handler with an empty
// user password. They hold no string or stream that is encrypted, so the reader
// opens them with the permissions of either dictionary.
const fileID = "0123456789abcdef"

// permissionsDictionary is the dictionary of revision 2 for P -4, with bit 10, or
// -516, without it. U is made from P, the identifier and an O of 32 bytes 07
// (ISO 32000-1, algorithms 2 and 4).
func permissionsDictionary(permissions int32) string {
	user := map[int32]string{
		-4:   "14de05a068244fb07a45449d4c58071583f2e8814947e6a583fb62b77090f87a",
		-516: "7ac71aa6891ff680ffcea0058e483f9eadfdc92b4698c7b2f7c0b6d971558930",
	}[permissions]
	return fmt.Sprintf("<< /Filter /Standard /V 1 /R 2 /Length 40 /P %d /O <%s> /U <%s> >>", permissions, strings.Repeat("07", 32), user)
}

var encryptionEntries = fmt.Sprintf("/Root 1 0 R /Encrypt 4 0 R /ID [<%x> <%x>]", fileID, fileID)

type pdfFile struct{ bytes.Buffer }

// newFile writes objects 1 to 3, a document of one empty page.
func newFile() (*pdfFile, map[int]int) {
	f := &pdfFile{}
	f.WriteString("%PDF-1.7\n")
	return f, map[int]int{
		1: f.object(1, "<< /Type /Catalog /Pages 2 0 R >>"),
		2: f.object(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
		3: f.object(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"),
	}
}

func (f *pdfFile) object(number int, body string) int {
	offset := f.Len()
	fmt.Fprintf(f, "%d 0 obj\n%s\nendobj\n", number, body)
	return offset
}

// table writes a classic table with these objects, its trailer and startxref.
func (f *pdfFile) table(offsets map[int]int, trailer string) int {
	offset := f.Len()
	f.WriteString("xref\n0 1\n0000000000 65535 f \n")
	numbers := make([]int, 0, len(offsets))
	for number := range offsets {
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	for _, number := range numbers {
		fmt.Fprintf(f, "%d 1\n%010d 00000 n \n", number, offsets[number])
	}
	fmt.Fprintf(f, "trailer\n<< %s >>\nstartxref\n%d\n%%%%EOF\n", trailer, offset)
	return offset
}

// stream writes a cross-reference stream whose entries are at these offsets, in
// the order of the /Index entries that the dictionary has.
func (f *pdfFile) stream(number int, dictionary string, offsets ...int) int {
	offset := f.Len()
	var data []byte
	for _, at := range offsets {
		if at < 0 {
			at = offset // the stream itself
		}
		data = append(data, 1)
		data = binary.BigEndian.AppendUint32(data, uint32(at))
		data = binary.BigEndian.AppendUint16(data, 0)
	}
	fmt.Fprintf(f, "%d 0 obj\n<< /Type /XRef /W [1 4 2] /Length %d %s >>\nstream\n%s\nendstream\nendobj\n", number, len(data), dictionary, data)
	return offset
}

// twoPrev has a revision whose trailer has /Prev twice, one to each of two older
// tables. They give the dictionary as first and second.
func twoPrev(first, second string, more bool) []byte {
	f, offsets := newFile()
	tables := [2]int{}
	for i, dictionary := range []string{first, second} {
		offsets[4] = f.object(4, dictionary)
		tables[i] = f.table(offsets, "/Size 5 "+encryptionEntries)
	}
	spare := f.object(5, "null")
	last := f.table(map[int]int{5: spare}, fmt.Sprintf("/Size 6 %s /Prev %d /Prev %d", encryptionEntries, tables[0], tables[1]))
	if more {
		f.table(map[int]int{6: f.object(6, "null")}, fmt.Sprintf("/Size 7 %s /Prev %d", encryptionEntries, last))
	}
	return f.Bytes()
}

// twoStreams has a hybrid table with /XRefStm twice. Only the streams list the
// dictionary, as first and second.
func twoStreams(first, second string) []byte {
	f, offsets := newFile()
	at := [2]int{f.object(4, first), f.object(4, second)}
	streams := [2]int{}
	for i := range streams {
		streams[i] = f.stream(5+i, fmt.Sprintf("/Size %d /Root 1 0 R /Index [4 1 %d 1]", 6+i, 5+i), at[i], -1)
	}
	f.table(offsets, fmt.Sprintf("/Size 7 %s /XRefStm %d /XRefStm %d", encryptionEntries, streams[0], streams[1]))
	return f.Bytes()
}

// twoIndexes adds a revision whose cross-reference stream has /Index twice. Read
// with one, it replaces the dictionary; read with the other, it does not.
func twoIndexes(old, newer string, indexes ...int) []byte {
	f, offsets := newFile()
	offsets[4] = f.object(4, old)
	previous := f.stream(7, "/Size 8 /Index [1 1 2 1 3 1 4 1 7 1] "+encryptionEntries, offsets[1], offsets[2], offsets[3], offsets[4], -1)
	fmt.Fprintf(f, "startxref\n%d\n%%%%EOF\n", previous)
	at := f.object(4, newer)
	last := f.stream(8, fmt.Sprintf("/Size 9 /Index [%d 1 8 1] /Index [%d 1 8 1] /Prev %d %s", indexes[0], indexes[1], previous, encryptionEntries), at, -1)
	fmt.Fprintf(f, "startxref\n%d\n%%%%EOF\n", last)
	return f.Bytes()
}

// Readers differ in which value of a repeated key they take, so they can follow
// different cross-reference data. Neither order may decide.
func TestEncryptionRepeatedCrossReferenceKeys(t *testing.T) {
	set, clear := permissionsDictionary(-4), permissionsDictionary(-516)
	none := "<< /Filter /Standard /V 1 /R 2 /Length 40 >>"
	for name, data := range map[string][]byte{
		"Prev set then clear":        twoPrev(set, clear, false),
		"Prev clear then set":        twoPrev(clear, set, false),
		"Prev without P then set":    twoPrev(none, set, false),
		"Prev below a sound trailer": twoPrev(clear, set, true),
		"XRefStm clear then set":     twoStreams(clear, set),
		"XRefStm set then clear":     twoStreams(set, clear),
		"Index new then other":       twoIndexes(set, clear, 4, 6),
		"Index other then new":       twoIndexes(set, clear, 6, 4),
	} {
		doc := openFile(t, data)
		if security := doc.PDF.Facts.Encryption.Security; security.SourceVerified || security.SourceReason != "security_xref_key_repeated" {
			t.Errorf("%s: verified %v, %q", name, security.SourceVerified, security.SourceReason)
		}
		encryptionAnswers(t, name, doc, unverified, unverified)
		// The rules look at the trailers themselves too.
		doc = openFile(t, data)
		doc.PDF.Facts.Encryption.Security.SourceVerified = true
		encryptionAnswers(t, name+", trailers alone", doc, duplicateKey, duplicateKey)
	}
}

// hybridFile writes the dictionary twice. The table and the stream that
// supplements it each name one copy, or none when the number is 0.
func hybridFile(t *testing.T, inTable, inStream int32) []byte {
	t.Helper()
	f, offsets := newFile()
	streamed := 0
	if inStream != 0 {
		streamed = f.object(4, permissionsDictionary(inStream))
	}
	if inTable != 0 {
		offsets[4] = f.object(4, permissionsDictionary(inTable))
	}
	index, entries := "5 1", []int{-1}
	if inStream != 0 {
		index, entries = "4 1 5 1", []int{streamed, -1}
	}
	offsets[5] = f.stream(5, "/Size 6 /Root 1 0 R /Index ["+index+"]", entries...)
	f.table(offsets, fmt.Sprintf("/Size 6 %s /XRefStm %d", encryptionEntries, offsets[5]))
	return f.Bytes()
}

// A reader of a hybrid file looks in the table before the stream that
// supplements it (ISO 32000-1, 7.5.8.4).
func TestEncryptionInAHybridFile(t *testing.T) {
	for _, tt := range []struct {
		name            string
		inTable, stream int32
		accessible      string
	}{
		{"the table wins, without the bit", -516, -4, bitOff},
		{"the table wins, with the bit", -4, -516, isPass},
		{"only the stream", 0, -4, isPass},
		{"only the stream, without the bit", 0, -516, bitOff},
		{"only the table", -4, 0, isPass},
	} {
		doc := openFile(t, hybridFile(t, tt.inTable, tt.stream))
		if !doc.PDF.Facts.Encryption.Security.SourceVerified {
			t.Errorf("%s: %s", tt.name, doc.PDF.Facts.Encryption.Security.SourceReason)
		}
		encryptionAnswers(t, tt.name, doc, isPass, tt.accessible)
	}
}

// predicted adds a revision whose cross-reference stream gives the offset of the
// newest dictionary in two bytes, a and b. Read with predictor 1 they name the
// first copy. Read with predictor 2, which adds a to b, they name the second.
// entries are the /DecodeParms of the stream and any keys after it, with LENGTH
// standing for the length of its data.
func predicted(t *testing.T, first, second, entries string) []byte {
	t.Helper()
	const a = 0xf0
	f, offsets := newFile()
	offsets[4] = f.object(4, permissionsDictionary(-4))
	previous := f.stream(7, "/Size 8 /Index [1 1 2 1 3 1 4 1 7 1] "+encryptionEntries, offsets[1], offsets[2], offsets[3], offsets[4], -1)
	fmt.Fprintf(f, "startxref\n%d\n%%%%EOF\n%%", previous)
	f.WriteString(strings.Repeat(" ", a<<8+3-f.Len()) + "\n")
	at := f.object(4, first)
	f.WriteString(strings.Repeat("\n", at+a-f.Len()))
	f.object(4, second)
	var data bytes.Buffer
	w := zlib.NewWriter(&data)
	if _, err := w.Write([]byte{a, byte(at - a<<8)}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	last := f.Len()
	entries = strings.ReplaceAll(entries, "LENGTH", strconv.Itoa(data.Len()))
	fmt.Fprintf(f, "8 0 obj\n<< /Type /XRef /Size 9 /W [0 2 0] /Index [4 1] /Filter /FlateDecode /Length %d %s /Prev %d %s >>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
		data.Len(), entries, previous, encryptionEntries, data.Bytes(), last)
	return f.Bytes()
}

const predictor1, predictor2 = "<< /Predictor 1 /Columns 2 >>", "<< /Predictor 2 /Columns 2 >>"

// The parameters of the filter decide where the entries of a stream point, so a
// repeated one, outside /DecodeParms or inside it, may not decide either.
func TestEncryptionRepeatedStreamKeys(t *testing.T) {
	set, clear := permissionsDictionary(-4), permissionsDictionary(-516)
	none := "<< /Filter /Standard /V 1 /R 2 /Length 40 >>"
	for _, tt := range []struct{ name, entries, accessible string }{
		{"predictor 1", "/DecodeParms " + predictor1, bitOff},
		{"predictor 2", "/DecodeParms " + predictor2, isPass},
		{"predictor 2 in an array", "/DecodeParms [" + predictor2 + "]", isPass},
	} {
		doc := openFile(t, predicted(t, clear, set, tt.entries))
		if security := doc.PDF.Facts.Encryption.Security; !security.SourceVerified {
			t.Errorf("%s: %s", tt.name, security.SourceReason)
		}
		encryptionAnswers(t, tt.name, doc, isPass, tt.accessible)
	}
	for _, tt := range []struct{ name, first, entries string }{
		{"DecodeParms 1 then 2", clear, "/DecodeParms " + predictor1 + " /DecodeParms " + predictor2},
		{"DecodeParms 2 then 1", clear, "/DecodeParms " + predictor2 + " /DecodeParms " + predictor1},
		{"DecodeParms, a copy without P", none, "/DecodeParms " + predictor1 + " /DecodeParms " + predictor2},
		{"Predictor 1 then 2", clear, "/DecodeParms << /Predictor 1 /Predictor 2 /Columns 2 >>"},
		{"Predictor 2 then 1", clear, "/DecodeParms << /Predictor 2 /Predictor 1 /Columns 2 >>"},
		{"Predictor twice in an array", clear, "/DecodeParms [<< /Predictor 1 /Predictor 2 /Columns 2 >>]"},
		{"Filter twice", clear, "/DecodeParms " + predictor1 + " /Filter /FlateDecode"},
		{"Length twice", clear, "/DecodeParms " + predictor1 + " /Length LENGTH"},
	} {
		data := predicted(t, tt.first, set, tt.entries)
		doc := openFile(t, data)
		if security := doc.PDF.Facts.Encryption.Security; security.SourceVerified || security.SourceReason != "security_xref_key_repeated" {
			t.Errorf("%s: verified %v, %q", tt.name, security.SourceVerified, security.SourceReason)
		}
		encryptionAnswers(t, tt.name, doc, unverified, unverified)
		doc = openFile(t, data)
		doc.PDF.Facts.Encryption.Security.SourceVerified = true
		encryptionAnswers(t, tt.name+", trailers alone", doc, duplicateKey, duplicateKey)
	}
}

// Only direct values are taken for the filter parameters, so nothing has to be
// followed to find a repeated key in them. Such a file is not opened, or not
// proven.
func TestEncryptionIndirectDecodeParms(t *testing.T) {
	for _, entries := range []string{"/DecodeParms 3 0 R", "/DecodeParms [3 0 R]", "/DecodeParms << /Predictor 3 0 R /Columns 2 >>"} {
		doc, err := facts.Open(t.Context(), predicted(t, permissionsDictionary(-516), permissionsDictionary(-4), entries))
		if err != nil {
			t.Logf("%s: %v", entries, err)
			continue
		}
		if security := doc.PDF.Facts.Encryption.Security; security.SourceVerified {
			t.Errorf("%s: verified", entries)
		}
		encryptionAnswers(t, entries, doc, unverified, unverified)
	}
}

// The reader follows 64 revisions. The finding on a longer file has to name a
// reader limit, because such a file need not be damaged.
func TestEncryptionBeyondTheRevisionLimit(t *testing.T) {
	for _, revisions := range []int{64, 65} {
		f, offsets := newFile()
		offsets[4] = f.object(4, permissionsDictionary(-4))
		previous := f.table(offsets, "/Size 5 "+encryptionEntries)
		for range revisions - 1 {
			previous = f.table(map[int]int{5: f.object(5, "null")}, fmt.Sprintf("/Size 6 %s /Prev %d", encryptionEntries, previous))
		}
		doc, name := openFile(t, f.Bytes()), fmt.Sprintf("%d revisions", revisions)
		if revisions == 64 {
			encryptionAnswers(t, name, doc, isPass, isPass)
			continue
		}
		encryptionAnswers(t, name, doc, unverified, unverified)
		result, err := EncryptionPermissions(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		if message := result.Findings[0].Message; !strings.Contains(message, "or exceed a reader limit") {
			t.Errorf("%s: %q", name, message)
		}
	}
}
