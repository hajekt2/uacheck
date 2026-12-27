package pdf

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func unicodeMapFile(t *testing.T, stream string) *Document {
	t.Helper()
	objects := fontObjects("", simpleFont())
	objects[6] = stream
	doc, err := Read(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// What a CMap has before something that is not understood stays, and a CMap is Complete only
// when nothing can follow. It is "part" when it is sound, but may map more codes.
func TestUnicodeMap(t *testing.T) {
	const spaces, one = "begincmap 1 begincodespacerange <00> <ff> endcodespacerange ", "1 beginbfchar <41> <0041> endbfchar "
	for _, tt := range []struct{ name, stream, want string }{
		{"complete", pdftest.Stream("", spaces+one+"endcmap"), "true [65]"},
		{"range", pdftest.Stream("", spaces+"1 beginbfrange <41> <42> <0041> endbfrange endcmap"), "true [65 66]"},
		{"empty", pdftest.Stream("", spaces+"endcmap"), "true []"},
		{"null UseCMap", pdftest.Stream("/UseCMap null", spaces+one+"endcmap"), "true [65]"},
		{"codespace of two bytes", pdftest.Stream("", strings.Replace(spaces+one, "<00> <ff>", "<0000> <ffff>", 1)+"endcmap"), "true []"},
		{"row outside of the codespace", pdftest.Stream("", strings.Replace(spaces+one, "<00> <ff>", "<00> <40>", 1)+"endcmap"), "true []"},
		{"part of a range in the codespace", pdftest.Stream("", strings.Replace(spaces, "<00> <ff>", "<41> <42>", 1)+"1 beginbfrange <40> <43> <0040> endbfrange endcmap"), "true [65 66]"},
		{"two ranges and a row between them", pdftest.Stream("", strings.Replace(spaces, "1 begincodespacerange <00> <ff>", "2 begincodespacerange <00> <41> <43> <ff>", 1)+"1 beginbfrange <41> <43> <0041> endbfrange endcmap"), "true [65 67]"},
		{"damaged after the end", pdftest.Stream("", spaces+one+"endcmap ) 5"), "true [65]"},
		{"base in the dictionary", pdftest.Stream("/UseCMap /Identity-H", spaces+one+"endcmap"), "part [65]"},
		{"base in the dictionary, no end", pdftest.Stream("/UseCMap /Identity-H", spaces+one), "false [65]"},
		{"base in the data", pdftest.Stream("", spaces+one+"/Identity-H usecmap 1 beginbfchar <42> <0042> endbfchar endcmap"), "part [65]"},
		{"base and no end", pdftest.Stream("", spaces+one+"/Identity-H usecmap "), "false [65]"},
		{"base and damage", pdftest.Stream("", spaces+one+"/Identity-H usecmap ) endcmap"), "false [65]"},
		{"procedure", pdftest.Stream("", spaces+one+"{ pop } endcmap"), "false [65]"},
		{"end in a procedure", pdftest.Stream("", spaces+one+"{ endcmap }"), "false [65]"},
		{"base and an end in a procedure", pdftest.Stream("", spaces+one+"/Identity-H usecmap { endcmap }"), "false [65]"},
		{"base and an open block", pdftest.Stream("", spaces+one+"/Identity-H usecmap 1 beginbfchar <42> <0042> endcmap"), "false [65]"},
		{"base and fewer rows", pdftest.Stream("", spaces+one+"/Identity-H usecmap 2 beginbfchar <42> <0042> endbfchar endcmap"), "false [65]"},
		{"base and no rows before it", pdftest.Stream("", spaces+"/Identity-H usecmap "+one+"endcmap"), "part []"},
		{"block word outside of a block", pdftest.Stream("", spaces+one+"endbfchar endcmap"), "false [65]"},
		{"extra begincmap before endcmap", pdftest.Stream("", spaces+"begincmap "+one+"endcmap"), "false [65]"},
		{"procedure and no end", pdftest.Stream("", spaces+one+"{ pop }"), "false [65]"},
		{"block that is not read", pdftest.Stream("", spaces+one+"0 beginnotdefrange endnotdefrange endcmap"), "false [65]"},
		{"fewer rows than announced", pdftest.Stream("", spaces+"2 beginbfchar <41> <0041> endbfchar endcmap"), "false [65]"},
		{"open block", pdftest.Stream("", spaces+"1 beginbfchar <41> <0041>"), "false [65]"},
		{"open range", pdftest.Stream("", spaces+"1 beginbfrange <41> <42> <0041> endcmap"), "false [65 66]"},
		{"damaged", pdftest.Stream("", spaces+one+"1 beginbfchar <42> ) endbfchar endcmap"), "false [65]"},
		{"no end", pdftest.Stream("", spaces+one), "false [65]"},
		{"no CMap", pdftest.Stream("", "BT"), "false []"},
		{"unknown filter", pdftest.Stream("/Filter /Other", spaces+one+"endcmap"), "unknown"},
		{"damaged stream", pdftest.Stream("/Filter /FlateDecode", spaces+one+"endcmap"), "unknown"},
		{"more than 1 MiB", pdftest.Stream("", spaces+one+strings.Repeat(" ", maxCMapBytes)+"endcmap"), "unknown"},
		{"no stream", "<< >>", "unknown"},
	} {
		doc := unicodeMapFile(t, tt.stream)
		m, known, err := doc.UnicodeMap(t.Context(), Ref{Object: 7}, &ContentSteps{Left: enough})
		if err != nil {
			t.Fatal(err)
		}
		got := "unknown"
		if known {
			codes := []uint32{}
			for code := range uint32(256) {
				if m.Lookup(CharCode{code, 1}) == CodeMapped {
					codes = append(codes, code)
				}
			}
			state := "false"
			switch {
			case m.Complete && m.Sound:
				state = "true"
			case m.Sound:
				state = "part"
			case m.Complete:
				state = "complete but unsound"
			}
			got = fmt.Sprint(state, " ", codes)
		}
		if got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestUnicodeMapLimits(t *testing.T) {
	doc := unicodeMapFile(t, pdftest.Stream("", cmapBody("1 beginbfchar <41> <0041> endbfchar 1 beginbfchar <42> <0042> endbfchar")))
	steps := ContentSteps{Left: enough}
	if m, known, err := doc.UnicodeMap(t.Context(), Ref{Object: 7}, &steps); err != nil || !known || !m.Complete {
		t.Fatal(m, known, err)
	}
	used, partly := enough-steps.Left, false
	for left := range used {
		steps.Left = left
		m, known, err := doc.UnicodeMap(t.Context(), Ref{Object: 7}, &steps)
		if err != nil || known && m.Complete && m.Lookup(CharCode{0x42, 1}) != m.Lookup(CharCode{0x41, 1}) || steps.Left < 0 {
			t.Fatalf("%d steps: %+v, %v, %d left", left, m, err, steps.Left)
		}
		partly = partly || known && !m.Complete && (m.Lookup(CharCode{0x41, 1}) == CodeMapped) && m.Lookup(CharCode{0x42, 1}) != CodeMapped
	}
	if !partly {
		t.Error("never a part of the map")
	}
	// What follows a base takes steps too. Without its end nothing is proven.
	doc = unicodeMapFile(t, pdftest.Stream("", cmapBody("1 beginbfchar <41> <0041> endbfchar /Other usecmap 1 beginbfchar <42> <0042> endbfchar")))
	steps.Left = enough
	if m, known, err := doc.UnicodeMap(t.Context(), Ref{Object: 7}, &steps); err != nil || !known || !m.Sound || m.Complete {
		t.Fatal(m, known, err)
	}
	cut := false
	for left := range enough - steps.Left {
		few := ContentSteps{Left: left}
		m, known, err := doc.UnicodeMap(t.Context(), Ref{Object: 7}, &few)
		if err != nil || known && (m.Complete || m.Sound && m.Lookup(CharCode{0x41, 1}) != CodeMapped) || few.Left < 0 {
			t.Fatalf("%d steps: %+v, %v, %d left", left, m, err, few.Left)
		}
		cut = cut || known && !m.Sound && (m.Lookup(CharCode{0x41, 1}) == CodeMapped)
	}
	if !cut {
		t.Error("never cut after the row before the base")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, known, err := doc.UnicodeMap(ctx, Ref{Object: 7}, &ContentSteps{Left: enough}); known || !errors.Is(err, context.Canceled) {
		t.Error(known, err)
	}
}

// A range of two bytes is a rectangle, byte by byte, and not all numbers from one end to the
// other (ISO 32000-1, 9.7.6.2). A row for a code that no range has is told apart from no row.
func TestUnicodeMapCodespaceRectangle(t *testing.T) {
	const cmap = "begincmap 1 begincodespacerange <2040> <307f> endcodespacerange 3 beginbfchar <2541> <0041> <2580> <0042> <3140> <0043> endbfchar "
	doc := unicodeMapFile(t, pdftest.Stream("", cmap+"endcmap"))
	m, known, err := doc.UnicodeMap(t.Context(), Ref{Object: 7}, &ContentSteps{Left: enough})
	if err != nil || !known || !m.Complete || len(m.Codespace) != 1 {
		t.Fatal(m, known, err)
	}
	for _, tt := range []struct {
		code uint32
		long uint8
		want CodeMapping
	}{{0x2541, 2, CodeMapped}, {0x2580, 2, CodeOutside}, {0x3140, 2, CodeOutside}, {0x2042, 2, CodeAbsent}, {0x41, 1, CodeAbsent}, {0x2580, 3, CodeAbsent}} {
		if got := m.Lookup(CharCode{tt.code, tt.long}); got != tt.want {
			t.Errorf("%04x of %d bytes: %v, want %v", tt.code, tt.long, got, tt.want)
		}
	}
	// What follows a base proves nothing, inside of the ranges or outside of them.
	doc = unicodeMapFile(t, pdftest.Stream("", "begincmap 1 begincodespacerange <00> <40> endcodespacerange /Other usecmap 2 beginbfchar <30> <0030> <41> <0041> endbfchar endcmap"))
	m, known, err = doc.UnicodeMap(t.Context(), Ref{Object: 7}, &ContentSteps{Left: enough})
	if err != nil || !known || m.Complete || m.Lookup(CharCode{0x30, 1}) != CodeAbsent || m.Lookup(CharCode{0x41, 1}) != CodeAbsent {
		t.Fatal(m, known, err)
	}
}

func TestEncodingCMap(t *testing.T) {
	const spaces = "begincmap 1 begincodespacerange <0000> <00ff> endcodespacerange "
	doc := unicodeMapFile(t, pdftest.Stream("", spaces+"1 begincidchar <0041> 5 endcidchar 1 begincidrange <0042> <0043> 10 endcidrange endcmap"))
	m, known, err := doc.EncodingCMap(t.Context(), Ref{Object: 7}, &ContentSteps{Left: enough})
	if err != nil || !known {
		t.Fatalf("EncodingCMap: known=%v err=%v", known, err)
	}
	for _, tt := range []struct {
		code  CharCode
		cid   uint16
		found bool
	}{
		{CharCode{0x0041, 2}, 5, true},
		{CharCode{0x0042, 2}, 10, true},
		{CharCode{0x0043, 2}, 11, true},
		{CharCode{0x0044, 2}, 0, true},  // inside codespace, unmapped -> CID 0 (.notdef)
		{CharCode{0x0100, 2}, 0, false}, // outside codespace
		{CharCode{0x41, 1}, 0, false},   // wrong byte width
	} {
		cid, found := m.CID(tt.code)
		if cid != tt.cid || found != tt.found {
			t.Errorf("code %+v: got (%d, %v), want (%d, %v)", tt.code, cid, found, tt.cid, tt.found)
		}
	}
	// UseCMap and notdefrange must report known=false.
	for _, stream := range []string{
		pdftest.Stream("/UseCMap /Identity-H", spaces+"endcmap"),
		pdftest.Stream("", spaces+"/Identity-H usecmap endcmap"),
		pdftest.Stream("", spaces+"1 beginnotdefchar <0000> 1 endnotdefchar endcmap"),
	} {
		doc := unicodeMapFile(t, stream)
		if _, known, err := doc.EncodingCMap(t.Context(), Ref{Object: 7}, &ContentSteps{Left: enough}); err != nil || known {
			t.Errorf("expected unknown for %q, got known=%v err=%v", stream, known, err)
		}
	}
	// StreamBytes honors maxBytes and reports ErrStreamLimit.
	if b, known, err := doc.StreamBytes(t.Context(), Ref{Object: 7}, 10); known || b != nil || !errors.Is(err, ErrStreamLimit) {
		t.Errorf("StreamBytes with tiny limit: len=%d known=%v err=%v", len(b), known, err)
	}
	// StreamBytesWithSteps charges refused decode work and stops once steps are exhausted.
	steps := ContentSteps{Left: 1000}
	if b, known, err := doc.StreamBytesWithSteps(t.Context(), Ref{Object: 7}, 10, &steps); known || b != nil || !errors.Is(err, ErrStreamLimit) {
		t.Errorf("StreamBytesWithSteps with tiny limit: len=%d known=%v err=%v", len(b), known, err)
	}
	if steps.Left >= 1000 {
		t.Errorf("StreamBytesWithSteps did not charge refused stream work: steps.Left=%d", steps.Left)
	}
	zeroSteps := ContentSteps{Left: 0}
	if b, known, err := doc.StreamBytesWithSteps(t.Context(), Ref{Object: 7}, 1<<20, &zeroSteps); known || b != nil || !errors.Is(err, ErrStreamLimit) {
		t.Errorf("StreamBytesWithSteps with zero steps: len=%d known=%v err=%v", len(b), known, err)
	}
}

// Every row counts, also one that proves no mapping. The last one for a code tells its value.
func TestUnicodeMapInvalid(t *testing.T) {
	const spaces, end = "begincmap 1 begincodespacerange <00> <7f> endcodespacerange ", "endcmap"
	chars := func(rows ...string) string {
		return fmt.Sprintf("%d beginbfchar %s endbfchar ", len(rows), strings.Join(rows, " "))
	}
	for _, tt := range []struct{ name, stream, want string }{
		{"none", chars("<41> <0041>", "<42> <FFFD>", "<43> <0001>"), "sound"},
		{"zero", chars("<41> <0000>"), "sound 65:0"},
		{"byte order mark", chars("<41> <FEFF>"), "sound 65:FEFF"},
		{"reversed", chars("<41> <FFFE>"), "sound 65:FFFE"},
		{"among other values", chars("<41> <00410000FFFE>"), "sound 65:0,FFFE"},
		{"code zero", chars("<00> <0041>"), "sound"},
		{"bytes of two values", chars("<41> <4100>", "<42> <41FE FF41>"), "sound"},
		{"surrogates", chars("<41> <D83DDE00>", "<42> <D83FDFFE>"), "sound"}, // the second is U+1FFFE
		{"first of a range", "1 beginbfrange <41> <43> <0000> endbfrange ", "sound 65:0"},
		{"last of a range", "1 beginbfrange <41> <43> <FEFD> endbfrange ", "sound 67:FEFF"},
		{"in an array", "1 beginbfrange <41> <43> [<0041> <FFFE> <0043>] endbfrange ", "sound 66:FFFE"},
		{"outside of the codespace", chars("<ff> <0000>"), "sound 255:0"},
		{"after a base", "/Other usecmap " + chars("<41> <0000>"), "sound 65:0"},
		{"replaced", chars("<41> <0000>", "<41> <0041>"), "sound 65:0,replaced"},
		{"replaced by another one", chars("<41> <0000>", "<41> <FEFF>"), "sound 65:FEFF"},
		{"replaced and back", chars("<41> <0000>", "<41> <0041>", "<41> <0000>"), "sound 65:0"},
		{"code of another length", chars("<41> <0000>", "<0041> <0041>"), "sound 65:0"},
		{"before damage", chars("<41> <0000>") + ") ", "unsound 65:0"},
	} {
		doc := unicodeMapFile(t, pdftest.Stream("", spaces+tt.stream+end))
		m, known, err := doc.UnicodeMap(t.Context(), Ref{Object: 7}, &ContentSteps{Left: enough})
		if err != nil || !known {
			t.Fatal(tt.name, known, err)
		}
		got := map[bool]string{true: "sound", false: "unsound"}[m.Sound]
		for code, found := range m.Invalid() {
			var has []string
			for _, v := range []struct {
				has  bool
				name string
			}{{found.Zero, "0"}, {found.ByteOrderMark, "FEFF"}, {found.Reversed, "FFFE"}, {found.Replaced, "replaced"}} {
				if v.has {
					has = append(has, v.name)
				}
			}
			got += fmt.Sprintf(" %d:%s", code.Value, strings.Join(has, ","))
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
