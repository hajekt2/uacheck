package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	corpusVeraPDF   = "verapdf-ua1"
	corpusReference = "pdfua-reference-suite-1.1-2020"
)

// file is one labelled PDF. Every reference suite file is expected to pass.
type file struct {
	Corpus string `json:"corpus"`
	Name   string `json:"file"`
	Clause string `json:"clause,omitempty"`
	Test   int    `json:"test,omitempty"`
	// Conditions are the Matterhorn conditions of a file of the defect set.
	Conditions []string `json:"conditions,omitempty"`
	ExpectFail bool     `json:"expect_fail"`
	// Disputed files are reported but not scored.
	Disputed bool `json:"disputed,omitempty"`
	path     string
	sha256   string
	// base names the good file that a defect was put in, and layout the file
	// layout. Only the defect set has them.
	base, layout string
}

// The corpus spells one name "7-18.3-..." instead of "7.18.3-...".
var corpusName = regexp.MustCompile(`^(\d+(?:[.-]\d+)*)-t(\d+)-(pass|fail)-[a-z0-9]+\.pdf$`)

func parseName(name string) (clause string, test int, fail bool, err error) {
	m := corpusName.FindStringSubmatch(path.Base(name))
	if m == nil {
		return "", 0, false, fmt.Errorf("file name %q does not say clause, test and pass or fail", name)
	}
	test, err = strconv.Atoi(m[2])
	return strings.ReplaceAll(m[1], "-", "."), test, m[3] == "fail", err
}

// loadFiles lists the pinned files of each corpus in roots and verifies that the
// local copies are the pinned ones, so that two runs measure the same input.
func loadFiles(manifest string, roots map[string]string) ([]file, error) {
	var doc struct {
		Corpora []struct {
			ID    string `json:"id"`
			Files []struct {
				Path   string `json:"path"`
				SHA256 string `json:"sha256"`
			} `json:"files"`
		} `json:"corpora"`
	}
	data, err := os.ReadFile(manifest)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	var files []file
	found := 0
	for _, c := range doc.Corpora {
		root, wanted := roots[c.ID]
		if !wanted {
			continue
		}
		found++
		for _, entry := range c.Files {
			if !strings.HasSuffix(entry.Path, ".pdf") {
				continue
			}
			f := file{Corpus: c.ID, Name: entry.Path, sha256: entry.SHA256}
			if c.ID == corpusVeraPDF {
				if f.Clause, f.Test, f.ExpectFail, err = parseName(entry.Path); err != nil {
					return nil, err
				}
			}
			if f.path, err = filepath.Abs(filepath.Join(root, filepath.FromSlash(entry.Path))); err != nil {
				return nil, err
			}
			if err := verify(f); err != nil {
				return nil, err
			}
			files = append(files, f)
		}
	}
	if found != len(roots) || len(files) == 0 {
		return nil, fmt.Errorf("manifest %s does not pin every requested corpus", manifest)
	}
	return files, nil
}

func verify(f file) error {
	data, err := os.ReadFile(f.path)
	if err != nil {
		return fmt.Errorf("corpus file: %w", err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != f.sha256 {
		return fmt.Errorf("corpus file %s differs from the pinned copy", f.path)
	}
	return nil
}
