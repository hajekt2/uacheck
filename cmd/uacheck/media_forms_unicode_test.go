package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// One file that breaks the rules for media clips, forms with tagged content, printer's marks and
// ToUnicode values, and its repair step by step.
func TestMediaFormsAndUnicodeValuesCLI(t *testing.T) {
	needsSafeInput(t)
	const secret = "Private clip"
	type parts struct{ clip, page, mark, cmap string }
	file := func(p parts) []byte {
		return pdftest.Annotated("/K 9 0 R /ParentTree << /Nums [0 [9 0 R] 1 [9 0 R]] >>",
			[]string{"/Contents 5 0 R /Annots [6 0 R 7 0 R] /Resources << /Font << /F 10 0 R >> /XObject << /X 8 0 R >> >>"},
			pdftest.Stream("", "BT /F 9 Tf (A) Tj ET "+p.page),
			"<< /Type /Annot /Subtype /Screen /Rect [1 1 9 9] /A << /S /Rendition /OP 0 /R << /Type /Rendition /S /MR /C << /S /MCD /N ("+secret+") /D << /F (a.mp4) >> "+p.clip+" >> >> >> >>",
			"<< /Type /Annot /Subtype /PrinterMark /Rect [1 1 9 9] /AP << /N 12 0 R >> >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /StructParents 0", "/P << /MCID 0 >> BDC 0 0 m 9 9 l S EMC"),
			"<< /Type /StructElem /S /P /P 3 0 R /K [<< /Type /MCR /Pg 4 0 R /Stm 8 0 R /MCID 0 >>] >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Sample /Encoding /WinAnsiEncoding /ToUnicode 11 0 R >>",
			pdftest.Stream("", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <41> "+p.cmap+" endbfchar endcmap"),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /StructParents 1", p.mark))
	}
	const line = "0 0 m 9 9 l S "
	bad := parts{page: "/X Do /X Do", mark: "/P << /MCID 0 >> BDC " + line + "EMC", cmap: "<FEFF>"}
	good := parts{clip: "/CT (video/mp4) /Alt [(en) (Fog signal)]", page: "/X Do", mark: "/Artifact BMC " + line + "EMC", cmap: "<0041>"}
	want := []struct {
		id, clause string
		conditions []string
		code       string
		on         rule.Place
		object     string
	}{
		{"media-clip-has-content-type", "7.18.6.2", []string{"28-014"}, "content-type-missing", rule.OnAnnotation, "6 0 R"},
		{"media-clip-has-alt-text", "7.18.6.2", []string{"28-015"}, "alt-text-missing", rule.OnAnnotation, "6 0 R"},
		{"no-reused-mcid-form-xobjects", "7.20", []string{"30-002"}, "tagged-form-reused", rule.OnPage, "8 0 R"},
		{"printermark-appearance-is-artifact", "7.18.8", []string{"28-018"}, "appearance-in-structure", rule.OnAnnotation, "7 0 R"},
		{"tounicode-no-invalid-values", "7.21.7", []string{"31-028", "31-029"}, "unicode-value-invalid", rule.OnFont, "10 0 R"},
	}
	dir := t.TempDir()
	path := writePDF(t, dir, "bad.pdf", file(bad))
	outcomes := func(path string) (map[string]rule.Outcome, string) {
		t.Helper()
		_, out, log := check("-format", "json", "-rules", path)
		if log != "" {
			t.Fatal(log)
		}
		got := map[string]rule.Outcome{}
		for _, r := range decodeReport(t, out).Rules {
			got[r.RuleID] = r.Outcome
		}
		return got, out
	}
	got, out := outcomes(path)
	found := map[string]rule.Finding{}
	for _, f := range decodeReport(t, out).Findings {
		found[f.RuleID] = f
	}
	for _, w := range want {
		f := found[w.id]
		if got[w.id] != rule.OutcomeFail || f.Code != w.code || f.Location.On != w.on || f.Location.Page != 1 {
			t.Errorf("%s: %s %+v", w.id, got[w.id], f)
			continue
		}
		for _, extra := range [][]string{{}, {"-no-text"}} {
			code, shown, log := show(append([]string{path, f.ID, "-format", "json"}, extra...)...)
			if full := decodeShown(t, shown); code != ExitFindings || log != "" || !full.Found || full.Finding.RuleID != w.id || full.Finding.Location.Object != w.object {
				t.Errorf("show %s: exit %d, %s\n%s", w.id, code, log, shown)
			}
			if strings.Contains(shown, secret) {
				t.Errorf("%s shows the name of the clip", w.id)
			}
		}
		var explained, log bytes.Buffer
		if code := run([]string{"explain", w.id}, &explained, &log); code != ExitOK || log.Len() > 0 || !strings.Contains(explained.String(), w.clause) {
			t.Errorf("explain %s: exit %d %s", w.id, code, log.String())
		}
		for _, condition := range w.conditions {
			if !strings.Contains(explained.String(), condition) {
				t.Errorf("explain %s has no %s", w.id, condition)
			}
		}
	}
	if _, plain, _ := check("-no-text", path); strings.Contains(out+plain, secret) {
		t.Error("the report has the name of the clip")
	}

	// Each repair settles its own rules and no other.
	repaired := map[string]bool{}
	for _, step := range []struct {
		repair func(*parts)
		ids    []string
	}{
		{func(p *parts) { p.clip = "/CT (video/mp4)" }, []string{"media-clip-has-content-type"}},
		{func(p *parts) { p.clip = good.clip }, []string{"media-clip-has-alt-text"}},
		{func(p *parts) { p.page = good.page }, []string{"no-reused-mcid-form-xobjects"}},
		{func(p *parts) { p.mark = good.mark }, []string{"printermark-appearance-is-artifact"}},
		{func(p *parts) { p.cmap = good.cmap }, []string{"tounicode-no-invalid-values"}},
	} {
		step.repair(&bad)
		for _, id := range step.ids {
			repaired[id] = true
		}
		got, _ := outcomes(writePDF(t, dir, fmt.Sprintf("repair-%d.pdf", len(repaired)), file(bad)))
		for _, w := range want {
			expected := rule.OutcomeFail
			if repaired[w.id] {
				expected = rule.OutcomePass
			}
			if got[w.id] != expected {
				t.Errorf("after %d repairs %s is %s, want %s", len(repaired), w.id, got[w.id], expected)
			}
		}
	}

	// A file that ends early, or has damaged objects, never passes by that and never crashes.
	whole := file(parts{page: "/X Do /X Do", mark: line, cmap: "<0000>"})
	for i := range 12 {
		damaged := bytes.Clone(whole[:len(whole)*(i+1)/13])
		code, out, _ := check("-format", "json", writePDF(t, dir, "cut.pdf", damaged))
		if code == ExitOK {
			t.Errorf("cut after %d bytes: exit 0\n%s", len(damaged), out)
		}
	}
	for object, id := range map[string]string{"8": "no-reused-mcid-form-xobjects", "11": "tounicode-no-invalid-values", "12": "printermark-appearance-is-artifact"} {
		data := bytes.Replace(whole, []byte("\n"+object+" 0 obj\n<<"), []byte("\n"+object+" 0 obj\n<< /Filter /Other"), 1)
		if bytes.Equal(data, whole) {
			t.Fatalf("no object %s", object)
		}
		if got, out := outcomes(writePDF(t, dir, "damaged.pdf", data)); got[id] == rule.OutcomePass || got[id] == rule.OutcomeError {
			t.Errorf("damaged object %s: %s %q\n%s", object, id, got[id], out)
		}
	}
}
