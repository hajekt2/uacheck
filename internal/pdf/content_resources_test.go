package pdf

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestContentLegacyFormPageResourceCategories(t *testing.T) {
	for _, tc := range []struct{ name, inner string }{
		{"Properties", "/P /P0 BDC EMC"},
		{"XObject", "/Leaf Do"},
		{"ColorSpace", "BI /W 1 /H 1 /BPC 8 /CS /C0 ID x EI /P /P0 BDC EMC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := contentObjects("/Fm Do")
			o[1] = strings.Replace(o[1], "/XObject << /Fm 8 0 R >>", "/ColorSpace << /C0 /DeviceGray >> /XObject << /Fm 8 0 R /Leaf 10 0 R >>", 1)
			o[7] = pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Properties << /P0 << /MCID 1 >> >> /ColorSpace << /C0 /DeviceRGB >> /XObject << /Inner 9 0 R /Leaf 11 0 R >> >>", "/Inner Do")
			o = append(o,
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", tc.inner),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", "/P /P0 BDC EMC"),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", "/P << /MCID 1 >> BDC EMC"))
			f := readContent(t, o)
			if !f.Parsed {
				t.Fatal(f.Diagnostics)
			}
			last := f.Contexts[len(f.Contexts)-1]
			if len(last.Marked) != 1 || last.Marked[0].MCID == nil || *last.Marked[0].MCID != 0 {
				t.Fatal("nested Form used caller resources", last)
			}
			if tc.name == "XObject" && last.Form.Object != 10 || tc.name == "ColorSpace" && last.InlineImages != 1 {
				t.Fatal("wrong page resource selected", last)
			}
		})
	}
}

func TestContentExplicitFormResourcesDoNotFallBack(t *testing.T) {
	for _, resources := range []string{"<< >>", "12"} {
		o := contentObjects("/Fm Do")
		o[7] = pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources "+resources, "/P /P0 BDC EMC")
		f := readContent(t, o)
		if f.Parsed || !contentDiagnostic(f, "marked_properties_invalid") {
			t.Fatal("explicit Form resources fell back to the page", resources, f.Diagnostics)
		}
	}
}

func TestContentNullResourcesUseAbsentEntryRules(t *testing.T) {
	o := contentObjects("/Fm Do")
	o[2] = strings.Replace(o[2], "/Contents", "/Resources null /Contents", 1)
	o[7] = pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources null", "/P /P0 BDC EMC")
	f := readContent(t, o)
	if !f.Parsed || len(f.Contexts) != 2 || len(f.Contexts[1].Marked) != 1 || *f.Contexts[1].Marked[0].MCID != 0 {
		t.Fatal("null Resources did not use page inheritance", f.Diagnostics, f.Contexts)
	}
}
