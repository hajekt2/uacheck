package pdf

import (
	"fmt"
	"strings"
	"testing"
)

func TestCMapRectangularRanges(t *testing.T) {
	for _, tc := range []struct {
		name, low, high, body string
		cids                  map[cmapCode]int64
	}{
		{"cid_range", "8140", "82ff", "1 begincidrange <8140> <82ff> 1 endcidrange",
			map[cmapCode]int64{{0x8140, 2}: 1, {0x81ff, 2}: 192, {0x8240, 2}: 193, {0x82ff, 2}: 384}},
		{"four_bytes", "01020304", "02030405", "1 begincidrange <01020304> <02030405> 0 endcidrange",
			map[cmapCode]int64{{0x01020304, 4}: 0, {0x01020305, 4}: 1, {0x01020404, 4}: 2, {0x02030405, 4}: 15}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := testCMap(fmt.Sprintf("begincmap 1 begincodespacerange <%s> <%s> endcodespacerange %s endcmap", tc.low, tc.high, tc.body), false)
			if err != nil {
				t.Fatal(err)
			}
			for code, want := range tc.cids {
				if got, exists := m.cids[code]; !exists || got != want {
					t.Fatalf("code %x: got %d, exists %t, want %d", code.value, got, exists, want)
				}
			}
			for code := range m.cids {
				if !m.contains(codeBytes(code)) {
					t.Fatal("CID outside rectangle", code)
				}
			}
		})
	}
}

func TestCMapToUnicodeNumericRanges(t *testing.T) {
	for _, bounds := range []struct {
		low, high string
		width     int
		first     uint32
	}{
		{"00ff", "0100", 2, 0xff},
		{"00ffff", "010000", 3, 0xffff},
		{"00ffffff", "01000000", 4, 0xffffff},
		{"fffffffe", "ffffffff", 4, 0xfffffffe},
	} {
		for _, dst := range []string{"<0041>", "[<0041> <0042>]"} {
			t.Run(bounds.low+"_"+dst, func(t *testing.T) {
				data := fmt.Sprintf("begincmap 1 begincodespacerange <%s> <%s> endcodespacerange 1 beginbfrange <%s> <%s> %s endbfrange endcmap",
					strings.Repeat("00", bounds.width), strings.Repeat("ff", bounds.width), bounds.low, bounds.high, dst)
				m, err := testCMap(data, true)
				if err != nil {
					t.Fatal(err)
				}
				if len(m.unicode) != 2 || m.unicode[cmapCode{bounds.first, bounds.width}] != "A" || m.unicode[cmapCode{bounds.first + 1, bounds.width}] != "B" {
					t.Fatal("consecutive source codes did not map to AB", m.unicode)
				}
			})
		}
	}
	// ISO 32000-1 9.10.3 counts all 258 consecutive codes, including those
	// outside the rectangle formed by the source endpoints.
	destinations := strings.Repeat("<0041> ", 256) + "<00660069> <D83DDE00>"
	data := "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <8140> <8241> [" + destinations + "] endbfrange endcmap"
	m, err := testCMap(data, true)
	if err != nil || len(m.unicode) != 258 || m.unicode[cmapCode{0x81ff, 2}] != "A" || m.unicode[cmapCode{0x8200, 2}] != "A" || m.unicode[cmapCode{0x8240, 2}] != "fi" || m.unicode[cmapCode{0x8241, 2}] != "😀" {
		t.Fatal("numeric array range failed", err)
	}
	// The scalar destination may reach FF, but must never carry into its
	// preceding byte. Array destinations have no increment restriction.
	data = "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <00ff> <01fe> <0000> endbfrange endcmap"
	m, err = testCMap(data, true)
	if err != nil || len(m.unicode) != 256 || m.unicode[cmapCode{0x01fe, 2}] != "ÿ" {
		t.Fatal("exact destination-byte boundary failed", err)
	}
	for _, invalid := range []string{
		strings.Replace(data, "<01fe>", "<01ff>", 1),
		strings.Replace(data, "<0000> endbfrange", "<0001> endbfrange", 1),
		"begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <8140> <8241> <0041> endbfrange endcmap",
		"begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <8140> <8241> [<0041> <0042> <0043> <0044>] endbfrange endcmap",
		"begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <0100> <00ff> [<0041> <0042>] endbfrange endcmap",
		"begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <00ff> <0100> [<0041>] endbfrange endcmap",
		"begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <00ff> <0100> [<0041> <0042> <0043>] endbfrange endcmap",
	} {
		if m, err := testCMap(invalid, true); err == nil || m != nil {
			t.Errorf("invalid numeric range exposed mappings: %s", invalid)
		}
	}
	// A bfrange counts consecutive codes, so some can lie outside the declared codespace
	// range. The reader keeps them.
	if m, err := testCMap("begincmap 1 begincodespacerange <8140> <8241> endcodespacerange 1 beginbfrange <8140> <8241> ["+destinations+"] endbfrange endcmap", true); err != nil || m == nil || len(m.unicode) != 258 || m.numeric[0x81ff] != "A" {
		t.Fatal("a numeric range outside the declared rectangle was refused", err)
	}
}

func TestCMapToUnicodeNumericRangeLimits(t *testing.T) {
	var data strings.Builder
	data.WriteString("begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange ")
	for start := 0; start < 256; start += 100 {
		count := min(100, 256-start)
		fmt.Fprintf(&data, "%d beginbfrange ", count)
		for i := start; i < start+count; i++ {
			fmt.Fprintf(&data, "<%04x> <%04x> <0000> ", i*256, i*256+255)
		}
		data.WriteString("endbfrange ")
	}
	valid := data.String() + "endcmap"
	m, err := parseCMap([]byte(valid), true, false, func(int) bool { return true })
	if err != nil || len(m.unicode) != maxCMapMappings || m.unicode[cmapCode{65535, 2}] != "ÿ" {
		t.Fatal("exact numeric mapping limit failed", err)
	}
	for _, invalid := range []string{
		data.String() + "1 beginbfchar <0000> <0041> endbfchar endcmap",
		"begincmap 1 begincodespacerange <00000000> <ffffffff> endcodespacerange 1 beginbfrange <00000000> <00010000> <0000> endbfrange endcmap",
	} {
		if m, err := parseCMap([]byte(invalid), true, false, func(int) bool { return true }); err == nil || m != nil || err.Error() != "cmap_mapping_limit" {
			t.Fatal("numeric mapping ceiling did not refuse the whole map", err)
		}
	}
	work := 0
	if m, err := parseCMap([]byte(valid), true, false, func(int) bool { work++; return work < 1000 }); err == nil || m != nil {
		t.Fatal("exhausted numeric expansion exposed mappings")
	}
}

func TestCMapMetadataTypes(t *testing.T) {
	validInfo := "<< /Registry (Owned) /Ordering (UCS) /Supplement 0 >>"
	for _, tc := range []struct {
		key, valid string
		invalid    []string
	}{
		{"CIDSystemInfo", validInfo, []string{"null", "42", "[]", "<< >>", "<< /Registry 42 /Ordering (UCS) /Supplement 0 >>", "<< /Registry (Owned) /Ordering /UCS /Supplement 0 >>", "<< /Registry (Owned) /Ordering (UCS) /Supplement -1 >>", "<< /Registry (Owned) /Ordering (UCS) /Supplement 0.0 >>", "<< /Registry (Owned) /Ordering (UCS) /Supplement 0 /Other [] >>"}},
		{"CMapName", "/Owned", []string{"42", "null", "(Owned)", "[]"}},
		{"CMapType", "2", []string{"1", "2.0", "(2)", "null"}},
		{"WMode", "1", []string{"(invalid)", "2", "-1", "0.0", "null"}},
		{"Registry", "(Owned)", []string{"42", "/Owned", "null"}},
		{"Ordering", "(UCS)", []string{"42", "/UCS", "null"}},
		{"Supplement", "0", []string{"-1", "0.0", "(0)", "null"}},
		{"Copyright", "(Owned)", []string{"42", "null", "[]"}},
		{"Version", "(1.0)", []string{"[]", "null", "1"}},
		{"CMapVersion", "1.0", []string{"(1.0)", "null", "[]"}},
		{"UIDOffset", "0", []string{"0.0", "null", "[]"}},
		{"XUID", "[1 10 25324]", []string{"42", "null", "[1 (2)]", "[1 2.0]", "[1 []]"}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			body := func(v string) string {
				return cmapBody("/" + tc.key + " " + v + " def 1 beginbfchar <41> <0041> endbfchar")
			}
			if m, err := testCMap(body(tc.valid), true); err != nil || m.unicode[cmapCode{65, 1}] != "A" {
				t.Fatal("valid metadata refused", err)
			}
			for _, v := range tc.invalid {
				if m, err := testCMap(body(v), true); err == nil || m != nil {
					t.Errorf("malformed %s %s exposed mappings", tc.key, v)
				}
			}
		})
	}
	for _, values := range []string{"/Registry 42 def /Ordering (UCS) def /Supplement 0 def", "/Registry (Owned) def /Ordering null def /Supplement 0 def", "/Registry (Owned) def /Ordering (UCS) def /Supplement -1 def"} {
		if m, err := testCMap(cmapBody("/CIDSystemInfo 3 dict dup begin "+values+" end def 1 beginbfchar <41> <0041> endbfchar"), true); err == nil || m != nil {
			t.Fatal("malformed legacy metadata exposed mappings")
		}
	}
}

func TestCMapRangeAndOrderRefusals(t *testing.T) {
	for _, tc := range []struct {
		data    string
		unicode bool
	}{
		{"begincmap 1 beginbfchar <41> <0041> endbfchar 1 begincodespacerange <00> <ff> endcodespacerange endcmap", true},
		{"begincmap 1 begincodespacerange <00> <7f> endcodespacerange 1 beginbfchar <41> <0041> endbfchar 1 begincodespacerange <80> <ff> endcodespacerange endcmap", true},
		{"begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 begincidrange <81ff> <8240> 0 endcidrange endcmap", false},
		{"begincmap 1 begincodespacerange <8140> <8241> endcodespacerange 1 beginbfrange <8140> <8241> [<0041> <0042>] endbfrange endcmap", true},
		{"begincmap 1 begincodespacerange <8140> <8241> endcodespacerange 1 beginbfrange <8140> <8241> <00fd> endbfrange endcmap", true},
		{"begincmap 1 begincodespacerange <8140> <8241> endcodespacerange 1 begincidrange <8140> <8241> 65533 endcidrange endcmap", false},
		{"begincmap 1 begincodespacerange <00000000> <ffffffff> endcodespacerange 1 begincidrange <00000000> <ffffffff> 0 endcidrange endcmap", false},
	} {
		if m, err := testCMap(tc.data, tc.unicode); err == nil || m != nil {
			t.Errorf("invalid range/order exposed mappings: %s", tc.data)
		}
	}
	data := "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 begincidrange <0000> <ffff> 0 endcidrange endcmap"
	m, err := parseCMap([]byte(data), false, false, func(int) bool { return true })
	if err != nil || len(m.cids) != maxCMapMappings || m.cids[cmapCode{65535, 2}] != 65535 {
		t.Fatal("exact mapping limit failed", err)
	}
	work := 0
	if m, err := parseCMap([]byte(strings.Replace(data, "<ffff>", "<feff>", -1)), false, false, func(int) bool { work++; return work < 100 }); err == nil || m != nil {
		t.Fatal("exhausted rectangular expansion exposed mappings")
	}
}
