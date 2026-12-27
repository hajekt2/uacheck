package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// An inline element that is directly in a list may be a block, such as by a class. So the
// advice must not send every one of them into a paragraph.
func TestAdviceForInlineElementInList(t *testing.T) {
	needsSafeInput(t)
	types := []string{"BibEntry", "Code", "Quote", "Span"}
	kids := ""
	for _, name := range types {
		kids += "<< /S /" + name + " /C /B >> "
	}
	path := writePDF(t, t.TempDir(), "list.pdf", pdftest.Tagged("/ClassMap << /B << /O /Layout /Placement /Block >> >> "+
		"/K << /S /Document /K [ << /S /L /K ["+kids+"<< /S /LI /K << /S /LBody >> >>] >> ] >>", []string{""}))

	// What the advice has to tell apart. It names no change of the layout itself.
	wanted := []string{"body (LBody)", "inline text", "paragraph (P)", "laid out as a block directly into a grouping element"}
	says := func(where, text string) {
		t.Helper()
		for _, part := range wanted {
			if !strings.Contains(text, part) {
				t.Errorf("%s: no %q in %q", where, part, text)
			}
		}
	}
	fixes := func(where, text string) {
		t.Helper()
		says(where, text)
		if strings.Contains(text, "Placement") || strings.Contains(text, "class") {
			t.Errorf("%s: the repair changes the layout: %q", where, text)
		}
	}

	_, text, _ := check(path)
	_, report, _ := check("-format", "json", path)
	findings := decodeReport(t, report).Findings
	for _, name := range types {
		id := strings.ToLower(name) + "-element-placement"
		_, rest, found := strings.Cut(text, "["+id+"]\n")
		lines := strings.SplitAfter(rest, "\n")
		if !found || len(lines) < 2 {
			t.Fatalf("check: no advice of %s in %q", id, text)
		}
		says("check "+name+" finding", lines[0])
		fixes("check "+name+" repair", lines[1])

		i := slices.IndexFunc(findings, func(f rule.Finding) bool { return f.RuleID == id })
		if i < 0 {
			t.Fatalf("no finding of %s: %s", id, report)
		}
		_, out, _ := show(path, findings[i].ID, "-format", "json")
		shown := decodeShown(t, out)
		if shown.Finding == nil || shown.Guidance == nil {
			t.Fatalf("show: %s", out)
		}
		says("show "+name+" finding", shown.Finding.Message)
		fixes("show "+name+" repair", shown.Guidance.Remediation)

		var explained, log bytes.Buffer
		if code := runExplain([]string{id}, &explained, &log); code != ExitOK {
			t.Fatalf("explain %s: %d %s", id, code, log.String())
		}
		_, fix, found := strings.Cut(explained.String(), "Fix: ")
		if !found {
			t.Fatalf("explain: %s", explained.String())
		}
		fix, _, _ = strings.Cut(fix, "\n")
		fixes("explain "+name, fix)
	}
}

// Deleting the Placement of a block in a line may leave the one of its class. So the
// advice names the value to set, and changes neither the class nor other elements.
func TestAdviceForBlockInLine(t *testing.T) {
	needsSafeInput(t)
	path := writePDF(t, t.TempDir(), "line.pdf", pdftest.Tagged("/ClassMap << /B << /O /Layout /Placement /Block >> >> "+
		"/K << /S /Document /K << /S /P /K << /S /Span /C /B /A << /O /Layout /Placement /Block >> >> >> >>", []string{""}))

	says := func(where, text string) {
		t.Helper()
		for _, part := range []string{"set its own Placement to Inline", "overrides any class setting", "move it out of the line into a grouping element"} {
			if !strings.Contains(text, part) {
				t.Errorf("%s: no %q in %q", where, part, text)
			}
		}
		if strings.Contains(text, "Remove") || strings.Contains(text, "delete") {
			t.Errorf("%s: deleting the setting is not a repair: %q", where, text)
		}
	}
	_, text, _ := check(path)
	_, rest, found := strings.Cut(text, "[span-element-placement]\n")
	if !found {
		t.Fatalf("check: no advice in %q", text)
	}
	finding, _, _ := strings.Cut(rest, "\n")
	says("check", finding)

	_, report, _ := check("-format", "json", path)
	findings := decodeReport(t, report).Findings
	i := slices.IndexFunc(findings, func(f rule.Finding) bool { return f.RuleID == "span-element-placement" })
	if i < 0 {
		t.Fatalf("no finding: %s", report)
	}
	_, out, _ := show(path, findings[i].ID, "-format", "json")
	shown := decodeShown(t, out)
	if shown.Finding == nil {
		t.Fatalf("show: %s", out)
	}
	says("show", shown.Finding.Message)
}

// Each badly placed heading and index is named on its own and can be shown. The advice
// keeps the tag, does not change the verdict or the default exit code, and the repaired
// file has none of it.
func TestAdviceForHeadingsAndIndex(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	levels := []string{"H1", "H2", "H3", "H4", "H5", "H6"}
	for _, name := range []string{"H", "H1", "H2", "H3", "H4", "H5", "H6", "Index"} {
		id := strings.ToLower(name) + "-element-placement"
		// The levels above keep the numbered headings in order.
		before := ""
		for _, level := range levels[:max(slices.Index(levels, name), 0)] {
			before += "<< /S /" + level + " >> "
		}
		file := func(file, parent string) string {
			kid := "<< /S /" + parent + " /K << /S /" + name + " >> >> "
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [" + before + kid + kid + "11 0 R 12 0 R] >>"
			return writePDF(t, dir, name+file, pdftest.SerializeWithInfo(objects, 14))
		}
		advice := func(path string, args ...string) (int, []rule.Finding) {
			t.Helper()
			status, out, _ := check(append(args, "-format", "json", path)...)
			report := decodeReport(t, out)
			if report.Verdict != rule.VerdictNoFailuresFound {
				t.Errorf("%s: verdict %s", id, report.Verdict)
			}
			return status, slices.DeleteFunc(report.Findings, func(f rule.Finding) bool { return f.RuleID != id })
		}

		bad := file("bad.pdf", "P")
		status, findings := advice(bad)
		if status != ExitOK || len(findings) != 2 || findings[0].ID == findings[1].ID {
			t.Fatalf("%s: exit %d, %+v", id, status, findings)
		}
		if status, _ := advice(bad, "-fail-on", "quality"); status != ExitFindings {
			t.Errorf("%s: exit %d with -fail-on quality", id, status)
		}
		_, again := advice(bad)
		for i, f := range findings {
			if f.ID != again[i].ID || f.Outcome != rule.OutcomeWarn || !strings.HasSuffix(f.Location.StructPath, "/"+name+"[1]") {
				t.Errorf("%s: %+v", id, f)
			}
			_, out, _ := show(bad, f.ID, "-format", "json")
			shown := decodeShown(t, out)
			if shown.Finding == nil || shown.Guidance == nil {
				t.Fatalf("show: %s", out)
			}
			if !strings.Contains(shown.Finding.Message, "keep its") || !strings.Contains(shown.Guidance.Remediation, "Keep its "+name+" tag.") {
				t.Errorf("%s: the repair does not keep the tag: %q %q", id, shown.Finding.Message, shown.Guidance.Remediation)
			}
		}
		if _, findings := advice(file("good.pdf", "Sect")); len(findings) != 0 {
			t.Errorf("%s after the repair: %+v", id, findings)
		}
	}
}
