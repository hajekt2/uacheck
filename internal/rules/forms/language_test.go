package forms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func damagedFormPDF(data []byte) []byte {
	at := bytes.LastIndex(data, []byte("startxref\n")) + len("startxref\n")
	return append(append(bytes.Clone(data[:at]), '1'), data[at:]...)
}

func runFormLang(t *testing.T, data []byte) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	res, err := FieldTextDeclaresLanguage(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("result.Complete failed: %v (result=%+v)", err, res)
	}
	return res
}

func formLangDoc(catalogExtra, pageExtra, rootExtra string, extra ...string) []byte {
	cat := "<< /Type /Catalog /Pages 2 0 R " + catalogExtra
	if rootExtra != "" {
		cat += " /StructTreeRoot 4 0 R"
	}
	cat += " >>"
	root := "<< /Type /StructTreeRoot " + rootExtra + " >>"
	if rootExtra == "" {
		root = "null"
	}
	objects := []string{
		cat,
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] " + pageExtra + " >>",
		root,
	}
	objects = append(objects, extra...)
	return pdftest.Serialize(objects)
}

func TestFormFieldTextDeclaresLanguageCore(t *testing.T) {
	tests := []struct {
		name        string
		data        []byte
		wantOutcome rule.Outcome
		wantCounts  rule.Counts
		wantCodes   []string
	}{
		{
			name:        "no AcroForm",
			data:        formLangDoc("", "", ""),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "empty Fields",
			data:        formLangDoc("/AcroForm << /Fields [] >>", "", ""),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "field without TU",
			data:        formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "field with blank TU",
			data:        formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU ( \t\n ) >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "field with NUL-only single-byte TU",
			data:        formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU <00> >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "field with NUL-only UTF-16BE TU",
			data:        formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU <FEFF0000> >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "widgetless field without Lang fails",
			data:        formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU (Your name) >>"),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-missing"},
		},
		{
			name:        "widgetless field with catalog Lang passes",
			data:        formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU (Your name) >>"),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "widgetless field with empty catalog Lang fails",
			data:        formLangDoc("/Lang () /AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU (Your name) >>"),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name:        "widget with empty catalog Lang fails with language-empty",
			data:        formLangDoc("/Lang () /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "", "<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>"),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "merged widget with own Form element Lang passes",
			data: formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 4 0 R /Lang (en) /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "own element empty Lang blocks catalog Lang and outer Lang",
			data: formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 7 0 R /Lang () /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang (de) /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "own element Lang overrides empty outer Lang",
			data: formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 7 0 R /Lang (en) /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang () /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "outer ancestor Lang without catalog Lang is undecided (description-language-only-further-out)",
			data: formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang (en) /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{codeLangOnlyFurtherOut},
		},
		{
			name: "outer ancestor Lang with catalog Lang passes",
			data: formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang (fr) /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "outer ancestor empty Lang blocks catalog Lang",
			data: formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang (  ) /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "single-byte NUL Lang on Form element shadows catalog Lang",
			data: formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 4 0 R /Lang <00> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "UTF-16BE NUL Lang on Form element shadows catalog Lang",
			data: formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 4 0 R /Lang <FEFF0000> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "trailing NUL Lang EN-US\\x00 on Form element passes",
			data: formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Widget /FT /Tx /T (a) /TU (Your name) /Rect [10 10 50 50] >>",
				"<< /Type /StructElem /S /Form /P 4 0 R /Lang <454E2D555300> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "field group where parent and child both have TU produces two distinct findings",
			data: formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [6 0 R]", "",
				"<< /FT /Tx /T (group) /TU (Group description) /Kids [6 0 R] >>",
				"<< /Subtype /Widget /FT /Tx /T (item) /TU (Item description) /Parent 5 0 R /Rect [10 10 50 50] >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"language-missing", "language-missing"},
		},
		{
			name: "self-looping field without Lang fails without hanging",
			data: formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "",
				"<< /FT /Tx /T (self) /TU (Desc) /Kids [5 0 R] >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-missing"},
		},
		{
			name: "two-node cycle in Kids never falsely passes",
			data: formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "", "",
				"<< /FT /Tx /T (a) /Kids [6 0 R] >>",
				"<< /FT /Tx /T (b) /TU (Desc) /Kids [5 0 R] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyKidLoop},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := runFormLang(t, tt.data)
			if res.Outcome != tt.wantOutcome || res.Counts != tt.wantCounts {
				t.Fatalf("got %s %+v (findings=%+v), want %s %+v", res.Outcome, res.Counts, res.Findings, tt.wantOutcome, tt.wantCounts)
			}
			var gotCodes []string
			for _, f := range res.Findings {
				gotCodes = append(gotCodes, f.Code)
				if f.Code == codeLangOnlyFurtherOut && f.Message != msgLangOnlyFurtherOut {
					t.Errorf("outer-tag message = %q, want %q", f.Message, msgLangOnlyFurtherOut)
				}
			}
			if strings.Join(gotCodes, ",") != strings.Join(tt.wantCodes, ",") {
				t.Errorf("codes = %v, want %v", gotCodes, tt.wantCodes)
			}
		})
	}
}

func TestFormFieldTextDeclaresLanguageMultiWidgetAndUndecided(t *testing.T) {
	// Two widgets under one field: one with own Lang, one with outer-only Lang -> undecided.
	oneOuter := formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [6 0 R 7 0 R]", "/K [8 0 R 10 0 R]",
		"<< /FT /Tx /T (multi) /TU (Pick one) /Kids [6 0 R 7 0 R] >>",
		"<< /Subtype /Widget /Rect [10 10 20 20] /Parent 5 0 R >>",
		"<< /Subtype /Widget /Rect [30 10 40 20] /Parent 5 0 R >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /Lang (en) /K << /Type /OBJR /Obj 6 0 R >> >>",
		"<< /Type /StructElem /S /Form /P 10 0 R /K << /Type /OBJR /Obj 7 0 R >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Lang (fr) /K [9 0 R] >>",
	)
	if res := runFormLang(t, oneOuter); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != codeLangOnlyFurtherOut {
		t.Fatalf("one outer widget: got %+v", res)
	}

	// Private element with Lang never falsely passes.
	inPrivate := formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R]",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] >>",
		"<< /Type /StructElem /S /Private /P 4 0 R /Lang (en) /K << /Type /OBJR /Obj 5 0 R >> >>",
	)
	if res := runFormLang(t, inPrivate); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "language-unknown" {
		t.Fatalf("Private Lang: got %+v", res)
	}

	// Duplicate ParentTree Nums key yields undecided.
	dupPT := formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R 7 0 R] /ParentTree << /Nums [0 6 0 R 0 7 0 R] >>",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] /StructParent 0 >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /Lang (en) >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /Lang (fr) >>",
	)
	if res := runFormLang(t, dupPT); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "structure-incomplete" {
		t.Fatalf("duplicate ParentTree key: got %+v", res)
	}

	// Two parent fields sharing the same widget inside a ListedAgain element with
	// a tree gap must produce distinct finding IDs (Complete succeeds).
	sharedWidget := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R 6 0 R] >>", "/Annots [7 0 R]", "/K [9 0 R 10 0 R << /Type /Lost >>]",
		"<< /FT /Tx /T (same) /TU (First desc) /Kids [7 0 R] >>",
		"<< /FT /Tx /T (same) /TU (Second desc) /Kids [7 0 R] >>",
		"<< /Subtype /Widget /Rect [10 10 50 50] >>",
		"<< /Type /StructElem /S /Form /P 9 0 R /K << /Type /OBJR /Obj 7 0 R >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /K [8 0 R] >>",
		"<< /Type /StructElem /S /Div /P 4 0 R /K [8 0 R] >>",
	)
	if res := runFormLang(t, sharedWidget); res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 2 {
		t.Fatalf("shared widget ListedAgain: got %+v, want 2 undecided findings", res)
	}

	// Unreadable /Kids on parent field without /TU must be undecided (not not_applicable or pass).
	unreadableKidsOnly := formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "",
		"<< /FT /Tx /T (group) /Kids 42 >>",
	)
	if res := runFormLang(t, unreadableKidsOnly); res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Code != facts.WhyWrongType {
		t.Fatalf("unreadable Kids on parent without TU: got %+v, want undecided/wrong-type", res)
	}
	unreadableKidWithSiblingPass := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R 6 0 R] >>", "", "",
		"<< /FT /Tx /T (group) /Kids [7 0 R] >>",
		"<< /FT /Tx /T (ok) /TU (Good) >>",
		"42",
	)
	if res := runFormLang(t, unreadableKidWithSiblingPass); res.Outcome != rule.OutcomeUndecided || res.Counts.Passed != 1 || len(res.Findings) != 1 || res.Findings[0].Code != facts.WhyWrongType {
		t.Fatalf("unreadable kid beside passing sibling: got %+v, want undecided with Passed=1", res)
	}

	// Unreadable /Kids on parent field WITH /TU must also be undecided (not fail or pass).
	unreadableKidsWithTU := formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "",
		"<< /FT /Tx /T (group) /TU (Group desc) /Kids 42 >>",
	)
	if res := runFormLang(t, unreadableKidsWithTU); res.Outcome != rule.OutcomeUndecided || res.Counts.Failed != 0 || res.Findings[0].Code != facts.WhyWrongType {
		t.Fatalf("unreadable Kids on parent with TU (no Lang): got %+v, want undecided/wrong-type", res)
	}
	unreadableKidsWithTUAndLang := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "", "",
		"<< /FT /Tx /T (group) /TU (Group desc) /Kids 42 >>",
	)
	if res := runFormLang(t, unreadableKidsWithTUAndLang); res.Outcome != rule.OutcomeUndecided || res.Counts.Passed != 0 || res.Findings[0].Code != facts.WhyWrongType {
		t.Fatalf("unreadable Kids on parent with TU (with Lang): got %+v, want undecided/wrong-type", res)
	}

	// Merged field+widget with unreadable /TU or unreadable /Kids reports
	// OnAnnotation with page 1 and BBox instead of OnDocument.
	mergedBadTU := formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU 42 /Rect [10 20 50 60] >>",
	)
	if res := runFormLang(t, mergedBadTU); res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Location.On != rule.OnAnnotation || res.Findings[0].Location.Page != 1 || res.Findings[0].Location.BBox == nil {
		t.Fatalf("merged field+widget bad TU location: got %+v, want OnAnnotation page=1 with BBox", res.Findings)
	}
	mergedBadKids := formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "",
		"<< /Subtype /Widget /FT /Tx /T (a) /Kids 42 /Rect [10 20 50 60] >>",
	)
	if res := runFormLang(t, mergedBadKids); res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 || res.Findings[0].Location.On != rule.OnAnnotation || res.Findings[0].Location.Page != 1 || res.Findings[0].Location.BBox == nil {
		t.Fatalf("merged field+widget bad Kids location: got %+v, want OnAnnotation page=1 with BBox", res.Findings)
	}

	// Catalog /Lang (en) with unreadable /StructParent on widget -> undecided (not pass).
	badStructParentWidget := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] /StructParent (bad) >>",
	)
	if res := runFormLang(t, badStructParentWidget); res.Outcome != rule.OutcomeUndecided || res.Counts.Passed != 0 || res.Findings[0].Code != facts.WhyWrongType {
		t.Fatalf("widget bad StructParent with catalog Lang: got %+v, want undecided/wrong-type", res)
	}

	// Unreadable /Obj elsewhere in structure tree sets openSuspectRef for unlisted widget.
	openSuspectWidget := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R]",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Obj 1 0 R /Obj 2 0 R >>",
	)
	if res := runFormLang(t, openSuspectWidget); res.Outcome != rule.OutcomeUndecided || res.Counts.Passed != 0 || res.Findings[0].Code != "structure-reference-ambiguous" {
		t.Fatalf("widget with openSuspectRef: got %+v, want undecided/structure-reference-ambiguous", res)
	}

	// Shared OBJR array on widget -> undecided (structure-reference-ambiguous).
	sharedWidgetOBJR := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R 7 0 R]",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /Lang (en) /K 8 0 R >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /Lang (fr) /K 8 0 R >>",
		"[<< /Type /OBJR /Obj 5 0 R >>]",
	)
	if res := runFormLang(t, sharedWidgetOBJR); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "structure-reference-ambiguous" {
		t.Fatalf("shared widget OBJR: got %+v, want undecided/structure-reference-ambiguous", res)
	}

	// Lossy structure tree for unlisted widget -> undecided (structure-incomplete).
	lossyWidgetTree := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [<< /Type /Lost >>]",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] >>",
	)
	if res := runFormLang(t, lossyWidgetTree); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "structure-incomplete" {
		t.Fatalf("lossy widget tree: got %+v, want undecided/structure-incomplete", res)
	}

	// Malformed Obj reference without Type for widget -> undecided.
	suspectWidgetRef := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R]",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /Lang () /K [<< /Obj 5 0 R >>] >>",
	)
	if res := runFormLang(t, suspectWidgetRef); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "structure-reference-ambiguous" {
		t.Fatalf("suspect widget ref: got %+v, want undecided/structure-reference-ambiguous", res)
	}

	// Unknown catalog language with an outer tag -> catalog-lang-wrong-type (not outer-tag).
	unknownCatalogWithOuter := formLangDoc("/Lang 42 /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [7 0 R]",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] >>",
		"<< /Type /StructElem /S /Form /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Lang (fr) /K [6 0 R] >>",
	)
	if res := runFormLang(t, unknownCatalogWithOuter); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "catalog-lang-wrong-type" {
		t.Fatalf("unknown catalog with outer tag: got %+v, want undecided/catalog-lang-wrong-type", res)
	}

	// Unknown catalog language merged from child widget to parent field with /TU.
	unknownCatalogFromChildWidget := formLangDoc("/Lang 42 /AcroForm << /Fields [5 0 R] >>", "/Annots [6 0 R]", "",
		"<< /FT /Tx /T (group) /TU (Group desc) /Kids [6 0 R] >>",
		"<< /Subtype /Widget /Rect [10 10 50 50] /Parent 5 0 R >>",
	)
	if res := runFormLang(t, unknownCatalogFromChildWidget); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "catalog-lang-wrong-type" {
		t.Fatalf("unknown catalog merged from child widget: got %+v, want undecided/catalog-lang-wrong-type", res)
	}

	// Depth-limit KidsWhy in AcroForm /Fields hierarchy -> undecided (depth-limit).
	const formDepth = 260
	depthObjs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) /AcroForm << /Fields [5 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"null",
	}
	for i := 0; i < formDepth; i++ {
		tu := ""
		if i == 0 {
			tu = " /TU (Top desc)"
		}
		if i+1 < formDepth {
			depthObjs = append(depthObjs, fmt.Sprintf("<< /FT /Tx /T (f%d)%s /Kids [%d 0 R] >>", i, tu, 5+i+1))
		} else {
			depthObjs = append(depthObjs, fmt.Sprintf("<< /FT /Tx /T (f%d) >>", i))
		}
	}
	if res := runFormLang(t, pdftest.Serialize(depthObjs)); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != facts.WhyDepthLimit {
		t.Fatalf("form depth limit: got %+v, want undecided/depth-limit", res)
	}
	// Depth-limit KidsWhy when NO node in the chain has /TU must also yield undecided.
	depthNoTU := append([]string(nil), depthObjs...)
	depthNoTU[4] = "<< /FT /Tx /T (f0) /Kids [6 0 R] >>"
	if res := runFormLang(t, pdftest.Serialize(depthNoTU)); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != facts.WhyDepthLimit {
		t.Fatalf("form depth limit without TU: got %+v, want undecided/depth-limit", res)
	}

	// Empty /Lang () on Private element is undecided, not fail.
	privateEmptyLang := formLangDoc("/Lang (en) /AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [6 0 R]",
		"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] >>",
		"<< /Type /StructElem /S /Private /P 4 0 R /Lang () /K << /Type /OBJR /Obj 5 0 R >> >>",
	)
	if res := runFormLang(t, privateEmptyLang); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "language-unknown" {
		t.Fatalf("Private empty Lang: got %+v, want undecided/language-unknown", res)
	}

	// evalUnreached invalid/detached/RoleMap-Private/reached-Private-ancestor cases.
	for name, data := range map[string][]byte{
		"ParentTree Type Bogus": formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
			"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] /StructParent 0 >>",
			"<< /Type /Bogus /S /Form /P 4 0 R /Lang (en) >>",
		),
		"ParentTree reached Private ancestor": formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/K [7 0 R] /ParentTree << /Nums [0 6 0 R] >>",
			"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] /StructParent 0 >>",
			"<< /Type /StructElem /S /Form /P 7 0 R /Lang (en) >>",
			"<< /Type /StructElem /S /Private /P 4 0 R >>",
		),
		"ParentTree RoleMap Private": formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/RoleMap << /MyPriv /Private >> /ParentTree << /Nums [0 6 0 R] >>",
			"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] /StructParent 0 >>",
			"<< /Type /StructElem /S /MyPriv /P 4 0 R /Lang (en) >>",
		),
		"ParentTree detached P NotARoot": formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
			"<< /Subtype /Widget /FT /Tx /T (a) /TU (Desc) /Rect [10 10 50 50] /StructParent 0 >>",
			"<< /Type /StructElem /S /Form /P << /Type /NotARoot >> /Lang (en) >>",
		),
		"Fields 0 0 R":                  damagedFormPDF(formLangDoc("/AcroForm << /Fields [0 0 R] >>", "", "")),
		"Catalog Lang <01>":             formLangDoc("/Lang <01> /AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU (Desc) >>"),
		"Catalog Lang <EFBBBF80>":       formLangDoc("/Lang <EFBBBF80> /AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU (Desc) >>"),
		"Catalog Lang <EFBBBF1B656E1B>": formLangDoc("/Lang <EFBBBF1B656E1B> /AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU (Desc) >>"),
	} {
		t.Run(name, func(t *testing.T) {
			if res := runFormLang(t, data); res.Outcome != rule.OutcomeUndecided {
				t.Errorf("%s: got %s %+v, want undecided", name, res.Outcome, res.Findings)
			}
		})
	}

	// Unreadable AcroForm / Fields / TU / Subtype / Catalog Lang.
	for name, data := range map[string][]byte{
		"AcroForm wrong type":  formLangDoc("/AcroForm 9", "", ""),
		"Fields wrong type":    formLangDoc("/AcroForm << /Fields 9 >>", "", ""),
		"Fields item non-dict": formLangDoc("/AcroForm << /Fields [(name)] >>", "", ""),
		"TU wrong type":        formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU 5 >>"),
		"Subtype wrong type":   formLangDoc("/AcroForm << /Fields [5 0 R] >>", "", "", "<< /Subtype 5 /FT /Tx /T (a) /TU (Desc) >>"),
		"Catalog Lang bad":     formLangDoc("/Lang 5 /AcroForm << /Fields [5 0 R] >>", "", "", "<< /FT /Tx /T (a) /TU (Desc) >>"),
	} {
		t.Run(name, func(t *testing.T) {
			if res := runFormLang(t, data); res.Outcome != rule.OutcomeUndecided {
				t.Errorf("%s: got %s %+v, want undecided", name, res.Outcome, res.Findings)
			}
		})
	}
}

func TestFormFieldTextDeclaresLanguageWideTreePerformance(t *testing.T) {
	const wide = 20000
	objects := make([]string, 0, wide+4)
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R /AcroForm 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"",
	)
	refs := make([]string, 0, wide)
	for i := 0; i < wide; i++ {
		refs = append(refs, fmt.Sprintf("%d 0 R", 5+i))
		objects = append(objects, "<< /Subtype /Widget /FT /Tx /T (name) >>")
	}
	objects[3] = "<< /Fields [" + strings.Join(refs, " ") + "] >>"

	start := time.Now()
	res := runFormLang(t, pdftest.Serialize(objects))
	if res.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("wide tree = %+v, want not_applicable", res)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("wide tree took %s, want < 10s", elapsed)
	}
}

func TestFormFieldTextDeclaresLanguageNodeLimitNoFalseFail(t *testing.T) {
	// Parent field 5 0 R has /TU and kids [inter1..inter12, widget7],
	// where the 12 intermediate fields each reference 6 0 R 45,000 times (> maxNodes),
	// cutting off widget 7 0 R (which sits in /Form /Lang (en)). Must return
	// undecided (node-limit), NEVER a false fail (language-missing).
	const repeatCount = 45000
	const interCount = 12
	repeated := strings.TrimSpace(strings.Repeat("6 0 R ", repeatCount))
	// Objects:
	// 1: Catalog, 2: Pages, 3: Page, 4: StructTreeRoot,
	// 5: parent field with /TU,
	// 6: dummy leaf field,
	// 7: Widget in /Form /Lang (en),
	// 8: /Form element holding 7 0 R,
	// 9: shared /Kids array [6 0 R ... x45000],
	// 10..21: 12 intermediate fields pointing /Kids 9 0 R
	var parentKids []string
	for i := 0; i < interCount; i++ {
		parentKids = append(parentKids, fmt.Sprintf("%d 0 R", 10+i))
	}
	parentKids = append(parentKids, "7 0 R")

	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /AcroForm << /Fields [5 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [7 0 R] >>",
		"<< /Type /StructTreeRoot /K [8 0 R] >>",
		fmt.Sprintf("<< /FT /Tx /T (group) /TU (Group description) /Kids [%s] >>", strings.Join(parentKids, " ")),
		"<< /FT /Tx /T (leaf) >>",
		"<< /Subtype /Widget /Rect [10 10 50 50] /Parent 5 0 R >>",
		"<< /Type /StructElem /S /Form /P 4 0 R /Lang (en) /K << /Type /OBJR /Obj 7 0 R >> >>",
		"[" + repeated + "]",
	}
	for i := 0; i < interCount; i++ {
		objects = append(objects, fmt.Sprintf("<< /FT /Tx /T (inter%d) /Kids 9 0 R >>", i))
	}

	res := runFormLang(t, pdftest.Serialize(objects))
	if res.Outcome != rule.OutcomeUndecided || res.Counts.Failed != 0 {
		t.Fatalf("node-limit: got %s %+v (findings=%+v), want undecided with 0 failures", res.Outcome, res.Counts, res.Findings)
	}
}

func TestFormFieldTextDeclaresLanguageSharedKidsQuadraticBound(t *testing.T) {
	// M=20,000 fields each sharing a 20,000-entry /Kids
	// array must count queued entries, stay bounded in memory, and return
	// undecided (node-limit) quickly.
	const m = 20000
	objects := make([]string, 0, m+6)
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R /AcroForm 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"", // 4: AcroForm
		"", // 5: shared /Kids array
		"<< /Subtype /Widget /FT /Tx /T (leaf) >>", // 6: shared leaf
	)
	fieldRefs := make([]string, 0, m)
	for i := 0; i < m; i++ {
		fieldRefs = append(fieldRefs, fmt.Sprintf("%d 0 R", 7+i))
		objects = append(objects, "<< /FT /Tx /T (f) /Kids 5 0 R >>")
	}
	objects[3] = "<< /Fields [" + strings.Join(fieldRefs, " ") + "] >>"
	objects[4] = "[" + strings.TrimSpace(strings.Repeat("6 0 R ", m)) + "]"

	start := time.Now()
	res := runFormLang(t, pdftest.Serialize(objects))
	if res.Outcome != rule.OutcomeUndecided || res.Counts.Failed != 0 {
		t.Fatalf("shared /Kids: got %s %+v, want undecided with 0 failures", res.Outcome, res.Counts)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("shared /Kids took %s, want < 5s", elapsed)
	}
}

func TestFormFieldTextDeclaresLanguageOwnNodeLimitWithTU(t *testing.T) {
	// 3 root fields with /TU sharing one 200,000-entry /Kids
	// array (under the PDF array-size limit). The first two fields complete and
	// fail (language-missing); the third overflows maxNodes on its own /Kids with
	// stack already empty, so hitLimit(node) must set KidsWhy=WhyNodeLimit on the
	// third field (Failed == 2 and a field-level node-limit finding distinct from
	// the document-level node-limit finding).
	const sharedKids = 200000
	kidsArr := "[" + strings.TrimSpace(strings.Repeat("8 0 R ", sharedKids)) + "]"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [5 0 R 6 0 R 7 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"null",
		"<< /FT /Tx /T (f1) /TU (Field 1) /Kids 9 0 R >>",
		"<< /FT /Tx /T (f2) /TU (Field 2) /Kids 9 0 R >>",
		"<< /FT /Tx /T (f3) /TU (Field 3) /Kids 9 0 R >>",
		"<< /Subtype /Widget /Rect [10 10 50 50] >>",
		kidsArr,
	}
	res := runFormLang(t, pdftest.Serialize(objs))
	if res.Outcome != rule.OutcomeFail || res.Counts.Failed != 2 {
		t.Fatalf("own-node overflow with /TU: got %s %+v (findings=%+v), want fail with Failed=2", res.Outcome, res.Counts, res.Findings)
	}
	var docNodeLimit, fieldNodeLimit bool
	for _, f := range res.Findings {
		if f.Code == facts.WhyNodeLimit && f.Outcome == rule.OutcomeUndecided {
			if f.Location.Object == "" {
				docNodeLimit = true
			} else if f.Location.Object == "7 0 R" {
				fieldNodeLimit = true
			}
		}
	}
	if !docNodeLimit || !fieldNodeLimit {
		t.Fatalf("expected both document-level and field-level (7 0 R) node-limit findings: doc=%v field=%v findings=%+v", docNodeLimit, fieldNodeLimit, res.Findings)
	}
}

func TestFormFieldTextDeclaresLanguageDirectParentTreeCached(t *testing.T) {
	// Many direct form widgets sharing a direct
	// ParentTree dictionary pointing up a 250-level /P chain must cache by
	// ParentTree key (sp) and complete in well under 2 seconds.
	const numWidgets = 2000
	const chainDepth = 250
	objs := make([]string, 0, 4+chainDepth)
	var fields strings.Builder
	for i := 0; i < numWidgets; i++ {
		fields.WriteString("<< /Subtype /Widget /FT /Tx /TU (Field desc) /Rect [10 10 50 50] /StructParent 0 >> ")
	}
	objs = append(objs,
		fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /AcroForm << /Fields [%s] >> >>", fields.String()),
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /ParentTree << /Nums [0 << /Type /StructElem /S /Form /Lang (en) /P 5 0 R >>] >> >>",
	)
	for i := 0; i < chainDepth; i++ {
		parent := 4
		if i+1 < chainDepth {
			parent = 5 + i + 1
		}
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P %d 0 R >>", parent))
	}

	start := time.Now()
	res := runFormLang(t, pdftest.Serialize(objs))
	if res.Outcome != rule.OutcomePass || res.Counts.Passed != numWidgets {
		t.Fatalf("direct ParentTree cached form: got %s %+v, want pass with Passed=%d", res.Outcome, res.Counts, numWidgets)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("direct ParentTree %d widgets x %d depth took %s, want < 5s", numWidgets, chainDepth, elapsed)
	}
}

func TestFormFieldTextDeclaresLanguageNoTextLeakAndNilCancel(t *testing.T) {
	const secret = "PRIVATE_TOOLTIP_SECRET_9912"
	res := runFormLang(t, formLangDoc("/AcroForm << /Fields [5 0 R] >>", "/Annots [5 0 R]", "",
		fmt.Sprintf("<< /Subtype /Widget /FT /Tx /T (field1) /TU (%s) /Rect [10 10 50 50] >>", secret),
	))
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("TU secret leaked into result JSON: %s", raw)
	}

	// Nil document guard.
	nilRes, err := FieldTextDeclaresLanguage(t.Context(), nil)
	if err != nil || nilRes.Outcome != rule.OutcomeUndecided {
		t.Fatalf("nil doc = %+v, %v", nilRes, err)
	}
	// Cancelled context returns error.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := FieldTextDeclaresLanguage(canceled, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}
}
