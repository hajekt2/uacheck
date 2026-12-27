package facts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestCatalogLanguageDeclaredAndBlank(t *testing.T) {
	tests := []struct {
		name      string
		entry     string
		wantState State
		wantBlank bool
	}{
		{"absent", "", Absent, false},
		{"null", "/Lang null", Absent, false},
		{"undefined", "/Lang 9 0 R", Absent, false},
		{"empty", "/Lang ()", Absent, true},
		{"empty UTF-16", "/Lang <FEFF>", Absent, true},
		{"spaces", "/Lang (   )", Absent, true},
		{"UTF-16 space", "/Lang <FEFF0020>", Absent, true},
		{"UTF-16 nbsp", "/Lang <FEFF00A0>", Absent, true},
		{"single-byte NUL", "/Lang <00>", Absent, true},
		{"UTF-16 NUL", "/Lang <FEFF0000>", Absent, true},
		{"single-byte trailing NUL declared", "/Lang <454E2D555300>", Present, false},
		{"UTF-16 trailing NUL declared", "/Lang <FEFF0045004E002D005500530000>", Present, false},
		{"undecodable PDFDoc <01> unknown", "/Lang <01>", Unknown, false},
		{"invalid UTF-8 <EFBBBF80> unknown", "/Lang <EFBBBF80>", Unknown, false},
		{"UTF-8 language escape unknown", "/Lang <EFBBBF1B656E1B>", Unknown, false},
		{"UTF-8 empty", "/Lang <EFBBBF>", Absent, true},
		{"UTF-8 spaces", "/Lang <EFBBBF2009>", Absent, true},
		{"well-formed", "/Lang (en-GB)", Present, false},
		{"malformed underscore still declared", "/Lang (en_US)", Present, false},
		{"malformed padded still declared", "/Lang ( en )", Present, false},
		{"malformed non-ASCII still declared", `/Lang (\351n)`, Present, false},
		{"undecodable UTF-16 unknown", "/Lang <FEFF006500>", Unknown, false},
		{"language escape unknown", "/Lang <FEFF001B656E001B0065006E>", Unknown, false},
		{"wrong type unknown", "/Lang 5", Unknown, false},
		{"duplicate key unknown", "/Lang (en) /Lang (fr)", Unknown, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cl := openLanguage(t, languagePDF(tt.entry))
			if got := cl.Declared(); got != tt.wantState {
				t.Errorf("Declared() = %v, want %v (cl=%+v)", got, tt.wantState, *cl)
			}
			if got := cl.EmptyOrBlank(); got != tt.wantBlank {
				t.Errorf("EmptyOrBlank() = %v, want %v (cl=%+v)", got, tt.wantBlank, *cl)
			}
		})
	}
	var nilCL *CatalogLanguage
	if nilCL.Declared() != Unknown || nilCL.EmptyOrBlank() {
		t.Errorf("nil CatalogLanguage: Declared=%v EmptyOrBlank=%v", nilCL.Declared(), nilCL.EmptyOrBlank())
	}
}

func TestIsBlankTextAllWhiteSpaceCodePoints(t *testing.T) {
	whiteSpace := []rune{
		0x0009, 0x000A, 0x000B, 0x000C, 0x000D, 0x0020, 0x0085, 0x00A0,
		0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004, 0x2005, 0x2006,
		0x2007, 0x2008, 0x2009, 0x200A, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000,
	}
	if !IsBlankText("") {
		t.Fatal("empty string should be blank")
	}
	for _, r := range whiteSpace {
		if !IsBlankText(string(r)) {
			t.Errorf("U+%04X should be blank", r)
		}
	}
	for _, s := range []string{"a", " a ", "\u200B", "0"} {
		if IsBlankText(s) {
			t.Errorf("%q should not be blank", s)
		}
	}
}

func TestFormFieldsCancelDoesNotPoisonCache(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< /FT /Tx /T (name) /TU (Enter your name) >>",
	})
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.FormFields(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled FormFields err = %v, want context.Canceled", err)
	}
	if doc.formFields != nil {
		t.Fatal("canceled FormFields poisoned cache")
	}
	ff, err := doc.FormFields(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if ff.State != Present || len(ff.Nodes) != 1 || HasNonBlankText(ff.Nodes[0].TU) != Present {
		t.Fatalf("FormFields after cancel = %+v", ff)
	}
}

func TestAnnotStructLangCancelAndNilGuards(t *testing.T) {
	var nilDoc *Document
	if got, err := nilDoc.Annotations(t.Context()); err != nil || got != nil {
		t.Fatalf("nil Annotations = %v, %v", got, err)
	}
	if got, err := nilDoc.FormFields(t.Context()); err != nil || got.State != Unknown {
		t.Fatalf("nil FormFields = %+v, %v", got, err)
	}
	if got, err := nilDoc.AnnotStructLang(t.Context(), nil); err != nil || got.Lang != ChainLangUnknown {
		t.Fatalf("nil AnnotStructLang = %+v, %v", got, err)
	}
	if got, err := nilDoc.FormWidgetStructLang(t.Context(), nil); err != nil || got.Lang != ChainLangUnknown {
		t.Fatalf("nil FormWidgetStructLang = %+v, %v", got, err)
	}

	data := pdftest.Annotated(
		"/K [<< /S /Annot /Lang (en) /K << /Type /OBJR /Obj 5 0 R >> >>]",
		[]string{"/Annots [5 0 R]"},
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (note) >>",
	)
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	annots, err := doc.Annotations(t.Context())
	if err != nil || len(annots) != 1 {
		t.Fatalf("Annotations = %v, %v", annots, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.AnnotStructLang(canceled, annots[0]); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled AnnotStructLang err = %v, want context.Canceled", err)
	}
	if doc.annotStructIndex != nil {
		t.Fatal("canceled AnnotStructLang poisoned cache")
	}
	st, err := doc.AnnotStructLang(t.Context(), annots[0])
	if err != nil {
		t.Fatal(err)
	}
	if st.Lang != ChainLangOwn || st.ActualTextExcused != Absent {
		t.Fatalf("AnnotStructLang = %+v, want ChainLangOwn / Absent", st)
	}
}

func TestSharedAnnotationAcross3000PagesFast(t *testing.T) {
	const pages = 3000
	// Build a 3,000-page PDF where every page lists the same indirect annotation
	// with a large Contents string and an OBJR structure element.
	bigText := strings.Repeat("A", 8192)
	objects := make([]string, 0, pages+6)
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /Lang (en) >>",
		"", // 2: Pages
		"<< /Type /StructTreeRoot /K [4 0 R] >>",
		"<< /Type /StructElem /S /Annot /P 3 0 R /Lang (fr) /K << /Type /OBJR /Obj 5 0 R >> >>",
		fmt.Sprintf("<< /Subtype /Text /Rect [10 10 50 50] /Contents (%s) >>", bigText),
	)
	kids := make([]string, 0, pages)
	for i := 0; i < pages; i++ {
		objNum := 6 + i
		kids = append(kids, fmt.Sprintf("%d 0 R", objNum))
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>")
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages)

	start := time.Now()
	doc, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	annots, err := doc.Annotations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(annots) != 1 {
		t.Fatalf("len(annots) = %d, want 1 deduplicated annotation", len(annots))
	}
	st, err := doc.AnnotStructLang(t.Context(), annots[0])
	if err != nil {
		t.Fatal(err)
	}
	if st.Lang != ChainLangOwn {
		t.Fatalf("st.Lang = %v, want ChainLangOwn", st.Lang)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("3,000-page shared annotation took %s, want < 10s", elapsed)
	}
}

func TestElementLangNulAndDuplicateParentTreeNums(t *testing.T) {
	// Single-byte <00> and UTF-16BE <FEFF0000> are LangEmpty; trailing NUL EN-US\x00 is LangDeclared.
	for name, tc := range map[string]struct {
		lang string
		want ChainLangKind
	}{
		"single-byte NUL":       {"/Lang <00>", ChainLangEmpty},
		"single-byte NUL space": {"/Lang <0020>", ChainLangEmpty},
		"UTF-16BE NUL":          {"/Lang <FEFF0000>", ChainLangEmpty},
		"single-byte EN-US NUL": {"/Lang <454E2D555300>", ChainLangOwn},
		"UTF-16BE EN-US NUL":    {"/Lang <FEFF0045004E002D005500530000>", ChainLangOwn},
	} {
		t.Run(name, func(t *testing.T) {
			data := pdftest.Annotated(
				"/K [<< /S /Annot "+tc.lang+" /K << /Type /OBJR /Obj 5 0 R >> >>]",
				[]string{"/Annots [5 0 R]"},
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (note) >>",
			)
			doc, err := Open(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			annots, err := doc.Annotations(t.Context())
			if err != nil || len(annots) != 1 {
				t.Fatalf("Annotations = %v, %v", annots, err)
			}
			st, err := doc.AnnotStructLang(t.Context(), annots[0])
			if err != nil {
				t.Fatal(err)
			}
			if st.Lang != tc.want {
				t.Errorf("%s: got %v, want %v", name, st.Lang, tc.want)
			}
		})
	}

	// Duplicate key in ParentTree /Nums must yield Unknown, not overwrite silently.
	dupData := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
		"<< /Type /StructTreeRoot /K [6 0 R 7 0 R] /ParentTree << /Nums [0 6 0 R 0 7 0 R] >> >>",
		"<< /Subtype /Text /Rect [10 10 50 50] /Contents (note) /StructParent 0 >>",
		"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (en) >>",
		"<< /Type /StructElem /S /Annot /P 4 0 R /Lang (fr) >>",
	})
	doc, err := Open(t.Context(), dupData)
	if err != nil {
		t.Fatal(err)
	}
	annots, err := doc.Annotations(t.Context())
	if err != nil || len(annots) != 1 {
		t.Fatalf("Annotations = %v, %v", annots, err)
	}
	st, err := doc.AnnotStructLang(t.Context(), annots[0])
	if err != nil {
		t.Fatal(err)
	}
	if st.Lang != ChainLangUnknown || st.ActualTextExcused != Unknown {
		t.Fatalf("duplicate ParentTree key = %+v, want Unknown", st)
	}
}

func TestEvalUnreachedValidationRoleMapAndPrivateAncestors(t *testing.T) {
	cases := []struct {
		name string
		objs []string
	}{
		{
			name: "Type Bogus at i==0",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
				"<< /Type /StructTreeRoot /ParentTree << /Nums [0 6 0 R] >> >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /Bogus /S /Annot /P 4 0 R /Lang (en) >>",
			},
		},
		{
			name: "reached Private ancestor above unreached element",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
				"<< /Type /StructTreeRoot /K [7 0 R] /ParentTree << /Nums [0 6 0 R] >> >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P 7 0 R /Lang (en) >>",
				"<< /Type /StructElem /S /Private /P 4 0 R >>",
			},
		},
		{
			name: "RoleMap maps custom role to Private",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
				"<< /Type /StructTreeRoot /RoleMap << /MyPriv /Private >> /ParentTree << /Nums [0 6 0 R] >> >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /MyPriv /P 4 0 R /Lang (en) >>",
			},
		},
		{
			name: "detached parent Type NotARoot",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
				"<< /Type /StructTreeRoot /ParentTree << /Nums [0 6 0 R] >> >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /P << /Type /NotARoot >> /Lang (en) >>",
			},
		},
		{
			name: "missing P entry",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
				"<< /Type /StructTreeRoot /ParentTree << /Nums [0 6 0 R] >> >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
				"<< /Type /StructElem /S /Annot /Lang (en) >>",
			},
		},
		{
			name: "UTF-16BE inline language escape on element Lang",
			objs: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
				"<< /Type /StructTreeRoot /K [6 0 R] >>",
				"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
				"<< /Type /StructElem /S /Annot /P 4 0 R /Lang <FEFF001B656E001B> /K << /Type /OBJR /Obj 5 0 R >> >>",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Open(t.Context(), pdftest.Serialize(tc.objs))
			if err != nil {
				t.Fatal(err)
			}
			annots, err := doc.Annotations(t.Context())
			if err != nil || len(annots) != 1 {
				t.Fatalf("Annotations = %v, %v", annots, err)
			}
			st, err := doc.AnnotStructLang(t.Context(), annots[0])
			if err != nil {
				t.Fatal(err)
			}
			if st.Lang != ChainLangUnknown {
				t.Fatalf("%s: st.Lang = %v, want ChainLangUnknown (st=%+v)", tc.name, st.Lang, st)
			}
		})
	}
}

func TestZeroObjectRefAndSubtypeAnnotationNumbering(t *testing.T) {
	// 0 0 R on a repaired PDF must not produce an invalid Location.Object ("0 0 R").
	zeroData := damaged(pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [0 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [0 0 R] >>",
	}))
	doc, err := Open(t.Context(), zeroData)
	if err != nil {
		t.Fatal(err)
	}
	annots, err := doc.Annotations(t.Context())
	if err != nil || len(annots) != 1 {
		t.Fatalf("Annotations = %v, %v", annots, err)
	}
	loc, _, err := annots[0].Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if loc.Object != "" {
		t.Fatalf("0 0 R Annot.Locate Object = %q, want empty", loc.Object)
	}
	// FormFieldTarget with 0 0 R must also omit Object.
	fLoc, _, err := (FormFieldTarget{Field: &FormFieldNode{Ref: &pdf.Ref{Object: 0, Generation: 0}, n: 1}}).Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if fLoc.Object != "" {
		t.Fatalf("0 0 R FormFieldTarget.Locate Object = %q, want empty", fLoc.Object)
	}

	// Unreadable Annots item (Subtype=="") and /Subtype /annotation must not collide on N=1.
	dupSubData := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [42 4 0 R] >>",
		"<< /Subtype /annotation /Rect [10 10 50 50] /Contents (hi) /StructParent (bad) >>",
	})
	doc2, err := Open(t.Context(), dupSubData)
	if err != nil {
		t.Fatal(err)
	}
	annots2, err := doc2.Annotations(t.Context())
	if err != nil || len(annots2) != 2 {
		t.Fatalf("Annotations = %v, %v", annots2, err)
	}
	_, id0, err := annots2[0].Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, id1, err := annots2[1].Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if id0.Type != "annotation" || id1.Type != "annotation" || id0.N == id1.N {
		t.Fatalf("expected distinct N for unreadable entry and /Subtype /annotation: id0=%+v id1=%+v", id0, id1)
	}
}

func TestEvalUnreachedMutationGapsAndCancelSafety(t *testing.T) {
	// 1. Empty /Lang on unreached Private element -> ChainLangUnknown (not ChainLangEmpty).
	t.Run("unreached Private with empty Lang", func(t *testing.T) {
		doc, err := Open(t.Context(), pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
			"<< /Type /StructTreeRoot /ParentTree << /Nums [0 6 0 R] >> >>",
			"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
			"<< /Type /StructElem /S /Private /P 4 0 R /Lang () >>",
		}))
		if err != nil {
			t.Fatal(err)
		}
		annots, err := doc.Annotations(t.Context())
		if err != nil || len(annots) != 1 {
			t.Fatalf("Annotations = %v, %v", annots, err)
		}
		st, err := doc.AnnotStructLang(t.Context(), annots[0])
		if err != nil {
			t.Fatal(err)
		}
		if st.Lang != ChainLangUnknown || st.LangWhy != "language-unknown" {
			t.Fatalf("got %+v, want ChainLangUnknown/language-unknown", st)
		}
	})

	// 2. /P cycle in unreached ParentTree chain -> ChainLangUnknown (structure-incomplete).
	t.Run("unreached P cycle", func(t *testing.T) {
		doc, err := Open(t.Context(), pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
			"<< /Type /StructTreeRoot /ParentTree << /Nums [0 6 0 R] >> >>",
			"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
			"<< /Type /StructElem /S /Annot /P 7 0 R /Lang (en) >>",
			"<< /Type /StructElem /S /P /P 6 0 R >>",
		}))
		if err != nil {
			t.Fatal(err)
		}
		annots, err := doc.Annotations(t.Context())
		if err != nil || len(annots) != 1 {
			t.Fatalf("Annotations = %v, %v", annots, err)
		}
		st, err := doc.AnnotStructLang(t.Context(), annots[0])
		if err != nil {
			t.Fatal(err)
		}
		if st.Lang != ChainLangUnknown || st.LangWhy != "structure-incomplete" {
			t.Fatalf("got %+v, want ChainLangUnknown/structure-incomplete", st)
		}
	})

	// 3. /P depth limit in unreached ParentTree chain -> ChainLangUnknown (depth-limit).
	t.Run("unreached P depth limit", func(t *testing.T) {
		const chainLen = maxDepth + 2
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
			"<< /Type /StructTreeRoot /ParentTree << /Nums [0 6 0 R] >> >>",
			"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
		}
		for i := 0; i < chainLen; i++ {
			parent := 4
			if i+1 < chainLen {
				parent = 6 + i + 1
			}
			extra := ""
			if i == 0 {
				extra = " /Lang (en)"
			}
			objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P %d 0 R%s >>", parent, extra))
		}
		doc, err := Open(t.Context(), pdftest.Serialize(objs))
		if err != nil {
			t.Fatal(err)
		}
		annots, err := doc.Annotations(t.Context())
		if err != nil || len(annots) != 1 {
			t.Fatalf("Annotations = %v, %v", annots, err)
		}
		st, err := doc.AnnotStructLang(t.Context(), annots[0])
		if err != nil {
			t.Fatal(err)
		}
		if st.Lang != ChainLangUnknown || st.LangWhy != WhyDepthLimit {
			t.Fatalf("got %+v, want ChainLangUnknown/depth-limit", st)
		}
	})

	// 4. Wrong StructTreeRoot ref -> ChainLangUnknown (structure-incomplete).
	t.Run("unreached wrong StructTreeRoot ref", func(t *testing.T) {
		doc, err := Open(t.Context(), pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
			"<< /Type /StructTreeRoot /ParentTree << /Nums [0 6 0 R] >> >>",
			"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
			"<< /Type /StructElem /S /Annot /P 7 0 R /Lang (en) >>",
			"<< /Type /StructTreeRoot >>",
		}))
		if err != nil {
			t.Fatal(err)
		}
		annots, err := doc.Annotations(t.Context())
		if err != nil || len(annots) != 1 {
			t.Fatalf("Annotations = %v, %v", annots, err)
		}
		st, err := doc.AnnotStructLang(t.Context(), annots[0])
		if err != nil {
			t.Fatal(err)
		}
		if st.Lang != ChainLangUnknown || st.LangWhy != "structure-incomplete" {
			t.Fatalf("got %+v, want ChainLangUnknown/structure-incomplete", st)
		}
	})

	// 5. ListedAgain reached ancestor above unreached element -> ChainLangUnknown.
	t.Run("unreached ListedAgain reached ancestor", func(t *testing.T) {
		doc, err := Open(t.Context(), pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
			"<< /Type /StructTreeRoot /K [8 0 R 9 0 R] /ParentTree << /Nums [0 6 0 R] >> >>",
			"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent 0 >>",
			"<< /Type /StructElem /S /Annot /P 7 0 R /Lang (en) >>",
			"<< /Type /StructElem /S /Span /P 8 0 R >>",
			"<< /Type /StructElem /S /P /P 4 0 R /K [7 0 R] >>",
			"<< /Type /StructElem /S /Div /P 4 0 R /K [7 0 R] >>",
		}))
		if err != nil {
			t.Fatal(err)
		}
		annots, err := doc.Annotations(t.Context())
		if err != nil || len(annots) != 1 {
			t.Fatalf("Annotations = %v, %v", annots, err)
		}
		st, err := doc.AnnotStructLang(t.Context(), annots[0])
		if err != nil {
			t.Fatal(err)
		}
		if st.Lang != ChainLangUnknown {
			t.Fatalf("got %+v, want ChainLangUnknown", st)
		}
	})

	// 6. ListedAgain inside Private -> ActualTextExcused Unknown (structure-reference-ambiguous).
	t.Run("ListedAgain inside Private sets ActualTextExcused Unknown", func(t *testing.T) {
		doc, err := Open(t.Context(), pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [5 0 R] >>",
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] >>",
			"<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) >>",
			"<< /Type /StructElem /S /Annot /P 7 0 R /K << /Type /OBJR /Obj 5 0 R >> >>",
			"<< /Type /StructElem /S /Private /P 4 0 R /K [6 0 R] >>",
			"<< /Type /StructElem /S /P /P 4 0 R /K [6 0 R] >>",
		}))
		if err != nil {
			t.Fatal(err)
		}
		annots, err := doc.Annotations(t.Context())
		if err != nil || len(annots) != 1 {
			t.Fatalf("Annotations = %v, %v", annots, err)
		}
		st, err := doc.AnnotStructLang(t.Context(), annots[0])
		if err != nil {
			t.Fatal(err)
		}
		if st.ActualTextExcused != Unknown || st.ActualTextWhy != "structure-reference-ambiguous" {
			t.Fatalf("got %+v, want ActualTextExcused=Unknown/structure-reference-ambiguous", st)
		}
	})

	// 7. RoleMap cache reuse & cancel safety: 5,000 annotations via ParentTree
	// to distinct unreached elements with a long RoleMap chain run fast, and a
	// cancelled mid-read discards annotStructIndex rather than poisoning it.
	t.Run("shared RoleMap cache fast and cancel-safe", func(t *testing.T) {
		const roleChain = 2000
		const numAnnots = 2000
		var rm strings.Builder
		rm.WriteString("<<")
		for i := 0; i < roleChain; i++ {
			fmt.Fprintf(&rm, " /R%d /R%d", i, i+1)
		}
		fmt.Fprintf(&rm, " /R%d /Annot >>", roleChain)

		// 1: Catalog, 2: Pages, 3: Page, 4: StructTreeRoot, 5: RoleMap, 6: ParentTree
		// 7..7+numAnnots-1: Annotations
		// 7+numAnnots..7+2*numAnnots-1: Unreached StructElems
		objs := make([]string, 0, 6+2*numAnnots)
		var annotsList, numsList strings.Builder
		for i := 0; i < numAnnots; i++ {
			aRef := 7 + i
			eRef := 7 + numAnnots + i
			fmt.Fprintf(&annotsList, " %d 0 R", aRef)
			fmt.Fprintf(&numsList, " %d %d 0 R", i, eRef)
		}
		objs = append(objs,
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [%s] >>", annotsList.String()),
			"<< /Type /StructTreeRoot /RoleMap 5 0 R /ParentTree 6 0 R >>",
			rm.String(),
			fmt.Sprintf("<< /Nums [%s] >>", numsList.String()),
		)
		for i := 0; i < numAnnots; i++ {
			objs = append(objs, fmt.Sprintf("<< /Subtype /Text /Rect [10 10 50 50] /Contents (hi) /StructParent %d >>", i))
		}
		for i := 0; i < numAnnots; i++ {
			objs = append(objs, "<< /Type /StructElem /S /R0 /P 4 0 R /Lang (en) >>")
		}

		doc, err := Open(t.Context(), pdftest.Serialize(objs))
		if err != nil {
			t.Fatal(err)
		}
		annots, err := doc.Annotations(t.Context())
		if err != nil || len(annots) != numAnnots {
			t.Fatalf("Annotations = %d, %v", len(annots), err)
		}
		// Warm index, then stop mid-evalUnreached via a stopping context and confirm
		// annotStructIndex is discarded so a clean call afterwards succeeds.
		if _, err := doc.getAnnotStructIndex(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := doc.loadStructParentTree(t.Context(), doc.annotStructIndex); err != nil {
			t.Fatal(err)
		}
		stopCtx := &stopping{Context: t.Context(), left: 6}
		if _, err := doc.AnnotStructLang(stopCtx, annots[0]); !errors.Is(err, context.Canceled) {
			t.Fatalf("stopping AnnotStructLang err = %v, want context.Canceled", err)
		}
		if doc.annotStructIndex != nil {
			t.Fatal("stopped evalUnreached must discard annotStructIndex to avoid poisoning RoleMap/string caches")
		}

		start := time.Now()
		for _, a := range annots {
			st, err := doc.AnnotStructLang(t.Context(), a)
			if err != nil {
				t.Fatal(err)
			}
			if st.Lang != ChainLangOwn {
				t.Fatalf("st.Lang = %v, want ChainLangOwn", st.Lang)
			}
		}
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Fatalf("%d annotations over %d-step RoleMap took %s, want < 5s", numAnnots, roleChain, elapsed)
		}
	})
}

func TestSharedLargeBlankStringsCachedOnce(t *testing.T) {
	// 3,000 items sharing a large blank string across
	// /ActualText, /Lang, /Contents, and /TU must cache blankness once in
	// stringEntry and finish well under 2 seconds.
	const count = 3000
	blank := strings.Repeat(" ", 128*1024)

	// Objects:
	// 1: Catalog, 2: Pages, 3: Page, 4: StructTreeRoot, 5: shared blank string,
	// 6: AcroForm
	// 7..7+count-1: Annotations/Widgets with /Contents 5 0 R /TU 5 0 R
	// 7+count..7+2*count-1: StructElems with /ActualText 5 0 R /Lang 5 0 R
	var annotsRef, fieldsRef, elemsRef strings.Builder
	for i := 0; i < count; i++ {
		aRef := 7 + i
		eRef := 7 + count + i
		fmt.Fprintf(&annotsRef, " %d 0 R", aRef)
		fmt.Fprintf(&fieldsRef, " %d 0 R", aRef)
		fmt.Fprintf(&elemsRef, " %d 0 R", eRef)
	}
	objs := make([]string, 0, 6+2*count)
	objs = append(objs,
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /AcroForm 6 0 R /Lang (en) >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [%s] >>", annotsRef.String()),
		fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] >>", elemsRef.String()),
		"("+blank+")",
		fmt.Sprintf("<< /Fields [%s] >>", fieldsRef.String()),
	)
	for i := 0; i < count; i++ {
		objs = append(objs, "<< /Subtype /Widget /FT /Tx /Rect [10 10 50 50] /Contents 5 0 R /TU 5 0 R >>")
	}
	for i := 0; i < count; i++ {
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /Form /P 4 0 R /ActualText 5 0 R /Lang 5 0 R /K << /Type /OBJR /Obj %d 0 R >> >>", 7+i))
	}

	data := pdftest.Serialize(objs)
	start := time.Now()
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	annots, err := doc.Annotations(t.Context())
	if err != nil || len(annots) != count {
		t.Fatalf("Annotations = %d, %v", len(annots), err)
	}
	for _, a := range annots {
		if HasNonBlankText(a.Contents) != Absent {
			t.Fatalf("expected blank Contents to be Absent")
		}
		st, err := doc.AnnotStructLang(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		if st.ActualTextExcused != Absent || st.Lang != ChainLangEmpty {
			t.Fatalf("got %+v, want ActualTextExcused=Absent Lang=ChainLangEmpty", st)
		}
	}
	ff, err := doc.FormFields(t.Context())
	if err != nil || len(ff.Nodes) != count {
		t.Fatalf("FormFields = %d, %v", len(ff.Nodes), err)
	}
	for _, n := range ff.Nodes {
		if HasNonBlankText(n.TU) != Absent {
			t.Fatalf("expected blank TU to be Absent")
		}
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("shared 128 KB blank strings across %d items took %s, want < 5s", count, elapsed)
	}
}

func TestDirectParentTreeCacheAndCancelSafety(t *testing.T) {
	const chainDepth = 200
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [<< /Subtype /Text /Rect [10 10 50 50] /Contents (a) /StructParent 0 >> << /Subtype /Text /Rect [60 10 90 50] /Contents (b) /StructParent 0 >> << /Subtype /Text /Rect [100 10 130 50] /Contents (c) /StructParent 1 >>] >>",
		"<< /Type /StructTreeRoot /ParentTree << /Nums [0 << /Type /StructElem /S /Annot /Lang (en) /P 5 0 R >> 1 << /Type /StructElem /S /Annot /Lang () /P 5 0 R >>] >> >>",
	}
	for i := 0; i < chainDepth; i++ {
		parent := 4
		if i+1 < chainDepth {
			parent = 5 + i + 1
		}
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P %d 0 R >>", parent))
	}
	doc, err := Open(t.Context(), pdftest.Serialize(objs))
	if err != nil {
		t.Fatal(err)
	}
	annots, err := doc.Annotations(t.Context())
	if err != nil || len(annots) != 3 {
		t.Fatalf("Annotations = %d, %v", len(annots), err)
	}
	if _, err := doc.getAnnotStructIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.loadStructParentTree(t.Context(), doc.annotStructIndex); err != nil {
		t.Fatal(err)
	}
	// Cancel mid-walk of the direct ParentTree entry: must discard annotStructIndex
	// rather than caching a partial result under sp=0.
	stopCtx := &stopping{Context: t.Context(), left: 10}
	if _, err := doc.AnnotStructLang(stopCtx, annots[0]); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopping AnnotStructLang err = %v, want context.Canceled", err)
	}
	if doc.annotStructIndex != nil {
		t.Fatal("stopped direct ParentTree evalUnreached must discard annotStructIndex")
	}
	wantLangs := []ChainLangKind{ChainLangOwn, ChainLangOwn, ChainLangEmpty}
	for i, a := range annots {
		st, err := doc.AnnotStructLang(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		if st.Lang != wantLangs[i] {
			t.Fatalf("annot[%d] st.Lang = %v, want %v", i, st.Lang, wantLangs[i])
		}
	}
	if _, cached := doc.annotStructIndex.unreachedSPCache[0]; !cached {
		t.Fatal("expected sp=0 to be cached in unreachedSPCache after successful read")
	}
	if _, cached := doc.annotStructIndex.unreachedSPCache[1]; !cached {
		t.Fatal("expected sp=1 to be cached in unreachedSPCache after successful read")
	}
	// Overwrite unreachedSPCache[0] with a sentinel and verify the next read of
	// sp=0 returns the sentinel from the cache rather than re-walking.
	sentinel := AnnotStructLang{ActualTextExcused: Present, Lang: ChainLangOuter, LangWhy: "sentinel-cache-hit"}
	doc.annotStructIndex.unreachedSPCache[0] = sentinel
	got, err := doc.AnnotStructLang(t.Context(), annots[1])
	if err != nil {
		t.Fatal(err)
	}
	if got != sentinel {
		t.Fatalf("cached lookup for sp=0 returned %+v, want sentinel %+v", got, sentinel)
	}
}
