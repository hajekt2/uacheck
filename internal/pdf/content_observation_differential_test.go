package pdf

import (
	"bytes"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

// Compare every authored object and nested value with the pinned parser. The
// raw reader additionally retains null keys that the parser can omit.
func TestContentObservationParserValues(t *testing.T) {
	objects := contentObjects("BT [(A) -10 <00ff>] TJ ET")
	objects[0] = "<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R /Lang (en) /MarkInfo << /Marked true /Suspects false >> /Hidden [0 0.0 /A#23B null () <00ff>] >>"
	objects = append(objects, "<< /Title (Title\\040with words) /Unvisited << /Null null /Binary (abc\\000bytes) /Boolean false /Array [9 0 R (abc)] >> >>")
	d, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 9))
	if err != nil {
		t.Fatal(err)
	}
	if err = d.ObserveContent(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := d.ContentObservation
	if !f.SourcesComplete || len(f.Objects) != len(objects) || f.InfoTitle.State != "present" {
		t.Fatal(f.Diagnostics, len(f.Objects))
	}
	for i := range objects {
		source := f.Objects[i]
		if source.Ref != (Ref{i + 1, 0}) || !source.Complete || source.Slot.Value == nil {
			t.Fatal(source)
		}
		other, err := d.reader.cpu.Dereference(*types.NewIndirectRef(i+1, 0))
		if err != nil {
			t.Fatal(err)
		}
		compareContentParserValue(t, *source.Slot.Value, other)
	}
}

func compareContentParserValue(t *testing.T, owned GraphValue, other types.Object) {
	t.Helper()
	switch v := other.(type) {
	case nil:
		if owned.Kind != "null" {
			t.Fatalf("expected null, got %s", owned.Kind)
		}
	case types.Boolean:
		if owned.Kind != "boolean" || owned.Boolean == nil || *owned.Boolean != bool(v) {
			t.Fatal("Boolean mismatch")
		}
	case types.Integer:
		if owned.Kind != "integer" || owned.Integer == nil || *owned.Integer != int64(v) {
			t.Fatal("integer mismatch")
		}
	case types.Float:
		if owned.Kind != "real" || owned.Real == nil || *owned.Real != float64(v) {
			t.Fatal("real mismatch")
		}
	case types.Name:
		if owned.Kind != "name" || string(owned.Name) != string(v) {
			t.Fatal("name mismatch")
		}
	case types.StringLiteral:
		decoded, err := types.Unescape(string(v))
		if err != nil || owned.Kind != "string" || !bytes.Equal(owned.Bytes, decoded) {
			t.Fatal("literal string mismatch", err)
		}
	case types.HexLiteral:
		decoded, err := v.Bytes()
		if err != nil || owned.Kind != "string" || !bytes.Equal(owned.Bytes, decoded) {
			t.Fatal("hex string mismatch", err)
		}
	case types.IndirectRef:
		if owned.Kind != "reference" || owned.Ref == nil || owned.Ref.Object != v.ObjectNumber.Value() || owned.Ref.Generation != v.GenerationNumber.Value() {
			t.Fatal("reference mismatch")
		}
	case types.Array:
		if owned.Kind != "array" || len(owned.Array) != len(v) {
			t.Fatal("array mismatch")
		}
		for i := range v {
			compareContentParserValue(t, owned.Array[i], v[i])
		}
	case types.StreamDict:
		if owned.Kind != "stream" {
			t.Fatal("stream kind mismatch")
		}
		compareContentParserDictionary(t, owned, v.Dict)
	case types.Dict:
		if owned.Kind != "dictionary" {
			t.Fatal("dictionary kind mismatch")
		}
		compareContentParserDictionary(t, owned, v)
	default:
		t.Fatalf("unsupported reference type %T", other)
	}
}

func compareContentParserDictionary(t *testing.T, owned GraphValue, other types.Dict) {
	t.Helper()
	entries := map[string]GraphValue{}
	for _, entry := range owned.Entries {
		entries[string(entry.Name)] = entry.Value
	}
	for key, want := range other {
		value, ok := entries[key]
		if !ok {
			t.Fatalf("parser key missing: %s", key)
		}
		compareContentParserValue(t, value, want)
	}
	for key, value := range entries {
		if _, ok := other[key]; !ok && value.Kind != "null" {
			t.Fatalf("unexpected raw key: %s", key)
		}
	}
}
