package main

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// noteDocument is a paragraph in a section with a linked reference to a footnote. The
// text is marked content, and the link is an annotation that its Link element holds.
type noteDocument struct {
	paragraph, section string // the elements after the text of the paragraph and in the section
	list               string // the elements directly in a list, which the section lists as "20 0 R"
	reference, note    string // entries of these elements
	// link says where the link annotation of the reference leads. It leads to the
	// footnote when empty.
	link string
}

func (d noteDocument) pdf() []byte {
	// The reference and the note are children of whichever element lists them.
	parent := func(kid string) int {
		switch {
		case strings.Contains(d.paragraph, kid):
			return 13
		case strings.Contains(d.list, kid):
			return 20
		}
		return 12
	}
	glyph := pdftest.Stream("", "500 0 d0 0 0 400 700 re f")
	unicode := pdftest.Stream("", "/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def /CMapName /Adobe-Identity-UCS def /CMapType 2 def 1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfchar <31> <0031> endbfchar endcmap CMapName currentdict /CMap defineresource pop end end")
	text := func(mcid, x, y int) string {
		return fmt.Sprintf("/P << /MCID %d >> BDC BT /F 12 Tf %d %d Td (1) Tj ET EMC\n", mcid, x, y)
	}
	element := func(name string, p int, entries, kids string) string {
		return fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R /Pg 5 0 R %s /K [%s] >>", name, p, entries, kids)
	}
	return pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Lang (en-US) /Metadata 4 0 R /ViewerPreferences << /DisplayDocTitle true >> >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /K 11 0 R /ParentTree 10 0 R /ParentTreeNextKey 2 /ClassMap << /Blk << /O /Layout /Placement /Block >> >> >>",
		pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Resources << /Font << /F 7 0 R >> >> /StructParents 0 /Tabs /S /Annots [9 0 R] >>",
		pdftest.Stream("", text(0, 20, 150)+text(1, 40, 150)+text(2, 20, 30)+text(3, 40, 30)),
		"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 500 700] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /one 8 0 R >> /Encoding << /Differences [49 /one] >> /FirstChar 49 /LastChar 49 /Widths [500] /Resources << >> /ToUnicode 19 0 R >>",
		glyph,
		"<< /Type /Annot /Subtype /Link /Rect [40 148 48 160] /Border [0 0 0] /F 4 /Contents (Footnote 1) /StructParent 1 " + cmp.Or(d.link, "/A << /S /GoTo /D [5 0 R /XYZ 20 42 0] >>") + " >>",
		"<< /Nums [0 [13 0 R 15 0 R 17 0 R 18 0 R] 1 15 0 R] >>",
		element("Document", 3, "", "12 0 R"),
		element("Sect", 11, "", "13 0 R "+d.section),
		element("P", 12, "", "0 "+d.paragraph),
		element("Reference", parent("14 0 R"), d.reference, "15 0 R"),
		element("Link", 14, "", "1 << /Type /OBJR /Pg 5 0 R /Obj 9 0 R >>"),
		element("Note", parent("16 0 R"), "/ID (n1) "+d.note, "17 0 R 18 0 R"),
		element("Lbl", 16, "", "2"),
		element("P", 16, "", "3"),
		unicode,
		element("L", 12, "", d.list),
	})
}

const ownInline = "/A << /O /Layout /Placement /Inline >>"

// The footnote and its reference are each named on their own. Doing what the advice says
// leaves no advice about their places. None of it changes the verdict or the exit code.
func TestAdviceForNoteAndReference(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	// The rules that a repair here could disturb.
	related := []string{
		"note-element-placement", "reference-element-placement", "note-id", "note-ids-unique", "note-label",
		"note-referring-link", "note-sits-beside-paragraph", "lbl-element-placement", "link-element-placement",
		"link-annotation-tagged-link", "annotation-tagged-annot",
	}
	// What only the repair of this rule says, so that one cannot stand in for the other.
	keeps := map[string]string{
		"note-element-placement":      "Keep the Note's tag, label, ID and content, and leave the reference mark in the text.",
		"reference-element-placement": "Keep the Reference tag and everything in it, including its links.",
	}
	const (
		reference = "reference-element-placement warn /Sect/P/Reference"
		note      = "note-element-placement warn /Sect/Note"
		beside    = "note-sits-beside-paragraph warn /Sect/P/Note"
	)
	for _, tt := range []struct {
		name string
		doc  noteDocument
		want []string
		says map[string][]string // parts of the message of a placement finding
	}{
		{"both wrong", noteDocument{paragraph: "14 0 R", section: "16 0 R", reference: "/C /Blk"},
			[]string{note, reference},
			map[string][]string{
				"note-element-placement":      {"set its own Placement to Block", "leave the reference mark"},
				"reference-element-placement": {"set its own Placement to Inline", "overrides any class setting", "leave it there"},
			}},
		// The class stays; the Reference overrides it.
		{"both repaired", noteDocument{paragraph: "14 0 R", section: "16 0 R", reference: "/C /Blk " + ownInline, note: ownBlock}, nil, nil},
		{"reference outside its paragraph", noteDocument{section: "14 0 R 16 0 R", note: ownBlock},
			[]string{"reference-element-placement warn /Sect/Reference"},
			map[string][]string{"reference-element-placement": {"with its text, child elements and links", "into that paragraph (P)"}}},
		{"moved into the paragraph", noteDocument{paragraph: "14 0 R", section: "16 0 R", note: ownBlock}, nil, nil},
		{"note is a block in the line", noteDocument{paragraph: "14 0 R 16 0 R", note: ownBlock},
			[]string{"note-element-placement warn /Sect/P/Note", beside},
			map[string][]string{"note-element-placement": {"set its own Placement to Inline", "move the whole Note", "leave the reference mark"}}},
		// Advice that a note is in a paragraph is not about its layout, and stays.
		{"note kept in the line", noteDocument{paragraph: "14 0 R 16 0 R", note: ownInline}, []string{beside}, nil},
		// The advice rules fail these, as the rules for the other elements do in a list.
		{"both directly in a list", noteDocument{section: "20 0 R", list: "14 0 R 16 0 R", note: ownBlock},
			[]string{"note-element-placement fail /Sect/L/Note", "reference-element-placement fail /Sect/L/Reference"},
			map[string][]string{
				"note-element-placement":      {"body (LBody)", "leave the reference mark"},
				"reference-element-placement": {"body (LBody)", "with its text, child elements and links"},
			}},
	} {
		file := writePDF(t, dir, strings.ReplaceAll(tt.name, " ", "-")+".pdf", tt.doc.pdf())
		status, out, _ := check("-format", "json", file)
		report := decodeReport(t, out)
		// The conformance rule about a list cannot tell whether these are items of it.
		// Only that leaves a verdict open here; the advice never does.
		wantStatus, wantVerdict, open := ExitOK, rule.VerdictNoFailuresFound, 0
		if tt.doc.list != "" {
			wantStatus, wantVerdict, open = ExitIncomplete, rule.VerdictIncomplete, 1
		}
		if status != wantStatus || report.Verdict != wantVerdict || report.Summary.Conformance.Items.Failed != 0 || report.Summary.Conformance.Rules.Undecided != open {
			t.Fatalf("%s: exit %d, %s\n%s", tt.name, status, report.Verdict, out)
		}
		if tt.doc.list != "" {
			allowed, _, _ := check("-allow-incomplete", file)
			asked, _, _ := check("-allow-incomplete", "-fail-on", "quality", file)
			if allowed != ExitOK || asked != ExitFindings || !strings.Contains(out, `"rule_id":"l-element-placement","outcome":"undecided"`) {
				t.Errorf("%s: exit %d with the list allowed, %d on quality\n%s", tt.name, allowed, asked, out)
			}
		}
		var got []string
		for _, f := range report.Findings {
			if !slices.Contains(related, f.RuleID) {
				continue
			}
			path := strings.TrimPrefix(strings.ReplaceAll(f.Location.StructPath, "[1]", ""), "/Document")
			got = append(got, fmt.Sprintf("%s %s %s", f.RuleID, f.Outcome, path))
			parts := tt.says[f.RuleID]
			if parts == nil {
				continue
			}
			_, shownOut, _ := show(file, f.ID, "-format", "json")
			shown := decodeShown(t, shownOut)
			if shown.Finding == nil || shown.Guidance == nil {
				t.Fatalf("show: %s", shownOut)
			}
			for _, part := range parts {
				if !strings.Contains(shown.Finding.Message, part) {
					t.Errorf("%s: show %s: no %q in %q", tt.name, f.RuleID, part, shown.Finding.Message)
				}
			}
			var explained, log bytes.Buffer
			if code := runExplain([]string{f.RuleID}, &explained, &log); code != ExitOK {
				t.Fatalf("explain %s: %d %s", f.RuleID, code, log.String())
			}
			_, fix, found := strings.Cut(explained.String(), "Fix: ")
			if !found || !strings.Contains(fix, keeps[f.RuleID]) || !strings.Contains(shown.Guidance.Remediation, keeps[f.RuleID]) {
				t.Errorf("%s: explain %s: %s", tt.name, f.RuleID, explained.String())
			}
			_, text, _ := check(file)
			if !strings.Contains(text, "["+f.RuleID+"]") {
				t.Errorf("%s: check: no %s in %q", tt.name, f.RuleID, text)
			}
			status, out, _ = check("-format", "json", "-no-text", file)
			same := false
			for _, g := range decodeReport(t, out).Findings {
				same = same || g.ID == f.ID && g.RuleID == f.RuleID
			}
			if status != wantStatus || !same {
				t.Errorf("%s: -no-text: exit %d, no finding %s of %s", tt.name, status, f.ID, f.RuleID)
			}
		}
		slices.Sort(got)
		slices.Sort(tt.want)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
