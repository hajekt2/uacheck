package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// TestRoleMapCLIFindingsShowExplainAndExits exercises check, show, explain,
// real exit codes, -allow-incomplete, -no-text and stable finding IDs for all
// three structure role-mapping rules.
func TestRoleMapCLIFindingsShowExplainAndExits(t *testing.T) {
	needsSafeInput(t)
	const (
		stdRule    = "standard-roles-not-remapped"
		loopRule   = "role-map-no-loop"
		customRule = "custom-roles-reach-standard-type"
	)

	makePDF := func(roleMap, elemS string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[4] = strings.Replace(objects[4], "/RoleMap << /Custom /Figure >>", "/RoleMap "+roleMap, 1)
		if elemS != "" {
			objects[5] = strings.Replace(objects[5], "[11 0 R 12 0 R]", "[11 0 R 12 0 R 17 0 R]", 1)
			objects = append(objects, "<< /Type /StructElem /S /"+elemS+" /P 6 0 R /K [] >>")
		}
		return pdftest.SerializeWithInfo(objects, 14)
	}

	dir := t.TempDir()
	// All three rules fail simultaneously:
	// - /P /Span remaps a standard type (02-004)
	// - /CycleA /CycleB /CycleB /CycleA forms a loop (02-003) and does not reach a standard type (02-001)
	// - element /S /H7 has no RoleMap entry (02-001)
	path := writePDF(t, dir, "roles.pdf", makePDF("<< /Custom /Figure /P /Span /CycleA /CycleB /CycleB /CycleA >>", "H7"))

	code, out, _ := check("-format", "json", "-rules", path)
	if code != ExitFindings {
		t.Fatalf("check exit = %d, want %d\n%s", code, ExitFindings, out)
	}
	rep := decodeReport(t, out)
	if rep.Verdict != rule.VerdictFail {
		t.Fatalf("verdict = %s, want fail", rep.Verdict)
	}

	ids := map[string][]string{}
	for _, f := range rep.Findings {
		if f.RuleID == stdRule || f.RuleID == loopRule || f.RuleID == customRule {
			ids[f.RuleID] = append(ids[f.RuleID], f.ID)
		}
	}
	if len(ids[stdRule]) != 1 || len(ids[loopRule]) != 2 || len(ids[customRule]) != 3 {
		t.Fatalf("unexpected role-map finding counts: %v", ids)
	}

	// Verify show and explain for every one of the three rules.
	for _, tc := range []struct {
		ruleID   string
		wantText []string
	}{
		{stdRule, []string{"7.1", "02-004", "RoleMap", "self-mappings"}},
		{loopRule, []string{"7.1", "02-003", "RoleMap", "14.7.3 NOTE 2", "H6"}},
		{customRule, []string{"7.1", "02-001", "RoleMap", "7.4.3", "H6"}},
	} {
		showCode, showOut, _ := show(path, ids[tc.ruleID][0], "-format", "json")
		s := decodeShown(t, showOut)
		if showCode != ExitFindings || !s.Found || s.Finding.RuleID != tc.ruleID {
			t.Errorf("show %s: exit=%d shown=%+v\n%s", tc.ruleID, showCode, s, showOut)
		}
		var explained, log bytes.Buffer
		if exCode := runExplain([]string{tc.ruleID}, &explained, &log); exCode != ExitOK {
			t.Errorf("explain %s: exit=%d %s", tc.ruleID, exCode, log.String())
		}
		for _, want := range tc.wantText {
			if !strings.Contains(explained.String(), want) {
				t.Errorf("explain %s missing %q:\n%s", tc.ruleID, want, explained.String())
			}
		}
	}

	// Verify non-conflicting show messages on /X /P /P /Unmapped and used /X /X,
	// and that applying the advised repair turns check green with ExitOK.
	writePDF(t, dir, "roles.pdf", makePDF("<< /Custom /Figure /X /P /P /Unmapped >>", "X"))
	code, out, _ = check("-format", "json", path)
	if code != ExitFindings {
		t.Fatalf("/X /P /P /Unmapped exit = %d, want %d", code, ExitFindings)
	}
	for _, f := range decodeReport(t, out).Findings {
		if f.RuleID != stdRule && f.RuleID != customRule {
			continue
		}
		showCode, showOut, _ := show(path, f.ID, "-format", "json")
		s := decodeShown(t, showOut)
		if showCode != ExitFindings || !s.Found || !strings.Contains(s.Finding.Message, "Remove this entry from the RoleMap") {
			t.Errorf("show %s/%s = %d %+v", f.RuleID, f.ID, showCode, s)
		}
	}
	writePDF(t, dir, "roles.pdf", makePDF("<< /Custom /Figure /X /P >>", "X"))
	if code, out, _ := check("-format", "json", path); code != ExitOK {
		t.Fatalf("repaired /X /P exit = %d, want %d\n%s", code, ExitOK, out)
	}

	writePDF(t, dir, "roles.pdf", makePDF("<< /Custom /Figure /X /X >>", "X"))
	code, out, _ = check("-format", "json", path)
	if code != ExitFindings {
		t.Fatalf("used /X /X exit = %d, want %d", code, ExitFindings)
	}
	for _, f := range decodeReport(t, out).Findings {
		if f.RuleID != loopRule && f.RuleID != customRule {
			continue
		}
		showCode, showOut, _ := show(path, f.ID, "-format", "json")
		s := decodeShown(t, showOut)
		if showCode != ExitFindings || !s.Found || !strings.Contains(s.Finding.Message, "closest functionally equivalent standard structure type") {
			t.Errorf("show used /X /X %s/%s = %d %+v", f.RuleID, f.ID, showCode, s)
		}
	}
	// Restore initial multi-failure PDF for partial repair ID stability test below.
	writePDF(t, dir, "roles.pdf", makePDF("<< /Custom /Figure /P /Span /CycleA /CycleB /CycleB /CycleA >>", "H7"))

	// Partial repair: remove /P /Span and map /H7 /H6 while keeping the cycle;
	// untouched cycle finding IDs stay identical.
	writePDF(t, dir, "roles.pdf", makePDF("<< /Custom /Figure /H7 /H6 /CycleB /CycleA /CycleA /CycleB >>", "H7"))
	code, out, _ = check("-format", "json", path)
	if code != ExitFindings {
		t.Fatalf("partial repair exit = %d, want %d", code, ExitFindings)
	}
	afterPartial := decodeReport(t, out)
	var remainingLoopIDs []string
	for _, f := range afterPartial.Findings {
		if f.RuleID == stdRule {
			t.Errorf("repaired standard-roles-not-remapped still reported: %+v", f)
		}
		if f.RuleID == loopRule {
			remainingLoopIDs = append(remainingLoopIDs, f.ID)
		}
	}
	for _, oldID := range ids[loopRule] {
		found := false
		for _, newID := range remainingLoopIDs {
			if oldID == newID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("cycle finding ID %s changed after reordering/partial repair (got %v)", oldID, remainingLoopIDs)
		}
	}

	// Full repair: valid custom mappings pass cleanly with ExitOK.
	writePDF(t, dir, "roles.pdf", makePDF("<< /Custom /Figure /H7 /H6 /CustomPara /P >>", "CustomPara"))
	code, out, _ = check("-format", "json", path)
	if code != ExitOK {
		t.Fatalf("clean repair exit = %d, want %d\n%s", code, ExitOK, out)
	}
	clean := decodeReport(t, out)
	if clean.Verdict != rule.VerdictNoFailuresFound {
		t.Fatalf("clean verdict = %s, want no_failures_found", clean.Verdict)
	}

	// Wrong-type RoleMap yields ExitIncomplete (6) by default and ExitOK (0) with
	// -allow-incomplete.
	writePDF(t, dir, "roles.pdf", makePDF("42", ""))
	code, out, _ = check("-format", "json", path)
	if code != ExitIncomplete {
		t.Fatalf("incomplete exit = %d, want %d\n%s", code, ExitIncomplete, out)
	}
	inc := decodeReport(t, out)
	if inc.Verdict != rule.VerdictIncomplete {
		t.Fatalf("incomplete verdict = %s, want incomplete", inc.Verdict)
	}
	code, _, _ = check("-format", "json", "-allow-incomplete", path)
	if code != ExitOK {
		t.Fatalf("-allow-incomplete exit = %d, want %d", code, ExitOK)
	}

	// -no-text keeps custom role names out of finding messages (they remain in
	// StructPath and Facts when shown).
	writePDF(t, dir, "roles.pdf", makePDF("<< /Custom /Figure /SecretCustom /MissingCustom >>", "SecretCustom"))
	code, out, _ = check("-format", "json", "-no-text", path)
	if code != ExitFindings {
		t.Fatalf("-no-text exit = %d, want %d", code, ExitFindings)
	}
	noTextRep := decodeReport(t, out)
	for _, f := range noTextRep.Findings {
		if f.RuleID != customRule {
			continue
		}
		if strings.Contains(f.Message, "SecretCustom") || strings.Contains(f.Message, "MissingCustom") {
			t.Errorf("-no-text finding message leaked custom tag name: %q", f.Message)
		}
		if f.Location.Text != "" || f.Location.Under != "" {
			t.Errorf("-no-text kept document text in location: %+v", f.Location)
		}
	}
}

// TestRoleMapEntryLimitCLI verifies that a standard remap after 100,000 custom
// entries still fails with ExitFindings (including under -allow-incomplete),
// while 100,001 custom entries stay incomplete with ExitIncomplete.
func TestRoleMapEntryLimitCLI(t *testing.T) {
	needsSafeInput(t)
	const limit = 100_000
	var custom strings.Builder
	custom.Grow(limit * 12)
	for i := range limit {
		fmt.Fprintf(&custom, "/C%d /P ", i)
	}
	base := custom.String()

	makeLargePDF := func(extraRoleMap string) []byte {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[4] = strings.Replace(objects[4], "/RoleMap << /Custom /Figure >>", "/RoleMap 17 0 R", 1)
		objects = append(objects, "<< /Custom /Figure "+base+extraRoleMap+">>")
		return pdftest.SerializeWithInfo(objects, 14)
	}

	dir := t.TempDir()

	// 100,001 custom entries (/Custom + C0..C99999) + /P /Span -> fail (exit 1
	// under both default and -allow-incomplete), with role-map-limit preserved.
	pathFail := writePDF(t, dir, "limit-fail.pdf", makeLargePDF("/P /Span "))
	for _, args := range [][]string{
		{"-format", "json", "-rules", pathFail},
		{"-format", "json", "-rules", "-allow-incomplete", pathFail},
	} {
		code, out, _ := check(args...)
		if code != ExitFindings {
			t.Fatalf("args %v: exit=%d, want %d\n%s", args, code, ExitFindings, out)
		}
		rep := decodeReport(t, out)
		if rep.Verdict != rule.VerdictFail {
			t.Fatalf("args %v: verdict=%s, want fail", args, rep.Verdict)
		}
		var stdCount rule.Counts
		limitRules := map[string]bool{}
		for _, r := range rep.Rules {
			if r.RuleID == "standard-roles-not-remapped" {
				stdCount = r.Counts
			}
		}
		for _, f := range rep.Findings {
			if f.Code == "role-map-limit" {
				limitRules[f.RuleID] = true
			}
		}
		if stdCount != (rule.Counts{Passed: limit, Failed: 1}) {
			t.Fatalf("args %v: standard-roles-not-remapped counts = %+v, want %d/1", args, stdCount, limit)
		}
		for _, rid := range []string{"standard-roles-not-remapped", "role-map-no-loop", "custom-roles-reach-standard-type"} {
			if !limitRules[rid] {
				t.Fatalf("args %v: %s missing role-map-limit finding for truncated custom entries", args, rid)
			}
		}
	}

	// 100,001 custom entries without any standard remap -> incomplete (exit 6).
	pathInc := writePDF(t, dir, "limit-inc.pdf", makeLargePDF(""))
	code, out, _ := check("-format", "json", "-rules", pathInc)
	if code != ExitIncomplete {
		t.Fatalf("truncated custom-only exit=%d, want %d\n%s", code, ExitIncomplete, out)
	}
	repInc := decodeReport(t, out)
	if repInc.Verdict != rule.VerdictIncomplete {
		t.Fatalf("truncated custom-only verdict=%s, want incomplete", repInc.Verdict)
	}
	outcomes := map[string]rule.Outcome{}
	for _, r := range repInc.Rules {
		outcomes[r.RuleID] = r.Outcome
	}
	limitRules := map[string]bool{}
	for _, f := range repInc.Findings {
		if f.Code == "role-map-limit" {
			limitRules[f.RuleID] = true
		}
	}
	for _, rid := range []string{"standard-roles-not-remapped", "role-map-no-loop", "custom-roles-reach-standard-type"} {
		if outcomes[rid] != rule.OutcomeUndecided {
			t.Fatalf("truncated custom-only %s outcome = %s, want undecided", rid, outcomes[rid])
		}
		if !limitRules[rid] {
			t.Fatalf("truncated custom-only %s missing role-map-limit finding", rid)
		}
	}
}

// TestRoleMapStandardKeyLongTargetCLI verifies that remapping a standard
// structure type to a 127-byte or 128-byte target name fails
// standard-roles-not-remapped with ExitFindings (including under
// -allow-incomplete), while role-map-no-loop and
// custom-roles-reach-standard-type remain undecided on the 128-byte target.
func TestRoleMapStandardKeyLongTargetCLI(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()

	for _, tc := range []struct {
		name             string
		targetLen        int
		wantLoopOutcome  rule.Outcome
		wantReachOutcome rule.Outcome
	}{
		{"len127", 127, rule.OutcomePass, rule.OutcomeFail},
		{"len128", 128, rule.OutcomeUndecided, rule.OutcomeUndecided},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := strings.Repeat("y", tc.targetLen)
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[4] = strings.Replace(
				objects[4],
				"/RoleMap << /Custom /Figure >>",
				"/RoleMap << /Custom /Figure /P /"+target+" >>",
				1,
			)
			path := writePDF(t, dir, "std-"+tc.name+".pdf", pdftest.SerializeWithInfo(objects, 14))
			for _, args := range [][]string{
				{"-format", "json", "-rules", path},
				{"-format", "json", "-rules", "-allow-incomplete", path},
			} {
				code, out, _ := check(args...)
				if code != ExitFindings {
					t.Fatalf("args %v: exit=%d, want %d\n%s", args, code, ExitFindings, out)
				}
				rep := decodeReport(t, out)
				if rep.Verdict != rule.VerdictFail {
					t.Fatalf("args %v: verdict=%s, want fail", args, rep.Verdict)
				}
				outcomes := map[string]rule.Outcome{}
				var stdCount rule.Counts
				for _, r := range rep.Rules {
					outcomes[r.RuleID] = r.Outcome
					if r.RuleID == "standard-roles-not-remapped" {
						stdCount = r.Counts
					}
				}
				if outcomes["standard-roles-not-remapped"] != rule.OutcomeFail || stdCount != (rule.Counts{Passed: 1, Failed: 1}) {
					t.Fatalf("args %v: standard-roles-not-remapped = %s %+v, want fail 1/1", args, outcomes["standard-roles-not-remapped"], stdCount)
				}
				if got := outcomes["role-map-no-loop"]; got != tc.wantLoopOutcome {
					t.Fatalf("args %v: role-map-no-loop outcome = %s, want %s", args, got, tc.wantLoopOutcome)
				}
				if got := outcomes["custom-roles-reach-standard-type"]; got != tc.wantReachOutcome {
					t.Fatalf("args %v: custom-roles-reach-standard-type outcome = %s, want %s", args, got, tc.wantReachOutcome)
				}
				foundRemap := false
				for _, f := range rep.Findings {
					if f.RuleID == "standard-roles-not-remapped" && f.Code == "standard-role-remapped" {
						foundRemap = true
					}
				}
				if !foundRemap {
					t.Fatalf("args %v: missing standard-role-remapped finding", args)
				}
			}
		})
	}
}
