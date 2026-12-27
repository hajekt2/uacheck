package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	reports "ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

type ruleResult struct {
	Outcome rule.Outcome
	// Open means that a rule with a warning or failure could not decide everything.
	Open bool
	// Reason says why the rule has no answer or only a part of one.
	Reason string
}

func (r ruleResult) undecided() bool {
	return r.Open || r.Outcome == rule.OutcomeUndecided || r.Outcome == rule.OutcomeError
}

// report is what the measurement reads about one file, by catalogue rule id.
type report map[string]ruleResult

// verdicts are the exit codes that come with a result, and what the report must
// say then.
var verdicts = map[int]rule.Verdict{0: rule.VerdictNoFailuresFound, 1: rule.VerdictFail, 6: rule.VerdictIncomplete}

// check runs the binary on one file. A run with any other exit code gave no
// result, whatever it wrote. The error then has the reason from the report and
// the first line of stderr.
func check(ctx context.Context, binary string, timeout time.Duration, defs []rule.Definition, f file) (report, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	// The binary has its own, shorter time limit unless it is given this one.
	cmd := exec.CommandContext(ctx, binary, "check", "-format", "json", "-rules", "-limit", "0", "-timeout", timeout.String(), f.path)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if cmd.ProcessState == nil {
		return nil, fmt.Errorf("uacheck did not start: %w", err)
	}
	want, ok := verdicts[cmd.ProcessState.ExitCode()]
	if !ok {
		reasons := []string{fmt.Sprintf("uacheck gave no result: %v", cmd.ProcessState)}
		var doc reports.File
		if json.Unmarshal(stdout.Bytes(), &doc) == nil && doc.Verdict == reports.VerdictError && len(doc.Findings) > 0 {
			reasons = append(reasons, doc.Findings[0].Message)
		}
		if line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n"); line != "" {
			reasons = append(reasons, line)
		}
		return nil, errors.New(strings.Join(reasons, ": "))
	}
	return readReport(defs, stdout.Bytes(), f.sha256, want)
}

// readReport reads the report about the file with the given hash. It must have
// the wanted verdict and a result for every rule in defs.
func readReport(defs []rule.Definition, data []byte, sha string, want rule.Verdict) (report, error) {
	var doc reports.File
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("report: %w", err)
	}
	switch {
	case doc.SchemaVersion != reports.SchemaVersion:
		return nil, fmt.Errorf("report: schema_version %q, want %q", doc.SchemaVersion, reports.SchemaVersion)
	case doc.Verdict != want:
		return nil, fmt.Errorf("report: verdict %q, but the exit code means %q", doc.Verdict, want)
	case doc.Input.SHA256 != sha:
		return nil, errors.New("report: sha256 is not the checked file")
	}
	got := report{}
	for _, r := range doc.Rules {
		if _, twice := got[r.RuleID]; twice {
			return nil, fmt.Errorf("report: two results for rule %s", r.RuleID)
		}
		if !slices.ContainsFunc(defs, func(def rule.Definition) bool { return def.ID == r.RuleID }) {
			return nil, fmt.Errorf("report: result for unknown rule %q", r.RuleID)
		}
		switch r.Outcome {
		case rule.OutcomePass, rule.OutcomeFail, rule.OutcomeWarn, rule.OutcomeNotApplicable, rule.OutcomeUndecided, rule.OutcomeError:
		default:
			return nil, fmt.Errorf("report: rule %s has the unknown outcome %q", r.RuleID, r.Outcome)
		}
		got[r.RuleID] = ruleResult{Outcome: r.Outcome, Open: r.Open > 0}
	}
	for _, f := range doc.Findings {
		if r := got[f.RuleID]; r.undecided() && (f.Outcome == rule.OutcomeUndecided || f.Outcome == rule.OutcomeError) {
			r.Reason = f.Code
			got[f.RuleID] = r
		}
	}
	for _, def := range defs {
		if _, ok := got[def.ID]; !ok {
			return nil, fmt.Errorf("report: no result for rule %s", def.ID)
		}
	}
	return got, nil
}
