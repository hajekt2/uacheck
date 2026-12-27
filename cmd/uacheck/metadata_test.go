package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func cliUTF16LE(s string) string {
	var out bytes.Buffer
	out.Write([]byte{0xFF, 0xFE})
	for _, u := range utf16.Encode([]rune(s)) {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], u)
		out.Write(b[:])
	}
	return out.String()
}

func cliUTF32LE(s string) string {
	var out bytes.Buffer
	out.Write([]byte{0xFF, 0xFE, 0x00, 0x00})
	for _, r := range s {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(r))
		out.Write(b[:])
	}
	return out.String()
}

// TestMetadataFindingsShowExplainAndRepairs checks check/show/explain, real exit
// codes, stable finding IDs, Table 315 declarations, unsupported XML encodings,
// safe PDF/UA-2 advice, and repairs across all three migrated XMP conformance rules.
func TestMetadataFindingsShowExplainAndRepairs(t *testing.T) {
	needsSafeInput(t)

	cleanWith := func(metaEntry, metaObj string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
		if metaEntry != "" {
			objects[0] = strings.Replace(objects[0], "/Metadata 15 0 R", metaEntry, 1)
		} else {
			objects[0] = strings.Replace(objects[0], "/Metadata 15 0 R", "", 1)
		}
		if metaObj != "" {
			objects[14] = metaObj
		}
		return pdftest.SerializeWithInfo(objects, 14)
	}

	dir := t.TempDir()
	path := writePDF(t, dir, "doc.pdf", cleanPDF())
	if code, out, log := check("-format", "json", path); code != ExitOK || log != "" || decodeReport(t, out).Verdict != rule.VerdictNoFailuresFound {
		t.Fatalf("clean baseline failed: exit %d, stderr %q\n%s", code, log, out)
	}

	// 1. Missing metadata (with Info /Title still present) fails all 3 rules with exit 1.
	writePDF(t, dir, "doc.pdf", cleanWith("", ""))
	code, out, log := check("-format", "json", path)
	rep := decodeReport(t, out)
	if code != ExitFindings || log != "" || rep.Verdict != rule.VerdictFail {
		t.Fatalf("missing metadata: exit %d, stderr %q\n%s", code, log, out)
	}
	wantMissing := map[string]string{
		"metadata-stream-present":           "metadata-stream-missing",
		"pdf-ua-version-identifier-present": "metadata-stream-missing",
		"document-title-metadata":           "metadata-stream-missing",
	}
	missingIDs := map[string]string{}
	for _, f := range rep.Findings {
		if want, ok := wantMissing[f.RuleID]; ok {
			if f.Code != want || f.Location.On != rule.OnDocument || f.Outcome != rule.OutcomeFail {
				t.Errorf("%s finding = %+v, want fail %s on document", f.RuleID, f, want)
			}
			missingIDs[f.RuleID] = f.ID
		}
	}
	if len(missingIDs) != 3 {
		t.Fatalf("got %d metadata findings, want 3: %+v", len(missingIDs), missingIDs)
	}

	// Null Metadata produces the exact same stable finding IDs as absent Metadata.
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata null", ""))
	for ruleID, findingID := range missingIDs {
		code, out, _ := show(path, findingID, "-format", "json")
		if s := decodeShown(t, out); code != ExitFindings || !s.Found || s.Finding.RuleID != ruleID {
			t.Errorf("null metadata show %s (%s): exit %d\n%s", ruleID, findingID, code, out)
		}
	}

	// Repair restores exit 0 and removes all 3 findings from show.
	writePDF(t, dir, "doc.pdf", cleanPDF())
	for ruleID, findingID := range missingIDs {
		code, out, _ := show(path, findingID, "-format", "json")
		if s := decodeShown(t, out); code != ExitOK || s.Found {
			t.Errorf("repaired show %s (%s): exit %d\n%s", ruleID, findingID, code, out)
		}
	}

	// 2. Table 315: missing Type fails metadata-stream-present while part and title still pass.
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Subtype /XML", pdftest.CatalogXMP)))
	code, out, log = check("-format", "json", "-rules", path)
	rep = decodeReport(t, out)
	if code != ExitFindings || log != "" || rep.Verdict != rule.VerdictFail {
		t.Fatalf("missing Type: exit %d, stderr %q\n%s", code, log, out)
	}
	var missingTypeID string
	for _, f := range rep.Findings {
		if f.RuleID == "metadata-stream-present" {
			missingTypeID = f.ID
			if f.Code != "metadata-type-missing" || f.Location.On != rule.OnDocument || f.Outcome != rule.OutcomeFail {
				t.Errorf("missing Type finding = %+v", f)
			}
		}
		if f.RuleID == "pdf-ua-version-identifier-present" || f.RuleID == "document-title-metadata" {
			t.Errorf("sibling rule %s should pass when XMP is valid despite missing Type: %+v", f.RuleID, f)
		}
	}
	if missingTypeID == "" {
		t.Fatal("missing metadata-stream-present finding for missing Type")
	}
	if code, out, _ := show(path, missingTypeID, "-format", "text"); code != ExitFindings || !strings.Contains(out, "Type to /Metadata") {
		t.Errorf("show missing Type: exit %d\n%s", code, out)
	}

	// Wrong Type /Foo with clear PDF/UA-2 fails stream AND preserves identified-as-pdf-ua-2 safely.
	part2XMP := strings.Replace(pdftest.CatalogXMP, "<pdfuaid:part>1</pdfuaid:part>", "<pdfuaid:part>2</pdfuaid:part>", 1)
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Foo /Subtype /XML", part2XMP)))
	code, out, log = check("-format", "json", path)
	rep = decodeReport(t, out)
	if code != ExitFindings || log != "" || rep.Verdict != rule.VerdictFail {
		t.Fatalf("wrong Type + part 2: exit %d, stderr %q\n%s", code, log, out)
	}
	seenTypeInvalid, seenPart2 := false, false
	for _, f := range rep.Findings {
		if f.RuleID == "metadata-stream-present" && f.Code == "metadata-type-invalid" {
			seenTypeInvalid = true
		}
		if f.RuleID == "pdf-ua-version-identifier-present" && f.Code == "identified-as-pdf-ua-2" && f.ID == "275cb75d8ade" {
			seenPart2 = true
		}
		if f.RuleID == "document-title-metadata" {
			t.Errorf("title should pass on wrong Type + part 2: %+v", f)
		}
	}
	if !seenTypeInvalid || !seenPart2 {
		t.Errorf("wrong Type + part 2 findings: typeInvalid=%t part2=%t\n%s", seenTypeInvalid, seenPart2, out)
	}

	// Missing Subtype fails metadata-stream-present and leaves part/title undecided.
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Metadata", pdftest.CatalogXMP)))
	code, out, log = check("-format", "json", path)
	rep = decodeReport(t, out)
	if code != ExitFindings || log != "" || rep.Verdict != rule.VerdictFail {
		t.Fatalf("missing Subtype: exit %d, stderr %q\n%s", code, log, out)
	}
	subtypeCodes := map[string]string{}
	for _, f := range rep.Findings {
		if _, ok := wantMissing[f.RuleID]; ok {
			subtypeCodes[f.RuleID] = string(f.Outcome) + ":" + f.Code
		}
	}
	if subtypeCodes["metadata-stream-present"] != "fail:metadata-subtype-missing" ||
		subtypeCodes["pdf-ua-version-identifier-present"] != "undecided:metadata-subtype-unsupported" ||
		subtypeCodes["document-title-metadata"] != "undecided:metadata-subtype-unsupported" {
		t.Errorf("missing Subtype outcomes = %+v", subtypeCodes)
	}

	// 3. Unsupported XML encodings (UTF-16LE BOM and UTF-32LE BOM): stream passes, part & title undecided (exit 6).
	for name, encoded := range map[string]string{
		"utf16le": cliUTF16LE(pdftest.CatalogXMP),
		"utf32le": cliUTF32LE(pdftest.CatalogXMP),
	} {
		writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", encoded)))
		code, out, log = check("-format", "json", path)
		rep = decodeReport(t, out)
		if code != ExitIncomplete || log != "" || rep.Verdict != rule.VerdictIncomplete {
			t.Fatalf("%s: exit %d, stderr %q\n%s", name, code, log, out)
		}
		if code, _, _ := check("-format", "json", "-allow-incomplete", path); code != ExitOK {
			t.Errorf("%s with -allow-incomplete: exit %d, want 0", name, code)
		}
		encIDs := map[string]string{}
		for _, f := range rep.Findings {
			if f.RuleID == "metadata-stream-present" {
				t.Errorf("%s: metadata-stream-present should pass: %+v", name, f)
			}
			if f.RuleID == "pdf-ua-version-identifier-present" || f.RuleID == "document-title-metadata" {
				if f.Outcome != rule.OutcomeUndecided || f.Code != "metadata-xml-encoding-unsupported" || f.Location.On != rule.OnDocument {
					t.Errorf("%s: %s finding = %+v", name, f.RuleID, f)
				}
				encIDs[f.RuleID] = f.ID
			}
		}
		if len(encIDs) != 2 {
			t.Fatalf("%s: expected 2 undecided encoding findings, got %+v", name, encIDs)
		}
		for _, fid := range encIDs {
			if code, out, _ := show(path, fid, "-format", "json"); code != ExitIncomplete || !decodeShown(t, out).Found {
				t.Errorf("%s show %s: exit %d\n%s", name, fid, code, out)
			}
		}
	}

	// Negative control: NUL-damaged UTF-8 XMP still fails part/title as metadata-xml-malformed (exit 1).
	nulDamaged := pdftest.CatalogXMP[:20] + "\x00" + pdftest.CatalogXMP[20:]
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", nulDamaged)))
	code, out, log = check("-format", "json", path)
	rep = decodeReport(t, out)
	if code != ExitFindings || log != "" || rep.Verdict != rule.VerdictFail {
		t.Fatalf("NUL damage: exit %d, stderr %q\n%s", code, log, out)
	}
	malformedCount := 0
	for _, f := range rep.Findings {
		if f.RuleID == "metadata-stream-present" {
			t.Errorf("NUL damage: stream presence should pass: %+v", f)
		}
		if (f.RuleID == "pdf-ua-version-identifier-present" || f.RuleID == "document-title-metadata") && f.Outcome == rule.OutcomeFail && f.Code == "metadata-xml-malformed" {
			malformedCount++
		}
	}
	if malformedCount != 2 {
		t.Errorf("NUL damage: got %d metadata-xml-malformed findings, want 2\n%s", malformedCount, out)
	}

	// 4. Unsupported filter gives undecided (exit 6, exit 0 with -allow-incomplete) on all 3 rules.
	badFilter := pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /DCTDecode", pdftest.CatalogXMP)
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", badFilter))
	code, out, log = check("-format", "json", path)
	rep = decodeReport(t, out)
	if code != ExitIncomplete || log != "" || rep.Verdict != rule.VerdictIncomplete {
		t.Fatalf("bad filter: exit %d, stderr %q\n%s", code, log, out)
	}
	if code, _, _ := check("-format", "json", "-allow-incomplete", path); code != ExitOK {
		t.Errorf("bad filter with -allow-incomplete: exit %d, want 0", code)
	}
	undecidedSeen := 0
	for _, f := range rep.Findings {
		if _, ok := wantMissing[f.RuleID]; ok {
			if f.Outcome != rule.OutcomeUndecided || f.Code != "metadata-filter-unsupported" || f.Location.On != rule.OnDocument {
				t.Errorf("%s undecided finding = %+v", f.RuleID, f)
			}
			undecidedSeen++
		}
	}
	if undecidedSeen != 3 {
		t.Errorf("saw %d undecided metadata findings, want 3", undecidedSeen)
	}

	// 5. Clear PDF/UA-2 keeps stable finding ID 275cb75d8ade, document target, and safe advice;
	// sibling metadata-stream-present and document-title-metadata still pass.
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", part2XMP)))
	code, out, log = check("-format", "json", "-rules", path)
	rep = decodeReport(t, out)
	if code != ExitFindings || log != "" || rep.Verdict != rule.VerdictFail {
		t.Fatalf("part 2: exit %d, stderr %q\n%s", code, log, out)
	}
	var part2ID string
	for _, f := range rep.Findings {
		if f.RuleID == "pdf-ua-version-identifier-present" {
			part2ID = f.ID
			if f.Code != "identified-as-pdf-ua-2" || f.ID != "275cb75d8ade" || f.Location.On != rule.OnDocument {
				t.Errorf("part 2 finding = %+v", f)
			}
		}
		if f.RuleID == "metadata-stream-present" || f.RuleID == "document-title-metadata" {
			t.Errorf("sibling rule %s should pass on part 2 file: %+v", f.RuleID, f)
		}
	}
	if part2ID == "" {
		t.Fatal("missing pdf-ua-version-identifier-present finding")
	}
	if code, out, _ := show(path, part2ID, "-format", "text"); code != ExitFindings || !strings.Contains(out, "Use a checker for PDF/UA-2") || !strings.Contains(out, "leave its identifier as it is") {
		t.Errorf("show part 2: exit %d\n%s", code, out)
	}

	// 6. Strict stream reading in CLI: contradictory Length, truncated/trailing Flate,
	// and invalid ASCII85 yield undecided (exit 6; exit 0 with -allow-incomplete) on all 3 rules,
	// while intact Flate + Identity Crypt and indirect Subtype /XML pass (exit 0).
	var flBuf bytes.Buffer
	zw := zlib.NewWriter(&flBuf)
	_, _ = zw.Write([]byte(pdftest.CatalogXMP))
	_ = zw.Close()
	fl := flBuf.Bytes()
	rawObj := func(dict string, body []byte) string {
		return "<< " + dict + " >>\nstream\n" + string(body) + "\nendstream"
	}
	for name, tc := range map[string]struct {
		obj      string
		wantCode string
	}{
		"length-9999":          {rawObj("/Type /Metadata /Subtype /XML /Length 9999", []byte(pdftest.CatalogXMP)), "object-unreadable"},
		"length-neg5":          {rawObj("/Type /Metadata /Subtype /XML /Length -5", []byte(pdftest.CatalogXMP)), "object-unreadable"},
		"length-5-plain":       {rawObj("/Type /Metadata /Subtype /XML /Length 5", []byte(pdftest.CatalogXMP)), "object-unreadable"},
		"length-10-flate":      {rawObj("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length 10", fl), "object-unreadable"},
		"truncated-flate":      {rawObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length %d", len(fl)-4), fl[:len(fl)-4]), "metadata-decode-failed"},
		"trailing-flate":       {rawObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length %d", len(fl)+5), append(bytes.Clone(fl), []byte("XXXXX")...)), "metadata-decode-failed"},
		"bad-ascii85-overflow": {rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 7", []byte("uuuuu~>")), "metadata-decode-failed"},
		"bad-ascii85-char":     {rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 3", []byte("v~>")), "metadata-decode-failed"},
	} {
		writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", tc.obj))
		code, out, log = check("-format", "json", path)
		rep = decodeReport(t, out)
		if code != ExitIncomplete || log != "" || rep.Verdict != rule.VerdictIncomplete {
			t.Fatalf("%s: exit %d, stderr %q\n%s", name, code, log, out)
		}
		if code, _, _ := check("-format", "json", "-allow-incomplete", path); code != ExitOK {
			t.Errorf("%s -allow-incomplete: exit %d, want 0", name, code)
		}
		seen := 0
		for _, f := range rep.Findings {
			if _, ok := wantMissing[f.RuleID]; ok {
				if f.Outcome != rule.OutcomeUndecided || f.Code != tc.wantCode || f.Location.On != rule.OnDocument {
					t.Errorf("%s %s = %+v, want undecided %s", name, f.RuleID, f, tc.wantCode)
				}
				seen++
			}
		}
		if seen != 3 {
			t.Errorf("%s: saw %d undecided metadata findings, want 3", name, seen)
		}
	}
	// Valid ISO 32000-1 7.4.3 ASCII85 "9999999999~>" decodes cleanly to 8 non-XML bytes:
	// metadata-stream-present passes, while part and title fail with metadata-xml-malformed.
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", rawObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 12", []byte("9999999999~>"))))
	code, out, log = check("-format", "json", path)
	rep = decodeReport(t, out)
	if code != ExitFindings || log != "" || rep.Verdict != rule.VerdictFail {
		t.Fatalf("valid-ascii85-non-xml: exit %d, stderr %q\n%s", code, log, out)
	}
	malformedSeen := 0
	for _, f := range rep.Findings {
		if f.RuleID == "metadata-stream-present" {
			t.Errorf("valid-ascii85-non-xml: metadata-stream-present should pass, got %+v", f)
		}
		if f.RuleID == "pdf-ua-version-identifier-present" || f.RuleID == "document-title-metadata" {
			if f.Outcome != rule.OutcomeFail || f.Code != "metadata-xml-malformed" {
				t.Errorf("valid-ascii85-non-xml %s = %+v, want fail metadata-xml-malformed", f.RuleID, f)
			}
			malformedSeen++
		}
	}
	if malformedSeen != 2 {
		t.Errorf("valid-ascii85-non-xml: saw %d malformed XML findings, want 2", malformedSeen)
	}
	// Intact Crypt Identity + FlateDecode passes cleanly with exit 0.
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter [/Crypt /FlateDecode] /DecodeParms [<< /Name /Identity >> null]", string(fl))))
	if code, out, log := check("-format", "json", path); code != ExitOK || log != "" || decodeReport(t, out).Verdict != rule.VerdictNoFailuresFound {
		t.Fatalf("Crypt Identity + FlateDecode: exit %d, stderr %q\n%s", code, log, out)
	}
	// Indirect Subtype /XML passes cleanly with exit 0.
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[5] = "<< /Type /StructElem /S /Document /Lang (en-US) /P 5 0 R /K [11 0 R 12 0 R] >>"
	objects[14] = pdftest.Stream("/Type /Metadata /Subtype 17 0 R", pdftest.CatalogXMP)
	objects = append(objects, "/XML")
	writePDF(t, dir, "doc.pdf", pdftest.SerializeWithInfo(objects, 14))
	if code, out, log := check("-format", "json", path); code != ExitOK || log != "" || decodeReport(t, out).Verdict != rule.VerdictNoFailuresFound {
		t.Fatalf("indirect Subtype /XML: exit %d, stderr %q\n%s", code, log, out)
	}
	// /F null and /FFilter without /F pass cleanly with exit 0 (ISO 32000-1 7.3.9 & Table 5).
	for _, dict := range []string{
		"/Type /Metadata /Subtype /XML /F null",
		"/Type /Metadata /Subtype /XML /FFilter /FlateDecode",
	} {
		writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream(dict, pdftest.CatalogXMP)))
		if code, out, log := check("-format", "json", path); code != ExitOK || log != "" || decodeReport(t, out).Verdict != rule.VerdictNoFailuresFound {
			t.Fatalf("%s: exit %d, stderr %q\n%s", dict, code, log, out)
		}
	}
	// Undefined indirect /FFilter 99 0 R without /F passes all 3 XMP rules cleanly.
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter 99 0 R", pdftest.CatalogXMP)))
	_, out, log = check("-format", "json", "-rules", path)
	if log != "" {
		t.Fatalf("/FFilter 99 0 R: stderr %q", log)
	}
	rep = decodeReport(t, out)
	for _, r := range rep.Rules {
		if _, ok := wantMissing[r.RuleID]; ok && r.Outcome != rule.OutcomePass {
			t.Errorf("/FFilter 99 0 R: %s outcome = %s, want pass", r.RuleID, r.Outcome)
		}
	}
	// Duplicate XML attribute fails part & title (exit 1) while stream passes.
	dupAttrXMP := strings.Replace(pdftest.CatalogXMP, `rdf:about=""`, `rdf:about="" rdf:about=""`, 1)
	writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", dupAttrXMP)))
	code, out, log = check("-format", "json", path)
	rep = decodeReport(t, out)
	if code != ExitFindings || log != "" || rep.Verdict != rule.VerdictFail {
		t.Fatalf("duplicate attr XMP: exit %d, stderr %q\n%s", code, log, out)
	}
	// XML 1.1 (incl. padded/U+0085), XML 1.2, DTD internal entity, and Fifth Edition XML names
	// yield named undecided (exit 6) on part & title while stream passes.
	for name, tc := range map[string]struct {
		xmp      string
		wantCode string
	}{
		"xml-1.1":            {"<?xml version=\"1.1\"?>\n" + pdftest.CatalogXMP, "metadata-xml-version-unsupported"},
		"xml-1.1-padded-nel": {"<?xml" + strings.Repeat(" ", 300) + "version=\"1.1\"?>\u0085" + pdftest.CatalogXMP, "metadata-xml-version-unsupported"},
		"xml-1.2":            {"<?xml version=\"1.2\"?>\n" + pdftest.CatalogXMP, "metadata-xml-version-unsupported"},
		"xml-dtd":            {"<?xml version=\"1.0\"?><!DOCTYPE x [<!ENTITY fmt \"application/pdf\">]>" + strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<dc:format>&fmt;</dc:format></rdf:Description>", 1), "metadata-xml-dtd-unsupported"},
		"xml-5th-ed-name":    {strings.Replace(pdftest.CatalogXMP, "</rdf:Description>", "<e:ሀ xmlns:e=\"urn:e\"/></rdf:Description>", 1), "metadata-xml-unsupported"},
	} {
		writePDF(t, dir, "doc.pdf", cleanWith("/Metadata 15 0 R", pdftest.Stream("/Type /Metadata /Subtype /XML", tc.xmp)))
		code, out, log = check("-format", "json", path)
		rep = decodeReport(t, out)
		if code != ExitIncomplete || log != "" || rep.Verdict != rule.VerdictIncomplete {
			t.Fatalf("%s: exit %d, stderr %q\n%s", name, code, log, out)
		}
		seen := 0
		for _, f := range rep.Findings {
			if f.RuleID == "metadata-stream-present" {
				t.Errorf("%s: metadata-stream-present should pass, got %+v", name, f)
			}
			if f.RuleID == "pdf-ua-version-identifier-present" || f.RuleID == "document-title-metadata" {
				if f.Outcome != rule.OutcomeUndecided || f.Code != tc.wantCode {
					t.Errorf("%s %s = %+v, want undecided %s", name, f.RuleID, f, tc.wantCode)
				}
				seen++
			}
		}
		if seen != 2 {
			t.Errorf("%s: saw %d undecided findings, want 2", name, seen)
		}
	}

	// 7. explain works for all 3 rules with exact ISO clauses and Matterhorn conditions.
	for id, wants := range map[string][]string{
		"pdf-ua-version-identifier-present": {"5", "06-002", "pdfuaid:part"},
		"metadata-stream-present":           {"7.1", "06-001", "metadata stream"},
		"document-title-metadata":           {"7.1", "06-003", "dc:title"},
	} {
		var explained, errBuf bytes.Buffer
		if code := runExplain([]string{id}, &explained, &errBuf); code != ExitOK || errBuf.Len() != 0 {
			t.Fatalf("explain %s: exit %d %s", id, code, errBuf.String())
		}
		for _, want := range wants {
			if !strings.Contains(explained.String(), want) {
				t.Errorf("explain %s missing %q:\n%s", id, want, explained.String())
			}
		}
	}
}
