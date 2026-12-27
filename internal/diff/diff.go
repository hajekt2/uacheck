// Package diff compares two reports about versions of one document, or of a set of
// documents. It keeps what is new, gone or the same apart from what a report could not
// tell, and reads no PDF.
//
// Something that is gone counts as resolved only when the later report shows that it was
// looked for. Everything else that is gone is uncertain.
package diff

import (
	"ua1.dev/uacheck/internal/report"
	"ua1.dev/uacheck/internal/rule"
)

// SchemaVersion names the format of Output. The schema of the report describes it too.
const SchemaVersion = "uacheck-diff-1"

// Status is the most important thing about one file. A file that is in one set only has
// the status added or removed, whatever its report says.
type Status string

const (
	Regressed   Status = "regressed"
	Uncertain   Status = "uncertain"
	Fixed       Status = "fixed"
	Changed     Status = "changed"
	Unchanged   Status = "unchanged"
	Added       Status = "added"
	Removed     Status = "removed"
	NotCompared Status = "not_compared"
)

// Codes in File.Regressions.
const (
	NewFailure  = "new-conformance-failure"
	LostHeading = "lost-heading"
	NewAdvice   = "new-advice" // Only when quality counts too.
)

// Codes in File.Uncertainties.
const (
	FindingNotAssessed   = "finding-not-assessed"
	RuleUndecided        = "rule-undecided"
	RuleNotRun           = "rule-not-run"
	ConditionNotChecked  = "condition-not-checked"
	HeadingNotAssessed   = "heading-not-assessed"
	HeadingsNotCompared  = "headings-not-compared" // A report does not list them.
	FindingsLeftOut      = "findings-left-out"     // New ones may be among them.
	StructureNotAssessed = "structure-not-assessed"
	FileRemoved          = "file-removed"
)

// File is what changed in one file.
type File struct {
	// Path names the file in both sets, or is that of the candidate for a single pair.
	Path   string `json:"path"`
	Status Status `json:"status"`
	// Baseline is nil for an added file and Candidate for a removed one.
	Baseline  *Side `json:"baseline,omitempty"`
	Candidate *Side `json:"candidate,omitempty"`
	// Problem is why the file was not compared.
	Problem string `json:"problem,omitempty"`
	// Regressions and Uncertainties are codes, each at most once.
	Regressions   []string  `json:"regressions"`
	Uncertainties []string  `json:"uncertainties"`
	Warnings      []Warning `json:"warnings,omitempty"`
	// The rest is absent when the file was not compared.
	Findings   *Findings        `json:"findings,omitempty"`
	Rules      []RuleChange     `json:"rules,omitempty"`
	NotChecked *ConditionChange `json:"not_checked,omitempty"`
	Structure  *StructureChange `json:"structure,omitempty"`
}

// Side is one of the two reports.
type Side struct {
	Path        string `json:"path"`
	SHA256      string `json:"sha256,omitempty"`
	ToolVersion string `json:"tool_version,omitempty"`
	// Verdict is empty for a removed file that was not checked.
	Verdict          rule.Verdict `json:"verdict,omitempty"`
	UsableAsBaseline bool         `json:"usable_as_baseline"`
}

// Warning is something that limits the comparison.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Findings are apart by what they mean. Conformance and Quality have failures and
// warnings, Review the questions for a person and Undecided what a rule of either kind
// could not decide.
type Findings struct {
	Conformance Group `json:"conformance"`
	Quality     Group `json:"quality"`
	Review      Group `json:"review"`
	Undecided   Group `json:"undecided"`
}

// Group has every listed finding of both reports once.
type Group struct {
	New []Item `json:"new"`
	// MoreNew counts new findings that no report lists, or that one finding stands for.
	MoreNew   []Increase `json:"more_new,omitempty"`
	Resolved  []Item     `json:"resolved"`
	Uncertain []Item     `json:"uncertain"`
	Unchanged []Item     `json:"unchanged"`
}

// Item is a finding as its report has it: the candidate for new and unchanged ones, the
// baseline for resolved ones.
type Item struct {
	rule.Finding
	// Was is the outcome in the baseline when it was another one.
	Was rule.Outcome `json:"was,omitempty"`
	// From and Reason are for uncertain findings only: the report that has the finding,
	// and why the other one does not settle what happened to it.
	From   string `json:"from,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Notes are codes of what limits the statement.
	Notes []string `json:"notes,omitempty"`
}

const (
	fromBaseline  = "baseline"
	fromCandidate = "candidate"
)

// Codes in Item.Reason.
const (
	whyUndecided       = "rule-undecided"
	whyError           = "rule-error"
	whyPartlyUndecided = "rule-partly-undecided"
	whyRulesNotListed  = "rules-not-listed"
	whyRuleMissing     = "rule-not-in-candidate"
	whyTruncated       = "findings-truncated"
	whyIDMayMove       = "id-may-move"
	whyBaselineCut     = "baseline-truncated"
)

// Codes in Item.Notes.
const (
	noteIDMayMove         = "id-may-move"
	noteSameCauseNew      = "same-cause-new"
	noteSameCauseGone     = "same-cause-gone"
	noteNotApplicable     = "rule-not-applicable"
	noteRuleNotInBaseline = "rule-not-in-baseline"
	noteBaselineOpen      = "baseline-undecided"
	noteBaselineCut       = "baseline-truncated"
)

// Increase is a number of findings that a rule has more than before.
type Increase struct {
	RuleID  string       `json:"rule_id"`
	Outcome rule.Outcome `json:"outcome"`
	Count   int          `json:"count"`
}

// RuleChange is a rule whose outcome, or whose number of failed, warned or undecided
// items, is another one. A side is nil when its report has no result of the rule.
type RuleChange struct {
	RuleID   string        `json:"rule_id"`
	Category rule.Category `json:"category"`
	Change   string        `json:"change"`
	Before   *RuleState    `json:"before,omitempty"`
	After    *RuleState    `json:"after,omitempty"`
}

// Values of RuleChange.Change. The first that applies wins.
const (
	RuleMissing        = "not-in-candidate"
	RuleAdded          = "not-in-baseline"
	RuleBecameOpen     = "became-undecided" // or has more that it could not decide
	RuleBecameDecided  = "became-decided"   // or has less
	RuleBecameIdle     = "no-longer-applicable"
	RuleBecameActive   = "now-applicable"
	RuleOutcomeChanged = "outcome"
	RuleCountsChanged  = "counts"
)

type RuleState struct {
	Outcome rule.Outcome `json:"outcome"`
	Counts  rule.Counts  `json:"counts"`
	Open    int          `json:"open,omitempty"`
}

// ConditionChange has the conditions that only one of the reports names as not checked.
type ConditionChange struct {
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

// How far the structure was compared.
const (
	ComparedHeadings = "headings" // every heading
	ComparedCounts   = "counts"   // only numbers
	ComparedNothing  = "nothing"
)

// StructureChange is what changed in what a reader can navigate by. Whatever the file
// calls its objects plays no part.
type StructureChange struct {
	Compared string        `json:"compared"`
	Counts   []CountChange `json:"counts,omitempty"`
	Tree     *TreeChange   `json:"tree,omitempty"`
	// HeadingsLost counts the headings that are certainly none any more, although the
	// text may still be on the page. LostHeadings names those of them that are known. It can
	// have fewer: a heading without a known text can be any of several that seem to be gone.
	HeadingsLost int              `json:"headings_lost,omitempty"`
	LostHeadings []report.Heading `json:"lost_headings,omitempty"`
	// HeadingsUncertain counts those that are gone, but may be in a part that could not
	// be read, or may have another text now. Without their text it also counts those that
	// only seem to be there still.
	HeadingsUncertain int              `json:"headings_uncertain,omitempty"`
	UncertainHeadings []report.Heading `json:"uncertain_headings,omitempty"`
	AddedHeadings     []report.Heading `json:"added_headings,omitempty"`
	MovedHeadings     []HeadingChange  `json:"moved_headings,omitempty"`
	ChangedHeadings   []HeadingChange  `json:"changed_headings,omitempty"`
}

// CountChange is a number that is another one. It is uncertain when one of the documents
// may have more than were counted.
type CountChange struct {
	Name      string `json:"name"`
	Before    int    `json:"before"`
	After     int    `json:"after"`
	Uncertain bool   `json:"uncertain,omitempty"`
}

type TreeChange struct {
	Before report.TreeState `json:"before"`
	After  report.TreeState `json:"after"`
}

// HeadingChange is one heading in both documents.
type HeadingChange struct {
	Before report.Heading `json:"before"`
	After  report.Heading `json:"after"`
	// Change is empty for one that only moved.
	Change string `json:"change,omitempty"`
}

// Values of HeadingChange.Change.
const (
	HeadingLevel = "level"
	// HeadingText means that the letters are the same, so only numbers, spaces or
	// punctuation changed.
	HeadingText = "text"
	// HeadingReplaced means that another heading of the same level stands in the same
	// place. It may be the same one with new words, or the old one is lost and there is a
	// new one. It counts in HeadingsUncertain.
	HeadingReplaced = "replaced"
	// HeadingUnknown means that the text of one of the two is not known, so nothing shows
	// that they are the same heading. It counts in HeadingsUncertain.
	HeadingUnknown = "unknown"
)
