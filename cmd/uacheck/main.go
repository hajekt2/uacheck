package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"ua1.dev/uacheck/spec"
)

// Exit codes form the public contract of the command line. For a directory the
// most serious code of all files wins, see bySeriousness.
const (
	ExitOK         = 0 // No failure found. This is not a proof of conformance.
	ExitFindings   = 1 // A conformance rule failed, or there is advice and -fail-on is quality.
	ExitUsage      = 2 // Invalid invocation.
	ExitUnreadable = 3 // The file could not be read.
	ExitInternal   = 4 // Internal error.
	ExitTimeout    = 5 // Time limit reached, or the command was interrupted.
	ExitIncomplete = 6 // Nothing failed, but a conformance rule could not decide everything.
)

// toolVersion is the release identity that `version` and every report carry.
// Source keeps the development value so an unbuilt checkout never claims a
// release; `make build` stamps the tag with -ldflags "-X main.toolVersion=<v>",
// which a string variable and not a constant can receive.
var toolVersion = "0.0.0-dev"

// parseSubcommandFlags parses a subcommand's flags, before and after its
// arguments, and reports whether the caller must return now, with code as its exit
// code. Afterwards flags.Args() has only the arguments. flag.Usage stays empty
// during Parse so the two outcomes can use different streams: -h or --help
// prints the usage line and every flag description to stdout and exits 0; any
// other parse error goes to stderr as one safe line with the usage line after it,
// and exits 2.
func parseSubcommandFlags(flags *flag.FlagSet, args []string, line string, stdout, stderr io.Writer) (code int, done bool) {
	flags.Usage = func() {}
	flags.SetOutput(io.Discard) // The message would quote an argument as it is.
	err := parseMixed(flags, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, line)
		flags.SetOutput(stdout)
		flags.PrintDefaults()
		return ExitOK, true
	}
	if err != nil {
		logLine(stderr, "%v", err)
		fmt.Fprintln(stderr, line)
		return ExitUsage, true
	}
	return ExitOK, false
}

// parseMixed goes on after each argument, where Parse stops. After "--" everything
// is an argument, so that a name can start with a dash.
func parseMixed(flags *flag.FlagSet, args []string) error {
	found := []string{"--"}
	for len(args) > 0 {
		if err := flags.Parse(args); err != nil {
			return err
		}
		rest := flags.Args()
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			found = append(found, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		found, args = append(found, rest[0]), rest[1:]
	}
	return flags.Parse(found)
}

// checkedFlag is a flag with a string. Its value is checked at once: a flag whose
// value was forgotten takes the next flag as its value, and a later valid value
// would hide that.
type checkedFlag struct {
	value *string
	check func(value string) error
	once  bool // Another value would silently replace the first.
	sets  int
}

func (f *checkedFlag) String() string {
	if f.value == nil { // The flag package asks an empty flag too.
		return ""
	}
	return *f.value
}

func (f *checkedFlag) Set(value string) error {
	if err := f.check(value); err != nil {
		return err
	}
	if f.sets++; f.once && f.sets > 1 {
		return errors.New("may be given only once")
	}
	*f.value = value
	return nil
}

func oneOf(values ...string) func(string) error {
	return func(value string) error {
		if !slices.Contains(values, value) {
			return fmt.Errorf("must be %s", strings.Join(values, " or "))
		}
		return nil
	}
}

func main() {
	// A worker route reads one document and exits, so it tunes its collector
	// before that read. The parent of a check keeps the runtime default.
	if isWorkerRoute(os.Args) {
		tuneWorkerGC()
	}
	if len(os.Args) == 3 {
		switch os.Args[1] {
		case contentStructureWorkerArg:
			os.Exit(runStructureExtract(os.Args[2], os.Stdout, os.Stderr, true))
		case structureWorkerArg:
			os.Exit(runStructureWorker(os.Args[2], os.Stdout, os.Stderr))
		case checkWorkerArg:
			os.Exit(runCheckWorker(os.Args[2], os.Stdout, os.Stderr))
		}
	}
	if len(os.Args) == 4 && os.Args[1] == inspectWorkerArg {
		os.Exit(runInspectWorker(os.Args[2], os.Args[3], os.Stdout, os.Stderr))
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, help)
		return ExitUsage
	}
	switch args[0] {
	case "help", "-h", "--help":
		if len(args) != 1 {
			logLine(stderr, "uacheck %s: no arguments accepted", args[0])
			return ExitUsage
		}
		if _, err := io.WriteString(stdout, help); err != nil {
			logLine(stderr, "uacheck: write output: %v", err)
			return ExitInternal
		}
		return ExitOK
	case "structure":
		return runStructure(args[1:], stdout, stderr, structureInvocation)
	case "check":
		return runCheck(args[1:], stdout, stderr, checkInvocation)
	case "diff":
		return runDiff(args[1:], stdout, stderr, checkInvocation)
	case "show":
		return runShow(args[1:], stdout, stderr, checkInvocation)
	case "inspect":
		return runInspect(args[1:], stdout, stderr, inspectInvocation)
	case "explain":
		return runExplain(args[1:], stdout, stderr)
	case "rules":
		return runRules(args[1:], stdout, stderr)
	case "version", "schema":
		if len(args) != 1 {
			logLine(stderr, "uacheck %s: no arguments accepted", args[0])
			return ExitUsage
		}
		output := "uacheck " + toolVersion
		if args[0] == "schema" {
			output = strings.TrimSuffix(spec.ReportSchema, "\n")
		}
		if _, err := fmt.Fprintln(stdout, output); err != nil {
			logLine(stderr, "uacheck: write output: %v", err)
			return ExitInternal
		}
		return ExitOK
	default:
		logLine(stderr, "uacheck: unknown command %q; uacheck help lists them", args[0])
		return ExitUsage
	}
}
