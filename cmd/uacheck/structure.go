package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"ua1.dev/uacheck/internal/structure"
)

const structureWorkerArg = "__structure-worker"
const contentStructureWorkerArg = "__content-structure-worker"

const structureUsage = "usage: uacheck structure [-timeout 30s] [-content-facts] FILE.pdf"

func structureInvocation(path string) (string, []string, error) {
	program, err := os.Executable()
	return program, []string{structureWorkerArg, path}, err
}

// The parent never parses PDFs. Buffer the bounded worker response so a timeout,
// parse failure, or killed worker cannot publish a partial successful document.
func runStructure(args []string, stdout, stderr io.Writer, invocation workerInvocation) int {
	flags := flag.NewFlagSet("structure", flag.ContinueOnError)
	content := flags.Bool("content-facts", false, "also list each drawing instruction of the pages and where it is stored, and say whether the file reads without any repair")
	timeout := flags.Duration("timeout", 30*time.Second, "per-file worker deadline, including file I/O and JSON encoding")
	if code, done := parseSubcommandFlags(flags, args, structureUsage, stdout, stderr); done {
		return code
	}
	if flags.NArg() != 1 || *timeout <= 0 {
		fmt.Fprintln(stderr, structureUsage)
		return ExitUsage
	}
	if *content {
		base := invocation
		invocation = func(path string) (string, []string, error) {
			program, args, err := base(path)
			if err == nil && len(args) > 0 {
				args[0] = contentStructureWorkerArg
			}
			return program, args, err
		}
	}
	return runFileWorker(flags.Arg(0), *timeout, stdout, stderr, invocation, "structure")
}

// This private worker entrypoint has no shell, renderer, sidecar, or network
// operation. The normal command always applies its process watchdog first.
func runStructureWorker(path string, stdout, stderr io.Writer) int {
	return runStructureExtract(path, stdout, stderr, false)
}

func runStructureExtract(path string, stdout, stderr io.Writer, content bool) int {
	data, err := readStructureInput(path)
	if err != nil {
		logLine(stderr, "uacheck structure: %v", err)
		return ExitUnreadable
	}
	extract := structure.Extract
	if content {
		extract = structure.ExtractContent
	}
	result, err := extract(context.Background(), data)
	if err != nil {
		logLine(stderr, "uacheck structure: parse PDF: %v", err)
		return ExitUnreadable
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(result); err != nil {
		logLine(stderr, "uacheck structure: encode output: %v", err)
		return ExitInternal
	}
	return ExitOK
}
