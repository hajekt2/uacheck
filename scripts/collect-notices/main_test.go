package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const repoRoot = "../.."

func TestCollectMatchesLinkedModulesAndRequiredNotices(t *testing.T) {
	mods, err := linkedModules(repoRoot, "", "")
	if err != nil {
		t.Fatal(err)
	}
	wantModules := []string{
		"github.com/clipperhouse/uax29/v2",
		"github.com/google/uuid",
		"github.com/hhrutter/tiff",
		"github.com/jolestar/go-commons-pool/v2",
		"github.com/klippa-app/go-pdfium",
		"github.com/mattn/go-runewidth",
		"github.com/pdfcpu/pdfcpu",
		"github.com/tetratelabs/wazero",
		"github.com/xdg-go/stringprep",
		"go.yaml.in/yaml/v3",
		"golang.org/x/crypto",
		"golang.org/x/image",
		"golang.org/x/sys",
		"golang.org/x/text",
	}
	if len(mods) != len(wantModules) {
		t.Fatalf("linked module count = %d, want %d: %+v", len(mods), len(wantModules), mods)
	}
	for i, want := range wantModules {
		if mods[i].Path != want {
			t.Errorf("module[%d] = %q, want %q", i, mods[i].Path, want)
		}
		if len(mods[i].PkgDirs) == 0 {
			t.Errorf("module %q has no recorded linked package dirs", want)
		}
	}

	goroot, err := goRootDir(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	first, err := collect(repoRoot, goroot, mods)
	if err != nil {
		t.Fatal(err)
	}
	second, err := collect(repoRoot, goroot, mods)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("collect output is not deterministic across runs")
	}

	text := string(first)
	for _, needle := range []string{
		"Apache License",
		"Copyright 2026 Tomas Hajek",
		"Go standard library (LICENSE)",
		"Copyright 2009 The Go Authors.",
		"Module: github.com/pdfcpu/pdfcpu v0.16.2 (replaced by github.com/hajekt2/pdfcpu ",
		"— pkg/pdfcpu/pkcs7/LICENSE",
		"Copyright (c) 2015 Andrew Smith",
		"— internal/filter/lzw/LICENSE",
		"Module: github.com/hhrutter/tiff v1.0.7 — internal/lzw/LICENSE",
		"Module: github.com/tetratelabs/wazero ",
		"— NOTICE",
		"Copyright 2020-2023 wazero authors",
		"Module: go.yaml.in/yaml/v3 ",
		"Copyright 2011-2016 Canonical Ltd.",
		"docs/third-party-notices.md",
		"Copyright 2014 The PDFium Authors",
		"docs/adobe-core14-afm-license.md",
		"14 PostScript(R) AFM files",
		"docs/adobe-glyph-list-license.md",
		"Copyright 2002-2019 Adobe",
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("generated bundle is missing %q", needle)
		}
	}
	for _, path := range wantModules {
		if !strings.Contains(text, "Module: "+path+" ") {
			t.Errorf("generated bundle is missing module header for %q", path)
		}
	}
}

func TestFindModuleNoticesWalksLinkedPackagesOnly(t *testing.T) {
	modRoot := t.TempDir()
	linkedPkg := filepath.Join(modRoot, "pkg", "sub", "leaf")
	unlinkedPkg := filepath.Join(modRoot, "pkg", "unused")
	for _, dir := range []string{linkedPkg, unlinkedPkg} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(modRoot, "LICENSE"):              "root license\n",
		filepath.Join(modRoot, "NOTICE"):               "root notice\n",
		filepath.Join(modRoot, "pkg", "sub", "NOTICE"): "intermediate notice\n",
		filepath.Join(linkedPkg, "LICENSE"):            "nested leaf license\n",
		filepath.Join(unlinkedPkg, "LICENSE"):          "unlinked license must be ignored\n",
	}
	for p, content := range files {
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := findModuleNotices(modRoot, []string{linkedPkg, linkedPkg})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"LICENSE",
		"NOTICE",
		"pkg/sub/NOTICE",
		"pkg/sub/leaf/LICENSE",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("findModuleNotices = %v, want %v", got, want)
	}
}

func TestCollectFailsWhenLinkedModuleHasNoLicenseFile(t *testing.T) {
	goroot, err := goRootDir(repoRoot)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("empty module directory", func(t *testing.T) {
		emptyDir := t.TempDir()
		_, err := collect(repoRoot, goroot, []moduleInfo{{
			Path:    "example.com/nolicense",
			Version: "v1.0.0",
			Dir:     emptyDir,
		}})
		if err == nil || !strings.Contains(err.Error(), "no LICENSE* or COPYING* file") {
			t.Fatalf("got err = %v, want missing licence file error", err)
		}
	})

	t.Run("notice without licence", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "NOTICE"), []byte("attribution only\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := collect(repoRoot, goroot, []moduleInfo{{
			Path:    "example.com/noticeonly",
			Version: "v1.0.0",
			Dir:     dir,
		}})
		if err == nil || !strings.Contains(err.Error(), "no LICENSE* or COPYING* file") {
			t.Fatalf("got err = %v, want missing licence file error", err)
		}
	})

	t.Run("empty module dir path", func(t *testing.T) {
		_, err := collect(repoRoot, goroot, []moduleInfo{{
			Path:    "example.com/nodir",
			Version: "v1.0.0",
		}})
		if err == nil || !strings.Contains(err.Error(), "has no directory") {
			t.Fatalf("got err = %v, want missing directory error", err)
		}
	})
}

func TestRunWritesBundleToOutputPath(t *testing.T) {
	out := filepath.Join(t.TempDir(), "nested", "THIRD-PARTY-NOTICES.txt")
	if err := run(repoRoot, out, "", ""); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Fatal("generated notice bundle is empty")
	}
}
