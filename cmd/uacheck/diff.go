package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"ua1.dev/uacheck/internal/diff"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

const diffUsage = "usage: uacheck diff [-format text|json] [-fail-on conformance|quality] [-allow-incomplete] [-no-text] [-jobs N] [-timeout 60s] BASELINE CANDIDATE\n       both are PDF files, directories, reports of check -format json, or of check -format jsonl"

// maxReportBytes is the largest file with reports that is read. It is kept in memory.
const maxReportBytes = 1 << 30

// diffSeriousness orders the exit codes of compared files, the most serious first. Usage
// is the code of a report without a result.
var diffSeriousness = []int{ExitInternal, ExitTimeout, ExitUnreadable, ExitUsage, ExitFindings, ExitIncomplete, ExitOK}

// diffRun has what is the same for all files of one comparison.
type diffRun struct {
	compare         diff.Options
	allowIncomplete bool
	jobs            int
	stderr          io.Writer
	// check checks one PDF file with everything that a comparison needs.
	check func(ctx context.Context, path string) checkedFile

	workers chan struct{} // One value for each worker process.
	mu      sync.Mutex
	notice  string // The last one written.
}

func runDiff(args []string, stdout, stderr io.Writer, invocation workerInvocation) int {
	flags := flag.NewFlagSet("diff", flag.ContinueOnError)
	format := formatFlag(flags)
	failOn := failOnConformance
	flags.Var(&checkedFlag{value: &failOn, check: oneOf(failOnConformance, failOnQuality), once: true}, "fail-on", "conformance, or quality to exit with 1 also for new advice")
	d := diffRun{}
	flags.BoolVar(&d.allowIncomplete, "allow-incomplete", false, "exit with 0 instead of 6 when there is no regression, but something could not be assessed")
	flags.BoolVar(&d.compare.NoText, "no-text", false, "leave out the text of the documents; it is still compared")
	flags.IntVar(&d.jobs, "jobs", 1, "PDF files to check at the same time")
	timeout := flags.Duration("timeout", defaultCheckTimeout, "time limit for each PDF file")
	if code, done := parseSubcommandFlags(flags, args, diffUsage, stdout, stderr); done {
		return code
	}
	problem := ""
	switch {
	case flags.NArg() != 2:
		problem = fmt.Sprintf("expected BASELINE and CANDIDATE, got %d arguments", flags.NArg())
	case d.jobs < 1:
		problem = fmt.Sprintf("-jobs %d is not at least 1", d.jobs)
	case *timeout <= 0:
		problem = fmt.Sprintf("-timeout %s is not positive", *timeout)
	}
	if problem != "" {
		return usageError(stderr, "diff", problem, diffUsage)
	}
	catalogue, err := rule.Builtin()
	if err != nil {
		logLine(stderr, "uacheck diff: %v", err)
		return ExitInternal
	}
	d.compare.Catalogue, d.compare.Quality = catalogue, failOn == failOnQuality
	opts := checkOptions{failOn: failOn, timeout: *timeout, report: report.Options{ToolVersion: toolVersion, Rules: true}, catalogue: catalogue}
	d.check = func(ctx context.Context, path string) checkedFile { return checkFile(ctx, path, opts, invocation) }
	d.stderr = &lockedWriter{w: stderr}
	ctx, end := interruptible(d.stderr, "diff")
	defer end()
	return d.run(ctx, flags.Arg(0), flags.Arg(1), diff.Head{Tool: report.Tool{Name: "uacheck", Version: toolVersion}, FailOn: failOn}, *format, stdout)
}

// refusal is why the arguments cannot be compared, with the exit code.
type refusal struct {
	code    int
	problem string
}

func (r *refusal) Error() string { return r.problem }

func refuse(code int, format string, args ...any) error {
	return &refusal{code, fmt.Sprintf(format, args...)}
}

func (d *diffRun) run(ctx context.Context, baseline, candidate string, head diff.Head, format string, stdout io.Writer) int {
	files, exit, err := d.files(ctx, baseline, candidate, &head)
	var refused *refusal
	switch {
	case ctx.Err() != nil:
		return ExitTimeout // The interrupt is on stderr already.
	case errors.As(err, &refused):
		logLine(d.stderr, "uacheck diff: %s", refused.problem)
		return refused.code
	}
	out := diff.NewOutput(stdout, format == formatJSON, head)
	found, err := d.all(ctx, files, out)
	exit = worseIn(diffSeriousness, exit, found)
	if ctx.Err() != nil {
		exit = worseIn(diffSeriousness, exit, ExitTimeout)
	}
	if err == nil {
		err = out.Close(ctx.Err() == nil)
	}
	if err != nil {
		logLine(d.stderr, "uacheck diff: write output: %v", err)
		return ExitInternal
	}
	return exit
}

// versions is one file to compare. A side is nil when the set does not have the file.
type versions struct {
	path                string
	baseline, candidate side
	pdfs                int    // how many of the sides have to be checked
	problem             string // why it cannot be compared
	single              bool   // not part of a set
}

// side gives the report about one version. The exit code counts only when the report has
// no result.
type side func(ctx context.Context) (*report.File, int)

// input is one argument.
type input struct {
	path    string
	kind    diff.Kind
	reports *diff.Reports
	// either is set for a single report whose file name does not say whether it is a set.
	either bool
}

func (d *diffRun) files(ctx context.Context, baseline, candidate string, head *diff.Head) (list []versions, exit int, err error) {
	a, err := openInput(baseline)
	if err != nil {
		return nil, 0, err
	}
	b, err := openInput(candidate)
	if err != nil {
		return nil, 0, err
	}
	if a.either && b.kind == diff.KindReports {
		a.kind = b.kind
	}
	if b.either && a.kind == diff.KindReports {
		b.kind = a.kind
	}
	if a.kind != b.kind {
		return nil, 0, refuse(ExitUsage, "cannot compare %s with %s: %s and %s", kindNames[a.kind], kindNames[b.kind], a.path, b.path)
	}
	head.Baseline, head.Candidate = diff.Set{Path: a.path, Kind: a.kind}, diff.Set{Path: b.path, Kind: b.kind}
	switch a.kind {
	case diff.KindPDF:
		return []versions{{path: b.path, baseline: d.pdf(a.path), candidate: d.pdf(b.path), pdfs: 2, single: true}}, ExitOK, nil
	case diff.KindReport:
		return []versions{{path: b.reports.Paths[0], baseline: saved(a.reports, 0), candidate: saved(b.reports, 0), single: true}}, ExitOK, nil
	case diff.KindReports:
		pairs, from, to, err := diff.Match(a.reports.Paths, b.reports.Paths)
		if err != nil {
			return nil, 0, refuse(ExitUsage, "%v", err)
		}
		head.Baseline.Root, head.Candidate.Root = from, to
		for _, p := range pairs {
			list = append(list, versions{path: p.Path, baseline: saved(a.reports, p.Baseline), candidate: saved(b.reports, p.Candidate)})
		}
		return list, ExitOK, nil
	}
	return d.directories(ctx, a.path, b.path)
}

var kindNames = map[diff.Kind]string{
	diff.KindPDF: "a PDF file", diff.KindDirectory: "a directory", diff.KindReport: "a report about one file", diff.KindReports: "a set of reports",
}

// openInput finds out what an argument is, and reads it when it has reports.
func openInput(path string) (input, error) {
	info, err := lstatInput(path)
	if err != nil {
		return input{}, refuse(ExitUnreadable, "cannot read %s: %v", path, withoutPath(err))
	}
	if info.IsDir() { // Not a link to one, as for check.
		return input{path: path, kind: diff.KindDirectory}, nil
	}
	start, err := startOf(path)
	if err != nil {
		return input{}, refuse(ExitUnreadable, "cannot read %s: %v", path, withoutPath(err))
	}
	extension := strings.ToLower(filepath.Ext(path))
	named := extension == ".json" || extension == ".jsonl"
	switch isObject := bytes.HasPrefix(bytes.TrimLeft(bytes.TrimPrefix(start, []byte("\xef\xbb\xbf")), " \t\r\n"), []byte("{")); {
	case extension == ".pdf", !isObject && !named && bytes.Contains(start, []byte("%PDF-")):
		return input{path: path, kind: diff.KindPDF}, nil
	case !isObject && !named:
		return input{}, refuse(ExitUsage, "%s is no PDF file, no directory and no report of uacheck check -format json or jsonl", path)
	}
	data, err := readRegularFileInput(path, maxReportBytes, openStructureInput)
	if err != nil {
		return input{}, refuse(ExitUnreadable, "cannot read %s: %v", path, withoutPath(err))
	}
	reports, err := diff.Read(data)
	switch {
	case errors.Is(err, diff.ErrNotJSON):
		return input{}, refuse(ExitUnreadable, "cannot read %s: %v", path, err)
	case err != nil: // JSON that is no report, or one with impossible values.
		return input{}, refuse(ExitUsage, "%s: %v", path, err)
	case reports.Len() == 0:
		return input{}, refuse(ExitUsage, "%s has no report: nothing was compared", path)
	}
	in := input{path: path, kind: diff.KindReport, reports: reports, either: !named}
	if extension == ".jsonl" || reports.Len() > 1 {
		in.kind = diff.KindReports
	}
	return in, nil
}

// startOf reads as much as the header of a PDF file can be away from the start.
func startOf(path string) ([]byte, error) {
	if info, err := statInput(path); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	f, err := openStructureInput(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, 1024))
}

func saved(reports *diff.Reports, i int) side {
	if i < 0 {
		return nil
	}
	return func(context.Context) (*report.File, int) {
		f, _ := reports.File(i) // It was read once already.
		return f, ExitUsage
	}
}

func (d *diffRun) pdf(path string) side {
	return func(ctx context.Context) (*report.File, int) {
		d.workers <- struct{}{}
		defer func() { <-d.workers }()
		checked := d.check(ctx, path)
		if d.compare.NoText && checked.exit == ExitUnreadable {
			checked.log = "" // The text of a parser can quote the file.
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if checked.notice == d.notice {
			checked.notice = "" // Workers repeat what they say about the environment.
		} else if checked.notice != "" {
			d.notice = checked.notice
		}
		checked.logTo(d.stderr, "diff")
		return &checked.report, checked.exit
	}
}

// directories pairs the PDF files of two directories by their path in them.
func (d *diffRun) directories(ctx context.Context, baseline, candidate string) ([]versions, int, error) {
	before, now := d.list(ctx, baseline), d.list(ctx, candidate)
	exit := ExitOK
	if len(before.unreadable)+len(now.unreadable) > 0 {
		exit = ExitUnreadable
	}
	for _, l := range []listing{before, now} {
		if len(l.files) == 0 && ctx.Err() == nil {
			// All files of the other directory would look added or removed.
			return nil, 0, refuse(worseIn(diffSeriousness, exit, ExitUsage), "no PDF file found under %s: nothing was compared", l.dir)
		}
	}
	names := maps.Clone(before.files)
	maps.Copy(names, now.files)
	var list []versions
	for _, name := range slices.Sorted(maps.Keys(names)) {
		v := versions{path: name}
		if path, ok := before.files[name]; ok {
			v.baseline = d.pdf(path)
		} else {
			v.problem = before.hides(name)
		}
		if path, ok := now.files[name]; ok {
			v.candidate = d.pdf(path)
		} else {
			v.problem = cmp.Or(v.problem, now.hides(name))
			// There is nothing to compare it with, so it need not be checked.
			v.baseline = func(context.Context) (*report.File, int) {
				return &report.File{Input: report.FileFacts{Path: before.files[name]}}, ExitOK
			}
		}
		switch {
		case v.problem != "" || v.candidate == nil:
		case v.baseline == nil:
			v.pdfs = 1
		default:
			v.pdfs = 2
		}
		list = append(list, v)
	}
	return list, exit, nil
}

// listing has the PDF files below a directory by their path in it, and the directories
// below it that could not be read.
type listing struct {
	dir        string
	files      map[string]string
	unreadable []string
}

func (d *diffRun) list(ctx context.Context, dir string) listing {
	l := listing{dir: dir, files: map[string]string{}}
	below := len(entryPath(dir, ""))
	find := walk{ctx: ctx,
		file: func(path string) error { l.files[filepath.ToSlash(path[below:])] = path; return nil },
		unreadable: func(path string, err error) {
			logLine(d.stderr, "uacheck diff: cannot read directory %s: %v", path, withoutPath(err))
			l.unreadable = append(l.unreadable, filepath.ToSlash(path[min(below, len(path)):]))
		},
		link: func(path string) {
			logLine(d.stderr, "uacheck diff: link to a directory, not followed: %s", path)
		},
	}
	_ = find.directory(dir) // The only error is that of ctx.
	return l
}

// hides says why a file that is not in the list may exist, or returns "".
func (l listing) hides(name string) string {
	for _, dir := range l.unreadable {
		if dir == "" || strings.HasPrefix(name, dir+"/") {
			return fmt.Sprintf("The directory %s could not be read.", entryPath(l.dir, dir))
		}
	}
	return ""
}

// all compares the files and writes each in the order of the list as soon as it can. It
// starts no new file when ctx ends or the output fails.
func (d *diffRun) all(ctx context.Context, files []versions, out *diff.Output) (exit int, err error) {
	pdfs := 0
	for _, v := range files {
		pdfs += v.pdfs
	}
	// The workers share the memory, so each is told how many there can be.
	run, stop := context.WithCancel(context.WithValue(ctx, jobsKey{}, min(d.jobs, pdfs)))
	defer stop()
	d.workers = make(chan struct{}, d.jobs)
	type result struct {
		file diff.File
		exit int
	}
	// The queue bounds how many results can wait for a slow file before them.
	queue, active := make(chan chan result, waitingPerJob*min(d.jobs, 1<<20)), make(chan struct{}, d.jobs)
	var working sync.WaitGroup
	working.Go(func() {
		defer close(queue)
		for _, v := range files {
			done := make(chan result, 1)
			select {
			case active <- struct{}{}:
			case <-run.Done():
			}
			if run.Err() != nil {
				return
			}
			select {
			case queue <- done:
			case <-run.Done():
				return
			}
			working.Go(func() {
				f, code := d.one(run, v)
				done <- result{f, code}
				<-active
			})
		}
	})
	defer working.Wait()
	for done := range queue {
		r := <-done
		exit = worseIn(diffSeriousness, exit, r.exit)
		if err = out.Add(r.file); err != nil {
			stop()
			return exit, err
		}
	}
	return exit, nil
}

// one compares one file.
func (d *diffRun) one(ctx context.Context, v versions) (diff.File, int) {
	if v.problem != "" {
		return diff.Skipped(v.path, v.problem), ExitUnreadable
	}
	var files [2]*report.File
	var codes [2]int
	var both sync.WaitGroup
	for i, load := range []side{v.baseline, v.candidate} {
		if load != nil {
			both.Go(func() { files[i], codes[i] = load(ctx) })
		}
	}
	both.Wait()
	f := diff.Compare(v.path, files[0], files[1], d.compare)
	switch {
	case f.Status == diff.NotCompared:
		code := ExitUsage
		for i, file := range files {
			if file != nil && file.Verdict == report.VerdictError {
				code = worseIn(diffSeriousness, code, codes[i])
			}
		}
		if v.single {
			logLine(d.stderr, "uacheck diff: cannot compare: %s", f.Problem)
		}
		return f, code
	case len(f.Regressions) > 0:
		return f, ExitFindings
	case len(f.Uncertainties) > 0 && !d.allowIncomplete:
		return f, ExitIncomplete
	}
	return f, ExitOK
}
