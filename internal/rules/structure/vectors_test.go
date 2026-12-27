package structure_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/structure"
)

type structureAnswer struct {
	Outcome rule.Outcome
	Counts  rule.Counts
	Codes   []string
}

func (want structureAnswer) check(t *testing.T, got rule.Result) {
	t.Helper()
	var codes []string
	for _, f := range got.Findings {
		codes = append(codes, string(f.Outcome)+":"+f.Code)
	}
	if got.Outcome != want.Outcome || got.Counts != want.Counts || !slices.Equal(codes, want.Codes) {
		t.Errorf("%s: got %s %+v %v, want %+v", got.RuleID, got.Outcome, got.Counts, codes, want)
	}
}

func TestStructurePDFVectors(t *testing.T) {
	rules := map[string]func(context.Context, *facts.Document) (rule.Result, error){
		"standard-roles-not-remapped":          structure.StandardRolesNotRemapped,
		"role-map-no-loop":                     structure.RoleMapNoLoop,
		"custom-roles-reach-standard-type":     structure.CustomRolesReachStandardType,
		"parent-tree-matches-pages":            structure.ParentTreeMatchesPages,
		"structure-elements-know-their-parent": structure.StructureElementsKnowTheirParent,
		"structure-elements-well-formed":       structure.StructureElementsWellFormed,
	}
	for _, suite := range []struct {
		name string
		size int
	}{
		{"standard-remap", 58},
		{"role-map", 30},
		{"structure-integrity", 63},
		{"structure-misc-a-pdf-adapter", 47},
	} {
		t.Run(suite.name, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/" + suite.name + "/vectors.json")
			if err != nil {
				t.Fatal(err)
			}
			var file struct {
				Cases []struct {
					ID, Rule   string
					Objects    []string
					Damaged    bool
					Expected   structureAnswer
					WellFormed *structureAnswer `json:"well_formed"`
				}
			}
			if err := json.Unmarshal(raw, &file); err != nil {
				t.Fatal(err)
			}
			if len(file.Cases) != suite.size {
				t.Fatalf("got %d cases, want %d", len(file.Cases), suite.size)
			}
			for _, c := range file.Cases {
				t.Run(c.ID, func(t *testing.T) {
					fn, ok := rules[c.Rule]
					if !ok {
						t.Fatalf("unknown rule %q", c.Rule)
					}
					data := pdftest.Serialize(c.Objects)
					if c.Damaged {
						data = damagedPDF(data)
					}
					c.Expected.check(t, runRule(t, fn, data))
					if c.WellFormed != nil {
						c.WellFormed.check(t, runRule(t, structure.StructureElementsWellFormed, data))
					}
				})
			}
		})
	}
}
