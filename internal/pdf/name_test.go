package pdf

import (
	"fmt"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestRawPDFNameComparison(t *testing.T) {
	for _, token := range []string{"/XRef", "/X#52ef", "/#58Ref", "/XRe#66"} {
		if !rawPDFNameIs(objectRawNode{kind: '/', data: []byte(token)}, "XRef") {
			t.Fatalf("equivalent name missed: %s", token)
		}
	}
	for _, token := range []string{"/X#2352ef", "/X#00Ref", "/X#GGef", "/X#", "/XRefOther", "XRef", "(XRef)"} {
		if rawPDFNameIs(objectRawNode{kind: token[0], data: []byte(token)}, "XRef") {
			t.Fatalf("distinct or invalid token matched: %s", token)
		}
	}
	// Confirm the parser and raw comparison decode exactly once.
	source := "/X#2352ef "
	parsed, err := model.ParseObject(t.Context(), &source, 0)
	if err != nil || parsed != types.Name("X#52ef") {
		t.Fatalf("unexpected parser name: %v %v", parsed, err)
	}
}

func TestEscapedNamesInObjectAndXRefStreams(t *testing.T) {
	for _, flate := range []bool{false, true} {
		t.Run(fmt.Sprint(flate), func(t *testing.T) {
			data, err := pdftest.ObjectStreamEscapedNames(flate, "(Annual report)")
			if err != nil {
				t.Fatal(err)
			}
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			f := doc.Facts
			if f.XRefKind != "stream" || !f.XRefChainComplete || f.RevisionsSeen == nil || *f.RevisionsSeen != 1 || !f.ObjectStreamsUsed || len(doc.Pages) != 1 {
				t.Fatalf("escaped syntax misclassified: %+v", f)
			}
			title, err := doc.EffectiveInfoString(t.Context(), "Title")
			if err != nil || title.State != StatePresent || string(title.Bytes) != "Annual report" {
				t.Fatalf("escaped object stream source: %+v %v", title, err)
			}
		})
	}
}

func TestEscapedLinearizationNames(t *testing.T) {
	for _, streams := range []bool{false, true} {
		doc, err := Read(t.Context(), pdftest.LinearizedEscapedNames("<< /Title (Annual report) >>", streams))
		if err != nil {
			t.Fatal(err)
		}
		f := doc.Facts
		if !f.Linearized || !f.XRefChainComplete || f.XRefSectionsSeen != 2 || f.Linearization == nil || !f.Linearization.Consistent || f.RevisionsSeen == nil || *f.RevisionsSeen != 1 {
			t.Fatalf("escaped linearization names: %+v", f)
		}
	}
}
