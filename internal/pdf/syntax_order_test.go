package pdf

import (
	"slices"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestSyntaxObjectRetainsDecodedPhysicalKeyOrder(t *testing.T) {
	o := pdftest.StructureProbeObjects(map[string]any{"rolemap": "<< /Z /P /Probe#41 /ProbeB /ProbeB /H1 >>"}, true)
	doc, err := Read(t.Context(), pdftest.StructureProbeBytes(o, true))
	if err != nil {
		t.Fatal(err)
	}
	v, err := doc.SyntaxObject(t.Context(), Ref{Object: 6})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(v.Dict["RoleMap"].Keys, []string{"Z", "ProbeA", "ProbeB"}) {
		t.Fatal(v.Dict["RoleMap"].Keys)
	}
}
