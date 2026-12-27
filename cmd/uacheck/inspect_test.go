package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/inspect"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func inspectTestInvocation(path string) (string, []string, error) {
	program, err := filepath.Abs(os.Args[0])
	return program, []string{"-test.run=^TestInspectWorkerProcess$", "--", path}, err
}

func TestInspectWorkerProcess(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 {
		return
	}
	path := os.Args[i+1]
	switch filepath.Base(path) {
	case "stalls.pdf":
		fmt.Print(`{"result":`)
		time.Sleep(time.Minute)
	case "crashes.pdf":
		fmt.Fprint(os.Stderr, "panic: \x1b[31mboom\n\ngoroutine 1 [running]:\n")
		os.Exit(2)
	case "babbles.pdf":
		fmt.Print("not an answer")
		os.Exit(0)
	case "twice.pdf":
		fmt.Print(`{"wrong":{}} {}`)
		os.Exit(0)
	case "empty.pdf":
		fmt.Print(`{}`)
		os.Exit(0)
	case "other.pdf":
		fmt.Print(`{"result":{"schema_version":"another-1"}}`)
		os.Exit(0)
	}
	os.Exit(runInspectWorker(path, os.Args[i+2], os.Stdout, os.Stderr))
}

func look(args ...string) (code int, stdout, stderr string) {
	var out, log bytes.Buffer
	code = runInspect(args, &out, &log, inspectTestInvocation)
	return code, out.String(), log.String()
}

func lookJSON(t *testing.T, want int, args ...string) inspect.Result {
	t.Helper()
	code, out, log := look(append(args, "-format", "json")...)
	var r inspect.Result
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != want || log != "" || strings.Count(out, "\n") != 1 || r.SchemaVersion != "uacheck-inspect-1" {
		t.Fatalf("%q: exit %d instead of %d, stderr %q, %v\n%s", args, code, want, log, err, out)
	}
	return r
}

// quotingPDF has the word SECRET in every place whose text a view can show.
func quotingPDF() []byte {
	mark := func(tag string, mcid, y int, text string) string {
		return fmt.Sprintf("/%s << /MCID %d >> BDC BT /F 12 Tf 10 %d Td (%s) Tj ET EMC ", tag, mcid, y, text)
	}
	return pdftest.Tagged("/K << /S /Document /K ["+
		"<< /S /H2 /Pg 5 0 R /K 0 /E (SECRET expansion) >> "+
		"<< /S /Figure /Pg 5 0 R /K 1 /Alt (SECRET alt) /ActualText (SECRET actual) >> "+
		"<< /S /Figure /Pg 5 0 R /K 2 >> "+
		"<< /S /Table /Pg 5 0 R /A << /O /Table /Summary (SECRET summary) >> /K [<< /S /TR /K [<< /S /TH /ID (h1) /Pg 5 0 R /K 3 >>] >> "+
		"<< /S /TR /K [<< /S /TD /Pg 5 0 R /K 4 /A << /O /Table /Headers [(h1)] >> >>] >>] >> "+
		"<< /S /Form /Lang (SECRET lang) /A << /O /PrintField /Role /tv /Desc (SECRET desc) >> >>"+
		"] >>", []string{
		mark("H2", 0, 180, "SECRET heading") + mark("Figure", 1, 160, "SECRET figure") + mark("Figure", 2, 140, "SECRET bare") + mark("TH", 3, 120, "SECRET header") +
			mark("TD", 4, 100, "SECRET data") + "/Artifact BMC BT /F 12 Tf 10 10 Td (SECRET artifact) Tj ET EMC " + mark("P", 9, 80, "SECRET lost") +
			"BT /F 12 Tf 10 60 Td (SECRET untagged) Tj ET"})
}

var viewsOfAll = [][]string{{}, {"-view", "tree"}, {"-view", "reading-order"}, {"-view", "tables"}, {"-view", "figures"}, {"-view", "fonts"}}

// Every quote of the document is gone with -no-text, in each view, in both formats and for
// every finding. Without it, there are some in each view but the one of fonts.
func TestInspectNoText(t *testing.T) {
	needsSafeInput(t)
	path := writePDF(t, t.TempDir(), "quotes.pdf", quotingPDF())
	_, out, _ := check("-format", "json", "-limit", "0", path)
	views := slices.Clone(viewsOfAll)
	for _, f := range decodeReport(t, out).Findings {
		views = append(views, []string{"-finding", f.ID})
	}
	if len(views) < len(viewsOfAll)+5 {
		t.Fatalf("only %d views", len(views))
	}
	quotes := 0
	for _, view := range views {
		for _, format := range []string{formatText, formatJSON} {
			args := append(slices.Clone(view), "-format", format, path)
			if _, out, _ := look(args...); strings.Contains(out, "SECRET") {
				quotes++
			} else if len(view) == 0 || view[0] == "-view" && view[1] != "fonts" {
				t.Errorf("%q quotes nothing", args)
			}
			code, out, log := look(append(args, "-no-text")...)
			if strings.Contains(out+log, "SECRET") || strings.Contains(out, "0x53") || log != "" || code != ExitOK && code != ExitFindings {
				t.Errorf("%q: exit %d, stderr %q\n%s", args, code, log, out)
			}
			for _, kept := range []string{"/Document[1]", "h1"} {
				if (len(view) == 0 || view[1] == "tables") && !strings.Contains(out, kept) {
					t.Errorf("%q lost %q", args, kept)
				}
			}
			if format == formatJSON && !strings.Contains(out, `"text_omitted":true`) {
				t.Errorf("%q does not say that text is left out", args)
			}
		}
	}
	if quotes < 12 {
		t.Errorf("only %d outputs quote the document", quotes)
	}
}

// Text from the document cannot send commands to a terminal or begin a line.
func TestInspectPrintsNoControlCharacters(t *testing.T) {
	needsSafeInput(t)
	hostile := `\033[31m\007\r\nFINDING \233 \302\205`
	data := pdftest.Tagged("/RoleMap << /X#1b#0a /P >> /K [<< /S /X#1b#0a /Pg 5 0 R /K 0 /Alt ("+hostile+") /ID ("+hostile+") /Lang ("+hostile+") >> "+
		"<< /S /Table /A << /O /Table /Summary ("+hostile+") /Scope /A#1b#0a >> >>]",
		[]string{"/P#1b#0a << /MCID 0 >> BDC BT /F 12 Tf 10 100 Td (" + hostile + ") Tj ET EMC"})
	path := writePDF(t, t.TempDir(), "hostile.pdf", data)
	control := regexp.MustCompile(`[\x00-\x09\x0b-\x1f\x7f\x{80}-\x{9f}\x{202a}-\x{202e}]`)
	for _, view := range viewsOfAll {
		code, out, log := look(append(slices.Clone(view), path)...)
		if code != ExitOK || log != "" || control.MatchString(out) || strings.Contains(out, "\nFINDING") {
			t.Errorf("%q: exit %d, stderr %q\n%q", view, code, log, out)
		}
	}
}

func TestInspectUsage(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	path := writePDF(t, dir, "a.pdf", quotingPDF())
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{}, "expected one FILE.pdf, got 0 arguments"},
		{[]string{path, path}, "expected one FILE.pdf, got 2 arguments"},
		{[]string{dir}, "is a directory"},
		{[]string{path, "-view", "pages"}, "pages"},
		{[]string{path, "-view", "tree", "-view", "fonts"}, "once"},
		{[]string{path, "-view", "tree", "-finding", "abc"}, "-finding shows one finding and does not go with -view tree"},
		{[]string{path, "-view", "finding"}, "-view finding needs -finding ID"},
		{[]string{path, "-finding", ""}, "-finding needs the ID of a finding"},
		{[]string{path, "-finding", "XYZ"}, "is not an ID"},
		{[]string{path, "-finding", "abc", "-page", "1"}, "-page does not go with -finding"},
		{[]string{path, "-rule", "note-id"}, "needs -finding ID"},
		{[]string{path, "-finding", "abc", "-rule", "no-such-rule"}, "no-such-rule"},
		{[]string{path, "-page", "0"}, "must be a number from 1"},
		{[]string{path, "-page", "1", "-page", "2"}, "only once"},
		{[]string{path, "-page", "2"}, "-page 2: the document has 1 pages"},
		{[]string{path, "-timeout", "0s"}, "not positive"},
		{[]string{path, "-format", "sarif"}, "sarif"},
		{[]string{path, "-content"}, "-content"},
	} {
		if code, out, log := look(tt.args...); code != ExitUsage || out != "" || !strings.Contains(log, tt.want) {
			t.Errorf("%q: exit %d, stderr %q\n%s", tt.args, code, log, out)
		}
	}
	// Flags may come before or after the path.
	before := lookJSON(t, ExitOK, "-view", "tables", "-page", "1", path)
	after := lookJSON(t, ExitOK, path, "-page", "1", "-view", "tables")
	if a, b := fmt.Sprintf("%+v", before.Tables), fmt.Sprintf("%+v", after.Tables); before.Total != 1 || len(a) != len(b) || before.View != inspect.ViewTables {
		t.Errorf("%s\n%s", a, b)
	}
}

// A file that cannot be read, a worker that fails and one that takes too long.
func TestInspectFailures(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	for _, tt := range []struct {
		name string
		data []byte
		code int
		want string
	}{
		{"text.pdf", []byte("text"), ExitUnreadable, "no complete PDF header"},
		{"cut.pdf", quotingPDF()[:400], ExitUnreadable, ""},
		{"stalls.pdf", nil, ExitTimeout, "timeout exceeded"},
		{"crashes.pdf", nil, ExitInternal, "worker failed"},
		{"babbles.pdf", nil, ExitInternal, "cannot be used"},
		{"twice.pdf", nil, ExitInternal, "more data"},
		{"empty.pdf", nil, ExitInternal, "no result"},
		{"other.pdf", nil, ExitInternal, "no result"},
	} {
		path := writePDF(t, dir, tt.name, tt.data)
		timeout := "60s"
		if tt.code == ExitTimeout {
			timeout = "1s"
		}
		for _, format := range []string{formatText, formatJSON} {
			code, out, log := look("-timeout", timeout, "-format", format, path)
			if code != tt.code || out != "" || !strings.HasPrefix(log, "uacheck inspect: ") || !strings.Contains(log, tt.want) || strings.Contains(log, "\x1b") || strings.Count(log, "\n") != 1 {
				t.Errorf("%s: exit %d, stderr %q\n%s", tt.name, code, log, out)
			}
		}
	}
	if code, out, log := look(filepath.Join(dir, "gone.pdf")); code != ExitUnreadable || out != "" || log == "" {
		t.Errorf("no file: exit %d, stderr %q\n%s", code, log, out)
	}
}

// Each finding leads to its element or says why it does not. The exit code is that of show.
func TestInspectFinding(t *testing.T) {
	needsSafeInput(t)
	path := writePDF(t, t.TempDir(), "a.pdf", quotingPDF())
	_, out, _ := check("-format", "json", "-limit", "0", path)
	linked, unavailable := 0, 0
	for _, f := range decodeReport(t, out).Findings {
		want, _, _ := show(path, f.ID)
		r := lookJSON(t, want, "-finding", f.ID[:11], path)
		trace := r.Finding
		if r.View != inspect.ViewFinding || trace == nil || !trace.Found || trace.ID != f.ID || trace.Interpreted.Finding.RuleID != f.RuleID || trace.Interpreted.Verdict != rule.VerdictFail {
			t.Fatalf("%s: %+v", f.ID, trace)
		}
		switch s := trace.Structure; {
		case s == nil || s.State == "unavailable" && (s.Why == "" || s.Message == "" || s.Element != nil) || s.State != "unavailable" && s.Element == nil:
			t.Errorf("%s has neither an element nor a reason: %+v", f.RuleID, s)
		case s.State == "unavailable":
			unavailable++
		case f.Location.StructPath != "" && s.Element.StructPath != f.Location.StructPath:
			t.Errorf("%s leads to %s instead of %s", f.RuleID, s.Element.StructPath, f.Location.StructPath)
		default:
			linked++
		}
		if trace.Content == nil || trace.Content.Interpreted.State != "linked" && len(trace.Content.Unavailable) == 0 {
			t.Errorf("%s: content %+v", f.RuleID, trace.Content)
		}
		if code, text, log := look("-finding", f.ID, path); code != want || log != "" || !strings.Contains(text, "\nFINDING "+f.ID+" (interpreted)\n") || !strings.Contains(text, "\nSTRUCTURE: ") {
			t.Errorf("%s: exit %d, stderr %q\n%s", f.RuleID, code, log, text)
		}
		if f.RuleID == "figure-alternative-text" {
			s := trace.Structure
			if len(s.Ancestors) != 1 || len(s.Before) != 2 || len(s.After) != 2 || trace.Figure == nil || trace.Table != nil || trace.Content.Interpreted.State != "linked" ||
				trace.Content.Items[0].Interpreted.Text.Value != "SECRET bare" || trace.Figure.Interpreted.Region == nil {
				t.Errorf("figure: %+v", trace)
			}
			if code, _, log := look("-finding", f.ID, "-rule", "note-id", path); code != ExitUsage || !strings.Contains(log, "belongs to rule figure-alternative-text") {
				t.Errorf("wrong rule: exit %d, stderr %q", code, log)
			}
		}
	}
	if linked < 2 || unavailable < 2 {
		t.Errorf("%d findings with an element and %d without", linked, unavailable)
	}
	r := lookJSON(t, ExitFindings, "-finding", "000000000000", "-rule", "note-id", path)
	if f := r.Finding; f.Found || f.Structure != nil || f.Interpreted.Message == "" || f.Interpreted.Rule == nil || r.Total != 0 {
		t.Errorf("a finding that is gone: %+v", f)
	}
	if code, text, _ := look("-finding", "000000000000", path); code != ExitFindings || !strings.Contains(text, "\nNOT FOUND: 000000000000\n") {
		t.Errorf("exit %d\n%s", code, text)
	}
}

// A finding about contrast names only an area of the page, and so does one about an artifact.
// The element with text there is found by that area, and the answer says so.
func TestInspectByArea(t *testing.T) {
	needsSafeInput(t)
	build := func(before, after string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Lang (en-GB) >>",
			"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
			"<< /Type /StructTreeRoot /K [8 0 R] /ParentTree << /Nums [0 [9 0 R]] >> /ParentTreeNextKey 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >> /StructParents 0 >>",
			pdftest.Stream("", before+" 0.85 g BT /F 12 Tf 20 150 Td (Pale text) Tj ET "+after),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Sample /FirstChar 32 /LastChar 126 /Widths [" + strings.Repeat("500 ", 95) + "] /FontDescriptor 7 0 R /Encoding /WinAnsiEncoding >>",
			"<< /Type /FontDescriptor /FontName /Sample /Flags 32 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile 10 0 R >>",
			"<< /Type /StructElem /S /Document /P 3 0 R /K [9 0 R] >>",
			"<< /Type /StructElem /S /H1 /P 8 0 R /K << /Type /MCR /Pg 4 0 R /MCID 0 >> >>",
			pdftest.Stream("", "stands in for a font program"),
		})
	}
	for _, tt := range []struct{ name, before, after, rule, state, why string }{
		{"tagged", "/H1 << /MCID 0 >> BDC", "EMC", "text-contrast", "matched-by-area", "text-in-same-area"},
		{"artifact", "/Artifact BMC", "EMC", "body-text-not-artifact", "unavailable", "artifact-at-place"},
		{"not listed", "/H1 << /MCID 7 >> BDC", "EMC", "text-contrast", "unavailable", "marked-content-not-in-tree"},
		{"untagged", "", "", "text-contrast", "unavailable", "no-tagged-text-at-place"},
	} {
		path := writePDF(t, t.TempDir(), "pale.pdf", build(tt.before, tt.after))
		_, out, _ := check("-format", "json", "-limit", "0", path)
		findings := decodeReport(t, out).Findings
		i := slices.IndexFunc(findings, func(f rule.Finding) bool { return f.RuleID == tt.rule })
		if i < 0 {
			t.Fatalf("%s: no finding of %s\n%s", tt.name, tt.rule, out)
		}
		f := lookJSON(t, ExitFindings, "-finding", findings[i].ID, "-no-text", path).Finding
		if f.Structure.State != tt.state || f.Structure.Why != tt.why || f.Structure.Message == "" || (tt.state == "matched-by-area") != (f.Structure.Element != nil && f.Structure.Element.StructPath == "/Document[1]/H1[1]") {
			t.Errorf("%s: %+v", tt.name, f.Structure)
		}
		if (tt.name == "artifact" || tt.name == "not listed") != (len(f.Content.Outside) == 1) {
			t.Errorf("%s: content %+v", tt.name, f.Content)
		}
		if c := f.Contrast; tt.rule == "text-contrast" != (c != nil) || c != nil && (c.Interpreted.Ratio == nil || c.Interpreted.Foreground == nil || c.Interpreted.Background == nil || c.Interpreted.Required == nil || c.Interpreted.Region == nil) {
			t.Errorf("%s: contrast %+v", tt.name, c)
		}
	}
}

// Without a parent tree, a finding about text names only marked content. The structure tree
// still lists it, so the finding leads to its element.
func TestInspectWithoutParentTree(t *testing.T) {
	needsSafeInput(t)
	for name, parentTree := range map[string]string{"none.pdf": "", "null.pdf": "/ParentTree << /Nums [0 [null null]] >> "} {
		path := writePDF(t, t.TempDir(), name, pdftest.Tagged(parentTree+"/K << /S /Document /K [<< /S /H1 /Pg 5 0 R /K 0 >> << /S /P /Pg 5 0 R /K 1 >>] >>",
			[]string{"/H1 << /MCID 0 >> BDC BT /F 12 Tf 10 150 Td (Heading) Tj ET EMC /P << /MCID 1 >> BDC BT /F 12 Tf 10 120 Td (Body) Tj ET EMC"}))
		_, out, _ := check("-format", "json", "-limit", "0", path)
		findings := decodeReport(t, out).Findings
		i := slices.IndexFunc(findings, func(f rule.Finding) bool { return f.RuleID == "text-runs-declare-their-language" })
		if i < 0 {
			t.Fatalf("%s: no finding about the language\n%s", name, out)
		}
		s := lookJSON(t, ExitFindings, "-finding", findings[i].ID, path).Finding.Structure
		if s.State != "linked" || s.Why != "marked-content-not-in-parent-tree" || s.Element.StructPath != "/Document[1]/H1[1]" || !slices.Equal(s.Candidates, []string{"/Document[1]/P[1]"}) {
			t.Errorf("%s: %+v", name, s)
		}
		if _, text, _ := look("-finding", findings[i].ID, path); strings.Contains(text, "no element lists") || strings.Contains(text, "no structure element lists") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
}

// Many tables with nothing but empty rows stay within the size that a worker may answer.
func TestInspectEmptyRows(t *testing.T) {
	needsSafeInput(t)
	var kids strings.Builder
	var objects []string
	for i := range 300 {
		fmt.Fprintf(&kids, "%d 0 R ", 7+i)
		objects = append(objects, "<< /S /Table /K ["+strings.Repeat("<< /S /TR >> ", 100)+"] >>")
	}
	path := writePDF(t, t.TempDir(), "rows.pdf", pdftest.Tagged("/K ["+kids.String()+"]", []string{""}, objects...))
	r := lookJSON(t, ExitOK, "-view", "tables", path)
	rows := 0
	for _, table := range r.Tables {
		rows += len(table.Rows)
	}
	if !r.Truncated || r.Total != 300 || rows+len(r.Tables) != inspect.MaxItems {
		t.Errorf("%d rows in %d of %d tables, truncated %t", rows, len(r.Tables), r.Total, r.Truncated)
	}
}

// The program itself, with its own worker.
func TestInspectProgram(t *testing.T) {
	dir := t.TempDir()
	sh := pasted(t, "sh", dir)
	writePDF(t, dir, "-a b.pdf", quotingPDF())
	code, out, log := sh("uacheck inspect -view figures -- '-a b.pdf'")
	if code != ExitOK || log != "" || !strings.HasPrefix(out, "-a b.pdf: figures: 2 figures\n") || !strings.Contains(out, "\n/Document[1]/Figure[1] observed: ") || !strings.Contains(out, `Alt "SECRET alt"`) {
		t.Errorf("exit %d, stderr %q\n%s", code, log, out)
	}
}
