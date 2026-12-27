package pdf

import (
	"strings"
	"testing"
)

func testCMap(data string, unicode bool) (*decodedCMap, error) {
	work := 0
	return parseCMap([]byte(data), unicode, false, func(depth int) bool { work++; return work <= 100000 && depth <= 32 })
}

// testCMapTolerant reads the Type 0 route's shapes.
func testCMapTolerant(data string, unicode bool) (*decodedCMap, error) {
	work := 0
	return parseCMap([]byte(data), unicode, true, func(depth int) bool { work++; return work <= 100000 && depth <= 32 })
}

func cmapBody(body string) string {
	return "begincmap 1 begincodespacerange <00> <ff> endcodespacerange " + body + " endcmap"
}

func TestCMapUnicodeSequencesAndRanges(t *testing.T) {
	m, err := testCMap(cmapBody("1 beginbfchar <01> <D840DC3E> endbfchar 2 beginbfrange <02> <04> <0041> <05> <06> [<00660069> <0000>] endbfrange"), true)
	if err != nil {
		t.Fatal(err)
	}
	for code, text := range map[uint32]string{1: "𠀾", 2: "A", 3: "B", 4: "C", 5: "fi", 6: "\x00"} {
		if m.unicode[cmapCode{code, 1}] != text {
			t.Fatal(code, m.unicode)
		}
	}
	wrapped := "/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def /CMapName /Owned def /CMapType 2 def 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfchar <0041> <0042> endbfchar endcmap CMapName currentdict /CMap defineresource pop end end"
	m, err = testCMap(wrapped, true)
	if err != nil || m.unicode[cmapCode{65, 2}] != "B" {
		t.Fatal(m, err)
	}
	legacy := strings.Replace(wrapped, "<< /Registry (Adobe) /Ordering (UCS) /Supplement 0 >>", "3 dict dup begin /Registry (Owned) def /Ordering (UCS) def /Supplement 0 def end", 1)
	if m, err = testCMap(legacy, true); err != nil || m.unicode[cmapCode{65, 2}] != "B" {
		t.Fatal("legacy metadata dictionary", m, err)
	}
}

func TestCMapVariableCodesAndCIDMappings(t *testing.T) {
	data := "begincmap 3 begincodespacerange <00> <7f> <8100> <81ff> <900000> <90ffff> endcodespacerange 1 begincidchar <01> 5 endcidchar 1 begincidrange <8100> <8102> 10 endcidrange endcmap"
	m, err := testCMap(data, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		bytes []byte
		width int
		cid   int64
	}{{[]byte{1}, 1, 5}, {[]byte{0x81, 2}, 2, 12}, {[]byte{0x90, 1, 2}, 3, 0}} {
		code, ok := m.next(tc.bytes)
		if !ok || code.width != tc.width || m.cids[code] != tc.cid {
			t.Fatal(tc, code, ok)
		}
	}
	for _, code := range [][]byte{{0x81}, {0x80, 1}, {0x90, 1}} {
		if _, ok := m.next(code); ok {
			t.Fatal("truncated or invalid code accepted", code)
		}
	}
}

func TestCMapHostileInputsFailClosed(t *testing.T) {
	cases := []string{
		"", "begincmap endcmap", "begincmap", "begincmap /Other 1 def endcmap",
		cmapBody("1 beginbfchar <01> <D800> endbfchar"),
		cmapBody("1 beginbfchar <01> <DC00> endbfchar"),
		cmapBody("1 beginbfchar <01> <00> endbfchar"),
		cmapBody("1 beginbfchar <01> <> endbfchar"),
		cmapBody("1 beginbfchar <01> <" + strings.Repeat("0041", 257) + "> endbfchar"),
		cmapBody("1 beginbfchar <01> /A endbfchar"),
		cmapBody("2 beginbfchar <01> <0041> endbfchar"),
		cmapBody("1 beginbfchar <01> <0041> <02> <0042> endbfchar"),

		cmapBody("1 beginbfrange <02> <01> <0041> endbfrange"),
		cmapBody("1 beginbfrange <01> <02> <00ff> endbfrange"),
		cmapBody("1 beginbfrange <01> <02> [<0041>] endbfrange"),
		cmapBody("1 beginbfrange <01> <02> [<0041> 1] endbfrange"),
		cmapBody("1 beginbfrange <01> <0200> <0041> endbfrange"),
		cmapBody("1 beginbfchar <> <0041> endbfchar"),
		cmapBody("1 beginbfchar <0000000001> <0041> endbfchar"),
		cmapBody("{ loop }"), cmapBody("101 beginbfchar"),
		cmapBody("1 begincidchar <01> 1 endcidchar"),
		cmapBody("/CMapType 1 def"), cmapBody("/CMapType 2 def /CMapType 2 def"),
		cmapBody("1 beginbfchar <01> <0041> endbfchar") + " 1 beginbfchar <02> <0042> endbfchar",
		"begincmap 2 begincodespacerange <00> <ff> <0000> <ffff> endcodespacerange endcmap",
		"begincmap 2 begincodespacerange <00> <80> <80> <ff> endcodespacerange endcmap",
		"begincmap 1 begincodespacerange <8100> <80ff> endcodespacerange endcmap",
		"begincmap 1 begincodespacerange <00000000> <ffffffff> endcodespacerange 1 beginbfrange <00000000> <ffffffff> <0041> endbfrange endcmap",
		cmapBody("1 beginbfchar <01> <0041> endbfchar")[:60],
		strings.Repeat(" ", maxCMapBytes+1),
	}
	for i, data := range cases {
		m, err := testCMap(data, true)
		if err == nil || m != nil {
			t.Fatalf("case %d (%q) exposed mappings for refused input", i, data)
		}
	}
	// An in-stream parent CMap stays refused: what the parent defines is not
	// read, so the usecmap operator is a refusal and not a skipped operator,
	// in the strict read and in the Type 0 read alike.
	for name, read := range map[string]func(string, bool) (*decodedCMap, error){
		"strict": testCMap, "type0": testCMapTolerant,
	} {
		if m, err := read(cmapBody("/Identity-H usecmap"), true); err == nil || m != nil {
			t.Fatalf("%s: an in-stream usecmap token was skipped", name)
		}
		if m, err := read(cmapBody("1 beginbfchar <01> <0041> endbfchar /Identity-H usecmap"), true); err == nil || m != nil {
			t.Fatalf("%s: a trailing in-stream usecmap token was skipped", name)
		}
	}
	// A repeated ToUnicode source code is stored, not refused: rows are
	// prepended, so the later row answers the code.
	if m, err := testCMapTolerant(cmapBody("2 beginbfchar <01> <0041> <01> <0042> endbfchar"), true); err != nil || m == nil || m.numeric[1] != "B" {
		t.Fatal("a repeated ToUnicode source code was refused", err)
	}
	// A ToUnicode row outside every declared rectangle is a mapping: the row
	// match reads the numeric value and no codespace fact.
	if m, err := testCMap("begincmap 1 begincodespacerange <8110> <8220> endcodespacerange 1 beginbfchar <8121> <0041> endbfchar endcmap", true); err != nil || m == nil || m.numeric[0x8121] != "A" {
		t.Fatal("a ToUnicode row outside the declared rectangles was refused", err)
	}
	if m, err := testCMap(cmapBody("1 beginbfchar <0001> <0041> endbfchar"), true); err != nil || m == nil || m.numeric[1] != "A" {
		t.Fatal("a ToUnicode row of another width was refused", err)
	}
	if m, err := testCMap(cmapBody("1 begincidrange <01> <02> 65535 endcidrange"), false); err == nil || m != nil {
		t.Fatal("CID overflow accepted")
	}
	if m, err := parseCMap([]byte(cmapBody("1 beginbfchar <01> <0041> endbfchar")), true, false, func(int) bool { return false }); err == nil || m != nil {
		t.Fatal("work exhaustion exposed mappings")
	}
}

func FuzzFontCMap(f *testing.F) {
	for _, data := range []string{cmapBody("1 beginbfchar <01> <0041> endbfchar"), cmapBody("1 beginbfrange <01> <03> [<00660069> <D840DC3E> <0000>] endbfrange"), "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 begincidrange <0000> <ffff> 0 endcidrange endcmap", "/CIDInit /ProcSet findresource begin 12 dict begin begincmap endcmap", "begincmap /X [<< /X ["} {
		f.Add([]byte(data), true)
		f.Add([]byte(data), false)
	}
	for _, data := range []string{
		"begincmap 1 begincodespacerange <8140> <8241> endcodespacerange 1 beginbfrange <8140> <8241> <0041> endbfrange endcmap",
		"begincmap 1 begincodespacerange <8140> <82ff> endcodespacerange 1 begincidrange <8140> <82ff> 1 endcidrange endcmap",
		cmapBody("/CIDSystemInfo << /Registry 42 /Ordering (UCS) /Supplement 0 >> def 1 beginbfchar <41> <0041> endbfchar"),
	} {
		f.Add([]byte(data), true)
		f.Add([]byte(data), false)
	}
	f.Fuzz(func(t *testing.T, data []byte, unicode bool) {
		if len(data) > 65536 {
			return
		}
		work := 0
		m, err := parseCMap(data, unicode, false, func(depth int) bool { work++; return work <= 10000 && depth <= 32 })
		if err != nil {
			if m != nil {
				t.Fatal("refused map escaped")
			}
			return
		}
		if len(m.unicode)+len(m.cids) > maxCMapMappings || len(m.spaces) == 0 {
			t.Fatal("unbounded map")
		}
		for _, space := range m.spaces {
			if !m.contains(space.Low) || !m.contains(space.High) {
				t.Fatal("invalid codespace")
			}
		}
		for code := range m.unicode {
			if !m.contains(codeBytes(code)) {
				t.Fatal("Unicode mapping outside codespaces")
			}
		}
		for code := range m.cids {
			if !m.contains(codeBytes(code)) {
				t.Fatal("CID mapping outside codespaces")
			}
		}
	})
}

// TestCMapTolerantSyntax checks what the tolerant syntax accepts: a comment line, a
// definition with an unknown key, a definition with words after its value, a bare word
// that is no known operator, a source code mapped twice, and a ToUnicode codespace range
// whose ends are in order as numbers but not byte by byte.
func TestCMapTolerantSyntax(t *testing.T) {
	base := "%!PS-Adobe-3.0 Resource-CMap\n%%EndComments\n/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CIDCount 18352 def\n" +
		"/CMapName /Adobe-SI-*Times New Roman-12759 def\n" +
		"1 begincodespacerange <00fe> <0124> endcodespacerange\n" +
		"3 beginbfchar <00fe> <0041> <00fe> <0042> <0124> <0043> endbfchar\n" +
		"endcmap CMapName currentdict /CMap defineresource pop end endendbfchar"
	m, err := testCMapTolerant(base, true)
	if err != nil {
		t.Fatal(err)
	}
	// The repeated source code is answered by the later row: the last read wins.
	if got := m.unicode[cmapCode{0xfe, 2}]; got != "B" {
		t.Fatalf("repeated source code = %q, want B", got)
	}
	if got := m.unicode[cmapCode{0x0124, 2}]; got != "C" {
		t.Fatalf("high source code = %q, want C", got)
	}
	// A bare name token before a two-operand definition leaves it without effect.
	bare := strings.Replace(base, "/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def",
		"CIDSystemInfo\n<< /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def", 1)
	if m, err = testCMapTolerant(bare, true); err != nil || m.unicode[cmapCode{0xfe, 2}] != "B" {
		t.Fatalf("bare name token before a dict definition: %v %v", m, err)
	}
	// An Encoding CMap keeps its byte-wise codespace order and its overlap test.
	if _, err := testCMap("begincmap 1 begincodespacerange <00fe> <0124> endcodespacerange endcmap", false); err == nil {
		t.Fatal("an Encoding CMap accepted a byte-wise reversed codespace")
	}
	if _, err := testCMap("begincmap 1 begincodespacerange <00> <ff> endcodespacerange 2 begincidchar <01> 5 <01> 6 endcidchar endcmap", false); err == nil {
		t.Fatal("an Encoding CMap accepted a repeated source code")
	}
}
