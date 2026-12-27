package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// TestRealCLI builds the command of this tree and drives the tool with it, so
// that a change of the command's output cannot go unnoticed.
func TestRealCLI(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "uacheck")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../cmd/uacheck").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	defs := catalogue.Definitions()

	const (
		good       = "7.1-t01-pass-a.pdf"
		noAlt      = "7.3-t01-fail-a.pdf"
		unseen     = "7.3-t01-fail-b.pdf" // labelled as failing, but is the good file
		unreadable = "7.1-t02-fail-a.pdf"
		figureRule = "figure-alternative-text"
	)
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[10] = strings.Replace(objects[10], " /Alt (synthetic box)", "", 1)
	contents := map[string][]byte{
		good:       pdftest.Catalog(pdftest.CatalogXMP),
		noAlt:      pdftest.SerializeWithInfo(objects, 14),
		unseen:     pdftest.Catalog(pdftest.CatalogXMP),
		unreadable: []byte("not a PDF"),
	}
	write := func(t *testing.T, name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	hash := func(data []byte) string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	for name, data := range contents {
		write(t, name, data)
	}
	manifest := func(t *testing.T, names ...string) string {
		var entries []string
		for _, name := range names {
			entries = append(entries, fmt.Sprintf(`{"path":%q,"sha256":%q}`, name, hash(contents[name])))
		}
		return write(t, "manifest.json", []byte(fmt.Sprintf(`{"corpora":[{"id":%q,"files":[%s]}]}`,
			corpusVeraPDF, strings.Join(entries, ","))))
	}
	o := options{binary: binary, corpus: dir, jsonPath: "-", jobs: 4, timeout: time.Minute}

	t.Run("outcomes", func(t *testing.T) {
		got, err := check(ctx, binary, time.Minute, defs, file{path: filepath.Join(dir, good), sha256: hash(contents[good])})
		if err != nil {
			t.Fatal(err)
		}
		for id, want := range map[string]rule.Outcome{
			"document-title-metadata":         rule.OutcomePass,
			figureRule:                        rule.OutcomePass,
			"encryption-allows-accessibility": rule.OutcomeNotApplicable,
			"encryption-permissions-present":  rule.OutcomeNotApplicable,
		} {
			if got[id].Outcome != want {
				t.Errorf("%s: got %+v, want %s", id, got[id], want)
			}
		}
	})

	t.Run("run", func(t *testing.T) {
		o := o
		o.manifest = manifest(t, good, noAlt, unseen, unreadable)
		o.expectations = write(t, "none.json", []byte(`{"version":1,"entries":[]}`))
		var out bytes.Buffer
		if code, _ := run(ctx, o, &out); code != exitBroken {
			t.Fatalf("unreadable file: exit %d\n%s", code, out.String())
		}
		var sum summary
		if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
			t.Fatal(err)
		}
		files := map[string]result{}
		for _, r := range sum.Files {
			files[r.Name] = r
		}
		if r := files[good]; r.Class != classClean || len(r.Failed) > 0 {
			t.Errorf("good file: %s, failed %v", r.Class, r.Failed)
		}
		if r := files[noAlt]; r.Class != classCaught || !slices.Equal(r.Rules, []string{figureRule}) {
			t.Errorf("figure without alternative text: %s %v %s", r.Class, r.Rules, r.Detail)
		}
		if r := files[unseen]; r.Class != classMissed {
			t.Errorf("file without the labelled defect: %s %v", r.Class, r.Rules)
		}
		if r := files[unreadable]; r.Class != classError {
			t.Errorf("unreadable file: %s", r.Class)
		}

		o.manifest, o.jsonPath = manifest(t, good, noAlt, unseen), ""
		if code, _ := run(ctx, o, &out); code != exitUnexpected {
			t.Fatalf("unlisted miss: exit %d", code)
		}
		o.expectations = write(t, "listed.json", []byte(`{"version":1,"entries":[{"corpus":"verapdf-ua1","file":"7.3-t01-fail-b.pdf","kind":"miss","status":"open","reason":"clause 7.3"}]}`))
		if code, err := run(ctx, o, &out); code != exitOK {
			t.Fatalf("every difference listed: exit %d, %v\n%s", code, err, out.String())
		}
		write(t, good, []byte("changed"))
		if code, _ := run(ctx, o, &out); code != exitBroken {
			t.Fatalf("changed corpus file: exit %d", code)
		}
	})
}
