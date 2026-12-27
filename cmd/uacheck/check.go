package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// The CLI deadline is separate from reader and raster limits.
const defaultCheckTimeout = 60 * time.Second

const checkUsage = "usage: uacheck check [-format text|json|jsonl|sarif] [-limit 5] [-rules] [-no-text] [-fail-on conformance|quality] [-allow-incomplete] [-profile ua1] [-jobs N] [-timeout 60s] FILE.pdf|DIR\n       cache: compiled PDFium code is cached under the user cache directory; UACHECK_PDFIUM_CACHE_DIR overrides it"

const (
	formatText  = "text"
	formatJSON  = "json"
	formatJSONL = "jsonl"
	formatSARIF = "sarif"

	failOnConformance = "conformance"
	failOnQuality     = "quality"
)

// checkOptions are the choices that hold for every file of one run.
type checkOptions struct {
	format          string
	failOn          string
	allowIncomplete bool
	jobs            int
	timeout         time.Duration
	report          report.Options
	catalogue       *rule.Catalogue
}

func runCheck(args []string, stdout, stderr io.Writer, invocation workerInvocation) int {
	opts := checkOptions{report: report.Options{ToolVersion: toolVersion}}
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	opts.format = formatText
	flags.Var(&checkedFlag{value: &opts.format, check: oneOf(formatText, formatJSON, formatJSONL, formatSARIF)}, "format", "text, json (one file), jsonl (one line of JSON per file) or sarif (one SARIF 2.1.0 log)")
	flags.IntVar(&opts.report.Limit, "limit", report.DefaultLimit, "most findings to show per rule; 0 shows all that uacheck keeps. With -format sarif all of these are shown unless -limit is given. The first finding of a conformance rule that is undecided or an error is shown in any case")
	flags.BoolVar(&opts.report.Rules, "rules", false, "also list the outcome of every rule; the text of a directory never does")
	flags.BoolVar(&opts.report.NoText, "no-text", false, "leave out the short quotes from the document that show where a finding is")
	opts.failOn = failOnConformance
	flags.Var(&checkedFlag{value: &opts.failOn, check: oneOf(failOnConformance, failOnQuality), once: true}, "fail-on", "conformance, or quality to exit with 1 also for everything that the report shows as advice")
	flags.BoolVar(&opts.allowIncomplete, "allow-incomplete", false, "exit with 0 instead of 6 when nothing failed but a conformance rule could not decide everything")
	profile := "ua1"
	flags.Var(&checkedFlag{value: &profile, check: oneOf(profile)}, "profile", "ua1 (the only profile)")
	flags.IntVar(&opts.jobs, "jobs", 1, "files of a directory to check at the same time")
	flags.DurationVar(&opts.timeout, "timeout", defaultCheckTimeout, "time limit for each file")
	if code, done := parseSubcommandFlags(flags, args, checkUsage, stdout, stderr); done {
		return code
	}
	// SARIF 2.1.0 wants all results in the log (3.14.23), so only a -limit of the
	// user shortens one.
	if opts.format == formatSARIF {
		limited := false
		flags.Visit(func(f *flag.Flag) { limited = limited || f.Name == "limit" })
		if !limited {
			opts.report.Limit = 0
		}
	}
	opts.report.Flags, opts.report.CheckFlags = opts.flagsForNextCommand()
	if problem := opts.usageProblem(flags.Args()); problem != "" {
		return usageError(stderr, "check", problem, checkUsage)
	}
	var err error
	if opts.catalogue, err = rule.Builtin(); err != nil {
		logLine(stderr, "uacheck check: %v", err)
		return ExitInternal
	}
	stderr = &lockedWriter{w: stderr}
	ctx, end := interruptible(stderr, "check")
	defer end()
	path := flags.Arg(0)
	// A symlink to a directory is not a directory here: a run never follows one,
	// and the worker then says that the path is not a regular file.
	if info, err := lstatInput(path); err == nil && info.IsDir() {
		if opts.format == formatJSON {
			return usageError(stderr, "check", "-format json is for one file; use -format jsonl for a directory", checkUsage)
		}
		return checkDirectory(ctx, path, opts, stdout, stderr, invocation)
	}
	checked := checkFile(ctx, path, opts, invocation)
	checked.logTo(stderr, "check")
	switch opts.format {
	case formatText:
		err = checked.report.WriteText(stdout)
	case formatSARIF:
		log := report.NewSARIF(stdout, toolVersion, opts.catalogue)
		if err = log.Add(checked.report); err == nil {
			err = log.Close(checked.exit, didItsWork(checked.exit), false)
		}
	default:
		err = report.WriteJSON(stdout, checked.report)
	}
	if err != nil {
		logLine(stderr, "uacheck check: write output: %v", err)
		return ExitInternal
	}
	return checked.exit
}

// usageProblem names the first invalid part of a check invocation, or returns
// "" when the invocation is valid.
func (o checkOptions) usageProblem(args []string) string {
	switch {
	case len(args) == 0:
		return "missing FILE.pdf or DIR"
	case len(args) > 1:
		return fmt.Sprintf("expected one FILE.pdf or DIR, got %d arguments", len(args))
	case o.report.Limit < 0:
		return fmt.Sprintf("-limit %d is negative", o.report.Limit)
	case o.jobs < 1:
		return fmt.Sprintf("-jobs %d is not at least 1", o.jobs)
	case o.timeout <= 0:
		return fmt.Sprintf("-timeout %s is not positive", o.timeout)
	}
	return ""
}

// flagsForNextCommand are the flags of this run that the commands in a report need
// too: both for show and check, checkOnly for check. A slow file would otherwise
// reach the usual time limit, and check would exit with another code.
func (o checkOptions) flagsForNextCommand() (both, checkOnly string) {
	var list []string
	if o.failOn != failOnConformance {
		list = append(list, "-fail-on "+o.failOn)
	}
	if o.allowIncomplete {
		list = append(list, "-allow-incomplete")
	}
	if o.timeout != defaultCheckTimeout {
		both = "-timeout " + o.timeout.String()
	}
	return both, strings.Join(list, " ")
}

// checkedFile is the outcome for one file.
type checkedFile struct {
	report report.File
	exit   int
	// log is a line for stderr. It explains what the report cannot.
	log string
	// notice is what the worker wrote to stderr although it gave an answer. It is
	// about the environment, such as a cache that cannot be used, not the file.
	notice string
}

func (c checkedFile) logTo(stderr io.Writer, name string) {
	if c.log != "" {
		logLine(stderr, "uacheck %s: %s", name, c.log)
	}
	if c.notice != "" {
		logLine(stderr, "%s", c.notice)
	}
}

// maxLog is the most characters of a worker's stderr that are passed on. The
// first lines of a crash name its cause.
const maxLog = 1000

// checkFile checks one file in a worker process. It always returns a report.
func checkFile(ctx context.Context, path string, opts checkOptions, invocation workerInvocation) checkedFile {
	run := runWorker(ctx, path, opts.timeout, invocation)
	switch {
	case run.cancelled:
		stopped := noResult(path, report.CauseStopped, "The check was interrupted.", opts)
		stopped.exit = ExitTimeout
		return stopped
	case run.code == ExitTimeout:
		return noResult(path, report.CauseDeadline, fmt.Sprintf("The check did not finish within the time limit of %s.", opts.timeout), opts)
	case run.code != ExitOK:
		stopped := noResult(path, report.CauseStopped, "The process that checks the file stopped before it was done.", opts)
		stopped.explain(path, run.problem, run.log)
		return stopped
	}
	answer, err := decodeAnswer(run.output)
	if err != nil {
		broken := noResult(path, report.CauseInternal, "The answer of the process that checks the file cannot be used.", opts)
		broken.explain(path, err.Error(), run.log)
		return broken
	}
	answer.Input.Path = path
	if f := answer.Failure; f != nil {
		failed := noResultFor(answer.Input, f.Cause, f.Message, opts)
		// The text of a parser can quote the file.
		if f.Detail != "" && !(opts.report.NoText && failed.exit == ExitUnreadable) {
			failed.explain(path, f.Detail, run.log)
		}
		return failed
	}
	built, err := report.Build(answer.Input, opts.catalogue, answer.Results, opts.report)
	if err != nil {
		broken := noResultFor(answer.Input, report.CauseInternal, "The results of the rules contradict each other.", opts)
		broken.explain(path, err.Error(), run.log)
		return broken
	}
	if answer.Structure != nil {
		built.AddStructure(*answer.Structure)
	}
	return checkedFile{report: built, exit: opts.exitCode(built), notice: oneLine(string(run.log), maxLog)}
}

func (c *checkedFile) explain(path, problem string, log []byte) {
	c.log = oneLine(path, maxLog) + ": " + oneLine(problem, maxLog)
	if excerpt := oneLine(string(log), maxLog); excerpt != "" {
		c.log += ": " + excerpt
	}
}

func noResult(path string, cause report.Cause, message string, opts checkOptions) checkedFile {
	return noResultFor(report.FileFacts{Path: path}, cause, message, opts)
}

func noResultFor(input report.FileFacts, cause report.Cause, message string, opts checkOptions) checkedFile {
	f, err := report.NoResult(input, cause, message, opts.report)
	if err != nil { // Only a cause that the report does not know.
		cause = report.CauseInternal
		f, _ = report.NoResult(input, cause, message, opts.report)
	}
	return checkedFile{report: f, exit: exitOfCause(cause)}
}

func exitOfCause(cause report.Cause) int {
	switch cause {
	case report.CauseDeadline:
		return ExitTimeout
	case report.CauseStopped, report.CauseInternal:
		return ExitInternal
	}
	return ExitUnreadable
}

// exitCode is for a report with results. With -fail-on quality everything counts
// that the report shows as advice, also a warning of a conformance rule.
func (o checkOptions) exitCode(f report.File) int {
	conformance, quality := f.Summary.Conformance.Items, f.Summary.Quality.Items
	advice := conformance.Warned + quality.Warned + quality.Failed
	switch {
	case f.Verdict == rule.VerdictFail, o.failOn == failOnQuality && advice > 0:
		return ExitFindings
	case f.Verdict == rule.VerdictIncomplete && !o.allowIncomplete:
		return ExitIncomplete
	}
	return ExitOK
}

// didItsWork says whether uacheck checked all that it was asked to, whatever it
// found.
func didItsWork(exit int) bool {
	return exit == ExitOK || exit == ExitFindings || exit == ExitIncomplete
}

// bySeriousness orders the exit codes of files, the most serious first.
var bySeriousness = []int{ExitInternal, ExitTimeout, ExitUnreadable, ExitFindings, ExitIncomplete, ExitOK}

// worse returns the exit code that a directory with both files gets.
func worse(a, b int) int { return worseIn(bySeriousness, a, b) }

func worseIn(order []int, a, b int) int {
	if slices.Index(order, a) < slices.Index(order, b) {
		return a
	}
	return b
}
