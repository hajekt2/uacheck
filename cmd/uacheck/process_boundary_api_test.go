package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestProcessBoundaryAPIsAndAliases(t *testing.T) {
	for _, source := range []string{
		`package main; import e "os/exec"; func rogue() { e.Command("go") }`,
		`package main; import e "os/exec"; var launch = e.CommandContext`,
		`package main; import "os/exec"; func rogue() { exec.LookPath("go") }`,
		`package main; import s "syscall"; func rogue() { s.Exec("go", nil, nil) }`,
		`package main; import s "syscall"; func rogue() { s.ForkExec("go", nil, nil) }`,
		`package main; import "os"; func rogue() { os.StartProcess("go", nil, nil) }`,
		`package main; import "os/exec"; func rogue() { cmd := &exec.Cmd{Path: "/bin/sh"}; _ = cmd.Start() }`,
		`package main; import "os/exec"; func rogue() { cmd := new(exec.Cmd); _ = cmd.Output() }`,
		`package main; import "os/exec"; func rogue(c *exec.Cmd) { _ = c.CombinedOutput() }`,
		`package main; import e "os/exec"; func rogue() { cmd := e.Cmd{}; _ = cmd.Run() }`,
		`package main; import "os/exec"; type workerCmd = exec.Cmd; func rogue() { cmd := &workerCmd{Path: "/bin/sh"}; _ = cmd.Start() }`,
		`package main; import . "os/exec"; func rogue() { Command("go") }`,
		`package main; func rogue() { runWorker() }`,
		`package main; var factory = checkInvocation`,
		`package main; func rogue() { checkDirectory() }`,
		`package main; func rogue() { checkFile() }`,
		`package main; var route = checkFile`,
		`package main; import s "syscall"; func rogue() { s.CreateProcess(nil, nil, nil, nil, false, 0, nil, nil, nil, nil) }`,
		`package main; import "syscall"; var launch = syscall.CreateProcessAsUser`,
		`package main; import "syscall"; var dll = syscall.NewLazyDLL("other.dll")`,
		`package main; import "syscall"; func rogue() { syscall.LoadDLL("other.dll") }`,
		`package main; import "syscall"; func rogue() { syscall.MustLoadDLL("other.dll") }`,
		`package main; import "syscall"; func rogue(m syscall.Handle, name string) { syscall.GetProcAddress(m, name) }`,
		`package main; func rogue() { kernel32.NewProc("Create" + "ProcessW").Call() }`,
		`package main; func rogue(name string) { state.dll.FindProc(name) }`,
		`package main; func rogue(name string) { library().MustFindProc(name) }`,
		`package main; func rogue(ord uintptr) { state.dll.FindProcByOrdinal(ord) }`,
		`package main; func rogue(ord uintptr) { library().MustFindProcByOrdinal(ord) }`,
		`package main; import "syscall"; var launch = syscall.NewLazyDLL("kernel32.dll").NewProc("CreateProcessW")`,
		`package main; const launch = "ShellExecuteW"`,
		`package main; import w "golang.org/x/sys/windows"; func rogue() { w.CreateProcess(nil, nil, nil, nil, false, 0, nil, nil, nil, nil) }`,
		`package main; import "golang.org/x/sys/windows"; func rogue() { windows.ShellExecute(0, nil, nil, nil, nil, 0) }`,
		`package main; import "golang.org/x/sys/windows"; var dll = windows.NewLazySystemDLL("other.dll")`,
		`package main; import . "golang.org/x/sys/windows"; func rogue() { ShellExecute(0, nil, nil, nil, nil, 0) }`,
	} {
		if err := auditProcessSource(productCommandPackage, "rogue.go", []byte(source)); err == nil {
			t.Errorf("unreviewed process API or self-worker caller accepted: %s", source)
		}
	}
}

// The rules for DLLs hold in every package of ours. Another package may load one, but
// not name a procedure that starts a process.
func TestProcessBoundaryWindowsProcedures(t *testing.T) {
	const load = `package p; import "syscall"; var dll = syscall.NewLazyDLL("shell32.dll"); var proc = dll.NewProc("%s")`
	const ours, other = "ua1.dev/uacheck/internal/raster", "example.com/dependency"
	for _, tc := range []struct {
		pkg, procedure string
		accepted       bool
	}{
		{ours, "ShellExecuteW", false}, {ours, "GetVersion", false},
		{other, "ShellExecuteW", false}, {other, "ShellExecuteExW", false}, {other, "CreateProcessW", false}, {other, "WinExec", false},
		{other, "GetVersion", true},
	} {
		err := auditProcessSource(tc.pkg, "rogue_windows.go", fmt.Appendf(nil, load, tc.procedure))
		if (err == nil) != tc.accepted {
			t.Errorf("%s in %s: %v", tc.procedure, tc.pkg, err)
		}
	}
}

// A directory run hands the worker callback through one more caller. Replacing the
// callback there changes a digest, and a new caller is an unreviewed reference.
func TestProcessBoundaryDirectoryCallerChain(t *testing.T) {
	data, err := os.ReadFile("directory.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, original, mutant, failure string }{
		{"callback", "checkFile(context.WithValue(run, jobsKey{}, j.jobs), j.path, opts, invocation)",
			"checkFile(context.WithValue(run, jobsKey{}, j.jobs), j.path, opts, func(string) (string, []string, error) { return \"/bin/true\", nil, nil })",
			"reviewed self-worker function changed"},
		{"new caller", "// directoryOutput writes",
			"func rogue(path string) checkedFile {\n\treturn checkFile(context.Background(), path, checkOptions{}, nil)\n}\n\n// directoryOutput writes",
			"unreviewed process reference"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Count(string(data), tc.original) != 1 {
				t.Fatal("mutant target changed; review the fixture")
			}
			mutant := strings.Replace(string(data), tc.original, tc.mutant, 1)
			err := auditProcessSource(productCommandPackage, "directory.go", []byte(mutant))
			if err == nil || !strings.Contains(err.Error(), tc.failure) {
				t.Fatalf("directory route mutation accepted: %v", err)
			}
		})
	}
}

// Pins constrain arguments and the self-executable provenance, not only the
// containing function's name. Existing callback/child configuration cannot be
// repurposed into an environment-selected launcher without another review.
func TestProcessBoundaryPinsSelfWorkerRoute(t *testing.T) {
	for _, tc := range []struct{ file, original, mutant string }{
		{"worker.go", "exec.CommandContext(ctx, program, workerArgs...)", "exec.CommandContext(ctx, workerArgs[0], workerArgs[1:]...)"},
		{"answer.go", "program, err := os.Executable()", `program, err := os.Getenv("UACHECK_TEST_HELPER_PATH"), error(nil)`},
		{"structure.go", "args[0] = contentStructureWorkerArg", `args[0] = os.Getenv("UACHECK_TEST_HELPER_PATH")`},
		{"structure.go", "program, err := os.Executable()", `program, err := os.Getenv("UACHECK_TEST_HELPER_PATH"), error(nil)`},
		{"worker_linux.go", "cmd.SysProcAttr =", "cmd.Path = os.Getenv(\"UACHECK_TEST_HELPER_PATH\")\ncmd.SysProcAttr ="},
		{"worker_unix.go", "cmd.SysProcAttr =", "cmd.Path = os.Getenv(\"UACHECK_TEST_HELPER_PATH\")\ncmd.SysProcAttr ="},
		{"worker_windows.go", "cmd.SysProcAttr =", "cmd.Path = os.Getenv(\"UACHECK_TEST_HELPER_PATH\")\ncmd.SysProcAttr ="},
		{"worker_windows.go", `"CreateJobObjectW"`, `"CreateProcessW"`},
		{"worker_windows.go", "createJobObject.Call(0, 0)", "assignProcessToJobObject.Call(0, 0)"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(data), tc.original) != 1 {
				t.Fatal("self-worker mutation target changed; review the fixture")
			}
			mutant := strings.Replace(string(data), tc.original, tc.mutant, 1)
			err = auditProcessSource(productCommandPackage, tc.file, []byte(mutant))
			if err == nil || !strings.Contains(err.Error(), "reviewed self-worker function changed") {
				t.Fatalf("repurposed allowlisted function accepted: %v", err)
			}
		})
	}
}
