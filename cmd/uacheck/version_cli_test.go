package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
)

// injectedVersion cannot appear in the source tree, so a report that matches it
// can only come from the linker injection under test.
const injectedVersion = "9.9.9-ldflags-probe"

// buildVersionedCLI compiles the unchanged product the way the Makefile build
// target does, stamping the release identity with -ldflags. The compile cache is
// already warm, so only the link step is new work.
func buildVersionedCLI(t *testing.T, version string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	name := "uacheck"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(t.TempDir(), name)
	cmd := exec.CommandContext(ctx, "go", "build", "-ldflags", "-X main.toolVersion="+version, "-o", path, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build stamped CLI: %v %s", err, out)
	}
	return path
}

// TestToolVersionReleaseIdentity proves the two properties a first tag needs: an
// ordinary build keeps the development value, and
// -ldflags "-X main.toolVersion=<v>" reaches every surface that publishes the
// release identity, the `version` command and the report.
// The unstamped half reuses the package's shared CLI build so this test adds one
// link step, not two, to a package whose batch tests watch wall-clock deadlines.
func TestToolVersionReleaseIdentity(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	pdf := filepath.Join(t.TempDir(), "case.pdf")
	if err := os.WriteFile(pdf, pdftest.SelectedTitleWith("invoice.pdf"), 0600); err != nil {
		t.Fatal(err)
	}
	reported := func(binary string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, binary, "check", "-format", "json", pdf).Output()
		if !completedCheck(err) {
			t.Fatalf("check: %v %s", err, out)
		}
		return decodeReport(t, string(out)).Tool.Version
	}

	// An unstamped build must not claim a release: this is what a plain
	// `go build` or `make build` without a tag produces, from the shared CLI the
	// other process-boundary tests already build.
	t.Run("default", func(t *testing.T) {
		binary := buildValidationCLI(t)
		if out, err := exec.CommandContext(ctx, binary, "version").Output(); err != nil || string(out) != "uacheck 0.0.0-dev\n" {
			t.Fatalf("default version output %q: %v", out, err)
		}
		if version := reported(binary); version != "0.0.0-dev" {
			t.Fatalf("version in the report: %q", version)
		}
	})
	t.Run("injected", func(t *testing.T) {
		binary := buildVersionedCLI(t, injectedVersion)
		if out, err := exec.CommandContext(ctx, binary, "version").Output(); err != nil || string(out) != "uacheck "+injectedVersion+"\n" {
			t.Fatalf("injected version output %q: %v", out, err)
		}
		if version := reported(binary); version != injectedVersion {
			t.Fatalf("version in the report: %q", version)
		}
	})
}
