package pdf

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// chargeObjects is one linked page whose content is the single marked-content
// item carrying MCID 0 that the ParentTree and StructElem name, so an accepted
// observation is complete instead of inconclusive.
func chargeObjects(content string) []string {
	o := contentObjects(content)
	o[6] = "<< /Nums [0 [6 0 R]] >>"
	return o
}

// Lexing spends the content work budget by the bytes it reads, not by the number
// of tokens. A stream of 40,000 balanced operators therefore fits a budget that
// token counting would exhaust after 40,000 units, and the observation completes
// with every text span kept.
func TestContentWorkFollowsBytesNotTokenCount(t *testing.T) {
	content := "/P << /MCID 0 >> BDC " + strings.Repeat("q Q ", 20000) + "BT (a) Tj ET EMC"
	d, err := Read(t.Context(), pdftest.Serialize(chargeObjects(content)))
	if err != nil {
		t.Fatal(err)
	}
	structure, err := d.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f, err := d.ContentSyntaxWithLimits(t.Context(), structure, ContentLimits{Depth: 64, Events: 10000, Work: 400, Bytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if !f.Complete || !f.Parsed {
		t.Fatalf("token-dense stream did not complete inside the byte-shaped budget: %+v", f.Diagnostics)
	}
	if len(f.Contexts) != 1 || len(f.Contexts[0].Text) != 1 {
		t.Fatalf("text spans lost: %+v", f.Contexts)
	}
}

// ISO 32000-1, Table 106 gives the text rendering modes 0 to 7. An operand outside that
// range does not make the content unreadable, and the text after it is kept.
func TestContentKeepsTextAfterAnyRenderingMode(t *testing.T) {
	for _, mode := range []string{"8", "-1", "3"} {
		f := readContent(t, chargeObjects("/P << /MCID 0 >> BDC BT "+mode+" Tr (a) Tj ET EMC"))
		if !f.Complete || len(f.Contexts) != 1 || len(f.Contexts[0].Text) != 1 {
			t.Fatalf("Tr operand %s: content incomplete: %+v", mode, f.Diagnostics)
		}
	}
}

// The trace path charges an event per operator, so it keeps its own event
// ceiling. A caller that does not read the trace keeps the loading-budget event
// ceiling instead, so dropping the trace cannot lose events.
func TestContentWithoutTraceKeepsTheLoadingEventCeiling(t *testing.T) {
	content := "/P << /MCID 0 >> BDC BT " + strings.Repeat("(a) Tj ", 10001) + "ET EMC"
	d, err := Read(t.Context(), pdftest.Serialize(chargeObjects(content)))
	if err != nil {
		t.Fatal(err)
	}
	structure, err := d.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	traced, err := d.ContentSyntaxWithLimits(t.Context(), structure, ContentLimits{Depth: 64, Events: 10000, Work: 1000, Bytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if traced.Complete {
		t.Fatalf("the 10,000 event ceiling kept every one of 10,001 shows: %+v", traced.Diagnostics)
	}
	plain, err := d.ContentSyntaxWithoutTrace(t.Context(), structure)
	if err != nil {
		t.Fatal(err)
	}
	if !plain.Complete || !plain.Parsed || plain.Contexts[0].Operators != nil {
		t.Fatalf("the untraced observation did not complete: %+v", plain.Diagnostics)
	}
	if len(plain.Contexts[0].Text) != 10001 {
		t.Fatalf("text spans = %d, want 10001", len(plain.Contexts[0].Text))
	}
}

// The default observation is shared across consumers of this unchanged input, so
// several checks observe one document once. A fresh limited observation still
// performs its own walk, cancellation still reaches a cache hit, and the
// NoRepair certificate releases the retained observation.
func TestDefaultContentObservationCache(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(chargeObjects("/P << /MCID 0 >> BDC BT (a) Tj ET EMC")))
	if err != nil {
		t.Fatal(err)
	}
	first, err := doc.ContentSyntax(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := doc.ContentSyntax(t.Context(), nil)
	if err != nil || first != second {
		t.Fatal("default content observation was repeated", err)
	}
	fresh, err := doc.ContentSyntaxWithLimits(t.Context(), nil, ContentLimits{Depth: 64, Events: 10000, Work: doc.reader.limits.Nodes, Bytes: 1 << 20})
	if err != nil || fresh == first || !reflect.DeepEqual(fresh, first) {
		t.Fatal("fresh observation changed facts", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.ContentSyntax(ctx, nil); err != context.Canceled {
		t.Fatal("cached observation ignored cancellation", err)
	}
	if err := doc.VerifyNoRepair(t.Context()); err != nil {
		t.Fatal(err)
	}
	certified, err := doc.ContentSyntax(t.Context(), nil)
	if err != nil || certified == first || !reflect.DeepEqual(certified, first) {
		t.Fatal("certificate retained a stale observation", err)
	}
}

// A stream of about 1 MiB spends about 1,024 work units by bytes: a budget of 400
// stops it and one of 4,000 does not, so the remaining byte charge still bounds a
// stream the operator count says nothing about.
func TestContentWorkBudgetStopsAnOversizeStream(t *testing.T) {
	content := "/P << /MCID 0 >> BDC " + strings.Repeat("q Q ", 262144) + "BT (a) Tj ET EMC"
	d, err := Read(t.Context(), pdftest.Serialize(chargeObjects(content)))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := d.StructureSyntax(t.Context())
	for _, c := range []struct {
		work     int
		complete bool
	}{{400, false}, {4000, true}} {
		f, err := d.ContentSyntaxWithLimits(t.Context(), s, ContentLimits{Depth: 64, Events: 10000, Work: c.work, Bytes: 4 << 20})
		if err != nil {
			t.Fatal(err)
		}
		codes := []string{}
		for _, x := range f.Diagnostics {
			codes = append(codes, x.Code)
		}
		if f.Complete != c.complete {
			t.Fatalf("work %d: complete=%v codes=%v", c.work, f.Complete, codes)
		}
	}
}

// An event spends no graph node: 10,001 shows read about 70 KiB of content, so a
// work budget of 1,000 keeps them all.
func TestContentEventSpendsNoWork(t *testing.T) {
	content := "/P << /MCID 0 >> BDC BT " + strings.Repeat("(a) Tj ", 10001) + "ET EMC"
	d, err := Read(t.Context(), pdftest.Serialize(chargeObjects(content)))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := d.StructureSyntax(t.Context())
	f, err := d.contentSyntax(t.Context(), s, ContentLimits{Depth: 64, Events: 100000, Work: 1000, Bytes: 1 << 20}, contentTraceOff, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Complete || len(f.Contexts[0].Text) != 10001 {
		t.Fatalf("complete=%v spans=%d", f.Complete, len(f.Contexts[0].Text))
	}
}
