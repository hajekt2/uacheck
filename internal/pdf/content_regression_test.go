package pdf

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestContentCrossedMarkedText(t *testing.T) {
	for _, input := range []string{"/Artifact BMC BT EMC ET", "BT /Artifact BMC ET EMC"} {
		f := readContent(t, contentObjects(input))
		t.Logf("%q parsed=%v diagnostics=%v", input, f.Parsed, f.Diagnostics)
		if f.Parsed {
			t.Errorf("crossed marked/text pairs accepted")
		}
	}
}
func TestContentLiteralEOL(t *testing.T) {
	f := readContent(t, contentObjects("/Span << /ActualText (a\rb\r\nc) >> BDC EMC"))
	got := f.Contexts[0].Marked[0].Properties.Value.Entries[0].Value.Bytes
	t.Logf("ActualText=%q", got)
	if !bytes.Equal(got, []byte("a\nb\nc")) {
		t.Errorf("literal EOL was not normalized")
	}
}
func TestContentRepeatedPageStream(t *testing.T) {
	o := contentObjects("/P /P0 BDC EMC ")
	o[2] = strings.ReplaceAll(o[2], "/Contents 4 0 R", "/Contents [4 0 R 4 0 R]")
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	f := readContent(t, o)
	t.Logf("complete=%v marked=%d diagnostics=%v", f.Complete, len(f.Contexts[0].Marked), f.Diagnostics)
	if !contentDiagnostic(f, "duplicate_mcid") {
		t.Errorf("duplicate MCID in a repeated page segment missed")
	}
}
func TestContentGrandparentPg(t *testing.T) {
	o := contentObjects("/P /P0 BDC EMC")
	o[5] = "<< /Type /StructElem /S /Document /P 5 0 R /Pg 3 0 R /K 9 0 R >>"
	o = append(o, "<< /Type /StructElem /S /P /P 6 0 R /K 0 >>")
	o[6] = "<< /Nums [0 [9 0 R]] >>"
	f := readContent(t, o)
	t.Logf("complete=%v links=%+v diagnostics=%v", f.Complete, f.Links, f.Diagnostics)
	if len(f.Links[0].StructurePaths) > 0 {
		t.Errorf("integer K inherited Pg beyond its containing structure element")
	}
}
func TestContentFormPgMismatch(t *testing.T) {
	o := contentObjects("/Fm Do")
	o[1] = strings.ReplaceAll(o[1], "/Count 1 /Kids [3 0 R]", "/Count 2 /Kids [3 0 R 9 0 R]")
	o[5] = "<< /Type /StructElem /S /P /P 5 0 R /K << /Type /MCR /Pg 9 0 R /Stm 8 0 R /MCID 0 >> >>"
	o[6] = "<< /Nums [1 [6 0 R]] >>"
	o = append(o, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>")
	f := readContent(t, o)
	t.Logf("complete=%v links=%+v diagnostics=%v", f.Complete, f.Links, f.Diagnostics)
	for _, l := range f.Links {
		if l.Context != nil && *l.Context == 1 && len(l.StructurePaths) > 0 && l.Conclusive {
			t.Errorf("MCR page 9 joined conclusively to a Form invocation on page 3")
		}
	}
}

func TestContentArrayTokenBoundary(t *testing.T) {
	o := contentObjects("q")
	o[2] = strings.ReplaceAll(o[2], "/Contents 4 0 R", "/Contents [4 0 R 9 0 R]")
	o = append(o, pdftest.Stream("", "Q /P /P0 BDC EMC"))
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	f := readContent(t, o)
	t.Logf("parsed=%v diagnostics=%v", f.Parsed, f.Diagnostics)
	if !f.Parsed {
		t.Errorf("adjacent complete tokens in separate Contents streams were merged")
	}
}

func TestContentNestedFormLegacyResources(t *testing.T) {
	o := contentObjects("/Fm Do")
	o[5] = "<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K << /Type /MCR /Stm 9 0 R /MCID 0 >> >>"
	o[6] = "<< /Nums [2 [6 0 R]] >>"
	o[7] = pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Properties << /P0 << /MCID 1 >> >> /XObject << /Inner 9 0 R >> >>", "/Inner Do")
	o = append(o, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /StructParents 2", "/P /P0 BDC EMC"))
	f := readContent(t, o)
	actual := f.Contexts[2].Marked[0].MCID
	t.Logf("nested form MCID=%v complete=%v diagnostics=%v", *actual, f.Complete, f.Diagnostics)
	if *actual != 0 {
		t.Errorf("Form lacking Resources used the caller Form instead of the page resource dictionary")
	}
}
