package rule

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestBuiltin(t *testing.T) {
	catalogue, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	defs := catalogue.Definitions()
	if len(defs) != 149 {
		t.Errorf("got %d rules, want 149", len(defs))
	}
	condition := regexp.MustCompile(`^(0[1-9]|[12][0-9]|3[01])-[0-9]{3}$`)
	for _, def := range defs {
		if def.Category == Quality && (def.Standard != "" || def.Clause != "" || len(def.Conditions) > 0) {
			t.Errorf("%s: quality rule cites the standard", def.ID)
		}
		for _, c := range def.Conditions {
			if !condition.MatchString(c) {
				t.Errorf("%s: condition %q is not a Matterhorn index", def.ID, c)
			}
		}
	}
}

// A conformance rule without a Matterhorn condition is a deliberate choice.
func TestConformanceRulesWithoutCondition(t *testing.T) {
	catalogue, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, def := range catalogue.Definitions() {
		if def.Category == Conformance && len(def.Conditions) == 0 {
			got = append(got, def.ID)
		}
	}
	want := []string{"document-marked-tagged"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Clause 7.18.2 (Matterhorn 28-006) requires unknown annotation subtypes to follow
// 7.18.1, not 7.18.3, so page-tab-order-follows-structure must not claim 28-006.
func TestCondition28006Scope(t *testing.T) {
	catalogue, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if def, ok := catalogue.Lookup("page-tab-order-follows-structure"); !ok {
		t.Fatal("missing page-tab-order-follows-structure")
	} else if slices.Contains(def.Conditions, "28-006") {
		t.Errorf("page-tab-order-follows-structure must not claim 28-006: %v", def.Conditions)
	}
	var claiming []string
	for _, def := range catalogue.Definitions() {
		if slices.Contains(def.Conditions, "28-006") {
			claiming = append(claiming, def.ID)
		}
	}
	want := []string{"annotation-alternative-description", "annotation-tagged-annot"}
	if !slices.Equal(claiming, want) {
		t.Errorf("rules claiming 28-006 = %v, want %v", claiming, want)
	}
}

func TestCatalogueIsNotAliased(t *testing.T) {
	def := validDefinition()
	catalogue, err := NewCatalogue([]Definition{def})
	if err != nil {
		t.Fatal(err)
	}
	def.Conditions[0] = "99-999"
	got, _ := catalogue.Lookup(def.ID)
	got.Conditions[0] = "99-999"
	catalogue.Definitions()[0].Conditions[0] = "99-999"
	if got, _ := catalogue.Lookup(def.ID); !reflect.DeepEqual(got, validDefinition()) {
		t.Errorf("catalogue was mutated: %+v", got)
	}
	if _, ok := catalogue.Lookup("absent"); ok {
		t.Error("found an absent rule")
	}
}

func TestNewCatalogueRejects(t *testing.T) {
	tests := map[string]func(*Definition){
		"upper-case id":    func(d *Definition) { d.ID = "Sample" },
		"no title":         func(d *Definition) { d.Title = " " },
		"no description":   func(d *Definition) { d.Description = "" },
		"no remediation":   func(d *Definition) { d.Remediation = "" },
		"unknown category": func(d *Definition) { d.Category = "other" },
		"unknown severity": func(d *Definition) { d.Severity = "info" },
		"no standard":      func(d *Definition) { d.Standard = "" },
		"no clause":        func(d *Definition) { d.Clause = "" },
		"blank condition":  func(d *Definition) { d.Conditions = []string{""} },
	}
	for name, mutate := range tests {
		def := validDefinition()
		mutate(&def)
		if _, err := NewCatalogue([]Definition{def}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := NewCatalogue([]Definition{validDefinition(), validDefinition()}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate id: got %v", err)
	}
}

func TestDefinitionJSON(t *testing.T) {
	got, err := json.Marshal(validDefinition())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"sample-rule","title":"Sample","description":"A sample.","category":"conformance",` +
		`"standard":"ISO 14289-1:2014","clause":"7.1","conditions":["01-005"],"severity":"error","remediation":"Fix it."}`
	if string(got) != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func validDefinition() Definition {
	return conformance(Definition{
		ID: "sample-rule", Title: "Sample", Description: "A sample.",
		Clause: "7.1", Conditions: []string{"01-005"}, Remediation: "Fix it.",
	})
}

// A file made for another part must not be relabelled to get past this rule.
func TestIdentificationAdviceDoesNotRelabel(t *testing.T) {
	c, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range c.Definitions() {
		if d.ID != "pdf-ua-version-identifier-present" {
			continue
		}
		if d.Title != "Identified as PDF/UA-1" {
			t.Errorf("title %q", d.Title)
		}
		for _, want := range []string{"checks PDF/UA-1 only", "needs a checker for that part", "only when the document follows PDF/UA-1"} {
			if !strings.Contains(d.Remediation, want) {
				t.Errorf("no %q in %q", want, d.Remediation)
			}
		}
		return
	}
	t.Fatal("no such rule")
}
