package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func outlineUTF16BEHex(parts ...any) string {
	b := []byte{0xfe, 0xff}
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			for _, u := range utf16.Encode([]rune(v)) {
				b = binary.BigEndian.AppendUint16(b, u)
			}
		case []byte:
			b = append(b, v...)
		}
	}
	return "<" + strings.ToUpper(hex.EncodeToString(b)) + ">"
}

func outlineLangEsc(code string) []byte {
	out := make([]byte, 0, 4+len(code))
	out = append(out, 0x00, 0x1b)
	out = append(out, code...)
	out = append(out, 0x00, 0x1b)
	return out
}

// TestOutlineLanguageCLIExercisesCheckShowExplainAndRepairs verifies the native
// outline-text-declares-language rule end-to-end through check, show and explain:
// real exit codes, truthful object locations, stable IDs across partial repair,
// no raw private bookmark text in output, and unchanged document-language rules.
func TestOutlineLanguageCLIExercisesCheckShowExplainAndRepairs(t *testing.T) {
	needsSafeInput(t)
	const outlineRule = "outline-text-declares-language"
	const docLangWellFormed = "document-language-well-formed"

	// Build an otherwise clean PDF/UA-1 document so exit codes reflect outline
	// findings cleanly. Objects 1..16 come from CatalogObjects; extra objects
	// start at 17.
	file := func(catalogLang, outlines string, extra ...string) []byte {
		xmp := strings.Replace(pdftest.CatalogXMP, `xml:lang="x-default"`, `xml:lang="en-US"`, 1)
		objects := pdftest.CatalogObjects(xmp)
		if catalogLang != "" {
			objects[0] = strings.Replace(objects[0], "/Lang (en-US)", catalogLang, 1)
		} else {
			objects[0] = strings.Replace(objects[0], "/Lang (en-US)", "", 1)
		}
		if outlines != "" {
			objects[0] = strings.Replace(objects[0], "/MarkInfo << /Marked true >>", "/MarkInfo << /Marked true >> "+outlines, 1)
		}
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		objects = append(objects, extra...)
		return pdftest.SerializeWithInfo(objects, 14)
	}

	// Explain cites clause 7.2, Matterhorn 11-003, catalog Lang and Unicode escapes.
	var explained, errLog bytes.Buffer
	if code := runExplain([]string{outlineRule}, &explained, &errLog); code != ExitOK {
		t.Fatalf("explain %s: exit %d %s", outlineRule, code, errLog.String())
	}
	for _, want := range []string{"7.2", "11-003", "Lang", "escape"} {
		if !strings.Contains(explained.String(), want) {
			t.Errorf("explain %s missing %q:\n%s", outlineRule, want, explained.String())
		}
	}

	dir := t.TempDir()
	// Object 17: Outlines root; 18: "Confidential Alpha"; 19: "Confidential Beta".
	path := writePDF(t, dir, "outline.pdf", file(
		"",
		"/Outlines 17 0 R",
		"<< /Type /Outlines /First 18 0 R /Last 19 0 R /Count 2 >>",
		"<< /Title (Confidential Alpha) /Parent 17 0 R /Next 19 0 R >>",
		"<< /Title (Confidential Beta) /Parent 17 0 R >>",
	))

	code, out, _ := check("-format", "json", path)
	before := decodeReport(t, out)
	if code != ExitFindings || before.Verdict != rule.VerdictFail {
		t.Fatalf("before: exit %d verdict %s\n%s", code, before.Verdict, out)
	}
	if strings.Contains(out, "Confidential") {
		t.Fatalf("check output leaked raw private bookmark text:\n%s", out)
	}
	var outlineFindings []rule.Finding
	for _, f := range before.Findings {
		if f.RuleID == outlineRule {
			outlineFindings = append(outlineFindings, f)
		}
	}
	if len(outlineFindings) != 2 {
		t.Fatalf("got %d outline findings, want 2:\n%s", len(outlineFindings), out)
	}
	if outlineFindings[0].Code != "language-missing" || outlineFindings[0].Location.Page != 0 || outlineFindings[0].Location.On != rule.OnDocument {
		t.Fatalf("finding 0 = %+v", outlineFindings[0])
	}
	if outlineFindings[1].Code != "language-missing" || outlineFindings[1].Location.On != rule.OnDocument || outlineFindings[1].IDMayMove {
		t.Fatalf("finding 1 = %+v", outlineFindings[1])
	}
	betaID := outlineFindings[1].ID

	// show resolves Alpha and Beta finding IDs with truthful object references and no raw text.
	sCode, sOut, _ := show(path, outlineFindings[0].ID, "-format", "json")
	shownAlpha := decodeShown(t, sOut)
	if sCode != ExitFindings || !shownAlpha.Found || shownAlpha.Finding.Location.Object != "18 0 R" || shownAlpha.Finding.Facts["outline_path"] != "1" {
		t.Fatalf("show alpha: exit %d shown %+v\n%s", sCode, shownAlpha, sOut)
	}
	sCode, sOut, _ = show(path, betaID, "-format", "json")
	shown := decodeShown(t, sOut)
	if sCode != ExitFindings || !shown.Found || shown.Finding.RuleID != outlineRule || shown.Finding.Code != "language-missing" || shown.Finding.Location.Object != "19 0 R" || shown.Finding.Facts["outline_path"] != "2" {
		t.Fatalf("show %s: exit %d shown %+v\n%s", betaID, sCode, shown, sOut)
	}
	if strings.Contains(sOut, "Confidential") {
		t.Fatalf("show output leaked raw private bookmark text:\n%s", sOut)
	}

	// Partial repair: give Alpha a complete UTF-16BE inline language override and
	// shift Beta to object 20. Beta's finding ID must stay identical.
	writePDF(t, dir, "outline.pdf", file(
		"",
		"/Outlines 17 0 R",
		"<< /Type /Outlines /First 18 0 R /Last 20 0 R /Count 2 >>",
		"<< /Title "+outlineUTF16BEHex(outlineLangEsc("en"), "Confidential Alpha")+" /Parent 17 0 R /Next 20 0 R >>",
		"<< /Unused true >>",
		"<< /Title (Confidential Beta) /Parent 17 0 R >>",
	))
	code, out, _ = check("-format", "json", path)
	partial := decodeReport(t, out)
	if code != ExitFindings || partial.Verdict != rule.VerdictFail {
		t.Fatalf("partial: exit %d verdict %s\n%s", code, partial.Verdict, out)
	}
	outlineFindings = nil
	for _, f := range partial.Findings {
		if f.RuleID == outlineRule {
			outlineFindings = append(outlineFindings, f)
		}
	}
	if len(outlineFindings) != 1 || outlineFindings[0].ID != betaID {
		t.Fatalf("partial repair shifted Beta finding: got %+v, want ID %s", outlineFindings, betaID)
	}
	sCode, sOut, _ = show(path, betaID, "-format", "json")
	shownMoved := decodeShown(t, sOut)
	if sCode != ExitFindings || !shownMoved.Found || shownMoved.Finding.Location.Object != "20 0 R" {
		t.Fatalf("show moved Beta: exit %d shown %+v\n%s", sCode, shownMoved, sOut)
	}

	for _, tc := range []struct {
		name      string
		lang      string
		outlines  string
		extra     []string
		wantExit  int
		wantVerd  rule.Verdict
		wantCodes []string
	}{
		{
			name:     "catalog Lang passes both bookmarks",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title (Alpha) /Parent 17 0 R /Count -1 /First 19 0 R /Last 19 0 R >>",
				"<< /Title (Beta) /Parent 18 0 R >>",
			},
			wantExit: ExitOK,
			wantVerd: rule.VerdictNoFailuresFound,
		},
		{
			name:     "complete UTF-16BE inline override passes without catalog Lang",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("en"), "Hello ", outlineLangEsc("fr"), "Bonjour") + " /Parent 17 0 R >>",
			},
			wantExit: ExitOK,
			wantVerd: rule.VerdictNoFailuresFound,
		},
		{
			name:     "partial UTF-16BE inline override fails without catalog Lang",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title " + outlineUTF16BEHex("Hello ", outlineLangEsc("fr"), "Bonjour") + " /Parent 17 0 R >>",
			},
			wantExit:  ExitFindings,
			wantVerd:  rule.VerdictFail,
			wantCodes: []string{"fail:title-language-partial"},
		},
		{
			name:     "malformed UTF-16BE language escape is undecided even with catalog Lang",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title <FEFF001B656E0041> /Parent 17 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:title-language-escape-invalid"},
		},
		{
			name:     "blank title without catalog Lang is not applicable",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title (   ) /Parent 17 0 R >>",
			},
			wantExit: ExitOK,
			wantVerd: rule.VerdictNoFailuresFound,
		},
		{
			name:     "missing required Title is undecided even with catalog Lang",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Parent 17 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:title-missing"},
		},
		{
			name:     "broken child branch preserves decided sibling failure alongside local uncertainty",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 19 0 R /Count 2 >>",
				"<< /Title (One) /Parent 17 0 R /First (broken) /Next 19 0 R >>",
				"<< /Title (Two) /Parent 17 0 R >>",
			},
			wantExit:  ExitFindings,
			wantVerd:  rule.VerdictFail,
			wantCodes: []string{"fail:language-missing", "fail:language-missing", "undecided:outline-branch-wrong-type"},
		},
		{
			name:     "null catalog Lang fails with language-null",
			lang:     "/Lang null",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title (One) /Parent 17 0 R >>",
			},
			wantExit:  ExitFindings,
			wantVerd:  rule.VerdictFail,
			wantCodes: []string{"fail:language-null"},
		},
		{
			name:     "disconnected Last with passing inline item is incomplete",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 19 0 R /Count 2 >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("en"), "A") + " /Parent 17 0 R >>",
				"<< /Title (Two) /Parent 17 0 R /Prev 18 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:outline-last-mismatch"},
		},
		{
			name:     "Last and Count without First is incomplete",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /Last 18 0 R /Count 1 >>",
				"<< /Title (One) /Parent 17 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:outline-missing-first"},
		},
		{
			name:     "unrecognized inline code zz is incomplete without catalog Lang",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("zz"), "A") + " /Parent 17 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:title-language-code-unrecognized"},
		},
		{
			name:     "unrecognized inline code zz is incomplete even with catalog Lang",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("zz"), "A") + " /Parent 17 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:title-language-code-unrecognized"},
		},
		{
			name:     "historical inline language Bh and reserved region enFq are incomplete even with catalog Lang",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 19 0 R /Count 2 >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("Bh"), "Confidential One") + " /Parent 17 0 R /Next 19 0 R >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("enFq"), "Confidential Two") + " /Parent 17 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:title-language-code-unrecognized", "undecided:title-language-code-unrecognized"},
		},
		{
			name:     "unverifiable inline code enSU preserves confirmed sibling failure",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 19 0 R /Count 2 >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("enSU"), "Confidential One") + " /Parent 17 0 R /Next 19 0 R >>",
				"<< /Title (Confidential Two) /Parent 17 0 R >>",
			},
			wantExit:  ExitFindings,
			wantVerd:  rule.VerdictFail,
			wantCodes: []string{"fail:language-missing", "undecided:title-language-code-unrecognized"},
		},
		{
			name:     "active inline enUS and nbNO pass cleanly without catalog Lang",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 19 0 R /Count 2 >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("enUS"), "Hello") + " /Parent 17 0 R /Next 19 0 R >>",
				"<< /Title " + outlineUTF16BEHex(outlineLangEsc("nbNO"), "Hei") + " /Parent 17 0 R >>",
			},
			wantExit: ExitOK,
			wantVerd: rule.VerdictNoFailuresFound,
		},
		{
			name:     "written null First with Last and Count is incomplete",
			lang:     "",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First null /Last 18 0 R /Count 1 >>",
				"<< /Title (One) /Parent 17 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:outline-missing-first"},
		},
		{
			name:     "Last pointing to deepest pre-order descendant in closed subtree passes",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 20 0 R /Count 1 >>",
				"<< /Title (One) /Parent 17 0 R /Count -1 /First 19 0 R /Last 20 0 R >>",
				"<< /Title (One-One) /Parent 18 0 R /First 20 0 R /Last 20 0 R >>",
				"<< /Title (One-One-One) /Parent 19 0 R >>",
			},
			wantExit: ExitOK,
			wantVerd: rule.VerdictNoFailuresFound,
		},
		{
			name:     "Last pointing to earlier visited immediate sibling passes",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 2 >>",
				"<< /Title (One) /Parent 17 0 R /Next 19 0 R >>",
				"<< /Title (Two) /Parent 17 0 R >>",
			},
			wantExit: ExitOK,
			wantVerd: rule.VerdictNoFailuresFound,
		},
		{
			name:     "cross-branch Last stays incomplete",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 20 0 R /Count 2 >>",
				"<< /Title (One) /Parent 17 0 R /First 19 0 R /Last 19 0 R /Next 20 0 R >>",
				"<< /Title (One-One) /Parent 18 0 R >>",
				"<< /Title (Two) /Parent 17 0 R /First 21 0 R /Last 19 0 R >>",
				"<< /Title (Two-One) /Parent 20 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:outline-last-mismatch"},
		},
		{
			name:     "container self-reference Last stays incomplete",
			lang:     "/Lang (en-US)",
			outlines: "/Outlines 17 0 R",
			extra: []string{
				"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
				"<< /Title (One) /Parent 17 0 R /First 19 0 R /Last 18 0 R >>",
				"<< /Title (One-One) /Parent 18 0 R >>",
			},
			wantExit:  ExitIncomplete,
			wantVerd:  rule.VerdictIncomplete,
			wantCodes: []string{"undecided:outline-last-mismatch"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePDF(t, dir, "outline.pdf", file(tc.lang, tc.outlines, tc.extra...))
			code, out, _ := check("-format", "json", path)
			if strings.Contains(out, "Confidential") {
				t.Fatalf("check output leaked raw private bookmark text:\n%s", out)
			}
			rep := decodeReport(t, out)
			var gotCodes []string
			for _, f := range rep.Findings {
				if f.RuleID == outlineRule {
					gotCodes = append(gotCodes, string(f.Outcome)+":"+f.Code)
				}
			}
			if code != tc.wantExit || rep.Verdict != tc.wantVerd || strings.Join(gotCodes, ",") != strings.Join(tc.wantCodes, ",") {
				t.Fatalf("exit %d verdict %s outline=%v, want exit %d verdict %s outline=%v\n%s",
					code, rep.Verdict, gotCodes, tc.wantExit, tc.wantVerd, tc.wantCodes, out)
			}
		})
	}

	// Verify document-language-well-formed still fails independently when catalog
	// Lang has invalid syntax, while outline-text-declares-language passes on it.
	writePDF(t, dir, "outline.pdf", file(
		"/Lang (not_a_language)",
		"/Outlines 17 0 R",
		"<< /Type /Outlines /First 18 0 R /Last 18 0 R /Count 1 >>",
		"<< /Title (Chapter 1) /Parent 17 0 R >>",
	))
	code, out, _ = check("-format", "json", path)
	rep := decodeReport(t, out)
	if code != ExitFindings || rep.Verdict != rule.VerdictFail {
		t.Fatalf("invalid syntax Lang: exit %d verdict %s\n%s", code, rep.Verdict, out)
	}
	sawDocLangFail := false
	for _, f := range rep.Findings {
		if f.RuleID == outlineRule {
			t.Errorf("outline rule must not validate document language syntax: %+v", f)
		}
		if f.RuleID == docLangWellFormed && f.Outcome == rule.OutcomeFail {
			sawDocLangFail = true
		}
	}
	if !sawDocLangFail {
		t.Fatalf("expected %s failure for invalid catalog Lang syntax:\n%s", docLangWellFormed, out)
	}

	// Verify 10,001-item outline where the 10,000th item has a child and no Next:
	// without Lang it must fail (exit 1) with 10,000 confirmed failures and
	// outline-item-limit rather than stopping with error:rule-stopped (exit 6);
	// with Lang it must return incomplete (exit 6) with undecided:outline-item-limit.
	build10001 := func(lang string) []byte {
		const topCount = 10_000
		const rootObj = 17
		const firstObj = 18
		lastTopObj := firstObj + topCount - 1
		childObj := firstObj + topCount
		extra := make([]string, 0, topCount+2)
		extra = append(extra, fmt.Sprintf("<< /Type /Outlines /First %d 0 R /Last %d 0 R /Count %d >>", firstObj, lastTopObj, topCount))
		for i := range topCount {
			objNum := firstObj + i
			if i+1 < topCount {
				extra = append(extra, fmt.Sprintf("<< /Title (Item %d) /Parent %d 0 R /Next %d 0 R >>", i+1, rootObj, objNum+1))
			} else {
				extra = append(extra, fmt.Sprintf("<< /Title (Item %d) /Parent %d 0 R /First %d 0 R /Last %d 0 R >>", i+1, rootObj, childObj, childObj))
			}
		}
		extra = append(extra, fmt.Sprintf("<< /Title (Child) /Parent %d 0 R >>", lastTopObj))
		return file(lang, fmt.Sprintf("/Outlines %d 0 R", rootObj), extra...)
	}

	t.Run("10000th item with child and no Next fails cleanly without Lang", func(t *testing.T) {
		p := writePDF(t, dir, "limit-first-nolang.pdf", build10001(""))
		code, out, _ := check("-rules", "-format", "json", p)
		rep := decodeReport(t, out)
		if code != ExitFindings || rep.Verdict != rule.VerdictFail {
			t.Fatalf("got exit %d verdict %s, want exit %d verdict %s", code, rep.Verdict, ExitFindings, rule.VerdictFail)
		}
		var foundRule bool
		for _, r := range rep.Rules {
			if r.RuleID == outlineRule {
				foundRule = true
				if r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Failed: 10_000}) {
					t.Fatalf("rule %s = %+v, want fail with Failed=10000", outlineRule, r)
				}
			}
		}
		if !foundRule {
			t.Fatalf("rule %s missing from report", outlineRule)
		}
		for _, f := range rep.Findings {
			if f.RuleID == outlineRule && f.Code == "rule-stopped" {
				t.Fatalf("unexpected rule-stopped finding: %+v", f)
			}
		}
	})

	t.Run("10000th item with child and no Next is undecided with catalog Lang", func(t *testing.T) {
		p := writePDF(t, dir, "limit-first-lang.pdf", build10001("/Lang (en-US)"))
		code, out, _ := check("-rules", "-format", "json", p)
		rep := decodeReport(t, out)
		if code != ExitIncomplete || rep.Verdict != rule.VerdictIncomplete {
			t.Fatalf("got exit %d verdict %s, want exit %d verdict %s", code, rep.Verdict, ExitIncomplete, rule.VerdictIncomplete)
		}
		var gotCodes []string
		for _, f := range rep.Findings {
			if f.RuleID == outlineRule {
				gotCodes = append(gotCodes, string(f.Outcome)+":"+f.Code)
			}
		}
		if strings.Join(gotCodes, ",") != "undecided:outline-item-limit" {
			t.Fatalf("findings = %v, want [undecided:outline-item-limit]", gotCodes)
		}
		for _, r := range rep.Rules {
			if r.RuleID == outlineRule && (r.Outcome != rule.OutcomeUndecided || r.Counts != (rule.Counts{Passed: 10_000})) {
				t.Fatalf("rule %s = %+v, want undecided with Passed=10000", outlineRule, r)
			}
		}
	})
}
