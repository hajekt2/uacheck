package fonts

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// Minimal synthetic font-program builders for offline unit tests (no third-party PDFs).

func be16(vals ...int) []byte {
	var b []byte
	for _, v := range vals {
		b = binary.BigEndian.AppendUint16(b, uint16(v))
	}
	return b
}

func be32(vals ...int) []byte {
	var b []byte
	for _, v := range vals {
		b = binary.BigEndian.AppendUint32(b, uint32(v))
	}
	return b
}

func buildSFNT(version string, tables ...any) []byte {
	count := len(tables) / 2
	dir := slices.Concat([]byte(version), be16(count, 0, 0, 0))
	var body []byte
	off := 12 + 16*count
	for i := 0; i < len(tables); i += 2 {
		tag, data := tables[i].(string), tables[i+1].([]byte)
		dir = slices.Concat(dir, []byte(tag), be32(0, off+len(body), len(data)))
		body = append(body, data...)
	}
	return slices.Concat(dir, body)
}

func sfntHead(upem int) []byte {
	b := make([]byte, 54)
	binary.BigEndian.PutUint16(b[18:], uint16(upem))
	return b
}

func sfntMaxp(glyphs int) []byte { return slices.Concat(be32(0x5000), be16(glyphs)) }

func sfntHhea(long int) []byte {
	b := make([]byte, 36)
	binary.BigEndian.PutUint16(b[34:], uint16(long))
	return b
}

func sfntHmtx(advances ...int) []byte {
	var b []byte
	for _, a := range advances {
		b = append(b, be16(a, 0)...)
	}
	return b
}

type cmapRec struct {
	platform, encoding int
	body               []byte
}

func sfntCMap(recs ...cmapRec) []byte {
	head := be16(0, len(recs))
	var bodies []byte
	for _, r := range recs {
		head = slices.Concat(head, be16(r.platform, r.encoding), be32(4+8*len(recs)+len(bodies)))
		bodies = append(bodies, r.body...)
	}
	return slices.Concat(head, bodies)
}

func cmapFormat4(mapping map[int]int) []byte {
	keys := make([]int, 0, len(mapping))
	for k := range mapping {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var starts, ends, deltas, offsets []int
	for _, k := range keys {
		starts = append(starts, k)
		ends = append(ends, k)
		deltas = append(deltas, (mapping[k]-k)&0xFFFF)
		offsets = append(offsets, 0)
	}
	starts = append(starts, 0xFFFF)
	ends = append(ends, 0xFFFF)
	deltas = append(deltas, 1)
	offsets = append(offsets, 0)
	n := len(starts)
	body := slices.Concat(be16(ends...), be16(0), be16(starts...), be16(deltas...), be16(offsets...))
	return slices.Concat(be16(4, 14+len(body), 0, 2*n, 0, 0, 0), body)
}

func cmapFormat6(first int, gids ...int) []byte {
	return slices.Concat(be16(6, 10+2*len(gids), 0, first, len(gids)), be16(gids...))
}

func sfntPostFormat2(gids []int, extraNames ...string) []byte {
	b := slices.Concat(be32(0x00020000), make([]byte, 28), be16(len(gids)), be16(gids...))
	for _, n := range extraNames {
		b = append(b, byte(len(n)))
		b = append(b, n...)
	}
	return b
}

func sfntPostFormat3() []byte { return slices.Concat(be32(0x00030000), make([]byte, 28)) }

// CFF builders
func cffIndex(items ...[]byte) []byte {
	if len(items) == 0 {
		return be16(0)
	}
	b := slices.Concat(be16(len(items)), []byte{2}, be16(1))
	end := 1
	for _, it := range items {
		end += len(it)
		b = append(b, be16(end)...)
	}
	return slices.Concat(b, slices.Concat(items...))
}

func cffNum(v int) []byte { return slices.Concat([]byte{29}, be32(v)) }

func cffEntry(op int, ops ...[]byte) []byte {
	code := []byte{byte(op)}
	if op > 0xFF {
		code = []byte{12, byte(op)}
	}
	return slices.Concat(slices.Concat(ops...), code)
}

func cffCS(widthDelta *int, extra ...byte) []byte {
	var b []byte
	if widthDelta != nil {
		b = append(b, 28, byte(*widthDelta>>8), byte(*widthDelta))
	}
	b = append(b, extra...)
	return append(b, 14) // endchar
}

// buildNameCFF builds a name-keyed CFF with .notdef + glyphs (using custom string IDs 391+).
func buildNameCFF(names []string, widths []int, unsupportedGlyph int) []byte {
	// widths[0] is .notdef, widths[i+1] is names[i].
	var stringsList [][]byte
	for _, n := range names {
		stringsList = append(stringsList, []byte(n))
	}
	charset := []byte{0}
	for i := range names {
		charset = append(charset, be16(391+i)...)
	}
	var csList [][]byte
	for i, w := range widths {
		d := w
		var extra []byte
		if i == unsupportedGlyph {
			// Escaped operator (12, 10 = add) before width -> fontprog ErrUnsupported.
			csList = append(csList, []byte{28, 0, 10, 28, 0, 20, 12, 10, 14})
			continue
		}
		csList = append(csList, cffCS(&d, extra...))
	}
	private := slices.Concat(cffEntry(20, cffNum(0)), cffEntry(21, cffNum(0)))
	var offCharset, offCS, offPriv int
	top := func() []byte {
		return slices.Concat(
			cffEntry(15, cffNum(offCharset)),
			cffEntry(17, cffNum(offCS)),
			cffEntry(18, cffNum(len(private)), cffNum(offPriv)),
		)
	}
	head := func() []byte {
		return slices.Concat([]byte{1, 0, 4, 2}, cffIndex([]byte("Test")), cffIndex(top()), cffIndex(stringsList...), cffIndex())
	}
	at := len(head())
	var tail []byte
	place := func(p []byte) int {
		o := at + len(tail)
		tail = append(tail, p...)
		return o
	}
	offCharset = place(charset)
	offCS = place(cffIndex(csList...))
	offPriv = place(private)
	return slices.Concat(head(), tail)
}

// buildCIDCFF builds a CID-keyed CFF with CID 0 (.notdef) + specified CIDs and widths.
func buildCIDCFF(cids []uint16, widths []int) []byte {
	charset := []byte{0}
	for _, cid := range cids {
		charset = append(charset, be16(int(cid))...)
	}
	var csList [][]byte
	for _, w := range widths {
		d := w
		csList = append(csList, cffCS(&d))
	}
	fdSelect := make([]byte, 1+len(widths))
	private := slices.Concat(cffEntry(20, cffNum(0)), cffEntry(21, cffNum(0)))
	var offCharset, offCS, offFDSelect, offFDArray int
	top := func() []byte {
		return slices.Concat(
			cffEntry(0x100|30, cffNum(391), cffNum(392), cffNum(0)), // ROS
			cffEntry(15, cffNum(offCharset)),
			cffEntry(17, cffNum(offCS)),
			cffEntry(0x100|36, cffNum(offFDArray)),
			cffEntry(0x100|37, cffNum(offFDSelect)),
		)
	}
	head := func() []byte {
		return slices.Concat([]byte{1, 0, 4, 2}, cffIndex([]byte("CIDTest")), cffIndex(top()), cffIndex([]byte("Adobe"), []byte("Identity")), cffIndex())
	}
	at := len(head())
	var tail []byte
	place := func(p []byte) int {
		o := at + len(tail)
		tail = append(tail, p...)
		return o
	}
	offCharset = place(charset)
	offCS = place(cffIndex(csList...))
	offFDSelect = place(fdSelect)
	offPriv := place(private)
	fdDict := cffEntry(18, cffNum(len(private)), cffNum(offPriv))
	offFDArray = place(cffIndex(fdDict))
	return slices.Concat(head(), tail)
}

// Type 1 builder
func t1Encrypt(plain []byte, r uint16) []byte {
	out := make([]byte, len(plain))
	for i, p := range plain {
		out[i] = p ^ byte(r>>8)
		r = (uint16(out[i])+r)*52845 + 22719
	}
	return out
}

func buildType1(matrix string, encoding string, glyphs map[string]int, unsupportedGlyph string) []byte {
	if matrix == "" {
		matrix = "/FontMatrix [0.001 0 0 0.001 0 0] readonly def"
	}
	if encoding == "" {
		encoding = "/Encoding StandardEncoding def"
	}
	header := fmt.Sprintf("%%!PS-AdobeFont-1.0: Test\n12 dict begin\n/FontName /Test def\n%s\n%s\ncurrentdict end\ncurrentfile eexec\n", matrix, encoding)
	names := make([]string, 0, len(glyphs))
	for n := range glyphs {
		names = append(names, n)
	}
	slices.Sort(names)
	var priv strings.Builder
	priv.WriteString("XXXXdup /Private 4 dict dup begin\n/RD {string currentfile exch readstring pop} executeonly def\n")
	fmt.Fprintf(&priv, "2 index /CharStrings %d dict dup begin\n", len(names))
	for _, name := range names {
		var cs []byte
		if name == unsupportedGlyph {
			cs = []byte{255, 0, 0, 0, 0, 10, 14} // callsubr before width -> ErrUnsupported
		} else {
			cs = slices.Concat([]byte{255}, be32(0), []byte{255}, be32(glyphs[name]), []byte{13, 14}) // hsbw endchar
		}
		enc := t1Encrypt(append(make([]byte, 4), cs...), 4330)
		fmt.Fprintf(&priv, "/%s %d RD %s ND\n", name, len(enc), enc)
	}
	priv.WriteString("end\nend\nreadonly put\nmark currentfile closefile\n")
	cipher := t1Encrypt([]byte(priv.String()), 55665)
	return slices.Concat([]byte(header), cipher, []byte("\n"+strings.Repeat("0", 512)+"\ncleartomark\n"))
}

func cidSetBits(cids ...int) []byte {
	if len(cids) == 0 {
		return nil
	}
	maxCID := 0
	for _, c := range cids {
		if c > maxCID {
			maxCID = c
		}
	}
	b := make([]byte, maxCID/8+1)
	for _, c := range cids {
		b[c/8] |= 0x80 >> uint(c%8)
	}
	return b
}

func runFontRule(t *testing.T, pdfBytes []byte, fn func(context.Context, *facts.Document) (rule.Result, error)) (string, rule.Result) {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdfBytes)
	if err != nil {
		t.Fatal(err)
	}
	res, err := fn(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(res.Outcome)
	for i := range res.Findings {
		got += " " + res.Findings[i].Code
		res.Findings[i].RuleID = res.RuleID
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("%s: Complete failed: %v", got, err)
	}
	return got, res
}

func makeFontPDF(content, fontObj string, extraObjs ...string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", content),
		fontObj,
	}
	objs = append(objs, extraObjs...)
	return pdftest.Serialize(objs)
}

func TestSubsetCharSet(t *testing.T) {
	t1Prog := buildType1("", "", map[string]int{".notdef": 500, "A": 600, "B": 650}, "")
	cffProg := buildNameCFF([]string{"A", "B"}, []int{500, 600, 650}, -1)
	otProg := buildSFNT("OTTO",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(3),
		"hhea", sfntHhea(3),
		"hmtx", sfntHmtx(500, 600, 650),
		"CFF ", cffProg,
	)

	makeT1 := func(subtype, descExtra, fileEntry, fileStream, content string) []byte {
		font := fmt.Sprintf("<< /Type /Font /Subtype /%s /BaseFont /ABCDEF+Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>", subtype)
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags 32 %s %s >>", descExtra, fileEntry)
		return makeFontPDF(content, font, desc, fileStream)
	}

	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{"type1 exact match", makeT1("Type1", "/CharSet (/A/B)", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"type1 includes notdef", makeT1("Type1", "/CharSet (/.notdef/A/B)", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"type1 spaced and hex escape", makeT1("Type1", "/CharSet ( /#41 /B )", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"type1 no charset not applicable", makeT1("Type1", "", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
		{"type1 missing glyph 31-012", makeT1("Type1", "/CharSet (/A)", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "fail charset-glyphs-missing"},
		{"type1 extra glyph 31-013", makeT1("Type1", "/CharSet (/A/B/C)", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "fail charset-glyphs-extra"},
		{"type1 both missing and extra", makeT1("Type1", "/CharSet (/A/C)", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "fail charset-glyphs-mismatch"},
		{"type1 invisible mode 3 still checked", makeT1("Type1", "/CharSet (/A)", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf 3 Tr (A) Tj ET"), "fail charset-glyphs-missing"},
		{"mmtype1 match", makeT1("MMType1", "/CharSet (/A/B)", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"type1c cff match", makeT1("Type1", "/CharSet (/A/B)", "/FontFile3 7 0 R", pdftest.Stream("/Subtype /Type1C", string(cffProg)), "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"type1c cff missing 31-012", makeT1("Type1", "/CharSet (/A)", "/FontFile3 7 0 R", pdftest.Stream("/Subtype /Type1C", string(cffProg)), "BT /F1 12 Tf (A) Tj ET"), "fail charset-glyphs-missing"},
		{"opentype cff match", makeT1("Type1", "/CharSet (/A/B)", "/FontFile3 7 0 R", pdftest.Stream("/Subtype /OpenType", string(otProg)), "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"opentype cff extra 31-013", makeT1("Type1", "/CharSet (/A/B/Z)", "/FontFile3 7 0 R", pdftest.Stream("/Subtype /OpenType", string(otProg)), "BT /F1 12 Tf (A) Tj ET"), "fail charset-glyphs-extra"},
		{"malformed charset undecided", makeT1("Type1", "/CharSet (A B)", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "undecided charset-malformed"},
		{"wrong type charset undecided", makeT1("Type1", "/CharSet [/A /B]", "/FontFile 7 0 R", pdftest.Stream("", string(t1Prog)), "BT /F1 12 Tf (A) Tj ET"), "undecided wrong-type"},
		{"malformed program undecided", makeT1("Type1", "/CharSet (/A/B)", "/FontFile 7 0 R", pdftest.Stream("", "not a type1 font"), "BT /F1 12 Tf (A) Tj ET"), "undecided font-program-malformed"},
		{"pfb unsupported program undecided", makeT1("Type1", "/CharSet (/A/B)", "/FontFile 7 0 R", pdftest.Stream("", "\x80\x01\x04\x00\x00\x00%!\r\n\x80\x03"), "BT /F1 12 Tf (A) Tj ET"), "undecided font-program-unsupported"},
		{"not embedded not applicable", makeT1("Type1", "/CharSet (/A)", "", "null", "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := runFontRule(t, tt.pdf, SubsetCharSet)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSubsetCIDSet(t *testing.T) {
	cidCFF := buildCIDCFF([]uint16{1, 2, 5}, []int{500, 600, 650, 700})
	nameCFF := buildNameCFF([]string{"A", "B"}, []int{500, 600, 650}, -1)
	ttProg := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(2048),
		"maxp", sfntMaxp(4),
		"hhea", sfntHhea(4),
		"hmtx", sfntHmtx(1024, 1200, 1300, 1400),
		"post", sfntPostFormat3(),
	)
	otCID := buildSFNT("OTTO",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(4),
		"hhea", sfntHhea(4),
		"hmtx", sfntHmtx(500, 600, 650, 700),
		"CFF ", cidCFF,
	)

	// CIDToGIDMap stream: CID 0 -> GID 0, CID 1 -> GID 1, CID 2 -> GID 0 (absent), CID 3 -> GID 2.
	cidToGID := be16(0, 1, 0, 2)

	makeCID := func(cidSubtype, cidMapEntry, fileEntry, fileStream, cidSetEntry, cidSetStream, content string, extra ...string) []byte {
		font := "<< /Type /Font /Subtype /Type0 /BaseFont /ABCDEF+CID /Encoding /Identity-H /DescendantFonts [6 0 R] >>"
		cidFont := fmt.Sprintf("<< /Type /Font /Subtype /%s /BaseFont /ABCDEF+CID /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> %s /FontDescriptor 7 0 R >>", cidSubtype, cidMapEntry)
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+CID /Flags 4 %s %s >>", fileEntry, cidSetEntry)
		objs := append([]string{cidFont, desc, fileStream, cidSetStream}, extra...)
		return makeFontPDF(content, font, objs...)
	}

	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{
			"cid-keyed cff exact match",
			makeCID("CIDFontType0", "", "/FontFile3 8 0 R", pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2, 5))), "BT /F1 12 Tf <0001> Tj ET"),
			"pass",
		},
		{
			"cid-keyed cff missing 31-014",
			makeCID("CIDFontType0", "", "/FontFile3 8 0 R", pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2))), "BT /F1 12 Tf <0001> Tj ET"),
			"fail cidset-cids-missing",
		},
		{
			"cid-keyed cff extra 31-015",
			makeCID("CIDFontType0", "", "/FontFile3 8 0 R", pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2, 3, 5))), "BT /F1 12 Tf <0001> Tj ET"),
			"fail cidset-cids-extra",
		},
		{
			"cid-keyed cff mismatch",
			makeCID("CIDFontType0", "", "/FontFile3 8 0 R", pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 4))), "BT /F1 12 Tf <0001> Tj ET"),
			"fail cidset-cids-mismatch",
		},
		{
			"name-keyed cff in cidfont match",
			makeCID("CIDFontType0", "", "/FontFile3 8 0 R", pdftest.Stream("/Subtype /CIDFontType0C", string(nameCFF)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2))), "BT /F1 12 Tf <0001> Tj ET"),
			"pass",
		},
		{
			"opentype cid cff match",
			makeCID("CIDFontType0", "", "/FontFile3 8 0 R", pdftest.Stream("/Subtype /OpenType", string(otCID)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2, 5))), "BT /F1 12 Tf <0001> Tj ET"),
			"pass",
		},
		{
			"truetype identity match",
			makeCID("CIDFontType2", "/CIDToGIDMap /Identity", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2, 3))), "BT /F1 12 Tf <0001> Tj ET"),
			"pass",
		},
		{
			"truetype identity omitting cid 0 passes",
			makeCID("CIDFontType2", "/CIDToGIDMap /Identity", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(1, 2, 3))), "BT /F1 12 Tf <0001> Tj ET"),
			"pass",
		},
		{
			"truetype identity extra cid past glyph count fails",
			makeCID("CIDFontType2", "/CIDToGIDMap /Identity", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2, 3, 4))), "BT /F1 12 Tf <0001> Tj ET"),
			"fail cidset-cids-extra",
		},
		{
			"truetype cidtogidmap stream match",
			makeCID("CIDFontType2", "/CIDToGIDMap 10 0 R", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 3))), "BT /F1 12 Tf <0001> Tj ET", pdftest.Stream("", string(cidToGID))),
			"pass",
		},
		{
			"truetype cidtogidmap stream allows bit for cid mapped to gid 0",
			makeCID("CIDFontType2", "/CIDToGIDMap 10 0 R", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2, 3))), "BT /F1 12 Tf <0001> Tj ET", pdftest.Stream("", string(cidToGID))),
			"pass",
		},
		{
			"truetype cidtogidmap stream extra cid past map fails",
			makeCID("CIDFontType2", "/CIDToGIDMap 10 0 R", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 3, 4))), "BT /F1 12 Tf <0001> Tj ET", pdftest.Stream("", string(cidToGID))),
			"fail cidset-cids-extra",
		},
		{
			"no cidset not applicable",
			makeCID("CIDFontType2", "/CIDToGIDMap /Identity", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "", "null", "BT /F1 12 Tf <0001> Tj ET"),
			"not_applicable",
		},
		{
			"invalid cidtogidmap undecided",
			makeCID("CIDFontType2", "/CIDToGIDMap /Other", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1, 2, 3))), "BT /F1 12 Tf <0001> Tj ET"),
			"undecided cidtogidmap-invalid",
		},
		{
			"odd length cidtogidmap stream undecided",
			makeCID("CIDFontType2", "/CIDToGIDMap 10 0 R", "/FontFile2 8 0 R", pdftest.Stream("", string(ttProg)), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1))), "BT /F1 12 Tf <0001> Tj ET", pdftest.Stream("", "\x00\x01\x00")),
			"undecided cidtogidmap-invalid",
		},
		{
			"malformed font program undecided",
			makeCID("CIDFontType2", "/CIDToGIDMap /Identity", "/FontFile2 8 0 R", pdftest.Stream("", "bad sfnt"), "/CIDSet 9 0 R", pdftest.Stream("", string(cidSetBits(0, 1))), "BT /F1 12 Tf <0001> Tj ET"),
			"undecided font-program-malformed",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := runFontRule(t, tt.pdf, SubsetCIDSet)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGlyphWidths(t *testing.T) {
	// TrueType: upem=2048; A (gid 1) advance=1024 -> 500.0; B (gid 2) advance=1235 -> 603.02734375.
	ttProg := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(2048),
		"maxp", sfntMaxp(3),
		"hhea", sfntHhea(3),
		"hmtx", sfntHmtx(1024, 1024, 1235),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1, 'B': 2})}),
		"post", sfntPostFormat3(),
	)
	// Type 1 with custom FontMatrix [0.002 0 0 0.002 0 0]: advance 300 -> width1000 = 600.
	t1Scaled := buildType1("/FontMatrix [0.002 0 0 0.002 0 0] readonly def", "", map[string]int{".notdef": 250, "A": 300}, "")
	t1Unsup := buildType1("", "", map[string]int{".notdef": 500, "A": 600}, "A")
	t1NoMatrix := buildType1("% no matrix", "", map[string]int{".notdef": 500, "A": 600}, "")
	cffUnsup := buildNameCFF([]string{"A"}, []int{500, 600}, 1)
	cidCFF := buildCIDCFF([]uint16{1, 2}, []int{500, 600, 750})

	makeTT := func(widths, descExtra, content string) []byte {
		font := fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /Test /Encoding /WinAnsiEncoding %s /FontDescriptor 6 0 R >>", widths)
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /Test /Flags 32 %s /FontFile2 7 0 R >>", descExtra)
		return makeFontPDF(content, font, desc, pdftest.Stream("", string(ttProg)))
	}
	makeT1 := func(widths string, prog []byte, content string) []byte {
		font := fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /Test /Encoding /WinAnsiEncoding %s /FontDescriptor 6 0 R >>", widths)
		desc := "<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile 7 0 R >>"
		return makeFontPDF(content, font, desc, pdftest.Stream("", string(prog)))
	}
	makeCID := func(encoding, cidEntries string, prog []byte, fileEntry, content string) []byte {
		font := fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding %s /DescendantFonts [6 0 R] >>", encoding)
		cidFont := fmt.Sprintf("<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> %s /FontDescriptor 7 0 R >>", cidEntries)
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /Test /Flags 4 %s >>", fileEntry)
		return makeFontPDF(content, font, cidFont, desc, pdftest.Stream("/Subtype /CIDFontType0C", string(prog)))
	}

	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{"truetype exact match", makeTT("/FirstChar 65 /LastChar 66 /Widths [500 603]", "", "BT /F1 12 Tf (AB) Tj ET"), "pass"},
		{"truetype tolerance boundary exactly 1.0 passes", makeTT("/FirstChar 65 /LastChar 66 /Widths [501 603]", "", "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"truetype tolerance 1.01 fails", makeTT("/FirstChar 65 /LastChar 66 /Widths [501.01 603]", "", "BT /F1 12 Tf (A) Tj ET"), "fail glyph-width-mismatch"},
		{"truetype diff 2 fails", makeTT("/FirstChar 65 /LastChar 66 /Widths [502 603]", "", "BT /F1 12 Tf (A) Tj ET"), "fail glyph-width-mismatch"},
		{"truetype mismatch only on unshown glyph passes", makeTT("/FirstChar 65 /LastChar 66 /Widths [500 900]", "", "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"truetype mismatch only in invisible mode 3 passes", makeTT("/FirstChar 65 /LastChar 66 /Widths [500 900]", "", "BT /F1 12 Tf 0 Tr (A) Tj 3 Tr (B) Tj ET"), "pass"},
		{"truetype font only in mode 3 not applicable", makeTT("/FirstChar 65 /LastChar 66 /Widths [900 900]", "", "BT /F1 12 Tf 3 Tr (AB) Tj ET"), "not_applicable"},
		{"truetype MissingWidth matches", makeTT("/FirstChar 66 /LastChar 66 /Widths [603]", "/MissingWidth 500", "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"truetype MissingWidth mismatch fails", makeTT("/FirstChar 66 /LastChar 66 /Widths [603]", "/MissingWidth 450", "BT /F1 12 Tf (A) Tj ET"), "fail glyph-width-mismatch"},
		{"type1 scaled FontMatrix matches", makeT1("/FirstChar 65 /LastChar 65 /Widths [600]", t1Scaled, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"type1 scaled FontMatrix mismatch fails", makeT1("/FirstChar 65 /LastChar 65 /Widths [300]", t1Scaled, "BT /F1 12 Tf (A) Tj ET"), "fail glyph-width-mismatch"},
		{"type1 unsupported subr before width undecided", makeT1("/FirstChar 65 /LastChar 65 /Widths [600]", t1Unsup, "BT /F1 12 Tf (A) Tj ET"), "undecided font-program-unsupported"},
		{"type1 missing FontMatrix undecided", makeT1("/FirstChar 65 /LastChar 65 /Widths [600]", t1NoMatrix, "BT /F1 12 Tf (A) Tj ET"), "undecided font-matrix-missing"},
		{
			"cff type2 arithmetic before width undecided",
			makeFontPDF("BT /F1 12 Tf (A) Tj ET",
				"<< /Type /Font /Subtype /Type1 /BaseFont /Test /Encoding /WinAnsiEncoding /FirstChar 65 /LastChar 65 /Widths [600] /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile3 7 0 R >>",
				pdftest.Stream("/Subtype /Type1C", string(cffUnsup)),
			),
			"undecided font-program-unsupported",
		},
		{"cidfont W format 1 and 2 match", makeCID("/Identity-H", "/DW 1000 /W [1 [600] 2 2 750]", cidCFF, "/FontFile3 8 0 R", "BT /F1 12 Tf <00010002> Tj ET"), "pass"},
		{"cidfont W mismatch fails", makeCID("/Identity-H", "/DW 1000 /W [1 [580] 2 2 750]", cidCFF, "/FontFile3 8 0 R", "BT /F1 12 Tf <0001> Tj ET"), "fail glyph-width-mismatch"},
		{"cidfont DW mismatch fails", makeCID("/Identity-H", "/DW 1000", cidCFF, "/FontFile3 8 0 R", "BT /F1 12 Tf <0001> Tj ET"), "fail glyph-width-mismatch"},
		{"cidfont vertical Identity-V undecided", makeCID("/Identity-V", "/DW 1000 /W [1 [600]]", cidCFF, "/FontFile3 8 0 R", "BT /F1 12 Tf <0001> Tj ET"), "undecided vertical-writing-mode-unsupported"},
		{"cidfont predefined non-identity cmap undecided", makeCID("/UniJIS-UCS2-H", "/DW 1000", cidCFF, "/FontFile3 8 0 R", "BT /F1 12 Tf <0001> Tj ET"), "undecided text-codes-unread"},
		{
			"type3 font not applicable",
			makeFontPDF("BT /F1 12 Tf (A) Tj ET",
				"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /A 6 0 R >> /Encoding << /Type /Encoding /Differences [65 /A] >> /FirstChar 65 /LastChar 65 /Widths [500] >>",
				pdftest.Stream("", "500 0 d0"),
			),
			"not_applicable",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := runFontRule(t, tt.pdf, GlyphWidths)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNoNotdefGlyph(t *testing.T) {
	ttNonSym := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(2048),
		"maxp", sfntMaxp(3),
		"hhea", sfntHhea(3),
		"hmtx", sfntHmtx(1024, 1024, 1024),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1})}),
		"post", sfntPostFormat2([]int{0, 36, 258}, "customglyph"),
	)
	ttSym := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(2048),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(1024, 1024),
		"cmap", sfntCMap(cmapRec{3, 0, cmapFormat4(map[int]int{0xF041: 1})}),
		"post", sfntPostFormat3(),
	)
	ttMac := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(2048),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(1024, 1024),
		"cmap", sfntCMap(cmapRec{1, 0, cmapFormat6('A', 1)}),
		"post", sfntPostFormat3(),
	)
	t1Prog := buildType1("", "", map[string]int{".notdef": 500, "A": 600}, "")
	cidCFF := buildCIDCFF([]uint16{1, 2}, []int{500, 600, 650})
	embCMap := "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 begincidchar <41> 1 endcidchar endcmap"

	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{
			"truetype mapped glyph passes",
			makeFontPDF("BT /F1 12 Tf (A) Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(ttNonSym)),
			),
			"pass",
		},
		{
			"truetype post fallback passes",
			makeFontPDF("BT /F1 12 Tf (B) Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Test /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [66 /customglyph] >> /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(ttNonSym)),
			),
			"pass",
		},
		{
			"truetype unmapped glyph fails",
			makeFontPDF("BT /F1 12 Tf (B) Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(ttNonSym)),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"truetype macroman 1,0 mapped passes",
			makeFontPDF("BT /F1 12 Tf (A) Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Test /Encoding /MacRomanEncoding /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(ttMac)),
			),
			"pass",
		},
		{
			"truetype macroman 1,0 unmapped fails",
			makeFontPDF("BT /F1 12 Tf (B) Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Test /Encoding /MacRomanEncoding /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(ttMac)),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"truetype symbolic 3,0 passes",
			makeFontPDF("BT /F1 12 Tf (A) Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /SymTest /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /SymTest /Flags 4 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(ttSym)),
			),
			"pass",
		},
		{
			"truetype symbolic unmapped fails",
			makeFontPDF("BT /F1 12 Tf (B) Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /SymTest /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /SymTest /Flags 4 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(ttSym)),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"type1 missing glyph from charstrings fails",
			makeFontPDF("BT /F1 12 Tf (B) Tj ET",
				"<< /Type /Font /Subtype /Type1 /BaseFont /Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile 7 0 R >>",
				pdftest.Stream("", string(t1Prog)),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"cidfont cid 0 visible fails",
			makeFontPDF("BT /F1 12 Tf <00010000> Tj ET",
				"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 7 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile3 8 0 R >>",
				pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"cidfont cid 0 invisible mode 3 still fails",
			makeFontPDF("BT /F1 12 Tf 3 Tr <0000> Tj ET",
				"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 7 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile3 8 0 R >>",
				pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"cidfont cid 0 inside ActualText still fails",
			makeFontPDF("/Span << /ActualText (x) >> BDC BT /F1 12 Tf <0000> Tj ET EMC",
				"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 7 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile3 8 0 R >>",
				pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"cidfont embedded cmap mapped passes",
			makeFontPDF("BT /F1 12 Tf <41> Tj ET",
				"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding 9 0 R /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 7 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile3 8 0 R >>",
				pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)),
				pdftest.Stream("/Type /CMap /CMapName /Custom-H", embCMap),
			),
			"pass",
		},
		{
			"cidfont embedded cmap unmapped code falls back to cid 0 and fails",
			makeFontPDF("BT /F1 12 Tf <42> Tj ET",
				"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding 9 0 R /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 7 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile3 8 0 R >>",
				pdftest.Stream("/Subtype /CIDFontType0C", string(cidCFF)),
				pdftest.Stream("/Type /CMap /CMapName /Custom-H", embCMap),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"type3 unencoded code fails",
			makeFontPDF("BT /F1 12 Tf (B) Tj ET",
				"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /A 6 0 R >> /Encoding << /Type /Encoding /Differences [65 /A] >> >>",
				pdftest.Stream("", "500 0 d0"),
			),
			"fail notdef-glyph-referenced",
		},
		{
			"standard 14 helvetica in mode 3 passes",
			makeFontPDF("BT /F1 12 Tf 3 Tr (Hello) Tj ET",
				"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			),
			"pass",
		},
		{
			"non-embedded custom font undecided",
			makeFontPDF("BT /F1 12 Tf (A) Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Custom /Encoding /WinAnsiEncoding /FontDescriptor << /Type /FontDescriptor /FontName /Custom /Flags 32 >> >>",
			),
			"undecided font-program-missing",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := runFontRule(t, tt.pdf, NoNotdefGlyph)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func flateCompress(t *testing.T, raw []byte) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// TrueType (1,0) cmap lookups must use Mac OS Roman (ISO 32000-1 Table 115),
// covering all 16 differences from PDF MacRomanEncoding (15 added characters plus
// Euro replacing currency at 0xDB).
func TestTrueTypeMacOSRomanTable115(t *testing.T) {
	diffs := []struct {
		macCode int
		name    string
	}{
		{0xAD, "notequal"},
		{0xB0, "infinity"},
		{0xB2, "lessequal"},
		{0xB3, "greaterequal"},
		{0xB6, "partialdiff"},
		{0xB7, "summation"},
		{0xB8, "product"},
		{0xB9, "pi"},
		{0xBA, "integral"},
		{0xBD, "Omega"},
		{0xC3, "radical"},
		{0xC5, "approxequal"},
		{0xC6, "Delta"},
		{0xD7, "lozenge"},
		{0xDB, "Euro"},
		{0xF0, "apple"},
	}
	for _, tt := range diffs {
		t.Run(tt.name, func(t *testing.T) {
			sfnt := buildSFNT("\x00\x01\x00\x00",
				"head", sfntHead(1000),
				"maxp", sfntMaxp(2),
				"hhea", sfntHhea(2),
				"hmtx", sfntHmtx(500, 600),
				"cmap", sfntCMap(cmapRec{1, 0, cmapFormat6(tt.macCode, 1)}),
				"post", sfntPostFormat3(),
			)
			pdfBytes := makeFontPDF("BT /F1 12 Tf (A) Tj ET",
				fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /Test /FirstChar 65 /LastChar 65 /Widths [600] /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /%s] >> /FontDescriptor 6 0 R >>", tt.name),
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(sfnt)),
			)
			if got, _ := runFontRule(t, pdfBytes, NoNotdefGlyph); got != "pass" {
				t.Errorf("NoNotdefGlyph(%s): got %q, want pass", tt.name, got)
			}
			if got, _ := runFontRule(t, pdfBytes, GlyphWidths); got != "pass" {
				t.Errorf("GlyphWidths(%s): got %q, want pass", tt.name, got)
			}
		})
	}

	// WinAnsi 0x80 (Euro) maps to Mac OS Roman 219.
	// WinAnsi 0xA4 (currency) has no Mac OS Roman equivalent and yields .notdef.
	sfnt219 := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 600),
		"cmap", sfntCMap(cmapRec{1, 0, cmapFormat6(219, 1)}),
		"post", sfntPostFormat3(),
	)
	euroPDF := makeFontPDF("BT /F1 12 Tf <80> Tj ET",
		"<< /Type /Font /Subtype /TrueType /BaseFont /Test /FirstChar 128 /LastChar 128 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
		pdftest.Stream("", string(sfnt219)),
	)
	if got, _ := runFontRule(t, euroPDF, NoNotdefGlyph); got != "pass" {
		t.Errorf("WinAnsi Euro 0x80 NoNotdefGlyph: got %q, want pass", got)
	}
	if got, _ := runFontRule(t, euroPDF, GlyphWidths); got != "pass" {
		t.Errorf("WinAnsi Euro 0x80 GlyphWidths: got %q, want pass", got)
	}
	currencyPDF := makeFontPDF("BT /F1 12 Tf <A4> Tj ET",
		"<< /Type /Font /Subtype /TrueType /BaseFont /Test /FirstChar 164 /LastChar 164 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
		pdftest.Stream("", string(sfnt219)),
	)
	if got, _ := runFontRule(t, currencyPDF, NoNotdefGlyph); got != "fail notdef-glyph-referenced" {
		t.Errorf("WinAnsi currency 0xA4 NoNotdefGlyph: got %q, want fail notdef-glyph-referenced", got)
	}
}

// Contradictory or silent ISO 32000-1 9.6.6.4 TrueType lookup cases must
// return undecided with named reasons rather than guessing.
func TestTrueTypeContradictoryAndSilentCasesUndecided(t *testing.T) {
	sfnt10 := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 600),
		"cmap", sfntCMap(cmapRec{1, 0, cmapFormat6(0x92, 1)}),
		"post", sfntPostFormat3(),
	)
	sfnt31 := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 600),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{0x0092: 1, 0x2019: 1})}),
		"post", sfntPostFormat3(),
	)
	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{
			"non-symbolic without Encoding",
			makeFontPDF("BT /F1 12 Tf <92> Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Test /FirstChar 0 /LastChar 255 /Widths ["+strings.Repeat("600 ", 256)+"] /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(sfnt10)),
			),
			"undecided " + facts.WhyTrueTypeEncodingMissing,
		},
		{
			"symbolic with WinAnsiEncoding and (3,1) cmap",
			makeFontPDF("BT /F1 12 Tf <92> Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Test /FirstChar 0 /LastChar 255 /Widths ["+strings.Repeat("600 ", 256)+"] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(sfnt31)),
			),
			"undecided " + facts.WhySymbolicEncodingConflict,
		},
		{
			"symbolic without Encoding and single (3,1) cmap",
			makeFontPDF("BT /F1 12 Tf <92> Tj ET",
				"<< /Type /Font /Subtype /TrueType /BaseFont /Test /FirstChar 0 /LastChar 255 /Widths ["+strings.Repeat("600 ", 256)+"] /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(sfnt31)),
			),
			"undecided " + facts.WhyTrueTypeCMapMissing,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := runFontRule(t, tt.pdf, NoNotdefGlyph); got != tt.want {
				t.Errorf("NoNotdefGlyph: got %q, want %q", got, tt.want)
			}
			if got, _ := runFontRule(t, tt.pdf, GlyphWidths); got != tt.want {
				t.Errorf("GlyphWidths: got %q, want %q", got, tt.want)
			}
		})
	}
}

// Safety tests covering stream limits, uncertain ("maybe painted") usage,
// content gaps, unread codes, out-of-range glyph IDs beyond maxp, multiple font
// programs, and text rendering mode 7 (visible) vs mode 3 (invisible).
func TestFontProgramSafetyMutations(t *testing.T) {
	t1Prog := buildType1("", "", map[string]int{".notdef": 500, "A": 600}, "")
	sfnt := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 600),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1})}),
		"post", sfntPostFormat3(),
	)

	// Oversized CIDSet (>64 KiB) and oversized FontFile (>64 MiB) report
	// explicit limit reasons (not generic unreadable).
	t.Run("oversized CIDSet reports cidset-limit", func(t *testing.T) {
		oversizedCIDSet := flateCompress(t, make([]byte, 70<<10))
		pdfBytes := makeFontPDF("BT /F1 12 Tf <0001> Tj ET",
			"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /CIDToGIDMap /Identity /FontDescriptor 7 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 4 /CIDSet 8 0 R /FontFile2 9 0 R >>",
			pdftest.Stream("/Filter /FlateDecode", oversizedCIDSet),
			pdftest.Stream("", string(sfnt)),
		)
		if got, _ := runFontRule(t, pdfBytes, SubsetCIDSet); got != "undecided "+facts.WhyCIDSetLimit {
			t.Errorf("got %q, want undecided %s", got, facts.WhyCIDSetLimit)
		}
	})

	t.Run("oversized FontFile reports font-program-limit", func(t *testing.T) {
		// Double-Flate compresses 65 MiB of zeros into ~1 KB.
		inner := flateCompress(t, make([]byte, 65<<20))
		outer := flateCompress(t, []byte(inner))
		pdfBytes := makeFontPDF("BT /F1 12 Tf (A) Tj ET",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Test /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile 7 0 R >>",
			pdftest.Stream("/Filter [/FlateDecode /FlateDecode]", outer),
		)
		if got, _ := runFontRule(t, pdfBytes, GlyphWidths); got != "undecided "+facts.WhyProgramLimit {
			t.Errorf("GlyphWidths: got %q, want undecided %s", got, facts.WhyProgramLimit)
		}
		if got, _ := runFontRule(t, pdfBytes, NoNotdefGlyph); got != "undecided "+facts.WhyProgramLimit {
			t.Errorf("NoNotdefGlyph: got %q, want undecided %s", got, facts.WhyProgramLimit)
		}
	})

	// 2. Maybe-painted font (inside a Pattern referenced in page Resources, not
	// proven painted): must return undecided (never definite fail) in widths,
	// .notdef, and CharSet.
	t.Run("maybe-painted pattern produces undecided never fail", func(t *testing.T) {
		objects := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /Page /Parent 2 0 R /Resources << /Pattern << /P1 5 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", "/Pattern cs /P1 scn 0 0 10 10 re f"),
			pdftest.Stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << /Font << /F1 6 0 R >> >>", "BT /F1 12 Tf (AB) Tj ET"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Test /FirstChar 65 /LastChar 65 /Widths [999] /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 32 /CharSet (/B) /FontFile 8 0 R >>",
			pdftest.Stream("", string(t1Prog)),
		}
		pdfBytes := pdftest.Serialize(objects)
		if got, _ := runFontRule(t, pdfBytes, GlyphWidths); got != "undecided "+facts.WhyFontUse {
			t.Errorf("GlyphWidths: got %q, want undecided %s", got, facts.WhyFontUse)
		}
		if got, _ := runFontRule(t, pdfBytes, NoNotdefGlyph); got != "undecided "+facts.WhyFontUse {
			t.Errorf("NoNotdefGlyph: got %q, want undecided %s", got, facts.WhyFontUse)
		}
		if got, _ := runFontRule(t, pdfBytes, SubsetCharSet); got != "undecided "+facts.WhyFontUse {
			t.Errorf("SubsetCharSet: got %q, want undecided %s", got, facts.WhyFontUse)
		}
	})

	// 3. Content gap (unreadable page content stream) produces undecided in widths,
	// .notdef, and CharSet.
	t.Run("content gap produces undecided", func(t *testing.T) {
		objects := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("/Filter /FlateDecode", "not valid deflate bytes"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Test /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 32 /CharSet (/A) /FontFile 7 0 R >>",
			pdftest.Stream("", string(t1Prog)),
		}
		pdfBytes := pdftest.Serialize(objects)
		for _, tc := range []struct {
			name string
			fn   func(context.Context, *facts.Document) (rule.Result, error)
		}{
			{"GlyphWidths", GlyphWidths},
			{"NoNotdefGlyph", NoNotdefGlyph},
			{"SubsetCharSet", SubsetCharSet},
		} {
			got, _ := runFontRule(t, pdfBytes, tc.fn)
			if !strings.HasPrefix(got, "undecided ") {
				t.Errorf("%s: got %q, want undecided", tc.name, got)
			}
		}
	})

	// 4. Unread codes (composite font with unreadable Encoding CMap) produces
	// undecided in NoNotdefGlyph (never pass).
	t.Run("unread codes produce undecided in notdef", func(t *testing.T) {
		pdfBytes := makeFontPDF("BT /F1 12 Tf <0001> Tj ET",
			"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding 8 0 R /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /CIDToGIDMap /Identity /FontDescriptor 7 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile2 9 0 R >>",
			pdftest.Stream("/Type /CMap /Filter /FlateDecode", "broken cmap stream"),
			pdftest.Stream("", string(sfnt)),
		)
		got, _ := runFontRule(t, pdfBytes, NoNotdefGlyph)
		if !strings.HasPrefix(got, "undecided ") {
			t.Errorf("NoNotdefGlyph with unreadable CMap: got %q, want undecided", got)
		}
	})

	// 5. Glyph ID beyond maxp (>= numGlyphs) is treated as .notdef and fails NoNotdefGlyph.
	t.Run("glyph ID beyond maxp fails notdef", func(t *testing.T) {
		sfntBadGID := buildSFNT("\x00\x01\x00\x00",
			"head", sfntHead(1000),
			"maxp", sfntMaxp(2), // valid GIDs are 0 and 1
			"hhea", sfntHhea(2),
			"hmtx", sfntHmtx(500, 600),
			"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 5})}), // GID 5 >= numGlyphs(2)
			"post", sfntPostFormat3(),
		)
		pdfBytes := makeFontPDF("BT /F1 12 Tf (A) Tj ET",
			"<< /Type /Font /Subtype /TrueType /BaseFont /Test /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile2 7 0 R >>",
			pdftest.Stream("", string(sfntBadGID)),
		)
		if got, _ := runFontRule(t, pdfBytes, NoNotdefGlyph); got != "fail notdef-glyph-referenced" {
			t.Errorf("TrueType GID>=maxp: got %q, want fail notdef-glyph-referenced", got)
		}
		// Same via CIDFontType2 CIDToGIDMap stream pointing past maxp.
		cidPDF := makeFontPDF("BT /F1 12 Tf <0001> Tj ET",
			"<< /Type /Font /Subtype /Type0 /BaseFont /Test /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Test /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /CIDToGIDMap 8 0 R /FontDescriptor 7 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 4 /FontFile2 9 0 R >>",
			pdftest.Stream("", string(be16(0, 5))),
			pdftest.Stream("", string(sfnt)),
		)
		if got, _ := runFontRule(t, cidPDF, NoNotdefGlyph); got != "fail notdef-glyph-referenced" {
			t.Errorf("CIDFontType2 GID>=maxp: got %q, want fail notdef-glyph-referenced", got)
		}
	})

	// 6. Multiple font programs (FontFile + FontFile3 both valid for Type1) produce
	// undecided multiple-font-programs rather than accepting either one.
	t.Run("multiple font programs produce undecided", func(t *testing.T) {
		cffProg := buildNameCFF([]string{"A"}, []int{500, 600}, -1)
		pdfBytes := makeFontPDF("BT /F1 12 Tf (A) Tj ET",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Test /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 32 /CharSet (/A) /FontFile 7 0 R /FontFile3 8 0 R >>",
			pdftest.Stream("", string(t1Prog)),
			pdftest.Stream("/Subtype /Type1C", string(cffProg)),
		)
		for _, tc := range []struct {
			name string
			fn   func(context.Context, *facts.Document) (rule.Result, error)
		}{
			{"GlyphWidths", GlyphWidths},
			{"NoNotdefGlyph", NoNotdefGlyph},
			{"SubsetCharSet", SubsetCharSet},
		} {
			if got, _ := runFontRule(t, pdfBytes, tc.fn); got != "undecided "+facts.WhyMultiplePrograms {
				t.Errorf("%s: got %q, want undecided %s", tc.name, got, facts.WhyMultiplePrograms)
			}
		}
	})

	// 7. Text rendering mode 7 (clipping path / visible) is checked by widths,
	// whereas mode 3 (invisible) is exempt from widths but still checked by .notdef.
	t.Run("rendering mode 7 visible vs mode 3 invisible", func(t *testing.T) {
		mode7WrongWidth := makeFontPDF("BT /F1 12 Tf 7 Tr (A) Tj ET",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Test /FirstChar 65 /LastChar 65 /Widths [900] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile 7 0 R >>",
			pdftest.Stream("", string(t1Prog)),
		)
		if got, _ := runFontRule(t, mode7WrongWidth, GlyphWidths); got != "fail glyph-width-mismatch" {
			t.Errorf("mode 7 GlyphWidths: got %q, want fail glyph-width-mismatch", got)
		}
		mode3WrongWidthAndNotdef := makeFontPDF("BT /F1 12 Tf 3 Tr (B) Tj ET",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Test /FirstChar 65 /LastChar 66 /Widths [900 900] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /Test /Flags 32 /FontFile 7 0 R >>",
			pdftest.Stream("", string(t1Prog)),
		)
		if got, _ := runFontRule(t, mode3WrongWidthAndNotdef, GlyphWidths); got != "not_applicable" {
			t.Errorf("mode 3 GlyphWidths: got %q, want not_applicable", got)
		}
		if got, _ := runFontRule(t, mode3WrongWidthAndNotdef, NoNotdefGlyph); got != "fail notdef-glyph-referenced" {
			t.Errorf("mode 3 NoNotdefGlyph: got %q, want fail notdef-glyph-referenced", got)
		}
	})
}

// Regression test for cross-font OpenType CFF cache contamination and shared-program
// cache key isolation (CharSet and CIDToGIDMap).
func TestSharedProgramCacheIsolation(t *testing.T) {
	// TrueType-only OpenType SFNT (no CFF table): glyph 1 ('A') has width 600; 'B' is unmapped.
	ttOnlyOT := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 600),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1})}),
		"post", sfntPostFormat3(),
	)

	// Order 1: Type1 font first, TrueType font second (sharing descriptor + OpenType stream).
	// Order 2: TrueType font first, Type1 font second.
	// In both orders, the Type1 font fails CFF extraction (undecided), while the TrueType
	// font must still read the SFNT cleanly and report definite fail for bad width / .notdef.
	for _, tc := range []struct {
		name    string
		content string
		f1, f2  string
	}{
		{
			"Type1 before TrueType",
			"BT /F1 12 Tf (A) Tj /F2 12 Tf (AB) Tj ET",
			"<< /Type /Font /Subtype /Type1 /BaseFont /T1 /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
			"<< /Type /Font /Subtype /TrueType /BaseFont /TT /FirstChar 65 /LastChar 66 /Widths [900 600] /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
		},
		{
			"TrueType before Type1",
			"BT /F1 12 Tf (AB) Tj /F2 12 Tf (A) Tj ET",
			"<< /Type /Font /Subtype /TrueType /BaseFont /TT /FirstChar 65 /LastChar 66 /Widths [900 600] /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /T1 /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
		},
	} {
		t.Run("OpenType shared stream "+tc.name, func(t *testing.T) {
			pdfBytes := pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
				"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> /Contents 4 0 R >>",
				pdftest.Stream("", tc.content),
				tc.f1,
				tc.f2,
				"<< /Type /FontDescriptor /FontName /Shared /Flags 32 /FontFile3 8 0 R >>",
				pdftest.Stream("/Subtype /OpenType", string(ttOnlyOT)),
			})
			checkBoth := func(label string, fn func(context.Context, *facts.Document) (rule.Result, error), wantFailCode string) {
				t.Helper()
				_, res := runFontRule(t, pdfBytes, fn)
				if res.Outcome != rule.OutcomeFail || res.Counts.Failed != 1 {
					t.Fatalf("%s: outcome=%s counts=%+v, want fail (1 failed)", label, res.Outcome, res.Counts)
				}
				sawFail, sawUndecided := false, false
				for _, f := range res.Findings {
					if f.Outcome == rule.OutcomeFail && f.Code == wantFailCode {
						sawFail = true
					}
					if f.Outcome == rule.OutcomeUndecided && f.Code == facts.WhyProgramMalformed {
						sawUndecided = true
					}
				}
				if !sawFail || !sawUndecided {
					t.Errorf("%s: findings=%+v, want both fail(%s) and undecided(%s)", label, res.Findings, wantFailCode, facts.WhyProgramMalformed)
				}
			}
			checkBoth("GlyphWidths", GlyphWidths, "glyph-width-mismatch")
			checkBoth("NoNotdefGlyph", NoNotdefGlyph, "notdef-glyph-referenced")
		})
	}

	// Two Type1 fonts sharing one FontFile stream but with different CharSet strings:
	// one passes, the other fails charset-glyphs-extra.
	t.Run("shared FontFile with distinct CharSet objects", func(t *testing.T) {
		t1Prog := buildType1("", "", map[string]int{".notdef": 500, "A": 600}, "")
		pdfBytes := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", "BT /F1 12 Tf (A) Tj /F2 12 Tf (A) Tj ET"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Good /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Bad /Encoding /WinAnsiEncoding /FontDescriptor 8 0 R >>",
			"<< /Type /FontDescriptor /FontName /Good /Flags 32 /CharSet 9 0 R /FontFile 11 0 R >>",
			"<< /Type /FontDescriptor /FontName /Bad /Flags 32 /CharSet 10 0 R /FontFile 11 0 R >>",
			"(/A)",
			"(/A/B)",
			pdftest.Stream("", string(t1Prog)),
		})
		if got, res := runFontRule(t, pdfBytes, SubsetCharSet); got != "fail charset-glyphs-extra" || res.Counts.Passed != 1 || res.Counts.Failed != 1 {
			t.Errorf("SubsetCharSet: got %q counts=%+v, want fail (1 pass, 1 fail)", got, res.Counts)
		}
	})

	// Two CIDFontType2 fonts sharing one FontFile2 and one CIDSet stream but with
	// different CIDToGIDMap streams: one passes, the other fails cidset-cids-extra.
	t.Run("shared FontFile2 and CIDSet with distinct CIDToGIDMap streams", func(t *testing.T) {
		sfnt := buildSFNT("\x00\x01\x00\x00",
			"head", sfntHead(1000),
			"maxp", sfntMaxp(3),
			"hhea", sfntHhea(3),
			"hmtx", sfntHmtx(500, 600, 600),
			"post", sfntPostFormat3(),
		)
		pdfBytes := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> /Contents 4 0 R >>",
			pdftest.Stream("", "BT /F1 12 Tf <0001> Tj /F2 12 Tf <0001> Tj ET"),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Good /Encoding /Identity-H /DescendantFonts [7 0 R] >>",
			"<< /Type /Font /Subtype /Type0 /BaseFont /Bad /Encoding /Identity-H /DescendantFonts [8 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Good /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /CIDToGIDMap 9 0 R /FontDescriptor 11 0 R >>",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Bad /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /CIDToGIDMap 10 0 R /FontDescriptor 11 0 R >>",
			pdftest.Stream("", string(be16(0, 1, 2))), // CIDs 0, 1, 2 valid -> matches CIDSet {0, 1, 2}
			pdftest.Stream("", string(be16(0, 1))),    // only CIDs 0, 1 valid -> CID 2 in CIDSet is extra
			"<< /Type /FontDescriptor /FontName /Shared /Flags 4 /CIDSet 12 0 R /FontFile2 13 0 R >>",
			pdftest.Stream("", string(cidSetBits(0, 1, 2))),
			pdftest.Stream("", string(sfnt)),
		})
		if got, res := runFontRule(t, pdfBytes, SubsetCIDSet); got != "fail cidset-cids-extra" || res.Counts.Passed != 1 || res.Counts.Failed != 1 {
			t.Errorf("SubsetCIDSet: got %q counts=%+v, want fail (1 pass, 1 fail)", got, res.Counts)
		}
	})
}
