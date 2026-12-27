package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func runNoRefXObjects(t *testing.T, data []byte) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatalf("facts.Open: %v", err)
	}
	res, err := NoReferenceXObjects(t.Context(), doc)
	if err != nil {
		t.Fatalf("NoReferenceXObjects: %v", err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("Result.Complete: %v", err)
	}
	return res
}

func TestNoReferenceXObjectsOutcomesAndRefStates(t *testing.T) {
	cases := []struct {
		name        string
		objects     []string
		wantOutcome rule.Outcome
		wantCounts  rule.Counts
		wantCodes   []string
	}{
		{
			name: "no XObjects is not_applicable",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
			},
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "image-only XObjects is not_applicable",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Im0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x00"),
			},
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "normal form XObject passes",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
			},
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "Ref null passes per ISO 32000-1 7.3.7",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref null", ""),
			},
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "indirect Ref to null passes",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref 5 0 R", ""),
				"null",
			},
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "proven-undefined indirect Ref passes per ISO 32000-1 7.3.10",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref 99 0 R", ""),
			},
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name: "direct Ref dictionary fails",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (ext.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "indirect Ref dictionary fails",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref 5 0 R", ""),
				"<< /F (ext.pdf) /Page 0 >>",
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "wrong-type non-null Ref fails with malformed code",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref 42", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-malformed-ref"},
		},
		{
			name: "duplicate Ref key is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref null /Ref << /F (a.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"ref-duplicate-key"},
		},
		{
			name: "duplicate Subtype on XObject is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Image /Subtype /Form /BBox [0 0 10 10]", ""),
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyDuplicateKey},
		},
		{
			name: "missing Subtype on XObject is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /BBox [0 0 10 10]", ""),
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectSubtypeMissing},
		},
		{
			name: "duplicate XObject entry in Resources is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> /XObject << /Fm1 5 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20]", ""),
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyDuplicateKey},
		},
		{
			name: "duplicate Resources on Page is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> /Resources << /XObject << /Fm0 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyDuplicateKey},
		},
		{
			name: "wrong-type AP entry is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 10 10] /AP 42 >>] >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name: "SMask missing G stream is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /ExtGState << /GS0 << /Type /ExtGState /SMask << /Type /Mask /S /Alpha >> >> >> >> >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectSMaskMissingG},
		},
		{
			name: "SMask name other than None is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /ExtGState << /GS0 << /Type /ExtGState /SMask /Other >> >> >> >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name: "Names AP non-string key is undecided while preserving proven Ref failure",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /Names << /AP << /Names [42 4 0 R] >> >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (secret.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present", facts.WhyWrongType},
		},
		{
			name: "Names AP null key is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /Names << /AP << /Names [null 4 0 R] >> >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name: "invalid PatternType is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Pattern << /P1 << /PatternType 9 >> >> >> >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectPatternTypeInvalid},
		},
		{
			name: "missing Font Subtype is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /Font << /F1 << /Type /Font >> >> >> >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectFontSubtypeMissing},
		},
		{
			name: "Parent cycle while inheriting Resources is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 /Parent 4 0 R >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
				"<< /Type /Pages /Parent 2 0 R >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectPageTreeIncomplete, facts.WhyRefXObjectParentCycle},
		},
		{
			name: "proven failure preserved alongside undecided gap",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Bad 4 0 R /Good 5 0 R /Unknown 6 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (bad.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20]", ""),
				pdftest.Stream("/Type /XObject /BBox [0 0 30 30]", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"reference-xobject-present", facts.WhyRefXObjectSubtypeMissing},
		},
		{
			name: "broken page tree count mismatch is undecided while preserving proven failure",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 2 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Bad 4 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (bad.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present", facts.WhyRefXObjectPageTreeIncomplete},
		},
		{
			name: "duplicate Type on page leaf hiding Kids subtree is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Pages /Type /Page /Parent 2 0 R /Kids [4 0 R] /MediaBox [0 0 100 100] /Resources << >> >>",
				"<< /Type /Page /Parent 3 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Bad 5 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (hidden.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyDuplicateKey, facts.WhyRefXObjectPageTreeIncomplete},
		},
		{
			name: "ExtGState Font Type 3 font reaches reference XObject and fails",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /ExtGState << /GS0 << /Type /ExtGState /Font [4 0 R 12] >> >> >> >>",
				"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 10 10] /FontMatrix [0.01 0 0 0.01 0 0] /CharProcs << >> /Encoding << /Type /Encoding >> /FirstChar 0 /LastChar 0 /Widths [1] /Resources << /XObject << /Bad 5 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (gs-font.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "ExtGState Font empty array is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /ExtGState << /GS0 << /Type /ExtGState /Font [] >> >> >> >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name: "Catalog Names Templates reaches reference XObject off-page",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /Names << /Templates << /Names [(tpl1) 4 0 R] >> >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
				"<< /Type /Template /MediaBox [0 0 100 100] /Resources << /XObject << /Bad 5 0 R >> >> /Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 10 10] /AP << /N 6 0 R >> >>] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (tpl-res.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Ref << /F (tpl-ap.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"reference-xobject-present", "reference-xobject-present"},
		},
		{
			name: "Page Parent points to sibling Pages while listing node holds Ref fails with page-tree-incomplete",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
				"<< /Type /Pages /Parent 2 0 R /Kids [5 0 R] /Count 1 /Resources << /XObject << /Bad 7 0 R >> >> >>",
				"<< /Type /Pages /Parent 2 0 R /Kids [6 0 R] /Count 1 /Resources << >> >>",
				// 5: listed by 3 0 R (which has Bad), but /Parent falsely points to sibling 4 0 R
				"<< /Type /Page /Parent 4 0 R /MediaBox [0 0 100 100] >>",
				// 6: valid page under 4 0 R
				"<< /Type /Page /Parent 4 0 R /MediaBox [0 0 100 100] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (parent-mismatch.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present", facts.WhyRefXObjectPageTreeIncomplete},
		},
		{
			name: "Page Parent points to sibling Page is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /Resources << >> >>",
				"<< /Type /Page /Parent 4 0 R /MediaBox [0 0 100 100] >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectPageTreeIncomplete},
		},
		{
			name: "Page Parent skips intermediate Pages level is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 /Resources << >> >>",
				"<< /Type /Pages /Parent 2 0 R /Kids [4 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectPageTreeIncomplete},
		},
		{
			name: "Page Parent direct dictionary is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 /Resources << >> >>",
				"<< /Type /Page /Parent << /Type /Pages /Resources << >> >> /MediaBox [0 0 100 100] >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectPageTreeIncomplete},
		},
		{
			name: "Intermediate Pages node with wrong Parent is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /Resources << >> >>",
				"<< /Type /Pages /Parent 4 0 R /Kids [5 0 R] /Count 1 >>",
				"<< /Type /Pages /Parent 2 0 R /Kids [6 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 3 0 R /MediaBox [0 0 100 100] >>",
				"<< /Type /Page /Parent 4 0 R /MediaBox [0 0 100 100] >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyRefXObjectPageTreeIncomplete},
		},
		{
			name: "Redaction annotation RO Form XObject with Ref fails",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /Redact /Rect [0 0 10 10] /RO 4 0 R >>] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (ro.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "3D annotation 3DD VA O and 3DV O overlays with Ref fail",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /3D /Rect [0 0 10 10] /3DD 4 0 R /3DV << /Type /3DView /O 6 0 R >> >>] >>",
				pdftest.Stream("/Type /3D /Subtype /U3D /VA [<< /Type /3DView /O 5 0 R >>]", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (3d-va.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Ref << /F (3d-v.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"reference-xobject-present", "reference-xobject-present"},
		},
		{
			name: "Screen annotation Rendition Media Clip Data stream fails while filespec dict passes",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [" +
					"<< /Type /Annot /Subtype /Screen /Rect [0 0 10 10] /A << /S /Rendition /R << /S /MR /C << /S /MCD /D 4 0 R >> >> >> >> " +
					"<< /Type /Annot /Subtype /Screen /Rect [10 0 20 10] /A << /S /Rendition /R << /S /MR /C << /S /MCD /D << /Type /Filespec /F (movie.mp4) >> >> >> >> >>" +
					"] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (mcd.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "Selector rendition via AA Next and Catalog Names Renditions reaches Ref",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /Names << /Renditions << /Names [(r1) << /S /MR /C << /S /MCD /D 5 0 R >> >>] >> >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /Screen /Rect [0 0 10 10] /AA << /PV << /S /URI /URI (https://example.invalid) /Next << /S /Rendition /R << /S /SR /R [<< /S /MR /C << /S /MCS /D << /S /MCD /D 4 0 R >> >> >>] >> >> >> >> >>] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (sr-mcs.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Ref << /F (names-rend.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"reference-xobject-present", "reference-xobject-present"},
		},
		{
			name: "Page AA Rendition and GoTo3DView actions reach Ref on page 1",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /AA << /O << /S /Rendition /R << /S /MR /C << /S /MCD /D 4 0 R >> >> >> /C << /S /GoTo3DView /V << /Type /3DView /O 5 0 R >> >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (page-aa-rend.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Ref << /F (page-aa-3dv.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"reference-xobject-present", "reference-xobject-present"},
		},
		{
			name: "Catalog OpenAction Rendition reaches Ref off-page",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /OpenAction << /S /Rendition /R << /S /MR /C << /S /MCD /D 4 0 R >> >> >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (openaction-rend.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "Catalog OpenAction GoTo3DView reaches Ref off-page",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /OpenAction << /S /GoTo3DView /V << /Type /3DView /O 4 0 R >> >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (openaction-3dv.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "Catalog OpenAction destination array produces no gap",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /OpenAction [3 0 R /Fit] >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			},
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "Catalog AA Rendition reaches Ref off-page",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /AA << /WC << /S /Rendition /R << /S /MR /C << /S /MCD /D 4 0 R >> >> >> >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (cat-aa-rend.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "Outline item A Rendition and GoTo3DView reach Ref off-page",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /Outlines 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
				"<< /Type /Outlines /First 5 0 R /Last 6 0 R /Count 2 >>",
				"<< /Title (Item 1) /Parent 4 0 R /Next 6 0 R /A << /S /Rendition /R << /S /MR /C << /S /MCD /D 7 0 R >> >> >> >>",
				"<< /Title (Item 2) /Parent 4 0 R /Prev 5 0 R /A << /S /GoTo3DView /V << /Type /3DView /O 8 0 R >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (outline-rend.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Ref << /F (outline-3dv.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 2},
			wantCodes:   []string{"reference-xobject-present", "reference-xobject-present"},
		},
		{
			name: "Action missing S is undecided while still following Next",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /Screen /Rect [0 0 10 10] /A << /R << /S /MR /C << /S /MCD /D 4 0 R >> >> /Next << /S /Rendition /R << /S /MR /C << /S /MCD /D 4 0 R >> >> >> >> >>] >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (next-after-missing-s.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present", facts.WhyUnreadable},
		},
		{
			name: "Action missing S without Next is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /Screen /Rect [0 0 10 10] /A << /R << /S /MR >> >> >>] >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyUnreadable},
		},
		{
			name: "3D stream direct DV default view overlay with Ref fails without AP",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /3D /Rect [0 0 10 10] /3DD 4 0 R >>] >>",
				pdftest.Stream("/Type /3D /Subtype /U3D /DV << /Type /3DView /O 5 0 R >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (3d-dv-direct.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "3D stream indirect DV default view overlay with Ref fails alongside clean AP N",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /3D /Rect [0 0 10 10] /AP << /N 7 0 R >> /3DD 4 0 R >>] >>",
				pdftest.Stream("/Type /3D /Subtype /U3D /DV 5 0 R", ""),
				"<< /Type /3DView /O 6 0 R >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (3d-dv-indirect.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20]", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "3D stream DV integer string and name forms produce no gap",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [" +
					"<< /Type /Annot /Subtype /3D /Rect [0 0 10 10] /3DD 4 0 R >> " +
					"<< /Type /Annot /Subtype /3D /Rect [10 0 20 10] /3DD 5 0 R >> " +
					"<< /Type /Annot /Subtype /3D /Rect [20 0 30 10] /3DD 6 0 R >>] >>",
				pdftest.Stream("/Type /3D /Subtype /U3D /DV 0", ""),
				pdftest.Stream("/Type /3D /Subtype /U3D /DV (FrontView)", ""),
				pdftest.Stream("/Type /3D /Subtype /U3D /DV /F", ""),
			},
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name: "Page PresSteps NA and PA across cyclic Next/Prev nodes reach Ref",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /PresSteps 4 0 R >>",
				"<< /Type /NavNode /NA << /S /Rendition /R << /S /MR /C << /S /MCD /D 7 0 R >> >> >> /Next 5 0 R /Prev 6 0 R >>",
				"<< /Type /NavNode /PA << /S /GoTo3DView /V << /Type /3DView /O 8 0 R >> >> /Prev 4 0 R /Next 6 0 R >>",
				"<< /Type /NavNode /NA << /S /GoTo3DView /V << /Type /3DView /O 9 0 R >> >> /Prev 5 0 R /Next 4 0 R >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (nav-na-rend.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Ref << /F (nav-pa-3dv.pdf) /Page 0 >>", ""),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 30 30] /Ref << /F (nav-na-3dv.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 3},
			wantCodes:   []string{"reference-xobject-present", "reference-xobject-present", "reference-xobject-present"},
		},
		{
			name: "Template page PresSteps reaches Ref off-page",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /Names << /Templates << /Names [(tpl1) 4 0 R] >> >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
				"<< /Type /Template /PresSteps << /Type /NavNode /NA << /S /Rendition /R << /S /MR /C << /S /MCD /D 5 0 R >> >> >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (tpl-nav.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "Page PresSteps Prev-only link reaches Ref",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /PresSteps 4 0 R >>",
				"<< /Type /NavNode /Prev 5 0 R >>",
				"<< /Type /NavNode /PA << /S /Rendition /R << /S /MR /C << /S /MCD /D 6 0 R >> >> >> >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (nav-prev-only.pdf) /Page 0 >>", ""),
			},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"reference-xobject-present"},
		},
		{
			name: "3D stream wrong-type DV is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [<< /Type /Annot /Subtype /3D /Rect [0 0 10 10] /3DD 4 0 R >>] >>",
				pdftest.Stream("/Type /3D /Subtype /U3D /DV [1 2]", ""),
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name: "Page wrong-type PresSteps is undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /PresSteps 42 >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyWrongType},
		},
		{
			name: "PresSteps wrong-type NA PA Next Prev are undecided",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /PresSteps << /Type /NavNode /NA 1 /PA (bad) /Next [2] /Prev /Bad >> >>",
			},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{facts.WhyWrongType, facts.WhyWrongType, facts.WhyWrongType, facts.WhyWrongType},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runNoRefXObjects(t, pdftest.Serialize(tc.objects))
			if res.Outcome != tc.wantOutcome {
				t.Fatalf("outcome = %s, want %s (findings=%+v)", res.Outcome, tc.wantOutcome, res.Findings)
			}
			if res.Counts != tc.wantCounts {
				t.Fatalf("counts = %+v, want %+v", res.Counts, tc.wantCounts)
			}
			if len(res.Findings) != len(tc.wantCodes) {
				t.Fatalf("got %d findings (%+v), want %d (%v)", len(res.Findings), res.Findings, len(tc.wantCodes), tc.wantCodes)
			}
			for i, wantCode := range tc.wantCodes {
				if res.Findings[i].Code != wantCode {
					t.Errorf("finding[%d].Code = %q, want %q", i, res.Findings[i].Code, wantCode)
				}
			}
		})
	}
}

func TestNoReferenceXObjectsUnprovenMissingIndirectRefIsUndecided(t *testing.T) {
	// Corrupt xref offset so VerifyNoRepair fails; missing indirect /Ref 99 0 R
	// cannot be proven undefined and must be undecided, never pass.
	raw := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref 99 0 R", ""),
	})
	// Prepend a comment to invalidate xref byte offsets and force repair recovery.
	damaged := append([]byte("%junk-offset-shift\n"), raw...)
	res := runNoRefXObjects(t, damaged)
	if res.Outcome != rule.OutcomeUndecided || res.Counts != (rule.Counts{}) {
		t.Fatalf("damaged unproven missing Ref: outcome=%s counts=%+v findings=%+v, want undecided", res.Outcome, res.Counts, res.Findings)
	}
	if len(res.Findings) != 1 || res.Findings[0].Code != "ref-unresolved" {
		t.Fatalf("findings = %+v, want ref-unresolved", res.Findings)
	}
}

func TestNoReferenceXObjectsPrivacyNeverLeaksExternalPathOrID(t *testing.T) {
	secrets := []string{
		"/Users/alice/Confidential-Contract-2026.pdf",
		"Confidential-Contract-2026",
		"SecretLabelPage42",
		"DEADBEEF1234",
		"CAFEBABE5678",
		"SecretRenditionName",
		"/Users/alice/Secret-Clip.mp4",
		"SecretOutlineHeading",
	}
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /Outlines 7 0 R /Names << /Renditions << /Names [(SecretRenditionName) 6 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R /Fm1 5 0 R >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Ref << /F (/Users/alice/Confidential-Contract-2026.pdf) /Page (SecretLabelPage42) /ID [<DEADBEEF1234> <CAFEBABE5678>] >>", ""),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Ref (/Users/alice/Confidential-Contract-2026.pdf)", ""),
		"<< /Type /Rendition /S /MR /C << /Type /MediaClip /S /MCD /D (/Users/alice/Secret-Clip.mp4) >> >>",
		"<< /Type /Outlines /First 8 0 R /Last 8 0 R /Count 1 >>",
		"<< /Title (SecretOutlineHeading) /Parent 7 0 R /A << /S /URI /URI (https://example.invalid) >> >>",
	})
	res := runNoRefXObjects(t, data)
	if res.Outcome != rule.OutcomeFail || res.Counts.Failed != 2 {
		t.Fatalf("outcome=%s counts=%+v", res.Outcome, res.Counts)
	}
	blob, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range secrets {
		if bytes.Contains(blob, []byte(secret)) {
			t.Fatalf("serialized result leaked secret %q: %s", secret, string(blob))
		}
	}
}

func TestNoReferenceXObjectsStableIDAcrossRenumberingAndIDMayMove(t *testing.T) {
	base := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 4 0 R >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 12 34] /Ref << /F (a.pdf) /Page 0 >>", ""),
	})
	// Insert two dummy unreferenced objects before the Form XObject so its object number shifts from 4 to 6.
	renumbered := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 6 0 R >> >> >>",
		"<< /Dummy 1 >>",
		"<< /Dummy 2 >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 12 34] /Ref << /F (a.pdf) /Page 0 >>", ""),
	})
	r1 := runNoRefXObjects(t, base)
	r2 := runNoRefXObjects(t, renumbered)
	if len(r1.Findings) != 1 || len(r2.Findings) != 1 {
		t.Fatalf("findings counts = %d, %d", len(r1.Findings), len(r2.Findings))
	}
	if r1.Findings[0].ID != r2.Findings[0].ID {
		t.Fatalf("ID changed across renumbering: %s vs %s", r1.Findings[0].ID, r2.Findings[0].ID)
	}
	if r1.Findings[0].IDMayMove || r2.Findings[0].IDMayMove {
		t.Fatalf("unique finding without gaps should not set IDMayMove: %+v", r1.Findings[0])
	}
	if r1.Findings[0].Location.Object != "4 0 R" || r2.Findings[0].Location.Object != "6 0 R" {
		t.Fatalf("objects = %q, %q, want 4 0 R and 6 0 R", r1.Findings[0].Location.Object, r2.Findings[0].Location.Object)
	}

	// Two distinct Form XObjects with identical resource name and BBox on two pages
	// must get distinct IDs and set IDMayMove=true.
	dup := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 5 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Fm0 6 0 R >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 12 34] /Ref << /F (a.pdf) /Page 0 >>", ""),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 12 34] /Ref << /F (b.pdf) /Page 0 >>", ""),
	})
	rd := runNoRefXObjects(t, dup)
	if len(rd.Findings) != 2 {
		t.Fatalf("got %d findings, want 2", len(rd.Findings))
	}
	if rd.Findings[0].ID == rd.Findings[1].ID {
		t.Fatalf("duplicate IDs: %s", rd.Findings[0].ID)
	}
	if !rd.Findings[0].IDMayMove || !rd.Findings[1].IDMayMove {
		t.Fatalf("identical forms should set IDMayMove=true: %+v", rd.Findings)
	}
	if rd.Findings[0].Location.Page != 1 || rd.Findings[1].Location.Page != 2 {
		t.Fatalf("pages = %d, %d, want 1, 2", rd.Findings[0].Location.Page, rd.Findings[1].Location.Page)
	}
}

func TestNoReferenceXObjectsCancellation(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	}))
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := NoReferenceXObjects(canceled, doc); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	res, err := NoReferenceXObjects(t.Context(), doc)
	if err != nil || res.Outcome != rule.OutcomeNotApplicable {
		t.Fatalf("retry after cancel: res=%+v err=%v", res, err)
	}
}

func TestNoReferenceXObjectsWrongTypeValueKindAndGrammar(t *testing.T) {
	t.Run("Page Annots non-dict preserves value_kind and uses An article", func(t *testing.T) {
		res := runNoRefXObjects(t, pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [42] >>",
		}))
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 {
			t.Fatalf("res = %+v", res)
		}
		f := res.Findings[0]
		if f.Code != facts.WhyWrongType || f.Facts["value_kind"] != "integer" {
			t.Fatalf("finding = %+v, want wrong-type with value_kind=integer", f)
		}
		if f.Message[:10] != "An Annots " {
			t.Fatalf("message = %q, want 'An Annots ...'", f.Message)
		}
	})

	t.Run("Names AP non-string key preserves value_kind", func(t *testing.T) {
		res := runNoRefXObjects(t, pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /Names << /AP << /Names [42 4 0 R] >> >> >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
		}))
		if res.Outcome != rule.OutcomeUndecided || len(res.Findings) != 1 {
			t.Fatalf("res = %+v", res)
		}
		f := res.Findings[0]
		if f.Code != facts.WhyWrongType || f.Facts["value_kind"] != "integer" {
			t.Fatalf("finding = %+v, want wrong-type with value_kind=integer", f)
		}
	})
}
