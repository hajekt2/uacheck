package document

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

const (
	isPass       = "pass"
	notApply     = "not_applicable"
	noP          = "fail encryption-permissions-missing"
	noBits       = "undecided encryption-permissions-missing"
	bitOff       = "fail accessibility-permission-off"
	unverified   = "undecided encryption-dictionary-unverified"
	duplicateKey = "undecided duplicate-key"
	wrongType    = "undecided wrong-type"
	outOfRange   = "undecided permissions-out-of-range"
)

func encryptionAnswers(t *testing.T, name string, doc *facts.Document, present, accessible string) {
	t.Helper()
	if got := answer(t, doc, EncryptionPermissions); got != present {
		t.Errorf("%s: permissions present = %q, want %q", name, got, present)
	}
	if got := answer(t, doc, EncryptionAccessibility); got != accessible {
		t.Errorf("%s: accessibility = %q, want %q", name, got, accessible)
	}
}

func openFile(t *testing.T, data []byte) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// carrier is a plain file whose object 4 is read as the encryption dictionary.
// The reader refuses to open a really encrypted file with most of these values.
// Object 5 and later are the extra ones.
func carrier(t *testing.T, dictionary string, extra ...string) *facts.Document {
	t.Helper()
	objects := append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		dictionary,
	}, extra...)
	doc := openFile(t, pdftest.Serialize(objects))
	doc.PDF.EncryptRef = &pdf.Ref{Object: 4}
	return doc
}

func encrypted(t *testing.T, revision int, permissions int32) []byte {
	t.Helper()
	data, err := pdftest.EncryptPermissions(t.Context(), pdftest.Catalog(pdftest.CatalogXMP), revision, revision != 6, uint32(permissions))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Bit 10 decides at every revision (ISO 14289-1, 7.16). Bit 5 (16) does not
// stand in for it at revision 2.
func TestEncryptionPermissionBits(t *testing.T) {
	for _, revision := range []int{2, 3, 4, 6} {
		for _, tt := range []struct {
			permissions int32
			accessible  string
		}{
			{-4, isPass}, {-1028, isPass}, {-3392, isPass}, {512, isPass}, {-20, isPass},
			{-3904, bitOff}, {-3888, bitOff}, {-516, bitOff}, {0, bitOff},
		} {
			name := fmt.Sprintf("R%d P %d", revision, tt.permissions)
			doc := openFile(t, encrypted(t, revision, tt.permissions))
			got, err := doc.Encryption(t.Context())
			if err != nil || got.P != tt.permissions || *doc.PDF.Facts.Encryption.Security.R.Value != revision {
				t.Fatalf("%s: the fixture has %+v, %v", name, got, err)
			}
			encryptionAnswers(t, name, doc, isPass, tt.accessible)
		}
	}
}

func TestEncryptionDictionaryEntries(t *testing.T) {
	for _, tt := range []struct {
		dictionary          string
		present, accessible string
		extra               []string
	}{
		// The revision, the handler name and reserved bits do not matter.
		{dictionary: "<< /Filter /Standard /R 5 /P 512 >>", present: isPass, accessible: isPass},
		{dictionary: "<< /Filter /Standard /R 5 /P -516 >>", present: isPass, accessible: bitOff},
		{dictionary: "<< /R 1 /P -4 >>", present: isPass, accessible: isPass},
		{dictionary: "<< /Filter /Owned /P 16 >>", present: isPass, accessible: bitOff},
		{dictionary: "<< /P -2147483648 >>", present: isPass, accessible: bitOff},
		{dictionary: "<< /P 2147483647 >>", present: isPass, accessible: isPass},
		{dictionary: "<< /#50 -4 >>", present: isPass, accessible: isPass},
		{dictionary: "<< /P 5 0 R >>", extra: []string{"-4"}, present: isPass, accessible: isPass},
		{dictionary: "<< /P 5 0 R >>", extra: []string{"6 0 R", "-516"}, present: isPass, accessible: bitOff},

		// No entry: absent, null or a reference to nothing (ISO 32000-1, 7.3.7 and 7.3.10).
		{dictionary: "<< /R 2 >>", present: noP, accessible: noBits},
		{dictionary: "<< /P null >>", present: noP, accessible: noBits},
		{dictionary: "<< /P 90 0 R >>", present: noP, accessible: noBits},
		{dictionary: "<< /P 5 0 R >>", extra: []string{"null"}, present: noP, accessible: noBits},
		// Only the dictionary's own entry counts.
		{dictionary: "<< /Filter /P /Q 1 >>", present: noP, accessible: noBits},
		{dictionary: "<< /CF << /P -4 >> /Q [/P] >>", present: noP, accessible: noBits},
		{dictionary: "<< /Extra (x\\) /P -4) /Q 1 >>", present: noP, accessible: noBits},

		{dictionary: "<< /P true >>", present: wrongType, accessible: wrongType},
		{dictionary: "<< /P /All >>", present: wrongType, accessible: wrongType},
		{dictionary: "<< /P -4.0 >>", present: wrongType, accessible: wrongType},
		{dictionary: "<< /P (-4) >>", present: wrongType, accessible: wrongType},
		{dictionary: "<< /P [-4] >>", present: wrongType, accessible: wrongType},
		{dictionary: "<< /P 2147483648 >>", present: outOfRange, accessible: outOfRange},
		{dictionary: "<< /P 4294967292 >>", present: outOfRange, accessible: outOfRange},
		{dictionary: "<< /P -2147483649 >>", present: outOfRange, accessible: outOfRange},
		{dictionary: "<< /P -4 /P -4 >>", present: duplicateKey, accessible: duplicateKey},
		{dictionary: "<< /P -4 /#50 -516 >>", present: duplicateKey, accessible: duplicateKey},
		{dictionary: "<< /P 5 0 R >>", extra: []string{"5 0 R"}, present: "undecided object-unreadable", accessible: "undecided object-unreadable"},

		{dictionary: "null", present: "undecided object-missing", accessible: "undecided object-missing"},
		{dictionary: "90 0 R", present: "undecided object-missing", accessible: "undecided object-missing"},
		{dictionary: "42", present: wrongType, accessible: wrongType},
		{dictionary: "[/P -4]", present: wrongType, accessible: wrongType},
		{dictionary: "4 0 R", present: "undecided object-unreadable", accessible: "undecided object-unreadable"},
	} {
		encryptionAnswers(t, tt.dictionary+" "+strings.Join(tt.extra, " "), carrier(t, tt.dictionary, tt.extra...), tt.present, tt.accessible)
	}
}

func TestEncryptionFindings(t *testing.T) {
	doc := openFile(t, encrypted(t, 3, -3904))
	result, err := EncryptionAccessibility(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	result.Findings[0].RuleID = result.RuleID // as the engine does
	if err := result.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	finding := result.Findings[0]
	want := fmt.Sprintf("%d %d R", doc.PDF.EncryptRef.Object, doc.PDF.EncryptRef.Generation)
	if result.Counts != (rule.Counts{Failed: 1}) || finding.Location.On != rule.OnDocument || finding.Location.Page != 0 ||
		finding.Location.Object != want || len(finding.Facts) != 1 || finding.Facts["P"] != int32(-3904) {
		t.Errorf("result = %+v", result)
	}
}

func TestUnencryptedFile(t *testing.T) {
	for name, data := range map[string][]byte{
		"plain": pdftest.Catalog(pdftest.CatalogXMP),
		"stray": pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>\n% /Encrypt 4 0 R",
			"<< /Filter /Standard /V 1 /R 2 /Length 40 >>",
		}),
	} {
		encryptionAnswers(t, name, openFile(t, data), notApply, notApply)
	}
}

// revise appends a revision with one object to an encrypted file of pdftest.
func revise(t *testing.T, data []byte, object int, body, encrypt string) []byte {
	t.Helper()
	text := string(data)
	trailer := strings.TrimSuffix(strings.TrimSpace(text[strings.LastIndex(text, "trailer")+len("trailer"):strings.LastIndex(text, "startxref")]), ">>")
	var size int
	previous := strings.Fields(text[strings.LastIndex(text, "startxref")+len("startxref"):])[0]
	if _, err := fmt.Sscanf(trailer[strings.Index(trailer, "/Size"):], "/Size %d", &size); err != nil {
		t.Fatal(err)
	}
	trailer = strings.Replace(trailer, fmt.Sprintf("/Size %d", size), fmt.Sprintf("/Size %d", max(size, object+1)), 1)
	if encrypt != "" {
		start := strings.Index(trailer, "/Encrypt ")
		end := start + strings.Index(trailer[start:], " R") + len(" R")
		trailer = trailer[:start] + encrypt + trailer[end:]
	}
	out := bytes.Clone(data)
	offset := len(out)
	out = fmt.Appendf(out, "%d 0 obj\n%s\nendobj\n", object, body)
	xref := len(out)
	return fmt.Appendf(out, "xref\n%d 1\n%010d 00000 n \ntrailer\n%s/Prev %s >>\nstartxref\n%d\n%%%%EOF\n", object, offset, trailer, previous, xref)
}

func TestEncryptionInSeveralRevisions(t *testing.T) {
	data := encrypted(t, 4, -4)
	doc := openFile(t, data)
	number := doc.PDF.EncryptRef.Object
	text := string(data)
	start := strings.Index(text, fmt.Sprintf("\n%d 0 obj", number)) + 1
	start += strings.Index(text[start:], "obj") + len("obj")
	dictionary := strings.TrimSpace(text[start : start+strings.Index(text[start:], "endobj")])
	spare := number + 1
	trailerOnly := func(entries string) []byte {
		return bytes.Replace(data, fmt.Appendf(nil, "/Encrypt %d 0 R", number), []byte(entries), 1)
	}
	current := fmt.Sprintf("/Encrypt %d 0 R", number)
	for _, tt := range []struct {
		name                string
		data                []byte
		present, accessible string
	}{
		{"the dictionary again", revise(t, data, number, dictionary, ""), isPass, isPass},
		{"another object", revise(t, data, spare, "null", ""), isPass, isPass},
		// The reader still uses the dictionary of the first revision.
		{"a newer dictionary", revise(t, data, spare, dictionary, fmt.Sprintf("/Encrypt %d 0 R", spare)), unverified, unverified},
		{"P twice in the newer one", revise(t, data, number, strings.Replace(dictionary, "/P -4", "/P -516/P -4", 1), current), duplicateKey, duplicateKey},
		{"Encrypt twice", trailerOnly("/Encrypt 1 0 R" + current), duplicateKey, duplicateKey},
		{"bytes after the end", append(bytes.Clone(data), "junk\n"...), unverified, unverified},
		{"bytes before the header", append([]byte("junk\n"), data...), unverified, unverified},
	} {
		encryptionAnswers(t, tt.name, openFile(t, tt.data), tt.present, tt.accessible)
	}
}

// The newest table gives the dictionary P -516. A copy with P -4 that no table
// lists follows it, and damage keeps the reader from walking the tables.
func TestEncryptionShadowedByAnUnlistedDictionary(t *testing.T) {
	data := encrypted(t, 4, -4)
	number := openFile(t, data).PDF.EncryptRef.Object
	text := string(data)
	start := strings.Index(text, fmt.Sprintf("\n%d 0 obj", number)) + 1
	start += strings.Index(text[start:], "obj") + len("obj")
	dictionary := strings.TrimSpace(text[start : start+strings.Index(text[start:], "endobj")])
	newer := strings.Replace(dictionary, "/P -4", "/P -516", 1)
	stray := fmt.Sprintf("%s\nendobj\n%d 0 obj\n%s", newer, number, dictionary)
	// revise lists the first of the two objects that it appends.
	sound := revise(t, data, number, stray, "")
	// The trailer follows its table, so the offset of the table stays. No table
	// stands at offset 17.
	at := bytes.LastIndex(sound, []byte("/Prev "))
	end := at + bytes.Index(sound[at:], []byte(" >>"))
	brokenPrev := append(append(bytes.Clone(sound[:at]), "/Prev 17"...), sound[end:]...)
	// The same length, so that every offset stays.
	brokenTable := bytes.Replace(sound, []byte("\nxref\n"), []byte("\nxreF\n"), 1)
	for name, file := range map[string][]byte{"Prev": brokenPrev, "older table": brokenTable} {
		doc := openFile(t, file)
		if doc.PDF.Facts.XRefChainComplete || doc.PDF.Facts.Encryption.Security.SourceVerified {
			t.Errorf("%s: the reader calls the file sound", name)
		}
		encryptionAnswers(t, name, doc, unverified, unverified)
	}
	// With sound tables the listed dictionary decides, so the copy is what differs.
	if got, err := openFile(t, encrypted(t, 4, -516)).Encryption(t.Context()); err != nil || got.P != -516 {
		t.Fatalf("control = %+v, %v", got, err)
	}
}

// The reader's own walk of the tables is enough to doubt the dictionary.
func TestEncryptionNeedsACompleteChain(t *testing.T) {
	doc := openFile(t, encrypted(t, 4, -4))
	doc.PDF.Facts.XRefChainComplete = false
	encryptionAnswers(t, "incomplete chain", doc, unverified, unverified)
	plain := carrier(t, "<< /P -4 >>")
	plain.PDF.Facts.XRefChainComplete = false
	encryptionAnswers(t, "incomplete chain, no security facts", plain, unverified, unverified)
}

// The files of TestEncryptionPermissionBits have the P entry in the dictionary.
// Here it is an object of its own, in a file of the standard handler with an
// empty user password (ISO 32000-1, algorithms 2 to 4).
func TestEncryptionIndirectPermissions(t *testing.T) {
	fixture := string(readFixture(t, "encrypted-permissions-key-present.pdf", "52361859e1157bd453377fa33f3cb1acc7418a99e5b64024aaa50ca88f82fe1a"))
	objects := []string{}
	for number := 1; number <= 4; number++ {
		start := strings.Index(fixture, fmt.Sprintf("%d 0 obj", number)) + len("1 0 obj")
		objects = append(objects, strings.TrimSpace(fixture[start:start+strings.Index(fixture[start:], "endobj")]))
	}
	objects[3] = strings.Replace(objects[3], "/P -4", "/P 5 0 R", 1)
	data := pdftest.Serialize(append(objects, "-4"))
	trailer := fixture[strings.Index(fixture, "/Encrypt"):strings.LastIndex(fixture, ">>")]
	data = bytes.Replace(data, []byte("/Root 1 0 R >>\nstartxref"), []byte("/Root 1 0 R "+trailer+">>\nstartxref"), 1)
	doc := openFile(t, data)
	if doc.PDF.EncryptRef == nil {
		t.Fatal("the fixture is not encrypted")
	}
	encryptionAnswers(t, "indirect P", doc, isPass, isPass)
}

func readFixture(t *testing.T, name, digest string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(data); digest != "" && hex.EncodeToString(sum[:]) != digest {
		t.Fatalf("%s has changed", name)
	}
	return data
}

func TestEncryptionVectors(t *testing.T) {
	var vectors []struct {
		Name, Trailer string
		Objects       []string
	}
	if err := json.Unmarshal(readFixture(t, "encryption-vectors.json", ""), &vectors); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"unencrypted":                    {notApply, notApply},
		"revision-2-all-allowed":         {isPass, isPass},
		"revision-2-copy-off-bit-10-set": {isPass, isPass},
		"revision-3-all-allowed":         {isPass, isPass},
		"revision-3-bit-10-off":          {isPass, bitOff},
	}
	for _, v := range vectors {
		data := pdftest.Serialize(v.Objects)
		if v.Trailer != "" {
			// Entries of the trailer move no object or cross-reference offset.
			data = bytes.Replace(data, []byte("/Root 1 0 R >>\nstartxref"), []byte("/Root 1 0 R "+v.Trailer+" >>\nstartxref"), 1)
		}
		// The reader does not open a file of revision 1.
		if v.Name == "revision-1" {
			if _, err := facts.Open(t.Context(), data); err == nil {
				t.Errorf("%s was opened", v.Name)
			}
			continue
		}
		expected, known := want[v.Name]
		if !known {
			t.Fatalf("no answer for %s", v.Name)
		}
		encryptionAnswers(t, v.Name, openFile(t, data), expected[0], expected[1])
	}
	if len(vectors) != len(want)+1 {
		t.Errorf("%d vectors", len(vectors))
	}

	encryptionAnswers(t, "fixture with P", openFile(t, readFixture(t, "encrypted-permissions-key-present.pdf", "52361859e1157bd453377fa33f3cb1acc7418a99e5b64024aaa50ca88f82fe1a")), isPass, isPass)
	// Without P the reader does not open the file, so no rule answers.
	missing := readFixture(t, "encrypted-no-permissions-key.pdf", "2b92971605b86d4de50c4dcd6aad45d6080176012db0b181d7c73b942f7bd3dc")
	if _, err := facts.Open(t.Context(), missing); err == nil || !strings.Contains(err.Error(), "encryption_invalid") {
		t.Errorf("file without P: %v", err)
	}
}
