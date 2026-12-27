package engine

import (
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestNoReferenceXObjectsEngineIntegration(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	defs := catalogue.Definitions()

	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Good 5 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Bad 6 0 R >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 20 20] /Ref 7 0 R", ""),
		"<< /F (external.pdf) /Page 0 >>",
	})
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != len(defs) {
		t.Fatalf("got %d results, want %d", len(results), len(defs))
	}
	var got *rule.Result
	for i := range results {
		if results[i].RuleID != defs[i].ID {
			t.Fatalf("catalogue order mismatch at %d: got %s want %s", i, results[i].RuleID, defs[i].ID)
		}
		if results[i].RuleID == "no-reference-xobjects" {
			got = &results[i]
		}
	}
	if got == nil {
		t.Fatal("no-reference-xobjects missing from engine results")
	}
	if got.Outcome != rule.OutcomeFail || got.Counts != (rule.Counts{Passed: 1, Failed: 1}) {
		t.Fatalf("result = %+v, want fail Passed:1 Failed:1", got)
	}
	if len(got.Findings) != 1 || got.Findings[0].Code != "reference-xobject-present" ||
		got.Findings[0].Location.Page != 2 || got.Findings[0].Location.Object != "6 0 R" {
		t.Fatalf("findings = %+v, want page 2 object 6 0 R", got.Findings)
	}
}
