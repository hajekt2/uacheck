package main

import (
	"bytes"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestAnnotationConformanceCLICheckShowExplainAndRepair(t *testing.T) {
	needsSafeInput(t)
	const (
		altRule  = "annotation-alternative-description"
		trapRule = "no-trapnet-annotations"
		pmRule   = "printermark-annotation-not-tagged"
		tabRule  = "page-tab-order-follows-structure"
	)

	dir := t.TempDir()

	// Red PDF: triggers all 4 migrated rules simultaneously:
	// - Text annotation (obj 5) without Contents/Alt/ActualText -> fails altRule
	// - TrapNet annotation (obj 6) -> fails trapRule
	// - PrinterMark annotation (obj 7) tagged in Private -> fails pmRule
	// - Page 1 has annotations and Tabs /R -> fails tabRule
	redPath := writePDF(t, dir, "red.pdf", pdftest.Annotated(
		"/K [<< /S /Annot /K << /Type /OBJR /Obj 5 0 R >> >> << /S /Private /K << /Type /OBJR /Obj 7 0 R >> >>]",
		[]string{"/Tabs /R /Annots [5 0 R 6 0 R 7 0 R]"},
		"<< /Subtype /Text /Rect [10 20 30 40] >>",
		"<< /Subtype /TrapNet /Rect [50 20 70 40] >>",
		"<< /Subtype /PrinterMark /Rect [80 20 90 40] >>",
	))

	code, out, _ := check("-format", "json", "-rules", redPath)
	if code != ExitFindings {
		t.Fatalf("red check exit = %d, want %d\n%s", code, ExitFindings, out)
	}
	rep := decodeReport(t, out)

	byRule := map[string]rule.Finding{}
	for _, f := range rep.Findings {
		switch f.RuleID {
		case altRule, trapRule, pmRule, tabRule:
			byRule[f.RuleID] = f
		}
	}
	for _, want := range []struct {
		id     string
		code   string
		on     rule.Place
		page   int
		object string
	}{
		{altRule, "description-missing", rule.OnAnnotation, 1, "5 0 R"},
		{trapRule, "trapnet-annotation", rule.OnAnnotation, 1, "6 0 R"},
		{pmRule, "printermark-in-structure", rule.OnAnnotation, 1, "7 0 R"},
		{tabRule, "tabs-not-structure", rule.OnPage, 1, ""},
	} {
		f, ok := byRule[want.id]
		if !ok {
			t.Fatalf("missing finding for %s", want.id)
		}
		if f.Outcome != rule.OutcomeFail || f.Code != want.code || f.Location.On != want.on || f.Location.Page != want.page {
			t.Errorf("%s finding = %+v, want fail/%s on %s page %d", want.id, f, want.code, want.on, want.page)
		}
		showCode, showOut, _ := show(redPath, f.ID, "-format", "json")
		shown := decodeShown(t, showOut)
		if showCode != ExitFindings || !shown.Found || shown.Finding.RuleID != want.id || shown.Finding.Location.Object != want.object {
			t.Errorf("show %s: exit=%d shown=%+v want obj %q", want.id, showCode, shown, want.object)
		}
		if want.id == tabRule && shown.Finding.Facts["tabs"] != "R" {
			t.Errorf("show tabRule facts = %+v, want tabs=R", shown.Finding.Facts)
		}
		var explained, log bytes.Buffer
		if exCode := runExplain([]string{want.id}, &explained, &log); exCode != ExitOK || !strings.Contains(explained.String(), want.id) {
			t.Errorf("explain %s: exit=%d out=%q log=%q", want.id, exCode, explained.String(), log.String())
		}
	}

	// Green PDF: add Contents to Text, remove TrapNet, untag PrinterMark, set Tabs /S.
	greenPath := writePDF(t, dir, "green.pdf", pdftest.Annotated(
		"/K [<< /S /Annot /K << /Type /OBJR /Obj 5 0 R >> >>]",
		[]string{"/Tabs /S /Annots [5 0 R 6 0 R]"},
		"<< /Subtype /Text /Rect [10 20 30 40] /Contents (Helpful note) >>",
		"<< /Subtype /PrinterMark /Rect [80 20 90 40] >>",
	))

	_, greenOut, _ := check("-format", "json", "-rules", greenPath)
	greenRep := decodeReport(t, greenOut)
	for _, r := range greenRep.Rules {
		switch r.RuleID {
		case altRule, trapRule, pmRule, tabRule:
			if r.Outcome != rule.OutcomePass {
				t.Errorf("green %s = %s (counts=%+v), want pass", r.RuleID, r.Outcome, r.Counts)
			}
		}
	}

	// Tabs name with control/non-ASCII bytes is escaped via rule.EscapeName in show JSON.
	escapedPath := writePDF(t, dir, "tabs-escaped.pdf", pdftest.Annotated(
		"/K [<< /S /Annot /K << /Type /OBJR /Obj 5 0 R >> >>]",
		[]string{"/Tabs /A#0AB#1B#5B31m#FF /Annots [5 0 R]"},
		"<< /Subtype /Text /Rect [10 20 30 40] /Contents (ok) >>",
	))
	_, escCheckOut, _ := check("-format", "json", "-rules", escapedPath)
	escRep := decodeReport(t, escCheckOut)
	var tabFindingID string
	for _, f := range escRep.Findings {
		if f.RuleID == tabRule {
			tabFindingID = f.ID
			break
		}
	}
	if tabFindingID == "" {
		t.Fatalf("missing %s finding on escaped Tabs PDF", tabRule)
	}
	escShowCode, escShowOut, _ := show(escapedPath, tabFindingID, "-format", "json")
	if escShowCode != ExitFindings {
		t.Fatalf("show escaped Tabs exit = %d, want %d\n%s", escShowCode, ExitFindings, escShowOut)
	}
	if strings.ContainsRune(escShowOut, '\uFFFD') || strings.Contains(escShowOut, "\x1b") {
		t.Fatalf("show escaped Tabs output contains raw control or replacement rune: %q", escShowOut)
	}
	escShown := decodeShown(t, escShowOut)
	if !escShown.Found || escShown.Finding.Facts["tabs"] != "A#0AB#1B#5B31m#FF" {
		t.Fatalf("show escaped Tabs = %+v, want facts.tabs=%q", escShown, "A#0AB#1B#5B31m#FF")
	}
}
