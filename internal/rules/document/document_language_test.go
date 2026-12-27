package document

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func openLanguageDoc(t *testing.T, entry string) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R " + entry + " >>", "<< /Type /Pages /Kids [] /Count 0 >>"}))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// languageAnswer is the outcome, and the code of the only finding when there is one.
func languageAnswer(t *testing.T, doc *facts.Document, check func(context.Context, *facts.Document) (rule.Result, error)) (string, rule.Result) {
	t.Helper()
	result, err := check(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Findings {
		if f.RuleID != result.RuleID {
			t.Errorf("finding names rule %q, want %q", f.RuleID, result.RuleID)
		}
	}
	completed := result
	completed.Findings = slices.Clone(result.Findings)
	if err := completed.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := completed.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(completed.Findings) == 0 {
		return string(result.Outcome), completed
	}
	f := completed.Findings[0]
	if len(completed.Findings) != 1 || f.Location.On != rule.OnDocument || f.Location.Page != 0 || f.Location.Object != "1 0 R" {
		t.Fatalf("result = %+v", completed)
	}
	return string(result.Outcome) + " " + f.Code, completed
}

func TestDocumentLanguageRules(t *testing.T) {
	const (
		na, pass  = "not_applicable", "pass"
		malformed = "fail language-not-a-tag"
		notTag    = "warn language-not-a-tag"
		unknown   = "warn language-code-unknown"
		private   = "warn language-private-use"
		registerd = "warn language-tag-registered-form"
	)
	tests := []struct{ entry, wellFormed, known string }{
		{"", na, na},
		{"/Lang null", na, na},
		{"/Lang 9 0 R", na, na},
		{"/Lang ()", pass, pass},
		{"/Lang <FEFF>", pass, pass},
		{"/Lang (   )", malformed, notTag},
		{"/Lang (en)", pass, pass},
		{"/Lang (en-GB)", pass, pass},
		{"/Lang (nb-NO)", pass, pass},
		{"/Lang (zh-Hans-CN)", pass, pass},
		{"/Lang (EN-us)", pass, pass},
		{"/Lang <FEFF0065006E>", pass, pass},
		{"/Lang (fil)", pass, pass},
		{"/Lang (und)", pass, pass},
		{"/Lang (i-klingon)", pass, registerd},
		{"/Lang (x-custom)", pass, private},
		// Without a subtag there is no 'i-' or 'x-' tag, only a code that is not listed.
		{"/Lang (i)", pass, unknown},
		{"/Lang (x)", pass, unknown},
		{"/Lang (I)", pass, unknown},
		{"/Lang (zz)", pass, unknown},
		{"/Lang (xx)", pass, unknown},
		{"/Lang (qqq)", pass, unknown},
		{"/Lang (qaa)", pass, unknown},
		{"/Lang (English)", pass, unknown},
		{"/Lang (q-test)", pass, unknown},
		// Withdrawn codes and ISO 639-2/B codes are not in the tables.
		{"/Lang (iw)", pass, unknown},
		{"/Lang (in)", pass, unknown},
		{"/Lang (fre)", pass, unknown},
		{"/Lang (en_US)", malformed, notTag},
		{"/Lang (123)", malformed, notTag},
		{"/Lang (en-)", malformed, notTag},
		{"/Lang (-en)", malformed, notTag},
		{"/Lang (en--GB)", malformed, notTag},
		{"/Lang (en-abcdefghi)", malformed, notTag},
		{`/Lang (\351n)`, malformed, notTag},
		{"/Lang <00>", malformed, notTag},
		{"/Lang <FEFF007A007A0000>", malformed, notTag},
		{"/Lang <FEFF001B656E001B0065006E>", "undecided catalog-lang-escape", "undecided catalog-lang-escape"},
		{"/Lang /en", "undecided catalog-lang-wrong-type", "undecided catalog-lang-wrong-type"},
		{"/Lang 5", "undecided catalog-lang-wrong-type", "undecided catalog-lang-wrong-type"},
		{"/Lang true", "undecided catalog-lang-wrong-type", "undecided catalog-lang-wrong-type"},
		{"/Lang << >>", "undecided catalog-lang-wrong-type", "undecided catalog-lang-wrong-type"},
		{"/Lang (en) /Lang (en)", "undecided catalog-lang-duplicate-key", "undecided catalog-lang-duplicate-key"},
		{"/Lang (" + strings.Repeat("a-", 1<<15) + "a)", "undecided catalog-lang-read-limit", "undecided catalog-lang-read-limit"},
	}
	for _, tt := range tests {
		doc := openLanguageDoc(t, tt.entry)
		name := tt.entry
		if len(name) > 60 {
			name = name[:60]
		}
		if got, _ := languageAnswer(t, doc, LanguageWellFormed); got != tt.wellFormed {
			t.Errorf("%q: well formed = %q, want %q", name, got, tt.wellFormed)
		}
		got, result := languageAnswer(t, doc, LanguageKnown)
		if got != tt.known {
			t.Errorf("%q: known = %q, want %q", name, got, tt.known)
		}
		if result.Outcome == rule.OutcomeFail || result.Counts.Failed != 0 {
			t.Errorf("%q: a quality rule failed", name)
		}
	}
}

// The evidence of a finding, and the words for each way an entry is not a tag.
func TestDocumentLanguageProblemEvidence(t *testing.T) {
	tests := []struct {
		entry, problem string
		bytes          int
		says           string
	}{
		{"<FEFFD800>", "not-decodable", 4, "its bytes are not a valid text string"},
		{"<FEFF00E9006E>", "non-ascii", 6, "it has a character outside ASCII"},
		{"<656E0B>", "white-space", 3, "it has white space"},
		{"<656E0C>", "white-space", 3, "it has white space"},
		{"(en_US)", "underscore", 5, "it uses an underscore instead of a hyphen"},
		{"(en-)", "empty-subtag", 3, "a hyphen stands at the start or end, or two hyphens stand together"},
		{"(en-abcdefghi)", "subtag-too-long", 12, "a part between hyphens has more than eight characters"},
		{"(1n)", "digit-in-primary-subtag", 2, "the part before the first hyphen has a digit"},
		{"(en+GB)", "other-character", 5, "it has a character other than a letter, digit or hyphen"},
	}
	for _, tt := range tests {
		doc := openLanguageDoc(t, "/Lang "+tt.entry)
		_, result := languageAnswer(t, doc, LanguageWellFormed)
		message := "The catalog Lang entry is not a language tag: " + tt.says + ". Write it as a tag such as 'en' or 'en-GB', with hyphens and no spaces."
		if f := result.Findings[0]; !reflect.DeepEqual(f.Facts, map[string]any{"problem": tt.problem, "bytes": tt.bytes}) || f.Message != message {
			t.Errorf("%s: facts %v, message %q", tt.entry, f.Facts, f.Message)
		}
		_, result = languageAnswer(t, doc, LanguageKnown)
		if f := result.Findings[0]; !reflect.DeepEqual(f.Facts, map[string]any{"problem": tt.problem}) {
			t.Errorf("%s: facts of the advice %v", tt.entry, f.Facts)
		}
	}
	for entry, subtag := range map[string]string{"(ZZ-Latn)": "zz", "(x-custom)": "x", "(I-klingon)": "i", "(English)": "english"} {
		_, result := languageAnswer(t, openLanguageDoc(t, "/Lang "+entry), LanguageKnown)
		f := result.Findings[0]
		if !reflect.DeepEqual(f.Facts, map[string]any{"primary_subtag": subtag}) {
			t.Errorf("%s: facts %v", entry, f.Facts)
		}
		if f.Code == "language-code-unknown" && !strings.Contains(f.Message, "starts with '"+subtag+"',") {
			t.Errorf("%s: message %q", entry, f.Message)
		}
	}
}

func TestDocumentLanguageUndecided(t *testing.T) {
	entry := map[string]any{"entry": "Lang"}
	catalog := map[string]any{"entry": "Catalog"}
	file := func(lang string, extra ...string) []byte {
		return pdftest.Serialize(append([]string{"<< /Type /Catalog /Pages 2 0 R " + lang + " >>", "<< /Type /Pages /Kids [] /Count 0 >>"}, extra...))
	}
	tests := []struct {
		name string
		data []byte
		// catalog is the object to read as the catalog, when not the one of the
		// file, and -1 for no catalog reference.
		catalog int
		code    string
		facts   map[string]any
	}{
		{"name", file("/Lang /en"), 0, "catalog-lang-wrong-type", map[string]any{"entry": "Lang", "value_kind": "name"}},
		{"duplicate", file("/Lang (en) /Lang (fr)"), 0, "catalog-lang-duplicate-key", entry},
		{"lost object in a damaged file", bytes.Replace(file("/Lang 99 0 R"), []byte("%PDF-1.7\n"), []byte("%PDF-1.7\n%pad\n"), 1), 0, "catalog-lang-unresolved", entry},
		{"reference loop", file("/Lang 3 0 R", "3 0 R"), 0, "catalog-lang-unreadable", entry},
		{"escape", file("/Lang <FEFF001B656E001B0065006E>"), 0, "catalog-lang-escape", entry},
		{"over the limit", file("/Lang (" + strings.Repeat("a", 65537) + ")"), 0, "catalog-lang-read-limit", entry},
		{"catalog that is an array", file("", "[1]"), 3, "catalog-wrong-type", map[string]any{"entry": "Catalog", "value_kind": "array"}},
		{"catalog that is a reference loop", file("", "3 0 R"), 3, "catalog-unreadable", catalog},
		{"catalog that is null", file("", "null"), 3, "catalog-unresolved", catalog},
		{"no catalog reference", file("/Lang (en)"), -1, "catalog-unresolved", catalog},
		{"repeated Root", bytes.Replace(file("/Lang (en)"), []byte("/Root 1 0 R"), []byte("/Root 1 0 R /Root 1 0 R"), 1), 0, "catalog-duplicate-key", catalog},
	}
	for _, tt := range tests {
		for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){LanguageWellFormed, LanguageKnown} {
			doc, err := facts.Open(t.Context(), tt.data)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.catalog < 0:
				doc.PDF.CatalogRef = nil
			case tt.catalog > 0:
				doc.PDF.CatalogRef.Object = tt.catalog
			}
			result, err := check(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome != rule.OutcomeUndecided || result.Counts != (rule.Counts{}) || len(result.Findings) != 1 {
				t.Fatalf("%s: result = %+v", tt.name, result)
			}
			if f := result.Findings[0]; f.Code != tt.code || !reflect.DeepEqual(f.Facts, tt.facts) {
				t.Errorf("%s: %s %v, want %s %v", tt.name, f.Code, f.Facts, tt.code, tt.facts)
			}
		}
	}
}

// The most bytes that are read are read and judged, one more is not.
func TestDocumentLanguageReadLimit(t *testing.T) {
	atLimit := "en" + strings.Repeat("-a", 32767)
	for _, tt := range []struct{ lang, wellFormed, known string }{
		{atLimit, "pass", "pass"},
		{"_" + atLimit[1:], "fail language-not-a-tag", "warn language-not-a-tag"},
		{atLimit + "b", "undecided catalog-lang-read-limit", "undecided catalog-lang-read-limit"},
	} {
		doc := openLanguageDoc(t, "/Lang ("+tt.lang+")")
		if got, _ := languageAnswer(t, doc, LanguageWellFormed); got != tt.wellFormed {
			t.Errorf("%d bytes: well formed = %q, want %q", len(tt.lang), got, tt.wellFormed)
		}
		if got, _ := languageAnswer(t, doc, LanguageKnown); got != tt.known {
			t.Errorf("%d bytes: known = %q, want %q", len(tt.lang), got, tt.known)
		}
	}
}

// secondEncryption adds a copy of the encryption dictionary as a new object and
// names both in the trailer, in the order given.
func secondEncryption(t *testing.T, data []byte, copyFirst bool) []byte {
	t.Helper()
	encrypted := regexp.MustCompile(`/Encrypt (\d+) 0 R`).FindSubmatch(data)
	size := regexp.MustCompile(`/Size (\d+)`).FindSubmatch(data)
	table := bytes.LastIndex(data, []byte("\nxref\n")) + 1
	if encrypted == nil || size == nil || table == 0 {
		t.Fatalf("no classic table with encryption: %q", data)
	}
	old, err := strconv.Atoi(string(encrypted[1]))
	if err != nil {
		t.Fatal(err)
	}
	added, err := strconv.Atoi(string(size[1]))
	if err != nil {
		t.Fatal(err)
	}
	dictionary := regexp.MustCompile(fmt.Sprintf(`(?s)\n%d 0 obj(.*?)endobj`, old)).FindSubmatch(data)
	trailer := bytes.Index(data[table:], []byte("trailer"))
	entries := bytes.Split(data[table:table+trailer], []byte("\n"))
	if dictionary == nil || len(entries) < added+2 {
		t.Fatalf("unexpected layout: %q", data)
	}
	out := append([]byte(nil), data[:table]...)
	out = fmt.Appendf(out, "%d 0 obj%sendobj\n", added, dictionary[1])
	next := len(out)
	out = fmt.Appendf(out, "xref\n0 %d\n", added+1)
	out = append(out, bytes.Join(entries[2:added+2], []byte("\n"))...)
	out = fmt.Appendf(out, "\n%010d 00000 n \n", table)
	names := []int{old, added}
	if copyFirst {
		names = []int{added, old}
	}
	rest := bytes.Replace(data[table+trailer:bytes.LastIndex(data, []byte("startxref"))], encrypted[0], fmt.Appendf(nil, "/Encrypt %d 0 R/Encrypt %d 0 R", names[0], names[1]), 1)
	rest = bytes.Replace(rest, size[0], fmt.Appendf(nil, "/Size %d", added+1), 1)
	return fmt.Appendf(append(out, rest...), "startxref\n%d\n%%%%EOF\n", next)
}

// Encrypt decides how the bytes of Lang are decrypted, so that a repeated entry
// leaves the language unknown in either order.
func TestDocumentLanguageRepeatedEncrypt(t *testing.T) {
	plain := pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>", "<< /Type /Pages /Kids [] /Count 0 >>"})
	for name, encrypt := range map[string]func(context.Context, []byte, string, string) ([]byte, error){
		"RC4": pdftest.EncryptWithRC4Passwords,
		"AES": pdftest.EncryptWithAESPasswords,
	} {
		data, err := encrypt(t.Context(), plain, "", "owner")
		if err != nil {
			t.Fatal(err)
		}
		for _, copyFirst := range []bool{false, true} {
			for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){LanguageWellFormed, LanguageKnown} {
				doc, err := facts.Open(t.Context(), secondEncryption(t, data, copyFirst))
				if err != nil {
					t.Fatalf("%s, copy first %t: %v", name, copyFirst, err)
				}
				result, err := check(t.Context(), doc)
				if err != nil {
					t.Fatal(err)
				}
				if result.Outcome != rule.OutcomeUndecided || len(result.Findings) != 1 || result.Findings[0].Code != "catalog-duplicate-key" {
					t.Fatalf("%s, copy first %t: result = %+v", name, copyFirst, result)
				}
				if message := result.Findings[0].Message; !strings.Contains(message, "Root, Encrypt or a cross-reference key") {
					t.Errorf("message = %q", message)
				}
			}
		}
	}
}

func TestDocumentLanguageCancellation(t *testing.T) {
	for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){LanguageWellFormed, LanguageKnown} {
		doc := openLanguageDoc(t, "/Lang (en)")
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := check(canceled, doc); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
		if got, _ := languageAnswer(t, doc, check); got != "pass" {
			t.Fatalf("retry = %s", got)
		}
	}
}

// The finding keeps its ID while the value changes, and no finding repeats it.
func TestDocumentLanguageFindingsAreStableAndPrivate(t *testing.T) {
	ids := func(check func(context.Context, *facts.Document) (rule.Result, error), entry string) string {
		_, result := languageAnswer(t, openLanguageDoc(t, entry), check)
		out, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "Secret") {
			t.Fatalf("the result repeats the entry: %s", out)
		}
		return result.Findings[0].ID
	}
	for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){LanguageWellFormed, LanguageKnown} {
		first := ids(check, "/Lang (Secret patient name)")
		if second := ids(check, "/Lang (Secret_2)"); first == "" || first != second {
			t.Errorf("IDs %q and %q", first, second)
		}
	}
	// Only the first eight letters at most of a well-formed tag are reported.
	ids(LanguageKnown, "/Lang (zz-Secret)")
}

// The stored cases of both rules: the entry, what each answers and which code table
// lists the primary subtag.
func TestDocumentLanguageStoredCases(t *testing.T) {
	data, err := os.ReadFile("testdata/document_language_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		ID         string          `json:"id"`
		Lang       *string         `json:"lang"`
		WellFormed string          `json:"well_formed"`
		Known      string          `json:"known"`
		ListedIn   map[string]bool `json:"listed_in"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 62 {
		t.Fatalf("%d cases, want 62", len(cases))
	}
	tables := map[string][]string{"iso639_1": iso6391Codes, "iso639_2t": iso6392TCodes, "iso639_3": iso6393Codes}
	listed := 0
	for _, c := range cases {
		entry := ""
		if c.Lang != nil {
			// One byte for each character, as PDFDocEncoding stores these.
			var stored []byte
			for _, r := range *c.Lang {
				stored = append(stored, byte(r))
			}
			entry = fmt.Sprintf("/Lang <%X>", stored)
		}
		doc := openLanguageDoc(t, entry)
		for check, want := range map[*func(context.Context, *facts.Document) (rule.Result, error)]string{
			ptr(LanguageWellFormed): c.WellFormed, ptr(LanguageKnown): c.Known,
		} {
			result, err := (*check)(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			if string(result.Outcome) != want {
				t.Errorf("%s: %s = %s, want %s", c.ID, result.RuleID, result.Outcome, want)
			}
		}
		for table, want := range c.ListedIn {
			primary, _, _ := strings.Cut(strings.ToLower(*c.Lang), "-")
			if got := slices.Contains(tables[table], primary); got != want {
				t.Errorf("%s: %s lists %q = %t, want %t", c.ID, table, primary, got, want)
			}
			listed++
		}
	}
	if listed == 0 {
		t.Fatal("no table answer was checked")
	}
}

func ptr[T any](v T) *T { return &v }

// The generated code tables must not be edited by hand: a changed code changes the
// digest. A new digest needs the owner's approval of the language data.
func TestLanguageCodeTables(t *testing.T) {
	const pinned = "8036f92bd7c082162783498fbde6c0e1e3f5901697fcbc62cee13229a99e66d1"
	var canonical strings.Builder
	for _, set := range []struct {
		name  string
		codes []string
		size  int
	}{
		{"iso639_1", iso6391Codes, 183},
		{"iso639_2t", iso6392TCodes, 486},
		{"iso639_3", iso6393Codes, 7927},
	} {
		if len(set.codes) != set.size || !slices.IsSorted(set.codes) || len(slices.Compact(slices.Clone(set.codes))) != set.size {
			t.Errorf("%s: %d codes, want %d sorted and distinct", set.name, len(set.codes), set.size)
		}
		fmt.Fprintf(&canonical, "set %s %d\n", set.name, len(set.codes))
		for _, code := range set.codes {
			canonical.WriteString(code + "\n")
		}
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(canonical.String()))); got != pinned {
		t.Fatalf("digest %s, want %s", got, pinned)
	}
}

// TestLanguageWellFormedElementsAndMarkedContent verifies that ISO 14289-1 7.2 /
// ISO 32000-1 14.9.2.2 language-tag well-formedness is checked on structure
// elements and marked-content property lists (BDC direct/named, DP, Form
// XObjects), not only the document catalog.
func TestLanguageWellFormedElementsAndMarkedContent(t *testing.T) {
	buildDoc := func(catalogLang, elemLang, content, props, formContent string) *facts.Document {
		t.Helper()
		res := ""
		if props != "" {
			res += " /Properties << " + props + " >>"
		}
		if formContent != "" {
			res += " /XObject << /Fm 7 0 R >>"
		}
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R " + catalogLang + " >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 6 0 R /Resources << " + res + " >> >>",
			"<< /Type /StructTreeRoot /K [5 0 R] >>",
			"<< /Type /StructElem /S /P /P 4 0 R " + elemLang + " >>",
			pdftest.Stream("", content),
		}
		if formContent != "" {
			objs = append(objs, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << >>", formContent))
		}
		doc, err := facts.Open(t.Context(), pdftest.Serialize(objs))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	run := func(t *testing.T, doc *facts.Document) (string, rule.Result) {
		t.Helper()
		res, err := LanguageWellFormed(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Complete(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := res.Validate(); err != nil {
			t.Fatal(err)
		}
		got := string(res.Outcome)
		for _, f := range res.Findings {
			got += " " + f.Code
		}
		return got, res
	}

	for _, tc := range []struct {
		name        string
		catalogLang string
		elemLang    string
		content     string
		props       string
		formContent string
		want        string
		wantSource  string
		wantProblem string
	}{
		{"valid element Lang passes", "/Lang (en)", "/Lang (de-DE)", "", "", "", "pass", "", ""},
		{"empty element Lang allowed", "/Lang (en)", "/Lang ()", "", "", "", "pass", "", ""},
		{"empty UTF-16 element Lang allowed", "", "/Lang <FEFF>", "", "", "", "pass", "", ""},
		{"valid UTF-16 element Lang passes", "", "/Lang <FEFF00660072>", "", "", "", "pass", "", ""},
		{"malformed element underscore fails", "/Lang (en)", "/Lang (de_DE)", "", "", "", "fail language-not-a-tag", "structure-element", "underscore"},
		{"malformed element whitespace fails", "/Lang (en)", "/Lang (   )", "", "", "", "fail language-not-a-tag", "structure-element", "white-space"},
		{"malformed element primary digits fails", "", "/Lang (12-en)", "", "", "", "fail language-not-a-tag", "structure-element", "digit-in-primary-subtag"},
		{"malformed element long subtag fails", "", "/Lang (en-abcdefghi)", "", "", "", "fail language-not-a-tag", "structure-element", "subtag-too-long"},
		{"malformed element non-ASCII fails", "", "/Lang <FEFF00E9006E>", "", "", "", "fail language-not-a-tag", "structure-element", "non-ascii"},
		{"malformed element undecodable fails", "", "/Lang <FEFFD800>", "", "", "", "fail language-not-a-tag", "structure-element", "not-decodable"},
		{"element wrong-type Lang undecided", "/Lang (en)", "/Lang /en", "", "", "", "undecided lang-wrong-type", "structure-element", ""},
		{"element duplicate Lang undecided", "/Lang (en)", "/Lang (en) /Lang (fr)", "", "", "", "undecided lang-duplicate-key", "structure-element", ""},
		{"marked content BDC valid Lang passes", "", "", "/Span << /Lang (fr-CA) >> BDC EMC", "", "", "pass", "", ""},
		{"marked content BDC empty Lang allowed", "", "", "/Span << /Lang () >> BDC EMC", "", "", "pass", "", ""},
		{"marked content BDC 9-letter subtag fails", "/Lang (en)", "", "/Span << /Lang (abcdefghi) >> BDC EMC", "", "", "fail language-not-a-tag", "marked-content", "subtag-too-long"},
		{"marked content BDC non-Span tag malformed fails", "/Lang (en)", "", "/P << /Lang (en_US) >> BDC EMC", "", "", "fail language-not-a-tag", "marked-content", "underscore"},
		{"marked content BDC named property malformed fails", "/Lang (en)", "", "/Span /MC0 BDC EMC", "/MC0 << /Lang (en-) >>", "", "fail language-not-a-tag", "marked-content", "empty-subtag"},
		{"marked content DP malformed fails", "/Lang (en)", "", "/Span << /Lang (en_GB) >> DP", "", "", "fail language-not-a-tag", "marked-content", "underscore"},
		{"marked content inside Form XObject malformed fails", "/Lang (en)", "", "/Fm Do", "", "/Span << /Lang (en_US) >> BDC EMC", "fail language-not-a-tag", "marked-content", "underscore"},
		{"marked content wrong-type Lang undecided", "/Lang (en)", "", "/Span << /Lang 5 >> BDC EMC", "", "", "undecided lang-wrong-type", "marked-content", ""},
		{"marked content inline duplicate Lang undecided", "/Lang (en)", "", "/Span << /Lang (en) /Lang (fr) >> BDC EMC", "", "", "undecided page-content-invalid", "", ""},
		{"marked content named duplicate Lang undecided", "/Lang (en)", "", "/Span /MC0 BDC EMC", "/MC0 << /Lang (en) /Lang (fr) >>", "", "undecided lang-duplicate-key", "marked-content", ""},
		{"no Lang anywhere is not_applicable", "", "", "/P << >> BDC EMC", "", "", "not_applicable", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := buildDoc(tc.catalogLang, tc.elemLang, tc.content, tc.props, tc.formContent)
			got, res := run(t, doc)
			if got != tc.want {
				t.Fatalf("got %q (counts=%+v), want %q", got, res.Counts, tc.want)
			}
			if tc.wantSource != "" {
				f := res.Findings[0]
				if f.Facts["source"] != tc.wantSource {
					t.Errorf("source = %v, want %q", f.Facts["source"], tc.wantSource)
				}
				if tc.wantProblem != "" && f.Facts["problem"] != tc.wantProblem {
					t.Errorf("problem = %v, want %q", f.Facts["problem"], tc.wantProblem)
				}
			}
		})
	}

	// Private elements (both their own /Lang and their descendants' /Lang) are
	// ignored by conformance rules.
	privDoc, err := facts.Open(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /Private /P 4 0 R /Lang (bad_tag) /K [6 0 R] >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Lang (bad_lang) >>",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := run(t, privDoc); got != "not_applicable" {
		t.Errorf("Private own and descendant malformed Lang: got %q, want not_applicable", got)
	}
}

// An unresolvable property list on a DP operator must make only LangSyntax
// undecided and must NOT abort scanning subsequent text runs on the page.
func TestDPUnresolvablePropertyDoesNotAbortTextLanguage(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /MarkInfo << /Marked true >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 6 0 R /Resources << /Font << /F 7 0 R >> >> >>",
		"<< /Type /StructTreeRoot /K [5 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R >>",
		pdftest.Stream("", "/Foo /Missing DP BT /F 12 Tf (Hello) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}))
	if err != nil {
		t.Fatal(err)
	}
	langRes, err := LanguageWellFormed(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if langRes.Outcome != rule.OutcomeUndecided {
		t.Fatalf("document-language-well-formed = %s, want undecided", langRes.Outcome)
	}
	cl, err := doc.ContentLanguage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cl.TextRuns.Failed == 0 || len(cl.TextRuns.Failures) == 0 {
		t.Fatalf("expected text-runs-declare-their-language failure after /Foo /Missing DP, got %+v", cl.TextRuns)
	}
	if len(cl.TextRuns.Undecided) != 0 {
		t.Fatalf("expected no text-run undecided from /Foo /Missing DP, got %+v", cl.TextRuns.Undecided)
	}
}
