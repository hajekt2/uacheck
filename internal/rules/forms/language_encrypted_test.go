package forms

import (
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// An encrypted form that is only painted has no field to judge. That is an answer, not a
// file that could not be read: with a field, the same file gives a result for its text.
func TestFormFieldTextDeclaresLanguageEncryptedForm(t *testing.T) {
	const field = "<< /Subtype /Widget /Rect [80 140 180 160] /FT /Tx /DA (/F0 10 Tf) /T (berth) /TU (Number of the berth) >>"
	for _, tt := range []struct {
		name, catalog string
		objects       []string
		outcome       rule.Outcome
		counts        rule.Counts
	}{
		{"no form", "", nil, rule.OutcomeNotApplicable, rule.Counts{}},
		{"form without fields", "/AcroForm << /Fields [] >>", nil, rule.OutcomeNotApplicable, rule.Counts{}},
		{"field without language", "/AcroForm << /Fields [15 0 R] >>", []string{field}, rule.OutcomeFail, rule.Counts{Failed: 1}},
		{"field with language", "/Lang (en) /AcroForm << /Fields [15 0 R] >>", []string{field}, rule.OutcomePass, rule.Counts{Passed: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := pdftest.EncryptedForm(t.Context(), tt.catalog, tt.objects...)
			if err != nil {
				t.Fatal(err)
			}
			res := runFormLang(t, data)
			if res.Outcome != tt.outcome || res.Counts != tt.counts || len(res.Findings) != tt.counts.Failed {
				t.Fatalf("got %+v, want %s %+v", res, tt.outcome, tt.counts)
			}
		})
	}
}
