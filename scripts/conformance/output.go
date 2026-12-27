package main

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
)

type tally struct {
	Clause     string `json:"clause"`
	Caught     int    `json:"caught"`
	Other      int    `json:"caught_by_other"`
	Undecided  int    `json:"undecided"`
	Missed     int    `json:"missed"`
	Clean      int    `json:"clean"`
	Incomplete int    `json:"incomplete"`
	FalseAlarm int    `json:"false_alarm"`
	Error      int    `json:"error"`
}

func (t *tally) add(c class) {
	switch c {
	case classCaught:
		t.Caught++
	case classOther:
		t.Other++
	case classUndecided:
		t.Undecided++
	case classMissed:
		t.Missed++
	case classClean:
		t.Clean++
	case classIncomplete:
		t.Incomplete++
	case classFalseAlarm:
		t.FalseAlarm++
	case classError:
		t.Error++
	}
}

type summary struct {
	Total    tally          `json:"total"`
	Clauses  []tally        `json:"clauses"`
	Unlisted []disagreement `json:"unlisted"`
	Stale    []disagreement `json:"stale"`
	Open     int            `json:"listed_open"`
	Accepted int            `json:"listed_accepted"`
	Errors   []result       `json:"errors"`
	VeraPDF  *veraSummary   `json:"verapdf,omitempty"`
	Layouts  []layoutTally  `json:"layouts,omitempty"`
	Files    []result       `json:"files"`
	// other is set when the results are those of another checker, to which the
	// listed disagreements do not apply.
	other bool
}

// Rows of the good files without a clause.
const (
	referenceRow = "reference"
	baseRow      = "base"
)

func summarise(results []result) summary {
	sum := summary{Total: tally{Clause: "total"}, Files: results}
	rows := map[string]*tally{}
	for _, r := range results {
		if r.Class == classDisputed {
			continue
		}
		clause := cmp.Or(r.Clause, referenceRow)
		if r.Corpus == corpusDefects {
			clause = cmp.Or(r.Clause, baseRow)
		}
		if rows[clause] == nil {
			rows[clause] = &tally{Clause: clause}
		}
		rows[clause].add(r.Class)
		sum.Total.add(r.Class)
	}
	for _, row := range rows {
		sum.Clauses = append(sum.Clauses, *row)
	}
	slices.SortFunc(sum.Clauses, func(a, b tally) int { return compareClauses(a.Clause, b.Clause) })
	return sum
}

// failures returns the files that could not be measured.
func failures(results []result) []result {
	broken := []result{}
	for _, r := range results {
		if r.Class == classError {
			broken = append(broken, r)
		}
	}
	return broken
}

// compareClauses orders 7.2 before 7.10 and puts the files without a clause last.
func compareClauses(a, b string) int {
	if a == referenceRow || b == referenceRow || a == baseRow || b == baseRow {
		return strings.Compare(a, b)
	}
	number := func(s string) int { n, _ := strconv.Atoi(s); return n }
	return slices.CompareFunc(strings.Split(a, "."), strings.Split(b, "."), func(x, y string) int {
		return number(x) - number(y)
	})
}

func writeText(w io.Writer, sum summary) {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(table, "clause\tcaught\tother\tundecided\tmissed\tclean\tincomplete\tfalse alarm\terror\t")
	for _, t := range append(slices.Clone(sum.Clauses), sum.Total) {
		fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t\n",
			t.Clause, t.Caught, t.Other, t.Undecided, t.Missed, t.Clean, t.Incomplete, t.FalseAlarm, t.Error)
	}
	table.Flush()
	if !sum.other {
		fmt.Fprintf(w, "\nlisted disagreements seen: %d open, %d accepted\n", sum.Open, sum.Accepted)
	}
	for _, r := range sum.Errors {
		fmt.Fprintf(w, "error: %s: %s\n", r.Name, r.Detail)
	}
	if sum.other {
		writeList(w, "misses and false alarms", sum.Unlisted)
	} else {
		writeList(w, "not listed", sum.Unlisted)
		writeList(w, "listed but no longer occurs", sum.Stale)
	}
	writeDisputed(w, sum.Files)
	writeLayouts(w, sum.Layouts)
	if v := sum.VeraPDF; v != nil {
		fmt.Fprintf(w, "\nveraPDF: %d files compared, %d differences\n", v.Compared, len(v.Differences))
		for _, d := range v.Differences {
			if d.Only == "verapdf" {
				fmt.Fprintf(w, "  %s: only veraPDF fails clause %s test %d (uacheck: %s)\n", d.File, d.Clause, d.Test, d.State)
			} else {
				fmt.Fprintf(w, "  %s: only uacheck fails %s (clause %s)\n", d.File, d.Rule, d.Clause)
			}
		}
	}
}

func writeDisputed(w io.Writer, results []result) {
	title := "\ndisputed files, not scored:\n"
	for _, r := range results {
		if r.Class != classDisputed {
			continue
		}
		fmt.Fprintf(w, "%s  %s\tfails: %s\n", title, r.Name, cmp.Or(strings.Join(r.Failed, ", "), "nothing"))
		title = ""
	}
}

func writeLayouts(w io.Writer, layouts []layoutTally) {
	title := "\nsame documents in another file layout:\n"
	for _, t := range layouts {
		fmt.Fprintf(w, "%s  %s: %d of %d files get another answer, %d of them other failures\n",
			title, t.Layout, t.Differ, t.Compared, len(t.Failures))
		for _, name := range t.Failures {
			fmt.Fprintf(w, "    %s\n", name)
		}
		title = ""
	}
}

func writeList(w io.Writer, title string, list []disagreement) {
	if len(list) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s (%d):\n", title, len(list))
	for _, d := range list {
		fmt.Fprintf(w, "  %s\t%s\t%s\n", d.Kind, d.File, d.Rule)
	}
}
