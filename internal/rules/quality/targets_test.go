package quality

import (
	"encoding/json"
	"math"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestFiniteBBoxGuard(t *testing.T) {
	if got := finiteBBox([4]float64{10, 20, 30, 40}); got == nil || *got != [4]float64{10, 20, 30, 40} {
		t.Fatalf("valid bbox = %v, want [10 20 30 40]", got)
	}
	if got := finiteBBox([4]float64{30, 40, 10, 20}); got == nil || *got != [4]float64{10, 20, 30, 40} {
		t.Fatalf("reversed bbox = %v, want normalized [10 20 30 40]", got)
	}
	for _, bad := range [][4]float64{
		{math.NaN(), 0, 10, 10},
		{0, math.Inf(1), 10, 10},
		{0, 0, math.Inf(-1), 10},
	} {
		if got := finiteBBox(bad); got != nil {
			t.Errorf("non-finite bbox %v returned %v, want nil", bad, got)
		}
		loc, _, err := (pageRegionTarget{page: 1, kind: "artifact", seqIndex: 1, bbox: bad}).Locate(t.Context())
		if err != nil {
			t.Fatalf("Locate failed: %v", err)
		}
		if loc.BBox != nil {
			t.Errorf("pageRegionTarget.Locate kept non-finite BBox: %v", loc.BBox)
		}
		if _, err := json.Marshal(loc); err != nil {
			t.Errorf("json.Marshal(loc) failed for guarded non-finite bbox: %v", err)
		}
	}
}

func TestElementRegionTargetClearsInheritedMCIDAndSetsMayMove(t *testing.T) {
	// Element owns MCID 7 on page 1; when locating a Form XObject finding on page 2
	// with hasMCID: false, Locate must NOT leak page 1's MCID [7] and must set MayMove=true.
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R >>",
		pdftest.Stream("", ""),
		"<< /Type /StructTreeRoot /K [6 0 R] >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 3 0 R /K 7 >>",
	})
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	target := elementRegionTarget{
		elem:     tree.Elements[0],
		page:     2,
		seqIndex: 3,
		bbox:     [4]float64{10, 20, 30, 40},
		hasMCID:  false,
	}
	loc, id, err := target.Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(loc.MCIDs) != 0 || loc.MCIDsTruncated {
		t.Fatalf("Form XObject finding leaked MCIDs: %v (truncated=%v)", loc.MCIDs, loc.MCIDsTruncated)
	}
	if !id.MayMove {
		t.Fatalf("elementRegionTarget must set MayMove=true, got %+v", id)
	}
}
