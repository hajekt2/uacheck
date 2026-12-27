package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Both the real product guard and the buildable launcher fixtures use this
// complete go-list/AST/reference path, not just the string matcher in isolation.
func auditProductGraph(ctx context.Context, directory string) error {
	return auditProductGraphFor(ctx, directory, runtime.GOOS)
}

// auditProductGraphFor audits the files that a build for another system has.
func auditProductGraphFor(ctx context.Context, directory, system string) error {
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "-json", ".")
	cmd.Dir = directory
	cmd.Env = append(os.Environ(), "GOOS="+system)
	graph, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("list product graph: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(graph))
	for decoder.More() {
		var pkg struct {
			ImportPath string
			Dir        string
			GoFiles    []string
			CgoFiles   []string
		}
		if err := decoder.Decode(&pkg); err != nil {
			return err
		}
		if marker := forbiddenProductReference([]byte(pkg.ImportPath)); marker != "" {
			return fmt.Errorf("product imports test-only validator (%s): %s", marker, pkg.ImportPath)
		}
		for _, name := range append(pkg.GoFiles, pkg.CgoFiles...) {
			data, err := os.ReadFile(filepath.Join(pkg.Dir, name))
			if err != nil {
				return err
			}
			if err := auditProcessSource(pkg.ImportPath, name, data); err != nil {
				return err
			}
			if marker := forbiddenProductReference(data); marker != "" {
				return fmt.Errorf("product source references removed validator or helper (%s): %s/%s", marker, pkg.ImportPath, name)
			}
		}
	}
	return nil
}
