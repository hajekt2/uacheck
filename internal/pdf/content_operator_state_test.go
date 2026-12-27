package pdf

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// operatorStateObjects is one page of marked text whose TJ arrays carry 25
// numbers each. Converting one operand charges the walk one node per value, so
// n arrays spend about 26*n of the 100,000 node ceiling, while the untraced walk
// and a names-only trace spend one unit per KiB read and one event per operator.
func operatorStateObjects(arrays int) []string {
	tj := "[" + strings.Repeat("1 ", 25) + "(a)] TJ "
	return chargeObjects("/P << /MCID 0 >> BDC BT " + strings.Repeat(tj, arrays) + "ET EMC")
}

func readOperatorState(t *testing.T, objects []string) *Document {
	t.Helper()
	d, err := ReadStructure(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestContentOperatorStateKeepsOperatorOrderInsideTheWalkBudget proves the
// names-only trace reaches operators whose converted operands do not fit the same
// node ceiling: the full trace stops short on this page, the names-only trace
// reads every operator name in order and keeps no operand.
func TestContentOperatorStateKeepsOperatorOrderInsideTheWalkBudget(t *testing.T) {
	d := readOperatorState(t, operatorStateObjects(4000))
	s, err := d.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	full, err := d.ContentSyntaxWithTrace(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	if full.Complete || !contentDiagnostic(full, "content_limit") {
		t.Fatalf("the full trace fits the node ceiling, so the fixture proves nothing: %+v", full.Diagnostics)
	}
	named, err := d.ContentSyntaxOperatorState(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	if !named.Complete || !named.Parsed || len(named.Contexts) != 1 || named.Contexts[0].Operators == nil {
		t.Fatalf("names-only trace incomplete: %+v", named.Diagnostics)
	}
	trace := named.Contexts[0].Operators
	if !trace.Complete {
		t.Fatal("names-only trace is not complete")
	}
	// One BDC, BT, 4,000 TJ, ET and EMC: the names-only trace keeps every
	// operator in walk order and no converted operand.
	if got := len(trace.Operators); got != 4004 {
		t.Fatalf("operators = %d, want 4004", got)
	}
	if trace.Operators[0].Operator != "BDC" || trace.Operators[1].Operator != "BT" || trace.Operators[2].Operator != "TJ" || trace.Operators[4002].Operator != "ET" || trace.Operators[4003].Operator != "EMC" {
		t.Fatalf("operator order moved: %q %q %q %q %q", trace.Operators[0].Operator, trace.Operators[1].Operator, trace.Operators[2].Operator, trace.Operators[4002].Operator, trace.Operators[4003].Operator)
	}
	for i, operator := range trace.Operators {
		if len(operator.Operands) != 0 {
			t.Fatalf("operator %d keeps %d conversions, want none", i, len(operator.Operands))
		}
	}
}

// TestContentOperatorStateStillStopsAtTheEventCeiling proves the names-only trace
// keeps the walk's own event ceiling instead of an unbounded record: 1,001 shows
// against a 1,000 event ceiling stop the observation, and the same page completes
// once the ceiling covers every show.
func TestContentOperatorStateStillStopsAtTheEventCeiling(t *testing.T) {
	tj := "[" + strings.Repeat("1 ", 25) + "(a)] TJ "
	objects := chargeObjects("/P << /MCID 0 >> BDC BT " + strings.Repeat(tj, 1001) + "ET EMC")
	read := func(nodes int) *ContentFacts {
		t.Helper()
		d, err := ReadWithLimits(t.Context(), pdftest.Serialize(objects), Limits{Timeout: 30000000000, Bytes: 64 << 20, Pages: 1000, Nodes: nodes, Depth: 64})
		if err != nil {
			t.Fatal(err)
		}
		s, err := d.StructureSyntax(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		f, err := d.ContentSyntaxOperatorState(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	stopped := read(1000)
	if stopped.Complete || !contentDiagnostic(stopped, "content_work_limit") {
		t.Fatalf("names-only trace passed the event ceiling: %+v", stopped.Diagnostics)
	}
	complete := read(100000)
	if !complete.Complete || len(complete.Contexts) != 1 || complete.Contexts[0].Operators == nil || len(complete.Contexts[0].Operators.Operators) != 1005 {
		t.Fatalf("names-only trace did not keep the 1,001 shows and five operators: complete=%v contexts=%d %+v", complete.Complete, len(complete.Contexts), complete.Diagnostics)
	}
}
