package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"ua1.dev/uacheck/internal/engine"
	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

const checkWorkerArg = "__check-worker"

func checkInvocation(path string) (string, []string, error) {
	program, err := os.Executable()
	return program, []string{checkWorkerArg, path}, err
}

// answer is what a check worker sends to its parent: the results of all rules or
// a failure. It is not a report, because the parent knows what to show and
// because the JSON of a report leaves out what its text needs.
type answer struct {
	Input     report.FileFacts  `json:"input"`
	Results   []rule.Result     `json:"results,omitempty"`
	Structure *report.Structure `json:"structure,omitempty"`
	Failure   *failure          `json:"failure,omitempty"`
}

// failure is why no rule gave a result.
type failure struct {
	Cause   report.Cause `json:"cause"`
	Message string       `json:"message"`
	// Detail goes to stderr only. It can name parts of the file.
	Detail string `json:"detail,omitempty"`
}

func decodeAnswer(data []byte) (answer, error) {
	var a answer
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber() // Facts keep their numbers as written.
	if err := decoder.Decode(&a); err != nil {
		return answer{}, fmt.Errorf("decode answer: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return answer{}, errors.New("decode answer: more data after the answer")
	}
	return a, nil
}

// runCheckWorker checks the file and writes the answer. A file that cannot be
// read is an answer too; an exit code other than 0 means that there is none.
func runCheckWorker(path string, stdout, stderr io.Writer) int {
	ctx, cancel := workerContext()
	defer cancel()
	if err := report.WriteJSON(stdout, answerFor(ctx, path)); err != nil {
		logLine(stderr, "encode answer: %v", err)
		return ExitInternal
	}
	return ExitOK
}

func answerFor(ctx context.Context, path string) answer {
	data, err := readStructureInput(path)
	if err != nil {
		return answer{Failure: inputFailure(err)}
	}
	doc, err := facts.Open(ctx, data)
	if err != nil {
		digest := sha256.Sum256(data)
		return answer{Input: report.FileFacts{SHA256: hex.EncodeToString(digest[:])}, Failure: parseFailure(err)}
	}
	input := report.FileFacts{SHA256: doc.SHA256, Pages: len(doc.PDF.Pages)}
	results, err := engine.Run(ctx, doc)
	if err != nil {
		return answer{Input: input, Failure: engineFailure(err)}
	}
	// After the rules, because reading can change what the reader knows.
	input.PDFVersion = doc.Version(ctx)
	if part, ok := doc.ClaimedPDFUAPart(ctx); ok {
		input.ClaimsPDFUAPart = &part
	}
	return answer{Input: input, Results: results, Structure: structureOf(ctx, doc)}
}

// structureOf returns nil when it was stopped. The results of the rules are still good
// then, and a report without the structure says that nothing is known about it.
func structureOf(ctx context.Context, doc *facts.Document) *report.Structure {
	s, err := doc.Summary(ctx)
	if err != nil {
		return nil
	}
	state := map[facts.State]report.TreeState{facts.Present: report.TreePresent, facts.Absent: report.TreeAbsent, facts.Unknown: report.TreeUnknown}
	structure := report.Structure{
		Tree: state[s.Tree], Incomplete: s.Why, Headings: s.Headings, HeadingLevels: s.HeadingLevels,
		Tables: s.Tables, Figures: s.Figures, Lists: s.Lists, Links: s.Links,
		Bookmarks: s.Bookmarks, BookmarksIncomplete: s.BookmarksWhy, OutlineOmitted: s.Headings - len(s.Outline),
	}
	for _, h := range s.Outline {
		structure.Outline = append(structure.Outline, report.Heading{Level: h.Type, Text: h.Text, Page: h.Page})
	}
	return &structure
}

func inputFailure(err error) *failure {
	if errors.Is(err, errInputTooLarge) {
		return &failure{Cause: report.CauseTooLarge, Message: fmt.Sprintf("The file is larger than %d MiB, the most that uacheck reads.", pdf.DefaultLimits().Bytes>>20)}
	}
	return &failure{Cause: report.CauseNotReadable, Message: fmt.Sprintf("The file cannot be read: %v.", withoutPath(err))}
}

// withoutPath leaves out the path of a system error, for a message that has it.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

func parseFailure(err error) *failure {
	f := &failure{Cause: report.CauseDamaged, Message: "The file is damaged, or it uses something that uacheck cannot read.", Detail: err.Error()}
	switch {
	case errors.Is(err, pdf.ErrNotPDF):
		f = &failure{Cause: report.CauseNotPDF, Message: "The file has no complete PDF header."}
	case errors.Is(err, pdf.ErrPassword):
		f = &failure{Cause: report.CausePassword, Message: "The file needs a password to open."}
	case errors.Is(err, pdf.ErrLimit):
		f.Cause, f.Message = report.CauseTooLarge, "The file has more pages, objects or levels than uacheck reads."
	case errors.Is(err, context.DeadlineExceeded):
		f.Cause, f.Message = report.CauseDeadline, "Reading the file took longer than uacheck allows for it."
	}
	return f
}

func engineFailure(err error) *failure {
	if errors.Is(err, context.DeadlineExceeded) {
		return &failure{Cause: report.CauseDeadline, Message: "Reading the file for a rule took longer than uacheck allows for it.", Detail: err.Error()}
	}
	return &failure{Cause: report.CauseInternal, Message: "The rules could not be run.", Detail: err.Error()}
}
