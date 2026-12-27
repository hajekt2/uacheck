package pdf

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestEffectiveInfoContainer(t *testing.T) {
	for _, tc := range []struct {
		name, body, trailer, raw, resolved string
		state                              SourceState
	}{
		{"absent", "null", "", "", "", StateMissing},
		{"dictionary", "<< >>", "4 0 R", "4 0 R", "dictionary", StatePresent},
		{"null object", "null", "4 0 R", "4 0 R", "null", StateNull},
		{"integer object", "42", "4 0 R", "4 0 R", "types.Integer", StateUnsupported},
		{"array object", "[]", "4 0 R", "4 0 R", "types.Array", StateUnsupported},
		{"stream object", pdftest.Stream("", "data"), "4 0 R", "4 0 R", "types.StreamDict", StateUnsupported},
		{"null trailer", "<< /Title (hidden) >>", "null", "null", "null", StateNull},
		{"integer trailer", "null", "42", "42", "scalar", StateUnsupported},
		{"direct dictionary discarded", "null", "<< /Title null >>", "<< /Title null >>", "dictionary", StateUnsupported},
		{"stale reference", "<< >>", "4 1 R", "4 1 R", "", StateUnsupported},
		{"missing reference", "null", "99 0 R", "99 0 R", "", StateUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := pdftest.TitleV2(&tc.body, nil)
			replacement := ""
			if tc.trailer != "" {
				replacement = "/Info " + tc.trailer
			}
			data = bytes.Replace(data, []byte("/Info 4 0 R"), []byte(replacement), 1)
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				got, err := doc.EffectiveInfoContainer(t.Context())
				if err != nil || got.State != tc.state || string(got.Raw) != tc.raw || got.ResolvedType != tc.resolved {
					t.Fatalf("container %+v %v, want %s/%s/%s", got, err, tc.state, tc.raw, tc.resolved)
				}
				if len(got.Raw) != 0 {
					got.Raw[0] = '!'
				}
				// A bad container must not appear as a missing Title to callers.
				value, err := doc.EffectiveInfoString(t.Context(), "Title")
				if err != nil {
					t.Fatal(err)
				}
				if tc.state != StatePresent && value.State != tc.state {
					t.Fatalf("container collapsed into %+v", value)
				}
			}
		})
	}
}

func TestEffectiveInfoNullDoesNotInheritOldDictionary(t *testing.T) {
	body := "<< /Title (Old title) >>"
	base := pdftest.TitleV2(&body, nil)
	updated := pdftest.TitleV2Update(base, 4, body)
	start := bytes.LastIndex(updated, []byte("trailer"))
	updated = append(updated[:start], []byte(strings.Replace(string(updated[start:]), "/Info 4 0 R", "/Info null", 1))...)
	doc, err := Read(t.Context(), updated)
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.EffectiveInfoContainer(t.Context())
	if err != nil || got.State != StateNull || string(got.Raw) != "null" {
		t.Fatalf("null became inherited Info: %+v %v", got, err)
	}
	value, err := doc.EffectiveInfoString(t.Context(), "Title")
	if err != nil || value.State != StateNull || value.Bytes != nil {
		t.Fatalf("null returned old title: %+v %v", value, err)
	}
}

func TestEffectiveInfoDirectPDF20RemainsUnsupported(t *testing.T) {
	body := "null"
	data := pdftest.TitleV2(&body, nil)
	data = bytes.Replace(data, []byte("%PDF-1.7"), []byte("%PDF-2.0"), 1)
	data = bytes.Replace(data, []byte("/Info 4 0 R"), []byte("/Info << /Title (Direct title) >>"), 1)
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.EffectiveInfoContainer(t.Context())
	if err != nil || got.State != StateUnsupported || got.ResolvedType != "dictionary" || string(got.Raw) != "<< /Title (Direct title) >>" {
		t.Fatalf("synthetic reference became a physical Info source: %+v %v", got, err)
	}
}
