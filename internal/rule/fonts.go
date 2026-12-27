package rule

// keepText ends each repair that changes how the codes of a text lead to characters.
const keepText = "Every character code of the text has to give the intended character. Where that is not possible this way, generate the font and the text again together."

// keepGlyphs ends each repair of a CMap.
const keepGlyphs = "Every character code of the text has to keep its glyph. Where that is not possible, generate the font and the text again together."

// collectionRepair is for a CIDSystemInfo. To change a CMap or CIDs so that the values agree
// would change the glyphs.
const collectionRepair = "Find out for which character collection the CIDFont and the CMap were made. If only a CIDSystemInfo is wrong, correct that and nothing else. If both are right, they do not belong together. " + keepGlyphs

var fontRules = []Definition{
	conformance(Definition{
		ID:          "fonts-embedded",
		Title:       "Fonts are embedded",
		Description: "Every font that shows text in another rendering mode than 3 (invisible) has a readable font program of its declared format embedded in the file. Text on pages counts, and so does text in every appearance of an annotation, such as a form field, also when it is hidden. The 14 standard fonts, such as Helvetica, are no exception. Text inside the glyphs of a Type 3 font counts too, when a text shows them.",
		Clause:      "7.21.4.1", Conditions: []string{"31-009"},
		Remediation: "Turn on the embedding of all fonts, including standard fonts, and export the document again. Check the fonts of form fields and stamps too: programs that add them later often do not embed theirs.",
	}),
	conformance(Definition{
		ID:          "embedded-font-contains-used-glyphs",
		Title:       "Embedded fonts contain all used glyphs",
		Description: "Every embedded font used for visible text (text rendering mode other than 3), except Type 3 fonts, defines a glyph in its embedded font program for every character code rendered with it. Character codes that explicitly map to .notdef or CID 0 are left to the rule no-notdef-glyph-referenced; fonts that are not embedded are left to the rule fonts-embedded. When the font program, encoding, CMap, or CIDToGIDMap cannot be read or uses an unsupported feature, or when character codes cannot be separated, the rule is undecided.",
		Clause:      "7.21.4.1", Conditions: []string{"31-011"},
		Remediation: "Re-embed the font subset so its font program includes every glyph referenced by visible text, or use a font that defines all required characters, and export the document again.",
	}),
	conformance(Definition{
		ID:          "font-subset-charset-matches",
		Title:       "Font CharSet matches embedded program",
		Description: "When the FontDescriptor of an embedded Type 1 or Multiple Master Type 1 font that text uses, also invisible text, has a CharSet string, that string lists every glyph present in the embedded font program except .notdef, and lists no glyph that the program lacks. A font without a CharSet entry does not fail this rule. When the font descriptor, CharSet string, or embedded font program cannot be read or uses an unsupported feature, the rule is undecided.",
		Clause:      "7.21.4.2", Conditions: []string{"31-012", "31-013"},
		Remediation: "Regenerate the embedded Type 1 font subset so its CharSet string lists exactly the glyphs present in the font program (excluding .notdef), or remove the optional CharSet entry from the FontDescriptor.",
	}),
	conformance(Definition{
		ID:          "font-subset-cidset-matches",
		Title:       "Font CIDSet matches embedded program",
		Description: "When the FontDescriptor of an embedded CIDFont (CIDFontType0 or CIDFontType2) that text uses, also invisible text, has a CIDSet stream, the bits in that stream identify all non-zero CIDs present in the embedded font program (CID 0, .notdef, may be set or omitted) and set no bits for CIDs absent from the program. Glyphs present as glyph slots in the embedded font program (including glyphs with empty glyf outlines, such as spaces) count as present. A font without a CIDSet stream does not fail this rule. For a TrueType CIDFont (CIDFontType2), CIDToGIDMap determines which CIDs exist in the program. When the CIDSet, CIDToGIDMap, or embedded font program cannot be read or uses an unsupported feature, the rule is undecided.",
		Clause:      "7.21.4.2", Conditions: []string{"31-014", "31-015"},
		Remediation: "Regenerate the embedded CIDFont subset so its CIDSet stream identifies exactly the CIDs present in the font program, or remove the optional CIDSet entry from the FontDescriptor.",
	}),
	conformance(Definition{
		ID:          "font-glyph-widths-match",
		Title:       "Glyph widths match font program",
		Description: "For every embedded font used for visible text (rendering mode other than 3), except Type 3 fonts, the horizontal glyph width declared in the PDF font dictionary (Widths and MissingWidth, or DW and W) agrees with the advance width in the embedded font program within 1/1000 unit of text space for every rendered glyph. When the font program, widths, encoding, CMap, or CIDToGIDMap cannot be read, when a composite font uses vertical writing mode, or when a rendered glyph is absent from the font program, the rule is undecided.",
		Clause:      "7.21.5", Conditions: []string{"31-016"},
		Remediation: "Re-export the document so the glyph widths in the PDF font dictionary (Widths, MissingWidth, DW, or W) match the advance widths in the embedded font program within 1/1000 unit.",
	}),
	conformance(Definition{
		ID:          "no-notdef-glyph-referenced",
		Title:       "Text does not reference .notdef glyph",
		Description: "No text-showing operator in any content stream, regardless of text rendering mode (including invisible mode 3 text and text with ActualText), references the .notdef glyph or a glyph absent from the font program. For a Type 3 font, a character code mapped to a glyph name other than .notdef that is absent from CharProcs paints nothing per ISO 32000-1 and does not fail; only .notdef fails. When character codes cannot be separated or the font encoding, CMap, CIDToGIDMap, or font program cannot be read, the rule is undecided.",
		Clause:      "7.21.8", Conditions: []string{"31-030"},
		Remediation: "Replace the unencoded or missing characters in the source document or embed a font program that defines glyphs for all referenced characters, then export the document again.",
	}),
	conformance(Definition{
		ID:          "composite-font-ordering-matches",
		Title:       "Composite font ordering matches",
		Description: "The CIDSystemInfo of the CIDFont and of the CMap in every composite font that text uses, also invisible text, have the same string as Ordering. A font without one fails. For an embedded CMap the dictionary of its stream counts, not its data. For a predefined one the character collection in ISO 32000-1, Table 119, counts. When the CMap is neither, the rule is undecided. A descendant without the Subtype CIDFontType0 or CIDFontType2 is no CIDFont, and its values are not compared. The rule is then undecided, unless the CMap has no string there. Fonts with the name Identity-H or Identity-V as their Encoding do not need this.",
		Clause:      "7.21.3.1", Conditions: []string{"31-002"},
		Remediation: collectionRepair,
	}),
	conformance(Definition{
		ID:          "composite-font-registry-matches",
		Title:       "Composite font registry matches",
		Description: "The CIDSystemInfo of the CIDFont and of the CMap in every composite font that text uses, also invisible text, have the same string as Registry. A font without one fails. For an embedded CMap the dictionary of its stream counts, not its data. For a predefined one the Registry is Adobe. When the CMap is neither, the rule is undecided. A descendant without the Subtype CIDFontType0 or CIDFontType2 is no CIDFont, and its values are not compared. The rule is then undecided, unless the CMap has no string there. Fonts with the name Identity-H or Identity-V as their Encoding do not need this.",
		Clause:      "7.21.3.1", Conditions: []string{"31-001"},
		Remediation: collectionRepair,
	}),
	conformance(Definition{
		ID:          "composite-font-supplement-not-lower",
		Title:       "Composite font supplement is high enough",
		Description: "The Supplement in the CIDSystemInfo of the CIDFont is not lower than that of the CMap, in every composite font that text uses, also invisible text. For an embedded CMap the dictionary of its stream counts, not its data. For a predefined one the character collection in ISO 32000-1, Table 119, counts. Where the table has different Supplements for different versions of PDF, a CIDFont below the lowest fails, and one from the lowest to below the highest is undecided. Without one of the two numbers, or with a negative one that is not too low anyway, the rule is undecided. A descendant without the Subtype CIDFontType0 or CIDFontType2 is no CIDFont, and its values are not compared. The rule is then undecided. Fonts with the name Identity-H or Identity-V as their Encoding do not need this.",
		Clause:      "7.21.3.1", Conditions: []string{"31-003"},
		Remediation: "Find out for which supplement of the character collection the CIDFont and the CMap were made. If only a number is wrong, correct that number and nothing else. If both are right, use a CIDFont for at least the supplement of the CMap. " + keepGlyphs,
	}),
	conformance(Definition{
		ID:          "cidtogidmap-entry-present",
		Title:       "CIDToGIDMap entry present",
		Description: "Every embedded CIDFont of Type 2 (TrueType) that text uses, also invisible text, has a CIDToGIDMap that is a stream or the name Identity. What is in the stream is not looked at. A font that is not embedded may not have the entry, so nothing is asked of it here.",
		Clause:      "7.21.3.2", Conditions: []string{"31-004", "31-005"},
		Remediation: "If the entry is missing, add it with the name Identity: that is what a missing one means, so every glyph stays. If it has another value, use Identity only if each CID is the index of its glyph, and otherwise a stream with the glyph index of each CID. " + keepGlyphs,
	}),
	conformance(Definition{
		ID:          "cmap-references-only-predefined-cmaps",
		Title:       "CMap builds only on predefined CMaps",
		Description: "An embedded CMap of a composite font that text uses, also invisible text, refers only to CMaps that are predefined in ISO 32000-1, Table 118. UseCMap in its dictionary counts, and so does usecmap in its data. Another embedded CMap is wrong there. When it can be a copy of the predefined one whose name it has, the rule is undecided. It is also undecided when a ToUnicode CMap has such a reference, because the standard does not say clearly whether that is allowed.",
		Clause:      "7.21.3.3", Conditions: []string{"31-008"},
		Remediation: "Copy the codespace ranges and mappings of the other CMap into the one that refers to it, except for codes that are mapped there already. Then remove UseCMap and usecmap there. It is not enough to embed the other CMap. " + keepGlyphs,
	}),
	conformance(Definition{
		ID:          "cmap-predefined-or-embedded",
		Title:       "CMap is predefined or embedded",
		Description: "The Encoding of every composite font that text uses, also invisible text, is the name of a CMap that is predefined in ISO 32000-1, Table 118, or a stream with a CMap. The CMaps that such a stream builds on have to be predefined or in the file too. One that its data names with usecmap is in the file when UseCMap leads to it. When usecmap names a predefined one that UseCMap does not identify, the rule is undecided, because the standard does not say clearly whether that is allowed. A font without an Encoding fails. Whether the mappings are right is not looked at, and neither is a ToUnicode CMap.",
		Clause:      "7.21.3.3", Conditions: []string{"31-006"},
		Remediation: "Embed the CMap as a stream in the Encoding of the font. The name of another CMap, such as Identity-H, is no repair, because it can change the text. " + keepGlyphs,
	}),
	conformance(Definition{
		ID:          "cmap-writing-mode-consistent",
		Title:       "CMap writing mode is consistent",
		Description: "Every embedded CMap of a composite font that text uses, also invisible text, has the same writing mode (WMode) in its dictionary and in its data. Where one of them has none, it is 0. The CMaps that it builds on count too when they are embedded. A ToUnicode CMap is not looked at.",
		Clause:      "7.21.3.3", Conditions: []string{"31-007"},
		Remediation: "Find out whether the text runs horizontally (0) or vertically (1), and give both the dictionary and the data of the CMap that WMode. Keep its mappings. " + keepGlyphs,
	}),
	conformance(Definition{
		ID:          "non-symbolic-truetype-has-non-symbolic-cmap",
		Title:       "Non-symbolic TrueType font has a non-symbolic cmap",
		Description: "The embedded font program of every non-symbolic TrueType font used for visible text (text rendering mode other than 3) contains at least one non-symbolic cmap subtable: Microsoft Unicode (3,1) or Macintosh Roman (1,0). Fonts that are not embedded are left to the rule fonts-embedded. When a font has only other non-(3,0) cmap subtables (such as Platform 0 Unicode, (3,10) Microsoft full Unicode, or another platform encoding that ISO 32000-1 9.6.6.4 does not name), when a font declares Subtype TrueType for an OpenType program with PostScript outlines, when the font flags do not say whether the font is symbolic, or when the font program or cmap subtable cannot be read or is truncated, the rule is undecided unless a valid (3,1) or (1,0) cmap subtable is already present.",
		Clause:      "7.21.6", Conditions: []string{"31-017"},
		Remediation: "Re-export the document with an embedded TrueType font program that includes a Microsoft Unicode (3,1) or Macintosh Roman (1,0) cmap subtable. If the font is actually symbolic, mark it as symbolic in its Flags and remove its Encoding.",
	}),
	conformance(Definition{
		ID:          "non-symbolic-truetype-glyphs-in-cmap",
		Title:       "Non-symbolic TrueType glyphs are found through cmap",
		Description: "For every embedded non-symbolic TrueType font used for visible text (text rendering mode other than 3), every rendered glyph name from its Encoding is found through a non-symbolic cmap subtable - checking Microsoft Unicode (3,1) (via the Adobe Glyph List) first and also Macintosh Roman (1,0) (via Mac OS Roman, ISO 32000-1 Table 115) - without relying on the post table. Character codes that explicitly map to .notdef are left to no-notdef-glyph-referenced; fonts without a (3,1) or (1,0) cmap are left to non-symbolic-truetype-has-non-symbolic-cmap. When a glyph is not found in (3,1) or (1,0) and another Unicode cmap (such as Platform 0 or (3,10)) is present, when a font declares Subtype TrueType for an OpenType program with PostScript outlines, or when the encoding, font program, cmap subtable, or Adobe Glyph List Unicode mapping cannot be read or uses an unsupported feature, the rule is undecided.",
		Clause:      "7.21.6", Conditions: []string{"31-018"},
		Remediation: "Regenerate the embedded TrueType font so every rendered glyph is mapped in its Microsoft Unicode (3,1) or Macintosh Roman (1,0) cmap subtable rather than relying on the post table or omitting the glyph.",
	}),
	conformance(Definition{
		ID:          "non-symbolic-truetype-font-declares-encoding",
		Title:       "Non-symbolic TrueType font declares its encoding",
		Description: "The Encoding of every non-symbolic TrueType font that text uses, also invisible text, is MacRomanEncoding or WinAnsiEncoding, or a dictionary with one of them as its BaseEncoding. The Flags of the font decide whether it is non-symbolic. When they do not, a font with another Encoding fails, because a symbolic font may have none, and a font without one is undecided.",
		Clause:      "7.21.6", Conditions: []string{"31-019", "31-020", "31-021"},
		Remediation: "If Encoding is a dictionary, keep it with its Differences and set only its BaseEncoding to MacRomanEncoding or WinAnsiEncoding. A name in place of the dictionary can change the text. In any other case, set Encoding itself to one of the two. If the font is one of symbols, mark it as symbolic in its Flags and remove its Encoding, if it has one. " + keepText,
	}),
	conformance(Definition{
		ID:          "non-symbolic-truetype-names-standard",
		Title:       "Glyph names are standard",
		Description: "Every glyph name in the Differences array of a non-symbolic TrueType font that text uses, also invisible text, is in the Adobe Glyph List 2.0. Names that the list does not have, such as uni0041, f_i or .notdef, fail. So do such names in a font whose Flags do not say whether it is symbolic, because a symbolic font may have no Encoding.",
		Clause:      "7.21.6", Conditions: []string{"31-022"},
		Remediation: "Replace each of these names with the one that the Adobe Glyph List has for the same character, and keep the other entries of Differences. If the font is one of symbols, mark it as symbolic in its Flags and remove its Encoding. " + keepText,
	}),
	conformance(Definition{
		ID:          "non-symbolic-truetype-differences-unicode-cmap",
		Title:       "Non-symbolic TrueType font with Differences has a (3,1) cmap",
		Description: "When the Encoding dictionary of an embedded non-symbolic TrueType font that text uses, also invisible text, contains a Differences array, the embedded font program contains a Microsoft Unicode (3,1) cmap subtable. The same applies when the font flags do not say whether the font is symbolic, because a symbolic font may have no Encoding. Fonts that are not embedded are left to the rule fonts-embedded. When the Encoding, font program, or cmap directory cannot be read, the rule is undecided.",
		Clause:      "7.21.6", Conditions: []string{"31-023"},
		Remediation: "Include a Microsoft Unicode (3,1) cmap subtable in the embedded TrueType font program when using a Differences array, or re-encode the font with MacRomanEncoding or WinAnsiEncoding without Differences. " + keepText,
	}),
	conformance(Definition{
		ID:          "symbolic-truetype-font-declares-no-encoding",
		Title:       "Symbolic TrueType font has no encoding entry",
		Description: "A symbolic TrueType font that text uses, also invisible text, has no Encoding entry. The Flags of the font decide whether it is symbolic. When they do not, a font with an Encoding is undecided.",
		Clause:      "7.21.6", Conditions: []string{"31-024"},
		Remediation: "Remove the Encoding entry from the font. If all its characters belong to the standard Latin set, mark it as non-symbolic in its Flags instead. Then its Encoding or, when that is a dictionary, its BaseEncoding has to be MacRomanEncoding or WinAnsiEncoding. Keep any Differences; the glyph names in it have to be in the Adobe Glyph List. " + keepText,
	}),
	conformance(Definition{
		ID:          "symbolic-truetype-has-cmap",
		Title:       "Symbolic TrueType font has a cmap",
		Description: "The embedded font program of every symbolic TrueType font that text uses, also invisible text, contains at least one cmap subtable. Fonts that are not embedded are left to the rule fonts-embedded. When the font flags do not say whether the font is symbolic, or when the font program or cmap directory cannot be read, the rule is undecided unless at least one cmap subtable is already present.",
		Clause:      "7.21.6", Conditions: []string{"31-025"},
		Remediation: "Re-export the document with an embedded symbolic TrueType font program whose cmap table contains at least one valid subtable (such as a Microsoft Symbol (3,0) or Macintosh Roman (1,0) subtable).",
	}),
	conformance(Definition{
		ID:          "symbolic-truetype-has-symbol-cmap",
		Title:       "Symbolic TrueType font with multiple cmaps has a (3,0) cmap",
		Description: "When the embedded font program of a symbolic TrueType font that text uses, also invisible text, contains more than one cmap subtable, at least one of them is a Microsoft Symbol (3,0) cmap subtable. A symbolic TrueType font with a single cmap subtable passes; one with no cmap subtable is left to symbolic-truetype-has-cmap. Fonts that are not embedded are left to fonts-embedded. When the font flags do not say whether the font is symbolic, or when the font program or cmap directory cannot be read, the rule is undecided unless the cmap table already satisfies the requirement.",
		Clause:      "7.21.6", Conditions: []string{"31-026"},
		Remediation: "Either include a Microsoft Symbol (3,0) cmap subtable in the embedded symbolic TrueType font program or keep only a single cmap subtable. If the font is actually non-symbolic, mark it as non-symbolic in its Flags and declare MacRomanEncoding or WinAnsiEncoding.",
	}),
	conformance(Definition{
		ID:          "text-maps-to-unicode",
		Title:       "Characters map to Unicode",
		Description: "Two things are true for every font that text uses, including text inside Formula elements (clause 7.7) and invisible text. First, its ToUnicode CMap has every character code of the text (7.21.7). Fonts that do not need one are left out: those with MacRomanEncoding, MacExpertEncoding or WinAnsiEncoding, Type 1 and Type 3 fonts whose glyph names in the text are all in the Adobe Glyph List or in the Symbol font of ISO 32000-1, Annex D, non-symbolic TrueType fonts, and composite fonts with the character collections Adobe-GB1, Adobe-CNS1, Adobe-Japan1 and Adobe-Korea1. Codes of different lengths are different codes, and each needs an entry of its own length in the CMap. For composite fonts a codespace range of the CMap has to cover the code strictly. For a simple font whose complete ToUnicode CMap declares a two-byte codespace range such as <0000>-<FFFF> covering the code byte-by-byte, a non-conflicting one-byte entry mapping to a valid Unicode character is accepted. Otherwise, when the CMap has an entry for a code and no range has that code, the two contradict each other, proving no character and no missing one, so the rule is undecided unless something else settles it. Second, every code of the text leads to a character in one of the ways of ISO 32000-1, 9.10.2 (7.2 and 7.7), also in a font that needs no ToUnicode CMap, unless an ActualText replaces that text (for Formula elements, Alt does not replace character mapping, whereas ActualText does for 7.2 and 7.7 though never for 7.21.7). The rule is undecided when that ActualText is empty, or when only the parent tree leads to it. A link of the parent tree from a form to an element is about another page when that element has an object reference or marked content for the form there, and then it does not count. The ActualText for an annotation is for its appearance only, and the rule is undecided when the structure tree and the parent tree disagree about it. It is also undecided when only a glyph name tells the character and this is not clearly one of these ways. It is one for a font that has MacRomanEncoding, MacExpertEncoding or WinAnsiEncoding as its encoding or base encoding, also for the names that Differences puts in, and for a font whose Differences has only names of the standard Latin character set and the Symbol font. uacheck has no CMaps for the four collections and does not read the glyph names in font programs. Where only these can tell, the rule is undecided. Whether the characters are the right ones is not looked at.",
		Clause:      "7.21.7", AlsoClause: "7.2", Conditions: []string{"10-001", "17-003", "31-027"},
		Remediation: "Export the document again with a setting that embeds each font with a ToUnicode CMap, or add the missing codes to that CMap with the characters that the text means. A finding lists the first of these codes. When the CMap has entries for them but its codespace ranges leave them out, make the ranges and the entries match the Encoding: for a simple font, codes of one byte and the range <00>-<FF>. An ActualText is no repair for a font that needs a ToUnicode CMap. Without a program that can do either, use another font for this text.",
	}),
	conformance(Definition{
		ID:          "tounicode-no-invalid-values",
		Title:       "ToUnicode has only useful values",
		Description: "The ToUnicode CMap of every font that text uses, also invisible text, does not have U+0000, U+FEFF or U+FFFE as a value, not even as one of several for a code. All entries of the CMap count, also those for codes that no text shows. A font without a ToUnicode CMap is left to the rule text-maps-to-unicode. The rule is undecided when a later entry of the CMap has another value for the same code, when the CMap builds on another one, or when it could not be read to its end, unless something else in it is certain to fail.",
		Clause:      "7.21.7", Conditions: []string{"31-028", "31-029"},
		Remediation: "In the ToUnicode CMap, give each of these codes the character that it stands for, or remove the entry when no text uses the code. If you cannot edit the CMap, export the document again with another program or font.",
	}),
}
