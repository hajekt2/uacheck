package pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestPhysicalStreamEntryFailures(t *testing.T) {
	doc := assertPhysicalProof(t, pdftest.Catalog(pdftest.CatalogXMP))
	for _, tc := range []struct {
		name, want string
		dict       types.Dict
		data       []byte
	}{
		{"widths missing", "xref_widths_invalid", types.Dict{}, nil},
		{"wide field", "xref_widths_invalid", types.Dict{"W": types.Array{types.Integer(9), types.Integer(0), types.Integer(0)}}, nil},
		{"zero row", "xref_widths_invalid", types.Dict{"W": types.Array{types.Integer(0), types.Integer(0), types.Integer(0)}}, nil},
		{"index odd", "xref_index_invalid", types.Dict{"W": types.Array{types.Integer(1), types.Integer(1), types.Integer(1)}, "Index": types.Array{types.Integer(0)}}, nil},
		{"index outside size", "xref_index_invalid", types.Dict{"W": types.Array{types.Integer(1), types.Integer(1), types.Integer(1)}, "Index": types.Array{types.Integer(1), types.Integer(1)}}, nil},
		{"truncated", "xref_stream_truncated", types.Dict{"W": types.Array{types.Integer(1), types.Integer(1), types.Integer(1)}}, []byte{0}},
		{"unknown type", "xref_stream_field_invalid", types.Dict{"W": types.Array{types.Integer(1), types.Integer(1), types.Integer(1)}}, []byte{3, 0, 0}},
		{"extra bytes", "xref_stream_extra_data", types.Dict{"W": types.Array{types.Integer(1), types.Integer(1), types.Integer(1)}}, []byte{0, 0, 0, 0}},
		{"duplicate index", "xref_duplicate_entry", types.Dict{"W": types.Array{types.Integer(1), types.Integer(1), types.Integer(1)}, "Index": types.Array{types.Integer(0), types.Integer(1), types.Integer(0), types.Integer(1)}}, []byte{0, 0, 0, 0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := *doc.reader
			w.ctx = t.Context()
			w.nodes = 0
			tc.dict["Size"] = types.Integer(1)
			s := &physicalXRef{trailer: tc.dict, entries: map[int]physicalEntry{}}
			err := w.parsePhysicalStreamEntries(s, tc.data)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error %v, want %s", err, tc.want)
			}
		})
	}
	// A zero-width type field defaults to 1; eight-byte fields cannot wrap.
	w := *doc.reader
	w.ctx = t.Context()
	w.nodes = 0
	s := &physicalXRef{trailer: types.Dict{"Size": types.Integer(1), "W": types.Array{types.Integer(0), types.Integer(8), types.Integer(0)}}, entries: map[int]physicalEntry{}}
	data := make([]byte, 8)
	binary.BigEndian.PutUint64(data, 100)
	if err := w.parsePhysicalStreamEntries(s, data); err != nil || s.entries[0].kind != 1 || s.entries[0].field != 100 {
		t.Fatal("default type failed")
	}
	data = bytes.Repeat([]byte{255}, 8)
	s.entries = map[int]physicalEntry{}
	if err := w.parsePhysicalStreamEntries(s, data); err == nil {
		t.Fatal("overflowed offset accepted")
	}
}

func TestPhysicalObjectStreamMembershipCannotUseParserCache(t *testing.T) {
	data, err := pdftest.ObjectStream(false)
	if err != nil {
		t.Fatal(err)
	}
	doc := assertPhysicalProof(t, data)
	w := *doc.reader
	w.ctx = t.Context()
	w.nodes = 0
	// Keep the selected parser cache intact and change the physical prolog.
	// The owned proof must reject the mismatched membership independently.
	w.checkInput = bytes.Replace(data, []byte("1 0 5 "), []byte("9 0 5 "), 1)
	if bytes.Equal(w.checkInput, data) {
		t.Fatal("fixture prolog not changed")
	}
	f := EffectiveFacts{}
	w.observeReaderProofs(&f)
	if f.RevisionChainPhysicallyVerified || f.RevisionChainReason != "xref_object_stream_membership_mismatch" {
		t.Fatalf("reason %s", f.RevisionChainReason)
	}
}

func TestPhysicalStreamBoundaries(t *testing.T) {
	doc := assertPhysicalProof(t, pdftest.Catalog(pdftest.CatalogXMP))
	for _, tc := range []struct {
		name, raw, want string
		length          types.Object
	}{
		{"correct", "stream\nabc\nendstream\nendobj", "", types.Integer(3)},
		{"CRLF", "stream\r\nabc\r\nendstream\r\nendobj", "", types.Integer(3)},
		{"wrong marker", "streams\nabc\nendstream\nendobj", "stream_keyword_invalid", types.Integer(3)},
		{"missing eol", "stream abc\nendstream\nendobj", "stream_eol_invalid", types.Integer(3)},
		{"negative length", "stream\nabc\nendstream\nendobj", "stream_length_invalid", types.Integer(-1)},
		{"wrong length", "stream\nabc\nendstream\nendobj", "stream_extent_invalid", types.Integer(0)},
		{"bad tail", "stream\nabc\nendstream\nobj", "stream_endobj_invalid", types.Integer(3)},
		{"indirect length", "stream\nabc\nendstream\nendobj", "stream_length_reference_unverified", *types.NewIndirectRef(1, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := *doc.reader
			w.ctx = t.Context()
			w.nodes = 0
			l := objectRawLexer{w: &w, data: []byte(tc.raw)}
			_, _, err := w.physicalStream(&l, types.Dict{"Length": tc.length})
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("%v, want %s", err, tc.want)
			}
		})
	}
}

func FuzzPhysicalSections(f *testing.F) {
	f.Add([]byte("xref\n0 1\n0000000000 65535 f \ntrailer << /Size 1 >>"))
	f.Add([]byte("1 0 obj << /Type /XRef /Size 1 /W [1 1 1] /Length 3 >>\nstream\n\x00\x00\x00\nendstream\nendobj"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		w := &walker{ctx: ctx, limits: DefaultLimits(), checkInput: data, cpu: &model.Context{XRefTable: &model.XRefTable{}}}
		w.limits.Nodes = 1000
		w.limits.Bytes = 64 << 10
		_, _ = w.physicalSection(0)
	})
}

func TestHistoricalIndirectLengthsStayUnknownAfterReplacement(t *testing.T) {
	base := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R >>",
		"<< /Length 5 0 R >>\nstream\nq Q\n\nendstream", "4",
	})
	assertPhysicalProof(t, base)
	assertPhysicalProof(t, proofIncrement(t, base, "", ""))
	prev, _, _ := classicStartXRef(base)
	var out bytes.Buffer
	out.Write(base)
	objectOffset := out.Len()
	out.WriteString("5 0 obj\n4\nendobj\n")
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n5 1\n%010d 00000 n \ntrailer\n<< /Size 6 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", objectOffset, prev, xref)
	doc, err := Read(t.Context(), out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if doc.Facts.RevisionChainPhysicallyVerified || doc.Facts.RevisionChainReason != "historical_stream_length_unverified" {
		t.Fatalf("reason %s", doc.Facts.RevisionChainReason)
	}
}
