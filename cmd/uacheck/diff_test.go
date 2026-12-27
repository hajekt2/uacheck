package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/diff"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// compare runs the command and returns its exit code and both outputs.
func compare(args ...string) (code int, stdout, stderr string) {
	var out, log bytes.Buffer
	code = runDiff(args, &out, &log, testInvocation)
	return code, out.String(), log.String()
}

type comparison struct {
	diff.Head
	Files    []diff.File
	Summary  diff.Summary
	Complete bool
}

func decodeDiff(t *testing.T, out string) comparison {
	t.Helper()
	var c comparison
	if err := json.Unmarshal([]byte(out), &c); err != nil || c.SchemaVersion != diff.SchemaVersion || strings.Count(out, "\n") != 1 {
		t.Fatalf("not one line with a comparison: %v\n%s", err, out)
	}
	return c
}

// invoice is a tagged document with four headings, a figure and paragraphs. Its verdict is
// no_failures_found. The objects are written in the order of the names, and refer to each
// other by @name, so another order gives a file that differs in its object numbers only.
func invoice(order []string, changes ...string) []byte {
	root := fmt.Sprintf("/Root %d 0 R", slices.Index(order, "catalog")+1)
	return bytes.Replace(pdftest.Serialize(invoiceObjects(order, changes...)), []byte("/Root 1 0 R"), []byte(root), 1)
}

func invoiceObjects(order []string, changes ...string) []string {
	mark := func(mcid, size, y int, text string) string {
		return fmt.Sprintf("/Item << /MCID %d >> BDC BT /F %d Tf 20 %d Td (%s) Tj ET EMC\n", mcid, size, y, text)
	}
	element := func(kind string, mcid int, more string) string {
		return fmt.Sprintf("<< /Type /StructElem /S /%s /P @document /Pg @page /K %d %s>>", kind, mcid, more)
	}
	objects := map[string]string{
		"catalog":  "<< /Type /Catalog /Pages @pages /StructTreeRoot @root /MarkInfo << /Marked true >> /Metadata @metadata /ViewerPreferences << /DisplayDocTitle true >> /Lang (en-GB) >>",
		"pages":    "<< /Type /Pages /Kids [@page] /Count 1 >>",
		"page":     "<< /Type /Page /Parent @pages /MediaBox [0 0 300 300] /Contents @content /Resources << /Font << /F @font >> >> /StructParents 0 /Tabs /S >>",
		"content":  pdftest.Stream("", mark(0, 18, 270, "Invoice")+mark(1, 14, 240, "Services")+mark(2, 10, 220, "Repair of a door.")+mark(3, 14, 190, "Payment terms")+mark(4, 10, 170, "Pay within ten days.")+mark(5, 14, 140, "Contact")+"/Item << /MCID 6 >> BDC 0 0 1 rg 20 20 40 40 re f EMC\n"),
		"font":     "<< /Type /Font /Subtype /Type1 /BaseFont /Sample /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor @descriptor /Encoding /WinAnsiEncoding >>",
		"metadata": pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
		"root":     "<< /Type /StructTreeRoot /K [@document] /ParentTree @parents /ParentTreeNextKey 1 >>",
		"parents":  "<< /Nums [0 [@h1 @services @p1 @payment @p2 @contact @figure]] >>",
		"document": "<< /Type /StructElem /S /Document /P @root /K [@h1 @services @p1 @payment @p2 @contact @figure] >>",
		"h1":       element("H1", 0, ""), "services": element("H2", 1, ""), "p1": element("P", 2, ""), "payment": element("H2", 3, ""),
		"p2": element("P", 4, ""), "contact": element("H2", 5, ""),
		"figure":     element("Figure", 6, "/Alt (Blue square) /A << /O /Layout /BBox [20 20 60 60] /Placement /Block >> "),
		"descriptor": "<< /Type /FontDescriptor /FontName /Sample /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile @program >>",
		"program":    pdftest.Stream("", pdftest.ASCIIType1Program()),
	}
	for i := 0; i < len(changes); i += 3 { // Object, old and new text.
		if !strings.Contains(objects[changes[i]], changes[i+1]) {
			panic("nothing to change in " + changes[i])
		}
		objects[changes[i]] = strings.Replace(objects[changes[i]], changes[i+1], changes[i+2], 1)
	}
	reference := regexp.MustCompile(`@[a-z0-9]+`)
	var bodies []string
	for _, name := range order {
		bodies = append(bodies, reference.ReplaceAllStringFunc(objects[name], func(name string) string {
			return strconv.Itoa(slices.Index(order, name[1:])+1) + " 0 R"
		}))
	}
	if len(order) != len(objects) {
		panic("the order lacks an object")
	}
	return bodies
}

var usualOrder = strings.Fields("catalog pages page content font metadata root parents document h1 services p1 payment p2 contact figure descriptor program")

// saveReport checks a file or directory as the help says and saves the output.
func saveReport(t *testing.T, name, path string, flags ...string) string {
	t.Helper()
	format := strings.TrimPrefix(filepath.Ext(name), ".")
	_, out, log := check(append([]string{"-format", format, "-rules", "-limit", "0", path}, flags...)...)
	if log != "" {
		t.Fatal(log)
	}
	return writePDF(t, t.TempDir(), name, []byte(out))
}

// A heading that becomes a paragraph changes nothing on the page: the two files differ only
// in the type of a structure element.
func TestDiffFindsLostHeading(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	before := writePDF(t, dir, "before/invoice.pdf", invoice(usualOrder))
	one := invoice(usualOrder, "payment", "/S /H2", "/S /P ")
	all := invoice(usualOrder, "payment", "/S /H2", "/S /P ", "h1", "/S /H1", "/S /P ", "services", "/S /H2", "/S /P ", "contact", "/S /H2", "/S /P ")
	for name, tt := range map[string]struct {
		data []byte
		lost []report.Heading
	}{
		"one": {one, []report.Heading{{Level: "H2", Text: "Payment terms", Page: 1}}},
		"all": {all, []report.Heading{{Level: "H1", Text: "Invoice", Page: 1}, {Level: "H2", Text: "Services", Page: 1}, {Level: "H2", Text: "Payment terms", Page: 1}, {Level: "H2", Text: "Contact", Page: 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			if same := regexp.MustCompile(`/S /(H[12]|P )`); !bytes.Equal(same.ReplaceAll(tt.data, nil), same.ReplaceAll(invoice(usualOrder), nil)) {
				t.Fatal("the files differ in more than the types")
			}
			now := writePDF(t, dir, name+"/invoice.pdf", tt.data)
			withoutText := slices.Clone(tt.lost)
			for i := range withoutText {
				withoutText[i].Text = ""
			}
			for _, pair := range []struct {
				name string
				args []string
				lost []report.Heading
				// unsure is 1 when the headings that are left may be other ones.
				unsure int
			}{
				{"PDF", []string{before, now}, tt.lost, 0},
				{"PDF without text", []string{"-no-text", before, now}, withoutText, 0},
				{"PDF, incomplete allowed", []string{"-allow-incomplete", before, now}, tt.lost, 0},
				{"directories", []string{filepath.Dir(before), filepath.Dir(now)}, tt.lost, 0},
				{"JSON", []string{saveReport(t, "a.json", before), saveReport(t, "b.json", now)}, tt.lost, 0},
				{"JSONL", []string{saveReport(t, "a.jsonl", filepath.Dir(before)), saveReport(t, "b.jsonl", filepath.Dir(now))}, tt.lost, 0},
				{"JSON without text", []string{saveReport(t, "a.json", before, "-no-text"), saveReport(t, "b.json", now)}, withoutText, min(1, 4-len(tt.lost))},
				{"JSON without text, incomplete allowed", []string{"-allow-incomplete", saveReport(t, "a.json", before, "-no-text"), saveReport(t, "b.json", now)}, withoutText, min(1, 4-len(tt.lost))},
			} {
				code, out, log := compare(append(pair.args, "-format", "json")...)
				c := decodeDiff(t, out)
				if code != ExitFindings || log != "" || len(c.Files) != 1 {
					t.Fatalf("%s: exit %d, stderr %q\n%s", pair.name, code, log, out)
				}
				f := c.Files[0]
				if f.Status != diff.Regressed || !slices.Equal(f.Regressions, []string{diff.LostHeading}) || len(f.Uncertainties) != pair.unsure || f.Structure.HeadingsLost != len(pair.lost) {
					t.Errorf("%s: %s", pair.name, out)
				}
				// Without text, which heading of the level it was is not known.
				same := func(a, b report.Heading) bool { return a.Level == b.Level && a.Text == b.Text }
				if !slices.EqualFunc(f.Structure.LostHeadings, pair.lost, same) {
					t.Errorf("%s: lost %+v, want %+v", pair.name, f.Structure.LostHeadings, pair.lost)
				}
				code, text, log := compare(pair.args...)
				if code != ExitFindings || log != "" || !strings.Contains(text, "\nLOST HEADINGS\n  - "+pair.lost[0].Level+", page 1") {
					t.Errorf("%s: exit %d, stderr %q\n%s", pair.name, code, log, text)
				}
			}
			// The numbers alone show the loss too, in reports that list no heading.
			short := func(path string) string {
				_, out, _ := check("-format", "json", path)
				return writePDF(t, t.TempDir(), "short.json", []byte(out))
			}
			if code, text, _ := compare(short(before), short(now)); code != ExitFindings || !strings.Contains(text, "A report does not say which.") {
				t.Errorf("short reports: exit %d\n%s", code, text)
			}
		})
	}
}

// What the reports do not show is never a pass: neither the text of the headings, nor the
// list of them, nor every failure. Of the same bytes nothing can be lost.
func TestDiffWithLessThanEverything(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	save := func(path string, flags ...string) string {
		t.Helper()
		_, out, log := check(append([]string{"-format", "json", path}, flags...)...)
		if log != "" {
			t.Fatal(log)
		}
		return writePDF(t, t.TempDir(), "report.json", []byte(out))
	}
	full := []string{"-rules", "-limit", "0"}
	noText := append([]string{"-no-text"}, full...)
	before := writePDF(t, dir, "before.pdf", invoice(usualOrder))
	// One heading is a paragraph now, and a paragraph is a heading: as many as before.
	swapped := writePDF(t, dir, "swapped.pdf", invoice(usualOrder, "services", "/S /H2", "/S /P ", "p1", "/S /P ", "/S /H2"))
	level := writePDF(t, dir, "level.pdf", invoice(usualOrder, "contact", "/S /H2", "/S /P ", "p2", "/S /P ", "/S /H3"))
	// The font does not say which characters the codes of this heading are.
	hidden := []string{"page", "/F @font", "/F @font /G << /Type /Font /Subtype /Type1 /BaseFont /Other /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor @descriptor >>"}
	unreadable := func(name string, more ...string) string {
		return writePDF(t, dir, name, unreadableServices(append(slices.Clone(hidden), more...)...))
	}
	textless := unreadable("textless.pdf")
	textlessSwapped := unreadable("textless-swapped.pdf", "services", "/S /H2", "/S /P ", "p1", "/S /P ", "/S /H2")
	moved := writePDF(t, dir, "moved.pdf", invoice([]string{"pages", "catalog", "page", "content", "font", "metadata", "root", "parents", "document", "h1", "services", "p1", "payment", "p2", "contact", "figure", "descriptor", "program"}))

	for _, tt := range []struct {
		name, before, now, want, warning string
	}{
		{"no text, another heading of the level", save(before, noText...), save(swapped, noText...), diff.HeadingNotAssessed, "heading-text-not-compared"},
		{"no text, another heading and level", save(before, noText...), save(level, noText...), diff.HeadingNotAssessed, "heading-text-not-compared"},
		{"no text, only other object numbers", save(before, noText...), save(moved, noText...), diff.HeadingNotAssessed, "heading-text-not-compared"},
		{"no text, the same file", save(before, noText...), save(before, noText...), "", "heading-text-not-compared"},
		{"text not readable", textless, unreadable("other.pdf", "metadata", "", " "), diff.HeadingNotAssessed, "heading-text-unreadable"},
		{"text not readable, another heading", textless, textlessSwapped, diff.HeadingNotAssessed, "heading-text-unreadable"},
		{"text not readable, the same file", textless, textless, "", ""},
		{"no list of headings", save(before), save(swapped), diff.HeadingsNotCompared, "baseline-incomplete candidate-incomplete headings-not-listed"},
		{"no list in the baseline", save(before), save(swapped, full...), diff.HeadingsNotCompared, "baseline-incomplete headings-not-listed"},
		{"no list in the candidate", save(before, full...), save(swapped), diff.HeadingsNotCompared, "candidate-incomplete headings-not-listed"},
		{"no list, the same file", save(before), save(before), "", "baseline-incomplete candidate-incomplete headings-not-listed"},
	} {
		code, out, log := compare("-format", "json", tt.before, tt.now)
		f := decodeDiff(t, out).Files[0]
		var warnings []string
		for _, w := range f.Warnings {
			warnings = append(warnings, w.Code)
		}
		want := map[bool]int{true: ExitOK, false: ExitIncomplete}[tt.want == ""]
		if code != want || log != "" || strings.Join(f.Uncertainties, " ") != tt.want || len(f.Regressions) != 0 || strings.Join(warnings, " ") != tt.warning {
			t.Errorf("%s: exit %d, %q, warnings %q, stderr %q\n%s", tt.name, code, f.Uncertainties, warnings, log, out)
		}
		if code, _, _ := compare("-allow-incomplete", tt.before, tt.now); code != ExitOK {
			t.Errorf("%s, allowed: exit %d", tt.name, code)
		}
	}

	// Two figures without the entry, and the report keeps one: the other can be any.
	failing := func(name, extra string) string {
		return writePDF(t, dir, name, invoice(usualOrder, "figure", "/Alt (Blue square) ", "", "document", "@figure", extra+" @figure << /S /Figure /Pg @page >>"))
	}
	code, out, _ := compare("-format", "json", save(failing("one.pdf", ""), "-rules", "-limit", "1"), save(failing("two.pdf", "<< /S /P >>"), "-rules", "-limit", "1"))
	if f := decodeDiff(t, out).Files[0]; code != ExitIncomplete || !slices.Equal(f.Uncertainties, []string{diff.FindingsLeftOut}) {
		t.Errorf("failures left out: exit %d\n%s", code, out)
	}
}

// unreadableServices is the invoice with the second heading in the font G.
func unreadableServices(changes ...string) []byte {
	const text = "/F 14 Tf 20 240 Td (Services)"
	return bytes.Replace(invoice(usualOrder, changes...), []byte(text), []byte("/G"+text[2:]), 1)
}

// When one item is decided and another one is not any more, the rule has as many open ones.
func TestDiffFindsAnotherUndecidedItem(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	const second = "@figure << /S /Figure /Pg @page /Alt (Other) /ActualText (Other) >>"
	first := writePDF(t, dir, "first.pdf", invoice(usualOrder, "figure", "/Alt (Blue square) ", "/Alt 7 ", "document", "@figure", second))
	other := writePDF(t, dir, "other.pdf", invoice(usualOrder, "document", "@figure", strings.Replace(second, "(Other)", "7", 1)))
	code, out, _ := compare("-format", "json", first, other)
	f := decodeDiff(t, out).Files[0]
	if code != ExitIncomplete || !slices.Contains(f.Uncertainties, diff.RuleUndecided) || len(f.Findings.Undecided.New) == 0 {
		t.Errorf("exit %d\n%s", code, out)
	}
	for _, r := range f.Rules {
		if r.Change == diff.RuleBecameOpen {
			t.Errorf("a rule has more open than before, so this shows nothing: %+v", r)
		}
	}
	if code, _, _ := compare("-allow-incomplete", first, other); code != ExitOK {
		t.Errorf("allowed: exit %d", code)
	}
}

// Other object numbers, another order in the file and object streams are no change.
func TestDiffIgnoresObjectNumbers(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	// It has findings of every kind, and equal elements, whose IDs depend on their order.
	defects := []string{"figure", "/Alt (Blue square) ", "", "p1", "/S /P ", "/S /P /Alt 1 ", "h1", "/S /H1", "/S /H3", "document", "@h1", "@h1 << /S /P >> << /S /P >>"}
	for name, changes := range map[string][]string{"good": nil, "defects": defects} {
		t.Run(name, func(t *testing.T) {
			first := invoice(usualOrder, changes...)
			before := writePDF(t, dir, name+"/a.pdf", first)
			shuffled := slices.Clone(usualOrder)
			slices.Reverse(shuffled)
			shuffled[2], shuffled[9] = shuffled[9], shuffled[2]
			now := writePDF(t, dir, name+"/b.pdf", invoice(shuffled, changes...))
			// An object stream can hold everything but the streams.
			var small []int
			for i, name := range usualOrder {
				if name != "content" && name != "metadata" && name != "program" {
					small = append(small, i+1)
				}
			}
			packed := writePDF(t, dir, name+"/c.pdf", pdftest.CompressedDocument(invoiceObjects(usualOrder, changes...), small...))
			for _, args := range [][]string{{before, now}, {before, packed}, {saveReport(t, "a.json", before), saveReport(t, "b.json", now)}} {
				code, out, log := compare(append(args, "-format", "json", "-fail-on", "quality")...)
				c := decodeDiff(t, out)
				if code != ExitOK || log != "" || c.Summary.Files.Unchanged != 1 {
					t.Fatalf("exit %d, stderr %q\n%s", code, log, out)
				}
				f := c.Files[0]
				if f.Baseline.SHA256 == f.Candidate.SHA256 {
					t.Error("the files are the same")
				}
				if f.Structure != nil || len(f.Rules)+len(f.Warnings) != 0 || f.NotChecked != nil {
					t.Errorf("changes: %s", out)
				}
				found := 0
				for _, n := range []diff.GroupCounts{c.Summary.Conformance, c.Summary.Quality, c.Summary.Review, c.Summary.Undecided} {
					if n.New+n.Resolved+n.Uncertain != 0 {
						t.Errorf("findings: %s", out)
					}
					found += n.Unchanged
				}
				if (found >= 4) != (changes != nil) {
					t.Errorf("%d findings: %s", found, out)
				}
			}
			if _, out, _ := check("-format", "json", before); (decodeReport(t, out).Verdict == rule.VerdictNoFailuresFound) != (changes == nil) {
				t.Errorf("verdict: %s", out)
			}
		})
	}
}

// A failure that the new check could not look for is never resolved.
func TestDiffNeverResolvesWhatWasNotAssessed(t *testing.T) {
	needsSafeInput(t)
	const id = "figure-alternative-text"
	dir := t.TempDir()
	before := writePDF(t, dir, "before.pdf", invoice(usualOrder, "figure", "/Alt (Blue square) ", ""))
	// The Alt entry has the wrong type, so what it says is not known.
	undecided := writePDF(t, dir, "undecided.pdf", invoice(usualOrder, "figure", "/Alt (Blue square) ", "/Alt 7 "))
	// A second figure without the entry fails, and only the first is undecided.
	partly := writePDF(t, dir, "partly.pdf", invoice(usualOrder, "figure", "/Alt (Blue square) ", "/Alt 7 ", "document", "@figure", "@figure << /S /Figure >>"))
	repaired := writePDF(t, dir, "repaired.pdf", invoice(usualOrder))

	uncertain := func(name string, code int, want int, out, reason string) diff.File {
		t.Helper()
		f := decodeDiff(t, out).Files[0]
		g := f.Findings.Conformance
		if code != want || len(g.Resolved) != 0 || len(g.Uncertain) != 1 || g.Uncertain[0].RuleID != id || g.Uncertain[0].Reason != reason {
			t.Errorf("%s: exit %d, want %d\n%s", name, code, want, out)
		}
		return f
	}
	for _, args := range [][]string{{before, undecided}, {saveReport(t, "a.json", before), saveReport(t, "b.json", undecided)}} {
		args = append(args, "-format", "json")
		code, out, _ := compare(args...)
		f := uncertain("undecided", code, ExitIncomplete, out, "rule-undecided")
		if f.Status != diff.Uncertain || len(f.Regressions) != 0 || f.Candidate.Verdict != rule.VerdictIncomplete {
			t.Errorf("%s", out)
		}
		if !slices.ContainsFunc(f.Rules, func(r diff.RuleChange) bool { return r.RuleID == id && r.Change == diff.RuleBecameOpen }) {
			t.Errorf("the rule is not named: %+v", f.Rules)
		}
		code, out, _ = compare(append(args, "-allow-incomplete")...)
		uncertain("undecided, allowed", code, ExitOK, out, "rule-undecided")
		if _, text, _ := compare(args[:2]...); !strings.Contains(text, "\nGONE, BUT NOT KNOWN TO BE RESOLVED\n  - conformance fail: page 1, ") || strings.Contains(text, "\nRESOLVED") {
			t.Error(text)
		}
	}
	code, out, _ := compare("-format", "json", before, partly)
	uncertain("partly undecided", code, ExitFindings, out, "rule-partly-undecided")
	if code, out, _ := compare("-allow-incomplete", before, partly); code != ExitFindings {
		t.Errorf("a new failure and something uncertain, allowed: exit %d\n%s", code, out)
	}

	// The same report with a limit leaves the failure out.
	two := invoice(usualOrder, "figure", "/Alt (Blue square) ", "", "document", "@figure", "@p1 @figure << /S /Figure /Pg @page >>")
	full := writePDF(t, dir, "two.pdf", two)
	short := saveReport(t, "short.json", full, "-limit", "1")
	f := decodeReport(t, readText(t, short))
	if f.FindingsTruncated[id][rule.OutcomeFail] != 1 {
		t.Fatalf("not truncated: %+v", f.FindingsTruncated)
	}
	code, out, _ = compare("-format", "json", saveReport(t, "full.json", full), short)
	uncertain("truncated", code, ExitIncomplete, out, "findings-truncated")

	code, out, _ = compare("-format", "json", before, repaired)
	if f := decodeDiff(t, out).Files[0]; code != ExitOK || f.Status != diff.Fixed || len(f.Findings.Conformance.Resolved) != 1 {
		t.Errorf("repaired: exit %d\n%s", code, out)
	}
	if code, out, _ := compare(repaired, before); code != ExitFindings || !strings.Contains(out, ": REGRESSED - 1 new conformance failure\n") {
		t.Errorf("new failure: exit %d\n%s", code, out)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A set of templates, as directories and as saved reports.
func TestDiffOfSets(t *testing.T) {
	needsSafeInput(t)
	good, bad := invoice(usualOrder), invoice(usualOrder, "figure", "/Alt (Blue square) ", "")
	lost := invoice(usualOrder, "payment", "/S /H2", "/S /P ")
	before, now := t.TempDir(), t.TempDir()
	for name, pair := range map[string][2][]byte{
		"same.pdf": {bad, bad}, "sub/lost.pdf": {good, lost}, "sub/failing.pdf": {good, bad}, "fixed.PDF": {bad, good},
		"removed.pdf": {good, nil}, "added.pdf": {nil, good}, "added-bad.pdf": {nil, bad},
	} {
		if pair[0] != nil {
			writePDF(t, before, name, pair[0])
		}
		if pair[1] != nil {
			writePDF(t, now, name, pair[1])
		}
	}
	want := map[string]string{
		"same.pdf": "unchanged [] []", "sub/lost.pdf": "regressed [lost-heading] []", "sub/failing.pdf": "regressed [new-conformance-failure] []", "fixed.PDF": "fixed [] []",
		"removed.pdf": "removed [] [file-removed]", "added.pdf": "added [] []", "added-bad.pdf": "added [new-conformance-failure] []",
	}
	old, saved := saveReport(t, "old.jsonl", before), saveReport(t, "new.jsonl", now)
	for _, args := range [][]string{{before, now}, {before, now, "-jobs", "5"}, {before + "/", now}, {old, saved}} {
		code, out, log := compare(append(args, "-format", "json")...)
		c := decodeDiff(t, out)
		if code != ExitFindings || log != "" || !c.Complete || len(c.Files) != len(want) {
			t.Fatalf("%q: exit %d, stderr %q\n%s", args, code, log, out)
		}
		var names []string
		for _, f := range c.Files {
			names = append(names, f.Path)
			if got := fmt.Sprint(f.Status, " ", f.Regressions, " ", f.Uncertainties); got != want[f.Path] {
				t.Errorf("%q: %s: %s, want %s", args, f.Path, got, want[f.Path])
			}
		}
		if !slices.IsSorted(names) {
			t.Errorf("not in order: %q", names)
		}
		if n := c.Summary.Files; n.Total != 7 || n.Regressed != 2 || n.Fixed != 1 || n.Unchanged != 1 || n.Added != 2 || n.Removed != 1 || c.Summary.HeadingsLost != 1 || c.Summary.Regressions != 3 {
			t.Errorf("%+v", c.Summary)
		}
	}
	code, text, _ := compare(before, now)
	if code != ExitFindings || !strings.HasSuffix(text, "\n7 files: 2 regressed, 0 uncertain, 1 fixed, 0 changed without a regression, 1 unchanged, 2 added, 1 removed, 0 not compared.\n") {
		t.Errorf("exit %d\n%s", code, text)
	}
	// Only a file that is gone.
	if err := os.RemoveAll(filepath.Join(now, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(now, "added-bad.pdf")); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := compare(before, now); code != ExitIncomplete || strings.Count(out, "REMOVED, not in the candidate") != 3 {
		t.Errorf("removed: exit %d\n%s", code, out)
	}
	if code, _, _ := compare("-allow-incomplete", before, now); code != ExitOK {
		t.Errorf("removed and allowed: exit %d", code)
	}
}

func TestDiffRefusesInput(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	good := writePDF(t, dir, "good.pdf", invoice(usualOrder))
	set := filepath.Dir(writePDF(t, dir, "set/good.pdf", invoice(usualOrder)))
	one, many := saveReport(t, "one.json", good), saveReport(t, "many.jsonl", set)
	line := readText(t, one)
	named := func(path string) string { return strings.Replace(line, `"path":"`+good+`"`, `"path":"`+path+`"`, 1) }
	noPDF := writePDF(t, dir, "text.pdf", []byte("text"))
	noResult := saveReport(t, "error.json", noPDF)
	empty := filepath.Join(dir, "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(set, link); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, before, now string
		code              int
		problem           string
	}{
		{"PDF and report", good, one, ExitUsage, "cannot compare a PDF file with a report about one file: "},
		{"directory and PDF", set, good, ExitUsage, "cannot compare a directory with a PDF file: "},
		{"report and set", one, many, ExitUsage, "cannot compare a report about one file with a set of reports: "},
		{"baseline without a result", noResult, one, ExitUsage, "cannot compare: The baseline has no result. The file has no complete PDF header."},
		{"candidate without a result", one, noResult, ExitUsage, "cannot compare: The candidate has no result."},
		{"no such file", filepath.Join(dir, "absent.pdf"), good, ExitUnreadable, "absent.pdf: no such file"},
		{"no such report", one, filepath.Join(dir, "absent.json"), ExitUnreadable, "absent.json: no such file"},
		{"no PDF header", good, noPDF, ExitUnreadable, "cannot compare: The candidate has no result."},
		{"cut report", one, writePDF(t, dir, "cut.json", []byte(line[:len(line)/2])), ExitUnreadable, "report 1 is not JSON"},
		{"other JSON", one, writePDF(t, dir, "other.json", []byte(`{"schema_version":"uacheck-rules-1"}`)), ExitUsage, "not a report of uacheck check"},
		{"impossible number", one, writePDF(t, dir, "negative.json", []byte(strings.Replace(line, `"tables":0`, `"tables":-1`, 1))), ExitUsage, "the structure has a negative count"},
		{"paths that fit in two ways", writePDF(t, dir, "deep.jsonl", []byte(named("old/en/a.pdf"))), writePDF(t, dir, "both.jsonl", []byte(named("new/a.pdf")+named("new/en/a.pdf"))), ExitUsage, "do not tell which files belong together"},
		{"no report", writePDF(t, dir, "none.jsonl", nil), many, ExitUsage, "none.jsonl has no report"},
		{"two for one file", writePDF(t, dir, "twice.jsonl", []byte(line+line)), many, ExitUsage, "two reports about "},
		{"text", writePDF(t, dir, "notes.txt", []byte("text")), good, ExitUsage, "is no PDF file, no directory and no report"},
		{"no PDF file", set, empty, ExitUsage, "no PDF file found under " + empty},
		{"link to a directory", link, set, ExitUnreadable, "must be a regular file"},
	} {
		code, out, log := compare(tt.before, tt.now)
		if code != tt.code || !strings.HasPrefix(log, "uacheck diff: ") || !strings.Contains(log, tt.problem) || strings.Count(log, "\n") != 1 {
			t.Errorf("%s: exit %d, stderr %q", tt.name, code, log)
		}
		if strings.Contains(tt.problem, "no result") != strings.Contains(out, ": NOT COMPARED - ") || out != "" && !strings.Contains(out, "NOT COMPARED") {
			t.Errorf("%s: stdout %q", tt.name, out)
		}
	}
	// A name that says nothing takes the kind of the other one, and a PDF is known by its start.
	for _, pair := range [][2]string{
		{writePDF(t, dir, "artifact", []byte(line)), one}, {writePDF(t, dir, "artifact-of-set", []byte(line)), many}, {writePDF(t, dir, "no-extension", invoice(usualOrder)), good},
	} {
		if code, out, log := compare(pair[0], pair[1]); code != ExitOK || log != "" {
			t.Errorf("%q: exit %d, stderr %q\n%s", pair, code, log, out)
		}
	}
}

// A file without a result does not hide what the others show, and its exit code wins.
func TestDiffOfSetsWithoutResults(t *testing.T) {
	needsSafeInput(t)
	before, now := t.TempDir(), t.TempDir()
	for _, name := range []string{"broken.pdf", "lost.pdf"} {
		writePDF(t, before, name, invoice(usualOrder))
	}
	writePDF(t, now, "lost.pdf", invoice(usualOrder, "payment", "/S /H2", "/S /P "))
	writePDF(t, now, "broken.pdf", invoice(usualOrder)[:300])
	code, out, log := compare("-format", "json", before, now)
	c := decodeDiff(t, out)
	if code != ExitUnreadable || c.Summary.Files.NotCompared != 1 || c.Summary.Files.Regressed != 1 || !strings.Contains(c.Files[0].Problem, "The candidate has no result.") {
		t.Errorf("exit %d, stderr %q\n%s", code, log, out)
	}
	if log == "" {
		t.Error("stderr does not have the detail")
	}
	// The text of a parser can quote the file.
	if _, _, log := compare("-no-text", before, now); log != "" {
		t.Errorf("with -no-text, stderr %q", log)
	}
	if code, _, _ := compare(saveReport(t, "a.jsonl", before), writePDF(t, t.TempDir(), "b.jsonl", []byte(readReports(now)))); code != ExitUsage {
		t.Errorf("saved reports: exit %d", code)
	}

	for name, want := range map[string]int{"stalls.pdf": ExitTimeout, "crashes.pdf": ExitInternal} {
		writePDF(t, before, name, invoice(usualOrder))
		at := writePDF(t, now, name, nil)
		// The baseline has the name too, so it does not end either.
		if code, out, _ := compare("-timeout", "3s", "-jobs", "4", before, now); code != want || !strings.Contains(out, "\n"+name+": NOT COMPARED") {
			t.Errorf("%s: exit %d\n%s", name, code, out)
		}
		if code, _, _ := compare("-timeout", "3s", filepath.Join(before, "lost.pdf"), at); code != want {
			t.Errorf("%s alone: exit %d", name, code)
		}
		_ = os.Remove(at)
		_ = os.Remove(filepath.Join(before, name))
	}
}

func readReports(dir string) string {
	_, out, _ := check("-format", "jsonl", "-rules", "-limit", "0", dir)
	return out
}

// A directory that cannot be read may have the files that seem to be added or removed.
func TestDiffWithUnreadableDirectory(t *testing.T) {
	needsSafeInput(t)
	before, now := t.TempDir(), t.TempDir()
	for _, dir := range []string{before, now} {
		writePDF(t, dir, "good.pdf", invoice(usualOrder))
		writePDF(t, dir, "sub/hidden.pdf", invoice(usualOrder))
	}
	makeUnreadable(t, filepath.Join(now, "sub"))
	for _, args := range [][]string{{before, now}, {now, before}} {
		code, out, log := compare(append(args, "-format", "json", "-allow-incomplete")...)
		c := decodeDiff(t, out)
		if code != ExitUnreadable || c.Files[0].Status != diff.Unchanged || c.Files[1].Status != diff.NotCompared || !strings.Contains(c.Files[1].Problem, "could not be read") || !strings.Contains(log, "cannot read directory "+now+"/sub: permission denied") {
			t.Errorf("exit %d, stderr %q\n%s", code, log, out)
		}
	}
}

// It can have files that are in neither list, so the exit code says so even if nothing else
// is wrong.
func TestDiffWithDirectoryUnreadableInBoth(t *testing.T) {
	needsSafeInput(t)
	before, now := t.TempDir(), t.TempDir()
	for _, dir := range []string{before, now} {
		writePDF(t, dir, "good.pdf", invoice(usualOrder))
		if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	makeUnreadable(t, filepath.Join(now, "sub"))
	for _, args := range [][]string{{before, now}, {now, before}} {
		code, out, log := compare(append(args, "-format", "json", "-allow-incomplete")...)
		if c := decodeDiff(t, out); code != ExitUnreadable || len(c.Files) != 1 || c.Files[0].Status != diff.Unchanged || !strings.Contains(log, "cannot read directory "+now+"/sub: ") {
			t.Errorf("exit %d, stderr %q\n%s", code, log, out)
		}
	}
}

func TestDiffReportsFromOtherVersions(t *testing.T) {
	needsSafeInput(t)
	path := writePDF(t, t.TempDir(), "a.pdf", invoice(usualOrder))
	line := readText(t, saveReport(t, "a.json", path))
	now := writePDF(t, t.TempDir(), "now.json", []byte(line))
	change := func(edit func(map[string]any)) string {
		var f map[string]any
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			t.Fatal(err)
		}
		edit(f)
		data, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		return writePDF(t, t.TempDir(), "changed.json", data)
	}
	// A build without the structure, and one with a rule less and a condition more.
	old := change(func(f map[string]any) { delete(f, "structure"); f["tool"].(map[string]any)["version"] = "0.1.0" })
	code, out, _ := compare("-format", "json", old, now)
	if f := decodeDiff(t, out).Files[0]; code != ExitIncomplete || !slices.Equal(f.Uncertainties, []string{diff.HeadingsNotCompared}) || len(f.Warnings) != 2 || f.Warnings[0].Code != "other-version" || f.Warnings[1].Code != "structure-not-compared" {
		t.Errorf("old baseline: exit %d\n%s", code, out)
	}
	if code, out, _ := compare(now, old); code != ExitIncomplete || !strings.Contains(out, "The report about the candidate says nothing about the structure") {
		t.Errorf("old candidate: exit %d\n%s", code, out)
	}
	if code, out, _ := compare(old, change(func(f map[string]any) {
		delete(f, "structure")
	})); code != ExitIncomplete || !strings.Contains(out, "Neither report says anything about the structure") {
		t.Errorf("both old: exit %d\n%s", code, out)
	}
	fewer := change(func(f map[string]any) {
		f["rules"] = slices.DeleteFunc(f["rules"].([]any), func(r any) bool { return r.(map[string]any)["rule_id"] == "note-id" })
		f["not_checked"] = append(f["not_checked"].([]any), map[string]any{"condition": "19-003", "clause": "c", "title": "t"})
	})
	code, out, _ = compare("-format", "json", now, fewer)
	if f := decodeDiff(t, out).Files[0]; code != ExitIncomplete || !slices.Equal(f.Uncertainties, []string{diff.RuleNotRun, diff.ConditionNotChecked}) || !slices.Equal(f.NotChecked.Added, []string{"19-003"}) {
		t.Errorf("a rule less: exit %d\n%s", code, out)
	}
	if code, out, _ := compare(fewer, now); code != ExitOK || !strings.Contains(out, "conditions checked now: 19-003") {
		t.Errorf("a rule more: exit %d\n%s", code, out)
	}
}

// editReport saves a changed copy of a report.
func editReport(t *testing.T, path string, edit func(f map[string]any)) string {
	t.Helper()
	var f map[string]any
	if err := json.Unmarshal([]byte(readText(t, path)), &f); err != nil {
		t.Fatal(err)
	}
	edit(f)
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return writePDF(t, t.TempDir(), "edited.json", data)
}

// A report whose failures are gone from the list, but not from its rule, must never make a
// failure look resolved, whichever side it is on.
func TestDiffRefusesContradictoryReports(t *testing.T) {
	needsSafeInput(t)
	const id = "figure-alternative-text"
	dir := t.TempDir()
	second := func(alt string) string { return "@figure << /S /Figure /Pg @page " + alt + ">>" }
	two := saveReport(t, "two.json", writePDF(t, dir, "two.pdf", invoice(usualOrder, "figure", "/Alt (Blue square) ", "", "document", "@figure", second(""))))
	one := saveReport(t, "one.json", writePDF(t, dir, "one.pdf", invoice(usualOrder, "document", "@figure", second(""))))
	isFailure := func(v any) bool {
		return v.(map[string]any)["rule_id"] == id && v.(map[string]any)["outcome"] == "fail"
	}
	if n := len(slices.DeleteFunc(decodeReport(t, readText(t, two)).Findings, func(f rule.Finding) bool { return f.RuleID != id || f.Outcome != rule.OutcomeFail })); n != 2 {
		t.Fatalf("%d failures, not 2", n)
	}
	noFailures := func(f map[string]any) { f["findings"] = slices.DeleteFunc(f["findings"].([]any), isFailure) }
	broken := editReport(t, two, noFailures)
	good := editReport(t, two, func(f map[string]any) { noFailures(f); f["verdict"] = "no_failures_found" })
	noRules := editReport(t, two, func(f map[string]any) { noFailures(f); delete(f, "rules"); f["usable_as_baseline"] = false })
	for name, report := range map[string]string{"failures not listed": broken, "and another verdict": good, "and no rules": noRules} {
		for _, args := range [][]string{{report, two}, {two, report}, {report, one}, {one, report}} {
			code, out, log := compare(append([]string{"-allow-incomplete"}, args...)...)
			if code != ExitUsage || out != "" || !strings.HasPrefix(log, "uacheck diff: "+report+": report 1: ") || strings.Count(log, "\n") != 1 {
				t.Errorf("%s: exit %d, stderr %q\n%s", name, code, log, out)
			}
		}
	}

	// One of two is repaired and the other one is still there.
	code, out, log := compare("-format", "json", two, one)
	if f := decodeDiff(t, out).Files[0]; code != ExitOK || log != "" || f.Status != diff.Fixed || len(f.Findings.Conformance.Resolved) != 1 || len(f.Findings.Conformance.Unchanged) != 1 {
		t.Errorf("one repaired: exit %d, stderr %q\n%s", code, log, out)
	}
	// Default reports leave out the rules, so they prove less, but nothing in them is wrong.
	short := func(path string) string {
		return editReport(t, path, func(f map[string]any) { delete(f, "rules"); f["usable_as_baseline"] = false })
	}
	if code, out, log := compare("-format", "json", short(two), short(one)); code != ExitIncomplete || log != "" || len(decodeDiff(t, out).Files[0].Findings.Conformance.Resolved) != 0 {
		t.Errorf("one repaired, without rules: exit %d, stderr %q\n%s", code, log, out)
	}
}

// outline is the invoice with up to four headings of the given levels and texts. Without a
// text the page has a space there.
func outline(headings ...string) []byte {
	var changes []string
	for i, place := range [][3]string{{"h1", "H1", "Invoice"}, {"services", "H2", "Services"}, {"payment", "H2", "Payment terms"}, {"contact", "H2", "Contact"}} {
		level, text := "P", "Text"
		if i < len(headings) {
			level, text, _ = strings.Cut(headings[i], " ")
		}
		// The content stream keeps its length.
		old, quoted := "("+place[2]+")", "("+cmp.Or(text, " ")+")"
		changes = append(changes, place[0], "/S /"+place[1], "/S /"+level, "content", old, quoted+strings.Repeat(" ", len(old)-len(quoted)))
	}
	return invoice(usualOrder, changes...)
}

// A heading without readable text can be the one that seems to be gone. Only fewer headings
// than before prove a loss then, and not of which one.
func TestDiffWithBlankHeadings(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	for i, tt := range []struct {
		before, now []string
		lost        int
		headline    string
	}{
		{[]string{"H1 Title", "H2", "H2 Alpha", "H2 Middle"}, []string{"H1 Title", "H2", "H2 Middle", "H2 Beta"}, 0, "UNCERTAIN - 2 headings that could not be followed"},
		{[]string{"H1 Title", "H2", "H2 Alpha"}, []string{"H1 Title", "H2", "H3 Beta"}, 0, "UNCERTAIN - 2 headings that could not be followed"},
		{[]string{"H1 Title", "H2", "H2 Alpha", "H2 Middle"}, []string{"H1 Title", "H2 Middle", "H2", "H3 Beta"}, 0, "UNCERTAIN - 2 headings that could not be followed"},
		{[]string{"H1 Title", "H2", "H2 Alpha", "H2 Beta"}, []string{"H1 Title", "H2", "H2 Gamma"}, 1, "REGRESSED - 1 lost heading, 2 headings that could not be followed"},
	} {
		before, now := writePDF(t, dir, fmt.Sprintf("%d/a.pdf", i), outline(tt.before...)), writePDF(t, dir, fmt.Sprintf("%d/b.pdf", i), outline(tt.now...))
		for _, pair := range [][]string{{before, now}, {saveReport(t, "a.json", before), saveReport(t, "b.json", now)}} {
			for _, allowed := range []bool{false, true} {
				want := map[bool]int{false: ExitIncomplete, true: ExitOK}[allowed]
				if tt.lost > 0 {
					want = ExitFindings
				}
				args := pair
				if allowed {
					args = append([]string{"-allow-incomplete"}, pair...)
				}
				code, text, log := compare(args...)
				if code != want || log != "" || !strings.Contains(text, ": "+tt.headline) {
					t.Errorf("%q to %q: exit %d, want %d, stderr %q\n%s", tt.before, tt.now, code, want, log, text)
				}
				_, out, _ := compare(append([]string{"-format", "json"}, args...)...)
				if s := decodeDiff(t, out).Files[0].Structure; s == nil || s.HeadingsLost != tt.lost || len(s.LostHeadings) != 0 || s.HeadingsUncertain != 2 {
					t.Errorf("%q to %q: %s", tt.before, tt.now, out)
				}
			}
		}
	}
}

// Nothing is known about a file without a result, so it cannot be compared, also when only one
// of the sets has it.
func TestDiffOfSetsWithErrorInOne(t *testing.T) {
	needsSafeInput(t)
	good := writePDF(t, t.TempDir(), "good.pdf", invoice(usualOrder))
	valid := readText(t, saveReport(t, "good.json", good))
	other := strings.Replace(valid, `"path":"`+good+`"`, `"path":"`+filepath.Join(filepath.Dir(good), "missing.pdf")+`"`, 1)
	noResult := readText(t, saveReport(t, "missing.json", filepath.Join(filepath.Dir(good), "missing.pdf")))
	set := func(lines ...string) string {
		return writePDF(t, t.TempDir(), "set.jsonl", []byte(strings.Join(lines, "")))
	}
	for name, tt := range map[string]struct {
		before, now   string
		status        diff.Status
		code, allowed int
		problem       string
	}{
		"error removed": {set(valid, noResult), set(valid), diff.NotCompared, ExitUsage, ExitUsage, "The baseline has no result."},
		"error added":   {set(valid), set(valid, noResult), diff.NotCompared, ExitUsage, ExitUsage, "The candidate has no result."},
		"good removed":  {set(valid, other), set(valid), diff.Removed, ExitIncomplete, ExitOK, ""},
		"good added":    {set(valid), set(valid, other), diff.Added, ExitOK, ExitOK, ""},
	} {
		code, out, log := compare("-format", "json", tt.before, tt.now)
		c := decodeDiff(t, out)
		if code != tt.code || log != "" || len(c.Files) != 2 || c.Files[0].Status != diff.Unchanged || c.Files[1].Status != tt.status || !strings.HasPrefix(c.Files[1].Problem, tt.problem) {
			t.Errorf("%s: exit %d, stderr %q\n%s", name, code, log, out)
		}
		if code, out, _ := compare("-allow-incomplete", tt.before, tt.now); code != tt.allowed {
			t.Errorf("%s, allowed: exit %d\n%s", name, code, out)
		}
	}
}

func TestDiffWithoutText(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	before := writePDF(t, dir, "a.pdf", invoice(usualOrder))
	now := writePDF(t, dir, "b.pdf", invoice(usualOrder, "payment", "/S /H2", "/S /P ", "services", "/S /H2", "/S /H4", "figure", "/Alt (Blue square) ", ""))
	for _, format := range []string{formatText, formatJSON} {
		_, with, _ := compare("-format", format, before, now)
		_, without, _ := compare("-format", format, "-no-text", before, now)
		if !strings.Contains(with, "Payment terms") || !strings.Contains(with, "Contact") {
			t.Errorf("no quote:\n%s", with)
		}
		for _, quote := range []string{"Payment", "Services", "Contact", "Invoice"} {
			if strings.Contains(without, quote) {
				t.Errorf("-no-text shows %q:\n%s", quote, without)
			}
		}
	}
}

func TestDiffWriteError(t *testing.T) {
	needsSafeInput(t)
	before, now := t.TempDir(), t.TempDir()
	for i := range 12 {
		for _, dir := range []string{before, now} {
			writePDF(t, dir, fmt.Sprintf("%02d.pdf", i), cleanPDF())
		}
	}
	for _, format := range []string{formatText, formatJSON} {
		var log bytes.Buffer
		code := runDiff([]string{"-format", format, "-jobs", "2", before, now}, failingWriter{}, &log, testInvocation)
		if code != ExitInternal || log.String() != "uacheck diff: write output: write failed\n" {
			t.Errorf("%s: exit %d, stderr %q", format, code, log.String())
		}
	}
}

// The usage page has the order in which the exit codes win.
func TestDiffSeriousnessInDocs(t *testing.T) {
	var order []string
	for _, code := range diffSeriousness {
		order = append(order, strconv.Itoa(code))
	}
	want := "in the order " + strings.Join(order, ", ")
	if !strings.Contains(readText(t, "../../docs/usage.md"), want) || !strings.Contains(help, "the order is "+strings.Join(order, ", ")) {
		t.Errorf("the usage page or the help does not say %q", want)
	}
}
