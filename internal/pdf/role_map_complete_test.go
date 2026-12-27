package pdf

import (
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func roleMapObjects(value string) []string {
	return []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /StructTreeRoot /K [] " + value + " >>",
	}
}

func TestRoleMapEnumerationCompleteness(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		complete    bool
	}{
		{"absent", "", true},
		{"empty", "/RoleMap << >>", true},
		{"present", "/RoleMap << /Owned /Note >>", true},
		{"wrong-value-type", "/RoleMap << /Owned 42 >>", true},
		{"unreadable-value", "/RoleMap << /Owned 90 0 R >>", true},
		{"name-cycle", "/RoleMap << /Owned /Other /Other /Owned >>", true},
		{"null-map", "/RoleMap null", false},
		{"wrong-map-type", "/RoleMap 42", false},
		{"unreadable-map", "/RoleMap 90 0 R", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Read(t.Context(), pdftest.Serialize(roleMapObjects(tc.value)))
			if err != nil {
				t.Fatal(err)
			}
			facts, err := doc.StructureSyntax(t.Context())
			if err != nil || facts.RoleMapComplete != tc.complete {
				t.Fatal("wrong local enumeration fact", facts, err)
			}
		})
	}
	objects := roleMapObjects("")
	objects[0] = "<< /Type /Catalog /Pages 2 0 R >>"
	facts := graphRead(t, objects)
	if facts.Root.State != "absent" || !facts.RoleMapComplete {
		t.Fatal("absent structure root has no unobserved RoleMap entries", facts)
	}
}

func TestRoleMapCompletenessAtWorkBoundaries(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(roleMapObjects("/RoleMap << /A /Note /B /Note /Custom /Note >>")))
	if err != nil {
		t.Fatal(err)
	}
	before, during, after := false, false, false
	for work := 1; work <= 1000; work++ {
		facts, err := doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: 64, Nodes: 10000, Work: work})
		if err != nil {
			t.Fatal(err)
		}
		if facts.RoleMap.State != "present" {
			continue
		}
		limited := false
		for _, diagnostic := range facts.Diagnostics {
			limited = limited || diagnostic.Code == "work_limit"
		}
		if !limited {
			continue
		}
		switch len(facts.RoleEdges) {
		case 0:
			before = true
			if facts.RoleMapComplete {
				t.Fatal("unread keys reported as enumerated", work)
			}
		case 1, 2:
			during = true
			if facts.RoleMapComplete {
				t.Fatal("partial keys reported as enumerated", work)
			}
		case 3:
			if facts.RoleMapComplete {
				after = true
			}
		}
		if before && during && after {
			return
		}
	}
	t.Fatal("missing work-limit boundary coverage", before, during, after)
}
