package main

import "strings"

// The only place that starts a process is worker.go:runWorker. Its executable
// comes from the two os.Executable factories, through the callers listed below.
// The callers are pinned too: allowing a function by name alone would permit a
// change of its executable argument, callback or Cmd.Path without another launch
// call. A digest covers the formatted source of the function without comments. When
// one changes, check that the worker still is this program with a fixed first
// argument, the file as the second and the same limits, and then update it. Inspect
// adds a third argument, the request as JSON, which only its own worker reads.
const productCommandPackage = "ua1.dev/uacheck/cmd/uacheck"

var productProcessFunctions = map[string]string{
	"check.go:runCheck":                      "043fbedd38122eb501812c3e39fc2ddef8f5bf2fa98e78fb742c618e8c86c1ec",
	"check.go:checkFile":                     "8b508969cc35673063648a82bacbd4eaa3b8c1f26d3bef7c0c35fe30fedea0e6",
	"diff.go:runDiff":                        "308fb9ed5c6479568f0c32863995f459e7f6f2b89569016d39360931e015acc6",
	"show.go:runShow":                        "69df8b9ad92159fae3d363462d47500a0cc5941f51fff89bcd41546b9e690d3f",
	"directory.go:checkDirectory":            "e38ff9d90c068eb5992be8f86a460ec56a6490c1a3777abb81fccbeb4900854c",
	"answer.go:checkInvocation":              "21efb05248f19528e54e5f3b26b4353aeec1519b336abcd49e3266e22679c31f",
	"inspect.go:runInspect":                  "59a9f501856e7a0e0a7ba1cb106b37346747f6254dfe4eebe7b92dda82e986ed",
	"inspect.go:inspectInvocation":           "e752043bbf7fea5c53ff99733f2d86702533476b2b56d13b1841be9a7ff0fef6",
	"main.go:run":                            "fb25220c5fd4310c546963b993f1660dd3b17b27409e32564bcebce40a463d33",
	"structure.go:structureInvocation":       "ec0e1d3d8dda7fa41f61359f2491c1a75dae5b77837d4b3173c23b5db50b8708",
	"structure.go:runStructure":              "9be5032ffba3721d4599491c6563f71e6fdffd0ece7e80ae57d62d55dc747887",
	"worker.go:runWorker":                    "23dc541b49114006ec9188f8b7a7438ccc497a54e5849a07e27edb9c6487b607",
	"worker.go:runFileWorker":                "8ce7a3f9febde320bc1d517a32273ac7098d34297626f1dce0f941c3b43ff3c0",
	"worker_linux.go:configureWorkerGroup":   "f8b922451ed573500e711722a3c112d77f95d6c57ca3365f00038b2eb874be6a",
	"worker_unix.go:configureWorkerGroup":    "e9436ae90270009d47ccb0617d6bc179c6c53f7d76b13252f4bfac71572d40a9",
	"worker_windows.go:configureWorkerGroup": "3bdcf354fc1b542795915128f54ce6092d2e93811eb301025dd4e52d6d6016bb",
	"worker_windows.go:holdWorkerJob":        "4ada3baa0c33054bd97583bf2a56168fbd443b997bb859113a2c964ef25df9b7",
	// The only DLL procedures that the program looks up: those of the job object.
	"worker_windows.go:var kernel32": "fe3711d50260225f94456e4b3722a46cc63b261da61f14873bffb1ff714b548d",
}

// The pinned Go 1.27.2 standard library forwards the reviewed self-worker call
// through these generic implementations. These are not additional product
// launch sites. Scanning includes stdlib and third-party dependencies; no blanket
// directory exemption permits a dependency to introduce a new launcher.
// Toolchain or worker-chain changes need explicit review before updating pins.
// golang.org/x/sys/unix entered the product graph when the contrast check began to
// use internal/raster for the page bitmap. Its Exec wrapper forwards to
// syscall.Exec and is pinned as a third-party reference, not a product launch
// site.
// On Windows the init function of os calls Executable for a process without a
// command line. It launches nothing. StartProcess in syscall is what os starts the
// worker with there. The two tables of procedures belong to generated wrappers, and
// a call of a wrapper that starts a process is a reference of its own.
var standardProcessFunctions = map[string]string{
	"os:exec_posix.go:startProcess":                                "2554155cd906b5541cbe68454c755b42535e67a61ba64bf5d46a1283a451b1a1",
	"os:exec_windows.go:init":                                      "28549925403527032ea63bb1b7b3bf81f8c15bd7bec33252b26420ecc941ff1c",
	"os/exec:exec.go:Command":                                      "598de5c92f5ee7718aca9e18ad6a033d4191b930ad3b58d9474daf43ae78986f",
	"os/exec:exec.go:CommandContext":                               "4bf122774242b05973c0e061252a63c1dc0653b9ccb96e3cc65bb51042e816a6",
	"os/exec:exec.go:*Cmd.Start":                                   "33cb875851de9ba310e65f5b27aeefa115dcd31e1d4eeb774322e7d95f568711",
	"syscall:exec_windows.go:StartProcess":                         "c4f8277d8336549f2973dfc47c6627947ab2ec407391972bafe7ca33be6721aa",
	"syscall:zsyscall_windows.go:var modadvapi32":                  "e9838ee95cfe06199950aa549fcf3b91bf58d20098dfbd813385e90a2032c901",
	"golang.org/x/sys/windows:zsyscall_windows.go:var modCfgMgr32": "b0bf7d23d14ea02940f58639de7671b24cb8b41337f612a80f355efe2f1ab0fc",
	"golang.org/x/sys/unix:syscall_unix.go:Exec":                   "9d2226373c776976e4681835aced5b8bd35180e3e8d7d490285fa43569b94c9c",
}

func processFunctionPin(pkg, file, function string) string {
	key := file + ":" + function
	if pkg == productCommandPackage {
		return productProcessFunctions[key]
	}
	return standardProcessFunctions[pkg+":"+key]
}

// windowsProcedure stands for the package of a reference to a Windows procedure
// that is looked up by its name.
const windowsProcedure = "windows procedure"

// windowsLauncher reports whether text is the name of a Windows procedure that
// starts a process. No package may spell one outside of a pin.
func windowsLauncher(text string) bool {
	for _, prefix := range []string{
		"CreateProcess", "ShellExecute", "WinExec", "RtlCreateUserProcess",
		"NtCreateProcess", "NtCreateUserProcess", "ZwCreateProcess", "ZwCreateUserProcess",
	} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func productPackage(pkg string) bool {
	return strings.HasPrefix(pkg, "ua1.dev/uacheck/")
}

func dllProcedureLookup(name string) bool {
	switch name {
	case "NewProc", "FindProc", "MustFindProc", "FindProcByOrdinal", "MustFindProcByOrdinal":
		return true
	}
	return false
}

// dllReference reports whether a name loads a DLL. A procedure of a DLL can start a
// process, and its name need not be in the source. This holds for our own packages
// only: the standard library and others load DLLs for much else, so for those
// windowsLauncher has to do.
func dllReference(pkg, name string) bool {
	if pkg != "syscall" && pkg != "golang.org/x/sys/windows" {
		return false
	}
	switch name {
	case "NewLazyDLL", "NewLazySystemDLL", "LoadDLL", "MustLoadDLL", "LoadLibrary", "LoadLibraryEx",
		"GetProcAddress", "GetProcAddressByOrdinal":
		return true
	}
	return false
}

func processReference(pkg, name string) bool {
	switch pkg {
	case windowsProcedure:
		return true
	case "os/exec":
		// "Cmd{}" is a hand-built exec.Cmd composite literal and "Cmd.<method>" is
		// a launch method on a receiver known to hold a *exec.Cmd. Neither name can
		// collide with a bare Go identifier, so a plain exec.Cmd type reference and
		// the os/exec package's own method bodies stay outside the list.
		return name == "Command" || name == "CommandContext" || name == "LookPath" ||
			name == "Cmd{}" || name == "Cmd.Start" || name == "Cmd.Run" ||
			name == "Cmd.Output" || name == "Cmd.CombinedOutput"
	case "syscall":
		return name == "Exec" || name == "ForkExec" || name == "StartProcess" ||
			name == "CreateProcess" || name == "CreateProcessAsUser"
	case "golang.org/x/sys/windows":
		return name == "CreateProcess" || name == "CreateProcessAsUser" || name == "ShellExecute"
	case "os":
		return name == "StartProcess" || name == "Executable"
	case productCommandPackage:
		switch name {
		case "runFileWorker", "runWorker", "runCheck", "runDiff", "runShow", "runStructure", "runInspect",
			"checkInvocation", "structureInvocation", "inspectInvocation", "configureWorkerGroup",
			"checkDirectory", "checkFile":
			return true
		}
	}
	return false
}
