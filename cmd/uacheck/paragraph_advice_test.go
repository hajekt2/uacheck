package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// paragraphFile builds a tree with correct parent links. The objects from 7 on are the
// Document, its paragraph, heading, list, list item, list body and note, and then one P
// for each entry of in, which is the object that lists it. These and the paragraph have
// a text of their own.
func paragraphFile(in []int) []byte {
	types := []string{"Document", "P", "H1", "L", "LI", "LBody", "Note"}
	parents := []int{3, 7, 7, 7, 10, 11, 7}
	content := ""
	text := func(mcid int, words string) {
		content += fmt.Sprintf("/P << /MCID %d >> BDC BT /F 12 Tf 10 %d Td (%s) Tj ET EMC ", mcid, 180-20*mcid, words)
	}
	text(0, "Lead")
	for i, parent := range in {
		types, parents = append(types, "P"), append(parents, parent)
		text(i+1, fmt.Sprintf("Text %d", i))
	}
	var objects []string
	for i, name := range types {
		kids := ""
		for j, parent := range parents {
			if parent == 7+i {
				kids += fmt.Sprintf("%d 0 R ", 7+j)
			}
		}
		switch first := len(types) - len(in); {
		case i == 1:
			kids = "0 " + kids
		case i >= first:
			kids += fmt.Sprint(i - first + 1)
		}
		objects = append(objects, fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R /Pg 5 0 R /K [%s] >>", name, parents[i], kids))
	}
	return pdftest.Tagged("/K 7 0 R", []string{content}, objects...)
}

// Each misplaced P has its own finding with an ID that a repair of another does not
// change, and the advice keeps it a paragraph.
func TestAdviceForParagraphRepair(t *testing.T) {
	needsSafeInput(t)
	const id = "p-element-placement"
	dir := t.TempDir()
	findings := func(name string, in []int) (string, map[string]string) {
		t.Helper()
		path := writePDF(t, dir, name, paragraphFile(in))
		_, report, _ := check("-format", "json", path)
		at := map[string]string{}
		all := decodeReport(t, report).Findings
		for _, f := range slices.DeleteFunc(all, func(f rule.Finding) bool { return f.RuleID != id }) {
			if f.IDMayMove {
				t.Errorf("%s: the ID of %s may move", name, f.Location.StructPath)
			}
			at[f.Location.Text] = f.ID
		}
		return path, at
	}

	// In the paragraph, the heading and the list, and three that are right: in the
	// Document, the list body and the note.
	broken := []int{8, 9, 10, 7, 12, 13}
	path, before := findings("broken.pdf", broken)
	if len(before) != 3 {
		t.Fatalf("findings: %v", before)
	}
	_, text, _ := check(path)
	if !strings.Contains(text, "["+id+"]") {
		t.Fatalf("check: %s", text)
	}
	for where, finding := range before {
		_, out, _ := show(path, finding, "-format", "json")
		shown := decodeShown(t, out)
		if shown.Finding == nil || shown.Guidance == nil || shown.Finding.Location.Text != where {
			t.Fatalf("show %s: %s", where, out)
		}
		for _, advice := range []string{shown.Finding.Message, shown.Guidance.Remediation} {
			if strings.Contains(advice, "into a paragraph") || strings.Contains(advice, "into a P") || strings.Contains(advice, "into a Span") || strings.Contains(advice, "use a Span") {
				t.Errorf("%s: the repair does not keep a paragraph: %q", where, advice)
			}
		}
		if !strings.Contains(shown.Guidance.Remediation, "A separate paragraph stays tagged as P") {
			t.Errorf("%s: %q", where, shown.Guidance.Remediation)
		}
	}

	// The one in the paragraph moves to the Document.
	_, after := findings("one.pdf", []int{7, 9, 10, 7, 12, 13})
	if len(after) != 2 {
		t.Fatalf("after one repair: %v", after)
	}
	for where, finding := range after {
		if before[where] != finding {
			t.Errorf("%s: the ID changed from %q to %q", where, before[where], finding)
		}
	}

	// All of them are in the Document or the list body.
	path, after = findings("repaired.pdf", []int{7, 7, 12, 7, 12, 13})
	if _, report, _ := check("-format", "json", path); len(after) != 0 {
		t.Errorf("repaired: %v %s", after, report)
	}
}

// The advice on a P in a link must not lead to the linked text leaving its link. The
// finding and the repair say so in check, show and explain.
func TestAdviceForParagraphInLink(t *testing.T) {
	needsSafeInput(t)
	const id = "p-element-placement"
	path := writePDF(t, t.TempDir(), "link.pdf", pdftest.Tagged("/K << /S /Document /K << /S /Sect /K << /S /Link /K << /S /P >> >> >> >>", []string{""}))

	says := func(where, text string, parts ...string) {
		t.Helper()
		for _, part := range append(parts, "only the P out of", "annotation", "never a P inside a P", "Link's own Placement to Block") {
			if !strings.Contains(text, part) {
				t.Errorf("%s: no %q in %q", where, part, text)
			}
		}
	}
	_, text, _ := check(path)
	_, rest, found := strings.Cut(text, "["+id+"]\n")
	lines := strings.SplitAfter(rest, "\n")
	if !found || len(lines) < 2 {
		t.Fatalf("check: %q", text)
	}
	running := []string{"that already holds", "only if there is none", "unlinked text"}
	says("check finding", lines[0], append(running, "Do not move only", "together under the Link", "P > Link")...)
	says("check repair", lines[1], append(running, "Never move only", "P > Link > Span")...)
	if strings.Contains(lines[0], "move it out of that line") {
		t.Errorf("check finding: %q", lines[0])
	}

	_, report, _ := check("-format", "json", path)
	findings := decodeReport(t, report).Findings
	i := slices.IndexFunc(findings, func(f rule.Finding) bool { return f.RuleID == id })
	if i < 0 {
		t.Fatalf("no finding: %s", report)
	}
	_, out, _ := show(path, findings[i].ID, "-format", "json")
	shown := decodeShown(t, out)
	if shown.Finding == nil || shown.Guidance == nil {
		t.Fatalf("show: %s", out)
	}
	says("show finding", shown.Finding.Message, append(running, "Do not move only")...)
	says("show repair", shown.Guidance.Remediation, append(running, "Never move only")...)

	var explained, log bytes.Buffer
	if code := runExplain([]string{id}, &explained, &log); code != ExitOK {
		t.Fatalf("explain: %d %s", code, log.String())
	}
	_, fix, found := strings.Cut(explained.String(), "Fix: ")
	if !found {
		t.Fatalf("explain: %s", explained.String())
	}
	fix, _, _ = strings.Cut(fix, "\n")
	says("explain", fix, append(running, "Never move only", "A separate paragraph", "but only if any linked or annotated text", "under Link or Annot")...)
}

// The advice on a P further down in a line names the only element that Block helps on.
func TestAdviceForNestedParagraphInLine(t *testing.T) {
	needsSafeInput(t)
	const id = "p-element-placement"
	path := writePDF(t, t.TempDir(), "nested.pdf", pdftest.Tagged("/K << /S /Document /K << /S /Sect /K << /S /Link /K << /S /Span /K << /S /P >> >> >> >> >>", []string{""}))

	says := func(where, text string) {
		t.Helper()
		for _, part := range []string{
			"P > Link > Span", "together under the Link", "unlinked text outside it", "that already holds the line",
			"never a P inside a P", "separate paragraph", "under Link or Annot", "only on the inline element that directly contains",
			"NonStruct does not count", "stands on its own among blocks, not inside a line of text",
		} {
			if !strings.Contains(text, part) {
				t.Errorf("%s: no %q in %q", where, part, text)
			}
		}
		if strings.Contains(text, "a link in a section") {
			t.Errorf("%s: %q", where, text)
		}
	}
	_, text, _ := check(path)
	_, rest, found := strings.Cut(text, "["+id+"]\n")
	lines := strings.SplitAfter(rest, "\n")
	if !found || len(lines) < 2 {
		t.Fatalf("check: %q", text)
	}
	says("check finding", lines[0])
	says("check repair", lines[1])

	_, report, _ := check("-format", "json", path)
	findings := decodeReport(t, report).Findings
	i := slices.IndexFunc(findings, func(f rule.Finding) bool { return f.RuleID == id })
	if i < 0 {
		t.Fatalf("no finding: %s", report)
	}
	_, out, _ := show(path, findings[i].ID, "-format", "json")
	shown := decodeShown(t, out)
	if shown.Finding == nil || shown.Guidance == nil {
		t.Fatalf("show: %s", out)
	}
	says("show finding", shown.Finding.Message)
	says("show repair", shown.Guidance.Remediation)

	var explained, log bytes.Buffer
	if code := runExplain([]string{id}, &explained, &log); code != ExitOK {
		t.Fatalf("explain: %d %s", code, log.String())
	}
	_, fix, found := strings.Cut(explained.String(), "Fix: ")
	if !found {
		t.Fatalf("explain: %s", explained.String())
	}
	fix, _, _ = strings.Cut(fix, "\n")
	says("explain", fix)
}
