package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
)

// A file that needs a password exits with 3 on the built CLI. check says so in its
// report and structure on stderr. Neither adds a permission warning or an
// accessibility claim.
func TestRequiredPasswordRefusalCLI(t *testing.T) {
	if !safeInputSupported {
		t.Skip("platform fails closed")
	}
	binary := buildValidationCLI(t)
	encrypted, err := pdftest.EncryptWithRC4Passwords(t.Context(), pdftest.Form(false),
		"required-user-password", "synthetic-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "password.pdf")
	if err := os.WriteFile(path, encrypted, 0600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"check", "structure"} {
		t.Run(command, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, command, path)
			var out, log bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &log
			err := cmd.Run()
			var exit *exec.ExitError
			if err == nil || !errors.As(err, &exit) || exit.ExitCode() != ExitUnreadable {
				t.Fatalf("required-password exit changed: err=%v stderr=%q", err, log.String())
			}
			says, silent := &log, &out
			if command == "check" {
				says, silent = &out, &log
			}
			if silent.Len() != 0 || !strings.Contains(says.String(), "password") {
				t.Fatalf("refusal is not explained in the right place: out=%q log=%q", out.String(), log.String())
			}
			if diagnostic := strings.ToLower(says.String()); strings.Contains(diagnostic, "accessib") ||
				strings.Contains(diagnostic, "permission") {
				t.Fatalf("refusal invented a permission or accessibility verdict: %q", says.String())
			}
		})
	}
}
