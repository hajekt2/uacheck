package facts

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/fontprog"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestParseCharSet(t *testing.T) {
	for _, tt := range []struct {
		name    string
		input   string
		want    []string
		wantWhy string
	}{
		{"empty", "", nil, ""},
		{"whitespace only", " \t\r\n ", nil, ""},
		{"compact", "/A/B/space/period", []string{"A", "B", "space", "period"}, ""},
		{"spaced and deduped", " /A  /B\n/A /C ", []string{"A", "B", "C"}, ""},
		{"hex escape", "/a#20b/c#2Fd", []string{"a b", "c/d"}, ""},
		{"notdef kept", "/.notdef/A", []string{".notdef", "A"}, ""},
		{"missing slash", "A/B", nil, WhyCharSetMalformed},
		{"empty name", "//A", nil, WhyCharSetMalformed},
		{"trailing slash", "/A/", nil, WhyCharSetMalformed},
		{"bad hex escape", "/A#2G", nil, WhyCharSetMalformed},
		{"truncated hex escape", "/A#2", nil, WhyCharSetMalformed},
		{"delimiter inside", "/A(B)", nil, WhyCharSetMalformed},
		{"name too long", "/" + strings.Repeat("a", maxCharSetNameBytes+1), nil, WhyCharSetLimit},
		{"string too long", strings.Repeat("/A", maxCharSetBytes/2+1), nil, WhyCharSetLimit},
	} {
		got, why := ParseCharSet([]byte(tt.input))
		if why != tt.wantWhy || !slices.Equal(got, tt.want) {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tt.name, got, why, tt.want, tt.wantWhy)
		}
	}
}

func TestFontProgramsLargeUniformWRangeAndCancellation(t *testing.T) {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "BT /F1 12 Tf <0001> Tj ET"),
		"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
		"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /DW 1000 /W [0 65535 550 1 [625]] /CIDToGIDMap /Identity /FontDescriptor 7 0 R >>",
		"<< /Type /FontDescriptor /FontName /Sample /Flags 4 /FontBBox [0 0 100 100] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 >>",
	}
	doc, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	progs, err := doc.FontPrograms(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fonts, err := doc.Fonts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(fonts.List) != 1 {
		t.Fatalf("got %d fonts, want 1", len(fonts.List))
	}
	info := progs[fonts.List[0]]
	if info == nil || info.WidthsState != Present {
		t.Fatalf("WidthsState = %v why=%q", info.WidthsState, info.WidthsWhy)
	}
	// Later W entry overrides earlier uniform range for CID 1.
	w1, why := info.PDFWidth(fonts.List[0], ShownCode{Value: 1, Width: 2}, 1)
	if why != "" || w1 != 625 {
		t.Errorf("CID 1 width = (%v, %q), want (625, \"\")", w1, why)
	}
	w2, why := info.PDFWidth(fonts.List[0], ShownCode{Value: 2, Width: 2}, 2)
	if why != "" || w2 != 550 {
		t.Errorf("CID 2 width = (%v, %q), want (550, \"\")", w2, why)
	}
	// Cancelled context returns error on fresh Document.
	doc2, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc2.FontPrograms(ctx); err == nil {
		t.Error("expected error for cancelled context")
	}
}

func TestCIDWidthTablePrecedenceAndLimit(t *testing.T) {
	raw := []CIDWidthRange{
		{First: 0, Last: 100, Uniform: 500},
		{First: 10, Last: 12, Widths: []float64{610, 620, 630}},
		{First: 11, Last: 15, Uniform: 700},
		{First: 12, Last: 13, Widths: []float64{720, 730}},
		// Repeated identical entries collapse cleanly.
		{First: 0, Last: 0, Uniform: 400},
		{First: 0, Last: 0, Uniform: 450},
	}
	steps := pdf.ContentSteps{Left: 1000}
	tbl, why := buildCIDWidthTable(raw, &steps)
	if why != "" {
		t.Fatalf("buildCIDWidthTable why=%q", why)
	}
	for _, tc := range []struct {
		cid  uint16
		want float64
		ok   bool
	}{
		{0, 450, true},
		{1, 500, true},
		{10, 610, true},
		{11, 700, true},
		{12, 720, true},
		{13, 730, true},
		{14, 700, true},
		{15, 700, true},
		{16, 500, true},
		{100, 500, true},
		{101, 0, false},
	} {
		got, ok := tbl.lookup(tc.cid)
		if ok != tc.ok || got != tc.want {
			t.Errorf("cid %d: got (%v, %v), want (%v, %v)", tc.cid, got, ok, tc.want, tc.ok)
		}
	}
	// Tiny step budget must report WhyWidthsLimit.
	tiny := pdf.ContentSteps{Left: 2}
	if _, why := buildCIDWidthTable(raw, &tiny); why != WhyWidthsLimit {
		t.Errorf("tiny budget: got %q, want %q", why, WhyWidthsLimit)
	}
}

func TestFontProgramsBudgetsAndSharing(t *testing.T) {
	// Two Type 1 fonts sharing one CharSet and one FontFile.
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "BT /F1 12 Tf (A) Tj /F2 12 Tf (A) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /A /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /B /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
		"<< /Type /FontDescriptor /FontName /A /Flags 32 /CharSet 8 0 R /FontFile 9 0 R >>",
		"(/A/B/C/D/E)",
		pdftest.Stream("", string(pdftest.ASCIIType1Program())),
	}
	doc, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	fonts, err := doc.Fonts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(fonts.List) != 2 {
		t.Fatalf("got %d fonts, want 2", len(fonts.List))
	}

	// Normal budget: both fonts share the same cached program and CharSet cache key.
	progs, err := doc.readFontPrograms(t.Context(), maxFontProgramTotalBytes, maxFontProgramSteps)
	if err != nil {
		t.Fatal(err)
	}
	i1, i2 := progs[fonts.List[0]], progs[fonts.List[1]]
	k1, ok1 := i1.CharSetCacheKey()
	k2, ok2 := i2.CharSetCacheKey()
	if !ok1 || !ok2 || k1 != k2 {
		t.Errorf("shared CharSet/FontFile did not produce identical cache keys: (%v,%v) vs (%v,%v)", k1, ok1, k2, ok2)
	}

	// Byte budget too small for FontFile -> WhyProgramLimit (not pass or unread).
	tinyBytes, err := doc.readFontPrograms(t.Context(), 10, maxFontProgramSteps)
	if err != nil {
		t.Fatal(err)
	}
	if info := tinyBytes[fonts.List[0]]; info.ProgramState != Unknown || info.ProgramWhy != WhyProgramLimit {
		t.Errorf("tiny byte budget: state=%v why=%q, want Unknown/%q", info.ProgramState, info.ProgramWhy, WhyProgramLimit)
	}

	// Step budget exhausted -> WhyCharSetLimit / WhyWidthsLimit / WhyProgramLimit.
	tinySteps, err := doc.readFontPrograms(t.Context(), maxFontProgramTotalBytes, 1)
	if err != nil {
		t.Fatal(err)
	}
	if info := tinySteps[fonts.List[0]]; info.CharSetState != Unknown || info.CharSetWhy != WhyCharSetLimit {
		t.Errorf("tiny step budget: CharSet state=%v why=%q, want Unknown/%q", info.CharSetState, info.CharSetWhy, WhyCharSetLimit)
	}
}

func TestReadSFNTPostNamesBreaksOnAbsentAndHonorsBudgetAndContext(t *testing.T) {
	// Build a minimal SFNT declaring 65,535 glyphs with a format-1 post table
	// (only glyphs 0..257 have Mac glyph names; glyph 258+ return ErrAbsent).
	head := make([]byte, 54)
	binary.BigEndian.PutUint16(head[18:], 1000)
	maxp := make([]byte, 6)
	binary.BigEndian.PutUint32(maxp[0:], 0x00005000)
	binary.BigEndian.PutUint16(maxp[4:], 65535)
	post := make([]byte, 32)
	binary.BigEndian.PutUint32(post[0:], 0x00010000) // format 1.0

	tables := []struct {
		tag  string
		data []byte
	}{{"head", head}, {"maxp", maxp}, {"post", post}}
	dir := make([]byte, 0, 12+16*len(tables))
	dir = append(dir, 0, 1, 0, 0)
	dir = binary.BigEndian.AppendUint16(dir, uint16(len(tables)))
	dir = binary.BigEndian.AppendUint16(dir, 0)
	dir = binary.BigEndian.AppendUint16(dir, 0)
	dir = binary.BigEndian.AppendUint16(dir, 0)
	off := 12 + 16*len(tables)
	var body []byte
	for _, tbl := range tables {
		dir = append(dir, tbl.tag...)
		dir = binary.BigEndian.AppendUint32(dir, 0)
		dir = binary.BigEndian.AppendUint32(dir, uint32(off+len(body)))
		dir = binary.BigEndian.AppendUint32(dir, uint32(len(tbl.data)))
		body = append(body, tbl.data...)
	}
	sfnt, err := fontprog.ParseSFNT(append(dir, body...))
	if err != nil {
		t.Fatal(err)
	}

	// Early break on ErrAbsent: must consume at most 259 glyphs, never 65,535.
	const initialSteps = 10000
	steps := initialSteps
	byName, why, err := readSFNTPostNames(t.Context(), sfnt, &steps)
	if err != nil || why != "" {
		t.Fatalf("readSFNTPostNames: why=%q err=%v", why, err)
	}
	if gid, ok := byName["A"]; !ok || gid != 36 {
		t.Errorf("byName[A] = (%d, %v), want (36, true)", gid, ok)
	}
	spent := initialSteps - steps
	if maxWant := 259 * postGlyphStepCost; spent > maxWant {
		t.Errorf("format-1 post spent %d steps, want <= %d (must break on first ErrAbsent)", spent, maxWant)
	}

	// Exhausting steps returns WhyProgramLimit.
	small := 10 * postGlyphStepCost
	if _, why, err := readSFNTPostNames(t.Context(), sfnt, &small); err != nil || why != WhyProgramLimit || small != 0 {
		t.Errorf("small budget: why=%q err=%v left=%d, want %q/nil/0", why, err, small, WhyProgramLimit)
	}

	// Cancelled context returns context.Canceled immediately.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	steps = initialSteps
	if _, _, err := readSFNTPostNames(ctx, sfnt, &steps); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ctx: err=%v, want context.Canceled", err)
	}
}

func TestOrdinaryDecodeErrorChargesByteBudget(t *testing.T) {
	// Font 1 has a corrupt Flate FontFile stream (ordinary decode error).
	// Font 2 has a valid FontFile stream. With a byte budget equal to the
	// failed-decode floor, font 1's decode error must exhaust bytesLeft so
	// font 2 stops immediately with WhyProgramLimit.
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "BT /F1 12 Tf (A) Tj /F2 12 Tf (A) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Bad /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 7 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Good /FirstChar 65 /LastChar 65 /Widths [600] /Encoding /WinAnsiEncoding /FontDescriptor 9 0 R >>",
		"<< /Type /FontDescriptor /FontName /Bad /Flags 32 /FontFile 8 0 R >>",
		pdftest.Stream("/Filter /FlateDecode", "corrupt deflate bytes"),
		"<< /Type /FontDescriptor /FontName /Good /Flags 32 /FontFile 10 0 R >>",
		pdftest.Stream("", string(pdftest.ASCIIType1Program())),
	}
	doc, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	fonts, err := doc.Fonts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(fonts.List) != 2 {
		t.Fatalf("got %d fonts, want 2", len(fonts.List))
	}
	progs, err := doc.readFontPrograms(t.Context(), minFailedDecodeByteCharge, maxFontProgramSteps)
	if err != nil {
		t.Fatal(err)
	}
	var badInfo, goodInfo *FontProgramInfo
	for _, f := range fonts.List {
		if strings.Contains(f.Name(), "Bad") {
			badInfo = progs[f]
		} else {
			goodInfo = progs[f]
		}
	}
	if badInfo == nil || badInfo.ProgramState != Unknown || badInfo.ProgramWhy != WhyProgramUnreadable {
		t.Errorf("corrupt stream font: state=%v why=%q, want Unknown/%q", badInfo.ProgramState, badInfo.ProgramWhy, WhyProgramUnreadable)
	}
	if goodInfo == nil || goodInfo.ProgramState != Unknown || goodInfo.ProgramWhy != WhyProgramLimit {
		t.Errorf("following font after byte budget drained: state=%v why=%q, want Unknown/%q", goodInfo.ProgramState, goodInfo.ProgramWhy, WhyProgramLimit)
	}
}
