package engine

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// fieldFile is a page that looks like a form, with a text in each of five fonts without
// a program. Whether it has form fields depends on the catalog and on object 6, the
// form, and object 7, a field.
func fieldFile(catalog, form, field string) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /A 8 0 R /B 9 0 R /C 10 0 R /D 11 0 R /E 12 0 R >> >> >>",
		pdftest.Stream("", "BT 10 180 Td /A 9 Tf (one) Tj /B 9 Tf (two) Tj /C 9 Tf (three) Tj /D 9 Tf (four) Tj /E 9 Tf (five) Tj ET 10 10 80 12 re S"),
		"<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [1 /fi] >>",
		form,
		field,
	}
	for i := range 5 {
		objects = append(objects, fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /Sample%d /Encoding 5 0 R /FirstChar 97 /LastChar 98 /Widths [500 500] /FontDescriptor << /Type /FontDescriptor /FontName /Sample%d /Flags 32 /FontBBox [0 0 500 700] /ItalicAngle 0 /Ascent 700 /Descent 0 /StemV 80 /CapHeight 700 >> >>", i, i))
	}
	return pdftest.Serialize(objects)
}

const notEncrypted = "not encrypted"

// protections gives the ways to store the same file. None needs a password.
var protections = map[string]func(*testing.T, []byte) []byte{
	notEncrypted:   func(_ *testing.T, data []byte) []byte { return data },
	"RC4 40 bits":  encryptedWith(2, true),
	"RC4 128 bits": encryptedWith(3, true),
	"AES 128 bits": encryptedWith(4, false),
}

func encryptedWith(revision int, rc4 bool) func(*testing.T, []byte) []byte {
	return func(t *testing.T, data []byte) []byte {
		t.Helper()
		out, err := pdftest.EncryptPermissions(t.Context(), data, revision, rc4, 0xfffffffc)
		if err != nil {
			t.Fatal(err)
		}
		if doc, err := facts.Open(t.Context(), out); err != nil || doc.PDF.EncryptRef == nil || bytes.Contains(out, []byte("(three)")) {
			t.Fatalf("the file is not encrypted: %v", err)
		}
		return out
	}
}

// A file without form fields has no description that needs a language (ISO 14289-1, 7.2),
// also when its page looks like a form and the file is encrypted. A form that cannot be
// read is not an empty one.
func TestFileWithoutFormFields(t *testing.T) {
	const (
		none = "null"
		form = "/AcroForm 6 0 R"
	)
	idle := rule.Result{Outcome: rule.OutcomeNotApplicable}
	undecided := rule.Result{Outcome: rule.OutcomeUndecided}
	pass := rule.Result{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}}
	fail := rule.Result{Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: 1}}
	const listed = "<< /Fields [7 0 R] >>"
	field := func(description string) string {
		return "<< /FT /Tx /T (name) /DA (/A 9 Tf) /TU " + description + " >>"
	}
	for _, tt := range []struct {
		name, catalog, form, field string
		want                       rule.Result
	}{
		{"no form", "", none, none, idle},
		{"null form", "/AcroForm null", none, none, idle},
		{"form that is a missing object", "/AcroForm 99 0 R", none, none, idle},
		{"form without a list", form, "<< /NeedAppearances false >>", none, idle},
		{"form with an empty list", form, "<< /Fields [] >>", none, idle},
		{"field that is in no list", form, "<< /Fields [] >>", field("(text)"), idle},

		{"field with a description", form, listed, field("(text)"), fail},
		{"field with a description and a language", "/Lang (en) " + form, listed, field("(text)"), pass},
		{"field with a blank description", form, listed, field("( )"), idle},

		{"form that is a number", "/AcroForm 5", none, none, undecided},
		{"list that is a number", form, "<< /Fields 5 >>", none, undecided},
		{"list without objects", form, "<< /Fields [(name)] >>", none, undecided},
	} {
		for protection, protect := range protections {
			// The library that encrypts drops a form that lists no field and does not
			// accept a damaged one. Empty forms are encrypted in the next test.
			if protection != notEncrypted && tt.catalog != "" && tt.form != listed {
				continue
			}
			t.Run(tt.name+", "+protection, func(t *testing.T) {
				got := outcomeOf(t, protect(t, fieldFile(tt.catalog, tt.form, tt.field)), "form-field-text-declares-language")
				if got.Outcome != tt.want.Outcome || got.Counts != tt.want.Counts {
					t.Errorf("got %s %+v, want %s %+v", got.Outcome, got.Counts, tt.want.Outcome, tt.want.Counts)
				}
			})
		}
	}
}

// Names and references are not encrypted, so a form can be emptied afterwards without
// moving anything. With its field, the same file fails, so the form is read.
func TestEncryptedFileWithAnEmptyForm(t *testing.T) {
	data := fieldFile("/AcroForm 6 0 R", "<< /Fields [7 0 R] >>", "<< /FT /Tx /T (name) /DA (/A 9 Tf) /TU (text) >>")
	for protection, protect := range protections {
		for name, edit := range map[string][2]string{
			"empty list": {"[7 0 R]", "[     ]"},
			"no list":    {"/Fields", "/Fieldz"},
		} {
			t.Run(name+", "+protection, func(t *testing.T) {
				full := protect(t, data)
				if got := outcomeOf(t, full, "form-field-text-declares-language"); got.Outcome != rule.OutcomeFail {
					t.Fatalf("with its field the form gives %s", got.Outcome)
				}
				if n := bytes.Count(full, []byte(edit[0])); n != 1 {
					t.Fatalf("%q is there %d times", edit[0], n)
				}
				empty := bytes.Replace(full, []byte(edit[0]), []byte(edit[1]), 1)
				doc, err := facts.Open(t.Context(), empty)
				if err != nil {
					t.Fatal(err)
				}
				catalog, err := doc.PDF.SyntaxObject(t.Context(), *doc.PDF.CatalogRef)
				if err != nil || catalog.Dict["AcroForm"].Kind != "reference" || (doc.PDF.EncryptRef != nil) != (protection != notEncrypted) {
					t.Fatalf("the file has no form or the wrong protection: %v", err)
				}
				got := outcomeOf(t, empty, "form-field-text-declares-language")
				if got.Outcome != rule.OutcomeNotApplicable || got.Counts != (rule.Counts{}) {
					t.Errorf("got %s %+v, want not applicable", got.Outcome, got.Counts)
				}
			})
		}
	}
}

// The text of a page that looks like a form is judged like any other. Each font without a
// program is a failure of its own, in the order in which the page shows them, and
// encryption adds only the answers about itself.
func TestPageWithoutFormFieldsKeepsItsAnswers(t *testing.T) {
	want := runOn(t, fieldFile("", "null", "null"))
	for id, w := range map[string]rule.Result{
		"fonts-embedded":                    {Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: 5}},
		"text-runs-declare-their-language":  {Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: 5}},
		"form-field-text-declares-language": {Outcome: rule.OutcomeNotApplicable},
		"form-not-dynamic-xfa":              {Outcome: rule.OutcomeNotApplicable},
		"encryption-allows-accessibility":   {Outcome: rule.OutcomeNotApplicable},
		"encryption-permissions-present":    {Outcome: rule.OutcomeNotApplicable},
	} {
		if g := want[id]; g.Outcome != w.Outcome || g.Counts != w.Counts {
			t.Errorf("%s is %s %+v, want %s %+v", id, g.Outcome, g.Counts, w.Outcome, w.Counts)
		}
	}
	for protection, protect := range protections {
		t.Run(protection, func(t *testing.T) {
			got := runOn(t, protect(t, fieldFile("", "null", "null")))
			var objects []string
			for _, f := range got["fonts-embedded"].Findings {
				if f.Code != facts.WhyNoProgram || f.Location.Page != 1 {
					t.Errorf("%+v", f)
				}
				objects = append(objects, f.Location.Object)
			}
			if want := []string{"8 0 R", "9 0 R", "10 0 R", "11 0 R", "12 0 R"}; !slices.Equal(objects, want) {
				t.Errorf("fonts without a program are %q, want %q", objects, want)
			}
			if len(got) != len(want) {
				t.Errorf("%d results, want %d", len(got), len(want))
			}
			for id, w := range want {
				if protection != notEncrypted && (id == "encryption-allows-accessibility" || id == "encryption-permissions-present") {
					w = rule.Result{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}}
				}
				if g := got[id]; g.Outcome != w.Outcome || g.Counts != w.Counts {
					t.Errorf("%s is %s %+v, want %s %+v", id, g.Outcome, g.Counts, w.Outcome, w.Counts)
				}
			}
		})
	}
}
