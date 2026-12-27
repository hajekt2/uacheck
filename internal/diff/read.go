package diff

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

var (
	// ErrNotJSON means that the data is damaged, or no JSON at all.
	ErrNotJSON = errors.New("not JSON")
	// ErrOtherFormat means that the data is JSON, but no report about a file.
	ErrOtherFormat = errors.New("not a report of uacheck check -format json or jsonl")
)

// Reports are the reports of one JSON or JSONL file. They are read again when they are
// asked for, so that a large set takes no more memory than its file.
type Reports struct {
	values []json.RawMessage
	// Paths are the files that the reports are about.
	Paths []string
}

// Read reads one or more reports and checks each of them.
func Read(data []byte) (*Reports, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	decoder := json.NewDecoder(bytes.NewReader(data))
	r := &Reports{}
	for {
		var value json.RawMessage
		err := decoder.Decode(&value)
		if err == io.EOF {
			return r, nil
		}
		at := len(r.values) + 1
		if err != nil {
			return nil, fmt.Errorf("report %d is %w: %w", at, ErrNotJSON, err)
		}
		// The part of the data, not the copy.
		end := int(decoder.InputOffset())
		r.values = append(r.values, json.RawMessage(data[end-len(value):end:end]))
		f, err := r.File(at - 1)
		if err != nil {
			return nil, fmt.Errorf("report %d: %w", at, err)
		}
		r.Paths = append(r.Paths, f.Input.Path)
	}
}

// Len is the number of reports.
func (r *Reports) Len() int { return len(r.values) }

// File decodes one report.
func (r *Reports) File(i int) (*report.File, error) {
	var head struct {
		SchemaVersion string `json:"schema_version"`
	}
	if err := json.Unmarshal(r.values[i], &head); err != nil {
		return nil, ErrOtherFormat // Such as a list.
	}
	if head.SchemaVersion != report.SchemaVersion {
		return nil, ErrOtherFormat
	}
	var f report.File
	if err := json.Unmarshal(r.values[i], &f); err != nil {
		return nil, err
	}
	return &f, validate(&f)
}

const maxOutline = 10_000 // As in the schema. It bounds the work of comparing headings.

var headingLevel = regexp.MustCompile(`^H([1-9][0-9]*)?$`)

// validate rejects what could lead to a wrong comparison: impossible values, and parts that
// contradict each other. Unknown rules, codes and places are fine, because another version
// may have them.
func validate(f *report.File) error {
	if !slices.Contains([]rule.Verdict{rule.VerdictFail, rule.VerdictIncomplete, rule.VerdictNoFailuresFound, report.VerdictError}, f.Verdict) {
		return fmt.Errorf("unknown verdict %q", f.Verdict)
	}
	findings := []rule.Outcome{rule.OutcomeFail, rule.OutcomeWarn, rule.OutcomeReview, rule.OutcomeUndecided, rule.OutcomeError}
	seen := map[key]bool{}
	for _, finding := range f.Findings {
		id := key{finding.RuleID, finding.ID}
		switch {
		case finding.RuleID == "" || finding.ID == "":
			return errors.New("a finding has no rule or ID")
		case !slices.Contains(findings, finding.Outcome):
			return fmt.Errorf("finding %s has the unknown outcome %q", finding.ID, finding.Outcome)
		case seen[id]:
			return fmt.Errorf("finding %s is there twice", finding.ID)
		}
		seen[id] = true
	}
	for id, g := range f.Guidance {
		if g.Category != rule.Conformance && g.Category != rule.Quality {
			return fmt.Errorf("rule %s has the unknown category %q", id, g.Category)
		}
	}
	for id, hidden := range f.FindingsTruncated {
		for outcome, n := range hidden {
			if n < 1 || !slices.Contains(findings, outcome) {
				return fmt.Errorf("rule %s has an invalid number of findings left out", id)
			}
		}
	}
	rules := map[string]bool{}
	for _, r := range f.Rules {
		switch {
		case r.RuleID == "" || rules[r.RuleID]:
			return fmt.Errorf("rule %q has no name or two results", r.RuleID)
		case !slices.Contains([]rule.Outcome{rule.OutcomePass, rule.OutcomeNotApplicable}, r.Outcome) && (r.Outcome == rule.OutcomeReview || !slices.Contains(findings, r.Outcome)):
			return fmt.Errorf("rule %s has the unknown outcome %q", r.RuleID, r.Outcome)
		case r.Open < 0 || r.Counts.Passed < 0 || r.Counts.Warned < 0 || r.Counts.Failed < 0:
			return fmt.Errorf("rule %s has a negative count", r.RuleID)
		}
		rules[r.RuleID] = true
	}
	if err := validateRules(f, rules); err != nil {
		return err
	}
	if err := validateVerdict(f); err != nil {
		return err
	}
	return validateStructure(f.Structure)
}

// validateRules compares what a report says about its rules with its findings. Without that,
// a failure that is missing in the list, but not in the result of its rule, would look
// resolved. A report need not list its rules, and says how many findings it leaves out.
// Listed has the IDs of its rules.
func validateRules(f *report.File, listed map[string]bool) error {
	if f.UsableAsBaseline && (f.Verdict == report.VerdictError || len(f.Rules) == 0 || len(f.FindingsTruncated) > 0) {
		return errors.New("usable_as_baseline is true, but the report has no result, does not list the rules or leaves out findings")
	}
	if len(f.Rules) == 0 {
		return nil
	}
	findings := map[string][]rule.Finding{}
	for _, finding := range f.Findings {
		findings[finding.RuleID] = append(findings[finding.RuleID], finding)
	}
	with := slices.Collect(maps.Keys(findings))
	with = slices.AppendSeq(with, maps.Keys(f.FindingsTruncated))
	slices.Sort(with)
	for _, id := range with {
		if !listed[id] {
			return fmt.Errorf("rule %s has findings but no result", id)
		}
	}
	for _, r := range f.Rules {
		result := rule.Result{RuleID: r.RuleID, Outcome: r.Outcome, Counts: r.Counts, Findings: findings[r.RuleID], Dropped: f.FindingsTruncated[r.RuleID]}
		if err := result.ValidateOutcome(); err != nil {
			return fmt.Errorf("rule %s: %w", r.RuleID, err)
		}
		if open := report.OpenFindings(result); open != r.Open {
			return fmt.Errorf("rule %s: open is %d, but %d findings are undecided or an error", r.RuleID, r.Open, open)
		}
	}
	return nil
}

var builtin = sync.OnceValues(rule.Builtin)

// validateVerdict compares the verdict with the findings, listed or left out. Every failed or
// undecided rule has some, so the rules need not be listed. A rule of another version whose
// category is not known contradicts no verdict.
func validateVerdict(f *report.File) error {
	if f.Verdict == report.VerdictError {
		return nil
	}
	catalogue, err := builtin()
	if err != nil {
		return err
	}
	category := func(id string) rule.Category {
		if g, ok := f.Guidance[id]; ok {
			return g.Category
		}
		def, _ := catalogue.Lookup(id)
		return def.Category // Empty when it is not known.
	}
	mayFail, mayBeOpen := false, false
	failed, open := "", "" // The first conformance rule that is.
	note := func(id string, outcome rule.Outcome) {
		of := category(id)
		if of == rule.Quality {
			return
		}
		may, first := &mayFail, &failed
		switch {
		case isOpen(outcome):
			may, first = &mayBeOpen, &open
		case outcome != rule.OutcomeFail:
			return
		}
		*may = true
		if of == rule.Conformance && (*first == "" || id < *first) {
			*first = id
		}
	}
	for _, finding := range f.Findings {
		note(finding.RuleID, finding.Outcome)
	}
	for id, hidden := range f.FindingsTruncated {
		for outcome := range hidden {
			note(id, outcome)
		}
	}
	switch {
	case failed != "" && f.Verdict != rule.VerdictFail:
		return fmt.Errorf("verdict %s, but the conformance rule %s failed", f.Verdict, failed)
	case f.Verdict == rule.VerdictFail && !mayFail:
		return errors.New("verdict fail, but no conformance rule failed")
	case open != "" && f.Verdict == rule.VerdictNoFailuresFound:
		return fmt.Errorf("verdict %s, but the conformance rule %s is not fully decided", f.Verdict, open)
	case f.Verdict == rule.VerdictIncomplete && !mayBeOpen:
		return errors.New("verdict incomplete, but no conformance rule is undecided or stopped with an error")
	}
	return nil
}

func validateStructure(s *report.Structure) error {
	if s == nil {
		return nil
	}
	if s.Tree != report.TreePresent && s.Tree != report.TreeAbsent && s.Tree != report.TreeUnknown {
		return fmt.Errorf("unknown state %q of the structure tree", s.Tree)
	}
	for _, n := range append(slices.Collect(maps.Values(s.HeadingLevels)), s.Headings, s.Tables, s.Figures, s.Lists, s.Links, s.Bookmarks) {
		if n < 0 {
			return errors.New("the structure has a negative count")
		}
	}
	if len(s.Outline) > maxOutline || s.OutlineOmitted < 0 || s.Outline != nil && len(s.Outline)+s.OutlineOmitted != s.Headings {
		return errors.New("the list of headings does not fit their number")
	}
	for _, h := range s.Outline {
		if !headingLevel.MatchString(h.Level) || utf8.RuneCountInString(h.Text) > rule.MaxLocationText {
			return errors.New("a heading has an invalid level or text")
		}
	}
	return nil
}

// Pair is one file in two sets. Baseline and Candidate are indexes, -1 for none.
type Pair struct {
	Path                string
	Baseline, Candidate int
}

// Match pairs the files of two sets by their path below a directory, from in the baseline
// and to in the candidate. Path has no such directory. If a path is in both sets, it is the
// same directory for both. Otherwise it is the only one that gives a pair, because the
// number of pairs does not prove which files belong together. More than one, and two files
// of a set with the same path, are an error.
func Match(baseline, candidate []string) (pairs []Pair, from, to string, err error) {
	before, now := cleaned(baseline), cleaned(candidate)
	for _, list := range [][]string{before, now} {
		sorted := slices.Sorted(slices.Values(list))
		for i := 1; i < len(sorted); i++ {
			if sorted[i] == sorted[i-1] {
				return nil, "", "", fmt.Errorf("there are two reports about %s", sorted[i])
			}
		}
	}
	if from, to, err = roots(before, now); err != nil {
		return nil, "", "", err
	}
	index := below(before, from)
	for j, name := range now {
		name = name[len(to):]
		i, ok := index[name]
		if !ok {
			i = -1
		}
		delete(index, name)
		pairs = append(pairs, Pair{Path: name, Baseline: i, Candidate: j})
	}
	for name, i := range index {
		pairs = append(pairs, Pair{Path: name, Baseline: i, Candidate: -1})
	}
	slices.SortFunc(pairs, func(a, b Pair) int { return strings.Compare(a.Path, b.Path) })
	return pairs, from, to, nil
}

// below has the index of each path by its part below dir.
func below(list []string, dir string) map[string]int {
	index := make(map[string]int, len(list))
	for i, name := range list {
		index[name[len(dir):]] = i
	}
	return index
}

func roots(before, now []string) (from, to string, err error) {
	known := below(before, "")
	for _, name := range now {
		if _, ok := known[name]; ok {
			dir := commonDir(slices.Concat(before, now))
			return dir, dir, nil
		}
	}
	deepBefore, deepNow := commonDir(before), commonDir(now)
	from, to = deepBefore, deepNow // For sets that have nothing in common.
	found := false
	try := func(a, b string) {
		index := below(before, a)
		if !slices.ContainsFunc(now, func(name string) bool { _, ok := index[name[len(b):]]; return ok }) {
			return
		}
		if found && err == nil {
			err = fmt.Errorf("the paths do not tell which files belong together: those below %q can be those below %q, or those below %q can be those below %q; make both sets of reports with the same paths", from, to, a, b)
		}
		if !found {
			from, to, found = a, b, true
		}
	}
	// If a pair of directories further up fits, both have the same name below, and then
	// the next ones down fit as well. So one of the two is always as deep as it can be.
	for dir := range parents(deepNow) {
		try(deepBefore, dir)
	}
	for dir := range parents(deepBefore) {
		if dir != deepBefore {
			try(dir, deepNow)
		}
	}
	return from, to, err
}

func cleaned(list []string) []string {
	out := make([]string, len(list))
	for i, name := range list {
		out[i] = path.Clean(name)
	}
	return out
}

// commonDir is the directory that all paths share, with the slash at its end, or empty.
func commonDir(list []string) string {
	if len(list) == 0 {
		return ""
	}
	dir := list[0][:strings.LastIndexByte(list[0], '/')+1]
	for _, name := range list[1:] {
		for !strings.HasPrefix(name, dir) {
			dir = dir[:strings.LastIndexByte(dir[:len(dir)-1], '/')+1]
		}
	}
	return dir
}

// parents yields dir and every directory above it, the deepest first and "" last.
func parents(dir string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for yield(dir) && dir != "" {
			dir = dir[:strings.LastIndexByte(dir[:len(dir)-1], '/')+1]
		}
	}
}
