// Package fontprog reads embedded font programs: TrueType and OpenType, bare CFF
// and Type 1. It answers the questions the PDF/UA-1 font requirements (ISO
// 14289-1, 7.21) ask of a program: which glyphs exist, how wide they are and how
// codes, names and CIDs reach them. It draws nothing and judges nothing.
//
// # Input
//
// Each parser takes the decoded bytes of one embedded font stream:
//
//   - [ParseSFNT] for FontFile2 and for FontFile3 with subtype OpenType;
//   - [ParseCFF] for FontFile3 with subtype Type1C or CIDFontType0C;
//   - [ParseType1] for FontFile.
//
// The returned value keeps a reference to the input, which the caller must not
// change. Tables, dictionaries and charstrings are read when first asked for, so
// damage in one part does not hide the rest. Values are safe for concurrent use.
//
// # Errors
//
// Every error matches exactly one of four sentinels with [errors.Is]:
//
//   - [ErrAbsent]: the program is readable and does not hold what was asked for;
//   - [ErrMalformed]: the bytes break the format;
//   - [ErrUnsupported]: the format allows it but this package does not read it;
//   - [ErrLimit]: reading further would exceed a fixed resource limit.
//
// A name longer than 127 bytes, the most PostScript allows, is ErrLimit.
//
// A rule may conclude something from ErrAbsent. The other three mean the program
// was not read, so a rule that needs the value is undecided. A zero result with a
// nil error is a real zero. A missing table that the format requires (head, maxp,
// hhea, hmtx) is ErrMalformed, not ErrAbsent.
//
// # Glyphs
//
// Glyph ids start at 0, and glyph 0 is .notdef in TrueType, OpenType and CFF.
// Type 1 programs have no glyph ids; glyphs are known by name, and .notdef is
// [NotdefName].
//
// # Widths
//
// Advance returns a horizontal advance in the units of the program: font units
// for hmtx, charstring units for CFF and Type 1. Width1000 returns the same
// advance in thousandths of text space, the unit of the Widths and W entries of
// a PDF font dictionary.
//
// [SFNT.Advance] reads hmtx. An OpenType program with a CFF table also records
// widths in its charstrings, reachable through [SFNT.CFF].
//
// # Not read
//
// CFF2, font collections, WOFF, cmap formats other than 0, 4, 6 and 12, post
// format 2.5, the predefined Expert charsets and Expert encoding, synthetic CFF
// fonts, multi-font CFF sets, CFF charstring types other than 2 (names and CIDs
// are still read) and Type 2 arithmetic operators ahead of the width all report
// ErrUnsupported. Outlines (glyf, loca) are not read, so a glyph that exists may
// still be empty.
package fontprog
