package pdf

import (
	"context"
	"reflect"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestDefaultStructureSnapshotCache(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Form(false))
	if err != nil {
		t.Fatal(err)
	}
	first, err := doc.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second, err := doc.StructureSyntax(t.Context())
	if err != nil || first != second {
		t.Fatal("default observation was repeated", err)
	}
	limits := GraphLimits{Depth: doc.reader.limits.Depth, Nodes: 10000, Work: doc.reader.limits.Nodes}
	fresh, err := doc.StructureSyntaxWithLimits(t.Context(), limits)
	if err != nil || fresh == first || !reflect.DeepEqual(fresh, first) {
		t.Fatal("fresh observation changed facts", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.StructureSyntax(ctx); err != context.Canceled {
		t.Fatal("cached snapshot ignored cancellation", err)
	}
	if err := doc.VerifyNoRepair(t.Context()); err != nil || !doc.Facts.Recovery.NoRepairReadVerified {
		t.Fatal("certificate", err)
	}
	certified, err := doc.StructureSyntax(t.Context())
	if err != nil || certified == first || !reflect.DeepEqual(certified, first) {
		t.Fatal("certificate retained a stale graph", err)
	}

	// The default observation spends eight times the loading work budget, so the
	// cache holds a default-ceiling snapshot. A kid walk that needs more than the
	// loading budget but less than the default separates the two: the default
	// reaches the role map, a loading-budget observation stops at work_limit.
	wide, err := Read(t.Context(), pdftest.Serialize(pdftest.WorkCeilingStructureObjects(3500)))
	if err != nil {
		t.Fatal(err)
	}
	cached, err := wide.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !cached.Complete || cached.RoleMap.State != "present" {
		t.Fatalf("default snapshot did not reach the role map: complete=%v rolemap=%s", cached.Complete, cached.RoleMap.State)
	}
	if repeated, err := wide.StructureSyntax(t.Context()); err != nil || repeated != cached {
		t.Fatal("doubled-budget snapshot was not cached", err)
	}
	loading, err := wide.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: wide.reader.limits.Depth, Nodes: 10000, Work: wide.reader.limits.Nodes})
	if err != nil {
		t.Fatal(err)
	}
	hasDiagnostic(t, loading, "work_limit")
}
