package main

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

const (
	declaresEncoding = "non-symbolic-truetype-font-declares-encoding"
	standardNames    = "non-symbolic-truetype-names-standard"
	declaresNone     = "symbolic-truetype-font-declares-no-encoding"

	keepsText     = " Every character code of its text has to give the intended character. If that is not possible this way, generate the font and the text again together."
	keepsTextFix  = " Every character code of the text has to give the intended character. Where that is not possible this way, generate the font and the text again together."
	keepDict      = "keep the dictionary in Encoding, with any Differences. Its BaseEncoding has to be MacRomanEncoding or WinAnsiEncoding, and the glyph names in Differences have to be in the Adobe Glyph List." + keepsText
	fixOfEncoding = "Fix: If Encoding is a dictionary, keep it with its Differences and set only its BaseEncoding to MacRomanEncoding or WinAnsiEncoding. A name in place of the dictionary can change the text. In any other case, set Encoding itself to one of the two. If the font is one of symbols, mark it as symbolic in its Flags and remove its Encoding, if it has one." + keepsTextFix
	fixOfNames    = "Fix: Replace each of these names with the one that the Adobe Glyph List has for the same character, and keep the other entries of Differences. If the font is one of symbols, mark it as symbolic in its Flags and remove its Encoding." + keepsTextFix
	fixOfSymbolic = "Fix: Remove the Encoding entry from the font. If all its characters belong to the standard Latin set, mark it as non-symbolic in its Flags instead. Then its Encoding or, when that is a dictionary, its BaseEncoding has to be MacRomanEncoding or WinAnsiEncoding. Keep any Differences; the glyph names in it have to be in the Adobe Glyph List." + keepsTextFix
)

// withFont is a page with the code of the letter A in a TrueType font.
func withFont(flags, encoding string) []byte {
	return pdftest.Annotated("", []string{"/Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"},
		pdftest.Stream("", "BT /F 9 Tf (A) Tj ET"),
		"<< /Type /Font /Subtype /TrueType /BaseFont /Sample "+encoding+" /FontDescriptor << /Type /FontDescriptor /Flags "+flags+" >> >>")
}

// fontAdvice returns what the text report says about the font for each rule: the message of
// the finding, and the repair for a failure.
func fontAdvice(t *testing.T, path string) map[string][]string {
	t.Helper()
	_, out, log := check(path)
	if log != "" {
		t.Fatal(log)
	}
	got, id := map[string][]string{}, ""
	for line := range strings.Lines(out) {
		heading := !strings.HasPrefix(line, "    ")
		line = strings.TrimSpace(line)
		if heading {
			id = strings.TrimSuffix(line[strings.LastIndex(line, "[")+1:], "]")
		} else if id == declaresEncoding || id == standardNames || id == declaresNone {
			if message, ok := strings.CutPrefix(line, "- font Sample, page 1: "); ok {
				line = message[:strings.LastIndex(message, " [")]
			}
			got[id] = append(got[id], line)
		}
	}
	return got
}

// The advice for a dictionary keeps what the codes of the text mean. Here Differences gives
// the code of A the glyph B. An encoding name instead of the dictionary has no finding
// either, but changes the text to A, so the advice warns of that.
func TestAdviceKeepsDifferences(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	const message = "BaseEncoding in the Encoding of this TrueType font is neither MacRomanEncoding nor WinAnsiEncoding. Its flags say that it is non-symbolic, so " + keepDict
	path := writePDF(t, dir, "before.pdf", withFont("32", "/Encoding << /BaseEncoding /StandardEncoding /Differences [65 /B] >>"))
	if got := fontAdvice(t, path); len(got) != 1 || !slices.Equal(got[declaresEncoding], []string{message, fixOfEncoding}) {
		t.Errorf("check: %q", got)
	}
	_, out, _ := check("-format", "json", path)
	findings := decodeReport(t, out).Findings
	i := slices.IndexFunc(findings, func(f rule.Finding) bool { return f.RuleID == declaresEncoding })
	if i < 0 {
		t.Fatalf("no finding: %s", out)
	}
	_, out, _ = show(path, findings[i].ID, "-format", "json")
	if s := decodeShown(t, out); s.Finding == nil || s.Finding.Message != message || s.Guidance == nil || "Fix: "+s.Guidance.Remediation != fixOfEncoding {
		t.Errorf("show: %s", out)
	}

	for _, tt := range []struct {
		name, encoding string
		glyphB         bool
	}{
		{"before", "/Encoding << /BaseEncoding /StandardEncoding /Differences [65 /B] >>", true},
		{"repaired", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /B] >>", true},
		{"dictionary replaced", "/Encoding /WinAnsiEncoding", false},
	} {
		path := writePDF(t, dir, tt.name+".pdf", withFont("32", tt.encoding))
		if got := fontAdvice(t, path); len(got) > 0 != (tt.name == "before") {
			t.Errorf("%s: %q", tt.name, got)
		}
		var out, log bytes.Buffer
		if code := runStructure([]string{path}, &out, &log, testWorkerInvocation); code != ExitOK || log.Len() > 0 {
			t.Fatalf("%s: exit %d, %s", tt.name, code, log.String())
		}
		if got := strings.Contains(out.String(), `"glyph_name_bytes": "Qg=="`); got != tt.glyphB { // B
			t.Errorf("%s: the glyph of the text is B: %v", tt.name, got)
		}
	}
}

// The flags of the font say that it is symbolic and that it is not. A reader who follows
// the advice for either kind gets a font without findings. Correct flags alone do not help
// when the encoding is wrong, so nothing in the report may say that they do.
func TestAdviceForUnclearFontFlags(t *testing.T) {
	needsSafeInput(t)
	const (
		listed   = "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /Aacute] >>"
		unlisted = "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /g12] >>"

		unknown = " uacheck does not know whether the font is symbolic, because Flags in its font descriptor has both the Symbolic and the Nonsymbolic bit. Correct that."
		remove  = " If the font is symbolic, also remove its Encoding. If the font is non-symbolic, "
		named   = unknown + remove + "its Encoding has to be MacRomanEncoding or WinAnsiEncoding." + keepsText
		dict    = unknown + remove + keepDict
		present = "This TrueType font has an Encoding. A symbolic font may not have one, and a non-symbolic font needs one."
		wrong   = " That is wrong for a non-symbolic font, and a symbolic font may have no Encoding at all."
	)
	dir := t.TempDir()
	advice := func(flags, encoding string) map[string][]string {
		t.Helper()
		return fontAdvice(t, writePDF(t, dir, "font.pdf", withFont(flags, encoding)))
	}
	for _, tt := range []struct {
		name, encoding string
		want           map[string][]string
	}{
		{"wrong name", "/Encoding /StandardEncoding", map[string][]string{
			declaresEncoding: {"The Encoding of this TrueType font is neither MacRomanEncoding nor WinAnsiEncoding nor a dictionary." + wrong + named, fixOfEncoding},
			declaresNone:     {present + named},
		}},
		{"wrong base", "/Encoding << /BaseEncoding /StandardEncoding /Differences [65 /B] >>", map[string][]string{
			declaresEncoding: {"BaseEncoding in the Encoding of this TrueType font is neither MacRomanEncoding nor WinAnsiEncoding." + wrong + dict, fixOfEncoding},
			declaresNone:     {present + dict},
		}},
		{"no base", "/Encoding << /Differences [65 /B] >>", map[string][]string{
			declaresEncoding: {"The Encoding of this TrueType font is a dictionary without a BaseEncoding." + wrong + dict, fixOfEncoding},
			declaresNone:     {present + dict},
		}},
		{"unlisted name", unlisted, map[string][]string{
			standardNames: {"Differences in the Encoding of this TrueType font has glyph names that are not in the Adobe Glyph List." + wrong + dict, fixOfNames},
			declaresNone:  {present + dict},
		}},
		{"right for a non-symbolic font", listed, map[string][]string{declaresNone: {present + dict}}},
		{"none", "", map[string][]string{declaresEncoding: {
			"This TrueType font has no Encoding. A non-symbolic font needs one, and a symbolic font may not have one." + unknown + " If the font is non-symbolic, it needs an Encoding: MacRomanEncoding or WinAnsiEncoding." + keepsText,
		}}},
	} {
		got := advice("36", tt.encoding)
		for _, id := range []string{declaresEncoding, standardNames, declaresNone} {
			if !slices.Equal(got[id], tt.want[id]) {
				t.Errorf("%s, %s:\n got %q\nwant %q", tt.name, id, got[id], tt.want[id])
			}
		}
	}
	for _, tt := range []struct {
		name, flags, encoding string
		wrong                 bool
	}{
		{"non-symbolic", "32", listed, false},
		{"non-symbolic, by name", "32", "/Encoding /MacRomanEncoding", false},
		{"symbolic", "4", "", false},
		{"only the flags, non-symbolic", "32", "/Encoding /StandardEncoding", true},
		{"only the flags, symbolic", "4", "/Encoding /StandardEncoding", true},
		{"only the flags, non-symbolic, unlisted name", "32", unlisted, true},
		{"only the flags, symbolic, unlisted name", "4", unlisted, true},
	} {
		if got := advice(tt.flags, tt.encoding); len(got) > 0 != tt.wrong {
			t.Errorf("%s: %q", tt.name, got)
		}
	}
	// The flags are clear. The advice depends on the form of the Encoding here too.
	const nonSymbolic, symbolic = " Its flags say that it is non-symbolic, so ", "This TrueType font has an Encoding, but its flags say that it is symbolic. Remove the Encoding. If the font has only characters of the standard Latin set, correct the flags instead, and then "
	for _, tt := range []struct {
		flags, encoding, rule string
		want                  []string
	}{
		{"32", "/Encoding /StandardEncoding", declaresEncoding, []string{"The Encoding of this TrueType font is neither MacRomanEncoding nor WinAnsiEncoding nor a dictionary." + nonSymbolic + "its Encoding has to be MacRomanEncoding or WinAnsiEncoding." + keepsText, fixOfEncoding}},
		{"32", "", declaresEncoding, []string{"This TrueType font has no Encoding." + nonSymbolic + "it needs an Encoding: MacRomanEncoding or WinAnsiEncoding." + keepsText, fixOfEncoding}},
		{"32", unlisted, standardNames, []string{"Differences in the Encoding of this TrueType font has glyph names that are not in the Adobe Glyph List." + nonSymbolic + "replace each of them with the name that the list has for the same character, and keep the other entries." + keepsText, fixOfNames}},
		{"4", "/Encoding /WinAnsiEncoding", declaresNone, []string{symbolic + "its Encoding has to be MacRomanEncoding or WinAnsiEncoding." + keepsText, fixOfSymbolic}},
		{"4", listed, declaresNone, []string{symbolic + keepDict, fixOfSymbolic}},
	} {
		if got := advice(tt.flags, tt.encoding); len(got) != 1 || !slices.Equal(got[tt.rule], tt.want) {
			t.Errorf("/Flags %s %s:\n got %q\nwant %q", tt.flags, tt.encoding, got, tt.want)
		}
	}
}

// The report names each wrong CMap once per rule, says how to repair it without a change of
// the text, and does not quote the name of the CMap. A reader who follows that gets a font
// without findings.
func TestAdviceForCMaps(t *testing.T) {
	needsSafeInput(t)
	const (
		embedded, modes, references = "cmap-predefined-or-embedded", "cmap-writing-mode-consistent", "cmap-references-only-predefined-cmaps"

		glyphs = " Every character code of the text has to keep its glyph. If that is not possible, generate the font and the text again together."
		merge  = " Copy the codespace ranges and mappings of the other CMap into the one that refers to it, except for codes that are mapped there already. Then remove UseCMap and usecmap there." + glyphs
	)
	cmap := func(entries, definitions string) string {
		return pdftest.Stream("/Type /CMap /CMapName /Own "+entries, "begincmap /CMapName /Own def "+definitions+" 1 begincodespacerange <00> <FF> endcodespacerange 1 begincidchar <41> 1 endcidchar endcmap")
	}
	for _, tt := range []struct {
		name, encoding, stream string
		want                   map[string]string
	}{
		{"not embedded", "/Private", "null", map[string]string{
			embedded:   "The CMap of this composite font is neither predefined nor in the file. Embed it as a stream in Encoding. The name of another CMap can change the text." + glyphs,
			references: "The CMap of this composite font is neither predefined nor in the file, so uacheck does not know whether it builds on another one.",
		}},
		{"embedded", "7 0 R", cmap("", ""), nil},
		{"other base", "7 0 R", cmap("/UseCMap /Private", "/Private usecmap"), map[string]string{
			embedded:   "The CMap of this composite font builds on another one (usecmap) that is neither predefined nor in the file. To embed it would not be enough." + merge,
			references: "The CMap of this composite font builds on another one (usecmap) that is not predefined." + merge,
		}},
		{"two bases", "7 0 R", cmap("/UseCMap 8 0 R", "/Private usecmap"), map[string]string{
			embedded:   "The CMap of this composite font builds on one CMap in its data (usecmap) and on another in its dictionary (UseCMap). The one in its data is neither predefined nor in the file. To embed it would not be enough. Find out which of the two gives the text its glyphs." + merge,
			references: "The CMap of this composite font builds on another one (usecmap) that is not predefined." + merge,
		}},
		{"predefined base in the data only", "7 0 R", cmap("", "/H usecmap"), map[string]string{
			embedded: "The CMap of this composite font builds on a predefined one in its data (usecmap), but UseCMap does not identify that. ISO 32000-1 requires it. ISO 14289-1 does not say clearly whether a CMap without it counts as embedded.",
		}},
		{"named like a predefined one", "7 0 R", cmap("/UseCMap 9 0 R", ""), map[string]string{
			references: "The CMap of this composite font builds on another one in the file (UseCMap) that has the name of a predefined CMap, but is not the same: its data has another writing mode or is no CMap file." + merge,
		}},
		{"ToUnicode with a base", "/Identity-H /ToUnicode 7 0 R", cmap("/UseCMap 8 0 R", ""), map[string]string{
			references: "The ToUnicode CMap of this composite font refers to something else than a predefined CMap, in UseCMap or with usecmap. ISO 14289-1 does not say clearly whether it forbids that for ToUnicode too.",
		}},
		{"other writing mode", "7 0 R", cmap("/WMode 1", ""), map[string]string{
			modes: "The CMap of this composite font has another writing mode (WMode) in its dictionary than in its data. The data has none, which means 0. Find out whether the text runs horizontally (0) or vertically (1), and give both that WMode. Keep the mappings of the CMap.",
		}},
		{"same writing mode", "7 0 R", cmap("/WMode 1", "/WMode 1 def"), nil},
	} {
		path := writePDF(t, t.TempDir(), "font.pdf", pdftest.Annotated("", []string{"/Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"},
			pdftest.Stream("", "BT /F 9 Tf (A) Tj ET"),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding "+tt.encoding+" /DescendantFonts [<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Sample >>] >>", tt.stream, cmap("", ""), pdftest.Stream("/CMapName /Identity-V", "begincmap endcmap")))
		_, out, _ := check("-format", "json", path)
		got := map[string]string{}
		for _, f := range decodeReport(t, out).Findings {
			if strings.HasPrefix(f.RuleID, "cmap-") {
				got[f.RuleID] += f.Message
			}
		}
		if !maps.Equal(got, tt.want) {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
		if _, out, _ := check(path); strings.Contains(out, "Private") {
			t.Errorf("%s: the report quotes the name:\n%s", tt.name, out)
		}
	}
}

// The advice for the CIDFont of a composite font keeps the glyphs of the text. A reader who
// follows it gets a font without findings. The findings say where the font is, and the
// values that the document has stay out of the report, but are in the evidence.
func TestAdviceForCIDFonts(t *testing.T) {
	needsSafeInput(t)
	const (
		registry, ordering = "composite-font-registry-matches", "composite-font-ordering-matches"
		supplement, glyphs = "composite-font-supplement-not-lower", "cidtogidmap-entry-present"

		keep     = " Every character code of the text has to keep its glyph. If that is not possible, generate the font and the text again together."
		madeFor  = " Find out for which character collection the CIDFont and the CMap were made, and correct only a CIDSystemInfo that says something else."
		together = madeFor + " If both are right, they do not belong together." + keep
		fixed    = " The CMap is predefined, so its character collection is the one in ISO 32000-1, Table 119."
		noMap    = "The CIDFont of this composite font is a TrueType font with"
		stream   = " the CIDFont needs a stream with the glyph index of each CID."

		identity = "/CIDToGIDMap /Identity"
	)
	info := func(registry, ordering, supplement string) string {
		return "/CIDSystemInfo << /Registry " + registry + " /Ordering " + ordering + " /Supplement " + supplement + " >>"
	}
	right := info("(Adobe)", "(GB1)", "2")
	for _, tt := range []struct {
		name, encoding, cidFont string
		want                    map[string]string
	}{
		{"right", "8 0 R", right + identity, nil},
		{"other values", "8 0 R", info("(Private)", "(Private)", "1") + identity, map[string]string{
			registry:   "The CIDFont and the CMap of this composite font have a different Registry in their CIDSystemInfo." + together,
			ordering:   "The CIDFont and the CMap of this composite font have a different Ordering in their CIDSystemInfo." + together,
			supplement: "The CIDFont of this composite font has a lower Supplement in its CIDSystemInfo than the CMap, so it may lack glyphs that the CMap can select." + madeFor + " If both are right, use a CIDFont for at least the Supplement of the CMap." + keep,
		}},
		{"other values with a predefined CMap", "/GBK-EUC-H", info("(Adobe)", "(Private)", "2") + identity, map[string]string{
			ordering: "The CIDFont and the CMap of this composite font have a different Ordering in their CIDSystemInfo." + fixed + together,
		}},
		{"other values with Identity-H", "/Identity-H", info("(Private)", "(Private)", "0") + identity, nil},
		{"no values", "8 0 R", identity, map[string]string{
			registry:   "The CIDFont of this composite font has no string as Registry in its CIDSystemInfo." + madeFor + keep,
			ordering:   "The CIDFont of this composite font has no string as Ordering in its CIDSystemInfo." + madeFor + keep,
			supplement: "The CIDFont or the CMap of this composite font has no integer as Supplement in its CIDSystemInfo. ISO 32000-1 requires one, but ISO 14289-1 does not say how a missing one compares.",
		}},
		{"no map", "/Identity-H", right, map[string]string{
			glyphs: noMap + "out a CIDToGIDMap. That means Identity: each CID is the index of its glyph. Add CIDToGIDMap with the name Identity, which keeps every glyph. If the text shows wrong glyphs already," + stream,
		}},
		{"other map", "/Identity-H", right + "/CIDToGIDMap /Private", map[string]string{
			glyphs: noMap + " a CIDToGIDMap that is neither a stream nor the name Identity. Find out which glyphs its CIDs stand for. Use the name Identity only if each CID is the index of its glyph. Otherwise," + stream + keep,
		}},
	} {
		page := "/Contents 6 0 R /Resources << /Font << /F 7 0 R >> >>"
		path := writePDF(t, t.TempDir(), "font.pdf", pdftest.Annotated("", []string{"", page}, pdftest.Stream("", "BT /F 9 Tf (AA) Tj ET"),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding "+tt.encoding+" /DescendantFonts [9 0 R] >>",
			pdftest.Stream("/Type /CMap /CMapName /Own "+right, "begincmap /CMapName /Own def 1 begincodespacerange <0000> <FFFF> endcodespacerange endcmap"),
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample /FontDescriptor << /Type /FontDescriptor /FontName /Sample /Flags 4 /FontFile2 10 0 R >> "+tt.cidFont+" >>", pdftest.Stream("", "")))
		_, out, _ := check("-format", "json", path)
		got := map[string]string{}
		for _, f := range decodeReport(t, out).Findings {
			if f.RuleID != registry && f.RuleID != ordering && f.RuleID != supplement && f.RuleID != glyphs {
				continue
			}
			got[f.RuleID] += f.Message
			if l := f.Location; l.On != rule.OnFont || l.Page != 2 || l.Font != "Sample" {
				t.Errorf("%s: %s is at %+v", tt.name, f.RuleID, l)
			}
			_, out, _ := show(path, f.ID)
			if quotes := f.RuleID == registry || f.RuleID == ordering; quotes && tt.name != "no values" && !strings.Contains(out, "Private") || !strings.Contains(out, "9 0 R") {
				t.Errorf("%s: the evidence of %s:\n%s", tt.name, f.RuleID, out)
			}
		}
		if !maps.Equal(got, tt.want) {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
		for _, format := range []string{"text", "json", "sarif"} {
			if _, out, _ := check("-format", format, path); strings.Contains(out, "Private") {
				t.Errorf("%s: the report as %s quotes the values:\n%s", tt.name, format, out)
			}
		}
	}
}

// The evidence of a predefined CMap has two bounds for the Supplement when the versions of PDF
// differ, and one value otherwise.
func TestShownSupplementOfPredefinedCMaps(t *testing.T) {
	needsSafeInput(t)
	const supplement = "composite-font-supplement-not-lower"
	ranged := map[string]any{"cmap_supplement_min": 2.0, "cmap_supplement_max": 4.0}
	for _, tt := range []struct {
		cmap, has string
		outcome   rule.Outcome
		want      map[string]any
	}{
		{"UniGB-UCS2-H", "1", rule.OutcomeFail, ranged},
		{"UniGB-UCS2-H", "3", rule.OutcomeUndecided, ranged},
		{"GBK-EUC-H", "1", rule.OutcomeFail, map[string]any{"cmap_supplement": 2.0}},
	} {
		path := writePDF(t, t.TempDir(), "font.pdf", pdftest.Annotated("", []string{"/Contents 5 0 R /Resources << /Font << /F 6 0 R >> >>"},
			pdftest.Stream("", "BT /F 9 Tf (AA) Tj ET"),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding /"+tt.cmap+" /DescendantFonts [7 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Sample /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement "+tt.has+" >> >>"))
		_, out, _ := check("-format", "json", path)
		var ids []string
		for _, f := range decodeReport(t, out).Findings {
			if f.RuleID == supplement {
				ids = append(ids, f.ID)
			}
		}
		if len(ids) != 1 {
			t.Fatalf("%s %s: %d findings\n%s", tt.cmap, tt.has, len(ids), out)
		}
		_, out, _ = show(path, ids[0], "-format", "json")
		f := decodeShown(t, out).Finding
		if f == nil || f.Outcome != tt.outcome {
			t.Fatalf("%s %s: %s", tt.cmap, tt.has, out)
		}
		got := maps.Clone(f.Facts)
		maps.DeleteFunc(got, func(key string, _ any) bool { return !strings.HasPrefix(key, "cmap_supplement") })
		if !maps.Equal(got, tt.want) {
			t.Errorf("%s %s: got %v, want %v", tt.cmap, tt.has, got, tt.want)
		}
	}
}

// explain names the cases in which the rules that compare a CIDFont with its CMap are
// undecided.
func TestExplainUndecidedCIDFonts(t *testing.T) {
	const (
		notCID = "A descendant without the Subtype CIDFontType0 or CIDFontType2 is no CIDFont, and its values are not compared."
		ranged = "a CIDFont below the lowest fails, and one from the lowest to below the highest is undecided."
	)
	for id, want := range map[string][]string{
		"composite-font-registry-matches":     {notCID},
		"composite-font-ordering-matches":     {notCID},
		"composite-font-supplement-not-lower": {notCID, ranged},
	} {
		var out, log bytes.Buffer
		if code := run([]string{"explain", id}, &out, &log); code != ExitOK {
			t.Fatalf("%s: exit %d, %s", id, code, log.String())
		}
		text := strings.Join(strings.Fields(out.String()), " ")
		for _, part := range want {
			if !strings.Contains(text, part) {
				t.Errorf("%s does not say %q:\n%s", id, part, out.String())
			}
		}
	}
}
