package facts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func languagePDF(entries string, extra ...string) []byte {
	return pdftest.Serialize(append([]string{"<< /Type /Catalog /Pages 2 0 R " + entries + " >>", "<< /Type /Pages /Kids [] /Count 0 >>"}, extra...))
}

func openLanguage(t *testing.T, data []byte) *CatalogLanguage {
	t.Helper()
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.CatalogLanguage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCatalogLanguageStates(t *testing.T) {
	// A tag of 65,536 bytes, the most that is read, and one byte more.
	atLimit := "en" + strings.Repeat("-a", 32767)
	overLimit := atLimit + "b"
	if len(atLimit) != 65536 || len(overLimit) != 65537 {
		t.Fatalf("lengths %d and %d", len(atLimit), len(overLimit))
	}
	tests := []struct {
		name, entry string
		extra       []string
		want        CatalogLanguage
	}{
		{name: "absent", want: CatalogLanguage{State: TagAbsent}},
		{name: "null", entry: "/Lang null", want: CatalogLanguage{State: TagAbsent}},
		{name: "undefined", entry: "/Lang 9 0 R", want: CatalogLanguage{State: TagAbsent}},
		{name: "indirect null", entry: "/Lang 3 0 R", extra: []string{"null"}, want: CatalogLanguage{State: TagAbsent}},
		{name: "empty", entry: "/Lang ()", want: CatalogLanguage{State: TagEmpty, blank: true}},
		{name: "empty UTF-16", entry: "/Lang <FEFF>", want: CatalogLanguage{State: TagEmpty, blank: true}},
		{name: "indirect", entry: "/Lang 3 0 R", extra: []string{"(nb-NO)"}, want: CatalogLanguage{State: TagWellFormed, Primary: "nb", HasSubtags: true}},
		{name: "reference chain", entry: "/Lang 3 0 R", extra: []string{"4 0 R", "(nb)"}, want: CatalogLanguage{State: TagWellFormed, Primary: "nb"}},
		{name: "case", entry: "/Lang (EN-gb)", want: CatalogLanguage{State: TagWellFormed, Primary: "en", HasSubtags: true}},
		{name: "script and region", entry: "/Lang (zh-Hans-CN)", want: CatalogLanguage{State: TagWellFormed, Primary: "zh", HasSubtags: true}},
		{name: "registered form", entry: "/Lang (i-klingon)", want: CatalogLanguage{State: TagWellFormed, Primary: "i", HasSubtags: true}},
		{name: "bare i", entry: "/Lang (i)", want: CatalogLanguage{State: TagWellFormed, Primary: "i"}},
		{name: "bare x", entry: "/Lang (x)", want: CatalogLanguage{State: TagWellFormed, Primary: "x"}},
		{name: "private use", entry: "/Lang (x-custom)", want: CatalogLanguage{State: TagWellFormed, Primary: "x", HasSubtags: true}},
		{name: "UTF-16", entry: "/Lang <FEFF0065006E002D00470042>", want: CatalogLanguage{State: TagWellFormed, Primary: "en", HasSubtags: true}},
		{name: "blank", entry: "/Lang (   )", want: CatalogLanguage{State: TagMalformed, Problem: TagWhiteSpace, Bytes: 3, blank: true}},
		{name: "final line feed", entry: `/Lang (en\n)`, want: CatalogLanguage{State: TagMalformed, Problem: TagWhiteSpace, Bytes: 3}},
		{name: "underscore", entry: "/Lang (en_US)", want: CatalogLanguage{State: TagMalformed, Problem: TagUnderscore, Bytes: 5}},
		{name: "digits", entry: "/Lang (123)", want: CatalogLanguage{State: TagMalformed, Problem: TagPrimaryDigits, Bytes: 3}},
		{name: "trailing hyphen", entry: "/Lang (en-)", want: CatalogLanguage{State: TagMalformed, Problem: TagEmptySubtag, Bytes: 3}},
		{name: "leading hyphen", entry: "/Lang (-en)", want: CatalogLanguage{State: TagMalformed, Problem: TagEmptySubtag, Bytes: 3}},
		{name: "double hyphen", entry: "/Lang (en--GB)", want: CatalogLanguage{State: TagMalformed, Problem: TagEmptySubtag, Bytes: 6}},
		{name: "nine", entry: "/Lang (abcdefghi)", want: CatalogLanguage{State: TagMalformed, Problem: TagLongSubtag, Bytes: 9}},
		{name: "non-ASCII", entry: `/Lang (\351n)`, want: CatalogLanguage{State: TagMalformed, Problem: TagNotASCII, Bytes: 2}},
		{name: "UTF-8 mark", entry: "/Lang <EFBBBF656E>", want: CatalogLanguage{State: TagMalformed, Problem: TagNotASCII, Bytes: 5}},
		{name: "NUL", entry: "/Lang <656E00>", want: CatalogLanguage{State: TagMalformed, Problem: TagBadCharacter, Bytes: 3}},
		{name: "odd UTF-16", entry: "/Lang <FEFF006500>", want: CatalogLanguage{State: TagMalformed, Problem: TagNotDecodable, Bytes: 5}},
		{name: "lone surrogate", entry: "/Lang <FEFFD800>", want: CatalogLanguage{State: TagMalformed, Problem: TagNotDecodable, Bytes: 4}},
		{name: "unmatched escape", entry: "/Lang <FEFF0065006E001B0021>", want: CatalogLanguage{State: TagMalformed, Problem: TagNotDecodable, Bytes: 10}},
		{name: "language escape", entry: "/Lang <FEFF001B656E001B0065006E>", want: CatalogLanguage{Why: WhyOutlineLangEscape}},
		{name: "at the limit", entry: "/Lang (" + atLimit + ")", want: CatalogLanguage{State: TagWellFormed, Primary: "en", HasSubtags: true}},
		{name: "malformed at the limit", entry: "/Lang (_" + atLimit[1:] + ")", want: CatalogLanguage{State: TagMalformed, Problem: TagUnderscore, Bytes: 65536}},
		{name: "over the limit", entry: "/Lang (" + overLimit + ")", want: CatalogLanguage{Why: WhyOutlineLangLimit}},
		{name: "vertical tab", entry: "/Lang <656E0B>", want: CatalogLanguage{State: TagMalformed, Problem: TagWhiteSpace, Bytes: 3}},
		{name: "form feed", entry: "/Lang <656E0C>", want: CatalogLanguage{State: TagMalformed, Problem: TagWhiteSpace, Bytes: 3}},
		{name: "UTF-16 non-ASCII below U+0100", entry: "/Lang <FEFF00E9006E>", want: CatalogLanguage{State: TagMalformed, Problem: TagNotASCII, Bytes: 6}},
		{name: "name", entry: "/Lang /en", want: CatalogLanguage{Why: WhyWrongType, ValueKind: "name"}},
		{name: "integer", entry: "/Lang 5", want: CatalogLanguage{Why: WhyWrongType, ValueKind: "integer"}},
		{name: "dictionary", entry: "/Lang << >>", want: CatalogLanguage{Why: WhyWrongType, ValueKind: "dictionary"}},
		{name: "duplicate", entry: "/Lang (en) /Lang (en_US)", want: CatalogLanguage{Why: WhyDuplicateKey}},
		{name: "reference loop", entry: "/Lang 3 0 R", extra: []string{"3 0 R"}, want: CatalogLanguage{Why: WhyUnreadable}},
		{name: "another key twice", entry: "/Lang (en) /A 1 /A 2", want: CatalogLanguage{State: TagWellFormed, Primary: "en"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := *openLanguage(t, languagePDF(tt.entry, tt.extra...))
			got.catalogRef = nil
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCatalogLanguageNilDocument(t *testing.T) {
	var doc *Document
	got, err := doc.CatalogLanguage(t.Context())
	if err != nil || got == nil || !got.CatalogUnknown || got.Why != WhyMissing || got.State != TagUnknown {
		t.Fatalf("got %+v, %v", got, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.CatalogLanguage(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}

// A reference to a lost object in a damaged file is not proof that there is no entry.
func TestCatalogLanguageUnresolved(t *testing.T) {
	damaged := bytes.Replace(languagePDF("/Lang 99 0 R"), []byte("%PDF-1.7\n"), []byte("%PDF-1.7\n%pad\n"), 1)
	got := openLanguage(t, damaged)
	if got.State != TagUnknown || got.Why != WhyMissing || got.CatalogUnknown {
		t.Fatalf("got %+v", got)
	}
}

// withTrailer replaces the entries that the trailer of the file has besides Size.
func withTrailer(data []byte, entries string) []byte {
	return bytes.Replace(data, []byte("/Root 1 0 R >>\nstartxref"), []byte(entries+" >>\nstartxref"), 1)
}

// updated appends a revision with a clean trailer.
func updated(data []byte) []byte {
	previous := bytes.LastIndex(data, []byte("\nxref\n")) + 1
	return fmt.Appendf(data, "xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 5 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", previous, len(data))
}

// A reader may take either value of a repeated Root or cross-reference key, so
// that it is not known which catalog is in force.
func TestCatalogLanguageRepeatedTrailerKey(t *testing.T) {
	two := languagePDF("/Lang (bad_x)", "<< /Type /Catalog /Pages 2 0 R /Lang (en) >>", "null")
	unknown := CatalogLanguage{CatalogUnknown: true, Why: WhyDuplicateKey}
	english := CatalogLanguage{State: TagWellFormed, Primary: "en"}
	tests := []struct {
		name string
		data []byte
		want CatalogLanguage
	}{
		{"Root, bad first", withTrailer(two, "/Root 1 0 R /Root 3 0 R"), unknown},
		{"Root, good first", withTrailer(two, "/Root 3 0 R /Root 1 0 R"), unknown},
		{"Root in an older revision", updated(withTrailer(two, "/Root 1 0 R /Root 3 0 R")), unknown},
		{"Size", withTrailer(two, "/Root 3 0 R /Size 5"), unknown},
		// These say nothing about which catalog or which object is meant.
		{"ID", withTrailer(two, "/Root 3 0 R /ID [(a)(b)] /ID [(c)(d)]"), english},
		{"Info", withTrailer(two, "/Root 3 0 R /Info 4 0 R /Info 4 0 R"), english},
		{"Info of another type", withTrailer(two, "/Root 3 0 R /Info [1]"), english},
		{"one Root after an update", updated(withTrailer(two, "/Root 3 0 R")), CatalogLanguage{State: TagMalformed, Problem: TagUnderscore, Bytes: 5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := *openLanguage(t, tt.data)
			got.catalogRef = nil
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCatalogLanguageCatalogUnknown(t *testing.T) {
	doc, err := Open(t.Context(), languagePDF("/Lang (en)"))
	if err != nil {
		t.Fatal(err)
	}
	doc.PDF.CatalogRef = nil
	got, err := doc.CatalogLanguage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	location, _, err := got.Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !got.CatalogUnknown || got.State != TagUnknown || got.Why != WhyMissing || location.On != rule.OnDocument || location.Object != "" {
		t.Fatalf("got %+v at %+v", got, location)
	}
}

func TestCatalogLanguageNamesTheCatalog(t *testing.T) {
	got := openLanguage(t, languagePDF("/Lang 3 0 R", "(en_US)"))
	location, identity, err := got.Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if location.On != rule.OnDocument || location.Object != "1 0 R" || location.Page != 0 || identity.Type != "catalog-lang" {
		t.Fatalf("location %+v, identity %+v", location, identity)
	}
}

func TestCatalogLanguageDoesNotRetainText(t *testing.T) {
	const private = "Jane Doe, patient 12345"
	got := openLanguage(t, languagePDF("/Lang ("+private+")"))
	if text := fmt.Sprintf("%+v", *got); strings.Contains(text, "Jane") || strings.Contains(text, "12345") {
		t.Fatalf("the fact keeps the text: %s", text)
	}
}

func TestCatalogLanguageCancellationAndRetry(t *testing.T) {
	for name, entry := range map[string]string{"direct": "/Lang (en)", "undefined": "/Lang 9 0 R"} {
		t.Run(name, func(t *testing.T) {
			data := languagePDF(entry)
			stops := 0
			for after := 0; ; after++ {
				doc, err := Open(t.Context(), data)
				if err != nil {
					t.Fatal(err)
				}
				_, err = doc.CatalogLanguage(&stopAfter{Context: t.Context(), left: after})
				if err != nil {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("after %d: %v", after, err)
					}
					if doc.catalogLanguage != nil {
						t.Fatalf("after %d: a stopped call cached an answer", after)
					}
					stops++
				}
				got, retry := doc.CatalogLanguage(t.Context())
				if retry != nil || got.State == TagUnknown {
					t.Fatalf("after %d: retry = %+v, %v", after, got, retry)
				}
				canceled, cancel := context.WithCancel(t.Context())
				cancel()
				if _, err := doc.CatalogLanguage(canceled); !errors.Is(err, context.Canceled) {
					t.Fatalf("cached canceled call: %v", err)
				}
				if err == nil {
					break
				}
			}
			if stops == 0 {
				t.Fatal("no call was stopped")
			}
		})
	}
}

func TestCatalogLanguageEncrypted(t *testing.T) {
	plain := languagePDF("/Lang (en-US)")
	for name, encrypt := range map[string]func([]byte) ([]byte, error){
		"RC4": func(d []byte) ([]byte, error) { return pdftest.EncryptWithRC4Passwords(t.Context(), d, "", "owner") },
		"AES": func(d []byte) ([]byte, error) { return pdftest.EncryptWithAESPasswords(t.Context(), d, "", "owner") },
	} {
		t.Run(name, func(t *testing.T) {
			data, err := encrypt(plain)
			if err != nil {
				t.Fatal(err)
			}
			if got := openLanguage(t, data); got.State != TagWellFormed || got.Primary != "en" || !got.HasSubtags {
				t.Fatalf("got %+v", got)
			}
		})
	}
}
