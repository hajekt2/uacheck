package annotations

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func runPages(t *testing.T, name string, run ruleFunc, want, root string, pages []string, objects ...string) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Annotated(root, pages, objects...))
	if err != nil {
		t.Fatal(err)
	}
	result, err := run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(result.Outcome)
	for i, f := range result.Findings {
		got += " " + f.Code
		result.Findings[i].RuleID = result.RuleID
	}
	if got != want {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Errorf("%s: %v", name, err)
	}
	return result
}

func TestNoTrapNet(t *testing.T) {
	for _, tt := range []struct{ name, want, annot string }{
		{"TrapNet fails", "fail trapnet-annotation", "<< /Subtype /TrapNet /Rect [10 10 20 20] >>"},
		{"Link passes", "pass", "<< /Subtype /Link /Rect [10 10 20 20] >>"},
		{"Widget passes", "pass", "<< /Subtype /Widget /Rect [10 10 20 20] >>"},
		{"PrinterMark passes", "pass", "<< /Subtype /PrinterMark /Rect [10 10 20 20] >>"},
		{"custom subtype passes", "pass", "<< /Subtype /FREETEXT /Rect [10 10 20 20] >>"},
		{"hidden TrapNet still fails", "fail trapnet-annotation", "<< /Subtype /TrapNet /F 2 /Rect [10 10 20 20] >>"},
		{"off-page TrapNet still fails", "fail trapnet-annotation", "<< /Subtype /TrapNet /Rect [300 10 310 20] >>"},
		{"missing subtype undecided", "undecided type-missing", "<< /Rect [10 10 20 20] >>"},
		{"non-name subtype undecided", "undecided wrong-type", "<< /Subtype (TrapNet) /Rect [10 10 20 20] >>"},
		{"duplicate subtype undecided", "undecided duplicate-key", "<< /Subtype /Link /Subtype /TrapNet >>"},
	} {
		check(t, tt.name, NoTrapNet, tt.want, "", "7 0 R", tt.annot)
	}
	check(t, "no annotations", NoTrapNet, "not_applicable", "", "")
	check(t, "null entry only", NoTrapNet, "not_applicable", "", "null")
	check(t, "direct TrapNet", NoTrapNet, "fail trapnet-annotation", "", "<< /Subtype /TrapNet >>")
	check(t, "TrapNet beside Link counts both", NoTrapNet, "fail trapnet-annotation", "", "7 0 R 8 0 R",
		"<< /Subtype /TrapNet >>", "<< /Subtype /Link >>")
	check(t, "two TrapNets fail twice", NoTrapNet, "fail trapnet-annotation trapnet-annotation", "", "7 0 R 8 0 R",
		"<< /Subtype /TrapNet >>", "<< /Subtype /TrapNet >>")
	check(t, "unreadable entry beside TrapNet still fails", NoTrapNet, "fail wrong-type trapnet-annotation", "", "9 7 0 R",
		"<< /Subtype /TrapNet >>")
	res := runPages(t, "Annots not an array", NoTrapNet, "undecided wrong-type", "", []string{"/Annots 7"})
	if res.Counts != (rule.Counts{}) {
		t.Errorf("Annots wrong type counts = %+v, want zero", res.Counts)
	}

	// Indirect TrapNet on two pages (exempt on page 1, visible on page 2) is counted once.
	res = runPages(t, "multi-page indirect TrapNet counted once", NoTrapNet, "fail trapnet-annotation", "",
		[]string{"/Annots [6 0 R]", "/MediaBox [205 0 300 200] /Annots [6 0 R]"},
		"<< /Subtype /TrapNet /Rect [210 10 220 20] >>")
	if res.Counts.Failed != 1 || len(res.Findings) != 1 || res.Findings[0].Location.Page != 1 {
		t.Errorf("multi-page TrapNet: counts=%+v findings=%+v", res.Counts, res.Findings)
	}

	// Indirect Link on two pages (exempt on page 1, visible on page 2) is counted once.
	res = runPages(t, "multi-page indirect Link counted once", NoTrapNet, "pass", "",
		[]string{"/Annots [6 0 R]", "/MediaBox [205 0 300 200] /Annots [6 0 R]"},
		"<< /Subtype /Link /Rect [210 10 220 20] >>")
	if res.Counts.Passed != 1 {
		t.Errorf("multi-page Link: counts=%+v, want Passed=1", res.Counts)
	}
}

func TestPrinterMarkNotTagged(t *testing.T) {
	pm := func(extra string) string { return "<< /Subtype /PrinterMark " + extra + " >>" }
	for _, tt := range []struct{ name, want, kids, annot string }{
		{"Link not applicable", "not_applicable", "", "<< /Subtype /Link >>"},
		{"Widget not applicable", "not_applicable", "", "<< /Subtype /Widget >>"},
		{"untagged PrinterMark passes", "pass", "", pm("")},
		{"StructParent without ParentTree passes", "pass", "<< /S /Annot >>", pm("/StructParent 0")},
		{"tagged PrinterMark fails", "fail printermark-in-structure", in("Annot", ""), pm("")},
		{"custom subtype not applicable", "not_applicable", "", "<< /Subtype /FREETEXT >>"},
		{"hidden tagged PrinterMark still fails", "fail printermark-in-structure", in("Annot", ""), pm("/F 2")},
		{"off-page tagged PrinterMark still fails", "fail printermark-in-structure", in("Annot", ""), pm("/Rect [300 10 310 20]")},
		{"hidden untagged PrinterMark passes", "pass", "", pm("/F 2")},
		{"PrinterMark in Private fails", "fail printermark-in-structure", in("Private", ""), pm("")},
		{"PrinterMark below Private fails", "fail printermark-in-structure", "<< /S /Private /K " + in("Annot", "") + " >>", pm("")},
		{"PrinterMark in NonStruct fails", "fail printermark-in-structure", in("NonStruct", ""), pm("")},
		{"PrinterMark in unknown-type element fails", "fail printermark-in-structure", in("Bad", ""), pm("")},
		{"PrinterMark in shared kids array fails", "fail printermark-in-structure", "<< /S /P /K 8 0 R >> << /S /Div /K 8 0 R >>", pm("")},
		{"PrinterMark in kids array shared with root fails", "fail printermark-in-structure", "8 0 R << /S /P /K 8 0 R >>", pm("")},
		{"incomplete tree without listing undecided", "undecided structure-incomplete", "<< /Type /Lost >>", pm("")},
		{"incomplete tree with listing fails", "fail printermark-in-structure", "<< /Type /Lost >> " + in("Annot", ""), pm("")},
		{"missing subtype undecided", "undecided type-missing", "", "<< /Rect [10 10 20 20] >>"},
		{"unreadable StructParent wrong type undecided", "undecided struct-parent-unreadable", "", pm("/StructParent (0)")},
		{"duplicate StructParent undecided", "undecided struct-parent-unreadable", "", pm("/StructParent 0 /StructParent 1")},
		// Malformed structure entries pointing at the PrinterMark must not falsely pass.
		{"root-level OBJR direct undecided", "undecided structure-reference-ambiguous", "<< /Type /OBJR /Obj 7 0 R >>", pm("")},
		{"root-level OBJR in array undecided", "undecided structure-reference-ambiguous", "[<< /Type /OBJR /Obj 7 0 R >>]", pm("")},
		{"root-level OBJR in shared root array undecided", "undecided structure-reference-ambiguous", "8 0 R 8 0 R", pm("")},
		{"untyped OBJR dict missing Type undecided", "undecided structure-reference-ambiguous", "<< /S /P /K << /Obj 7 0 R >> >>", pm("")},
		{"untyped OBJR dict in array undecided", "undecided structure-reference-ambiguous", "<< /S /P /K [<< /Obj 7 0 R >>] >>", pm("")},
		{"untyped dict with array Obj undecided", "undecided structure-reference-ambiguous", "<< /S /P /K << /Obj [7 0 R] >> >>", pm("")},
		{"OBJR with array Obj undecided", "undecided structure-reference-ambiguous", "<< /S /P /K << /Type /OBJR /Obj [7 0 R] >> >>", pm("")},
		{"MCR dict carrying Obj undecided", "undecided structure-reference-ambiguous", "<< /S /P /K << /Type /MCR /Obj 7 0 R >> >>", pm("")},
		{"MCR dict carrying MCID and Obj undecided", "undecided structure-reference-ambiguous", "<< /S /P /K << /Type /MCR /MCID 0 /Obj 7 0 R >> >>", pm("")},
		{"direct kid ref to untyped PrinterMark undecided", "undecided structure-reference-ambiguous", "<< /S /P /K 7 0 R >>", pm("")},
		{"direct kid ref to typed Annot PrinterMark undecided", "undecided structure-incomplete", "<< /S /P /K 7 0 R >>", pm("/Type /Annot")},
	} {
		check(t, tt.name, PrinterMarkNotTagged, tt.want, tt.kids, "7 0 R", tt.annot, "[<< /Type /OBJR /Obj 7 0 R >>]")
	}
	check(t, "no annotations", PrinterMarkNotTagged, "not_applicable", "", "")
	check(t, "direct PrinterMark passes even with tree gap", PrinterMarkNotTagged, "pass", "<< /Type /Lost >>", pm(""))

	// StructParent + ParentTree lookup cases (when no OBJR lists the PrinterMark).
	// With one page, objects start at 5: 5=annot, 6=extra[0], 7=extra[1].
	for _, tt := range []struct {
		name, root, annot, want string
		extra                   []string
	}{
		{
			name:  "StructParent via ParentTree to attached element is undecided",
			root:  "/K 6 0 R /ParentTree << /Nums [3 6 0 R] >>",
			annot: pm("/StructParent 3"),
			want:  "undecided printermark-parent-tree-link",
			extra: []string{"<< /Type /StructElem /S /Annot /P 3 0 R >>"},
		},
		{
			name:  "StructParent via ParentTree Kids node to element is undecided",
			root:  "/K 6 0 R /ParentTree << /Kids [7 0 R] >>",
			annot: pm("/StructParent 3"),
			want:  "undecided printermark-parent-tree-link",
			extra: []string{"<< /Type /StructElem /S /Annot /P 3 0 R >>", "<< /Nums [3 6 0 R] >>"},
		},
		{
			name:  "StructParent absent from ParentTree passes",
			root:  "/K 6 0 R /ParentTree << /Nums [0 6 0 R] >>",
			annot: pm("/StructParent 3"),
			want:  "pass",
			extra: []string{"<< /Type /StructElem /S /P /P 3 0 R >>"},
		},
		{
			name:  "StructParent mapped to null in ParentTree passes",
			root:  "/K 6 0 R /ParentTree << /Nums [3 null] >>",
			annot: pm("/StructParent 3"),
			want:  "pass",
			extra: []string{"<< /Type /StructElem /S /P /P 3 0 R >>"},
		},
		{
			name:  "StructParent with no ParentTree passes",
			root:  "/K 6 0 R",
			annot: pm("/StructParent 3"),
			want:  "pass",
			extra: []string{"<< /Type /StructElem /S /P /P 3 0 R >>"},
		},
		{
			name:  "StructParent with unreadable ParentTree is undecided",
			root:  "/K 6 0 R /ParentTree 9",
			annot: pm("/StructParent 3"),
			want:  "undecided parent-tree-unreadable",
			extra: []string{"<< /Type /StructElem /S /P /P 3 0 R >>"},
		},
		{
			name:  "StructParent with duplicate ParentTree key is undecided",
			root:  "/K 6 0 R /ParentTree << /Nums [] >> /ParentTree << /Nums [3 6 0 R] >>",
			annot: pm("/StructParent 3"),
			want:  "undecided parent-tree-unreadable",
			extra: []string{"<< /Type /StructElem /S /P /P 3 0 R >>"},
		},
		{
			name:  "StructParent with duplicate Nums key in ParentTree is undecided",
			root:  "/K 6 0 R /ParentTree << /Nums [3 null 3 6 0 R] >>",
			annot: pm("/StructParent 3"),
			want:  "undecided parent-tree-unreadable",
			extra: []string{"<< /Type /StructElem /S /P /P 3 0 R >>"},
		},
		{
			name:  "StructParent with cyclic ParentTree is undecided",
			root:  "/K 6 0 R /ParentTree 7 0 R",
			annot: pm("/StructParent 3"),
			want:  "undecided parent-tree-unreadable",
			extra: []string{"<< /Type /StructElem /S /P /P 3 0 R >>", "<< /Kids [7 0 R] >>"},
		},
	} {
		objs := append([]string{tt.annot}, tt.extra...)
		runPages(t, tt.name, PrinterMarkNotTagged, tt.want, tt.root, []string{"/Annots [5 0 R]"}, objs...)
	}

	// Verify ParentTree truncation (exceeding maxNodes) yields undecided parent-tree-unreadable.
	{
		const n = 800
		leaf := "[" + strings.Repeat("null ", n) + "]"
		var kids strings.Builder
		objs := []string{pm("/StructParent 3"), leaf}
		for i := range n {
			fmt.Fprintf(&kids, "%d 0 R ", 7+i)
			objs = append(objs, "<< /Kids 6 0 R >>")
		}
		runPages(t, "truncated ParentTree is undecided", PrinterMarkNotTagged, "undecided parent-tree-unreadable",
			"/ParentTree << /Kids ["+kids.String()+"] >>", []string{"/Annots [5 0 R]"}, objs...)
	}

	// Multi-page indirect PrinterMark (exempt page 1, visible page 2) is counted once.
	res := runPages(t, "multi-page tagged PrinterMark counted once", PrinterMarkNotTagged, "fail printermark-in-structure",
		"/K << /S /Annot /K << /Type /OBJR /Obj 6 0 R >> >>",
		[]string{"/Annots [6 0 R]", "/MediaBox [205 0 300 200] /Annots [6 0 R]"},
		pm("/Rect [210 10 220 20]"))
	if res.Counts.Failed != 1 || len(res.Findings) != 1 {
		t.Errorf("multi-page PrinterMark: counts=%+v findings=%+v", res.Counts, res.Findings)
	}
}

func TestTabOrder(t *testing.T) {
	annot := "<< /Subtype /Text /Rect [10 10 20 20] >>"
	for _, tt := range []struct {
		name   string
		page   string
		want   string
		passed int
		failed int
		tabs   string
	}{
		{"no annotation with Tabs S", "/Tabs /S", "not_applicable", 0, 0, ""},
		{"one annotation Tabs S", "/Annots [5 0 R] /Tabs /S", "pass", 1, 0, ""},
		{"Tabs R fails", "/Annots [5 0 R] /Tabs /R", "fail tabs-not-structure", 0, 1, "R"},
		{"Tabs C fails", "/Annots [5 0 R] /Tabs /C", "fail tabs-not-structure", 0, 1, "C"},
		{"Tabs A fails", "/Annots [5 0 R] /Tabs /A", "fail tabs-not-structure", 0, 1, "A"},
		{"Tabs W fails", "/Annots [5 0 R] /Tabs /W", "fail tabs-not-structure", 0, 1, "W"},
		{"Tabs absent fails", "/Annots [5 0 R]", "fail tabs-missing", 0, 1, ""},
		{"three annotations Tabs S counts once", "/Annots [5 0 R 5 0 R 5 0 R] /Tabs /S", "pass", 1, 0, ""},
		{"two annotations Tabs absent counts once", "/Annots [5 0 R 5 0 R]", "fail tabs-missing", 0, 1, ""},
		{"no annotation absent Tabs", "", "not_applicable", 0, 0, ""},
		{"empty Annots array", "/Annots [] /Tabs /R", "not_applicable", 0, 0, ""},
		{"null-only Annots array", "/Annots [null] /Tabs /R", "not_applicable", 0, 0, ""},
		{"Tabs null fails", "/Annots [5 0 R] /Tabs null", "fail tabs-missing", 0, 1, ""},
		{"Tabs custom name fails", "/Annots [5 0 R] /Tabs /X", "fail tabs-not-structure", 0, 1, "X"},
		{"Tabs escaped control and non-ASCII bytes", "/Annots [5 0 R] /Tabs /A#0AB#1B#5B31m#FF", "fail tabs-not-structure", 0, 1, "A#0AB#1B#5B31m#FF"},
		{"Tabs lowercase s fails", "/Annots [5 0 R] /Tabs /s", "fail tabs-not-structure", 0, 1, "s"},
		{"hidden Popup still requires Tabs S", "/Annots [<< /Subtype /Popup /F 2 >>]", "fail tabs-missing", 0, 1, ""},
		{"PrinterMark still requires Tabs S", "/Annots [<< /Subtype /PrinterMark >>]", "fail tabs-missing", 0, 1, ""},
		{"Tabs wrong type undecided", "/Annots [5 0 R] /Tabs (S)", "undecided wrong-type", 0, 0, ""},
		{"Tabs duplicate key undecided", "/Annots [5 0 R] /Tabs /S /Tabs /R", "undecided duplicate-key", 0, 0, ""},
		{"Tabs overlong name fails without tabs fact", "/Annots [5 0 R] /Tabs /" + strings.Repeat("S", 128), "fail tabs-not-structure", 0, 1, ""},
		{"Annots wrong type undecided", "/Annots 7 /Tabs /S", "undecided wrong-type", 0, 0, ""},
		{"only non-dict Annots entry undecided", "/Annots [7] /Tabs /S", "undecided wrong-type", 0, 0, ""},
		{"non-dict plus real annot still fails missing Tabs", "/Annots [7 5 0 R]", "fail tabs-missing", 0, 1, ""},
	} {
		res := runPages(t, tt.name, TabOrder, tt.want, "", []string{tt.page}, annot)
		if res.Counts.Passed != tt.passed || res.Counts.Failed != tt.failed {
			t.Errorf("%s: counts = %+v, want passed=%d failed=%d", tt.name, res.Counts, tt.passed, tt.failed)
		}
		if tt.tabs != "" && (len(res.Findings) != 1 || res.Findings[0].Facts["tabs"] != tt.tabs) {
			t.Errorf("%s: facts = %+v, want tabs=%q", tt.name, res.Findings, tt.tabs)
		}
		if tt.tabs == "" && len(res.Findings) == 1 && res.Findings[0].Facts != nil {
			t.Errorf("%s: unexpected facts = %+v", tt.name, res.Findings[0].Facts)
		}
		for _, f := range res.Findings {
			if f.RuleID != "page-tab-order-follows-structure" {
				t.Errorf("%s: finding RuleID = %q, want page-tab-order-follows-structure", tt.name, f.RuleID)
			}
			if f.Location.On != rule.OnPage || f.Location.Page != 1 {
				t.Errorf("%s: location = %+v, want page 1", tt.name, f.Location)
			}
		}
	}

	// Multi-page: page 1 passes, page 2 fails -> fail with target page 2.
	res := runPages(t, "multi-page pass and fail", TabOrder, "fail tabs-not-structure", "",
		[]string{"/Annots [6 0 R] /Tabs /S", "/Annots [6 0 R] /Tabs /R"}, annot)
	if res.Counts.Passed != 1 || res.Counts.Failed != 1 || len(res.Findings) != 1 || res.Findings[0].Location.Page != 2 {
		t.Errorf("multi-page pass/fail: counts=%+v findings=%+v", res.Counts, res.Findings)
	}

	// Multi-page: page 1 fails, page 2 undecided -> fail wins over undecided.
	res = runPages(t, "multi-page fail over undecided", TabOrder, "fail tabs-missing wrong-type", "",
		[]string{"/Annots [6 0 R]", "/Annots 9"}, annot)
	if res.Counts.Failed != 1 || len(res.Findings) != 2 || res.Findings[0].Location.Page != 1 || res.Findings[1].Location.Page != 2 {
		t.Errorf("multi-page fail/undecided: counts=%+v findings=%+v", res.Counts, res.Findings)
	}

	// Inherited Tabs on Pages node must not satisfy page requirement.
	doc, err := facts.Open(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /Tabs /S >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] >>",
		"<< /Subtype /Text /Rect [10 10 20 20] >>",
	}))
	if err != nil {
		t.Fatal(err)
	}
	res, err = TabOrder(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != rule.OutcomeFail || len(res.Findings) != 1 || res.Findings[0].Code != "tabs-missing" || res.Findings[0].RuleID != "page-tab-order-follows-structure" {
		t.Fatalf("inherited Tabs: got %+v", res)
	}

	// Incomplete page tree (Count mismatch) must not pass or return not_applicable,
	// and must still preserve proven failures on readable pages.
	for _, tt := range []struct {
		name, page, want string
	}{
		{"incomplete tree with passing page stays undecided", "/Annots [4 0 R] /Tabs /S", "undecided page-tree-incomplete"},
		{"incomplete tree with empty page stays undecided", "", "undecided page-tree-incomplete"},
		{"incomplete tree with failing page preserves fail", "/Annots [4 0 R]", "fail tabs-missing page-tree-incomplete"},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] " + tt.page + " >>",
			"<< /Subtype /Text /Rect [10 10 20 20] >>",
		}))
		if err != nil {
			t.Fatal(err)
		}
		res, err := TabOrder(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		got := string(res.Outcome)
		for _, f := range res.Findings {
			got += " " + f.Code
			if f.RuleID != "page-tab-order-follows-structure" {
				t.Errorf("%s: finding RuleID = %q", tt.name, f.RuleID)
			}
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if err := res.Complete(t.Context()); err != nil {
			t.Errorf("%s: Complete: %v", tt.name, err)
		}
	}

	// Direct TabOrder call sets RuleID on every finding kind (fail and undecided).
	for _, tt := range []struct{ name, page, wantCode string }{
		{"missing Tabs", "/Annots [5 0 R]", "tabs-missing"},
		{"wrong Tabs name", "/Annots [5 0 R] /Tabs /R", "tabs-not-structure"},
		{"overlong Tabs name", "/Annots [5 0 R] /Tabs /" + strings.Repeat("S", 128), "tabs-not-structure"},
		{"unreadable Tabs", "/Annots [5 0 R] /Tabs (S)", "wrong-type"},
		{"unreadable Annots", "/Annots 7", "wrong-type"},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Annotated("", []string{tt.page}, annot))
		if err != nil {
			t.Fatal(err)
		}
		got, err := TabOrder(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Findings) != 1 || got.Findings[0].Code != tt.wantCode || got.Findings[0].RuleID != "page-tab-order-follows-structure" {
			t.Errorf("direct %s: got %+v", tt.name, got.Findings)
		}
		if err := got.Complete(t.Context()); err != nil {
			t.Errorf("direct %s Complete: %v", tt.name, err)
		}
	}

	// Ambiguous/incomplete page trees must never yield pass or not_applicable on any
	// of the four migrated annotation rules, while preserving proven failures.
	for _, tt := range []struct {
		name    string
		objects []string
	}{
		{
			name: "duplicate Kids on Pages",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [4 0 R] /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] /Tabs /S >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 20 20] /Contents (ok) >>",
				"<< /Subtype /TrapNet /Rect [10 10 20 20] >>",
			},
		},
		{
			name: "duplicate Type on page leaf",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Pages /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Kids [4 0 R] /Annots [5 0 R] /Tabs /S >>",
				"<< /Type /Page /Parent 3 0 R /MediaBox [0 0 200 200] /Annots [6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 20 20] /Contents (ok) >>",
				"<< /Subtype /TrapNet /Rect [10 10 20 20] >>",
			},
		},
		{
			name: "duplicate Count on Pages",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 2 /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] /Tabs /S >>",
				"<< /Subtype /Text /Rect [10 10 20 20] /Contents (ok) >>",
			},
		},
		{
			name: "Count mismatch on Pages",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] /Tabs /S >>",
				"<< /Subtype /Text /Rect [10 10 20 20] /Contents (ok) >>",
			},
		},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Serialize(tt.objects))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []struct {
			name string
			fn   ruleFunc
		}{
			{"TabOrder", TabOrder},
			{"NoTrapNet", NoTrapNet},
			{"PrinterMarkNotTagged", PrinterMarkNotTagged},
			{"AlternativeDescription", AlternativeDescription},
			{"LinkContents", LinkContents},
		} {
			got, err := r.fn(t.Context(), doc)
			if err != nil {
				t.Fatalf("%s/%s: %v", tt.name, r.name, err)
			}
			for i := range got.Findings {
				if got.Findings[i].RuleID == "" {
					got.Findings[i].RuleID = got.RuleID
				}
			}
			if got.Outcome != rule.OutcomeUndecided || len(got.Findings) != 1 || got.Findings[0].Code != "page-tree-incomplete" {
				t.Errorf("%s/%s: got outcome=%s findings=%+v, want undecided page-tree-incomplete", tt.name, r.name, got.Outcome, got.Findings)
			}
			if err := got.Complete(t.Context()); err != nil {
				t.Errorf("%s/%s Complete: %v", tt.name, r.name, err)
			}
		}
	}

	// Proven failure on a readable page still wins over page-tree-incomplete across all 5 rules.
	docFail, err := facts.Open(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 8 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R 5 0 R 6 0 R 7 0 R] >>",
		"<< /Subtype /Text /Rect [10 10 20 20] >>",
		"<< /Subtype /TrapNet /Rect [10 10 20 20] >>",
		"<< /Subtype /PrinterMark /Rect [10 10 20 20] >>",
		"<< /Subtype /Link /Rect [10 10 20 20] >>",
		"<< /Type /StructTreeRoot /K 9 0 R >>",
		"<< /Type /StructElem /S /Annot /P 8 0 R /K << /Type /OBJR /Obj 6 0 R /Pg 3 0 R >> >>",
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		name, want string
		fn         ruleFunc
	}{
		{"TabOrder", "fail tabs-missing page-tree-incomplete", TabOrder},
		{"NoTrapNet", "fail page-tree-incomplete trapnet-annotation", NoTrapNet},
		{"PrinterMarkNotTagged", "fail page-tree-incomplete printermark-in-structure", PrinterMarkNotTagged},
		{"AlternativeDescription", "fail page-tree-incomplete description-missing", AlternativeDescription},
		{"LinkContents", "fail page-tree-incomplete description-missing", LinkContents},
	} {
		got, err := r.fn(t.Context(), docFail)
		if err != nil {
			t.Fatalf("fail/%s: %v", r.name, err)
		}
		summary := string(got.Outcome)
		for i, f := range got.Findings {
			summary += " " + f.Code
			if f.RuleID == "" {
				got.Findings[i].RuleID = got.RuleID
			}
		}
		if summary != r.want {
			t.Errorf("fail/%s: got %q, want %q", r.name, summary, r.want)
		}
		if err := got.Complete(t.Context()); err != nil {
			t.Errorf("fail/%s Complete: %v", r.name, err)
		}
	}

	// Nil document returns undecided page-tree-incomplete cleanly.
	res, err = TabOrder(t.Context(), nil)
	if err != nil || res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != "page-tree-incomplete" || res.Findings[0].RuleID != "page-tab-order-follows-structure" {
		t.Fatalf("nil doc: got %+v, %v", res, err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("nil doc Complete: %v", err)
	}
}

func TestAlternativeDescription(t *testing.T) {
	const (
		failMissing = "fail description-missing"
		failEmpty   = "fail description-empty"
		warnMissing = "warn description-missing"
		warnEmpty   = "warn description-empty"
		unknownDesc = "undecided description-unknown"
		incomplete  = "undecided structure-incomplete"
		visUnknown  = "undecided visibility-unknown"
	)
	ann := func(subtype, entries string) string { return "<< /Subtype /" + subtype + " " + entries + " >>" }

	for _, tt := range []struct{ name, want, kids, annot string }{
		{"hidden Link skipped", "not_applicable", "", ann("Link", "/F 2")},
		{"outside Link skipped", "not_applicable", "", ann("Link", "/Rect [300 10 310 20]")},
		{"Popup excluded", "not_applicable", "", ann("Popup", "")},
		{"Widget excluded", "not_applicable", "", ann("Widget", "")},
		{"PrinterMark excluded", "not_applicable", "", ann("PrinterMark", "")},
		{"TrapNet excluded", "not_applicable", "", ann("TrapNet", "")},
		{"Link excluded from AlternativeDescription", "not_applicable", in("Link", ""), ann("Link", "")},
		{"Link with Contents excluded from AlternativeDescription", "not_applicable", in("Link", ""), ann("Link", "/Contents (go)")},
		{"Square without description fails", failMissing, in("Annot", ""), ann("Square", "")},
		{"Square with Contents outside tree passes", "pass", "", ann("Square", "/Contents (caption)")},
		{"Movie missing both warns", warnMissing, in("Annot", ""), ann("Movie", "")},
		{"Square outside tree missing fails", failMissing, "", ann("Square", "")},
		{"Screen missing warns", warnMissing, in("Annot", ""), ann("Screen", "")},
		{"Watermark missing warns", warnMissing, in("Annot", ""), ann("Watermark", "")},
		{"3D missing warns", warnMissing, in("Annot", ""), ann("3D", "")},

		// Warning subtype whitespace/empty predicate coverage.
		{"Movie empty Contents warns", warnEmpty, "", ann("Movie", "/Contents ()")},
		{"Movie whitespace Contents warns", warnEmpty, in("Annot", ""), ann("Movie", "/Contents (   )")},
		{"Movie tab/cr/lf Contents warns", warnEmpty, "", ann("Movie", `/Contents (\t\r\n)`)},
		{"Movie NBSP Contents warns", warnEmpty, "", ann("Movie", "/Contents <FEFF00A0>")},
		{"Movie em-space Contents warns", warnEmpty, "", ann("Movie", "/Contents <FEFF2003>")},
		{"Movie line-sep Contents warns", warnEmpty, "", ann("Movie", "/Contents <FEFF2028>")},
		{"Movie text with spaces passes", "pass", "", ann("Movie", "/Contents ( clip )")},
		{"Movie with Alt passes", "pass", in("Annot", "/Alt (alt)"), ann("Movie", "")},
		{"Movie with ActualText passes", "pass", in("Annot", "/ActualText (clip)"), ann("Movie", "")},
		{"Movie empty Alt warns", warnEmpty, in("Annot", "/Alt ()"), ann("Movie", "")},
		{"Movie whitespace Alt warns", warnEmpty, in("Annot", "/Alt <FEFF00A0>"), ann("Movie", "")},
		{"Movie empty ActualText warns", warnEmpty, in("Annot", "/ActualText ()"), ann("Movie", "")},

		// Non-warning subtypes: empty/whitespace Contents, Alt, or ActualText fail.
		{"Text empty Contents fails", failEmpty, in("Annot", ""), ann("Text", "/Contents ()")},
		{"Text whitespace Contents fails", failEmpty, in("Annot", ""), ann("Text", "/Contents (   )")},
		{"Text NBSP Contents fails", failEmpty, in("Annot", ""), ann("Text", "/Contents <FEFF00A0>")},
		{"Text empty Alt fails", failEmpty, in("Annot", "/Alt ()"), ann("Text", "")},
		{"Text whitespace Alt fails", failEmpty, in("Annot", "/Alt (  )"), ann("Text", "")},
		{"Highlight empty Contents fails", failEmpty, in("Annot", ""), ann("Highlight", "/Contents ()")},
		{"Highlight empty Alt fails", failEmpty, in("Annot", "/Alt ()"), ann("Highlight", "")},
		{"Highlight empty Contents with valid Alt passes", "pass", in("Annot", "/Alt (note)"), ann("Highlight", "/Contents ()")},
		{"Highlight missing fails", failMissing, in("Annot", ""), ann("Highlight", "")},
		{"Sound missing fails", failMissing, in("Annot", ""), ann("Sound", "")},
		{"custom subtype missing fails", failMissing, in("Annot", ""), ann("FREETEXT", "")},
		{"custom subtype with Contents passes", "pass", "", ann("FREETEXT", "/Contents (note)")},
		{"custom subtype with Alt passes", "pass", in("Annot", "/Alt (note)"), ann("FREETEXT", "")},

		// Structure hierarchy: NonStruct, ancestor ActualText, Alt scope, Private, Hidden, unknown type, multi-element.
		{"Alt around NonStruct passes", "pass", "<< /S /Annot /Alt (desc) /K " + in("NonStruct", "") + " >>", ann("Text", "")},
		{"Alt further out on non-NonStruct does not count", failMissing, "<< /S /Annot /Alt (desc) /K " + in("Span", "") + " >>", ann("Text", "")},
		{"ActualText on ancestor passes", "pass", "<< /S /P /ActualText (desc) /K " + in("Annot", "") + " >>", ann("Text", "")},
		{"empty ActualText on ancestor fails Text", failEmpty, "<< /S /Document /ActualText () /K " + in("Annot", "") + " >>", ann("Text", "")},
		{"whitespace ActualText on ancestor fails Text", failEmpty, "<< /S /Sect /ActualText (   ) /K " + in("Annot", "") + " >>", ann("Text", "")},
		{"empty ActualText on own element fails Text", failEmpty, in("Annot", "/ActualText ()"), ann("Text", "")},
		{"ActualText on Movie ancestor passes", "pass", "<< /S /P /ActualText (desc) /K " + in("Annot", "") + " >>", ann("Movie", "")},
		{"ActualText on NonStruct itself passes", "pass", "<< /S /Annot /K " + in("NonStruct", "/ActualText (desc)") + " >>", ann("Text", "")},
		{"in Private without Contents undecided", unknownDesc, in("Private", "/Alt (desc)"), ann("Text", "")},
		{"below Private without Contents undecided", unknownDesc, "<< /S /Private /K " + in("Annot", "/Alt (desc)") + " >>", ann("Text", "")},
		{"in Private with Contents passes", "pass", in("Private", ""), ann("Text", "/Contents (ok)")},
		{"in unknown-type element undecided", unknownDesc, in("Bad", "/Alt (desc)"), ann("Text", "")},
		{"two elements disagreeing undecided", unknownDesc, in("Annot", "/Alt (desc)") + in("P", ""), ann("Text", "")},
		{"two elements both providing description pass", "pass", in("Annot", "/Alt (a)") + in("P", "/ActualText (b)"), ann("Text", "")},
		{"shared kids array without Contents undecided", unknownDesc, "<< /S /Annot /Alt (a) /K 8 0 R >> << /S /P /K 8 0 R >>", ann("Text", "")},
		{"shared kids array with Contents passes", "pass", "<< /S /Annot /Alt (a) /K 8 0 R >> << /S /P /K 8 0 R >>", ann("Text", "/Contents (ok)")},
		{"incomplete tree without Contents undecided", incomplete, "<< /Type /Lost >>", ann("Text", "")},
		{"incomplete tree with Contents passes", "pass", "<< /Type /Lost >>", ann("Text", "/Contents (ok)")},
		{"StructParent without OBJR does not supply Alt", failMissing, "<< /S /Annot /Alt (desc) >>", ann("Text", "/StructParent 0")},

		// Exemption and unreadable entries.
		{"outside MediaBox inside CropBox skipped", "not_applicable", "", ann("Text", "/Rect [210 10 220 20]")},
		{"perhaps exempt without description undecided", visUnknown, "", ann("Text", "/F /Hidden")},
		{"perhaps exempt with Contents passes", "pass", "", ann("Text", "/F /Hidden /Contents (ok)")},
		{"duplicate Contents without Alt undecided", unknownDesc, in("Annot", ""), ann("Text", "/Contents (a) /Contents (b)")},
		{"wrong-type Contents without Alt undecided", unknownDesc, in("Annot", ""), ann("Movie", "/Contents 5")},
		{"wrong-type Contents with Alt passes", "pass", in("Annot", "/Alt (ok)"), ann("Movie", "/Contents 5")},
		{"wrong-type Alt without Contents undecided", unknownDesc, in("Annot", "/Alt 5"), ann("Movie", "")},
		{"wrong-type ActualText without Contents undecided", unknownDesc, "<< /S /P /ActualText 5 /K " + in("Annot", "") + " >>", ann("Movie", "")},
		{"undecodable Contents without Alt undecided", unknownDesc, in("Annot", ""), ann("Text", "/Contents <9F>")},
		{"undecodable Contents with Alt passes", "pass", in("Annot", "/Alt (ok)"), ann("Text", "/Contents <9F>")},
		{"missing subtype undecided", "undecided type-missing", "", "<< /Rect [10 10 20 20] >>"},
	} {
		check(t, tt.name, AlternativeDescription, tt.want, tt.kids, "7 0 R", tt.annot, "[<< /Type /OBJR /Obj 7 0 R >>]")
	}

	// Check direct annotation dictionaries in the Annots array.
	check(t, "direct Text missing fails", AlternativeDescription, failMissing, "", ann("Text", ""))
	check(t, "direct Text with Contents passes", AlternativeDescription, "pass", "", ann("Text", "/Contents (ok)"))
	check(t, "direct Movie missing warns", AlternativeDescription, warnMissing, "", ann("Movie", ""))

	// ListedAgain() on owning element or intermediate ancestor must not accept
	// ActualText from only the first parent; own ActualText on the shared element
	// itself holds across all placements and passes.
	check(t, "ListedAgain owning Annot under first parent with ActualText stays undecided", AlternativeDescription, unknownDesc,
		"<< /S /P /ActualText (desc) /K 8 0 R >> << /S /P /K 8 0 R >>", "7 0 R",
		ann("Text", ""), "<< /S /Annot /K << /Type /OBJR /Obj 7 0 R >> >>")
	check(t, "ListedAgain intermediate Span under first parent with ActualText stays undecided", AlternativeDescription, unknownDesc,
		"<< /S /P /ActualText (desc) /K 8 0 R >> << /S /P /K 8 0 R >>", "7 0 R",
		ann("Text", ""), "<< /S /Span /K << /S /Annot /K << /Type /OBJR /Obj 7 0 R >> >> >>")
	check(t, "ListedAgain owning Annot with own ActualText passes", AlternativeDescription, "pass",
		"<< /S /P /K 8 0 R >> << /S /P /K 8 0 R >>", "7 0 R",
		ann("Text", ""), "<< /S /Annot /ActualText (own) /K << /Type /OBJR /Obj 7 0 R >> >>")
	check(t, "ListedAgain intermediate Span with own ActualText passes", AlternativeDescription, "pass",
		"<< /S /P /K 8 0 R >> << /S /P /K 8 0 R >>", "7 0 R",
		ann("Text", ""), "<< /S /Span /ActualText (own) /K << /S /Annot /K << /Type /OBJR /Obj 7 0 R >> >> >>")

	// Fail takes precedence over warn and undecided.
	check(t, "fail beside warn", AlternativeDescription, "fail description-missing description-missing", "", "7 0 R 8 0 R",
		ann("Movie", ""), ann("Text", ""))
	check(t, "unreadable beside fail", AlternativeDescription, "fail wrong-type description-missing", "", "9 7 0 R",
		ann("Text", ""))
}

func TestLinkContents(t *testing.T) {
	const (
		failMissing = "fail description-missing"
		failEmpty   = "fail description-empty"
		unknownDesc = "undecided description-unknown"
		visUnknown  = "undecided visibility-unknown"
	)
	link := func(entries string) string { return "<< /Subtype /Link " + entries + " >>" }
	for _, tt := range []struct{ name, want, kids, annot string }{
		{"Link with Contents passes", "pass", in("Link", ""), link("/Contents (Example site)")},
		{"Link with Contents outside tree passes", "pass", "", link("/Contents (Example site)")},
		{"Link with text and spaces passes", "pass", "", link("/Contents ( go )")},
		{"Link with Contents and Alt passes", "pass", in("Link", "/Alt (alt)"), link("/Contents (caption)")},
		{"Link missing Contents fails", failMissing, in("Link", ""), link("")},
		{"Link outside tree missing Contents fails", failMissing, "", link("")},
		{"Link with Alt only fails (7.18.5 requires Contents)", failMissing, in("Link", "/Alt (alt)"), link("")},
		{"Link with ActualText only fails (7.18.5 requires Contents)", failMissing, in("Link", "/ActualText (go)"), link("")},
		{"Link with ancestor ActualText only fails", failMissing, "<< /S /P /ActualText (desc) /K " + in("Link", "") + " >>", link("")},
		{"Link empty Contents fails", failEmpty, in("Link", ""), link("/Contents ()")},
		{"Link whitespace Contents fails", failEmpty, in("Link", ""), link("/Contents (   )")},
		{"Link tab/cr/lf Contents fails", failEmpty, "", link(`/Contents (\t\r\n)`)},
		{"Link NBSP Contents fails", failEmpty, "", link("/Contents <FEFF00A0>")},
		{"Link em-space Contents fails", failEmpty, "", link("/Contents <FEFF2003>")},
		{"Link line-sep Contents fails", failEmpty, "", link("/Contents <FEFF2028>")},
		{"Link empty Contents even with Alt fails", failEmpty, in("Link", "/Alt (alt)"), link("/Contents ()")},
		{"hidden Link skipped", "not_applicable", "", link("/F 2")},
		{"outside CropBox Link skipped", "not_applicable", "", link("/Rect [300 10 310 20]")},
		{"outside MediaBox inside CropBox skipped", "not_applicable", "", link("/Rect [210 10 220 20]")},
		{"non-Link subtype skipped", "not_applicable", "", "<< /Subtype /Text >>"},
		{"perhaps exempt without Contents undecided", visUnknown, "", link("/F /Hidden")},
		{"perhaps exempt with empty Contents undecided", visUnknown, "", link("/F /Hidden /Contents ()")},
		{"perhaps exempt with unreadable Contents undecided", visUnknown, "", link("/F /Hidden /Contents 5")},
		{"perhaps exempt with Contents passes", "pass", "", link("/F /Hidden /Contents (ok)")},
		{"wrong-type Contents undecided", unknownDesc, in("Link", "/Alt (ok)"), link("/Contents 5")},
		{"duplicate Contents undecided", unknownDesc, in("Link", ""), link("/Contents (a) /Contents (b)")},
		{"undecodable Contents undecided", unknownDesc, in("Link", "/Alt (ok)"), link("/Contents <9F>")},
		{"proven-undefined Contents fails as missing", failMissing, "", link("/Contents 99 0 R")},
		{"cyclic Contents reference undecided", unknownDesc, "", link("/Contents 8 0 R")},
		{"missing subtype undecided", "undecided type-missing", "", "<< /Rect [10 10 20 20] >>"},
	} {
		check(t, tt.name, LinkContents, tt.want, tt.kids, "7 0 R", tt.annot, "8 0 R")
	}
	check(t, "direct Link missing fails", LinkContents, failMissing, "", link(""))
	check(t, "direct Link with Contents passes", LinkContents, "pass", "", link("/Contents (ok)"))
	check(t, "two missing Links fail twice", LinkContents, "fail description-missing description-empty", "", "7 0 R 8 0 R",
		link(""), link("/Contents (  )"))
	check(t, "unreadable beside failing Link still fails", LinkContents, "fail wrong-type description-missing", "", "9 7 0 R",
		link(""))
}

// ISO 14289-1:2014 7.18.2 (Matterhorn 28-006): annotations of subtypes not
// defined in ISO 32000-1 must satisfy 7.18.1 (and 7.18.3 applies to all pages
// with annotations).
func TestUnknownSubtypeAnnotationRules(t *testing.T) {
	custom := func(extra string) string { return "<< /Subtype /Stamp3D /Rect [10 10 20 20] " + extra + " >>" }
	check(t, "unknown subtype untagged fails TaggedAnnot", TaggedAnnot, "fail annotation-not-in-structure", "", "7 0 R", custom("/Contents (ok)"))
	check(t, "unknown subtype in P fails TaggedAnnot", TaggedAnnot, "fail annotation-in-other-element", in("P", ""), "7 0 R", custom("/Contents (ok)"))
	check(t, "unknown subtype in Annot passes TaggedAnnot", TaggedAnnot, "pass", in("Annot", ""), "7 0 R", custom("/Contents (ok)"))

	check(t, "unknown subtype without description fails AlternativeDescription", AlternativeDescription, "fail description-missing", in("Annot", ""), "7 0 R", custom(""))
	check(t, "unknown subtype with Contents passes AlternativeDescription", AlternativeDescription, "pass", in("Annot", ""), "7 0 R", custom("/Contents (ok)"))
	check(t, "unknown subtype with Alt passes AlternativeDescription", AlternativeDescription, "pass", in("Annot", "/Alt (ok)"), "7 0 R", custom(""))

	runPages(t, "unknown subtype without Tabs fails TabOrder", TabOrder, "fail tabs-missing", "", []string{"/Annots [5 0 R]"}, custom("/Contents (ok)"))
	runPages(t, "unknown subtype with Tabs R fails TabOrder", TabOrder, "fail tabs-not-structure", "", []string{"/Annots [5 0 R] /Tabs /R"}, custom("/Contents (ok)"))
	runPages(t, "unknown subtype with Tabs S passes TabOrder", TabOrder, "pass", "", []string{"/Annots [5 0 R] /Tabs /S"}, custom("/Contents (ok)"))
}

// Many annotations in one element with long Alt and ActualText finish quickly.
func TestAlternativeDescriptionLongTextsAreReadOnce(t *testing.T) {
	const n = 4000
	long := "(" + strings.Repeat(" ", 1<<20) + ")"
	var kids, annots strings.Builder
	var objects []string
	for i := range n {
		fmt.Fprintf(&kids, "<< /Type /OBJR /Obj %d 0 R >> ", 7+i)
		fmt.Fprintf(&annots, "%d 0 R ", 7+i)
		objects = append(objects, "<< /Subtype /Movie /Rect [10 10 20 20] >>")
	}
	start := time.Now()
	check(t, "long texts", AlternativeDescription, "warn"+strings.Repeat(" description-empty", n),
		"<< /S /P /ActualText "+long+" /K << /S /Annot /Alt "+long+" /K ["+kids.String()+"] >> >>",
		annots.String(), objects...)
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
}

// Reaching maxNodes while reading annotations never turns any of the annotation
// rules into pass or not_applicable, and failures seen before the limit survive.
func TestAnnotationNodeLimit(t *testing.T) {
	const n = 3000
	pages := make([]string, n)
	objects := []string{""}
	var refs strings.Builder
	for i := range n {
		pages[i] = fmt.Sprintf("/Annots %d 0 R", 4+n)
		fmt.Fprintf(&refs, "%d 0 R ", 5+n+i)
		objects = append(objects, "<< /Subtype /Link /Rect [10 10 20 20] /Contents (ok) >>")
	}
	objects[0] = "[" + refs.String() + "]"

	// Without any failure before limit: NoTrapNet, PrinterMarkNotTagged,
	// AlternativeDescription and LinkContents must be undecided (never pass or not_applicable).
	runPages(t, "NoTrapNet at limit", NoTrapNet, "undecided node-limit", "", pages, objects...)
	runPages(t, "PrinterMarkNotTagged at limit", PrinterMarkNotTagged, "undecided node-limit", "", pages, objects...)
	runPages(t, "AlternativeDescription at limit", AlternativeDescription, "undecided node-limit", "", pages, objects...)
	runPages(t, "LinkContents at limit", LinkContents, "undecided node-limit", "", pages, objects...)

	// With a TrapNet before the limit: NoTrapNet fails (fail over undecided).
	objects[1] = "<< /Subtype /TrapNet /Rect [10 10 20 20] >>"
	runPages(t, "NoTrapNet fail survives limit", NoTrapNet, "fail trapnet-annotation node-limit", "", pages, objects...)

	// With a non-warning annotation missing Contents before limit: AlternativeDescription fails.
	objects[1] = "<< /Subtype /Text /Rect [10 10 20 20] >>"
	runPages(t, "AlternativeDescription fail survives limit", AlternativeDescription, "fail description-missing node-limit", "", pages, objects...)

	// With a Link missing Contents before limit: LinkContents fails.
	objects[1] = "<< /Subtype /Link /Rect [10 10 20 20] >>"
	runPages(t, "LinkContents fail survives limit", LinkContents, "fail description-missing node-limit", "", pages, objects...)
}
