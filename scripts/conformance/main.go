// Command conformance runs a uacheck binary over labelled PDF/UA-1 files and
// reports which known failures it catches and which good files it rejects.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	"ua1.dev/uacheck/internal/rule"
)

const (
	exitOK         = 0
	exitUnexpected = 1
	exitBroken     = 2
)

type options struct {
	binary, corpus, reference, defects string
	manifest, expectations             string
	verapdf, results, jsonPath         string
	jobs                               int
	timeout                            time.Duration
}

func main() {
	var o options
	flag.StringVar(&o.binary, "uacheck", "build/uacheck", "uacheck binary to measure")
	flag.StringVar(&o.corpus, "corpus", "", "directory that holds the veraPDF corpus folder PDF_UA-1")
	flag.StringVar(&o.reference, "reference", "", "directory that holds the PDF/UA reference suite files")
	flag.StringVar(&o.defects, "defect-set", "", "directory with the generated defect set, instead of -corpus")
	flag.StringVar(&o.manifest, "manifest", "docs/corpus/manifest.json", "manifest that pins the corpus files")
	flag.StringVar(&o.expectations, "expectations", "scripts/conformance/expectations.json", "listed disagreements")
	flag.StringVar(&o.verapdf, "verapdf", "", "veraPDF JSON report to compare with")
	flag.StringVar(&o.results, "results", "", "CSV file with the answers of another checker, to score instead of uacheck")
	flag.StringVar(&o.jsonPath, "json", "", "write the full result as JSON to this file, or - for standard output")
	flag.IntVar(&o.jobs, "jobs", min(runtime.NumCPU(), 8), "files checked at the same time")
	flag.DurationVar(&o.timeout, "timeout", 5*time.Minute, "time limit for one file")
	flag.Parse()
	if flag.NArg() > 0 || !o.valid() {
		flag.Usage()
		os.Exit(exitBroken)
	}
	code, err := run(context.Background(), o, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance:", err)
	}
	os.Exit(code)
}

// valid reports whether exactly one set of files is chosen and the other options
// go with it.
func (o options) valid() bool {
	return (o.corpus == "") != (o.defects == "") && (o.reference == "" || o.corpus != "") &&
		(o.results == "" || o.verapdf == "") && o.jobs >= 1
}

func run(ctx context.Context, o options, stdout io.Writer) (int, error) {
	catalogue, err := rule.Builtin()
	if err != nil {
		return exitBroken, err
	}
	defs := catalogue.Definitions()

	roots := map[string]string{corpusVeraPDF: o.corpus}
	if o.reference != "" {
		roots[corpusReference] = o.reference
	}
	var files []file
	if o.defects != "" {
		roots = map[string]string{corpusDefects: o.defects}
		files, err = loadDefectSet(o.defects)
	} else {
		files, err = loadFiles(o.manifest, roots)
	}
	if err != nil {
		return exitBroken, err
	}
	expected, err := loadExpectations(o.expectations, defs)
	if err != nil {
		return exitBroken, err
	}
	var reference map[string][]testRef
	if o.verapdf != "" {
		if reference, err = loadVeraPDF(o.verapdf); err != nil {
			return exitBroken, err
		}
	}

	answer := func(f file) (report, error) { return check(ctx, o.binary, o.timeout, defs, f) }
	if o.results != "" {
		other, err := loadResults(o.results)
		if err != nil {
			return exitBroken, err
		}
		defs, expected, answer = other.defs, nil, other.get
		// The other layouts are optional.
		files = slices.DeleteFunc(files, func(f file) bool {
			_, ok := find(other.files, f.Name)
			return !ok && f.layout != "" && f.layout != layoutPlain
		})
	}

	results := checkAll(o.jobs, defs, files, answer)
	discountBases(defs, results)
	scored, layouts := compareLayouts(results)
	sum := summarise(scored)
	sum.Layouts, sum.other = layouts, o.results != ""
	sum.Errors = failures(results)
	sum.Unlisted, sum.Stale, sum.Open, sum.Accepted = compare(expected, scored, roots)
	if reference != nil {
		sum.VeraPDF = compareVeraPDF(defs, scored, reference)
	}

	if o.jsonPath != "-" {
		writeText(stdout, sum)
	}
	if o.jsonPath != "" {
		if err := writeJSON(o.jsonPath, stdout, sum); err != nil {
			return exitBroken, err
		}
	}
	switch {
	case len(sum.Errors) > 0:
		return exitBroken, fmt.Errorf("%d file(s) could not be measured", len(sum.Errors))
	case o.results != "":
	case len(sum.Unlisted) > 0 || len(sum.Stale) > 0:
		return exitUnexpected, errors.New("results differ from the listed disagreements")
	}
	return exitOK, nil
}

// checkAll asks for the answer on every file, jobs at a time, and classifies it.
func checkAll(jobs int, defs []rule.Definition, files []file, answer func(file) (report, error)) []result {
	results := make([]result, len(files))
	next := make(chan int)
	var wg sync.WaitGroup
	for range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				checked, err := answer(files[i])
				if err != nil {
					results[i] = result{file: files[i], Class: classError, Detail: err.Error()}
					continue
				}
				results[i] = classify(defs, files[i], checked)
			}
		}()
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()
	return results
}

func writeJSON(path string, stdout io.Writer, sum summary) error {
	data, err := json.MarshalIndent(sum, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if path == "-" {
		_, err = stdout.Write(data)
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
