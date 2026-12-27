package annotations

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

func damagedPDF(data []byte) []byte {
	at := bytes.LastIndex(data, []byte("startxref\n")) + len("startxref\n")
	return append(append(bytes.Clone(data[:at]), '1'), data[at:]...)
}

func runAnnotLang(t *testing.T, data []byte) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	res, err := TextDeclaresLanguage(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("result.Complete failed: %v (result=%+v)", err, res)
	}
	return res
}

func annotLangDoc(catalogExtra, pageExtra, rootExtra string, extra ...string) []byte {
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

func TestAnnotationTextDeclaresLanguageCore(t *testing.T) {
	tests := []struct {
		name        string
		data        []byte
		wantOutcome rule.Outcome
		wantCounts  rule.Counts
		wantCodes   []string
	}{
		{
			name:        "no annotations",
			data:        annotLangDoc("", "", ""),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "absent Contents",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "empty Contents",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents () >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "whitespace-only Contents",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents ( \t\r\n ) >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "UTF-16 whitespace-only Contents (U+3000)",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents <FEFF300000A0> >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "NUL-only single-byte Contents is not applicable",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents <00> >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "NUL-only UTF-16BE Contents is not applicable",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents <FEFF0000> >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "NUL-only single-byte ActualText does not excuse annotation",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText <00> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-missing"},
		},
		{
			name: "NUL-only UTF-16BE ActualText does not excuse annotation",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText <FEFF0000> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-missing"},
		},
		{
			name:        "hidden annotation skipped",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /F 2 >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "off-page annotation skipped",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [250 10 300 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "outside tree without language fails",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-missing"},
		},
		{
			name:        "outside tree with catalog Lang passes",
			data:        annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "outside tree with empty catalog Lang fails",
			data:        annotLangDoc("/Lang ()", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name:        "outside tree with blank catalog Lang fails",
			data:        annotLangDoc("/Lang (   )", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name:        "direct annotation with Contents passes with catalog Lang",
			data:        annotLangDoc("/Lang (en)", "/Annots [<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>]", ""),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "direct annotation with Contents fails without Lang",
			data:        annotLangDoc("", "/Annots [<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>]", ""),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-missing"},
		},
		{
			name: "element Lang passes without catalog Lang",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (fr) /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "ancestor Lang passes without catalog Lang",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang (de) /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "empty Lang on element shadows catalog Lang and ancestor Lang",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /Lang () /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang (de) /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "blank Lang on ancestor shadows catalog Lang",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang (  ) /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "element Lang overrides empty ancestor Lang",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /Lang (en) /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Lang () /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "ParentTree lookup without OBJR resolves element Lang",
			data: annotLangDoc("", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (en) >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "reached ActualText excuses annotation (not a pass)",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText (replacement) /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "reached empty ActualText () does not excuse annotation",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText () /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-missing"},
		},
		{
			name: "reached empty UTF-16 ActualText <FEFF> does not excuse annotation",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText <FEFF> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-missing"},
		},
		{
			name: "single-byte NUL Lang on element shadows catalog Lang",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang <00> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "UTF-16BE NUL Lang on element shadows catalog Lang",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang <FEFF0000> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"language-empty"},
		},
		{
			name: "trailing NUL Lang EN-US\\x00 on element passes",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang <454E2D555300> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "element with valid Lang and unreadable ActualText still passes",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (de) /ActualText 42 /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "catalog Lang with unreadable ActualText on element still passes",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText 42 /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := runAnnotLang(t, tt.data)
			if res.Outcome != tt.wantOutcome || res.Counts != tt.wantCounts {
				t.Fatalf("got %s %+v (findings=%+v), want %s %+v", res.Outcome, res.Counts, res.Findings, tt.wantOutcome, tt.wantCounts)
			}
			var gotCodes []string
			for _, f := range res.Findings {
				gotCodes = append(gotCodes, f.Code)
			}
			if strings.Join(gotCodes, ",") != strings.Join(tt.wantCodes, ",") {
				t.Errorf("codes = %v, want %v", gotCodes, tt.wantCodes)
			}
		})
	}
}

func TestAnnotationUnreachedAndPrivateActualTextExcusesNothing(t *testing.T) {
	// 1. Unreached element via ParentTree with ActualText -> fails when not in /K, excused when in /K.
	unreached := annotLangDoc("", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (text) /StructParent 0 >>",
		"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText (other) >>",
	)
	if res := runAnnotLang(t, unreached); res.Outcome != rule.OutcomeFail || res.Counts.Failed != 1 {
		t.Fatalf("unreached ActualText: got %s %+v, want fail", res.Outcome, res.Counts)
	}
	reached := annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R] /ParentTree << /Nums [0 6 0 R] >>",
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (text) /StructParent 0 >>",
		"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText (other) >>",
	)
	if res := runAnnotLang(t, reached); res.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("reached ActualText: got %s %+v, want not_applicable", res.Outcome, res.Counts)
	}

	// 2. Unreached child whose parent has ActualText -> fails when parent unreached, excused when parent reached.
	unreachedParent := annotLangDoc("", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (text) /StructParent 0 >>",
		"<< /Type /StructElem /S /Annot /P 7 0 R >>",
		"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText (other) >>",
	)
	if res := runAnnotLang(t, unreachedParent); res.Outcome != rule.OutcomeFail || res.Counts.Failed != 1 {
		t.Fatalf("unreached parent ActualText: got %s %+v, want fail", res.Outcome, res.Counts)
	}
	reachedParent := annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R] /ParentTree << /Nums [0 6 0 R] >>",
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (text) /StructParent 0 >>",
		"<< /Type /StructElem /S /Annot /P 7 0 R >>",
		"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText (other) >>",
	)
	if res := runAnnotLang(t, reachedParent); res.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("reached parent ActualText: got %s %+v, want not_applicable", res.Outcome, res.Counts)
	}

	// 3. Below Private element with ActualText -> excuses nothing -> fails.
	underPrivate := annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R]",
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (text) >>",
		"<< /Type /StructElem /S /Annot /P 7 0 R /ActualText (other) /K << /Type /OBJR /Obj 5 0 R >> >>",
		"<< /Type /StructElem /S /Private /P 4 0 R /K [6 0 R] >>",
	)
	if res := runAnnotLang(t, underPrivate); res.Outcome != rule.OutcomeFail || res.Counts.Failed != 1 {
		t.Fatalf("Private ActualText: got %s %+v, want fail", res.Outcome, res.Counts)
	}
}

func TestAnnotationTextDeclaresLanguageUndecidedAndPrecedence(t *testing.T) {
	tests := []struct {
		name        string
		data        []byte
		wantOutcome rule.Outcome
		wantCode    string
	}{
		{
			name: "Private element with Lang never falsely passes",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Private /P 4 0 R /Lang (en) /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "ListedAgain element without own Lang is undecided",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [7 0 R 8 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /K [6 0 R] >>",
				"<< /Type /StructElem /S /Div /P 4 0 R /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name: "Loses gap in structure tree without listing is undecided",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [<< /Type /Lost >>]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-incomplete",
		},
		{
			name: "ParentTree kid reference to non-dictionary is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/ParentTree << /Kids [6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"(not a dict)",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-incomplete",
		},
		{
			name: "OBJR and ParentTree disagreeing on Lang is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R 7 0 R] /ParentTree << /Nums [0 7 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (en) /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang () >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name:        "unreadable Contents wrong type is undecided",
			data:        annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents 42 >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "contents-unknown",
		},
		{
			name:        "unreadable catalog Lang is undecided",
			data:        annotLangDoc("/Lang 42", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "catalog-lang-wrong-type",
		},
		{
			name:        "unknown visibility with missing language is undecided",
			data:        annotLangDoc("", "/Annots [5 0 R]", "", "<< /Subtype /Text /F (bad) /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "visibility-unknown",
		},
		{
			name:        "Annots wrong type is undecided",
			data:        annotLangDoc("/Lang (en)", "/Annots 5 0 R", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "wrong-type",
		},
		{
			name: "duplicate ParentTree Nums key is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R 7 0 R] /ParentTree << /Nums [0 6 0 R 0 7 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (en) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (fr) >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-incomplete",
		},
		{
			name: "two annotations in shared ListedAgain element produce distinct finding IDs",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R 6 0 R]", "/K [8 0 R 9 0 R << /Type /Lost >>]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Subtype /Text /Rect [60 10 90 50] /Contents (bye) >>",
				"<< /Type /StructElem /S /Annot /P 8 0 R /K [<< /Type /OBJR /Obj 5 0 R >> << /Type /OBJR /Obj 6 0 R >>] >>",
				"<< /Type /StructElem /S /P /P 4 0 R /K [7 0 R] >>",
				"<< /Type /StructElem /S /Div /P 4 0 R /K [7 0 R] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name: "Private element with empty Lang is undecided, not fail",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Private /P 4 0 R /Lang () /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "element below Private with empty Lang is undecided, not fail",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /Lang () /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /Private /P 4 0 R /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "ParentTree Type Bogus entry is undecided, not pass",
			data: annotLangDoc("", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /Bogus /S /Annot /P 4 0 R /Lang (en) >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-incomplete",
		},
		{
			name: "ParentTree unreached element under reached Private ancestor is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R] /ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /Lang (en) >>",
				"<< /Type /StructElem /S /Private /P 4 0 R >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "ParentTree RoleMap Private element is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/RoleMap << /MyPriv /Private >> /ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /MyPriv /P 4 0 R /Lang (en) >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "ParentTree detached P NotARoot is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P << /Type /NotARoot >> /Lang (en) >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-incomplete",
		},
		{
			name:        "Catalog Lang <01> undecodable is undecided",
			data:        annotLangDoc("/Lang <01>", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "catalog-lang-undecodable",
		},
		{
			name:        "Catalog Lang <EFBBBF80> invalid UTF-8 is undecided",
			data:        annotLangDoc("/Lang <EFBBBF80>", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "catalog-lang-undecodable",
		},
		{
			name:        "Catalog Lang <EFBBBF1B656E1B> UTF-8 language escape is undecided",
			data:        annotLangDoc("/Lang <EFBBBF1B656E1B>", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "catalog-lang-escape",
		},
		{
			name: "element Lang UTF-16BE language escape is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang <FEFF001B656E001B> /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name:        "Annots 0 0 R ref is undecided without error",
			data:        damagedPDF(annotLangDoc("/Lang (en)", "/Annots [0 0 R]", "")),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "object-missing",
		},
		{
			name:        "unreadable entry plus /Subtype /annotation with bad StructParent produces distinct finding IDs",
			data:        annotLangDoc("/Lang (en)", "/Annots [42 5 0 R]", "", "<< /Subtype /annotation /Rect [10 10 50 50] /Contents (hi) /StructParent (bad) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "wrong-type",
		},
		{
			name: "fail beats undecided",
			data: annotLangDoc("", "/Annots [5 0 R 6 0 R]", "",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents 42 >>",
				"<< /Subtype /Text /Rect [60 10 90 50] /Contents (hi) >>",
			),
			wantOutcome: rule.OutcomeFail,
			wantCode:    "language-missing",
		},
		{
			name: "malformed Obj reference without Type yields undecided instead of catalog pass",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang () /K [<< /Obj 5 0 R >>] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name: "malformed Obj reference without Type yields undecided instead of fail",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (en) /K [<< /Obj 5 0 R >>] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name: "unreached Private element with empty Lang via ParentTree is undecided, not fail",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Private /P 4 0 R /Lang () >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "unreached ActualText when tree lost elements is undecided (not fail)",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R << /Type /Lost >>] /ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText (replacement) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name: "shared OBJR array across two structure elements is undecided",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R 7 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (en) /K 8 0 R >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (fr) /K 8 0 R >>",
				"[<< /Type /OBJR /Obj 5 0 R >>]",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name: "conflicting ActualText between OBJR and ParentTree elements is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R 7 0 R] /ParentTree << /Nums [0 7 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText (replacement) >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name: "ListedAgain element with empty Lang is undecided due to unknown ActualText excusal",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R 8 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /Lang () /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /K [6 0 R] >>",
				"<< /Type /StructElem /S /Div /P 4 0 R /ActualText (rep) /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "structure-reference-ambiguous",
		},
		{
			name: "Hidden element under TypeUnknown parent with ActualText is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /ActualText (replacement) /K << /Type /OBJR /Obj 5 0 R >> >>",
				"<< /Type /StructElem /P 4 0 R /K [6 0 R] >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "TypeUnknown element with ActualText is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /P 4 0 R /ActualText (replacement) /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "unreadable ActualText without language is undecided, not fail",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /ActualText 42 /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "wrong-type",
		},
		{
			name: "unreadable ActualText with empty element Lang is undecided, not fail",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang () /ActualText 42 /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "wrong-type",
		},
		{
			name: "unknown visibility with empty element Lang is undecided, not fail",
			data: annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "/K [6 0 R]",
				"<< /Subtype /Text /F (bad) /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang () /K << /Type /OBJR /Obj 5 0 R >> >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "visibility-unknown",
		},
		{
			name:        "unknown visibility with empty catalog Lang is undecided, not fail",
			data:        annotLangDoc("/Lang ()", "/Annots [5 0 R]", "", "<< /Subtype /Text /F (bad) /Rect [10 10 50 50] /Contents (hi) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "visibility-unknown",
		},
		{
			name:        "unknown visibility with unreadable Contents is undecided (visibility-unknown)",
			data:        annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "", "<< /Subtype /Text /F (bad) /Rect [10 10 50 50] /Contents 42 >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "visibility-unknown",
		},
		{
			name:        "catalog Lang with unreadable StructParent is undecided, not pass",
			data:        annotLangDoc("/Lang (en)", "/Annots [5 0 R]", "", "<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent (bad) >>"),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "wrong-type",
		},
		{
			name: "detached unreached element under reached parent with unreadable ActualText is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/K [7 0 R] /ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R >>",
				"<< /Type /StructElem /S /P /P 4 0 R /ActualText 42 >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "wrong-type",
		},
		{
			name: "unreached element with missing S and own Lang is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /P 4 0 R /Lang (en) >>",
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
		{
			name: "unreached element with over-long S and own Lang is undecided",
			data: annotLangDoc("", "/Annots [5 0 R]", "/ParentTree << /Nums [0 6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				fmt.Sprintf("<< /Type /StructElem /S /%s /P 4 0 R /Lang (en) >>", strings.Repeat("A", 200)),
			),
			wantOutcome: rule.OutcomeUndecided,
			wantCode:    "language-unknown",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := runAnnotLang(t, tt.data)
			if res.Outcome != tt.wantOutcome {
				t.Fatalf("got %s (findings=%+v), want %s", res.Outcome, res.Findings, tt.wantOutcome)
			}
			found := false
			for _, f := range res.Findings {
				if f.Code == tt.wantCode {
					found = true
				}
			}
			if !found {
				t.Errorf("missing expected code %q in findings %+v", tt.wantCode, res.Findings)
			}
		})
	}
}

func TestAnnotationTextDeclaresLanguagePageTreeIncomplete(t *testing.T) {
	// Page count mismatch -> page-tree-incomplete undecided; with a failing
	// annotation on page 1, fail still wins.
	incompletePass := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] >>",
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
	})
	if res := runAnnotLang(t, incompletePass); res.Outcome != rule.OutcomeUndecided || res.Findings[0].Code != "page-tree-incomplete" {
		t.Fatalf("incomplete page tree with passing annot: got %+v", res)
	}
	incompleteFail := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] >>",
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
	})
	if res := runAnnotLang(t, incompleteFail); res.Outcome != rule.OutcomeFail {
		t.Fatalf("incomplete page tree with failing annot: got %+v, want fail", res)
	}
}

func TestAnnotationTextDeclaresLanguageNoTextLeakAndNilCancel(t *testing.T) {
	const secret = "PRIVATE_ANNOTATION_SECRET_7741"
	res := runAnnotLang(t, annotLangDoc("", "/Annots [5 0 R]", "",
		fmt.Sprintf("<< /Subtype /Text /Rect [10 10 50 50] /Contents (%s) >>", secret),
	))
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("Contents secret leaked into result JSON: %s", raw)
	}

	// Nil document guard.
	nilRes, err := TextDeclaresLanguage(t.Context(), nil)
	if err != nil || nilRes.Outcome != rule.OutcomeUndecided {
		t.Fatalf("nil doc = %+v, %v", nilRes, err)
	}
	// Cancelled context returns error.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := TextDeclaresLanguage(canceled, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}
}

func TestAnnotationTextDeclaresLanguage3000PagesSharedAnnot(t *testing.T) {
	const pages = 3000
	objects := make([]string, 0, pages+5)
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) >>",
		"", // 2: Pages
		fmt.Sprintf("<< /Subtype /Text /Rect [10 10 50 50] /Contents (%s) >>", strings.Repeat("x", 4096)),
	)
	kids := make([]string, 0, pages)
	for i := 0; i < pages; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+i))
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [3 0 R] >>")
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages)

	start := time.Now()
	res := runAnnotLang(t, pdftest.Serialize(objects))
	if res.Outcome != rule.OutcomePass || res.Counts.Passed != 1 {
		t.Fatalf("got %s %+v, want pass with Passed=1", res.Outcome, res.Counts)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("3,000 pages took %s, want < 10s", elapsed)
	}
}

func TestAnnotationTextDeclaresLanguageDirectParentTreeCached(t *testing.T) {
	// Many direct annotations sharing a direct
	// ParentTree dictionary pointing up a 250-level /P chain must cache by
	// ParentTree key (sp) and complete in well under 2 seconds.
	const numAnnots = 2000
	const chainDepth = 250
	// Objects:
	// 1: Catalog, 2: Pages, 3: Page, 4: StructTreeRoot,
	// 5..5+chainDepth-1: /P chain ending at 4 0 R (obj 5 has /Lang (en))
	objs := make([]string, 0, 4+chainDepth)
	var annots strings.Builder
	for i := 0; i < numAnnots; i++ {
		annots.WriteString("<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >> ")
	}
	objs = append(objs,
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [%s] >>", annots.String()),
		"<< /Type /StructTreeRoot /ParentTree << /Nums [0 << /Type /StructElem /S /Annot /P 5 0 R >>] >> >>",
	)
	for i := 0; i < chainDepth; i++ {
		parent := 4
		extra := ""
		if i+1 < chainDepth {
			parent = 5 + i + 1
		}
		if i == chainDepth-1 {
			extra = " /Lang (en)"
		}
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P %d 0 R%s >>", parent, extra))
	}

	start := time.Now()
	res := runAnnotLang(t, pdftest.Serialize(objs))
	if res.Outcome != rule.OutcomePass || res.Counts.Passed != numAnnots {
		t.Fatalf("direct ParentTree cached: got %s %+v, want pass with Passed=%d", res.Outcome, res.Counts, numAnnots)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("direct ParentTree %d annots x %d depth took %s, want < 5s", numAnnots, chainDepth, elapsed)
	}
}
