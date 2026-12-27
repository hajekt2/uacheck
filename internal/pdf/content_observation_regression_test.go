package pdf

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func observationEntry(t *testing.T, v *GraphValue, name string) *GraphValue {
	t.Helper()
	if v != nil {
		for i := range v.Entries {
			if string(v.Entries[i].Name) == name {
				return &v.Entries[i].Value
			}
		}
	}
	t.Fatalf("missing observed entry %q", name)
	return nil
}

func observationDiagnostic(f *ContentObservation, code string) bool {
	for _, d := range f.Diagnostics {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestContentObservationHexBytes(t *testing.T) {
	for _, tt := range []struct {
		raw, equivalent string
		want            []byte
	}{
		{"<F>", "<f0>", []byte{0xf0}},
		{"<00 ff>", "(\\000\\377)", []byte{0, 255}},
		{"<\x00\t0\n0\fF\rf >", "<00FF>", []byte{0, 255}},
		{"<a B c>", "<ABC0>", []byte{0xab, 0xc0}},
		{"< >", "()", []byte{}},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			o := contentObjects("q Q")
			o[0] = strings.Replace(o[0], "/Type /Catalog", "/Type /Catalog /Hidden "+tt.raw, 1)
			d := observationRead(t, o, "/ID ["+tt.raw+" "+tt.equivalent+"]")
			f := d.ContentObservation
			v := observationEntry(t, f.Objects[0].Slot.Value, "Hidden")
			if !f.Complete || !f.Objects[0].Complete || v.Kind != "string" || !bytes.Equal(v.Bytes, tt.want) {
				t.Fatalf("hex bytes lost: value=%+v diagnostics=%+v", v, f.Diagnostics)
			}
			tr := f.Trailers[0]
			if tr.Equal == nil || !*tr.Equal || tr.ID.Value == nil || len(tr.ID.Value.Array) != 2 {
				t.Fatalf("ID equality lost: %+v", tr)
			}
			for _, id := range tr.ID.Value.Array {
				if id.Kind != "string" || !bytes.Equal(id.Bytes, tt.want) {
					t.Fatalf("ID bytes lost: %+v", id)
				}
			}
		})
	}
}

func TestContentObservationMalformedDescendant(t *testing.T) {
	for _, location := range []string{"catalog", "trailer", "unreachable"} {
		t.Run(location, func(t *testing.T) {
			o := contentObjects("q Q")
			const hidden = "/Hidden << /Nested [word] >>"
			trailer, index := "", 0
			switch location {
			case "catalog":
				o[0] = strings.Replace(o[0], "/Type /Catalog", "/Type /Catalog "+hidden, 1)
			case "trailer":
				trailer = hidden
			case "unreachable":
				index = len(o)
				o = append(o, "<< "+hidden+" >>")
			}
			f := observationRead(t, o, trailer).ContentObservation
			if f.Complete || f.SourcesComplete || !observationDiagnostic(f, "source_syntax_invalid") {
				t.Fatalf("malformed descendant certified: %+v", f)
			}
			v := f.Trailers[0].Slot.Value
			if location != "trailer" {
				if f.Objects[index].Complete {
					t.Fatal("malformed enclosing object complete")
				}
				v = f.Objects[index].Slot.Value
			}
			leaf := observationEntry(t, observationEntry(t, v, "Hidden"), "Nested")
			if leaf.Kind != "array" || len(leaf.Array) != 1 || leaf.Array[0].Kind != "invalid" {
				t.Fatalf("malformed state not retained: %+v", leaf)
			}
		})
	}
}

func TestContentObservationSourceBounds(t *testing.T) {
	d := observationRead(t, contentObjects("q Q"), "")
	if !d.ContentObservation.Complete {
		t.Fatal("valid baseline incomplete", d.ContentObservation.Diagnostics)
	}
	// Sweep fixed budgets, so that the work runs out at every point of the read.
	// Expected classifications come from the valid fixture, never its parser.
	for work := 1; work <= 650; work++ {
		f, err := d.ContentSources(t.Context(), d.Content, GraphLimits{Depth: 64, Nodes: 10000, Work: work})
		if err != nil {
			t.Fatal(err)
		}
		if observationDiagnostic(f, "source_syntax_invalid") {
			t.Fatalf("valid source called malformed at work=%d: %+v", work, f.Diagnostics)
		}
		if !f.SourcesComplete && (!observationDiagnostic(f, "content_source_resource_stop") || f.Complete) {
			t.Fatalf("missing resource stop at work=%d: %+v", work, f)
		}
	}
	for _, tt := range []struct {
		name   string
		limits GraphLimits
		bytes  int64
	}{
		{"work", GraphLimits{Depth: 64, Nodes: 10000, Work: 42}, d.reader.limits.Bytes},
		{"depth", GraphLimits{Depth: 1, Nodes: 10000, Work: 100000}, d.reader.limits.Bytes},
		{"nodes", GraphLimits{Depth: 64, Nodes: 1, Work: 100000}, d.reader.limits.Bytes},
		{"bytes", GraphLimits{Depth: 64, Nodes: 10000, Work: 100000}, 16},
	} {
		t.Run(tt.name, func(t *testing.T) {
			copyDoc, reader := *d, *d.reader
			copyDoc.reader = &reader
			reader.limits.Bytes = tt.bytes
			f, err := copyDoc.ContentSources(t.Context(), d.Content, tt.limits)
			if err != nil {
				t.Fatal(err)
			}
			if f.Complete || f.SourcesComplete || !observationDiagnostic(f, "content_source_resource_stop") || observationDiagnostic(f, "source_syntax_invalid") {
				t.Fatalf("limit misclassified: %+v", f)
			}
		})
	}
}

func TestContentObservationTrailerByteStop(t *testing.T) {
	d := observationRead(t, contentObjects("q Q"), "/Hidden ("+strings.Repeat("x", 1024)+")")
	// Only the trailer exceeds this physical scan bound. Object reads must
	// not hide the earlier stop by finishing with a fresh small byte extent.
	d.reader.limits.Bytes = 256
	f, err := d.ContentSources(t.Context(), d.Content, GraphLimits{Depth: 64, Nodes: 10000, Work: 100000})
	if err != nil {
		t.Fatal(err)
	}
	if f.Complete || f.SourcesComplete || !observationDiagnostic(f, "content_source_resource_stop") || observationDiagnostic(f, "source_syntax_invalid") {
		t.Fatalf("trailer resource error lost: %+v", f.Diagnostics)
	}
}

func TestSyntaxDictionaryKeyLimitErrors(t *testing.T) {
	for _, tt := range []struct {
		name         string
		depth, nodes int
		bytes        int64
	}{
		{"work", 64, 2, 1024},
		{"depth", 0, 1000, 1024},
		{"bytes", 64, 1000, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := walker{ctx: t.Context()}
			w.limits.Depth, w.limits.Nodes, w.limits.Bytes = tt.depth, tt.nodes, tt.bytes
			_, err := syntaxValue(&w, objectRawNode{kind: 'd', data: []byte("<< /Name 1 >>")}, 0)
			var malformed objectRawSyntaxError
			if err == nil || errors.As(err, &malformed) || !strings.Contains(err.Error(), "limit exceeded") {
				t.Fatalf("%s limit replaced by syntax error: %v", tt.name, err)
			}
		})
	}
}
