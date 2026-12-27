package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

const (
	showUsage    = "usage: uacheck show [-rule RULE] [-format text|json] [-no-text] [-timeout 60s] FILE.pdf ID"
	explainUsage = "usage: uacheck explain [-format text|json] RULE"
	rulesUsage   = "usage: uacheck rules [-format text|json]"
)

// shortID also takes the start of an ID.
var shortID = regexp.MustCompile(`^[0-9a-f]{1,12}$`)

// runShow checks the file again and shows one finding. The exit code is that of
// the check, so it is about the whole file.
func runShow(args []string, stdout, stderr io.Writer, invocation workerInvocation) int {
	catalogue, err := rule.Builtin()
	if err != nil {
		logLine(stderr, "uacheck show: %v", err)
		return ExitInternal
	}
	opts := checkOptions{failOn: failOnConformance, report: report.Options{ToolVersion: toolVersion}, catalogue: catalogue}
	flags := flag.NewFlagSet("show", flag.ContinueOnError)
	var ruleID string
	known := func(id string) error { _, err := explain(catalogue, id); return err }
	flags.Var(&checkedFlag{value: &ruleID, check: known}, "rule", "rule of the finding. If the finding is gone, the answer says what the rule found now")
	format := formatFlag(flags)
	flags.BoolVar(&opts.report.NoText, "no-text", false, "leave out the short quotes from the document, the headings before them and the observed values")
	flags.DurationVar(&opts.timeout, "timeout", defaultCheckTimeout, "time limit for the check")
	if code, done := parseSubcommandFlags(flags, args, showUsage, stdout, stderr); done {
		return code
	}
	path, id := flags.Arg(0), flags.Arg(1)
	problem := ""
	switch info, err := lstatInput(path); {
	case flags.NArg() != 2:
		problem = "expected FILE.pdf and the ID of a finding"
	case !shortID.MatchString(id):
		problem = fmt.Sprintf("%q is not an ID: a report shows the ID of a finding as 12 characters from 0-9 and a-f", id)
	case opts.timeout <= 0:
		problem = fmt.Sprintf("-timeout %s is not positive", opts.timeout)
	case err == nil && info.IsDir():
		problem = fmt.Sprintf("%s is a directory", path)
	}
	if problem != "" {
		return usageError(stderr, "show", problem, showUsage)
	}
	stderr = &lockedWriter{w: stderr}
	ctx, end := interruptible(stderr, "show")
	defer end()
	checked := checkFile(ctx, path, opts, invocation)
	checked.logTo(stderr, "show")
	shown, err := checked.report.Show(id, ruleID)
	if err != nil {
		logLine(stderr, "uacheck show: %v", err)
		var wrong *report.WrongRequest
		if errors.As(err, &wrong) {
			for _, line := range wrong.Findings {
				logLine(stderr, "%s", line)
			}
		}
		return ExitUsage
	}
	if !writeAnswer(stdout, stderr, "show", *format, shown) {
		return ExitInternal
	}
	return checked.exit
}

// runExplain and runRules read the catalogue only. They open no file and start no
// worker, so an interrupt ends them at once.
func runExplain(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("explain", flag.ContinueOnError)
	format := formatFlag(flags)
	if code, done := parseSubcommandFlags(flags, args, explainUsage, stdout, stderr); done {
		return code
	}
	catalogue, err := rule.Builtin()
	if err != nil {
		logLine(stderr, "uacheck explain: %v", err)
		return ExitInternal
	}
	if flags.NArg() != 1 {
		return usageError(stderr, "explain", "expected one RULE; uacheck rules lists them", explainUsage)
	}
	explanation, err := explain(catalogue, flags.Arg(0))
	if err != nil {
		return usageError(stderr, "explain", err.Error(), explainUsage)
	}
	if !writeAnswer(stdout, stderr, "explain", *format, explanation) {
		return ExitInternal
	}
	return ExitOK
}

func runRules(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("rules", flag.ContinueOnError)
	format := formatFlag(flags)
	if code, done := parseSubcommandFlags(flags, args, rulesUsage, stdout, stderr); done {
		return code
	}
	if flags.NArg() != 0 {
		return usageError(stderr, "rules", "expected no arguments; uacheck explain RULE is about one rule", rulesUsage)
	}
	catalogue, err := rule.Builtin()
	if err != nil {
		logLine(stderr, "uacheck rules: %v", err)
		return ExitInternal
	}
	if !writeAnswer(stdout, stderr, "rules", *format, report.ListRules(catalogue)) {
		return ExitInternal
	}
	return ExitOK
}

func formatFlag(flags *flag.FlagSet) *string {
	format := formatText
	flags.Var(&checkedFlag{value: &format, check: oneOf(formatText, formatJSON)}, "format", "text, or json (one line)")
	return &format
}

func explain(catalogue *rule.Catalogue, id string) (report.Explanation, error) {
	explanation, known := report.Explain(catalogue, id)
	if !known {
		return explanation, fmt.Errorf("no rule has the ID %q; uacheck rules lists them", id)
	}
	return explanation, nil
}

func usageError(stderr io.Writer, name, problem, line string) int {
	logLine(stderr, "uacheck %s: %s", name, problem)
	fmt.Fprintln(stderr, line)
	return ExitUsage
}

// writeAnswer reports whether stdout took the whole answer.
func writeAnswer(stdout, stderr io.Writer, name, format string, answer interface{ WriteText(io.Writer) error }) bool {
	var err error
	if format == formatJSON {
		err = report.WriteJSON(stdout, answer)
	} else {
		err = answer.WriteText(stdout)
	}
	if err != nil {
		logLine(stderr, "uacheck %s: write output: %v", name, err)
	}
	return err == nil
}
