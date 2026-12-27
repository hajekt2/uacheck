package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"ua1.dev/uacheck/internal/report"
)

// walkChunk bounds how many directory entries one read holds. A flat directory
// costs one chunk of entries whatever its size; filepath.WalkDir would read a
// whole directory at once, including every file that is not a PDF.
const walkChunk = 256

// entryPath appends a name to a directory as the user wrote it. filepath.Join
// would shorten "link/../set" to "set", which is another directory when link leads
// elsewhere.
func entryPath(dir, name string) string {
	if os.IsPathSeparator(dir[len(dir)-1]) {
		return dir + name
	}
	return dir + string(os.PathSeparator) + name
}

// walk finds the files to check below a directory. Everything whose name ends in
// .pdf, in any case, is one, also what is not a regular file or cannot be read:
// its worker then says so without opening it. Links to directories are not
// followed, because one can lead back to an ancestor.
type walk struct {
	ctx context.Context
	// file gets every file, in the order of the file system. Its error ends the walk.
	file func(path string) error
	// unreadable gets a directory that cannot be read, or not to its end.
	unreadable func(dir string, err error)
	// link gets every link to a directory.
	link func(path string)
}

func (w walk) directory(dir string) error {
	if refuseDevice(dir) != nil {
		w.unreadable(dir, errDeviceName)
		return nil
	}
	directory, err := os.Open(dir)
	if err != nil {
		w.unreadable(dir, err)
		return nil
	}
	defer func() { _ = directory.Close() }()
	for w.ctx.Err() == nil {
		chunk, readErr := directory.ReadDir(walkChunk)
		for _, entry := range chunk {
			path := entryPath(dir, entry.Name())
			switch {
			case entry.IsDir():
				err = w.directory(path)
			case entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 && isDirectory(path): // A Windows junction is irregular.
				w.link(path)
			case strings.EqualFold(filepath.Ext(entry.Name()), ".pdf"):
				err = w.file(path)
			}
			if err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			w.unreadable(dir, readErr)
			return nil
		}
	}
	return w.ctx.Err()
}

func isDirectory(path string) bool {
	info, err := statInput(path)
	return err == nil && info.IsDir()
}

// waitingPerJob bounds, for each job, the files of a SARIF log that are started
// and not yet written.
const waitingPerJob = 4

// checkDirectory checks every PDF file under dir. It writes each result as soon
// as it can, so memory does not grow with the reports. A SARIF log is in the order
// of the paths and a finished file waits there for the earlier ones; a slow one
// holds back the start of further files instead of letting reports pile up. When
// ctx ends or the output fails, the walk ends, no new file is started and the
// running workers stop.
func checkDirectory(ctx context.Context, dir string, opts checkOptions, stdout, stderr io.Writer, invocation workerInvocation) int {
	type job struct {
		index int
		path  string
		jobs  int // The most files that are checked at the same time.
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	out := &directoryOutput{format: opts.format, stdout: stdout, stderr: stderr, stop: stop, exit: ExitOK, waiting: map[int]func() error{}}
	if opts.format == formatSARIF {
		out.sarif = report.NewSARIF(stdout, toolVersion, opts.catalogue)
		// Text keeps only a line per file, so there a slow one idles no worker.
		out.places = make(chan struct{}, waitingPerJob*min(opts.jobs, 1<<20))
	}
	work := make(chan job)
	files := 0
	go func() {
		defer close(work)
		atWork := opts.jobs
		send := func(path string) error {
			if out.places != nil {
				select {
				case out.places <- struct{}{}:
				case <-run.Done():
					return run.Err()
				}
			}
			if run.Err() != nil {
				return run.Err()
			}
			select {
			case work <- job{files, path, atWork}:
				files++
				return nil
			case <-run.Done():
				return run.Err()
			}
		}
		find := walk{ctx: run, file: send, unreadable: out.unreadable, link: out.link}
		// The only error is that of run.
		if opts.format == formatJSONL {
			_ = find.directory(dir)
			return
		}
		// Text is for reading and a SARIF log is one document, so both are in the
		// order of the paths.
		var paths []string
		find.file = func(path string) error { paths = append(paths, path); return nil }
		_ = find.directory(dir)
		slices.Sort(paths)
		atWork = min(atWork, len(paths))
		for _, path := range paths {
			if send(path) != nil {
				return
			}
		}
	}()
	var workers sync.WaitGroup
	for range opts.jobs {
		workers.Go(func() {
			for j := range work {
				out.add(j.index, checkFile(context.WithValue(run, jobsKey{}, j.jobs), j.path, opts, invocation))
			}
		})
	}
	workers.Wait()

	if ctx.Err() != nil {
		out.exit = worse(out.exit, ExitTimeout)
		out.totals.Interrupted = true
	}
	if files == 0 && out.exit == ExitOK {
		// Exit 0 without a report would look like a good result.
		logLine(stderr, "uacheck check: no PDF file found under %s: nothing was checked", dir)
		return ExitUsage
	}
	if out.err == nil {
		switch opts.format {
		case formatText:
			out.err = out.totals.WriteTotals(stdout)
		case formatSARIF:
			out.err = out.sarif.Close(out.exit, didItsWork(out.exit), out.totals.Interrupted)
		}
	}
	if out.err != nil {
		logLine(stderr, "uacheck check: write output: %v", out.err)
		return ExitInternal
	}
	return out.exit
}

// directoryOutput writes the results of several workers.
type directoryOutput struct {
	mu             sync.Mutex
	format         string
	stdout, stderr io.Writer
	stop           func() // Ends the run.
	exit           int
	err            error  // The first failure to write to stdout. It ends the run.
	notice         string // The last one written.

	// For text and SARIF: a file waits until all earlier files are out.
	sarif   *report.SARIF
	places  chan struct{} // Only for SARIF: one value per started file that is not written.
	totals  report.Directory
	waiting map[int]func() error
	next    int
}

// unreadable reports a directory whose files are missing in the output. For jsonl
// stderr and the exit code have to do, because every line is about one file.
func (o *directoryOutput) unreadable(dir string, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.exit = worse(o.exit, ExitUnreadable)
	o.totals.AddUnreadableDirectory()
	if o.sarif != nil {
		o.sarif.UnreadableDirectory(dir, withoutPath(err).Error())
	}
	logLine(o.stderr, "uacheck check: cannot read directory %s: %v", dir, withoutPath(err))
}

func (o *directoryOutput) link(path string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	logLine(o.stderr, "uacheck check: link to a directory, not followed: %s", path)
	if o.sarif != nil {
		o.sarif.LinkNotFollowed(path)
	}
}

func (o *directoryOutput) add(index int, c checkedFile) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return
	}
	o.exit = worse(o.exit, c.exit)
	if c.notice == o.notice {
		c.notice = "" // Workers repeat what they say about the environment.
	} else if c.notice != "" {
		o.notice = c.notice
	}
	c.logTo(o.stderr, "check")
	if o.err = o.write(index, c); o.err != nil {
		o.stop()
	}
}

func (o *directoryOutput) write(index int, c checkedFile) error {
	if o.format == formatJSONL {
		return report.WriteJSON(o.stdout, c.report)
	}
	if o.format == formatSARIF {
		o.waiting[index] = func() error { return o.sarif.Add(c.report) }
	} else {
		var line strings.Builder
		_ = o.totals.WriteFile(&line, c.report, c.exit != ExitOK) // A strings.Builder takes everything.
		o.waiting[index] = func() error {
			_, err := io.WriteString(o.stdout, line.String())
			return err
		}
	}
	for {
		write, ok := o.waiting[o.next]
		if !ok {
			return nil
		}
		delete(o.waiting, o.next)
		o.next++
		if err := write(); err != nil {
			return err
		}
		if o.places != nil {
			<-o.places
		}
	}
}
