package main

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// annotationPDF has a link annotation with its text, a form field and a text annotation.
// Object 11 is the first element. In the elements {link}, {form} and {annot} stand for
// the object references and {text} for the marked text of the link. holders names the
// element object that holds each of those, for the way back through the parent tree.
func annotationPDF(holders [4]int, elements ...string) []byte {
	refs := strings.NewReplacer(
		"{link}", "<< /Type /OBJR /Pg 4 0 R /Obj 8 0 R >>",
		"{form}", "<< /Type /OBJR /Pg 4 0 R /Obj 9 0 R >>",
		"{annot}", "<< /Type /OBJR /Pg 4 0 R /Obj 10 0 R >>",
		"{text}", "<< /Type /MCR /Pg 4 0 R /MCID 0 >>",
		"{item}", "<< /Type /MCR /Pg 4 0 R /MCID 1 >>",
	)
	// An element with {item} has a second marked text, which gives a list item content.
	content := "/Span << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 150 Td (Timetable) Tj ET EMC\n"
	marked := fmt.Sprintf("%d 0 R", holders[0])
	for i, e := range elements {
		if strings.Contains(e, "{item}") {
			content += "/Span << /MCID 1 >> BDC BT /F 12 Tf 3 Tr 20 130 Td (Item) Tj ET EMC\n"
			marked += fmt.Sprintf(" %d 0 R", 11+i)
		}
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Lang (en-US) /Metadata 7 0 R " +
			"/ViewerPreferences << /DisplayDocTitle true >> /AcroForm << /Fields [9 0 R] >> >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /StructTreeRoot /K [] /ClassMap << /B << /O /Layout /Placement /Block >> /I << /O /Layout /Placement /Inline >> >> "+
			"/ParentTree << /Nums [0 [%s] 1 %d 0 R 2 %d 0 R 3 %d 0 R] >> /ParentTreeNextKey 4 >>", marked, holders[1], holders[2], holders[3]),
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >> /Annots [8 0 R 9 0 R 10 0 R] /Tabs /S /StructParents 0 >>",
		// The text is invisible, so its font does not have to be embedded.
		pdftest.Stream("", content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
		"<< /Type /Annot /Subtype /Link /Rect [20 145 90 165] /F 4 /Contents (Timetable) /StructParent 1 /A << /S /URI /URI (https://example.com/) >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /TU (Your name) /Rect [20 100 90 120] /F 4 /P 4 0 R /StructParent 2 >>",
		"<< /Type /Annot /Subtype /Text /Rect [20 60 40 80] /F 4 /Contents (Checked in May) /StructParent 3 >>",
	}
	var top []string
	for i, e := range elements {
		if strings.Contains(e, "/P 3 0 R ") {
			top = append(top, fmt.Sprintf("%d 0 R", 11+i))
		}
		objects = append(objects, refs.Replace(e))
	}
	objects[2] = strings.Replace(objects[2], "/K []", "/K ["+strings.Join(top, " ")+"]", 1)
	return pdftest.Serialize(objects)
}

func element(role, parent, entries, kids string) string {
	return fmt.Sprintf("<< /Type /StructElem /S /%s /P %s /Pg 4 0 R %s /K [%s] >>", role, parent, entries, kids)
}

const (
	ownBlock    = "/A << /O /Layout /Placement /Block >>"
	classInline = "/C /B /A << /O /Layout /Placement /Inline >>"
)

// The files of the test. Object 11 is the Document element and the others follow.
var annotationFiles = map[string][]byte{
	// A Link that holds a paragraph, a Form and an Annot stand directly in a section.
	"section-inline": annotationPDF([4]int{14, 13, 15, 16},
		element("Document", "3 0 R", "", "12 0 R"),
		element("Sect", "11 0 R", "", "13 0 R 15 0 R 16 0 R"),
		element("Link", "12 0 R", "", "14 0 R {link}"),
		element("P", "13 0 R", "", "{text}"),
		element("Form", "12 0 R", "", "{form}"),
		element("Annot", "12 0 R", "", "{annot}")),
	// Each says with its own Placement that it stands on its own.
	"section-block": annotationPDF([4]int{14, 13, 15, 16},
		element("Document", "3 0 R", "", "12 0 R"),
		element("Sect", "11 0 R", "", "13 0 R 15 0 R 16 0 R"),
		element("Link", "12 0 R", ownBlock, "14 0 R {link}"),
		element("P", "13 0 R", "", "{text}"),
		element("Form", "12 0 R", ownBlock, "{form}"),
		element("Annot", "12 0 R", ownBlock, "{annot}")),
	// Blocks by a class and by their own Placement in a paragraph.
	"line-block": annotationPDF([4]int{13, 13, 14, 15},
		element("Document", "3 0 R", "", "12 0 R"),
		element("P", "11 0 R", "", "13 0 R 14 0 R 15 0 R"),
		element("Link", "12 0 R", "/C /B", "{text} {link}"),
		element("Form", "12 0 R", ownBlock, "{form}"),
		element("Annot", "12 0 R", "/C /B "+ownBlock, "{annot}")),
	// Their own Placement Inline overrides the class, which stays.
	"line-inline": annotationPDF([4]int{13, 13, 14, 15},
		element("Document", "3 0 R", "", "12 0 R"),
		element("P", "11 0 R", "", "13 0 R 14 0 R 15 0 R"),
		element("Link", "12 0 R", classInline, "{text} {link}"),
		element("Form", "12 0 R", classInline, "{form}"),
		element("Annot", "12 0 R", classInline, "{annot}")),
	// All three are directly in a list, beside its item.
	"list": annotationPDF([4]int{13, 13, 14, 15},
		element("Document", "3 0 R", "", "12 0 R"),
		element("L", "11 0 R", "", "13 0 R 14 0 R 15 0 R 16 0 R"),
		element("Link", "12 0 R", "", "{text} {link}"),
		element("Form", "12 0 R", "", "{form}"),
		element("Annot", "12 0 R", "", "{annot}"),
		element("LI", "12 0 R", "", "17 0 R"),
		element("LBody", "16 0 R", "", "")),
	// The same elements, with their references, in the body of the item.
	"list-body": annotationPDF([4]int{13, 13, 14, 15},
		element("Document", "3 0 R", "", "12 0 R"),
		element("L", "11 0 R", "", "16 0 R"),
		element("Link", "17 0 R", "", "{text} {link}"),
		element("Form", "17 0 R", "", "{form}"),
		element("Annot", "17 0 R", "", "{annot}"),
		element("LI", "12 0 R", "", "17 0 R"),
		element("LBody", "16 0 R", "", "13 0 R 14 0 R 15 0 R")),
	// Blocks by a class at the top of the structure tree and directly in a list. Moved
	// into a paragraph with their own Placement Inline, they are "line-inline" and
	// "list-line".
	"top-class": annotationPDF([4]int{12, 12, 13, 14},
		element("Document", "3 0 R", "", ""),
		element("Link", "3 0 R", "/C /B", "{text} {link}"),
		element("Form", "3 0 R", "/C /B", "{form}"),
		element("Annot", "3 0 R", "/C /B", "{annot}")),
	"list-class": annotationPDF([4]int{13, 13, 14, 15},
		element("Document", "3 0 R", "", "12 0 R"),
		element("L", "11 0 R", "", "13 0 R 14 0 R 15 0 R 16 0 R"),
		element("Link", "12 0 R", "/C /B", "{text} {link}"),
		element("Form", "12 0 R", "/C /B", "{form}"),
		element("Annot", "12 0 R", "/C /B", "{annot}"),
		element("LI", "12 0 R", "", "17 0 R"),
		element("LBody", "16 0 R", "", "{item}")),
	"list-line": annotationPDF([4]int{16, 16, 17, 18},
		element("Document", "3 0 R", "", "12 0 R 15 0 R"),
		element("L", "11 0 R", "", "13 0 R"),
		element("LI", "12 0 R", "", "14 0 R"),
		element("LBody", "13 0 R", "", "{item}"),
		element("P", "11 0 R", "", "16 0 R 17 0 R 18 0 R"),
		element("Link", "15 0 R", classInline, "{text} {link}"),
		element("Form", "15 0 R", classInline, "{form}"),
		element("Annot", "15 0 R", classInline, "{annot}")),
	// Elements that stand on their own, at the top and directly in a list. The Link holds
	// a paragraph. In a section with their own Placement Block, they are "section-block"
	// and "list-section".
	"top-alone": annotationPDF([4]int{13, 12, 14, 15},
		element("Document", "3 0 R", "", ""),
		element("Link", "3 0 R", "", "13 0 R {link}"),
		element("P", "12 0 R", "", "{text}"),
		element("Form", "3 0 R", "", "{form}"),
		element("Annot", "3 0 R", "", "{annot}")),
	"list-alone": annotationPDF([4]int{14, 13, 15, 16},
		element("Document", "3 0 R", "", "12 0 R"),
		element("L", "11 0 R", "", "13 0 R 15 0 R 16 0 R 17 0 R"),
		element("Link", "12 0 R", "", "14 0 R {link}"),
		element("P", "13 0 R", "", "{text}"),
		element("Form", "12 0 R", "", "{form}"),
		element("Annot", "12 0 R", "", "{annot}"),
		element("LI", "12 0 R", "", "18 0 R"),
		element("LBody", "17 0 R", "", "{item}")),
	"list-section": annotationPDF([4]int{17, 16, 18, 19},
		element("Document", "3 0 R", "", "12 0 R 15 0 R"),
		element("L", "11 0 R", "", "13 0 R"),
		element("LI", "12 0 R", "", "14 0 R"),
		element("LBody", "13 0 R", "", "{item}"),
		element("Sect", "11 0 R", "", "16 0 R 18 0 R 19 0 R"),
		element("Link", "15 0 R", ownBlock, "17 0 R {link}"),
		element("P", "16 0 R", "", "{text}"),
		element("Form", "15 0 R", ownBlock, "{form}"),
		element("Annot", "15 0 R", ownBlock, "{annot}")),
}

// Each badly placed Annot, Form and Link element is named and can be shown. The advice
// leaves the verdict and the default exit code alone, and the repairs keep each
// annotation with its element, so what is said about that does not change.
func TestAdviceForAnnotationElements(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	ids := []string{"annot-element-placement", "link-element-placement", "form-element-placement"}
	const toBlock, toInline = "set its own Placement to Block", "set its own Placement to Inline"
	for _, tt := range []struct {
		bad, good, outcome, code string
		says                     []string
		status                   int
		verdict                  rule.Verdict
		also                     []string // other rules whose advice the repair ends
	}{
		// The paragraph in an inline Link gets its own advice until the Link is a block.
		{"section-inline", "section-block", "warn", "inline-among-blocks", []string{toBlock}, ExitOK, rule.VerdictNoFailuresFound, []string{"p-element-placement"}},
		{"line-block", "line-inline", "warn", "block-in-line", []string{toInline}, ExitOK, rule.VerdictNoFailuresFound, nil},
		{"top-class", "line-inline", "warn", "element-at-top-level", []string{toInline, toBlock}, ExitOK, rule.VerdictNoFailuresFound, nil},
		{"top-alone", "section-block", "warn", "element-at-top-level", []string{toInline, toBlock}, ExitOK, rule.VerdictNoFailuresFound, []string{"p-element-placement"}},
		// What is in a list beside its items also leaves the rule for the list undecided.
		{"list", "list-body", "fail", "parent-not-suitable", []string{"into the body (LBody)"}, ExitIncomplete, rule.VerdictIncomplete, []string{"l-element-placement"}},
		{"list-class", "list-line", "fail", "parent-not-suitable", []string{"into the body (LBody)", toInline}, ExitIncomplete, rule.VerdictIncomplete, []string{"l-element-placement"}},
		{"list-alone", "list-section", "fail", "parent-not-suitable", []string{toBlock, "not into a P"}, ExitIncomplete, rule.VerdictIncomplete, []string{"l-element-placement", "p-element-placement"}},
	} {
		advice := func(name string, args ...string) (int, rule.Verdict, []rule.Finding, []string) {
			t.Helper()
			path := writePDF(t, dir, name+".pdf", annotationFiles[name])
			status, out, _ := check(append(args, "-format", "json", path)...)
			report := decodeReport(t, out)
			var placed []rule.Finding
			var others []string
			for _, f := range report.Findings {
				if slices.Contains(ids, f.RuleID) {
					placed = append(placed, f)
				} else if !slices.Contains(tt.also, f.RuleID) {
					others = append(others, f.RuleID+" "+string(f.Outcome)+" "+f.Code)
				}
			}
			return status, report.Verdict, placed, others
		}

		status, verdict, findings, others := advice(tt.bad)
		if status != tt.status || verdict != tt.verdict || len(findings) != 3 {
			t.Fatalf("%s: exit %d, %s, %+v, others %q", tt.bad, status, verdict, findings, others)
		}
		if status, _, _, _ := advice(tt.bad, "-fail-on", "quality"); status == ExitOK {
			t.Errorf("%s: exit %d with -fail-on quality", tt.bad, status)
		}
		path := writePDF(t, dir, tt.bad+".pdf", annotationFiles[tt.bad])
		_, text, _ := check(path)
		for i, f := range findings {
			name := []string{"Annot", "Link", "Form"}[i]
			keep := []string{"object references (OBJR)", "its text and other contents and the object reference (OBJR)", "object reference (OBJR) to its widget"}[i]
			if f.RuleID != ids[i] || string(f.Outcome) != tt.outcome || f.Code != tt.code || f.Location.Page != 1 ||
				!strings.HasSuffix(f.Location.StructPath, "/"+name+"[1]") {
				t.Errorf("%s: %+v", tt.bad, f)
			}
			for _, part := range append(slices.Clone(tt.says), keep, "If you move it, move the whole element") {
				if !strings.Contains(f.Message, part) {
					t.Errorf("%s %s: no %q in %q", tt.bad, name, part, f.Message)
				}
			}
			if !strings.Contains(text, "["+ids[i]+"]\n") {
				t.Errorf("check: no advice of %s in %q", ids[i], text)
			}
			_, out, _ := show(path, f.ID, "-format", "json")
			shown := decodeShown(t, out)
			if shown.Finding == nil || shown.Guidance == nil || shown.Finding.Message != f.Message {
				t.Fatalf("show: %s", out)
			}
			var explained, log bytes.Buffer
			if code := runExplain([]string{ids[i]}, &explained, &log); code != ExitOK {
				t.Fatalf("explain %s: %d %s", ids[i], code, log.String())
			}
			for where, fix := range map[string]string{"show": shown.Guidance.Remediation, "explain": explained.String()} {
				if !strings.Contains(fix, "OBJR") || !strings.Contains(fix, "do not change a class") {
					t.Errorf("%s %s: %q", where, name, fix)
				}
			}
		}

		status, verdict, findings, repaired := advice(tt.good)
		_, out, _ := check("-format", "json", writePDF(t, dir, tt.good+".pdf", annotationFiles[tt.good]))
		for _, f := range decodeReport(t, out).Findings {
			if slices.Contains(tt.also, f.RuleID) {
				t.Errorf("%s: %+v", tt.good, f)
			}
		}
		if status != ExitOK || verdict != rule.VerdictNoFailuresFound || len(findings) != 0 || !slices.Equal(repaired, others) {
			t.Errorf("%s: exit %d, %s, %+v, others %q, before %q", tt.good, status, verdict, findings, repaired, others)
		}
	}
}

// linkFile has a Link in a section, or in a paragraph there, with its annotation and its
// marked text, which may be in a paragraph of its own inside the Link.
func linkFile(inLine bool, entries string, holds bool) []byte {
	var elements []string
	add := func(role string, parent int, entries, kids string) {
		elements = append(elements, element(role, fmt.Sprintf("%d 0 R", parent), entries, kids))
	}
	link := 13
	if inLine {
		link = 14
	}
	last, text, kids := link, link, "{text} {link}"
	if holds {
		last, text, kids = link+1, link+1, fmt.Sprintf("%d 0 R {link}", link+1)
	}
	form, annot := last+1, last+2
	elements = append(elements, element("Document", "3 0 R", "", "12 0 R"))
	add("Sect", 11, "", fmt.Sprintf("13 0 R %d 0 R %d 0 R", form, annot))
	if inLine {
		add("P", 12, "", "14 0 R")
		add("Link", 13, entries, kids)
	} else {
		add("Link", 12, entries, kids)
	}
	if holds {
		add("P", link, "", "{text}")
	}
	add("Form", 12, ownBlock, "{form}")
	add("Annot", 12, ownBlock, "{annot}")
	return annotationPDF([4]int{text, link, form, annot}, elements...)
}

// The files on the way from each broken Link with a paragraph to a repair.
var linkFiles = []struct {
	name          string
	data          []byte
	link, message string // the advice on the Link and on the paragraph, empty for none
}{
	{"in-section", linkFile(false, "", true), "inline-among-blocks", "paragraph-in-line"},
	// Standing on its own, by its own Placement over that of a class.
	{"block-over-class", linkFile(false, "/C /I "+ownBlock, true), "", ""},
	// In running text, one step at a time.
	{"moved-into-paragraph", linkFile(true, "", true), "", "paragraph-in-line"},
	{"inner-paragraph-removed", linkFile(true, "", false), "", ""},
	// A class makes the Link a block in a line of text.
	{"block-by-class", linkFile(true, "/C /B", true), "block-in-line", ""},
	{"inline-over-class", linkFile(true, classInline, true), "", "paragraph-in-line"},
	{"inline-over-class-repaired", linkFile(true, classInline, false), "", ""},
	{"block-by-class-out-of-line", linkFile(false, "/C /B", true), "", ""},
}

// A Link that holds a paragraph gets advice from its own rule and from the rule for the
// paragraph. What the two say leads to a file with neither, and at no step do the link
// annotation and its element part.
func TestAdviceForLinkHoldingParagraph(t *testing.T) {
	needsSafeInput(t)
	const link, paragraph = "link-element-placement", "p-element-placement"
	says := map[string][]string{
		"inline-among-blocks": {"set its own Placement to Block", "move it into a paragraph (P)"},
		"block-in-line":       {"set its own Placement to Inline", "move it out of the line"},
		"paragraph-in-line":   {"remove this P tag but leave its content in the Link", "together under the Link", "set the Link's own Placement to Block"},
	}
	dir := t.TempDir()
	for _, tt := range linkFiles {
		path := writePDF(t, dir, tt.name+".pdf", tt.data)
		status, out, _ := check("-rules", "-format", "json", path)
		report := decodeReport(t, out)
		if status != ExitOK || report.Verdict != rule.VerdictNoFailuresFound {
			t.Errorf("%s: exit %d, %s", tt.name, status, report.Verdict)
		}
		associated := 0
		for _, r := range report.Rules {
			switch r.RuleID {
			case "link-annotation-tagged-link", "annotation-tagged-annot", "widget-annotation-tagged-form", "annotation-alternative-description":
				if r.Outcome != rule.OutcomePass {
					t.Errorf("%s: %s says %s", tt.name, r.RuleID, r.Outcome)
				}
				associated++
			}
		}
		if associated != 4 {
			t.Errorf("%s: %d rules on the annotations", tt.name, associated)
		}
		_, text, _ := check(path)
		got := map[string]string{}
		for _, f := range report.Findings {
			if strings.Contains(f.RuleID, "annot") || f.RuleID == "parent-tree-matches-pages" || f.RuleID == "structure-elements-know-their-parent" {
				if f.RuleID != "annot-element-placement" {
					t.Errorf("%s: %+v", tt.name, f)
				}
			}
			if !strings.HasSuffix(f.RuleID, "-element-placement") {
				continue
			}
			if _, two := got[f.RuleID]; two {
				t.Errorf("%s: two findings of %s", tt.name, f.RuleID)
			}
			got[f.RuleID] = f.Code
			for _, part := range says[f.Code] {
				if !strings.Contains(f.Message, part) {
					t.Errorf("%s %s: no %q in %q", tt.name, f.RuleID, part, f.Message)
				}
			}
			_, shown, _ := show(path, f.ID, "-format", "json")
			if s := decodeShown(t, shown); s.Finding == nil || s.Finding.Message != f.Message || s.Guidance == nil || !strings.Contains(s.Guidance.Remediation, "OBJR") && !strings.Contains(s.Guidance.Remediation, "annotation reference") {
				t.Errorf("%s: show: %s", tt.name, shown)
			}
			if !strings.Contains(text, "["+f.RuleID+"]") {
				t.Errorf("%s: check: %q", tt.name, text)
			}
		}
		want := map[string]string{}
		if tt.link != "" {
			want[link] = tt.link
		}
		if tt.message != "" {
			want[paragraph] = tt.message
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, want)
		}
	}
}

// headedLinkPDF has a heading and a paragraph with the three annotations, all in order
// except for what the entries of the Link say.
func headedLinkPDF(link string) []byte {
	return annotationPDF([4]int{14, 14, 15, 16},
		element("Document", "3 0 R", "", "12 0 R 13 0 R"),
		element("H1", "11 0 R", "", "{item}"),
		element("P", "11 0 R", "", "14 0 R 15 0 R 16 0 R"),
		element("Link", "13 0 R", link, "{text} {link}"),
		element("Form", "13 0 R", "", "{form}"),
		element("Annot", "13 0 R", "", "{annot}"))
}

// Where there is nothing else to say about a file, the advice on one Link alone decides
// the exit code with -fail-on quality.
func TestAnnotationPlacementDecidesQualityExit(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	for _, tt := range []struct {
		name, link string
		findings   []string
		quality    int
	}{
		{"block-by-class", "/C /B", []string{"link-element-placement warn block-in-line"}, ExitFindings},
		{"own-inline-over-class", classInline, nil, ExitOK},
	} {
		path := writePDF(t, dir, tt.name+".pdf", headedLinkPDF(tt.link))
		status, out, _ := check("-rules", "-format", "json", path)
		report := decodeReport(t, out)
		var findings []string
		for _, f := range report.Findings {
			findings = append(findings, f.RuleID+" "+string(f.Outcome)+" "+f.Code)
		}
		if status != ExitOK || report.Verdict != rule.VerdictNoFailuresFound || !slices.Equal(findings, tt.findings) {
			t.Errorf("%s: exit %d, %s, %q", tt.name, status, report.Verdict, findings)
		}
		if status, _, _ := check("-fail-on", "quality", path); status != tt.quality {
			t.Errorf("%s: exit %d with -fail-on quality, want %d", tt.name, status, tt.quality)
		}
		// The marked text and each annotation stay with their elements.
		passed := 0
		for _, r := range report.Rules {
			switch r.RuleID {
			case "content-tagged-or-artifact", "link-annotation-tagged-link", "annotation-tagged-annot", "widget-annotation-tagged-form":
				if r.Outcome == rule.OutcomePass {
					passed++
				}
			}
		}
		if passed != 4 {
			t.Errorf("%s: %d of 4 rules on content and annotations pass", tt.name, passed)
		}
	}
}

// enclosedPDF has a paragraph with running text of its own and a Link around an Annot
// around a paragraph. That inner paragraph has the only marked text of the link, and the
// Link and the Annot each refer to an annotation of their own. The files differ in where
// the Link and the Annot are.
func enclosedPDF(elements ...string) []byte {
	return annotationPDF([4]int{16, 14, 17, 15}, append([]string{element("Document", "3 0 R", "", "12 0 R")}, elements...)...)
}

var enclosedFiles = map[string][]byte{
	"original": enclosedPDF(
		element("Sect", "11 0 R", "", "13 0 R 17 0 R"),
		element("P", "12 0 R", "", "{item} 14 0 R"),
		element("Link", "13 0 R", "", "{link} 15 0 R"),
		element("Annot", "14 0 R", ownBlock, "{annot} 16 0 R"),
		element("P", "15 0 R", "", "{text}"),
		element("Form", "12 0 R", ownBlock, "{form}")),
	// The Annot moved alone takes the text of the link with it.
	"annot-moved-alone": enclosedPDF(
		element("Sect", "11 0 R", "", "13 0 R 15 0 R 17 0 R"),
		element("P", "12 0 R", "", "{item} 14 0 R"),
		element("Link", "13 0 R", "", "{link}"),
		element("Annot", "12 0 R", ownBlock, "{annot} 16 0 R"),
		element("P", "15 0 R", "", "{text}"),
		element("Form", "12 0 R", ownBlock, "{form}")),
	// The whole Link moves beside the paragraph, as a block.
	"link-moved-whole": enclosedPDF(
		element("Sect", "11 0 R", "", "13 0 R 14 0 R 17 0 R"),
		element("P", "12 0 R", "", "{item}"),
		element("Link", "12 0 R", ownBlock, "{link} 15 0 R"),
		element("Annot", "14 0 R", ownBlock, "{annot} 16 0 R"),
		element("P", "15 0 R", "", "{text}"),
		element("Form", "12 0 R", ownBlock, "{form}")),
}

// under lists the marked content and annotations of an element and everything below it.
func under(e *facts.Element) []string {
	var found []string
	for _, c := range e.Content {
		switch c.Kind {
		case facts.MarkedContent:
			found = append(found, fmt.Sprintf("text %d", c.MCID))
		case facts.Annotation:
			found = append(found, fmt.Sprintf("annotation %d", c.Object.Object))
		}
	}
	for _, child := range e.Children {
		found = append(found, under(child)...)
	}
	slices.Sort(found)
	return found
}

// An element inside a Link must not be moved out on its own when that takes the linked
// text along. No rule notices the loss, so the advice has to say it.
func TestAdviceKeepsTheTextOfAnEnclosingLink(t *testing.T) {
	needsSafeInput(t)
	const id = "annot-element-placement"
	guards := []string{
		"Do not move it alone if that takes text out of a Link or Annot around it",
		"move the outer one instead, with its text and reference",
		"set its own Placement to Block",
		"if running text needs it",
	}
	dir := t.TempDir()
	for _, tt := range []struct {
		name        string
		findings    []string
		link, annot []string
		paragraph   []string // the one with the running text, which is "text 1"
	}{
		{"original", []string{id + " warn block-in-line"},
			[]string{"annotation 10", "annotation 8", "text 0"}, []string{"annotation 10", "text 0"},
			[]string{"annotation 10", "annotation 8", "text 0", "text 1"}},
		// Nothing is reported, and the link has lost its text.
		{"annot-moved-alone", nil, []string{"annotation 8"}, []string{"annotation 10", "text 0"}, []string{"annotation 8", "text 1"}},
		{"link-moved-whole", nil, []string{"annotation 10", "annotation 8", "text 0"}, []string{"annotation 10", "text 0"}, []string{"text 1"}},
	} {
		data := enclosedFiles[tt.name]
		path := writePDF(t, dir, tt.name+".pdf", data)
		status, out, _ := check("-rules", "-format", "json", path)
		report := decodeReport(t, out)
		var findings []string
		for _, f := range report.Findings {
			if f.RuleID != "headings-present" {
				findings = append(findings, f.RuleID+" "+string(f.Outcome)+" "+f.Code)
			}
		}
		if status != ExitOK || report.Verdict != rule.VerdictNoFailuresFound || !slices.Equal(findings, tt.findings) {
			t.Errorf("%s: exit %d, %s, %q", tt.name, status, report.Verdict, findings)
		}
		// The way back from the text and from each annotation is right, so the loss is not
		// a broken file.
		passed := 0
		for _, r := range report.Rules {
			switch r.RuleID {
			case "content-tagged-or-artifact", "link-annotation-tagged-link", "annotation-tagged-annot", "widget-annotation-tagged-form":
				if r.Outcome == rule.OutcomePass {
					passed++
				}
			}
		}
		if passed != 4 {
			t.Errorf("%s: %d of 4 rules on content and annotations pass", tt.name, passed)
		}

		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		tree, err := doc.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for role, want := range map[string][]string{"Link": tt.link, "Annot": tt.annot, "P": tt.paragraph} {
			i := slices.IndexFunc(tree.Elements, func(e *facts.Element) bool { return e.Type == role })
			if got := under(tree.Elements[i]); !slices.Equal(got, want) {
				t.Errorf("%s: under the %s are %q, want %q", tt.name, role, got, want)
			}
		}

		if tt.name != "original" {
			continue
		}
		_, text, _ := check(path)
		_, shown, _ := show(path, report.Findings[slices.IndexFunc(report.Findings, func(f rule.Finding) bool { return f.RuleID == id })].ID, "-format", "json")
		s := decodeShown(t, shown)
		var explained, log bytes.Buffer
		if code := runExplain([]string{id}, &explained, &log); code != ExitOK || s.Finding == nil || s.Guidance == nil {
			t.Fatalf("explain %d %s, show %s", code, log.String(), shown)
		}
		for where, advice := range map[string]string{"check": text, "show": s.Finding.Message, "show repair": s.Guidance.Remediation, "explain": explained.String()} {
			for _, part := range guards {
				if !strings.Contains(advice, part) {
					t.Errorf("%s: no %q in %q", where, part, advice)
				}
			}
		}
	}
}
