package rule

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestMachineConditions(t *testing.T) {
	if got := MachineConditionCount(); got != 87 {
		t.Errorf("got %d conditions, want 87", got)
	}
	id := regexp.MustCompile(`^(0[1-9]|[12][0-9]|3[01])-[0-9]{3}$`)
	clause := regexp.MustCompile(`^(5|7(\.[1-9][0-9]*)+)$`)
	for i, c := range machineConditions {
		if !id.MatchString(c.ID) || !clause.MatchString(c.Clause) || blank(c.Title) {
			t.Errorf("malformed condition %+v", c)
		}
		if i > 0 && machineConditions[i-1].ID >= c.ID {
			t.Errorf("%s is repeated or out of order", c.ID)
		}
	}
}

// A mistyped condition in a rule would otherwise be listed as not checked.
func TestRulesClaimListedConditions(t *testing.T) {
	catalogue, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	claimed := map[string]bool{}
	for _, def := range catalogue.Definitions() {
		for _, id := range def.Conditions {
			claimed[id] = true
			if !slices.ContainsFunc(machineConditions, func(c Condition) bool { return c.ID == id }) {
				t.Errorf("%s claims %s, which is not a condition software can decide", def.ID, id)
			}
		}
	}
	open := catalogue.NotChecked()
	if len(open)+len(claimed) != MachineConditionCount() {
		t.Errorf("%d open and %d claimed conditions do not add up", len(open), len(claimed))
	}
	for _, c := range open {
		if claimed[c.ID] {
			t.Errorf("%s is claimed and listed as not checked", c.ID)
		}
	}
}

func TestNotCheckedSubtractsClaims(t *testing.T) {
	catalogue, err := NewCatalogue([]Definition{validDefinition()})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range catalogue.NotChecked() {
		if !strings.HasPrefix(c.Clause, "ISO 14289-1:2014 ") {
			t.Errorf("%s has clause %q without the standard", c.ID, c.Clause)
		}
		ids = append(ids, c.ID)
	}
	if len(ids) != 86 || strings.Join(ids[:3], " ") != "01-003 01-004 02-001" {
		t.Errorf("got %d conditions starting with %q", len(ids), ids[:3])
	}
}

// A title without the tolerance or exception of the standard would call a file
// wrong that the standard allows.
func TestTitlesNameExceptions(t *testing.T) {
	want := map[string]string{
		"14-003": "goes down", "20-002": "although there are additional ones",
		"28-002": "visible annotation other than a link, form control, popup or printer's mark",
		"28-004": "neither Contents nor alternative text", "28-005": "visible",
		"31-001": "unless Identity-H or Identity-V", "31-002": "unless Identity-H or Identity-V", "31-003": "unless that is Identity-H or Identity-V",
		"31-004": "embedded", "31-005": "embedded", "31-009": "visible text", "31-011": "visible text",
		"31-016": "used for visible text differs by more than 1/1000 unit", "31-022": "non-symbolic", "31-017": "visible text", "31-018": "visible text", "31-023": "non-symbolic",
	}
	for _, c := range machineConditions {
		if !strings.Contains(c.Title, want[c.ID]) {
			t.Errorf("title of %s leaves out %q: %s", c.ID, want[c.ID], c.Title)
		}
	}
}
