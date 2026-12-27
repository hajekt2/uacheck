package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"ua1.dev/uacheck/internal/engine"
	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/inspect"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

const inspectWorkerArg = "__inspect-worker"

const inspectUsage = "usage: uacheck inspect [-view tree|reading-order|tables|figures|fonts|finding] [-finding ID] [-rule RULE] [-page N] [-format text|json] [-no-text] [-timeout 60s] FILE.pdf"

func inspectInvocation(path string) (string, []string, error) {
	program, err := os.Executable()
	return program, []string{inspectWorkerArg, path}, err
}

// runInspect shows how the structure of a file leads to its pages. The exit code says
// whether that worked. For a finding it is that of the check, as with show.
func runInspect(args []string, stdout, stderr io.Writer, invocation workerInvocation) int {
	catalogue, err := rule.Builtin()
	if err != nil {
		logLine(stderr, "uacheck inspect: %v", err)
		return ExitInternal
	}
	var request inspect.Request
	var timeout time.Duration
	flags := flag.NewFlagSet("inspect", flag.ContinueOnError)
	flags.Var(&checkedFlag{value: (*string)(&request.View), check: oneOf(inspect.Views...), once: true}, "view", "what to show: tree, reading-order, tables, figures, fonts or finding. Without it the tree or, with -finding, the finding")
	flags.Var(&checkedFlag{value: &request.Finding, check: func(string) error { return nil }, once: true}, "finding", "check the file and show where this finding is. The start of the ID is enough")
	known := func(id string) error { _, err := explain(catalogue, id); return err }
	flags.Var(&checkedFlag{value: &request.Rule, check: known, once: true}, "rule", "rule of the finding. If the finding is gone, the answer says what the rule found now")
	flags.Func("page", "show only what is on page `N`, counted from 1", func(value string) error {
		page, err := strconv.Atoi(value)
		switch {
		case err != nil || page < 1:
			return errors.New("must be a number from 1")
		case request.Page != 0:
			return errors.New("may be given only once")
		}
		request.Page = page
		return nil
	})
	format := formatFlag(flags)
	flags.BoolVar(&request.NoText, "no-text", false, "leave out everything that quotes the document: its text, alternative texts, headings, character codes and the observed values of a finding")
	flags.DurationVar(&timeout, "timeout", defaultCheckTimeout, "time limit for the file")
	if code, done := parseSubcommandFlags(flags, args, inspectUsage, stdout, stderr); done {
		return code
	}
	path, problem := flags.Arg(0), ""
	switch info, statErr := lstatInput(path); {
	case flags.NArg() != 1:
		problem = fmt.Sprintf("expected one FILE.pdf, got %d arguments", flags.NArg())
	case timeout <= 0:
		problem = fmt.Sprintf("-timeout %s is not positive", timeout)
	case statErr == nil && info.IsDir():
		problem = fmt.Sprintf("%s is a directory", path)
	default:
		if flagSet(flags, "finding") && request.Finding == "" {
			problem = "-finding needs the ID of a finding"
		} else if err := request.Complete(); err != nil {
			problem = err.Error()
		}
	}
	if problem != "" {
		return usageError(stderr, "inspect", problem, inspectUsage)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		logLine(stderr, "uacheck inspect: %v", err)
		return ExitInternal
	}
	stderr = &lockedWriter{w: stderr}
	ctx, end := interruptible(stderr, "inspect")
	defer end()
	// The parent never reads the PDF. The worker gets the request after the path.
	run := runWorker(ctx, path, timeout, func(path string) (string, []string, error) {
		program, args, err := invocation(path)
		return program, append(args, string(encoded)), err
	})
	result, exit := inspected(run, path, request.NoText, stderr)
	if result == nil {
		return exit
	}
	if !writeAnswer(stdout, stderr, "inspect", *format, result) {
		return ExitInternal
	}
	return exit
}

func flagSet(flags *flag.FlagSet, name string) (set bool) {
	flags.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// inspected reads the answer of a worker. Without a result it has said why on stderr.
func inspected(run workerRun, path string, noText bool, stderr io.Writer) (*inspect.Result, int) {
	at := oneLine(path, maxLog)
	excerpt := func() string {
		if text := oneLine(string(run.log), maxLog); text != "" {
			return ": " + text
		}
		return ""
	}
	if run.code != ExitOK {
		logLine(stderr, "uacheck inspect: %s: %s%s", at, run.problem, excerpt())
		return nil, run.code
	}
	var answer inspectAnswer
	decoder := json.NewDecoder(bytes.NewReader(run.output))
	decoder.UseNumber() // Facts keep their numbers as written.
	err := decoder.Decode(&answer)
	if err == nil {
		if _, more := decoder.Token(); !errors.Is(more, io.EOF) {
			err = errors.New("more data after the answer")
		}
	}
	switch f := answer.Failure; {
	case err != nil:
		logLine(stderr, "uacheck inspect: %s: the answer of the worker cannot be used: %v%s", at, err, excerpt())
		return nil, ExitInternal
	case f != nil:
		exit := exitOfCause(f.Cause)
		message := f.Message
		if f.Detail != "" && !(noText && exit == ExitUnreadable) { // A parser can quote the file.
			message += " " + f.Detail
		}
		logLine(stderr, "uacheck inspect: %s: %s", at, message)
		return nil, exit
	case answer.Wrong != nil:
		logLine(stderr, "uacheck inspect: %s", answer.Wrong.Problem)
		for _, line := range answer.Wrong.Findings {
			logLine(stderr, "%s", line)
		}
		return nil, ExitUsage
	case answer.Result == nil || answer.Result.SchemaVersion != inspect.SchemaVersion:
		logLine(stderr, "uacheck inspect: %s: the worker gave no result%s", at, excerpt())
		return nil, ExitInternal
	}
	if text := oneLine(string(run.log), maxLog); text != "" { // About the environment, not the file.
		logLine(stderr, "%s", text)
	}
	result := answer.Result
	result.Input.Path, result.Tool = path, report.Tool{Name: "uacheck", Version: toolVersion}
	if result.Finding == nil {
		return result, ExitOK
	}
	return result, checkOptions{failOn: failOnConformance}.exitCode(report.File{Verdict: result.Finding.Interpreted.Verdict})
}

// inspectAnswer is what an inspect worker sends to its parent: one of the three.
type inspectAnswer struct {
	Result  *inspect.Result      `json:"result,omitempty"`
	Failure *failure             `json:"failure,omitempty"`
	Wrong   *report.WrongRequest `json:"wrong,omitempty"`
}

// runInspectWorker reads the file and writes the answer, as runCheckWorker does.
func runInspectWorker(path, encoded string, stdout, stderr io.Writer) int {
	ctx, cancel := workerContext()
	defer cancel()
	var request inspect.Request
	if err := json.Unmarshal([]byte(encoded), &request); err != nil {
		logLine(stderr, "decode request: %v", err)
		return ExitInternal
	}
	if err := report.WriteJSON(stdout, inspectFile(ctx, path, request)); err != nil {
		logLine(stderr, "encode answer: %v", err)
		return ExitInternal
	}
	return ExitOK
}

func inspectFile(ctx context.Context, path string, request inspect.Request) inspectAnswer {
	data, err := readStructureInput(path)
	if err != nil {
		return inspectAnswer{Failure: inputFailure(err)}
	}
	doc, err := facts.Open(ctx, data)
	if err != nil {
		return inspectAnswer{Failure: parseFailure(err)}
	}
	input := report.FileFacts{SHA256: doc.SHA256, Pages: len(doc.PDF.Pages)}
	var about *inspect.About
	if request.View == inspect.ViewFinding {
		results, err := engine.Run(ctx, doc)
		if err != nil {
			return inspectAnswer{Failure: engineFailure(err)}
		}
		catalogue, err := rule.Builtin()
		if err == nil {
			about, err = inspect.Ask(catalogue, results, input, request)
		}
		var wrong *report.WrongRequest
		switch {
		case errors.As(err, &wrong):
			return inspectAnswer{Wrong: wrong}
		case err != nil:
			return inspectAnswer{Failure: inspectFailure(err)}
		}
	}
	result, err := inspect.Build(ctx, doc, request, about)
	var page *inspect.PageError
	switch {
	case errors.As(err, &page):
		return inspectAnswer{Wrong: &report.WrongRequest{Problem: page.Error()}}
	case err != nil:
		return inspectAnswer{Failure: inspectFailure(err)}
	}
	result.Input = input
	result.Input.PDFVersion = doc.Version(ctx)
	if part, ok := doc.ClaimedPDFUAPart(ctx); ok {
		result.Input.ClaimsPDFUAPart = &part
	}
	return inspectAnswer{Result: result}
}

func inspectFailure(err error) *failure {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &failure{Cause: report.CauseDeadline, Message: "Reading the file took longer than uacheck allows for it."}
	}
	return &failure{Cause: report.CauseInternal, Message: "The file could not be shown.", Detail: err.Error()}
}
