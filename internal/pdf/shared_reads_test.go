package pdf

import (
	"context"
	"math"
	"reflect"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// forgetReads makes the document keep nothing of what it has read.
func forgetReads(d *Document) {
	d.syntaxCache, d.objectStreamPrologCache, d.decoded, d.content = nil, nil, nil, nil
}

func sharedReadDocuments(t *testing.T) map[string][]byte {
	t.Helper()
	compressed, err := pdftest.ObjectStreamTitle(true, "(Title)")
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{
		"text":           pdftest.Serialize(chargeObjects(sharedReadContent)),
		"form":           pdftest.Form(false),
		"cmap":           pdftest.KoreanText("Identity-H"),
		"object streams": compressed,
	}
}

// What another reader has read must not change how far a limit lets a read go, nor what
// is left of the steps.
func TestSharedReadsCostTheSame(t *testing.T) {
	type outcome struct {
		facts *ContentFacts
		left  int
	}
	reads := map[string]func(*Document, context.Context, int) (outcome, error){
		"page content": func(d *Document, ctx context.Context, limit int) (outcome, error) {
			steps := ContentSteps{Left: limit}
			facts, err := d.PageContent(ctx, d.Pages, &steps)
			return outcome{facts, steps.Left}, err
		},
		"page fonts": func(d *Document, ctx context.Context, limit int) (outcome, error) {
			steps := ContentSteps{Left: limit}
			facts, err := d.PageFonts(ctx, d.Pages, nil, &steps, nil)
			return outcome{facts, steps.Left}, err
		},
		"nodes": func(d *Document, ctx context.Context, limit int) (outcome, error) {
			limits := ContentLimits{Depth: d.reader.limits.Depth, Events: d.reader.limits.Nodes, Work: min(limit, d.reader.limits.Nodes), Bytes: d.reader.limits.Bytes}
			facts, err := d.ContentSyntaxWithLimits(ctx, &StructureFacts{}, limits)
			return outcome{facts: facts}, err
		},
		"graph nodes": func(d *Document, ctx context.Context, limit int) (outcome, error) {
			facts, err := d.StructureSyntaxWithLimits(ctx, GraphLimits{Depth: d.reader.limits.Depth, Nodes: 1000, Work: min(limit, d.reader.limits.Nodes)})
			return outcome{facts: &ContentFacts{Complete: facts != nil && facts.Complete}, left: len(facts.Nodes) + 1000*len(facts.Diagnostics)}, err
		},
	}
	for document, data := range sharedReadDocuments(t) {
		for name, read := range reads {
			t.Run(document+"/"+name, func(t *testing.T) {
				alone, err := Read(t.Context(), data)
				if err != nil {
					t.Fatal(err)
				}
				after, err := Read(t.Context(), data)
				if err != nil {
					t.Fatal(err)
				}
				const all = 1 << 20
				for limit, step := 1, 1; limit < all; limit, step = limit+step, 1+limit/60 {
					forgetReads(alone)
					want, wantErr := read(alone, t.Context(), limit)
					// Every other time there is the content of a whole read to continue from.
					if after.content = nil; step%2 == 0 {
						if _, err := after.PageContent(t.Context(), after.Pages, &ContentSteps{Left: all}); err != nil || after.content == nil {
							t.Fatal("the content was not kept", err)
						}
					}
					got, gotErr := read(after, t.Context(), limit)
					if errorString(gotErr) != errorString(wantErr) || got.left != want.left || !reflect.DeepEqual(got.facts, want.facts) {
						t.Fatalf("with a limit of %d: %d left and %v after another reader, %d and %v alone", limit, got.left, gotErr, want.left, wantErr)
					}
				}
				if after.syntaxCache.graphSpent == 0 && len(after.syntaxCache.values) == 0 {
					t.Fatal("no object was kept")
				}
			})
		}
	}
}

func TestReadersOfTheSamePagesPayAlone(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(chargeObjects(sharedReadContent)))
	if err != nil {
		t.Fatal(err)
	}
	enough := ContentSteps{Left: 1 << 20}
	if _, err := doc.PageContent(t.Context(), doc.Pages, &enough); err != nil {
		t.Fatal(err)
	}
	cost := 1<<20 - enough.Left
	rich, exact, poor := ContentSteps{Left: 5 * cost}, ContentSteps{Left: cost}, ContentSteps{Left: cost - 1}
	contents, err := doc.PageContentFor(t.Context(), doc.Pages, &rich, &exact, &poor)
	if err != nil {
		t.Fatal(err)
	}
	if rich.Left != 4*cost || exact.Left != 0 || poor.Left != 0 {
		t.Fatalf("%d, %d and %d steps are left of a read that costs %d", rich.Left, exact.Left, poor.Left, cost)
	}
	if contents[1] != contents[0] || contents[1].Stopped || !contents[2].Stopped {
		t.Fatal("a reader got a result that it could not pay for, or read what was shared")
	}
}

func TestKeptStreamsHaveALimit(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Serialize(chargeObjects(sharedReadContent)))
	if err != nil {
		t.Fatal(err)
	}
	doc.decoded.bytes = maxKeptStreams
	if _, err := doc.PageContent(t.Context(), doc.Pages, &ContentSteps{Left: math.MaxInt}); err != nil {
		t.Fatal(err)
	}
	if len(doc.decoded.values) != 0 || doc.decoded.bytes != maxKeptStreams {
		t.Fatal("a stream was kept beyond the limit")
	}
}
