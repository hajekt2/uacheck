// Command collect-notices writes a consolidated third-party notices bundle for
// binary releases of uacheck. This is release tooling, never a product command
// or part of make build.
//
//	go run ./scripts/collect-notices -out build/THIRD-PARTY-NOTICES.txt
//
// It resolves the third-party Go modules and packages linked into ./cmd/uacheck
// and ./internal/raster with CGO_ENABLED=0, verifies every linked module carries
// a licence file, collects both root and nested linked-package LICENSE*,
// COPYING* and NOTICE* files, and concatenates:
//
//  1. uacheck LICENSE and NOTICE
//  2. Go standard library LICENSE
//  3. Verbatim LICENSE*, COPYING* and NOTICE* files for every linked Go module
//     and linked package directory within it
//  4. Embedded PDFium and Adobe reference-data notices from docs/
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	defaultOut = "build/THIRD-PARTY-NOTICES.txt"
	separator  = "================================================================================"
	subRule    = "--------------------------------------------------------------------------------"
)

var (
	targetPackages = []string{"./cmd/uacheck", "./internal/raster"}
	docNoticeFiles = []string{
		"docs/third-party-notices.md",
		"docs/adobe-core14-afm-license.md",
		"docs/adobe-glyph-list-license.md",
	}
)

type moduleInfo struct {
	Path    string
	Version string
	Dir     string
	PkgDirs []string
	Replace *moduleInfo
}

type goListPackage struct {
	Dir    string
	Module *goListModule
}

type goListModule struct {
	Path    string
	Version string
	Main    bool
	Dir     string
	Replace *goListModule
}

func main() {
	root := flag.String("root", ".", "repository root directory")
	out := flag.String("out", defaultOut, "output notice bundle path")
	goos := flag.String("goos", "", "target GOOS for go list (default: host)")
	goarch := flag.String("goarch", "", "target GOARCH for go list (default: host)")
	flag.Parse()
	if err := run(*root, *out, *goos, *goarch); err != nil {
		fmt.Fprintln(os.Stderr, "collect-notices:", err)
		os.Exit(1)
	}
}

func run(root, out, goos, goarch string) error {
	mods, err := linkedModules(root, goos, goarch)
	if err != nil {
		return err
	}
	goroot, err := goRootDir(root)
	if err != nil {
		return err
	}
	data, err := collect(root, goroot, mods)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(out); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create output directory %s: %w", dir, err)
		}
	}
	return os.WriteFile(out, data, 0o644)
}

func goRootDir(root string) (string, error) {
	cmd := exec.Command("go", "env", "GOROOT")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve GOROOT: %w", err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", errors.New("GOROOT is empty")
	}
	return dir, nil
}

func linkedModules(root, goos, goarch string) ([]moduleInfo, error) {
	args := append([]string{"list", "-deps", "-json"}, targetPackages...)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	env := withEnv(os.Environ(), "CGO_ENABLED", "0")
	if goos != "" {
		env = withEnv(env, "GOOS", goos)
	}
	if goarch != "" {
		env = withEnv(env, "GOARCH", goarch)
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("go list -deps -json: %w: %s", err, msg)
		}
		return nil, fmt.Errorf("go list -deps -json: %w", err)
	}

	byPath := map[string]*moduleInfo{}
	seenPkgDirs := map[string]map[string]bool{}
	dec := json.NewDecoder(&stdout)
	for {
		var pkg goListPackage
		err := dec.Decode(&pkg)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		if pkg.Module == nil || pkg.Module.Main {
			continue
		}
		m := convertModule(pkg.Module)
		if m.Dir == "" {
			return nil, fmt.Errorf("module %s %s has no local cache directory; run go mod download", m.Path, m.Version)
		}
		existing, ok := byPath[m.Path]
		if !ok {
			copyMod := m
			existing = &copyMod
			byPath[m.Path] = existing
			seenPkgDirs[m.Path] = map[string]bool{}
		}
		if pkg.Dir != "" {
			cleanPkg := filepath.Clean(pkg.Dir)
			if !seenPkgDirs[m.Path][cleanPkg] {
				seenPkgDirs[m.Path][cleanPkg] = true
				existing.PkgDirs = append(existing.PkgDirs, cleanPkg)
			}
		}
	}
	if len(byPath) == 0 {
		return nil, errors.New("no third-party modules found in go list output")
	}

	mods := make([]moduleInfo, 0, len(byPath))
	for _, m := range byPath {
		slices.Sort(m.PkgDirs)
		mods = append(mods, *m)
	}
	slices.SortFunc(mods, func(a, b moduleInfo) int {
		return cmp.Compare(a.Path, b.Path)
	})
	return mods, nil
}

func convertModule(m *goListModule) moduleInfo {
	info := moduleInfo{
		Path:    m.Path,
		Version: m.Version,
		Dir:     m.Dir,
	}
	if m.Replace != nil {
		rep := convertModule(m.Replace)
		info.Replace = &rep
		if info.Dir == "" {
			info.Dir = rep.Dir
		}
	}
	return info
}

func withEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return append(out, prefix+value)
}

func collect(root, goroot string, modules []moduleInfo) ([]byte, error) {
	if len(modules) == 0 {
		return nil, errors.New("no linked third-party modules provided")
	}

	var buf bytes.Buffer
	buf.WriteString("uacheck — Consolidated Third-Party Notices\n")
	buf.WriteString("Generated by scripts/collect-notices (make notices) for binary distributions.\n\n")

	// 1. uacheck LICENSE and NOTICE.
	writeSection(&buf, "1. uacheck")
	for _, rel := range []string{"LICENSE", "NOTICE"} {
		if err := appendFile(&buf, rel, filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			return nil, err
		}
	}

	// 2. Go standard library LICENSE.
	writeSection(&buf, "2. Go standard library")
	if err := appendFile(&buf, "Go standard library (LICENSE)", filepath.Join(goroot, "LICENSE")); err != nil {
		return nil, err
	}

	// 3. Linked third-party Go modules (including nested linked-package notices).
	sorted := slices.Clone(modules)
	slices.SortFunc(sorted, func(a, b moduleInfo) int {
		return cmp.Compare(a.Path, b.Path)
	})
	writeSection(&buf, fmt.Sprintf("3. Linked third-party Go modules (%d modules)", len(sorted)))
	for _, m := range sorted {
		if m.Dir == "" {
			return nil, fmt.Errorf("module %s %s has no directory", m.Path, m.Version)
		}
		files, err := findModuleNotices(m.Dir, m.PkgDirs)
		if err != nil {
			return nil, fmt.Errorf("module %s %s: %w", m.Path, m.Version, err)
		}
		heading := fmt.Sprintf("Module: %s %s", m.Path, m.Version)
		if m.Replace != nil {
			heading += fmt.Sprintf(" (replaced by %s %s)", m.Replace.Path, m.Replace.Version)
		}
		for _, rel := range files {
			if err := appendFile(&buf, fmt.Sprintf("%s — %s", heading, rel), filepath.Join(m.Dir, filepath.FromSlash(rel))); err != nil {
				return nil, fmt.Errorf("module %s %s: %w", m.Path, m.Version, err)
			}
		}
	}

	// 4. Embedded PDFium and Adobe reference-data notices.
	writeSection(&buf, "4. Embedded PDFium renderer and reference data notices")
	for _, rel := range docNoticeFiles {
		if err := appendFile(&buf, rel, filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			return nil, err
		}
	}

	return buf.Bytes(), nil
}

// findModuleNotices scans modDir and every directory on the path from each
// linked package directory in pkgDirs up to modDir. It returns deduplicated
// module-relative slash paths in deterministic order, failing if no LICENSE*
// or COPYING* file is found.
func findModuleNotices(modDir string, pkgDirs []string) ([]string, error) {
	modRoot := filepath.Clean(modDir)
	dirsToScan := map[string]bool{modRoot: true}
	for _, pkgDir := range pkgDirs {
		if pkgDir == "" {
			continue
		}
		cur := filepath.Clean(pkgDir)
		for {
			rel, err := filepath.Rel(modRoot, cur)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				break
			}
			dirsToScan[cur] = true
			if cur == modRoot {
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}

	orderedDirs := make([]string, 0, len(dirsToScan))
	for d := range dirsToScan {
		orderedDirs = append(orderedDirs, d)
	}
	slices.Sort(orderedDirs)

	seen := map[string]bool{}
	var found []string
	hasLicence := false
	for _, dir := range orderedDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("read directory %s: %w", dir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			lower := strings.ToLower(name)
			isLicence := strings.HasPrefix(lower, "license") || strings.HasPrefix(lower, "copying")
			isNotice := strings.HasPrefix(lower, "notice")
			if !isLicence && !isNotice {
				continue
			}
			if isLicence {
				hasLicence = true
			}
			rel, err := filepath.Rel(modRoot, filepath.Join(dir, name))
			if err != nil {
				return nil, fmt.Errorf("relative path for %s: %w", name, err)
			}
			slashRel := filepath.ToSlash(rel)
			if !seen[slashRel] {
				seen[slashRel] = true
				found = append(found, slashRel)
			}
		}
	}
	if !hasLicence {
		return nil, fmt.Errorf("no LICENSE* or COPYING* file found in %s", modRoot)
	}

	slices.SortFunc(found, compareNoticeRelPath)
	return found, nil
}

func compareNoticeRelPath(a, b string) int {
	aDir, aBase := path.Dir(a), path.Base(a)
	bDir, bBase := path.Dir(b), path.Base(b)
	aNested := aDir != "."
	bNested := bDir != "."
	if aNested != bNested {
		if !aNested {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(aDir, bDir); c != 0 {
		return c
	}
	aNotice := strings.HasPrefix(strings.ToLower(aBase), "notice")
	bNotice := strings.HasPrefix(strings.ToLower(bBase), "notice")
	if aNotice != bNotice {
		if !aNotice {
			return -1
		}
		return 1
	}
	return cmp.Compare(aBase, bBase)
}

func writeSection(buf *bytes.Buffer, title string) {
	buf.WriteString(separator)
	buf.WriteByte('\n')
	buf.WriteString(title)
	buf.WriteByte('\n')
	buf.WriteString(separator)
	buf.WriteString("\n\n")
}

func appendFile(buf *bytes.Buffer, label, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s (%s): %w", label, path, err)
	}
	buf.WriteString(subRule)
	buf.WriteByte('\n')
	buf.WriteString(label)
	buf.WriteByte('\n')
	buf.WriteString(subRule)
	buf.WriteString("\n\n")
	buf.Write(data)
	if len(data) == 0 || data[len(data)-1] != '\n' {
		buf.WriteByte('\n')
	}
	buf.WriteByte('\n')
	return nil
}
