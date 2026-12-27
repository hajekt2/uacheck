package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/report"
)

// reportsByPath decodes jsonl output. Lines come in the order in which files are
// done, so they are found by path.
func reportsByPath(t *testing.T, out string) map[string]report.File {
	t.Helper()
	files := map[string]report.File{}
	for line := range strings.Lines(out) {
		f := decodeReport(t, line)
		if _, twice := files[f.Input.Path]; twice {
			t.Errorf("two reports for %s", f.Input.Path)
		}
		files[f.Input.Path] = f
	}
	return files
}

// One line per file, whatever happened to the others, and the most serious exit
// code. The result does not depend on the number of jobs.
func TestDirectory(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	clean := writePDF(t, dir, "clean.pdf", cleanPDF())
	failing := writePDF(t, dir, "nested/failing.pdf", failingPDF())
	broken := writePDF(t, dir, "broken.PDF", []byte("not a PDF"))
	writePDF(t, dir, "notes.txt", []byte("no PDF"))

	want := fmt.Sprintf("%s: NOT CHECKED - The file has no complete PDF header.\n%s: NO FAILURES FOUND - a person still has to answer 2 questions; advice from 1 rule\n"+
		"%s: FAIL - 1 conformance rule failed; advice from 1 rule\n\n"+
		"More about one file: uacheck check %[1]s\n"+
		"3 files: 1 failed, 0 incomplete, 1 with no failures found, 1 not checked.\n", broken, clean, failing)
	single := map[string]string{}
	for _, path := range []string{clean, failing, broken} {
		_, single[path], _ = check("-format", "json", path)
	}
	for _, jobs := range []string{"1", "2", "64"} {
		if code, out, log := check("-jobs", jobs, dir); code != ExitUnreadable || out != want || log != "" {
			t.Errorf("%s jobs: exit %d, stderr %q\n%s\nwant\n%s", jobs, code, log, out, want)
		}
		code, out, log := check("-format", "jsonl", "-jobs", jobs, dir)
		if code != ExitUnreadable || log != "" || len(reportsByPath(t, out)) != 3 {
			t.Errorf("%s jobs: exit %d, stderr %q\n%s", jobs, code, log, out)
		}
		for line := range strings.Lines(out) {
			if path := decodeReport(t, line).Input.Path; line != single[path] {
				t.Errorf("%s: the report differs from that of the file alone", path)
			}
		}
	}
}

func TestDirectoryWithWorkersThatFail(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	clean := writePDF(t, dir, "clean.pdf", cleanPDF())
	stalls := writePDF(t, dir, "stalls.pdf", nil)
	if code, _, log := check("-jobs", "2", "-timeout", "4s", dir); code != ExitTimeout || log != "" {
		t.Errorf("deadline: exit %d, stderr %q", code, log)
	}
	crashes := writePDF(t, dir, "crashes.pdf", nil)
	gone := writePDF(t, dir, "disappears.pdf", cleanPDF())
	code, out, log := check("-format", "jsonl", "-jobs", "4", "-timeout", "4s", dir)
	if code != ExitInternal {
		t.Errorf("exit %d, want %d: an internal error is the most serious", code, ExitInternal)
	}
	if strings.Count(log, "\n") != 1 || !strings.HasPrefix(log, "uacheck check: "+crashes+": worker failed: exit status 2: panic: ") {
		t.Errorf("stderr %q", log)
	}
	files := reportsByPath(t, out)
	if len(files) != 4 || len(files[clean].Findings) == 0 || files[clean].Verdict == report.VerdictError {
		t.Errorf("the good file lost its report: %s", out)
	}
	for path, cause := range map[string]report.Cause{stalls: report.CauseDeadline, crashes: report.CauseStopped, gone: report.CauseNotReadable} {
		if f := files[path]; len(f.Findings) != 1 || f.Findings[0].Code != string(cause) {
			t.Errorf("%s: %+v", path, f.Findings)
		}
	}
}

// A slow file holds back no line of jsonl, and only later lines of text.
func TestOrderOfLines(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	held := writePDF(t, dir, "held.pdf", cleanPDF())
	last := writePDF(t, dir, "last.pdf", cleanPDF())
	order := func(args ...string) []string {
		_, out, _ := check(append(args, "-jobs", "2", dir)...)
		paths := []string{held, last}
		slices.SortFunc(paths, func(a, b string) int { return strings.Index(out, a) - strings.Index(out, b) })
		return paths
	}
	if got := order("-format", "jsonl"); !slices.Equal(got, []string{last, held}) {
		t.Errorf("jsonl waits for a slow file: %q", got)
	}
	if got := order(); !slices.Equal(got, []string{held, last}) {
		t.Errorf("text is not in the order of the paths: %q", got)
	}
}

// Nothing whose name ends in .pdf is passed over in silence.
func TestAdmittedFiles(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	keep := writePDF(t, dir, "keep.pdf", cleanPDF())
	inner := writePDF(t, dir, "sub/INNER.PDF", cleanPDF())
	below := writePDF(t, dir, "directory.pdf/below.pdf", cleanPDF())
	writePDF(t, dir, "notes.txt", nil)
	writePDF(t, dir, "no-extension", nil)
	links := map[string]string{
		"link.pdf": keep, "sub/link.pdf": inner, "to-directory.pdf": at("sub"), "to-directory": at("sub"),
		"gone.pdf": at("gone"), "gone.txt": at("gone"), "sub/up.pdf": dir, "loop.pdf": at("loop.pdf"),
	}
	for name, target := range links {
		if err := os.Symlink(target, at(name)); err != nil {
			t.Fatal(err)
		}
	}
	code, out, log := check("-format", "jsonl", "-jobs", "4", dir)
	files := reportsByPath(t, out)
	got := slices.Sorted(maps.Keys(files))
	want := []string{keep, at("link.pdf"), at("loop.pdf"), at("gone.pdf"), inner, at("sub/link.pdf"), below}
	slices.Sort(want)
	if !slices.Equal(got, want) || code != ExitUnreadable {
		t.Errorf("exit %d, files %q", code, got)
	}
	notes := strings.SplitAfter(log, "\n")
	slices.Sort(notes)
	wantNotes := []string{""}
	for _, name := range []string{"sub/up.pdf", "to-directory", "to-directory.pdf"} {
		wantNotes = append(wantNotes, "uacheck check: link to a directory, not followed: "+at(name)+"\n")
	}
	if !slices.Equal(notes, wantNotes) {
		t.Errorf("stderr %q", log)
	}
	for name, why := range map[string]string{"loop.pdf": "too many levels of symbolic links", "gone.pdf": "no such file"} {
		if f := files[at(name)]; f.Verdict != report.VerdictError || len(f.Findings) != 1 || !strings.Contains(f.Findings[0].Message, why) {
			t.Errorf("%s: %+v", name, f.Findings)
		}
	}
	if f := files[at("link.pdf")]; f.Input.SHA256 == "" || f.Input.SHA256 != files[keep].Input.SHA256 {
		t.Errorf("the link was not read: %+v", f.Input)
	}
}

// Nothing to check must not look like a good result. A link to a directory does
// not change the exit code, here or beside a good file.
func TestDirectoryWithoutPDF(t *testing.T) {
	needsSafeInput(t)
	for _, format := range []string{"text", "jsonl"} {
		dir := t.TempDir()
		writePDF(t, dir, "notes.txt", nil)
		link := filepath.Join(dir, "link")
		if err := os.Symlink(t.TempDir(), link); err != nil {
			t.Fatal(err)
		}
		named := "uacheck check: link to a directory, not followed: " + link + "\n"
		code, out, log := check("-format", format, "-jobs", "8", dir)
		if code != ExitUsage || out != "" || log != named+"uacheck check: no PDF file found under "+dir+": nothing was checked\n" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", format, code, out, log)
		}
		writePDF(t, dir, "clean.pdf", cleanPDF())
		if code, _, log := check("-format", format, dir); code != ExitOK || log != named {
			t.Errorf("%s: exit %d, stderr %q", format, code, log)
		}
	}
}

func makeUnreadable(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores the mode")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// The walk goes on past a directory that it cannot read, wherever the file system
// lists it, and nobody can take the rest for everything.
func TestUnreadableDirectory(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	clean := writePDF(t, dir, "m/clean.pdf", cleanPDF())
	failing := writePDF(t, dir, "m/failing.pdf", failingPDF())
	for _, name := range []string{"a\x1b[31m\nb", "z"} {
		writePDF(t, dir, name+"/hidden.pdf", cleanPDF())
		makeUnreadable(t, filepath.Join(dir, name))
	}
	for _, format := range []string{"text", "jsonl"} {
		code, out, log := check("-format", format, dir)
		if code != ExitUnreadable || !strings.Contains(out, clean) || !strings.Contains(out, failing) || strings.Contains(out, "hidden") {
			t.Errorf("%s: exit %d\n%s", format, code, out)
		}
		lines := strings.SplitAfter(log, "\n")
		slices.Sort(lines)
		if want := []string{"", "uacheck check: cannot read directory " + dir + "/a [31m b: permission denied\n", "uacheck check: cannot read directory " + dir + "/z: permission denied\n"}; !slices.Equal(lines, want) {
			t.Errorf("%s: stderr %q", format, log)
		}
		if end := "2 files: 1 failed, 0 incomplete, 1 with no failures found, 0 not checked. 2 directories could not be read, their files are not counted.\n"; format == "text" && !strings.HasSuffix(out, end) {
			t.Errorf("text: %s", out)
		}
	}

	hidden := filepath.Join(dir, "z")
	for format, want := range map[string]string{
		"text":  "0 files: 0 failed, 0 incomplete, 0 with no failures found, 0 not checked. 1 directory could not be read, its files are not counted.\n",
		"jsonl": "",
	} {
		if code, out, log := check("-format", format, hidden); code != ExitUnreadable || out != want || !strings.Contains(log, "cannot read directory "+hidden) {
			t.Errorf("%s: only an unreadable directory: exit %d, stdout %q, stderr %q", format, code, out, log)
		}
	}
}

func TestDirectoryOfUnreadablePDFs(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	for _, name := range []string{"a.pdf", "b.pdf"} {
		makeUnreadable(t, writePDF(t, dir, name, cleanPDF()))
	}
	code, out, log := check("-format", "jsonl", dir)
	files := reportsByPath(t, out)
	if code != ExitUnreadable || len(files) != 2 || log != "" {
		t.Errorf("exit %d, stderr %q\n%s", code, log, out)
	}
	for path, f := range files {
		if f.Verdict != report.VerdictError || len(f.Findings) != 1 || f.Findings[0].Code != string(report.CauseNotReadable) || !strings.Contains(f.Findings[0].Message, "permission denied") {
			t.Errorf("%s: %s %+v", path, f.Verdict, f.Findings)
		}
	}
	if code, out, _ := check(dir); code != ExitUnreadable || !strings.HasSuffix(out, "2 files: 0 failed, 0 incomplete, 0 with no failures found, 2 not checked.\n") {
		t.Errorf("text: exit %d\n%s", code, out)
	}
}

// ".." after a link leads out of the directory that the link names. The run must
// check that directory, and its paths must name the files that were checked.
func TestDirectoryBehindLink(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	writePDF(t, dir, "actual/set/x.pdf", failingPDF())
	writePDF(t, dir, "actual/leaf/notes.txt", nil)
	writePDF(t, dir, "alias/set/x.pdf", cleanPDF())
	if err := os.Symlink("../actual/leaf", filepath.Join(dir, "alias/link")); err != nil {
		t.Fatal(err)
	}
	for _, argument := range []string{dir + "/alias/link/../set", dir + "/alias/link/../set/"} {
		want := strings.TrimSuffix(argument, "/") + "/x.pdf"
		if code, out, _ := check(argument); code != ExitFindings || !strings.HasPrefix(out, want+": FAIL") {
			t.Errorf("%s: exit %d\n%s", argument, code, out)
		}
		code, out, _ := check("-format", "jsonl", argument)
		f, ok := reportsByPath(t, out)[want]
		if code != ExitFindings || !ok {
			t.Fatalf("%s: exit %d\n%s", argument, code, out)
		}
		data, err := os.ReadFile(f.Input.Path)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != f.Input.SHA256 {
			t.Errorf("%s is not the file that was checked: %v", f.Input.Path, err)
		}
	}
}

// limitedWriter fails after some writes, like a full disk.
type limitedWriter struct{ accepts, writes int }

func (w *limitedWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes > w.accepts {
		return 0, errors.New("disk full")
	}
	return len(p), nil
}

func TestWriteErrorStopsDirectory(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	for _, name := range []string{"a.pdf", "b.pdf", "c.pdf", "d.pdf"} {
		writePDF(t, dir, name, cleanPDF())
	}
	for _, format := range []string{"text", "jsonl"} {
		stdout, started := &limitedWriter{accepts: 1}, 0
		var log bytes.Buffer
		code := runCheck([]string{"-format", format, dir}, stdout, &log, func(path string) (string, []string, error) {
			started++
			return testInvocation(path)
		})
		if code != ExitInternal || log.String() != "uacheck check: write output: disk full\n" || stdout.writes != 2 {
			t.Errorf("%s: exit %d after %d writes, stderr %q", format, code, stdout.writes, log.String())
		}
		if started != 2 {
			t.Errorf("%s: %d files checked after the output failed", format, started)
		}
	}
}

// Files that are being checked when the output fails would be checked for nothing.
func TestWriteErrorStopsWorkers(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	writePDF(t, dir, "a.pdf", cleanPDF())
	writePDF(t, dir, "b/stalls.pdf", nil) // It would take 20 seconds.
	for _, format := range []string{"text", "jsonl"} {
		var log bytes.Buffer
		start := time.Now()
		code := runCheck([]string{"-format", format, "-jobs", "2", dir}, failingWriter{}, &log, testInvocation)
		if code != ExitInternal || log.String() != "uacheck check: write output: write failed\n" || time.Since(start) > 15*time.Second {
			t.Errorf("%s: exit %d after %s, stderr %q", format, code, time.Since(start), log.String())
		}
	}
}

// The walk ends with its context, also where it finds no file.
func TestWalkStops(t *testing.T) {
	dir := t.TempDir()
	writePDF(t, dir, "sub/notes.txt", nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (walk{ctx: ctx}).directory(dir); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// The walk holds one chunk of a directory, not all of it: 20,000 files that are
// not PDF cost no more memory than 200.
func TestWalkHoldsOneChunk(t *testing.T) {
	held := func(notes int) int64 {
		dir := t.TempDir()
		for i := range notes {
			writePDF(t, dir, fmt.Sprintf("notes-%05d.txt", i), nil)
		}
		for _, name := range []string{"a.pdf", "nested/b.pdf", "c.pdf"} {
			writePDF(t, dir, name, nil)
		}
		heap := func() int64 {
			var stats runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&stats)
			return int64(stats.HeapAlloc)
		}
		before, most, files := heap(), int64(0), 0
		all := walk{ctx: t.Context(), unreadable: func(dir string, err error) { t.Error(dir, err) }}
		all.file = func(string) error { files++; most = max(most, heap()-before); return nil }
		if err := all.directory(dir); err != nil || files != 3 {
			t.Fatal(files, err)
		}
		return most
	}
	small, large := held(200), held(20000)
	if large-small > 512<<10 {
		t.Errorf("the walk held %d bytes with 200 other files and %d with 20,000", small, large)
	}
}

// heapAtLine measures the live heap when a run writes its last line, while all it
// keeps is still in use.
type heapAtLine struct {
	last, lines int
	heap        uint64
	bytes       int
}

func (w *heapAtLine) Write(p []byte) (int, error) {
	w.bytes += len(p)
	if w.lines += bytes.Count(p, []byte("\n")); w.heap == 0 && w.lines >= w.last {
		var stats runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&stats)
		w.heap = stats.HeapAlloc
	}
	return len(p), nil
}

// A run keeps no report, so 1,000 files cost no more memory than 100. The reports
// are real: the workers repeat the answer for a real file, which saves the time
// of checking it 1,100 times.
func TestMemoryDoesNotFollowTheReports(t *testing.T) {
	needsSafeInput(t)
	var saved bytes.Buffer
	source := writePDF(t, t.TempDir(), "source.pdf", incompletePDF())
	if code := runCheckWorker(source, &saved, io.Discard); code != ExitOK {
		t.Fatal(code)
	}
	_, one, _ := check("-format", "json", "-rules", "-limit", "0", source)
	held := func(format string, files int) uint64 {
		dir := t.TempDir()
		for i := range files {
			writePDF(t, dir, fmt.Sprintf("%04d.pdf", i), nil)
		}
		answers := writePDF(t, t.TempDir(), "saved.answer", saved.Bytes())
		var log bytes.Buffer
		out := &heapAtLine{last: files}
		code := runCheck([]string{"-format", format, "-rules", "-limit", "0", "-jobs", "4", dir}, out, &log, func(string) (string, []string, error) {
			return testInvocation(answers)
		})
		if code != ExitIncomplete || log.Len() > 0 || out.lines < files || format == formatJSONL && out.bytes < files*len(one)*9/10 {
			t.Fatalf("exit %d, %d lines with %d bytes, stderr %q", code, out.lines, out.bytes, log.String())
		}
		return out.heap
	}
	for _, format := range []string{formatJSONL, formatText} {
		few, many := held(format, 100), held(format, 1000)
		t.Logf("%s: %d bytes with 100 files, %d with 1,000, one report has %d", format, few, many, len(one))
		// Keeping the reports takes at least 900 times the size of one.
		if limit := few + 100*uint64(len(one)); many > limit {
			t.Errorf("%s: 1,000 files hold %d bytes and 100 files %d: the reports are kept", format, many, few)
		}
	}
}
