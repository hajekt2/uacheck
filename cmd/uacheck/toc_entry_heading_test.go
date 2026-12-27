package main

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// tocDocument is a file with a table of contents on its first page and a heading on each
// page, which passes every conformance rule. Its one entry says "Quiet wording" in
// ActualText, as the heading on the second page does. The first page is object 5, the
// second 6. The link has the given entries.
func tocDocument(link string) []byte {
	glyph := pdftest.Stream("", "500 0 d0 0 0 400 700 re f")
	unicode := pdftest.Stream("", "/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def /CMapName /Adobe-Identity-UCS def /CMapType 2 def 1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfchar <31> <0031> endbfchar endcmap CMapName currentdict /CMap defineresource pop end end")
	text := func(tag string, mcid, y int, ones string) string {
		return fmt.Sprintf("/%s << /MCID %d >> BDC BT /F 12 Tf 20 %d Td (%s) Tj ET EMC\n", tag, mcid, y, ones)
	}
	page := func(content, key int, more string) string {
		return fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Resources << /Font << /F 9 0 R >> >> /StructParents %d /Tabs /S %s >>", content, key, more)
	}
	element := func(name string, parent, page int, entries, kids string) string {
		return fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R /Pg %d 0 R %s /K [%s] >>", name, parent, page, entries, kids)
	}
	const says = "/ActualText (Quiet wording)"
	return pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Lang (en-US) /Metadata 4 0 R /ViewerPreferences << /DisplayDocTitle true >> >>",
		"<< /Type /Pages /Kids [5 0 R 6 0 R] /Count 2 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K 13 0 R /ParentTree 20 0 R /ParentTreeNextKey 3 >>",
		pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
		page(7, 0, "/Annots [12 0 R]"),
		page(8, 1, ""),
		pdftest.Stream("", text("H1", 0, 170, "11")+text("Link", 1, 100, "1")),
		pdftest.Stream("", text("H2", 0, 120, "1")),
		"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 500 700] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /one 10 0 R >> /Encoding << /Differences [49 /one] >> /FirstChar 49 /LastChar 49 /Widths [500] /Resources << >> /ToUnicode 11 0 R >>",
		glyph,
		unicode,
		"<< /Type /Annot /Subtype /Link /Rect [20 98 28 110] /Border [0 0 0] /F 4 /Contents (Go there) /StructParent 2 " + link + " >>",
		element("Document", 3, 5, "", "14 0 R 15 0 R 19 0 R"),
		element("H1", 13, 5, "/ActualText (Start)", "0"),
		element("TOC", 13, 5, "", "16 0 R"),
		element("TOCI", 15, 5, "", "17 0 R"),
		element("Reference", 16, 5, "", "18 0 R"),
		element("Link", 17, 5, says, "1 << /Type /OBJR /Pg 5 0 R /Obj 12 0 R >>"),
		element("H2", 13, 6, says, "0"),
		"<< /Nums [0 [14 0 R 18 0 R] 1 [19 0 R] 2 18 0 R] >>",
	})
}

// An entry that does not lead to its heading is advice with a place. It never changes
// the verdict or the default exit code, and a report without document text has none of it.
func TestTOCEntryLinksHeading(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	const id = "toc-entry-links-heading"
	judge := func(name, link string, args ...string) (int, report.File, rule.Result, []rule.Finding, string) {
		t.Helper()
		file := writePDF(t, dir, name+".pdf", tocDocument(link))
		status, out, _ := check(append(args, "-format", "json", "-rules", file)...)
		decoded := decodeReport(t, out)
		var found []rule.Finding
		for _, f := range decoded.Findings {
			if f.RuleID == id {
				found = append(found, f)
			}
		}
		for _, one := range decoded.Rules {
			if one.RuleID == id {
				return status, decoded, rule.Result{RuleID: one.RuleID, Outcome: one.Outcome, Counts: one.Counts}, found, out
			}
		}
		t.Fatalf("no rule %s", id)
		return 0, report.File{}, rule.Result{}, nil, ""
	}

	const right, wrong = "/A << /S /GoTo /D [6 0 R /XYZ 20 135 0] >>", "/Dest [5 0 R /Fit]"
	status, linked, got, findings, out := judge("right", right)
	if status != ExitOK || linked.Verdict != rule.VerdictNoFailuresFound || got.Outcome != rule.OutcomePass || got.Counts != (rule.Counts{Passed: 1}) || len(findings) != 0 {
		t.Fatalf("right: exit %d, %+v\n%s", status, got, out)
	}

	status, astray, got, findings, out := judge("wrong", wrong)
	if status != ExitOK || got.Outcome != rule.OutcomeWarn || got.Counts != (rule.Counts{Warned: 1}) || len(findings) != 1 {
		t.Fatalf("wrong: exit %d, %+v\n%s", status, got, out)
	}
	f := findings[0]
	if f.Outcome != rule.OutcomeWarn || f.Code != "heading-on-other-page" || f.Location.Page != 1 || f.Location.StructPath != "/Document[1]/TOC[1]/TOCI[1]" {
		t.Fatalf("finding %+v", f)
	}
	if astray.Verdict != linked.Verdict || !reflect.DeepEqual(astray.Summary.Conformance, linked.Summary.Conformance) {
		t.Fatalf("verdict %s %+v, right %s %+v", astray.Verdict, astray.Summary.Conformance, linked.Verdict, linked.Summary.Conformance)
	}
	if status, _, _, _, _ := judge("asked", wrong, "-fail-on", "quality"); status != ExitFindings {
		t.Fatalf("-fail-on quality: exit %d", status)
	}

	quoted := regexp.MustCompile(`(?i)quiet|wording|go there`)
	status, _, _, hidden, out := judge("private", wrong, "-no-text")
	if status != ExitOK || len(hidden) != 1 || hidden[0].ID != f.ID || hidden[0].Location.Text != "" || quoted.MatchString(out) {
		t.Fatalf("-no-text: exit %d, %+v\n%s", status, hidden, out)
	}
	file := writePDF(t, dir, "shown.pdf", tocDocument(wrong))
	if _, out, _ := check("-no-text", file); quoted.MatchString(out) {
		t.Fatalf("-no-text as text: %s", out)
	}
	if _, out, _ := show(file, f.ID, "-no-text"); quoted.MatchString(out) || !strings.Contains(out, id) {
		t.Fatalf("show -no-text: %s", out)
	}

	for name, tt := range map[string]struct {
		link    string
		outcome rule.Outcome
		code    string
	}{
		"lost-name": {"/Dest (nowhere)", rule.OutcomeWarn, "destination-missing"},
		"no-page":   {"/Dest [null /Fit]", rule.OutcomeWarn, "destination-page-invalid"},
		"past":      {"/Dest [6 0 R /XYZ 20 40 0]", rule.OutcomeWarn, "heading-out-of-view"},
		"web":       {"/A << /S /URI /URI (https://example.com/) >>", rule.OutcomeUndecided, "leads-outside"},
		"unread":    {"/Dest 7", rule.OutcomeUndecided, "destination-unknown"},
	} {
		status, decoded, got, findings, out := judge(name, tt.link)
		if status != ExitOK || got.Outcome != tt.outcome || len(findings) != 1 || findings[0].Code != tt.code || decoded.Verdict != linked.Verdict {
			t.Errorf("%s: exit %d, %+v %+v\n%s", name, status, got, findings, out)
		}
	}
}
