package document

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func ocOpen(t *testing.T, catalogExtra string, extraObjects ...string) *facts.Document {
	t.Helper()
	objects := []string{
		fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R %s >>", catalogExtra),
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
	}
	objects = append(objects, extraObjects...)
	doc, err := facts.Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func ocOpenDamaged(t *testing.T, catalogExtra string, extraObjects ...string) *facts.Document {
	t.Helper()
	objects := []string{
		fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R %s >>", catalogExtra),
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
	}
	objects = append(objects, extraObjects...)
	raw := pdftest.Serialize(objects)
	at := bytes.LastIndex(raw, []byte("startxref\n")) + len("startxref\n")
	raw = append(append(bytes.Clone(raw[:at]), '1'), raw[at:]...)
	doc, err := facts.Open(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func ocRun(t *testing.T, check func(context.Context, *facts.Document) (rule.Result, error), doc *facts.Document) rule.Result {
	t.Helper()
	res, err := check(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Complete(t.Context()); err != nil {
		t.Fatalf("result failed Complete/Validate: %v (%+v)", err, res)
	}
	return res
}

func ocFindingCodes(res rule.Result) []string {
	codes := make([]string, len(res.Findings))
	for i, f := range res.Findings {
		codes[i] = string(f.Outcome) + ":" + f.Code
	}
	return codes
}

func TestOptionalContentConfigurationName(t *testing.T) {
	cases := []struct {
		name        string
		catalog     string
		extra       []string
		damaged     bool
		wantOutcome rule.Outcome
		wantCounts  rule.Counts
		wantCodes   []string
	}{
		{
			name:        "absent OCProperties",
			catalog:     "",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "null OCProperties",
			catalog:     "/OCProperties null",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "indirect undefined OCProperties in clean file",
			catalog:     "/OCProperties 99 0 R",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "default only unnamed without Configs",
			catalog:     "/OCProperties << /OCGs [] /D << >> >>",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "default only with Configs null",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs null >>",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "default only with empty Configs array",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs [] >>",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "default absent without Configs",
			catalog:     "/OCProperties << /OCGs [] >>",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "default and alternate both named",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< /Name (Print) >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "indirect values and utf16be and pdfdoc names",
			catalog:     "/OCProperties 4 0 R",
			extra:       []string{"<< /OCGs [] /D 5 0 R /Configs 6 0 R >>", "<< /Name 7 0 R >>", "[8 0 R]", "<FEFF0044>", "<< /Name <EFBBBF41> >>"},
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "alternate efbbbf is valid non-empty pdfdoc name",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF> >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "default efbbbf is valid non-empty pdfdoc name",
			catalog:     "/OCProperties << /OCGs [] /D << /Name <EFBBBF> >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "alternate efbbbfe9 is valid non-empty pdfdoc name",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBFE9> >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "default efbbbfe9 is valid non-empty pdfdoc name",
			catalog:     "/OCProperties << /OCGs [] /D << /Name <EFBBBFE9> >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "alternate efbbbf00 has undefined pdfdoc byte and is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <EFBBBF00> >>] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:name-undecodable"},
		},
		{
			name:        "default efbbbf00 has undefined pdfdoc byte and is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << /Name <EFBBBF00> >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:name-undecodable"},
		},
		{
			name:        "alternate utf16be equivalent of efbbbf passes",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name <FEFF00EF00BB00BF> >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "default utf16be equivalent of efbbbf passes",
			catalog:     "/OCProperties << /OCGs [] /D << /Name <FEFF00EF00BB00BF> >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "whitespace-only name is non-empty text string",
			catalog:     "/OCProperties << /OCGs [] /D << /Name ( ) >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "default missing name with alternate",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"fail:name-missing"},
		},
		{
			name:        "default empty name",
			catalog:     "/OCProperties << /OCGs [] /D << /Name () >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"fail:name-empty"},
		},
		{
			name:        "default bom-only utf16be name is empty",
			catalog:     "/OCProperties << /OCGs [] /D << /Name <FEFF> >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"fail:name-empty"},
		},
		{
			name:        "default null name",
			catalog:     "/OCProperties << /OCGs [] /D << /Name null >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"fail:name-null"},
		},
		{
			name:        "default wrong-type name",
			catalog:     "/OCProperties << /OCGs [] /D << /Name /Default >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"fail:name-wrong-type"},
		},
		{
			name:        "multiple failing alternates direct",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< >> << /Name () >> << /Name null >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 3},
			wantCodes:   []string{"fail:name-missing", "fail:name-empty", "fail:name-null"},
		},
		{
			name:        "repeated indirect config between D and Configs failing",
			catalog:     "/OCProperties << /OCGs [] /D 4 0 R /Configs [4 0 R] >>",
			extra:       []string{"<< >>"},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"fail:name-missing"},
		},
		{
			name:        "repeated indirect config in Configs with alias chain passing",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [4 0 R 5 0 R] >>",
			extra:       []string{"<< /Name (Alt) >>", "4 0 R"},
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
		{
			name:        "OCProperties wrong type",
			catalog:     "/OCProperties 42",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:ocproperties-wrong-type"},
		},
		{
			name:        "OCProperties duplicate key",
			catalog:     "/OCProperties << /D << >> >> /OCProperties << /D << >> >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:ocproperties-duplicate-key"},
		},
		{
			name:        "OCProperties unresolved in damaged file",
			catalog:     "/OCProperties 99 0 R",
			damaged:     true,
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:ocproperties-unresolved"},
		},
		{
			name:        "Configs wrong type leaves applicability unknown even if D unnamed",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs 42 >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:configs-wrong-type"},
		},
		{
			name:        "Configs containing only null leaves applicability unknown",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs [null] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:config-entry-null"},
		},
		{
			name:        "Configs containing only wrong type leaves applicability unknown",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs [42] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:config-entry-wrong-type"},
		},
		{
			name:        "Configs containing only unresolved entry leaves applicability unknown",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs [99 0 R] >>",
			damaged:     true,
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:config-entry-unresolved"},
		},
		{
			name:        "preserves proven violation beside malformed Configs entry",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [42 << >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"undecided:config-entry-wrong-type", "fail:name-missing"},
		},
		{
			name:        "preserves proven violation beside missing D",
			catalog:     "/OCProperties << /OCGs [] /Configs [<< >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"undecided:default-configuration-missing", "fail:name-missing"},
		},
		{
			name:        "D absent with named alternate is undecided",
			catalog:     "/OCProperties << /OCGs [] /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:default-configuration-missing"},
		},
		{
			name:        "D null with named alternate is undecided",
			catalog:     "/OCProperties << /OCGs [] /D null /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:default-configuration-null"},
		},
		{
			name:        "D wrong type with named alternate is undecided",
			catalog:     "/OCProperties << /OCGs [] /D 42 /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:default-configuration-wrong-type"},
		},
		{
			name:        "preserves proven violation beside undecodable Name",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs [<< /Name <FEFF00> >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"fail:name-missing", "undecided:name-undecodable"},
		},
		{
			name:        "duplicate Name key is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (A) /Name (B) >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:name-duplicate-key"},
		},
		{
			name:        "unresolved indirect Name in damaged file is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name 99 0 R >>] >>",
			damaged:     true,
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:name-unresolved"},
		},
		{
			name:        "cyclic indirect Name is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name 4 0 R >>] >>",
			extra:       []string{"4 0 R"},
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:name-unreadable"},
		},
		{
			name:        "Configs duplicate key leaves applicability unknown",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs [] /Configs [<< >>] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:configs-duplicate-key"},
		},
		{
			name:        "Configs unresolved leaves applicability unknown",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs 99 0 R >>",
			damaged:     true,
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:configs-unresolved"},
		},
		{
			name:        "Configs cyclic leaves applicability unknown",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs 4 0 R >>",
			extra:       []string{"4 0 R"},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:configs-unreadable"},
		},
		{
			name:        "D duplicate key with unnamed alternate preserves failure",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (A) >> /D << /Name (B) >> /Configs [<< >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"undecided:default-configuration-duplicate-key", "fail:name-missing"},
		},
		{
			name:        "D unresolved and cyclic alternate preserves failure on third config",
			catalog:     "/OCProperties << /OCGs [] /D 99 0 R /Configs [4 0 R << >>] >>",
			extra:       []string{"4 0 R"},
			damaged:     true,
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"undecided:default-configuration-unresolved", "undecided:config-entry-unreadable", "fail:name-missing"},
		},
		{
			name:        "broken StructTreeRoot does not interfere",
			catalog:     "/StructTreeRoot 99 0 R /OCProperties << /OCGs [] /D << /Name (D) >> /Configs [<< /Name (Alt) >>] >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 2},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var doc *facts.Document
			if tc.damaged {
				doc = ocOpenDamaged(t, tc.catalog, tc.extra...)
			} else {
				doc = ocOpen(t, tc.catalog, tc.extra...)
			}
			res := ocRun(t, OptionalContentConfigurationName, doc)
			if res.Outcome != tc.wantOutcome {
				t.Fatalf("outcome = %s, want %s (findings: %+v)", res.Outcome, tc.wantOutcome, res.Findings)
			}
			if res.Counts != tc.wantCounts {
				t.Fatalf("counts = %+v, want %+v", res.Counts, tc.wantCounts)
			}
			if got := ocFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
				t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
			}
		})
	}
}

func TestOptionalContentDeclaresNoUsageState(t *testing.T) {
	cases := []struct {
		name        string
		catalog     string
		extra       []string
		damaged     bool
		wantOutcome rule.Outcome
		wantCounts  rule.Counts
		wantCodes   []string
	}{
		{
			name:        "absent OCProperties",
			catalog:     "",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "null OCProperties",
			catalog:     "/OCProperties null",
			wantOutcome: rule.OutcomeNotApplicable,
		},
		{
			name:        "default only without AS",
			catalog:     "/OCProperties << /OCGs [] /D << >> >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "default only with AS null passes per ISO 32000-1 7.3.7",
			catalog:     "/OCProperties << /OCGs [] /D << /AS null >> >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "default only with undefined indirect AS passes per ISO 32000-1 7.3.10",
			catalog:     "/OCProperties << /OCGs [] /D << /AS 99 0 R >> >>",
			wantOutcome: rule.OutcomePass,
			wantCounts:  rule.Counts{Passed: 1},
		},
		{
			name:        "default only with empty AS array fails even without Configs",
			catalog:     "/OCProperties << /OCGs [] /D << /AS [] >> >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"fail:usage-state-present"},
		},
		{
			name:        "default only with populated indirect AS array fails",
			catalog:     "/OCProperties << /OCGs [] /D << /AS 4 0 R >> >>",
			extra:       []string{"[<< /Event /View /Category [/Zoom] /OCGs [] >>]"},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"fail:usage-state-present"},
		},
		{
			name:        "default only with malformed non-null AS fails with distinct code",
			catalog:     "/OCProperties << /OCGs [] /D << /AS 42 >> >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"fail:usage-state-malformed"},
		},
		{
			name:        "default clean and alternate with AS",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< /Name (Alt) /AS [] >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"fail:usage-state-present"},
		},
		{
			name:        "two alternates with same name both having AS get unique IDs",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< /Name (Print) /AS [] >> << /Name (Print) /AS [] >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 2},
			wantCodes:   []string{"fail:usage-state-present", "fail:usage-state-present"},
		},
		{
			name:        "repeated indirect config between D and Configs with AS fails once",
			catalog:     "/OCProperties << /OCGs [] /D 4 0 R /Configs [4 0 R] >>",
			extra:       []string{"<< /Name (Shared) /AS [] >>"},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"fail:usage-state-present"},
		},
		{
			name:        "repeated indirect config in Configs with alias chain and AS fails once",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [4 0 R 5 0 R] >>",
			extra:       []string{"<< /Name (Dup) /AS [] >>", "4 0 R"},
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Passed: 1, Failed: 1},
			wantCodes:   []string{"fail:usage-state-present"},
		},
		{
			name:        "D absent alone is undecided",
			catalog:     "/OCProperties << /OCGs [] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:default-configuration-missing"},
		},
		{
			name:        "D null alone is undecided",
			catalog:     "/OCProperties << /OCGs [] /D null >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:default-configuration-null"},
		},
		{
			name:        "D wrong type with alternate AS preserves proven failure",
			catalog:     "/OCProperties << /OCGs [] /D 42 /Configs [<< /AS [] >>] >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"undecided:default-configuration-wrong-type", "fail:usage-state-present"},
		},
		{
			name:        "D has AS and Configs is malformed preserves proven failure",
			catalog:     "/OCProperties << /OCGs [] /D << /AS [] >> /Configs 42 >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"fail:usage-state-present", "undecided:configs-wrong-type"},
		},
		{
			name:        "D clean and Configs has null and wrong-type entries is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << >> /Configs [null 42] >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCounts:  rule.Counts{Passed: 1},
			wantCodes:   []string{"undecided:config-entry-null", "undecided:config-entry-wrong-type"},
		},
		{
			name:        "duplicate AS key is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << /AS [] /AS null >> >>",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:usage-state-duplicate-key"},
		},
		{
			name:        "unresolved AS in damaged file is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << /AS 99 0 R >> >>",
			damaged:     true,
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:usage-state-unresolved"},
		},
		{
			name:        "cyclic AS is undecided",
			catalog:     "/OCProperties << /OCGs [] /D << /AS 4 0 R >> >>",
			extra:       []string{"4 0 R"},
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:usage-state-unreadable"},
		},
		{
			name:        "OCProperties wrong type is undecided",
			catalog:     "/OCProperties 42",
			wantOutcome: rule.OutcomeUndecided,
			wantCodes:   []string{"undecided:ocproperties-wrong-type"},
		},
		{
			name:        "broken StructTreeRoot does not interfere",
			catalog:     "/StructTreeRoot 99 0 R /OCProperties << /OCGs [] /D << /AS [] >> >>",
			wantOutcome: rule.OutcomeFail,
			wantCounts:  rule.Counts{Failed: 1},
			wantCodes:   []string{"fail:usage-state-present"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var doc *facts.Document
			if tc.damaged {
				doc = ocOpenDamaged(t, tc.catalog, tc.extra...)
			} else {
				doc = ocOpen(t, tc.catalog, tc.extra...)
			}
			res := ocRun(t, OptionalContentDeclaresNoUsageState, doc)
			if res.Outcome != tc.wantOutcome {
				t.Fatalf("outcome = %s, want %s (findings: %+v)", res.Outcome, tc.wantOutcome, res.Findings)
			}
			if res.Counts != tc.wantCounts {
				t.Fatalf("counts = %+v, want %+v", res.Counts, tc.wantCounts)
			}
			if got := ocFindingCodes(res); !slices.Equal(got, tc.wantCodes) {
				t.Fatalf("codes = %v, want %v", got, tc.wantCodes)
			}
		})
	}
}

func TestOptionalContentTargetLocationAndFacts(t *testing.T) {
	doc := ocOpen(t,
		"/OCProperties << /OCGs [] /D 4 0 R /Configs [4 0 R 5 0 R] >>",
		"<< /AS [] >>",
		"<< /Name () /AS 42 >>",
	)
	nameRes := ocRun(t, OptionalContentConfigurationName, doc)
	if len(nameRes.Findings) != 2 {
		t.Fatalf("name findings = %+v", nameRes.Findings)
	}
	f0, f1 := nameRes.Findings[0], nameRes.Findings[1]
	if f0.Location.On != rule.OnDocument || f0.Location.Object != "4 0 R" {
		t.Errorf("f0 location = %+v, want OnDocument 4 0 R", f0.Location)
	}
	if f0.Facts["slot"] != "D" || f0.Facts["repeated"] != true {
		t.Errorf("f0 facts = %+v", f0.Facts)
	}
	if !strings.Contains(f0.Message, "default optional content configuration (D)") || !strings.Contains(f0.Message, "also referenced in Configs") {
		t.Errorf("f0 message = %q", f0.Message)
	}
	if f1.Location.On != rule.OnDocument || f1.Location.Object != "5 0 R" {
		t.Errorf("f1 location = %+v, want OnDocument 5 0 R", f1.Location)
	}
	if f1.Facts["slot"] != "Configs[1]" || f1.Facts["config_index"] != 1 {
		t.Errorf("f1 facts = %+v", f1.Facts)
	}

	asRes := ocRun(t, OptionalContentDeclaresNoUsageState, doc)
	if len(asRes.Findings) != 2 {
		t.Fatalf("as findings = %+v", asRes.Findings)
	}
	if asRes.Findings[1].Code != "usage-state-malformed" || asRes.Findings[1].Facts["value_kind"] != "integer" {
		t.Errorf("as finding 1 = %+v", asRes.Findings[1])
	}
	t.Run("nil document reports catalog unresolved", func(t *testing.T) {
		for _, check := range []func(context.Context, *facts.Document) (rule.Result, error){
			OptionalContentConfigurationName,
			OptionalContentDeclaresNoUsageState,
		} {
			res := ocRun(t, check, nil)
			if res.Outcome != rule.OutcomeUndecided || !slices.Equal(ocFindingCodes(res), []string{"undecided:catalog-unresolved"}) {
				t.Fatalf("nil doc got outcome=%s codes=%v", res.Outcome, ocFindingCodes(res))
			}
		}
	})
}

func TestOptionalContentAlternateIDMayMoveOnResolutionFailure(t *testing.T) {
	base := ocRun(t, OptionalContentDeclaresNoUsageState, ocOpen(t,
		"/OCProperties << /OCGs [] /D << /Name (Default) /AS [] >> /Configs [<< /Name (Print) /AS [] >>] >>",
	))
	if len(base.Findings) != 2 || base.Findings[0].IDMayMove || base.Findings[1].IDMayMove {
		t.Fatalf("base findings = %+v, want two fixed findings", base.Findings)
	}
	defID, altID := base.Findings[0].ID, base.Findings[1].ID

	for _, tc := range []struct {
		name        string
		catalog     string
		extra       []string
		wantAltMove bool
	}{
		{
			name:        "null and wrong-type slots keep unique alternate fixed",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) /AS [] >> /Configs [null 42 << /Name (Print) /AS [] >>] >>",
			wantAltMove: false,
		},
		{
			name:        "unreadable cyclic slot marks alternate movable while default stays fixed",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) /AS [] >> /Configs [4 0 R << /Name (Print) /AS [] >>] >>",
			extra:       []string{"4 0 R"},
			wantAltMove: true,
		},
		{
			name:        "known duplicate name marks alternate movable while default stays fixed",
			catalog:     "/OCProperties << /OCGs [] /D << /Name (Default) /AS [] >> /Configs [<< /Name (Print) /AS [] >> << /Name (Print) >>] >>",
			wantAltMove: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := ocRun(t, OptionalContentDeclaresNoUsageState, ocOpen(t, tc.catalog, tc.extra...))
			if res.Outcome != rule.OutcomeFail || res.Counts.Failed != 2 {
				t.Fatalf("outcome=%s counts=%+v", res.Outcome, res.Counts)
			}
			var gotDef, gotAlt *rule.Finding
			for i := range res.Findings {
				f := &res.Findings[i]
				if f.Outcome != rule.OutcomeFail {
					continue
				}
				if f.Facts["slot"] == "D" {
					gotDef = f
				} else {
					gotAlt = f
				}
			}
			if gotDef == nil || gotAlt == nil {
				t.Fatalf("missing expected fail findings: %+v", res.Findings)
			}
			if gotDef.ID != defID || gotDef.IDMayMove {
				t.Errorf("default finding = %+v, want ID=%s IDMayMove=false", gotDef, defID)
			}
			if gotAlt.ID != altID || gotAlt.IDMayMove != tc.wantAltMove {
				t.Errorf("alternate finding = %+v, want ID=%s IDMayMove=%v", gotAlt, altID, tc.wantAltMove)
			}
		})
	}
}

func TestOptionalContentNameByteBudget(t *testing.T) {
	// One 256 KiB indirect Name string shared across 18 distinct dictionaries
	// crosses the 4 MiB cumulative Name decoding budget (~260 KiB total PDF).
	const marker = "UNIQUE_NAME_TEXT_MARKER"
	sharedName := "(" + marker + strings.Repeat("a", (256<<10)-len(marker)) + ")"

	t.Run("default only with unreadable or undecodable name stays not applicable for Name and passes AS", func(t *testing.T) {
		for _, entry := range []string{"/Name <FEFF00>", "/Name 4 0 R"} {
			doc := ocOpen(t, "/OCProperties << /OCGs [] /D << "+entry+" >> >>", "4 0 R")
			nameRes := ocRun(t, OptionalContentConfigurationName, doc)
			if nameRes.Outcome != rule.OutcomeNotApplicable {
				t.Fatalf("%s: default-only name outcome = %s, want not_applicable", entry, nameRes.Outcome)
			}
			asRes := ocRun(t, OptionalContentDeclaresNoUsageState, doc)
			if asRes.Outcome != rule.OutcomePass || asRes.Counts != (rule.Counts{Passed: 1}) {
				t.Fatalf("%s: default-only AS = %+v, want pass(1)", entry, asRes)
			}
		}
	})

	t.Run("over-budget repeated indirect name is undecided while preserving later Name and AS violations", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("/OCProperties << /OCGs [] /D << /Name 4 0 R >> /Configs [")
		for i := range 18 {
			if i == 16 {
				b.WriteString("<< /Name 4 0 R /AS [] >> ")
			} else {
				b.WriteString("<< /Name 4 0 R >> ")
			}
		}
		// Later configs after budget exhaustion: missing Name + AS, empty Name, and a small Name.
		b.WriteString("<< /AS [] >> << /Name () >> << /Name (Small) >>] >>")
		doc := ocOpen(t, b.String(), sharedName)

		nameRes := ocRun(t, OptionalContentConfigurationName, doc)
		if nameRes.Outcome != rule.OutcomeFail {
			t.Fatalf("name outcome = %s, want fail", nameRes.Outcome)
		}
		// 16 configs fit in 4 MiB (16 * 256 KiB = 4 MiB: D + Configs[0..14]);
		// Configs[15..17] (3 configs) exceed budget -> undecided:name-read-limit;
		// Configs[18] fails name-missing; Configs[19] fails name-empty;
		// Configs[20] (5 bytes) exceeds 0 left -> undecided:name-read-limit.
		if nameRes.Counts != (rule.Counts{Passed: 16, Failed: 2}) {
			t.Fatalf("name counts = %+v, want {Passed:16 Failed:2}", nameRes.Counts)
		}
		var limitFindings, missingFindings, emptyFindings int
		for _, f := range nameRes.Findings {
			if strings.Contains(f.Message, marker) || strings.Contains(fmt.Sprint(f.Facts), marker) {
				t.Fatalf("raw name leaked into finding: %+v", f)
			}
			switch f.Code {
			case facts.WhyOptionalContentNameLimit:
				limitFindings++
				if !f.IDMayMove {
					t.Errorf("name-read-limit finding should set IDMayMove: %+v", f)
				}
			case "name-missing":
				missingFindings++
			case "name-empty":
				emptyFindings++
			default:
				t.Errorf("unexpected finding: %+v", f)
			}
		}
		if limitFindings != 4 || missingFindings != 1 || emptyFindings != 1 {
			t.Fatalf("finding breakdown limit=%d missing=%d empty=%d, want 4, 1, 1", limitFindings, missingFindings, emptyFindings)
		}

		// AS rule must remain completely independent of the Name budget.
		asRes := ocRun(t, OptionalContentDeclaresNoUsageState, doc)
		if asRes.Outcome != rule.OutcomeFail || asRes.Counts != (rule.Counts{Passed: 20, Failed: 2}) {
			t.Fatalf("AS result = outcome %s counts %+v, want fail {Passed:20 Failed:2}", asRes.Outcome, asRes.Counts)
		}
		if got := ocFindingCodes(asRes); !slices.Equal(got, []string{"fail:usage-state-present", "fail:usage-state-present"}) {
			t.Fatalf("AS codes = %v, want two usage-state-present failures", got)
		}
	})
}

func TestOptionalContentConfigsLimit(t *testing.T) {
	t.Run("named D plus 10000 named configs then violation past limit is undecided", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("/OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [")
		for range 10_000 {
			b.WriteString("<< /Name (C) >> ")
		}
		b.WriteString("<< /AS [] >>] >>")
		doc := ocOpen(t, b.String())

		for _, tc := range []struct {
			name  string
			check func(context.Context, *facts.Document) (rule.Result, error)
		}{
			{"name", OptionalContentConfigurationName},
			{"usage-state", OptionalContentDeclaresNoUsageState},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := ocRun(t, tc.check, doc)
				if res.Outcome != rule.OutcomeUndecided {
					t.Fatalf("outcome = %s, want undecided (counts=%+v findings=%+v)", res.Outcome, res.Counts, res.Findings)
				}
				if res.Counts != (rule.Counts{Passed: 10_001}) {
					t.Fatalf("counts = %+v, want {Passed:10001}", res.Counts)
				}
				if got := ocFindingCodes(res); !slices.Equal(got, []string{"undecided:configs-limit"}) {
					t.Fatalf("codes = %v, want [undecided:configs-limit]", got)
				}
				if f := res.Findings[0]; f.Facts["checked_entries"] != 10_000 || f.Facts["total_entries"] != 10_001 {
					t.Fatalf("finding facts = %+v, want checked_entries=10000 total_entries=10001", f.Facts)
				}
			})
		}
	})

	t.Run("10000 null slots then hidden dictionary reports configs-limit alongside slot gaps", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("/OCProperties << /OCGs [] /D << >> /Configs [")
		for range 10_000 {
			b.WriteString("null ")
		}
		b.WriteString("<< /AS [] >>] >>")
		doc := ocOpen(t, b.String())

		for _, tc := range []struct {
			name       string
			check      func(context.Context, *facts.Document) (rule.Result, error)
			wantCounts rule.Counts
		}{
			{"name", OptionalContentConfigurationName, rule.Counts{}},
			{"usage-state", OptionalContentDeclaresNoUsageState, rule.Counts{Passed: 1}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := ocRun(t, tc.check, doc)
				if res.Outcome != rule.OutcomeUndecided || res.Counts != tc.wantCounts {
					t.Fatalf("outcome=%s counts=%+v, want undecided %+v", res.Outcome, res.Counts, tc.wantCounts)
				}
				var nullSlots, limitCount int
				for _, f := range res.Findings {
					switch f.Code {
					case "config-entry-null":
						nullSlots++
					case "configs-limit":
						limitCount++
						if f.Facts["checked_entries"] != 10_000 || f.Facts["total_entries"] != 10_001 {
							t.Fatalf("configs-limit facts = %+v", f.Facts)
						}
					default:
						t.Fatalf("unexpected finding: %+v", f)
					}
				}
				if nullSlots != 10_000 || limitCount != 1 {
					t.Fatalf("findings nullSlots=%d configs-limit=%d, want 10000 and 1", nullSlots, limitCount)
				}
			})
		}
	})
}

func TestOptionalContentRulesCancellationAndRetry(t *testing.T) {
	doc := ocOpen(t, "/OCProperties << /OCGs [] /D << /Name (Default) /AS [] >> /Configs [<< >>] >>")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	for _, tc := range []struct {
		name  string
		check func(context.Context, *facts.Document) (rule.Result, error)
	}{
		{"name", OptionalContentConfigurationName},
		{"usage-state", OptionalContentDeclaresNoUsageState},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.check(canceled, doc); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled run err = %v, want context.Canceled", err)
			}
			res := ocRun(t, tc.check, doc)
			if res.Outcome != rule.OutcomeFail {
				t.Fatalf("retry outcome = %s, want fail", res.Outcome)
			}
		})
	}
}

func TestOptionalContentEncryptedStrings(t *testing.T) {
	objects := pdftest.FormObjects(false)
	objects[0] = "<< /Type /Catalog /Pages 2 0 R /OCProperties << /OCGs [] /D << /Name (Default) >> /Configs [<< /Name (Alt) >>] >> >>"
	plain := pdftest.Serialize(objects)
	for name, encrypt := range map[string]func([]byte) ([]byte, error){
		"RC4": func(data []byte) ([]byte, error) {
			return pdftest.EncryptWithRC4Passwords(t.Context(), data, "", "owner")
		},
		"AES": func(data []byte) ([]byte, error) {
			return pdftest.EncryptWithAESPasswords(t.Context(), data, "", "owner")
		},
	} {
		t.Run(name, func(t *testing.T) {
			encrypted, err := encrypt(plain)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := facts.Open(t.Context(), encrypted)
			if err != nil {
				t.Fatal(err)
			}
			if res := ocRun(t, OptionalContentConfigurationName, doc); res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 2}) {
				t.Fatalf("Name outcome = %s counts = %+v", res.Outcome, res.Counts)
			}
			if res := ocRun(t, OptionalContentDeclaresNoUsageState, doc); res.Outcome != rule.OutcomePass || res.Counts != (rule.Counts{Passed: 2}) {
				t.Fatalf("AS outcome = %s counts = %+v", res.Outcome, res.Counts)
			}
		})
	}
}

func TestOptionalContentNamePDFs(t *testing.T) {
	for _, c := range documentCases[struct {
		ID, Catalog string
		Expected    documentAnswer
	}](t, "optional-content-name", 55) {
		t.Run(c.ID, func(t *testing.T) {
			// A reference to object 4 creates a cycle in the affected entry.
			doc := ocOpen(t, c.Catalog, "4 0 R")
			c.Expected.check(t, ocRun(t, OptionalContentConfigurationName, doc))
		})
	}
}

func TestOptionalContentUsagePDFs(t *testing.T) {
	for _, c := range fileAndLayerCases(t, "layers-", 7) {
		t.Run(c.ID, func(t *testing.T) {
			doc, err := facts.Open(t.Context(), pdftest.Serialize(c.Objects))
			if err != nil {
				t.Fatal(err)
			}
			c.Expected.check(t, ocRun(t, OptionalContentDeclaresNoUsageState, doc))
		})
	}
}
