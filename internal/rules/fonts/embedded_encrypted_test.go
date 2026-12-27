package fonts

import (
	"slices"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// The page of an encrypted form has five fonts without a program. The content has to be
// decrypted to see that all five are used, and each is named on its own.
func TestEmbeddedEncryptedForm(t *testing.T) {
	want := []string{"5 0 R", "7 0 R", "9 0 R", "11 0 R", "13 0 R"}
	encrypted, err := pdftest.EncryptedForm(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"plain": pdftest.PlainForm(""), "encrypted": encrypted} {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if got := doc.PDF.EncryptRef != nil; got != (name == "encrypted") {
			t.Fatalf("%s: encrypted %v", name, got)
		}
		_, result := check(t, data)
		var objects []string
		for _, f := range result.Findings {
			if f.Code != facts.WhyNoProgram || f.Location.Page != 1 {
				t.Errorf("%s: %+v", name, f)
			}
			objects = append(objects, f.Location.Object)
		}
		if !slices.Equal(objects, want) || result.Outcome != rule.OutcomeFail || result.Counts != (rule.Counts{Failed: 5}) {
			t.Errorf("%s: got %s %s, %+v", name, result.Outcome, objects, result.Counts)
		}
	}
}
