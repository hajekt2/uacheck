package fonts

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func sfntHeadLocFmt(upem, locFmt int) []byte {
	b := sfntHead(upem)
	binary.BigEndian.PutUint16(b[50:], uint16(locFmt))
	return b
}

func sfntWithTables(cmaps []cmapRec, maxpGlyphs int, post []byte) []byte {
	tables := []any{
		"head", sfntHead(1000),
		"maxp", sfntMaxp(maxpGlyphs),
		"hhea", sfntHhea(maxpGlyphs),
		"hmtx", sfntHmtx(slices.Repeat([]int{500}, maxpGlyphs)...),
		"loca", make([]byte, 2*(maxpGlyphs+1)), // valid short loca: every glyph has empty [0:0] outline
		"glyf", []byte{0, 0, 0, 0},
	}
	if cmaps != nil {
		tables = append(tables, "cmap", sfntCMap(cmaps...))
	}
	if post != nil {
		tables = append(tables, "post", post)
	}
	return buildSFNT("\x00\x01\x00\x00", tables...)
}

func sfntCMapBadOffset(platform, encoding int) []byte {
	// Directory claims 1 subtable whose offset points past the end of the cmap table.
	return slices.Concat(be16(0, 1), be16(platform, encoding), be32(9999))
}

func sfntCMapDirOverlap(platform, encoding int) []byte {
	// Two records (dirEnd = 20); record 0 points to offset 12, whose bytes form a
	// valid format-6 subtable (format=6, length=12, language=0, firstCode=0, count=1, gid=1).
	return slices.Concat(
		be16(0, 2),
		be16(platform, encoding), be32(12),
		be16(6, 12), be32(0),
		be16(1, 1),
	)
}

func sfntCMapTwoWithBad30() []byte {
	sub10 := cmapFormat6(65, 1)
	head := slices.Concat(
		be16(0, 2),
		be16(1, 0), be32(4+16),
		be16(3, 0), be32(9999),
	)
	return slices.Concat(head, sub10)
}

func cmapFormat2Valid() []byte {
	// Minimal valid format-2 subtable: format(2) + length(2) + language(2) + subHeaderKeys[256](512) + 1 SubHeader(8) = 526 bytes.
	return slices.Concat(be16(2, 526, 0), make([]byte, 512), make([]byte, 8))
}

func cmapFormat4Raw(segs [][4]uint16, glyphs []uint16) []byte {
	n := len(segs)
	segCountX2 := n * 2
	length := 16 + 8*n + 2*len(glyphs)
	out := be16(4, length, 0, segCountX2, 2, 0, segCountX2-2)
	for _, s := range segs {
		out = append(out, be16(int(s[1]))...) // endCode
	}
	out = append(out, be16(0)...) // reservedPad
	for _, s := range segs {
		out = append(out, be16(int(s[0]))...) // startCode
	}
	for _, s := range segs {
		out = append(out, be16(int(s[2]))...) // idDelta
	}
	for _, s := range segs {
		out = append(out, be16(int(s[3]))...) // idRangeOffset
	}
	for _, g := range glyphs {
		out = append(out, be16(int(g))...)
	}
	return out
}

func cmapFormat12(groups [][3]uint32) []byte {
	length := uint32(16 + 12*len(groups))
	b := slices.Concat(be16(12, 0), be32(int(length), 0, len(groups)))
	for _, g := range groups {
		b = slices.Concat(b, be32(int(g[0]), int(g[1]), int(g[2])))
	}
	return b
}

func makePatternFontPDF(fontObj string, extraObjs ...string) []byte {
	patIdx := 5 + len(extraObjs) + 1
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Resources << /Pattern << /P1 %d 0 R >> >> /Contents 4 0 R >>", patIdx),
		pdftest.Stream("", ""),
		fontObj,
	}
	objs = append(objs, extraObjs...)
	objs = append(objs, pdftest.Stream(
		"/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << /Font << /F1 5 0 R >> >>",
		"BT /F1 12 Tf (A) Tj ET",
	))
	return pdftest.Serialize(objs)
}

func TestUsedGlyphs(t *testing.T) {
	ttGood := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1, 'B': 2})}}, 3, sfntPostFormat3())
	ttMissingB := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	ttOutOfRangeGID := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 5})}}, 2, sfntPostFormat3())
	// 'A' in cmap (3,1), 'B' only in post format 2 (gid 2 -> standard Mac name index 37 = 'B').
	ttPostOnlyB := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 3, sfntPostFormat2([]int{0, 36, 37}))
	ttSym30 := sfntWithTables([]cmapRec{{3, 0, cmapFormat4(map[int]int{0xF041: 1})}}, 2, sfntPostFormat3())
	ttSym10 := sfntWithTables([]cmapRec{{1, 0, cmapFormat6(65, 1)}}, 2, sfntPostFormat3())
	ttSym31Only := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	ttUnsupportedCMap := sfntWithTables([]cmapRec{{3, 1, cmapFormat2Valid()}}, 2, sfntPostFormat3())

	// Outline coverage (loca / glyf) cases for TrueType.
	ttLongLocaValid := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHeadLocFmt(1000, 1),
		"maxp", sfntMaxp(3),
		"hhea", sfntHhea(3),
		"hmtx", sfntHmtx(500, 500, 500),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{' ': 1, 'A': 2})}),
		"loca", be32(0, 0, 0, 8), // gid 1 (' ') is empty [0:0], gid 2 ('A') is [0:8]
		"glyf", make([]byte, 8),
	)
	ttNoGlyf := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 500),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1})}),
		"loca", make([]byte, 6),
	)
	ttNoLoca := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 500),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1})}),
		"glyf", make([]byte, 8),
	)
	ttLocaTooShort := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(3),
		"hhea", sfntHhea(3),
		"hmtx", sfntHmtx(500, 500, 500),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 2})}),
		"loca", make([]byte, 4), // covers only gid 0, not gid 2
		"glyf", make([]byte, 8),
	)
	ttGlyfOutOfBounds := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHeadLocFmt(1000, 1),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 500),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1})}),
		"loca", be32(0, 0, 100), // end=100 exceeds len(glyf)=8
		"glyf", make([]byte, 8),
	)
	ttLocaInverted := buildSFNT("\x00\x01\x00\x00",
		"head", sfntHeadLocFmt(1000, 1),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 500),
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1})}),
		"loca", be32(0, 8, 4), // start=8 > end=4
		"glyf", make([]byte, 8),
	)

	t1Good := buildType1("", "", map[string]int{".notdef": 500, "A": 600}, "")
	t1MissingF := buildType1("", "", map[string]int{".notdef": 500, "A": 600}, "")
	cffMissingF := buildNameCFF([]string{"A"}, []int{500, 600}, -1)
	cidCFF := buildCIDCFF([]uint16{1, 2}, []int{500, 600, 650})
	nameCFF := buildNameCFF([]string{"A"}, []int{500, 600}, -1)

	makeTT := func(flags int, enc string, prog []byte, content string) []byte {
		encPart := ""
		if enc != "" {
			encPart = " /Encoding " + enc
		}
		font := fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Test%s /FontDescriptor 6 0 R >>", encPart)
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags %d /FontFile2 7 0 R >>", flags)
		return makeFontPDF(content, font, desc, pdftest.Stream("", string(prog)))
	}
	makeT1 := func(enc string, fileEntry string, prog []byte, streamDict string, content string) []byte {
		font := fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /ABCDEF+Test /Encoding %s /FontDescriptor 6 0 R >>", enc)
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags 32 %s >>", fileEntry)
		return makeFontPDF(content, font, desc, pdftest.Stream(streamDict, string(prog)))
	}
	makeCID2 := func(cidToGID string, extraStream string, prog []byte, content string) []byte {
		font := "<< /Type /Font /Subtype /Type0 /BaseFont /ABCDEF+CID /Encoding /Identity-H /DescendantFonts [6 0 R] >>"
		cid := fmt.Sprintf("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /ABCDEF+CID /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> %s /FontDescriptor 7 0 R >>", cidToGID)
		desc := "<< /Type /FontDescriptor /FontName /ABCDEF+CID /Flags 4 /FontFile2 8 0 R >>"
		extra := []string{cid, desc, pdftest.Stream("", string(prog))}
		if extraStream != "" {
			extra = append(extra, extraStream)
		}
		return makeFontPDF(content, font, extra...)
	}
	makeCID0 := func(prog []byte, content string) []byte {
		font := "<< /Type /Font /Subtype /Type0 /BaseFont /ABCDEF+CID0 /Encoding /Identity-H /DescendantFonts [6 0 R] >>"
		cid := "<< /Type /Font /Subtype /CIDFontType0 /BaseFont /ABCDEF+CID0 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 7 0 R >>"
		desc := "<< /Type /FontDescriptor /FontName /ABCDEF+CID0 /Flags 4 /FontFile3 8 0 R >>"
		return makeFontPDF(content, font, cid, desc, pdftest.Stream("/Subtype /CIDFontType0C", string(prog)))
	}

	cidMapStream := pdftest.Stream("", string(be16(0, 1, 0))) // CID 0->0, CID 1->1, CID 2->0 (missing)

	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{"tt non-symbolic all glyphs present", makeTT(32, "/WinAnsiEncoding", ttGood, "BT /F1 12 Tf (AB) Tj ET"), "pass"},
		{"tt long loca with empty space outline passes", makeTT(32, "/WinAnsiEncoding", ttLongLocaValid, "BT /F1 12 Tf ( A) Tj ET"), "pass"},
		{"tt missing glyf table undecided", makeTT(32, "/WinAnsiEncoding", ttNoGlyf, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"tt missing loca table undecided", makeTT(32, "/WinAnsiEncoding", ttNoLoca, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"tt loca truncated for gid undecided", makeTT(32, "/WinAnsiEncoding", ttLocaTooShort, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"tt glyf end exceeds table undecided", makeTT(32, "/WinAnsiEncoding", ttGlyfOutOfBounds, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"tt loca start > end undecided", makeTT(32, "/WinAnsiEncoding", ttLocaInverted, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"tt non-symbolic glyph missing", makeTT(32, "/WinAnsiEncoding", ttMissingB, "BT /F1 12 Tf (AB) Tj ET"), "fail glyph-missing-from-program"},
		{"tt mode 3 missing code on font with visible present code passes", makeTT(32, "/WinAnsiEncoding", ttMissingB, "BT /F1 12 Tf (A) Tj 3 Tr (B) Tj ET"), "pass"},
		{"tt non-symbolic gid out of maxp range", makeTT(32, "/WinAnsiEncoding", ttOutOfRangeGID, "BT /F1 12 Tf (A) Tj ET"), "fail glyph-missing-from-program"},
		{"tt non-symbolic post-only glyph exists in program", makeTT(32, "/WinAnsiEncoding", ttPostOnlyB, "BT /F1 12 Tf (AB) Tj ET"), "pass"},
		{"tt non-symbolic explicit notdef left to 31-030", makeTT(32, "<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [66 /.notdef] >>", ttGood, "BT /F1 12 Tf (B) Tj ET"), "pass"},
		{"tt mode 3 invisible exempt", makeTT(32, "/WinAnsiEncoding", ttMissingB, "BT /F1 12 Tf 3 Tr (AB) Tj ET"), "not_applicable"},
		{"tt mode 7 visible fails", makeTT(32, "/WinAnsiEncoding", ttMissingB, "BT /F1 12 Tf 7 Tr (AB) Tj ET"), "fail glyph-missing-from-program"},
		{"tt symbolic 3,0 present", makeTT(4, "", ttSym30, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"tt symbolic 3,0 missing code", makeTT(4, "", ttSym30, "BT /F1 12 Tf (B) Tj ET"), "fail glyph-missing-from-program"},
		{"tt symbolic 1,0 present", makeTT(4, "", ttSym10, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"tt symbolic only 3,1 undecided", makeTT(4, "", ttSym31Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeCMapMissing},
		{"tt symbolic with encoding undecided", makeTT(4, "/WinAnsiEncoding", ttSym30, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhySymbolicEncodingConflict},
		{"tt non-symbolic without encoding undecided", makeTT(32, "", ttGood, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeEncodingMissing},
		{"tt unsupported cmap format undecided", makeTT(32, "/WinAnsiEncoding", ttUnsupportedCMap, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramUnsupported},
		{"tt malformed program undecided", makeTT(32, "/WinAnsiEncoding", []byte("not-an-sfnt"), "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"tt not embedded left to fonts-embedded", makeFontPDF("BT /F1 12 Tf (A) Tj ET", "<< /Type /Font /Subtype /TrueType /BaseFont /Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>", "<< /Type /FontDescriptor /FontName /Test /Flags 32 >>"), "not_applicable"},
		{"type1 all present", makeT1("/WinAnsiEncoding", "/FontFile 7 0 R", t1Good, "", "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"type1 missing glyph F", makeT1("/WinAnsiEncoding", "/FontFile 7 0 R", t1MissingF, "", "BT /F1 12 Tf (AF) Tj ET"), "fail glyph-missing-from-program"},
		{"type1 explicit notdef left to 31-030", makeT1("<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [70 /.notdef] >>", "/FontFile 7 0 R", t1Good, "", "BT /F1 12 Tf (F) Tj ET"), "pass"},
		{"type1c cff missing glyph F", makeT1("/WinAnsiEncoding", "/FontFile3 7 0 R", cffMissingF, "/Subtype /Type1C", "BT /F1 12 Tf (AF) Tj ET"), "fail glyph-missing-from-program"},
		{"cid2 identity in range", makeCID2("/CIDToGIDMap /Identity", "", ttGood, "BT /F1 12 Tf <00010002> Tj ET"), "pass"},
		{"cid2 identity out of maxp range", makeCID2("/CIDToGIDMap /Identity", "", ttGood, "BT /F1 12 Tf <0003> Tj ET"), "fail glyph-missing-from-program"},
		{"cid2 explicit cid 0 left to 31-030", makeCID2("/CIDToGIDMap /Identity", "", ttGood, "BT /F1 12 Tf <0000> Tj ET"), "pass"},
		{"cid2 stream valid cid", makeCID2("/CIDToGIDMap 9 0 R", cidMapStream, ttGood, "BT /F1 12 Tf <0001> Tj ET"), "pass"},
		{"cid2 stream cid mapped to gid 0 missing", makeCID2("/CIDToGIDMap 9 0 R", cidMapStream, ttGood, "BT /F1 12 Tf <0002> Tj ET"), "fail glyph-missing-from-program"},
		{"cid2 stream cid past end missing", makeCID2("/CIDToGIDMap 9 0 R", cidMapStream, ttGood, "BT /F1 12 Tf <0005> Tj ET"), "fail glyph-missing-from-program"},
		{"cid2 unread codes (odd identity bytes) undecided", makeCID2("/CIDToGIDMap /Identity", "", ttGood, "BT /F1 12 Tf <01> Tj ET"), "undecided " + facts.WhyCodesUnread},
		{"cid0 cid-keyed present", makeCID0(cidCFF, "BT /F1 12 Tf <00010002> Tj ET"), "pass"},
		{"cid0 cid-keyed missing cid", makeCID0(cidCFF, "BT /F1 12 Tf <0003> Tj ET"), "fail glyph-missing-from-program"},
		{"cid0 name-keyed gid out of range", makeCID0(nameCFF, "BT /F1 12 Tf <0002> Tj ET"), "fail glyph-missing-from-program"},
		{"type3 exempt", makeFontPDF("BT /F1 12 Tf (A) Tj ET", "<< /Type /Font /Subtype /Type3 /FontBBox [0 0 100 100] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /A 6 0 R >> /Encoding << /Type /Encoding /Differences [65 /A] >> /FirstChar 65 /LastChar 65 /Widths [500] >>", pdftest.Stream("", "500 0 d0")), "not_applicable"},
		{"missing glyph in perhaps-painted pattern undecided", makePatternFontPDF(
			"<< /Type /Font /Subtype /Type1 /BaseFont /ABCDEF+Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags 32 /FontFile 7 0 R >>",
			pdftest.Stream("", string(buildType1("", "", map[string]int{".notdef": 500}, ""))),
		), "undecided " + facts.WhyFontUse},
		{"page content invalid gap undecided", makeTT(32, "/WinAnsiEncoding", ttGood, "BT /F1 12 Tf (A) Tj ET ["), "undecided " + facts.WhyContentInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, res := runFontRule(t, tt.pdf, UsedGlyphs)
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			for _, f := range res.Findings {
				if strings.Contains(f.Message, "AB") || strings.Contains(f.Message, "AF") {
					t.Errorf("finding message leaked document text: %q", f.Message)
				}
			}
		})
	}

	// Verify context cancellation propagates cleanly.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	doc, err := facts.Open(t.Context(), makeTT(32, "/WinAnsiEncoding", ttGood, "BT /F1 12 Tf (A) Tj ET"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UsedGlyphs(ctx, doc); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx: got err %v, want context.Canceled", err)
	}
}

func TestNonSymbolicCMap(t *testing.T) {
	tt31 := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	tt10 := sfntWithTables([]cmapRec{{1, 0, cmapFormat6(65, 1)}}, 2, sfntPostFormat3())
	tt31Fmt2 := sfntWithTables([]cmapRec{{3, 1, cmapFormat2Valid()}}, 2, sfntPostFormat3())
	tt31Fmt2NoSub := sfntWithTables([]cmapRec{{3, 1, slices.Concat(be16(2, 518, 0), make([]byte, 512))}}, 2, sfntPostFormat3())
	tt31Fmt4NoGlyphArr := sfntWithTables([]cmapRec{{3, 1, cmapFormat4Raw([][4]uint16{{65, 66, 0, 4}, {0xffff, 0xffff, 1, 0}}, nil)}}, 2, sfntPostFormat3())
	tt31Fmt4IntoOffsets := sfntWithTables([]cmapRec{{3, 1, cmapFormat4Raw([][4]uint16{{65, 65, 0, 2}, {0xffff, 0xffff, 1, 0}}, []uint16{1, 2})}}, 2, sfntPostFormat3())
	tt31Fmt12Overflow := sfntWithTables([]cmapRec{{3, 1, slices.Concat(be16(12, 0), be32(28, 0, 1), be32(65, 70, 0xfffffffd))}}, 2, sfntPostFormat3())
	tt31Fmt14BadUVS := sfntWithTables([]cmapRec{{3, 1, slices.Concat(be16(14), be32(21, 1), []byte{0x00, 0xFE, 0x00}, be32(99, 0))}}, 2, sfntPostFormat3())
	tt31Bare04 := sfntWithTables([]cmapRec{{3, 1, be16(4)}}, 2, sfntPostFormat3())
	tt31DirOverlap := buildSFNT("\x00\x01\x00\x00", "head", sfntHead(1000), "maxp", sfntMaxp(2), "cmap", sfntCMapDirOverlap(3, 1))
	tt30Only := sfntWithTables([]cmapRec{{3, 0, cmapFormat4(map[int]int{0xF041: 1})}}, 2, sfntPostFormat3())
	tt01Only := sfntWithTables([]cmapRec{{0, 1, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	tt03Only := sfntWithTables([]cmapRec{{0, 3, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	tt310Only := sfntWithTables([]cmapRec{{3, 10, cmapFormat12([][3]uint32{{65, 65, 1}})}}, 2, sfntPostFormat3())
	tt11Only := sfntWithTables([]cmapRec{{1, 1, cmapFormat6(65, 1)}}, 2, sfntPostFormat3())
	tt32Only := sfntWithTables([]cmapRec{{3, 2, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	ttEmptyCMap := sfntWithTables([]cmapRec{}, 2, sfntPostFormat3())
	ttNoCMap := sfntWithTables(nil, 2, sfntPostFormat3())
	ttBad31Off := buildSFNT("\x00\x01\x00\x00", "head", sfntHead(1000), "maxp", sfntMaxp(2), "cmap", sfntCMapBadOffset(3, 1))
	ttBadCMapVer := buildSFNT("\x00\x01\x00\x00", "head", sfntHead(1000), "maxp", sfntMaxp(2), "cmap", be16(1, 0))

	makeTT := func(flags int, prog []byte, content string) []byte {
		font := "<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>"
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags %d /FontFile2 7 0 R >>", flags)
		return makeFontPDF(content, font, desc, pdftest.Stream("", string(prog)))
	}

	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{"has (3,1) passes", makeTT(32, tt31, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"has (1,0) passes", makeTT(32, tt10, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"has (3,1) valid format 2 passes presence", makeTT(32, tt31Fmt2, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"(3,1) format 2 missing subheader undecided", makeTT(32, tt31Fmt2NoSub, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"(3,1) format 4 missing glyph array undecided", makeTT(32, tt31Fmt4NoGlyphArr, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"(3,1) format 4 idRangeOffset into offset table undecided", makeTT(32, tt31Fmt4IntoOffsets, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"(3,1) format 12 GID overflow undecided", makeTT(32, tt31Fmt12Overflow, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"(3,1) format 14 out-of-bounds UVS offset undecided", makeTT(32, tt31Fmt14BadUVS, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"(3,1) bare 00 04 truncated undecided", makeTT(32, tt31Bare04, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"(3,1) directory-overlapping offset undecided", makeTT(32, tt31DirOverlap, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"only (3,0) fails 31-017", makeTT(32, tt30Only, "BT /F1 12 Tf (A) Tj ET"), "fail non-symbolic-cmap-missing"},
		{"only (0,1) Platform 0 Unicode undecided", makeTT(32, tt01Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeOtherCMap},
		{"only (0,3) Platform 0 Unicode undecided", makeTT(32, tt03Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeOtherCMap},
		{"only (3,10) Microsoft full Unicode undecided", makeTT(32, tt310Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeOtherCMap},
		{"only (1,1) non-Roman Mac cmap undecided", makeTT(32, tt11Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeOtherCMap},
		{"only (3,2) ShiftJIS cmap undecided", makeTT(32, tt32Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeOtherCMap},
		{"empty cmap fails 31-017", makeTT(32, ttEmptyCMap, "BT /F1 12 Tf (A) Tj ET"), "fail non-symbolic-cmap-missing"},
		{"absent cmap table fails 31-017", makeTT(32, ttNoCMap, "BT /F1 12 Tf (A) Tj ET"), "fail non-symbolic-cmap-missing"},
		{"mode 3 invisible exempt", makeTT(32, tt30Only, "BT /F1 12 Tf 3 Tr (A) Tj ET"), "not_applicable"},
		{"mode 7 visible fails", makeTT(32, tt30Only, "BT /F1 12 Tf 7 Tr (A) Tj ET"), "fail non-symbolic-cmap-missing"},
		{"symbolic font not applicable", makeTT(4, tt30Only, "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
		{"unclear flags with (3,1) passes", makeTT(0, tt31, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"unclear flags with (3,0) undecided", makeTT(0, tt30Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyNeitherFlags},
		{"(3,1) offset outside cmap undecided", makeTT(32, ttBad31Off, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"unsupported cmap version undecided", makeTT(32, ttBadCMapVer, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramUnsupported},
		{"malformed program undecided", makeTT(32, []byte("bad"), "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"page content invalid gap undecided", makeTT(32, tt31, "BT /F1 12 Tf (A) Tj ET ["), "undecided " + facts.WhyContentInvalid},
		{"perhaps-painted pattern undecided", makePatternFontPDF(
			"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags 32 /FontFile2 7 0 R >>",
			pdftest.Stream("", string(tt30Only)),
		), "undecided " + facts.WhyFontUse},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := runFontRule(t, tt.pdf, NonSymbolicCMap); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNonSymbolicGlyphLookup(t *testing.T) {
	tt31Good := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1, 'y': 2})}}, 3, sfntPostFormat3())
	tt31MissingY := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	// 'B' is in post format 2 (gid 2 -> Mac name 37 = 'B') but NOT in (3,1) cmap.
	ttPostOnlyB := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 3, sfntPostFormat2([]int{0, 36, 37}))
	// (1,0) cmap with Mac OS Roman Table 115 Euro at 0xDB and 'A' at 0x41.
	tt10Table115 := sfntWithTables([]cmapRec{{1, 0, cmapFormat6(0x41, append([]int{1}, append(make([]int, 0xDB-0x41-1), 2)...)...)}}, 3, sfntPostFormat3())
	// (3,1) with Greek canonical Delta at U+0394 (instead of U+2206).
	tt31Delta := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{0x0394: 1})}}, 2, sfntPostFormat3())
	tt31OutOfRange := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 9})}}, 2, sfntPostFormat3())
	tt30Only := sfntWithTables([]cmapRec{{3, 0, cmapFormat4(map[int]int{0xF041: 1})}}, 2, sfntPostFormat3())
	tt31Fmt2 := sfntWithTables([]cmapRec{{3, 1, cmapFormat2Valid()}}, 2, sfntPostFormat3())

	// (3,1)+(1,0) combined lookup, precedence, and other Unicode cmaps.
	// P1: (3,1)={A}, (1,0)={A,B} -> 'B' found through (1,0) -> pass.
	ttP1 := sfntWithTables([]cmapRec{
		{3, 1, cmapFormat4(map[int]int{'A': 1})},
		{1, 0, cmapFormat6(65, 1, 2)},
	}, 3, sfntPostFormat3())
	// Precedence: (3,1)={A->1}, (1,0)={A->0} -> (3,1) finds 'A' -> pass.
	tt31TakesPrecedence := sfntWithTables([]cmapRec{
		{3, 1, cmapFormat4(map[int]int{'A': 1})},
		{1, 0, cmapFormat6(65, 0)},
	}, 2, sfntPostFormat3())
	// P2: (1,0)={A} + (0,3)={A, Zcaron (0x017D)} -> Zcaron not in Mac OS Roman, (0,3) exists -> undecided.
	ttP2 := sfntWithTables([]cmapRec{
		{1, 0, cmapFormat6(65, 1)},
		{0, 3, cmapFormat4(map[int]int{'A': 1, 0x017D: 2})},
	}, 3, sfntPostFormat3())
	// P3: (3,1)={A} + (3,10)={A, B} -> B not in (3,1), (3,10) exists -> undecided.
	ttP3 := sfntWithTables([]cmapRec{
		{3, 1, cmapFormat4(map[int]int{'A': 1})},
		{3, 10, cmapFormat12([][3]uint32{{65, 66, 1}})},
	}, 3, sfntPostFormat3())

	makeTT := func(flags int, enc string, prog []byte, content string) []byte {
		encPart := ""
		if enc != "" {
			encPart = " /Encoding " + enc
		}
		font := fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Test%s /FontDescriptor 6 0 R >>", encPart)
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags %d /FontFile2 7 0 R >>", flags)
		return makeFontPDF(content, font, desc, pdftest.Stream("", string(prog)))
	}

	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{"(3,1) finds all glyphs", makeTT(32, "/WinAnsiEncoding", tt31Good, "BT /F1 12 Tf (Ay) Tj ET"), "pass"},
		{"P1: (3,1) misses B but (1,0) maps B passes", makeTT(32, "/WinAnsiEncoding", ttP1, "BT /F1 12 Tf (AB) Tj ET"), "pass"},
		{"(3,1) precedence over (1,0) passes", makeTT(32, "/WinAnsiEncoding", tt31TakesPrecedence, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"P2: (1,0) misses Zcaron with (0,3) present undecided", makeTT(32, "/WinAnsiEncoding", ttP2, "BT /F1 12 Tf <418E> Tj ET"), "undecided " + facts.WhyTrueTypeOtherCMap},
		{"P3: (3,1) misses B with (3,10) present undecided", makeTT(32, "/WinAnsiEncoding", ttP3, "BT /F1 12 Tf (AB) Tj ET"), "undecided " + facts.WhyTrueTypeOtherCMap},
		{"(3,1) missing y fails 31-018", makeTT(32, "/WinAnsiEncoding", tt31MissingY, "BT /F1 12 Tf (Ay) Tj ET"), "fail glyph-not-in-cmap"},
		{"mode 3 missing code on font with visible present code passes", makeTT(32, "/WinAnsiEncoding", tt31MissingY, "BT /F1 12 Tf (A) Tj 3 Tr (y) Tj ET"), "pass"},
		{"post-only glyph fails 31-018", makeTT(32, "/WinAnsiEncoding", ttPostOnlyB, "BT /F1 12 Tf (AB) Tj ET"), "fail glyph-not-in-cmap"},
		{"(1,0) Table 115 Euro passes", makeTT(32, "/WinAnsiEncoding", tt10Table115, "BT /F1 12 Tf <4180> Tj ET"), "pass"},
		{"(1,0) WinAnsi glyph outside Mac OS Roman fails", makeTT(32, "/WinAnsiEncoding", tt10Table115, "BT /F1 12 Tf <A6> Tj ET"), "fail glyph-not-in-cmap"},
		{"(3,1) canonical Greek Delta passes", makeTT(32, "<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [65 /Delta] >>", tt31Delta, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"(3,1) gid out of maxp fails", makeTT(32, "/WinAnsiEncoding", tt31OutOfRange, "BT /F1 12 Tf (A) Tj ET"), "fail glyph-not-in-cmap"},
		{"(3,1) custom non-AGL name fails", makeTT(32, "<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [65 /anchormark] >>", tt31Good, "BT /F1 12 Tf (A) Tj ET"), "fail glyph-not-in-cmap"},
		{"(3,1) AGL name without built-in Unicode undecided", makeTT(32, "<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [65 /Abreve] >>", tt31Good, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyGlyphUnicodeUnknown},
		{"explicit notdef left to 31-030", makeTT(32, "<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [65 /.notdef] >>", tt31Good, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"mode 3 exempt", makeTT(32, "/WinAnsiEncoding", tt31MissingY, "BT /F1 12 Tf 3 Tr (Ay) Tj ET"), "not_applicable"},
		{"mode 7 visible fails", makeTT(32, "/WinAnsiEncoding", tt31MissingY, "BT /F1 12 Tf 7 Tr (Ay) Tj ET"), "fail glyph-not-in-cmap"},
		{"no non-symbolic cmap undecided (left to 31-017)", makeTT(32, "/WinAnsiEncoding", tt30Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeCMapMissing},
		{"missing encoding undecided", makeTT(32, "", tt31Good, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyTrueTypeEncodingMissing},
		{"unsupported cmap format undecided", makeTT(32, "/WinAnsiEncoding", tt31Fmt2, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramUnsupported},
		{"unclear flags undecided", makeTT(0, "/WinAnsiEncoding", tt31Good, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyNeitherFlags},
		{"symbolic not applicable", makeTT(4, "", tt30Only, "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
		{"page content invalid gap undecided", makeTT(32, "/WinAnsiEncoding", tt31Good, "BT /F1 12 Tf (A) Tj ET ["), "undecided " + facts.WhyContentInvalid},
		{"perhaps-painted pattern undecided", makePatternFontPDF(
			"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
			"<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags 32 /FontFile2 7 0 R >>",
			pdftest.Stream("", string(sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'B': 1})}}, 2, sfntPostFormat3()))),
		), "undecided " + facts.WhyFontUse},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := runFontRule(t, tt.pdf, NonSymbolicGlyphLookup); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDifferencesUnicodeCMap(t *testing.T) {
	tt31 := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	tt31Fmt2 := sfntWithTables([]cmapRec{{3, 1, cmapFormat2Valid()}}, 2, sfntPostFormat3())
	tt31Fmt2NoSub := sfntWithTables([]cmapRec{{3, 1, slices.Concat(be16(2, 518, 0), make([]byte, 512))}}, 2, sfntPostFormat3())
	tt31Fmt4NoGlyphArr := sfntWithTables([]cmapRec{{3, 1, cmapFormat4Raw([][4]uint16{{65, 66, 0, 4}, {0xffff, 0xffff, 1, 0}}, nil)}}, 2, sfntPostFormat3())
	tt31Fmt4IntoOffsets := sfntWithTables([]cmapRec{{3, 1, cmapFormat4Raw([][4]uint16{{65, 65, 0, 2}, {0xffff, 0xffff, 1, 0}}, []uint16{1, 2})}}, 2, sfntPostFormat3())
	tt31Fmt12Overflow := sfntWithTables([]cmapRec{{3, 1, slices.Concat(be16(12, 0), be32(28, 0, 1), be32(65, 70, 0xfffffffd))}}, 2, sfntPostFormat3())
	tt31Fmt14BadUVS := sfntWithTables([]cmapRec{{3, 1, slices.Concat(be16(14), be32(21, 1), []byte{0x00, 0xFE, 0x00}, be32(99, 0))}}, 2, sfntPostFormat3())
	tt31Bare04 := sfntWithTables([]cmapRec{{3, 1, be16(4)}}, 2, sfntPostFormat3())
	tt31DirOverlap := buildSFNT("\x00\x01\x00\x00", "head", sfntHead(1000), "maxp", sfntMaxp(2), "cmap", sfntCMapDirOverlap(3, 1))
	tt10Only := sfntWithTables([]cmapRec{{1, 0, cmapFormat6(65, 1)}}, 2, sfntPostFormat3())
	ttEmpty := sfntWithTables([]cmapRec{}, 2, sfntPostFormat3())
	ttNoCMap := sfntWithTables(nil, 2, sfntPostFormat3())
	ttBad31Off := buildSFNT("\x00\x01\x00\x00", "head", sfntHead(1000), "maxp", sfntMaxp(2), "cmap", sfntCMapBadOffset(3, 1))

	encDiff := "<< /Type /Encoding /BaseEncoding /MacRomanEncoding /Differences [65 /A] >>"
	encBadTypeDiff := "<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences /Bogus >>"
	makeTT := func(flags int, enc string, prog []byte, content string, extra ...string) []byte {
		font := fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Test /Encoding %s /FontDescriptor 6 0 R >>", enc)
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags %d /FontFile2 7 0 R >>", flags)
		objs := append([]string{desc, pdftest.Stream("", string(prog))}, extra...)
		return makeFontPDF(content, font, objs...)
	}

	for _, tt := range []struct {
		name string
		pdf  []byte
		want string
	}{
		{"differences with (3,1) passes", makeTT(32, encDiff, tt31, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"differences with (3,1) valid format 2 passes", makeTT(32, encDiff, tt31Fmt2, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"differences with (3,1) format 2 missing subheader undecided", makeTT(32, encDiff, tt31Fmt2NoSub, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"differences with (3,1) format 4 missing glyph array undecided", makeTT(32, encDiff, tt31Fmt4NoGlyphArr, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"differences with (3,1) format 4 idRangeOffset into offset table undecided", makeTT(32, encDiff, tt31Fmt4IntoOffsets, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"differences with (3,1) format 12 GID overflow undecided", makeTT(32, encDiff, tt31Fmt12Overflow, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"differences with (3,1) format 14 out-of-bounds UVS offset undecided", makeTT(32, encDiff, tt31Fmt14BadUVS, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"differences with (3,1) bare 00 04 undecided", makeTT(32, encDiff, tt31Bare04, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"differences with (3,1) directory overlap undecided", makeTT(32, encDiff, tt31DirOverlap, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"differences wrong type (/Bogus) undecided", makeTT(32, encBadTypeDiff, tt10Only, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyUnknownEncoding},
		{"differences unreadable cyclic reference undecided", makeTT(32, "<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences 8 0 R >>", tt10Only, "BT /F1 12 Tf (A) Tj ET", "8 0 R"), "undecided " + facts.WhyUnreadable},
		{"differences with (1,0) only fails 31-023", makeTT(32, encDiff, tt10Only, "BT /F1 12 Tf (A) Tj ET"), "fail unicode-cmap-missing"},
		{"differences with empty cmap fails 31-023", makeTT(32, encDiff, ttEmpty, "BT /F1 12 Tf (A) Tj ET"), "fail unicode-cmap-missing"},
		{"differences with absent cmap fails 31-023", makeTT(32, encDiff, ttNoCMap, "BT /F1 12 Tf (A) Tj ET"), "fail unicode-cmap-missing"},
		{"differences in mode 3 still fails 31-023", makeTT(32, encDiff, tt10Only, "BT /F1 12 Tf 3 Tr (A) Tj ET"), "fail unicode-cmap-missing"},
		{"no differences not applicable", makeTT(32, "/MacRomanEncoding", tt10Only, "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
		{"symbolic font not applicable", makeTT(4, encDiff, tt10Only, "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
		{"unclear flags with (3,1) passes", makeTT(0, encDiff, tt31, "BT /F1 12 Tf (A) Tj ET"), "pass"},
		{"unclear flags with (1,0) only fails 31-023", makeTT(0, encDiff, tt10Only, "BT /F1 12 Tf (A) Tj ET"), "fail unicode-cmap-missing"},
		{"(3,1) offset outside cmap undecided", makeTT(32, encDiff, ttBad31Off, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
		{"page content invalid gap undecided", makeTT(32, encDiff, tt31, "BT /F1 12 Tf (A) Tj ET ["), "undecided " + facts.WhyContentInvalid},
		{"perhaps-painted pattern undecided", makePatternFontPDF(
			fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Test /Encoding %s /FontDescriptor 6 0 R >>", encDiff),
			"<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags 32 /FontFile2 7 0 R >>",
			pdftest.Stream("", string(tt10Only)),
		), "undecided " + facts.WhyFontUse},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := runFontRule(t, tt.pdf, DifferencesUnicodeCMap); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSymbolicCMapRules(t *testing.T) {
	tt30 := sfntWithTables([]cmapRec{{3, 0, cmapFormat4(map[int]int{0xF041: 1})}}, 2, sfntPostFormat3())
	tt30Bare04 := sfntWithTables([]cmapRec{{3, 0, be16(4)}}, 2, sfntPostFormat3())
	tt30DirOverlap := buildSFNT("\x00\x01\x00\x00", "head", sfntHead(1000), "maxp", sfntMaxp(2), "cmap", sfntCMapDirOverlap(3, 0))
	tt10 := sfntWithTables([]cmapRec{{1, 0, cmapFormat6(65, 1)}}, 2, sfntPostFormat3())
	tt30And10 := sfntWithTables([]cmapRec{
		{1, 0, cmapFormat6(65, 1)},
		{3, 0, cmapFormat4(map[int]int{0xF041: 1})},
	}, 2, sfntPostFormat3())
	tt30Bare04And10 := sfntWithTables([]cmapRec{
		{1, 0, cmapFormat6(65, 1)},
		{3, 0, be16(4)},
	}, 2, sfntPostFormat3())
	tt03And10 := sfntWithTables([]cmapRec{
		{0, 3, cmapFormat4(map[int]int{'A': 1})},
		{1, 0, cmapFormat6(65, 1)},
	}, 2, sfntPostFormat3())
	// Two cmaps where second is valid 10-byte format 14 (0 variation selector records): count is still 2!
	tt10AndFmt14 := sfntWithTables([]cmapRec{
		{1, 0, cmapFormat6(65, 1)},
		{0, 5, slices.Concat(be16(14), be32(10, 0))},
	}, 2, sfntPostFormat3())
	tt30AndFmt14 := sfntWithTables([]cmapRec{
		{3, 0, cmapFormat4(map[int]int{0xF041: 1})},
		{0, 5, slices.Concat(be16(14), be32(10, 0))},
	}, 2, sfntPostFormat3())
	ttEmpty := sfntWithTables([]cmapRec{}, 2, sfntPostFormat3())
	ttNoCMap := sfntWithTables(nil, 2, sfntPostFormat3())
	ttBad10Off := buildSFNT("\x00\x01\x00\x00", "head", sfntHead(1000), "maxp", sfntMaxp(2), "cmap", sfntCMapBadOffset(1, 0))
	ttBad30Off := buildSFNT("\x00\x01\x00\x00", "head", sfntHead(1000), "maxp", sfntMaxp(2), "cmap", sfntCMapTwoWithBad30())

	makeTT := func(flags int, prog []byte, content string) []byte {
		font := "<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Sym /FontDescriptor 6 0 R >>"
		desc := fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+Sym /Flags %d /FontFile2 7 0 R >>", flags)
		return makeFontPDF(content, font, desc, pdftest.Stream("", string(prog)))
	}

	t.Run("31-025", func(t *testing.T) {
		for _, tt := range []struct {
			name string
			pdf  []byte
			want string
		}{
			{"single (3,0) passes", makeTT(4, tt30, "BT /F1 12 Tf (A) Tj ET"), "pass"},
			{"single (1,0) passes", makeTT(4, tt10, "BT /F1 12 Tf (A) Tj ET"), "pass"},
			{"single (3,0) bare 00 04 undecided", makeTT(4, tt30Bare04, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
			{"single (3,0) directory overlap undecided", makeTT(4, tt30DirOverlap, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
			{"empty cmap fails 31-025", makeTT(4, ttEmpty, "BT /F1 12 Tf (A) Tj ET"), "fail symbolic-cmap-missing"},
			{"absent cmap fails 31-025", makeTT(4, ttNoCMap, "BT /F1 12 Tf (A) Tj ET"), "fail symbolic-cmap-missing"},
			{"mode 3 empty cmap fails 31-025", makeTT(4, ttEmpty, "BT /F1 12 Tf 3 Tr (A) Tj ET"), "fail symbolic-cmap-missing"},
			{"non-symbolic not applicable", makeTT(32, ttEmpty, "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
			{"unclear flags with (3,0) passes", makeTT(0, tt30, "BT /F1 12 Tf (A) Tj ET"), "pass"},
			{"unclear flags with empty cmap undecided", makeTT(0, ttEmpty, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyNeitherFlags},
			{"single cmap bad offset undecided", makeTT(4, ttBad10Off, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
			{"malformed sfnt undecided", makeTT(4, []byte("bad"), "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
			{"page content invalid gap undecided", makeTT(4, tt30, "BT /F1 12 Tf (A) Tj ET ["), "undecided " + facts.WhyContentInvalid},
			{"perhaps-painted pattern undecided", makePatternFontPDF(
				"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Sym /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /ABCDEF+Sym /Flags 4 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(ttEmpty)),
			), "undecided " + facts.WhyFontUse},
		} {
			t.Run(tt.name, func(t *testing.T) {
				if got, _ := runFontRule(t, tt.pdf, SymbolicCMap); got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("31-026", func(t *testing.T) {
		for _, tt := range []struct {
			name string
			pdf  []byte
			want string
		}{
			{"single (1,0) passes", makeTT(4, tt10, "BT /F1 12 Tf (A) Tj ET"), "pass"},
			{"single (3,0) passes", makeTT(4, tt30, "BT /F1 12 Tf (A) Tj ET"), "pass"},
			{"single (3,0) bare 00 04 undecided", makeTT(4, tt30Bare04, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
			{"(3,0) bare 00 04 and (1,0) undecided", makeTT(4, tt30Bare04And10, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
			{"(3,0) and (1,0) passes", makeTT(4, tt30And10, "BT /F1 12 Tf (A) Tj ET"), "pass"},
			{"(3,0) and valid format 14 passes", makeTT(4, tt30AndFmt14, "BT /F1 12 Tf (A) Tj ET"), "pass"},
			{"(0,3) and (1,0) fails 31-026", makeTT(4, tt03And10, "BT /F1 12 Tf (A) Tj ET"), "fail symbol-cmap-missing"},
			{"(1,0) and valid format 14 fails 31-026", makeTT(4, tt10AndFmt14, "BT /F1 12 Tf (A) Tj ET"), "fail symbol-cmap-missing"},
			{"mode 3 (0,3) and (1,0) fails 31-026", makeTT(4, tt03And10, "BT /F1 12 Tf 3 Tr (A) Tj ET"), "fail symbol-cmap-missing"},
			{"empty cmap left to 31-025", makeTT(4, ttEmpty, "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
			{"non-symbolic not applicable", makeTT(32, tt03And10, "BT /F1 12 Tf (A) Tj ET"), "not_applicable"},
			{"unclear flags with (3,0) and (1,0) passes", makeTT(0, tt30And10, "BT /F1 12 Tf (A) Tj ET"), "pass"},
			{"unclear flags with (0,3) and (1,0) undecided", makeTT(0, tt03And10, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyNeitherFlags},
			{"single cmap bad offset undecided", makeTT(4, ttBad10Off, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
			{"(3,0) bad offset undecided", makeTT(4, ttBad30Off, "BT /F1 12 Tf (A) Tj ET"), "undecided " + facts.WhyProgramMalformed},
			{"page content invalid gap undecided", makeTT(4, tt30And10, "BT /F1 12 Tf (A) Tj ET ["), "undecided " + facts.WhyContentInvalid},
			{"perhaps-painted pattern undecided", makePatternFontPDF(
				"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Sym /FontDescriptor 6 0 R >>",
				"<< /Type /FontDescriptor /FontName /ABCDEF+Sym /Flags 4 /FontFile2 7 0 R >>",
				pdftest.Stream("", string(tt03And10)),
			), "undecided " + facts.WhyFontUse},
		} {
			t.Run(tt.name, func(t *testing.T) {
				if got, _ := runFontRule(t, tt.pdf, SymbolicSymbolCMap); got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
			})
		}
	})
}

func TestOTTODeclaredAsTrueTypeUndecided(t *testing.T) {
	// Astra Medium 1: an OTTO (OpenType CFF) stream embedded under /Subtype /TrueType
	// is contradictory; all five TrueType-only cmap rules must return undecided.
	cffProg := buildNameCFF([]string{"A"}, []int{500, 600}, -1)
	ottoNonSym := buildSFNT("OTTO",
		"head", sfntHead(1000),
		"maxp", sfntMaxp(2),
		"hhea", sfntHhea(2),
		"hmtx", sfntHmtx(500, 600),
		"CFF ", cffProg,
		"cmap", sfntCMap(cmapRec{3, 1, cmapFormat4(map[int]int{'A': 1})}),
	)
	nonSymPDF := makeFontPDF(
		"BT /F1 12 Tf (A) Tj ET",
		"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+OTTO /Encoding << /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [65 /A] >> /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /ABCDEF+OTTO /Flags 32 /FontFile3 7 0 R >>",
		pdftest.Stream("/Subtype /OpenType", string(ottoNonSym)),
	)
	symPDF := makeFontPDF(
		"BT /F1 12 Tf (A) Tj ET",
		"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+OTTOSym /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /ABCDEF+OTTOSym /Flags 4 /FontFile3 7 0 R >>",
		pdftest.Stream("/Subtype /OpenType", string(ottoNonSym)),
	)
	for _, tc := range []struct {
		name string
		pdf  []byte
		fn   func(context.Context, *facts.Document) (rule.Result, error)
	}{
		{"31-017", nonSymPDF, NonSymbolicCMap},
		{"31-018", nonSymPDF, NonSymbolicGlyphLookup},
		{"31-023", nonSymPDF, DifferencesUnicodeCMap},
		{"31-025", symPDF, SymbolicCMap},
		{"31-026", symPDF, SymbolicSymbolCMap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := runFontRule(t, tc.pdf, tc.fn); got != "undecided "+facts.WhyTrueTypeCFFProgram {
				t.Fatalf("got %q, want undecided %s", got, facts.WhyTrueTypeCFFProgram)
			}
		})
	}
}

func TestSafetyBudgetsAndUnreadRendered(t *testing.T) {
	// direct safety tests for step-budget exhaustion and UnreadRendered handling
	// in both 31-011 (judgeUsedGlyphs) and 31-018 (judgeNonSymbolicGlyphLookup).
	ttProg := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	pdfBytes := makeFontPDF(
		"BT /F1 12 Tf (A) Tj ET",
		"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Test /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags 32 /FontFile2 7 0 R >>",
		pdftest.Stream("", string(ttProg)),
	)
	doc, err := facts.Open(t.Context(), pdfBytes)
	if err != nil {
		t.Fatal(err)
	}
	fontList, err := doc.Fonts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	progs, err := doc.FontPrograms(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f := fontList.List[0]
	info := progs[f]

	t.Run("31-011 step budget exhausted", func(t *testing.T) {
		steps := 0
		a, err := judgeUsedGlyphs(t.Context(), f, info, &steps)
		if err != nil {
			t.Fatal(err)
		}
		if a.outcome != rule.OutcomeUndecided || a.code != facts.WhyProgramLimit {
			t.Fatalf("got (%s, %s), want (undecided, %s)", a.outcome, a.code, facts.WhyProgramLimit)
		}
	})

	t.Run("31-018 step budget exhausted", func(t *testing.T) {
		steps := 0
		a, err := judgeNonSymbolicGlyphLookup(t.Context(), f, info, &steps)
		if err != nil {
			t.Fatal(err)
		}
		if a.outcome != rule.OutcomeUndecided || a.code != facts.WhyProgramLimit {
			t.Fatalf("got (%s, %s), want (undecided, %s)", a.outcome, a.code, facts.WhyProgramLimit)
		}
	})

	for _, tc := range []struct {
		name  string
		state facts.State
		why   string
	}{
		{"UnreadRendered codes unread", facts.Present, facts.WhyCodesUnread},
		{"UnreadRendered font use", facts.Unknown, facts.WhyFontUse},
	} {
		t.Run("31-011 "+tc.name, func(t *testing.T) {
			cp := *info
			cp.UnreadRendered = tc.state
			cp.UnreadRenderedPage = 1
			cp.UnreadRenderedWhy = tc.why
			steps := facts.MaxFontProgramSteps
			a, err := judgeUsedGlyphs(t.Context(), f, &cp, &steps)
			if err != nil {
				t.Fatal(err)
			}
			if a.outcome != rule.OutcomeUndecided || a.code != tc.why {
				t.Fatalf("got (%s, %s), want (undecided, %s)", a.outcome, a.code, tc.why)
			}
		})
		t.Run("31-018 "+tc.name, func(t *testing.T) {
			cp := *info
			cp.UnreadRendered = tc.state
			cp.UnreadRenderedPage = 1
			cp.UnreadRenderedWhy = tc.why
			steps := facts.MaxFontProgramSteps
			a, err := judgeNonSymbolicGlyphLookup(t.Context(), f, &cp, &steps)
			if err != nil {
				t.Fatal(err)
			}
			if a.outcome != rule.OutcomeUndecided || a.code != tc.why {
				t.Fatalf("got (%s, %s), want (undecided, %s)", a.outcome, a.code, tc.why)
			}
		})
	}
}

func TestSharedOpenTypeStreamNoCachePoisoning(t *testing.T) {
	// A TrueType-outlined SFNT stream (no CFF table) shared by a Type1 font (fails
	// CFF extraction) and a TrueType font (uses cmap): the Type1 failure must not
	// poison the TrueType cmap rules.
	ttProg := sfntWithTables([]cmapRec{{3, 1, cmapFormat4(map[int]int{'A': 1})}}, 2, sfntPostFormat3())
	pdfBytes := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R /F2 7 0 R >> >> /Contents 4 0 R >>",
		pdftest.Stream("", "BT /F1 12 Tf (A) Tj /F2 12 Tf (A) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /ABCDEF+BadT1 /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /ABCDEF+BadT1 /Flags 32 /FontFile3 9 0 R >>",
		"<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+GoodTT /Encoding << /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [65 /A] >> /FontDescriptor 8 0 R >>",
		"<< /Type /FontDescriptor /FontName /ABCDEF+GoodTT /Flags 32 /FontFile3 9 0 R >>",
		pdftest.Stream("/Subtype /OpenType", string(ttProg)),
	})
	for _, tc := range []struct {
		name string
		fn   func(context.Context, *facts.Document) (rule.Result, error)
	}{
		{"31-017", NonSymbolicCMap},
		{"31-018", NonSymbolicGlyphLookup},
		{"31-023", DifferencesUnicodeCMap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := runFontRule(t, pdfBytes, tc.fn); got != "pass" {
				t.Fatalf("got %q, want pass", got)
			}
		})
	}
}
