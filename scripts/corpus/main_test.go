package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestValidateManifest(t *testing.T) {
	valid := Manifest{
		Version: 1, DiskBudgetBytes: 10,
		Corpora: []Corpus{{
			ID: "sample", FileCount: 1, TotalBytes: 3,
			Files: []File{{Path: "one.pdf", URL: "https://example.test/one.pdf", Size: 3, SHA256: sum([]byte("pdf"))}},
		}},
	}
	if err := validateManifest(valid); err != nil {
		t.Fatalf("validate valid manifest: %v", err)
	}
	valid.Corpora[0].Files[0].Path = "../outside.pdf"
	if err := validateManifest(valid); err == nil {
		t.Fatal("unsafe path accepted")
	}
}

func TestFetchURLAndIdempotency(t *testing.T) {
	payload := []byte("%PDF-test")
	requests := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write(payload)
	}))
	defer server.Close()
	root := t.TempDir()
	f := File{Path: "nested/sample.pdf", URL: server.URL, Size: int64(len(payload)), SHA256: sum(payload)}
	client := server.Client()
	if err := fetchURL(client, root, "sample", f); err != nil {
		t.Fatal(err)
	}
	if err := fetchURL(client, root, "sample", f); err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
	got, err := os.ReadFile(filepath.Join(root, "sample", f.Path))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("fetched contents = %q, err = %v", got, err)
	}
}

func TestFetchURLRejectsBadHash(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("bad"))
	}))
	defer server.Close()
	f := File{Path: "sample.pdf", URL: server.URL, Size: 3, SHA256: sum([]byte("pdf"))}
	if err := fetchURL(server.Client(), t.TempDir(), "sample", f); err == nil {
		t.Fatal("bad digest accepted")
	}
}

func TestRefuseGitWorkTree(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q", root)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	if err := refuseGitWorkTree(filepath.Join(root, "corpus")); err == nil {
		t.Fatal("output inside git work tree accepted")
	}
}

func TestManifestJSONRoundTrip(t *testing.T) {
	want := Manifest{Version: 1, DiskBudgetBytes: 10, Corpora: []Corpus{{ID: "x", FileCount: 0, TotalBytes: 0}}}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Manifest
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != want.Version || got.DiskBudgetBytes != want.DiskBudgetBytes {
		t.Fatalf("round trip = %#v", got)
	}
}
