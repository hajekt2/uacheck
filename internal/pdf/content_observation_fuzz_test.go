package pdf

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func FuzzContentObservationHexBytes(f *testing.F) {
	f.Add([]byte{0xf0}, uint8(0), true)
	f.Add([]byte{0, 255}, uint8(5), false)
	f.Add([]byte{}, uint8(3), false)
	f.Fuzz(func(t *testing.T, original []byte, spacing uint8, odd bool) {
		if len(original) > 256 {
			return
		}
		want := bytes.Clone(original)
		digits := hex.EncodeToString(original)
		if odd && len(want) > 0 {
			digits = digits[:len(digits)-1]
			want[len(want)-1] &= 0xf0
		}
		const spaces = "\x00\t\n\f\r "
		var token strings.Builder
		token.WriteByte('<')
		for i := range len(digits) {
			token.WriteByte(spaces[(i+int(spacing))%len(spaces)])
			token.WriteByte(digits[i])
		}
		token.WriteByte('>')
		o := contentObjects("q Q")
		o[0] = strings.Replace(o[0], "/Type /Catalog", "/Type /Catalog /Hidden "+token.String(), 1)
		// The second ID uses an independently encoded expected byte sequence.
		d := observationRead(t, o, "/ID ["+token.String()+" <"+hex.EncodeToString(want)+">]")
		observed := d.ContentObservation
		value := observationEntry(t, observed.Objects[0].Slot.Value, "Hidden")
		if !observed.Complete || value.Kind != "string" || !bytes.Equal(value.Bytes, want) {
			t.Fatalf("complete byte inventory lost data: %+v, diagnostics=%+v", value, observed.Diagnostics)
		}
		trailer := observed.Trailers[0]
		if trailer.Equal == nil || !*trailer.Equal || trailer.ID.Value == nil || len(trailer.ID.Value.Array) != 2 {
			t.Fatal("complete ID byte pair lost", trailer)
		}
		for _, id := range trailer.ID.Value.Array {
			if id.Kind != "string" || !bytes.Equal(id.Bytes, want) {
				t.Fatal("complete trailer lost bytes", id)
			}
		}
	})
}

func FuzzContentObservationMalformedDescendant(f *testing.F) {
	for _, location := range []uint8{0, 1, 2} {
		f.Add(location, uint8(3), uint8(1))
	}
	f.Fuzz(func(t *testing.T, location, depth, shape uint8) {
		value := "word"
		for i := 0; i < int(depth%8); i++ {
			if (i+int(shape))%2 == 0 {
				value = "[" + value + "]"
			} else {
				value = "<< /X " + value + " >>"
			}
		}
		hidden := "/Hidden " + value
		o := contentObjects("q Q")
		trailer, index := "", 0
		switch location % 3 {
		case 0:
			o[0] = strings.Replace(o[0], "/Type /Catalog", "/Type /Catalog "+hidden, 1)
		case 1:
			trailer = hidden
		case 2:
			index = len(o)
			o = append(o, "<< "+hidden+" >>")
		}
		observed := observationRead(t, o, trailer).ContentObservation
		if observed.Complete || observed.SourcesComplete || !observationDiagnostic(observed, "source_syntax_invalid") {
			t.Fatal("malformed descendant left complete source", observed.Diagnostics)
		}
		v := observed.Trailers[0].Slot.Value
		if location%3 != 1 {
			if observed.Objects[index].Complete {
				t.Fatal("malformed enclosing object complete")
			}
			v = observed.Objects[index].Slot.Value
		}
		v = observationEntry(t, v, "Hidden")
		for i := int(depth%8) - 1; i >= 0; i-- {
			if (i+int(shape))%2 == 0 {
				if v.Kind != "array" || len(v.Array) != 1 {
					t.Fatal("malformed array lost", v)
				}
				v = &v.Array[0]
			} else {
				v = observationEntry(t, v, "X")
			}
		}
		if v.Kind != "invalid" {
			t.Fatal("malformed leaf lost", v)
		}
	})
}

func FuzzContentObservationSourceBounds(f *testing.F) {
	f.Add(uint16(42), uint8(64), uint8(32), uint16(2048))
	f.Add(uint16(10), uint8(1), uint8(1), uint16(16))
	f.Fuzz(func(t *testing.T, work uint16, depth, nodes uint8, byteLimit uint16) {
		d := observationRead(t, contentObjects("q Q"), "/Hidden << /Nested [null true (bytes) <F>] >>")
		d.reader.limits.Bytes = int64(byteLimit%2048) + 1
		limits := GraphLimits{Depth: int(depth%64) + 1, Nodes: int(nodes%32) + 1, Work: int(work%1000) + 1}
		observed, err := d.ContentSources(t.Context(), d.Content, limits)
		if err != nil {
			t.Fatal(err)
		}
		if observationDiagnostic(observed, "source_syntax_invalid") {
			t.Fatalf("valid bounded input called malformed at %+v, bytes=%d: %+v", limits, d.reader.limits.Bytes, observed.Diagnostics)
		}
		// These fixed bounds cannot contain even this small valid fixture.
		if (limits.Work == 1 || limits.Nodes == 1 || limits.Depth == 1 || d.reader.limits.Bytes == 1) && observed.SourcesComplete {
			t.Fatal("exhausted inventory reported complete", limits, d.reader.limits.Bytes)
		}
		if !observed.SourcesComplete && (!observationDiagnostic(observed, "content_source_resource_stop") || observed.Complete) {
			t.Fatal("exhaustion lost its partial/limit reason", observed.Diagnostics)
		}
	})
}
