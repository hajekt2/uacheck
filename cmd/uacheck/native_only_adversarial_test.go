package main

// Adversarial fixtures for two guards: uacheck stays native-only, and
// scripts/check-wall.sh rejects binary artifacts. Every input below is a harmless
// synthetic string or file that these tests write themselves. Fixtures live only in
// t.TempDir(), which Go removes when the test ends, so the repository tree and
// check-wall.sh never see them.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
)

const adversarialFixtureModule = "adversarial.fixture"

// adversarialLauncherFixtures are complete, compilable programs that reach a
// test-only helper launch through a nested wrapper or an alias instead of the
// direct literal spelling the existing boundary fixtures already cover. The
// process allow-list must reject the launch itself, whatever spelling carries
// the executable path, and the marker scan must reject the literal spellings.
var adversarialLauncherFixtures = []struct {
	name    string
	extra   string // extra import specs, one per line, already indented
	body    string // launcher body that reaches the helper through a wrapper or alias
	files   map[string]string
	wantErr string
}{
	{
		name:  "wrapper function returns the helper path",
		extra: "\t\"os/exec\"\n",
		body: `
func helperPath() string { return "./scripts/" + "corpus/" + "validator" }

func launch(stdout io.Writer) int {
	cmd := exec.Command("go", "run", helperPath())
	cmd.Stdout = stdout
	if cmd.Run() != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os/exec.Command",
	},
	{
		name:  "function value aliases exec.Command",
		extra: "\t\"os/exec\"\n",
		body: `
var startCommand = exec.Command

func launch(stdout io.Writer) int {
	cmd := startCommand("go", "run", "./scripts/corpus/validator")
	cmd.Stdout = stdout
	if cmd.Run() != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:<package initializer> -> os/exec.Command",
	},
	{
		name:  "import alias renames os/exec",
		extra: "\tex \"os/exec\"\n",
		body: `
func launch(stdout io.Writer) int {
	cmd := ex.Command("go", "run", "./scripts/corpus/validator")
	cmd.Stdout = stdout
	if cmd.Run() != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os/exec.Command",
	},
	{
		name:  "dot import hides the process package",
		extra: "\t. \"os/exec\"\n",
		body: `
func launch(stdout io.Writer) int {
	cmd := Command("go", "run", "./scripts/corpus/validator")
	cmd.Stdout = stdout
	if cmd.Run() != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "unreviewed process dot import: adversarial.fixture/main.go: os/exec",
	},
	{
		name:  "syscall.Exec replaces the process",
		extra: "\t\"syscall\"\n",
		body: `
func launch(stdout io.Writer) int {
	err := syscall.Exec("/bin/sh", []string{"sh", "-c", "go run ./scripts/corpus/validator"}, os.Environ())
	_ = stdout
	if err != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> syscall.Exec",
	},
	{
		name: "os.StartProcess bypasses os/exec",
		body: `
func launch(stdout io.Writer) int {
	proc, err := os.StartProcess("/bin/sh", []string{"sh", "-c", "go run ./scripts/corpus/validator"},
		&os.ProcAttr{Files: []*os.File{nil, os.Stdout, os.Stderr}})
	_ = stdout
	if err != nil {
		return ExitInternal
	}
	state, err := proc.Wait()
	if err != nil || !state.Success() {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os.StartProcess",
	},
	{
		name:  "exec.LookPath resolves a validator by name",
		extra: "\t\"os/exec\"\n",
		body: `
func launch(stdout io.Writer) int {
	path, err := exec.LookPath("verapdf")
	if err != nil {
		return ExitInternal
	}
	_, _ = io.WriteString(stdout, path)
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os/exec.LookPath",
	},
	{
		name:  "type alias hides the Cmd builder",
		extra: "\t\"os/exec\"\n",
		body: `
type workerCmd = exec.Cmd

func build(stdout io.Writer) *workerCmd {
	cmd := exec.Command("/bin/sh", "-c", "go run ./scripts/corpus/validator")
	cmd.Stdout = stdout
	return cmd
}

func launch(stdout io.Writer) int {
	if err := build(stdout).Run(); err != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:build -> os/exec.Command",
	},
	{
		name:  "method value defers the launch",
		extra: "\t\"os/exec\"\n",
		body: `
func launch(stdout io.Writer) int {
	cmd := exec.Command("/bin/sh", "-c", "go run ./scripts/corpus/validator")
	cmd.Stdout = stdout
	run := cmd.Run
	if run() != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os/exec.Command",
	},
	{
		name:  "generic wrapper carries the launch callback",
		extra: "\t\"os/exec\"\n",
		body: `
func wrap[T any](cmd *exec.Cmd, call func(*exec.Cmd) T) T { return call(cmd) }

func launch(stdout io.Writer) int {
	cmd := exec.Command("/bin/sh", "-c", "go run ./scripts/corpus/validator")
	cmd.Stdout = stdout
	if wrap(cmd, func(c *exec.Cmd) error { return c.Run() }) != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os/exec.Command",
	},
	{
		name:  "closure returned through two layers",
		extra: "\t\"os/exec\"\n",
		body: `
func outer(stdout io.Writer) func() error {
	return func() error {
		cmd := exec.Command("/bin/sh", "-c", "go run ./scripts/corpus/validator")
		cmd.Stdout = stdout
		return cmd.Run()
	}
}

func launch(stdout io.Writer) int {
	if outer(stdout)() != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:outer -> os/exec.Command",
	},
	{
		name:  "package initializer launches before main",
		extra: "\t\"os/exec\"\n",
		body: `
func launch(stdout io.Writer) int {
	_, _ = io.WriteString(stdout, "native")
	return ExitOK
}

func init() {
	cmd := exec.Command("/bin/sh", "-c", "go run ./scripts/corpus/validator")
	_ = cmd.Start()
}`,
		wantErr: "adversarial.fixture/main.go:init -> os/exec.Command",
	},
	{
		name:  "nested package holds the launcher",
		extra: "\t\"adversarial.fixture/inner\"\n",
		files: map[string]string{"inner/run.go": `package inner

import (
	"io"
	"os/exec"
)

func Launch(stdout io.Writer) int {
	cmd := exec.Command("go", "run", "./scripts/corpus/"+"validator")
	cmd.Stdout = stdout
	if cmd.Run() != nil {
		return 4
	}
	return 0
}
`},
		body: `
func launch(stdout io.Writer) int { return inner.Launch(stdout) }`,
		wantErr: "adversarial.fixture/inner/run.go:Launch -> os/exec.Command",
	},
	{
		name:  "helper path composed from the environment",
		extra: "\t\"os/exec\"\n\t\"path/filepath\"\n",
		body: `
func helperPath() string {
	return filepath.Join(os.Getenv("A"), os.Getenv("B"), os.Getenv("C"))
}

func launch(stdout io.Writer) int {
	cmd := exec.Command("go", "run", helperPath())
	cmd.Stdout = stdout
	if cmd.Run() != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os/exec.Command",
	},
	{
		// The marker scan also sees this literal helper path, but the process audit
		// rejects the hand-built Cmd first. TestNativeOnlyAdversarialMarkerLayers
		// and TestBoundaryGuardReferenceSpellings keep pinning the marker layer.
		name:  "hand-built Cmd with a literal helper path",
		extra: "\t\"os/exec\"\n",
		body: `
func launch(stdout io.Writer) int {
	cmd := &exec.Cmd{
		Path:   "/bin/sh",
		Args:   []string{"sh", "-c", "go run ./scripts/corpus/validator"},
		Stdout: stdout,
	}
	if err := cmd.Start(); err != nil {
		return ExitInternal
	}
	if err := cmd.Wait(); err != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os/exec.Cmd{}",
	},
	{
		// No marker layer sees the helper path and no
		// exec.Command call exists, so only the process allow-list can reject it.
		name:  "hand-built Cmd with a runtime-composed name",
		extra: "\t\"os/exec\"\n",
		body: `
func launch(stdout io.Writer) int {
	cmd := &exec.Cmd{
		Path:   "/bin/sh",
		Args:   []string{"sh", "-c", os.Getenv("A") + os.Getenv("B")},
		Stdout: stdout,
	}
	if err := cmd.Start(); err != nil {
		return ExitInternal
	}
	if err := cmd.Wait(); err != nil {
		return ExitInternal
	}
	return ExitOK
}`,
		wantErr: "adversarial.fixture/main.go:launch -> os/exec.Cmd",
	},
}

// TestNativeOnlyAdversarialLauncherFixtures builds each launcher fixture, then
// runs the same transitive graph and AST audit the real product guard runs. A
// fixture that compiles and escapes the audit is a new bypass: the test fails
// and the guard needs review. No fixture ever runs a helper, and no fixture
// needs a validator runtime.
func TestNativeOnlyAdversarialLauncherFixtures(t *testing.T) {
	for _, tc := range adversarialLauncherFixtures {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := fmt.Sprintf(`package main

import (
	"io"
	"os"
%s)

const (
	ExitOK       = 0
	ExitInternal = 4
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "__corpus-helper" {
		os.Exit(launch(os.Stdout))
	}
}
%s
`, tc.extra, tc.body)
			files := map[string]string{
				"go.mod":  "module " + adversarialFixtureModule + "\n\ngo 1.27.0\n",
				"main.go": source,
			}
			for name, extra := range tc.files {
				files[name] = extra
			}
			for name, data := range files {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			// A fixture that does not compile proves nothing, so build it first.
			build := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(dir, "launcher"), ".")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("launcher fixture must compile before audit: %v %s", err, out)
			}
			err := auditProductGraph(ctx, dir)
			if err == nil {
				t.Fatalf("launcher escaped the product boundary audit")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("launcher rejected for the wrong reason: want %q, got %v", tc.wantErr, err)
			}
		})
	}
}

// TestNativeOnlyAdversarialMarkerLayers records which layer catches which
// spelling, so no future change can quietly narrow the only layer that catches a
// given one. A literal helper path is caught in the source and survives into the
// binary. The same path split across source constants is missed by the source
// scan, but the compiler folds the constant, so the binary scan still catches
// it. A path composed only at runtime is missed by both scans, which is why the
// process allow-list audit has to stay next to them.
func TestNativeOnlyAdversarialMarkerLayers(t *testing.T) {
	fixtures := []struct {
		name       string
		helperExpr string
		wantSource string
		wantBinary string
	}{
		{
			name:       "literal helper path",
			helperExpr: `"./scripts/corpus/validator"`,
			wantSource: "scripts/corpus", wantBinary: "scripts/corpus",
		},
		{
			name:       "helper path split across source constants",
			helperExpr: `"./scripts/" + "corpus/" + "validator"`,
			wantSource: "", wantBinary: "scripts/corpus",
		},
	}
	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := fmt.Sprintf(`package main

import (
	"io"
	"os"
	"os/exec"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "__corpus-helper" {
		os.Exit(launch(os.Stdout))
	}
}

func launch(stdout io.Writer) int {
	cmd := exec.Command("go", "run", %s)
	cmd.Stdout = stdout
	if cmd.Run() != nil {
		return 4
	}
	return 0
}
`, tc.helperExpr)
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module layers.fixture\n\ngo 1.27.0\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := forbiddenProductReference([]byte(source)); got != tc.wantSource {
				t.Fatalf("source marker = %q, want %q", got, tc.wantSource)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			binary := filepath.Join(dir, "launcher")
			build := exec.CommandContext(ctx, "go", "build", "-o", binary, ".")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("layer fixture must compile: %v %s", err, out)
			}
			data, err := os.ReadFile(binary)
			if err != nil {
				t.Fatal(err)
			}
			if got := forbiddenProductReference(data); got != tc.wantBinary {
				t.Fatalf("binary marker = %q, want %q", got, tc.wantBinary)
			}
			if err := auditProductGraph(ctx, dir); err == nil {
				t.Fatal("launcher escaped the process allow-list audit")
			}
		})
	}
}

// syntheticValidators are harmless shell stubs this test writes itself. Each one
// records its own name the moment it runs. They are planted where a name-based
// launch would find them, so any recorded name is direct proof that a product
// route reached a validator.
var syntheticValidators = []string{
	"verapdf", "verapdf-validator", "corpus-validator", "corpus-provision",
	"validator", "java",
}

// TestNativeOnlyAdversarialCLINeverLaunches drives every nested or aliased CLI
// route that could once select a validator, with validator stubs on PATH, in the
// working directory and behind JAVA_HOME, and with validator-shaped environment
// variables set. Every route must keep the native contract and launch nothing.
func TestNativeOnlyAdversarialCLINeverLaunches(t *testing.T) {
	if !safeInputSupported || runtime.GOOS == "windows" {
		t.Skip("the synthetic stubs are POSIX shell scripts")
	}
	binary := buildValidationCLI(t)
	root := t.TempDir()
	stubDir := filepath.Join(root, "stub-bin")
	marks := filepath.Join(root, "launched")
	helperDir := filepath.Join(root, "scripts", "corpus")
	for _, dir := range []string{stubDir, marks, helperDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range syntheticValidators {
		stub := filepath.Join(stubDir, name)
		script := fmt.Sprintf("#!/bin/sh\n: > '%s'\nexit 0\n", filepath.Join(marks, name))
		if err := os.WriteFile(stub, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		// The same stub under the working directory, for a route that would
		// resolve a helper relative to the current directory.
		if err := os.WriteFile(filepath.Join(root, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A helper-shaped path used as a PDF input, and as a batch input.
	helperScript := filepath.Join(helperDir, "validator")
	if err := os.WriteFile(helperScript, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	pdf := filepath.Join(root, "native.pdf")
	if err := os.WriteFile(pdf, pdftest.Catalog(pdftest.CatalogXMP), 0o600); err != nil {
		t.Fatal(err)
	}
	batchDir := filepath.Join(root, "batch")
	if err := os.MkdirAll(batchDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// An executable shell script named like a validator but with the .pdf
	// suffix: the batch route must parse it as a PDF, never run it.
	if err := os.WriteFile(filepath.Join(batchDir, "verapdf.pdf"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	env := append(os.Environ(),
		"PATH="+stubDir+string(os.PathListSeparator)+os.Getenv("PATH")+string(os.PathListSeparator)+".",
		"JAVA_HOME="+stubDir,
		"VERAPDF_HOME="+stubDir,
		"UACHECK_ENGINE=verapdf",
		"UACHECK_VERAPDF_RUNTIME="+filepath.Join(root, "runtime.json"),
		"UACHECK_WORKER="+filepath.Join(stubDir, "validator"),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cases := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"engine flag", []string{"check", "--engine", "verapdf", pdf}, ExitUsage},
		{"engine flag joined", []string{"check", "--engine=verapdf", pdf}, ExitUsage},
		{"engine single dash", []string{"check", "-engine", "verapdf", pdf}, ExitUsage},
		{"engine both", []string{"check", "--engine", "both", pdf}, ExitUsage},
		{"runtime flag", []string{"check", "--verapdf-runtime", filepath.Join(root, "runtime.json"), pdf}, ExitUsage},
		{"nested engine and runtime flags", []string{"check", "--fail-on", "quality", "--engine", "verapdf", "--verapdf-runtime", "runtime.json", pdf}, ExitUsage},
		{"engine flag on structure", []string{"structure", "--engine", "verapdf", pdf}, ExitUsage},
		{"removed validation worker", []string{"__validation-worker", "both", "runtime.json", "workspace", pdf}, ExitUsage},
		{"removed exec entry point", []string{"__verapdf-exec", "runtime.json", pdf}, ExitUsage},
		{"helper command alias", []string{"__corpus-helper", "run", "./scripts/corpus/validator"}, ExitUsage},
		{"helper path as check input", []string{"check", helperScript}, ExitUnreadable},
		{"helper path as check worker input", []string{"__check-worker", helperScript}, ExitOK},
		{"helper path as structure worker input", []string{"__structure-worker", helperScript}, ExitUnreadable},
		{"helper named pdf in batch", []string{"check", batchDir}, ExitUnreadable},
		{"native control", []string{"check", pdf}, ExitOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			cmd := exec.CommandContext(ctx, binary, tc.args...)
			cmd.Dir = root
			cmd.Env = env
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			if code := exitCode(err); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d: %v stderr=%s", code, tc.wantExit, err, stderr.String())
			}
			if launched := launchedValidators(marks); len(launched) != 0 {
				t.Fatalf("route launched a planted validator %v: stdout=%s stderr=%s", launched, stdout.String(), stderr.String())
			}
			if tc.name == "native control" && !bytes.Contains(stdout.Bytes(), []byte("NO FAILURES FOUND")) {
				t.Fatalf("native control lost its report: %s", stdout.String())
			}
			if tc.name == "helper path as check worker input" && !bytes.Contains(stdout.Bytes(), []byte(`"cause":"not-a-pdf"`)) {
				t.Fatalf("worker did not refuse the helper-shaped input: %s", stdout.String())
			}
			if tc.name == "helper named pdf in batch" && !bytes.Contains(stdout.Bytes(), []byte("NOT CHECKED")) {
				t.Fatalf("batch did not refuse the helper-shaped input: %s", stdout.String())
			}
		})
	}

	// An argv[0] alias must not select an engine: the same binary reached
	// through a validator-shaped name still publishes the native report.
	alias := filepath.Join(root, "verapdf-bin")
	if err := os.Symlink(binary, alias); err != nil {
		t.Fatal(err)
	}
	var direct, aliased bytes.Buffer
	for _, tc := range []struct {
		program string
		out     *bytes.Buffer
	}{{binary, &direct}, {alias, &aliased}} {
		cmd := exec.CommandContext(ctx, tc.program, "check", pdf)
		cmd.Dir = root
		cmd.Env = env
		cmd.Stdout, cmd.Stderr = tc.out, new(bytes.Buffer)
		if err := cmd.Run(); err != nil {
			t.Fatalf("aliased argv[0] native check failed: %v %s", err, tc.out.String())
		}
	}
	if !bytes.Equal(direct.Bytes(), aliased.Bytes()) {
		t.Fatalf("argv[0] alias changed the report: %s vs %s", direct.String(), aliased.String())
	}
	if launched := launchedValidators(marks); len(launched) != 0 {
		t.Fatalf("argv[0] alias launched a planted validator %v", launched)
	}
}

func exitCode(err error) int {
	var exit *exec.ExitError
	if err == nil {
		return ExitOK
	}
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

func launchedValidators(marks string) []string {
	entries, err := os.ReadDir(marks)
	if err != nil {
		return []string{"cannot read the launch marker directory: " + err.Error()}
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// TestWallSyntheticGuardFixtures runs the synthetic wall fixtures. The Makefile
// invokes the sibling check-wall_test.sh by name, so this test is what keeps
// scripts/check-wall_synthetic_test.sh inside go test and prevents it from
// rotting unnoticed.
func TestWallSyntheticGuardFixtures(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is required for the shell guard fixtures")
	}
	script := filepath.Join("..", "..", "scripts", "check-wall_synthetic_test.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("missing synthetic wall fixture: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bash, script).CombinedOutput()
	if err != nil {
		t.Fatalf("synthetic wall fixtures failed: %v\n%s", err, out)
	}
	if !bytes.Contains(out, []byte("synthetic wall tests: passed")) {
		t.Fatalf("synthetic wall fixtures reported nothing: %s", out)
	}
}
