package report

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/rule"
)

// FindingSchemaVersion names the format of Shown. The schema of the report
// describes it too.
const FindingSchemaVersion = "uacheck-finding-1"

const (
	// Show cannot know whether id_may_move was set in the earlier report, and an ID
	// that is gone can have several reasons.
	noSuchFinding = "No such finding. This alone does not prove a repair, because an edit can change an ID or give it to another element, " +
		"and the rule may not have decided everything. Compare the failed and warned counts of the rule with the earlier report."
	nameTheRule = " Name the rule of the finding with -rule to see what it says now."
	ruleIsOpen  = " The rule could not decide everything, so the problem can still be there."
	ruleIsClean = " The rule decided everything it looked at and found nothing wrong."
	ruleIsIdle  = " The rule found nothing to check."
	ruleIsCut   = " uacheck keeps only the first findings of a rule and left some out here, so this one can be among them."

	idMayMove    = "After an edit this ID may name another element."
	idIsShort    = "Only the start of the ID was given. After an edit another finding can have the same start."
	placeUnknown = "The place is not known. This finding stands for every item of the rule with the same cause, and its ID stays the same " +
		"until none is left."
	countsHelp = "The counts of the rule show whether a repair helped."
)

// Shown is the answer to a request for one finding, with all its evidence.
type Shown struct {
	SchemaVersion string        `json:"schema_version"`
	Input         FileFacts     `json:"input"`
	Verdict       rule.Verdict  `json:"verdict"`
	ID            string        `json:"id"`
	Found         bool          `json:"found"`
	Message       string        `json:"message,omitempty"`
	Finding       *rule.Finding `json:"finding,omitempty"`
	Guidance      *Guidance     `json:"guidance,omitempty"`
	Rule          *RuleResult   `json:"rule,omitempty"`

	file File // For the text output.
}

// WrongRequest is the error for a request that does not lead to one finding,
// although the file has findings that fit, or may have some that were dropped.
type WrongRequest struct {
	Problem string
	// Findings has a line about each of them when there are several.
	Findings []string
}

func (e *WrongRequest) Error() string { return e.Problem }

// candidate is a finding whose ID fits, with its rule.
type candidate struct {
	checked
	finding rule.Finding
}

func (f File) candidates(id string) (list []candidate) {
	for _, c := range f.rules {
		for _, finding := range c.result.Findings {
			if !strings.HasPrefix(finding.ID, id) {
				continue
			}
			if f.opts.NoText {
				finding.Location.Text, finding.Location.Under, finding.Facts = "", "", nil
			}
			list = append(list, candidate{c, finding})
		}
	}
	return list
}

// idLength is the length of a whole ID.
const idLength = 12

// droppedBy reports whether the rule, or any rule when ruleID is empty, has findings
// that are only counted. Their IDs are not known.
func (f File) droppedBy(ruleID string) bool {
	return slices.ContainsFunc(f.rules, func(c checked) bool {
		return len(c.result.Dropped) > 0 && (ruleID == "" || c.def.ID == ruleID)
	})
}

// Show returns the finding whose ID is id or starts with it. If there is none it
// says so. The start is not enough when a dropped finding can have it too. When ruleID is given, the finding has to belong to that rule, and the
// answer about a missing one has the outcome of the rule: a finding that is gone is
// only fixed if the rule could decide. When no rule gave a result, the answer says
// why. ruleID must be empty or known to Explain. The error is a *WrongRequest.
func (f File) Show(id, ruleID string) (Shown, error) {
	shown := Shown{SchemaVersion: FindingSchemaVersion, Input: f.Input, Verdict: f.Verdict, ID: id, file: f}
	all := f.candidates(id)
	fits := slices.DeleteFunc(slices.Clone(all), func(m candidate) bool { return ruleID != "" && m.def.ID != ruleID })
	switch {
	case len(id) < idLength && f.droppedBy(ruleID):
		return Shown{}, wrongRequest(fits, fmt.Sprintf("%s is only the start of an ID, and a finding that uacheck left out can have the same start; give the whole ID", id))
	case len(fits) > 1:
		return Shown{}, wrongRequest(fits, fmt.Sprintf("%d findings have an ID that starts with %s, give more of it", len(fits), id))
	case len(fits) == 1:
		m := fits[0]
		g, r := guidance(m.def), ruleResult(m.result)
		g.Description = m.def.Description
		shown.Found, shown.ID = true, m.finding.ID
		shown.Finding, shown.Guidance, shown.Rule = &m.finding, &g, &r
	case len(all) == 1 && (f.Verdict != VerdictError || all[0].finding.ID == id):
		// Without a result there is only one finding, so a short ID can fit by chance.
		return Shown{}, &WrongRequest{Problem: fmt.Sprintf("finding %s is in this file, but belongs to rule %s", all[0].finding.ID, all[0].def.ID)}
	case len(all) > 1:
		return Shown{}, wrongRequest(all, fmt.Sprintf("%d findings have an ID that starts with %s, but none belongs to rule %s", len(all), id, ruleID))
	default:
		shown.explainAbsence(ruleID)
		return shown, nil
	}
	var notes []string
	switch {
	case shown.Finding.Location.On == rule.OnUnknown:
		notes = append(notes, placeUnknown)
		if o, n := shown.Finding.Outcome, shown.Rule.Counts; o == rule.OutcomeFail && n.Failed > 0 || o == rule.OutcomeWarn && n.Warned > 0 {
			notes = append(notes, countsHelp)
		}
	case shown.Finding.IDMayMove:
		notes = append(notes, idMayMove)
	}
	if shown.ID != id {
		notes = append(notes, idIsShort)
	}
	shown.Message = strings.Join(notes, " ")
	return shown, nil
}

func wrongRequest(list []candidate, problem string) *WrongRequest {
	e := &WrongRequest{Problem: problem}
	for _, m := range list {
		e.Findings = append(e.Findings, m.def.ID+": "+findingLine(m.finding))
	}
	return e
}

func (s *Shown) explainAbsence(ruleID string) {
	if s.Verdict == VerdictError {
		only := s.file.rules[0].result
		r := ruleResult(only)
		s.Rule = &r
		s.Message = "No rule gave a result, so nothing is known about this finding. " + only.Findings[0].Message
		return
	}
	for standIn, now := range map[string]string{fileReadable.ID: "The file can be read now.", checkFinished.ID: "The check finished now."} {
		if ruleID == standIn {
			// The finding came from a report without results. Now there are some.
			s.Message = "No such finding. " + now
			s.Rule = &RuleResult{RuleID: standIn, Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}}
			return
		}
	}
	s.Message = noSuchFinding
	if ruleID == "" {
		s.Message += nameTheRule
	}
	for _, c := range s.file.rules {
		if c.def.ID != ruleID {
			continue
		}
		r := ruleResult(c.result)
		s.Rule = &r
		switch {
		case r.Open > 0 || r.Outcome == rule.OutcomeUndecided:
			s.Message += ruleIsOpen
		case r.Outcome == rule.OutcomeNotApplicable:
			s.Message += ruleIsIdle
		case r.Outcome == rule.OutcomePass:
			s.Message += ruleIsClean
		}
	}
	if s.file.droppedBy(ruleID) {
		s.Message += ruleIsCut
	}
}

// WriteText writes the answer for a person to read. The finding looks as it does
// in the report about the file.
func (s Shown) WriteText(w io.Writer) error {
	var p page
	p.line("%s", s.file.headline())
	p.line("")
	if s.Found {
		at := sectionOf(s.Guidance.Category, s.Finding.Outcome)
		p.line("%s", sectionTitles[at])
		p.group(*s.Guidance, s.Rule.Counts, group{section: at, ruleID: s.Finding.RuleID, shown: []rule.Finding{*s.Finding}}, s.Verdict == VerdictError)
		p.line("    Meaning: %s", s.Guidance.Description)
		s.writeEvidence(&p)
	} else {
		p.line("NOT FOUND: %s", s.ID)
	}
	if s.Message != "" {
		p.line("    Note: %s", s.Message)
	}
	if r := s.Rule; r != nil {
		p.line("    Rule %s in this file: %s%s", r.RuleID, r.Outcome, r.items())
	}
	return p.writeTo(w)
}

// writeEvidence writes what the report about the file leaves out.
func (s Shown) writeEvidence(p *page) {
	l := s.Finding.Location
	var lines []string
	if l.Object != "" {
		lines = append(lines, "object "+l.Object+" (in this file only)")
	}
	if len(l.MCIDs) > 0 {
		line := "marked content " + strings.Trim(fmt.Sprint(l.MCIDs), "[]")
		if l.MCIDsTruncated {
			line += fmt.Sprintf(" (only the first %d are listed)", len(l.MCIDs))
		}
		lines = append(lines, line)
	}
	if l.BBox != nil {
		lines = append(lines, "box "+strings.Trim(fmt.Sprint(*l.BBox), "[]"))
	}
	for _, name := range slices.Sorted(maps.Keys(s.Finding.Facts)) {
		var value strings.Builder
		_ = WriteJSON(&value, s.Finding.Facts[name]) // The facts of a valid finding fit into JSON.
		lines = append(lines, name+": "+strings.TrimSpace(value.String()))
	}
	if len(lines) > 0 {
		p.line("    Evidence:")
	}
	for _, line := range lines {
		p.line("      - %s", line)
	}
}
