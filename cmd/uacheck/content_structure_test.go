package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/structure"
)

func TestContentStructureSnapshotWorker(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed for safe input")
	}
	path := filepath.Join(t.TempDir(), "owned.pdf")
	if err := os.WriteFile(path, pdftest.Form(false), 0600); err != nil {
		t.Fatal(err)
	}
	for _, request := range []bool{false, true} {
		var out, log bytes.Buffer
		if code := runStructureExtract(path, &out, &log, request); code != ExitOK {
			t.Fatal(code, log.String())
		}
		var snapshot structure.Output
		if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		d := snapshot.Document
		if (d.ContentObservation != nil) != request || d.Facts.Recovery.NoRepairReadVerified != request || d.Facts.Recovery.NoRepairReadAttempted != request {
			t.Fatal("request or certificate lost", request, d.Facts.Recovery)
		}
		if request && (d.ContentObservation.Schema != "content-observation-1" || !d.ContentObservation.OperatorsComplete || d.Content.Schema != "content-2") {
			t.Fatal(d.ContentObservation)
		}
	}
	// The parent forwards the opt-in mode through the same bounded worker path.
	var out, log bytes.Buffer
	invoked := false
	code := runStructure([]string{"--content-facts", path}, &out, &log, func(got string) (string, []string, error) {
		invoked = true
		if got != path {
			t.Fatal(got)
		}
		return os.Args[0], []string{structureWorkerArg, path}, nil
	})
	// A test binary does not implement the private production entrypoint.
	// It must fail within the worker boundary, never publish a false snapshot.
	if !invoked || code == ExitOK || out.Len() != 0 {
		t.Fatal(invoked, code, out.String(), log.String())
	}
}
