// Command corpus fetches immutable, hash-pinned public test PDFs.
// This is test tooling, never a product command or part of make build.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultManifest = "docs/corpus/manifest.json"
	defaultOutput   = "../uacheck-corpus/public"
	maxCorpusBytes  = int64(3_000_000_000)
)

type Manifest struct {
	Version         int           `json:"version"`
	DiskBudgetBytes int64         `json:"disk_budget_bytes"`
	Corpora         []Corpus      `json:"corpora"`
	Unavailable     []Unavailable `json:"unavailable,omitempty"`
}

type Unavailable struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Reason string `json:"reason"`
}

type Corpus struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Source     Source  `json:"source"`
	License    License `json:"license"`
	FileCount  int     `json:"file_count"`
	TotalBytes int64   `json:"total_bytes"`
	Files      []File  `json:"files"`
}

type Source struct {
	URL            string `json:"url"`
	Repository     string `json:"repository,omitempty"`
	Path           string `json:"path,omitempty"`
	Commit         string `json:"commit,omitempty"`
	ArchiveURL     string `json:"archive_url,omitempty"`
	ArchiveSize    int64  `json:"archive_size,omitempty"`
	ArchiveSHA256  string `json:"archive_sha256,omitempty"`
	ArchiveCapture string `json:"archive_capture,omitempty"`
}

type License struct {
	SPDX         string `json:"spdx"`
	URL          string `json:"url"`
	LocalTestUse bool   `json:"local_test_use"`
	Attribution  string `json:"attribution"`
}

type File struct {
	Path          string `json:"path"`
	UpstreamPath  string `json:"upstream_path"`
	URL           string `json:"url,omitempty"`
	ArchiveMember string `json:"archive_member,omitempty"`
	Role          string `json:"role"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "fetch":
		runFetch(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: scripts/corpus fetch [--manifest path] [--out directory]")
}

func runFetch(args []string) {
	fs := flag.NewFlagSet("fetch", flag.ExitOnError)
	manifestPath := fs.String("manifest", defaultManifest, "hash-pinned corpus manifest")
	out := fs.String("out", defaultOutput, "corpus output directory, outside any Git checkout")
	if err := fs.Parse(args); err != nil {
		fatal(err)
	}
	if fs.NArg() != 0 {
		fatal(fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " ")))
	}
	if err := fetch(*manifestPath, *out); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "corpus:", err)
	os.Exit(1)
}

func fetch(manifestPath, output string) error {
	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		return fmt.Errorf("parse manifest: %w", err)
	}
	if err := validateManifest(manifest); err != nil {
		return err
	}
	if err := refuseGitWorkTree(output); err != nil {
		return err
	}
	if manifest.DiskBudgetBytes <= 0 || manifest.DiskBudgetBytes > maxCorpusBytes {
		return fmt.Errorf("manifest disk budget must be between 1 and %d bytes", maxCorpusBytes)
	}
	var total int64
	for _, c := range manifest.Corpora {
		for _, f := range c.Files {
			if f.Size > manifest.DiskBudgetBytes-total {
				return fmt.Errorf("manifest corpus exceeds disk budget of %d bytes", manifest.DiskBudgetBytes)
			}
			total += f.Size
		}
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return fmt.Errorf("create output: %w", err)
	}
	root, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	if err := refuseGitWorkTree(root); err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	for _, c := range manifest.Corpora {
		if !c.License.LocalTestUse {
			return fmt.Errorf("corpus %q license does not permit local test use", c.ID)
		}
		if c.Source.ArchiveURL != "" {
			if err := fetchArchive(client, root, c); err != nil {
				return err
			}
			continue
		}
		for _, f := range c.Files {
			if err := fetchURL(client, root, c.ID, f); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateManifest(m Manifest) error {
	if m.Version != 1 {
		return fmt.Errorf("unsupported manifest version %d", m.Version)
	}
	if len(m.Corpora) == 0 {
		return errors.New("manifest has no corpora")
	}
	seen := make(map[string]bool)
	for _, c := range m.Corpora {
		if c.ID == "" || strings.ContainsAny(c.ID, `/\\`) || seen[c.ID] {
			return fmt.Errorf("empty or duplicate corpus id %q", c.ID)
		}
		seen[c.ID] = true
		if len(c.Files) == 0 || c.FileCount != len(c.Files) {
			return fmt.Errorf("corpus %q file_count does not match its file list", c.ID)
		}
		if c.Source.ArchiveURL != "" && (c.Source.ArchiveSize <= 0 || c.Source.ArchiveSize > maxCorpusBytes || !validHash(c.Source.ArchiveSHA256)) {
			return fmt.Errorf("corpus %q has invalid archive size or SHA-256", c.ID)
		}
		var corpusBytes int64
		filePaths := make(map[string]bool, len(c.Files))
		for _, f := range c.Files {
			if err := safeRelative(f.Path); err != nil {
				return fmt.Errorf("corpus %q: %w", c.ID, err)
			}
			if filePaths[f.Path] {
				return fmt.Errorf("corpus %q has duplicate file path %q", c.ID, f.Path)
			}
			filePaths[f.Path] = true
			if f.Size < 0 || !validHash(f.SHA256) {
				return fmt.Errorf("corpus %q file %q has invalid size or SHA-256", c.ID, f.Path)
			}
			if f.Size > maxCorpusBytes-corpusBytes {
				return fmt.Errorf("corpus %q exceeds the maximum corpus size", c.ID)
			}
			corpusBytes += f.Size
			if f.ArchiveMember != "" && c.Source.ArchiveURL == "" {
				return fmt.Errorf("corpus %q file %q requires an archive URL", c.ID, f.Path)
			}
			if f.ArchiveMember == "" && f.URL == "" {
				return fmt.Errorf("corpus %q file %q has no download source", c.ID, f.Path)
			}
		}
		if corpusBytes != c.TotalBytes {
			return fmt.Errorf("corpus %q total_bytes = %d, file list sums to %d", c.ID, c.TotalBytes, corpusBytes)
		}
	}
	return nil
}

func validHash(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size
}

func safeRelative(path string) error {
	if path == "" || filepath.IsAbs(path) || filepath.Clean(path) != path || path == "." || strings.HasPrefix(path, ".."+string(filepath.Separator)) {
		return fmt.Errorf("unsafe relative path %q", path)
	}
	return nil
}

func refuseGitWorkTree(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	probe := abs
	for {
		if resolved, err := filepath.EvalSymlinks(probe); err == nil {
			probe = resolved
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	for dir := probe; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
			if b, err := cmd.Output(); err == nil {
				return fmt.Errorf("refusing output inside Git work tree %s", strings.TrimSpace(string(b)))
			}
			return fmt.Errorf("refusing output under Git metadata at %s", dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	cmd := exec.Command("git", "-C", probe, "rev-parse", "--show-toplevel")
	if b, err := cmd.Output(); err == nil {
		return fmt.Errorf("refusing output inside Git work tree %s", strings.TrimSpace(string(b)))
	}
	return nil
}

func fetchURL(client *http.Client, root, corpusID string, f File) error {
	dest := filepath.Join(root, corpusID, filepath.FromSlash(f.Path))
	if err := ensureParent(root, dest); err != nil {
		return err
	}
	if matches(dest, f.Size, f.SHA256) {
		return nil
	}
	data, err := get(client, f.URL, f.Size)
	if err != nil {
		return fmt.Errorf("download %s: %w", f.URL, err)
	}
	return install(dest, data, f.Size, f.SHA256)
}

func fetchArchive(client *http.Client, root string, c Corpus) error {
	allPresent := true
	for _, f := range c.Files {
		dest := filepath.Join(root, c.ID, filepath.FromSlash(f.Path))
		if !matches(dest, f.Size, f.SHA256) {
			allPresent = false
			break
		}
	}
	if allPresent {
		return nil
	}
	archive, err := get(client, c.Source.ArchiveURL, c.Source.ArchiveSize)
	if err != nil {
		return fmt.Errorf("download corpus archive %q: %w", c.ID, err)
	}
	if int64(len(archive)) != c.Source.ArchiveSize || sum(archive) != c.Source.ArchiveSHA256 {
		return fmt.Errorf("corpus %q archive size or SHA-256 mismatch", c.ID)
	}
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return fmt.Errorf("read corpus %q zip: %w", c.ID, err)
	}
	members := make(map[string]*zip.File, len(zr.File))
	for _, zf := range zr.File {
		members[zf.Name] = zf
	}
	for _, f := range c.Files {
		zf := members[f.ArchiveMember]
		if zf == nil || zf.FileInfo().IsDir() {
			return fmt.Errorf("corpus %q archive member missing: %s", c.ID, f.ArchiveMember)
		}
		if zf.UncompressedSize64 > uint64(f.Size) {
			return fmt.Errorf("corpus %q member exceeds manifest size: %s", c.ID, f.ArchiveMember)
		}
		r, err := zf.Open()
		if err != nil {
			return err
		}
		data, readErr := io.ReadAll(io.LimitReader(r, f.Size+1))
		closeErr := r.Close()
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		dest := filepath.Join(root, c.ID, filepath.FromSlash(f.Path))
		if err := ensureParent(root, dest); err != nil {
			return err
		}
		if err := install(dest, data, f.Size, f.SHA256); err != nil {
			return fmt.Errorf("corpus %q member %s: %w", c.ID, f.ArchiveMember, err)
		}
	}
	return nil
}

func get(client *http.Client, source string, maxBytes int64) ([]byte, error) {
	if !strings.HasPrefix(source, "https://") {
		return nil, fmt.Errorf("source must use public HTTPS: %s", source)
	}
	resp, err := client.Get(source)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	if resp.Request == nil || resp.Request.URL.Scheme != "https" {
		return nil, errors.New("HTTPS source redirected to a non-HTTPS URL")
	}
	if maxBytes < 0 {
		return nil, errors.New("negative response size limit")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds manifest size limit of %d bytes", maxBytes)
	}
	return data, nil
}

func install(dest string, data []byte, size int64, digest string) error {
	if int64(len(data)) != size || sum(data) != digest {
		return fmt.Errorf("download integrity mismatch for %s", dest)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".corpus-*.partial")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, dest)
}

func ensureParent(root, dest string) error {
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	r, err := filepath.Rel(root, dest)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return fmt.Errorf("destination escapes corpus directory: %s", dest)
	}
	return nil
}

func matches(path string, size int64, digest string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() != size {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && sum(data) == digest
}

func sum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
