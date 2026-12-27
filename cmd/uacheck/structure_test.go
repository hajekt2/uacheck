package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/structure"
)

// Exercise the real worker code in a process without rebuilding the CLI in each
// test. Only executable/arguments change; watchdog, caps, and result handling
// are the production parent path. No command factory can bypass cancellation.
func testWorkerInvocation(path string) (string, []string, error) {
	return os.Args[0], []string{"-test.run=^TestStructureWorkerProcess$", "--", path}, nil
}

func TestStructureWorkerProcess(t *testing.T) {
	for i, arg := range os.Args {
		if arg != "--" || i+1 >= len(os.Args) {
			continue
		}
		path := os.Args[i+1]
		switch path {
		case "test:stall":
			// A partial response must not escape when the worker is killed.
			_, _ = os.Stdout.Write([]byte(`{"schema_version":`))
			time.Sleep(10 * time.Second)
			os.Exit(0)
		case "test:failure":
			_, _ = os.Stdout.Write([]byte(`{"partial":true}`))
			_, _ = os.Stderr.Write([]byte("known worker failure\n"))
			os.Exit(ExitInternal)
		case "test:killed":
			_, _ = os.Stderr.Write([]byte("a warning before the end\n"))
			if self, err := os.FindProcess(os.Getpid()); err == nil && self.Kill() == nil {
				time.Sleep(10 * time.Second)
			}
			os.Exit(0)
		case "test:twice":
			_, _ = os.Stdout.Write([]byte("{}\n{}\n"))
			os.Exit(0)
		case "test:stderr-overflow":
			_, _ = os.Stderr.Write(bytes.Repeat([]byte{'x'}, maxWorkerStderr+1))
			os.Exit(0)
		}
		os.Exit(runStructureWorker(path, os.Stdout, os.Stderr))
	}
}

func TestStructureCommand(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed for safe input")
	}
	path := filepath.Join(t.TempDir(), "form.pdf")
	if err := os.WriteFile(path, pdftest.Form(true), 0600); err != nil {
		t.Fatal(err)
	}
	var out, log bytes.Buffer
	if code := runStructure([]string{path}, &out, &log, testWorkerInvocation); code != ExitOK || log.Len() != 0 {
		t.Fatalf("code=%d stderr=%q", code, log.String())
	}
	var result structure.Output
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.SchemaVersion != "objects-1" || result.Document == nil || len(result.Document.Pages) != 2 || len(result.Document.Objects) == 0 {
		t.Fatalf("bad output: %+v", result)
	}
	if facts := result.Document.Structure; facts == nil || !facts.Complete || len(facts.Nodes) != 7 || len(facts.RoleEdges) != 1 || len(facts.ParentTree) != 3 {
		t.Fatalf("structure worker lost syntax facts: %+v", facts)
	}
	want, err := structure.Extract(context.Background(), pdftest.Form(true))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.MarshalIndent(want, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), append(encoded, '\n')) {
		t.Fatal("command JSON differs from documented contract")
	}
	out.Reset()
	log.Reset()
	if code := runStructure([]string{path}, failingWriter{}, &log, testWorkerInvocation); code != ExitInternal || !strings.Contains(log.String(), "write output") {
		t.Fatalf("write failure code=%d stderr=%q", code, log.String())
	}
}

// shortWriter takes less than it is given and does not say so.
type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }

func TestStructureShortWrite(t *testing.T) {
	needsSafeInput(t)
	var log bytes.Buffer
	path := writePDF(t, t.TempDir(), "form.pdf", pdftest.Form(false))
	if code := runStructure([]string{path}, shortWriter{}, &log, testWorkerInvocation); code != ExitInternal || log.String() != "uacheck structure: write output: short write\n" {
		t.Errorf("exit %d, stderr %q", code, log.String())
	}
}

func TestStructureUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"a", "b"}, {"-timeout", "0", "a"}, {"-timeout", "-1s", "a"}, {"-timeout", "no", "a"}, {"-unknown", "a"}} {
		var out, log bytes.Buffer
		if code := runStructure(args, &out, &log, testWorkerInvocation); code != ExitUsage || out.Len() != 0 || log.Len() == 0 {
			t.Fatalf("args=%v code=%d stdout=%q stderr=%q", args, code, out.String(), log.String())
		}
	}
	var out, log bytes.Buffer
	if code := runStructure([]string{"-help"}, &out, &log, testWorkerInvocation); code != ExitOK || !strings.HasPrefix(out.String(), structureUsage+"\n") || log.Len() != 0 {
		t.Fatalf("help contract lost: code=%d stdout=%q stderr=%q", code, out.String(), log.String())
	}
}

func TestStructureFailures(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "truncated.pdf")
	if err := os.WriteFile(bad, []byte("%PDF-1.7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path    string
		code    int
		message string
	}{
		{filepath.Join(t.TempDir(), "missing.pdf"), ExitUnreadable, "uacheck structure:"},
		{bad, ExitUnreadable, "uacheck structure:"},
		{t.TempDir(), ExitUnreadable, "regular file"},
		{"test:failure", ExitInternal, "known worker failure"},
		{"test:twice", ExitInternal, "not one JSON document"},
		{"test:stderr-overflow", ExitInternal, "output limit"},
	} {
		var out, log bytes.Buffer
		if code := runStructure([]string{tc.path}, &out, &log, testWorkerInvocation); code != tc.code || out.Len() != 0 || !strings.Contains(log.String(), tc.message) {
			t.Fatalf("path=%s code=%d stdout=%q stderr=%q", tc.path, code, out.String(), log.String())
		}
	}
}

func TestStructureParserLimits(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed")
	}
	for _, name := range []string{"depth", "unreferenced-object-size"} {
		t.Run(name, func(t *testing.T) {
			objects := pdftest.FormObjects(false)
			if name == "depth" {
				objects[5] = "<< /Type /StructElem /S /Document /P 5 0 R /K " + strings.Repeat("[", 65) + "0" + strings.Repeat("]", 65) + " >>"
			} else {
				objects = append(objects, "<< /Alt ("+strings.Repeat("a", (4<<20)+100)+") >>")
			}
			path := filepath.Join(t.TempDir(), "capped.pdf")
			if err := os.WriteFile(path, pdftest.Serialize(objects), 0600); err != nil {
				t.Fatal(err)
			}
			var out, log bytes.Buffer
			if code := runStructure([]string{path}, &out, &log, testWorkerInvocation); code != ExitUnreadable || out.Len() != 0 || !strings.Contains(log.String(), "limit") {
				t.Fatalf("silent partial CLI output: code=%d bytes=%d stderr=%q", code, out.Len(), log.String())
			}
		})
	}
}

func TestStructureWatchdog(t *testing.T) {
	start := time.Now()
	var out, log bytes.Buffer
	if code := runStructure([]string{"-timeout", "100ms", "test:stall"}, &out, &log, testWorkerInvocation); code != ExitTimeout || out.Len() != 0 || !strings.Contains(log.String(), "timeout") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), log.String())
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("worker watchdog did not bound the stalled process")
	}
}

func TestCappedBuffer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := cappedBuffer{limit: 3, cancel: cancel}
	if n, err := b.Write([]byte("ab")); n != 2 || err != nil {
		t.Fatal("positive control failed")
	}
	if _, err := b.Write([]byte("cd")); err == nil || !b.overflow || ctx.Err() == nil || b.buffer.String() != "ab" {
		t.Fatal("cap did not cancel without growing the buffer")
	}
}

func TestCappedBufferCopy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := cappedBuffer{limit: 3, cancel: cancel}
	// LimitReader hides WriterTo, so this catches a promoted ReaderFrom that
	// would otherwise bypass Write in exec's pipe-copy path.
	_, err := io.Copy(&b, io.LimitReader(strings.NewReader("abcd"), 4))
	if err == nil || !b.overflow || ctx.Err() == nil || b.buffer.Len() > 3 {
		t.Fatal("io.Copy bypassed worker output cap")
	}
}

func TestStructureWorkerEncodingFailure(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed")
	}
	path := filepath.Join(t.TempDir(), "form.pdf")
	if err := os.WriteFile(path, pdftest.Form(false), 0600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if code := runStructureWorker(path, failingWriter{}, &log); code != ExitInternal || !strings.Contains(log.String(), "encode output") {
		t.Fatal("worker encoder failure lost")
	}
}
