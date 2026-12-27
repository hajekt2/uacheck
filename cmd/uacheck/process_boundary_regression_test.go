package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Build each complete launcher, then run the same transitive graph/AST audit as
// the real product guard. No fixture executes a helper or requires a runtime.
func TestProcessBoundaryBuildableLaunchers(t *testing.T) {
	for _, tc := range []struct{ name, expression, extraImport string }{
		{"literal validator", `"./scripts/corpus/validator"`, ""},
		{"literal provision", `"./scripts/corpus/provision"`, ""},
		{"filepath Join", `"./" + filepath.Join("scripts", "corpus", "validator")`, `"path/filepath"`},
		{"environment path", `os.Getenv("UACHECK_TEST_HELPER_PATH")`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := fmt.Sprintf(`package main
import ("io"; "os"; "os/exec"; %s)
const ExitInternal = 4
const ExitOK = 0
func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
func run(args []string, stdout, stderr io.Writer) int {
    if len(args) == 0 { return ExitOK }
    switch args[0] {
    case "__corpus-helper":
        cmd := exec.Command("go", append([]string{"run", %s}, args[1:]...)...)
        cmd.Stdout, cmd.Stderr = stdout, stderr
        if cmd.Run() != nil { return ExitInternal }
        return ExitOK
    default: return ExitOK
    }
}`, tc.extraImport, tc.expression)
			writeBoundaryFixture(t, dir, source)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(dir, "launcher"), ".")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("launcher must compile before audit: %v %s", err, out)
			}
			err := auditProductGraph(ctx, dir)
			if err == nil || !strings.Contains(err.Error(), "unreviewed process reference") || !strings.Contains(err.Error(), "os/exec.Command") {
				t.Fatalf("launcher escaped the process allowlist: %v", err)
			}
		})
	}
}

func TestProcessBoundaryNativeFixture(t *testing.T) {
	dir := t.TempDir()
	writeBoundaryFixture(t, dir, "package main\nfunc main() {}\n")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := auditProductGraph(ctx, dir); err != nil {
		t.Fatalf("non-launching fixture rejected: %v", err)
	}
}

func writeBoundaryFixture(t *testing.T, dir, source string) {
	t.Helper()
	for name, data := range map[string]string{
		"go.mod":  "module boundary.fixture\ngo 1.27.0\n",
		"main.go": source,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
