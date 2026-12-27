package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func TestReadSyntaxAndPhysicalSources(t *testing.T) {
	input := pdftest.Form(false)
	doc, err := Read(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if doc.CatalogRef == nil || *doc.CatalogRef != (Ref{Object: 1}) || len(doc.Pages) != 2 || len(doc.Objects) == 0 || doc.Provenance.RevisionLineageKnown {
		t.Fatalf("missing or overstated source facts: %+v", doc)
	}
	for i := 1; i < len(doc.Objects); i++ {
		if doc.Objects[i-1].Object >= doc.Objects[i].Object {
			t.Fatal("xref entries not ordered")
		}
	}
	data, known, err := doc.ObjectBytes(t.Context(), Ref{Object: 1})
	if err != nil || !known || !bytes.Contains(data, []byte("/Type /Catalog")) {
		t.Fatalf("selected source missing: known=%t err=%v data=%q", known, err, data)
	}
	// Both source input and returned byte slices are isolated from callers.
	for i := range input {
		input[i] = 0
	}
	data[0] = '!'
	again, known, err := doc.ObjectBytes(t.Context(), Ref{Object: 1})
	if err != nil || !known || len(again) == 0 || again[0] != '<' {
		t.Fatal("mutable source alias retained", err)
	}
	for _, ref := range []Ref{{Object: 1, Generation: 1}, {Object: 99999}, {Object: 0, Generation: 65535}} {
		if data, known, err := doc.ObjectBytes(t.Context(), ref); err != nil || known || data != nil {
			t.Fatalf("unselected/free generation trusted: %+v %t %v", ref, known, err)
		}
	}
	stream, known, err := doc.ObjectBytes(t.Context(), Ref{Object: 8})
	if err != nil || !known || bytes.Contains(stream, []byte("stream")) {
		t.Fatal("raw object reader exposed stream payload", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := doc.ObjectBytes(ctx, Ref{Object: 1}); !errors.Is(err, context.Canceled) {
		t.Fatal("source read ignored cancellation", err)
	}
	p := objectRawProof{w: doc.reader}
	w := *doc.reader
	w.ctx = t.Context()
	p.w = &w
	if known, err := p.physicalIdentity(Ref{Object: 1}); err != nil || !known {
		t.Fatal("physical header proof lost", err)
	}
}

func TestCompressedObjectSources(t *testing.T) {
	for _, flate := range []bool{false, true} {
		data, err := pdftest.ObjectStream(flate)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := Read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		body, known, err := doc.ObjectBytes(t.Context(), Ref{Object: 7})
		if err != nil || !known || string(body) != "(source bytes)" {
			t.Fatalf("compressed physical source lost: flate=%t known=%t bytes=%q err=%v", flate, known, body, err)
		}
		w := *doc.reader
		w.ctx = t.Context()
		p := objectRawProof{w: &w}
		if known, err := p.physicalIdentity(Ref{Object: 7}); err != nil || !known {
			t.Fatal("object-stream prolog identity lost", err)
		}
	}
}

func TestSyntaxReplacementsHaveNoValidationPolicy(t *testing.T) {
	objects := pdftest.FormObjects(false)
	objects[0] = strings.Replace(objects[0], "/Lang (en-US)", "/Lang <zz>", 1)
	data := pdftest.Serialize(objects)
	for _, read := range []func(context.Context, []byte) (*Document, error){Read, ReadStructure} {
		doc, err := read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range doc.Provenance.Replacements {
			if r.Object == 1 && r.Kind == "hex" {
				found = true
			}
		}
		if !found {
			t.Fatal("fork replacement provenance lost")
		}
	}
}

func TestSelectedRevisionAndConsultedTrailer(t *testing.T) {
	base := pdftest.Form(false)
	start := bytes.LastIndex(base, []byte("startxref\n")) + len("startxref\n")
	end := bytes.IndexByte(base[start:], '\n')
	previous, err := strconv.Atoi(string(base[start : start+end]))
	if err != nil {
		t.Fatal(err)
	}
	var updated bytes.Buffer
	updated.Write(base)
	offset := updated.Len()
	updated.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R /Test (selected revision) >>\nendobj\n")
	xref := updated.Len()
	fmt.Fprintf(&updated, "xref\n1 1\n%010d 00000 n \ntrailer\n<< /Size 14 /Root 1 0 R /Info <zz> /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", offset, previous, xref)
	doc, err := Read(t.Context(), updated.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	body, known, err := doc.ObjectBytes(t.Context(), Ref{Object: 1})
	if err != nil || !known || !bytes.Contains(body, []byte("selected revision")) {
		t.Fatal("raw source did not follow the selected revision", err)
	}
	found := false
	for _, r := range doc.Provenance.Replacements {
		if r.Trailer && r.Kind == "hex" && len(r.Path) > 0 && r.Path[0] == "Info" {
			found = true
		}
	}
	if !found || doc.Provenance.RevisionLineageKnown {
		t.Fatal("consulted trailer provenance lost or lineage overstated")
	}
}

func TestReadLimitsAndCancellation(t *testing.T) {
	data := pdftest.Form(false)
	for _, mutate := range []func(*Limits){
		func(l *Limits) { l.Bytes = int64(len(data) - 1) },
		func(l *Limits) { l.Pages = 1 },
		func(l *Limits) { l.Nodes = 1 },
		func(l *Limits) { l.Depth = 0 },
	} {
		limits := DefaultLimits()
		mutate(&limits)
		if doc, err := ReadWithLimits(t.Context(), data, limits); err == nil || doc != nil {
			t.Fatal("limit failure returned a partial snapshot")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if doc, err := Read(ctx, data); !errors.Is(err, context.Canceled) || doc != nil {
		t.Fatal("cancelled read returned a document", err)
	}
}
