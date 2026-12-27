package rule

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"unicode/utf8"
)

// Finding is one thing a rule has to say about the document. Outcome is fail,
// warn, review, undecided or error. A review finding is a question for a
// person: it never changes the outcome of the rule or the verdict.
//
// A rule fills RuleID, Outcome, Code, Message, Facts and Target.
// Result.Complete derives ID and Location from the target.
type Finding struct {
	// ID is 12 hex digits. See findingID for what it survives.
	ID string `json:"id"`
	// IDMayMove says that the ID can name another element after an edit. The element
	// is empty or equal to another one, so its ID follows the text before it and the
	// position after that text. Or a part of it could not be read, or its content
	// belongs to another element too. Or the place is not known, so every problem with
	// the same cause has this ID. When a row that begins with an empty cell is added
	// above another such row, the new cell takes over the ID of the one below. So if
	// the flag is set in either version of a document, the same ID alone does not prove
	// that it is the same element. If it is set in neither, two elements have the same
	// type and the same content as far as uacheck compares it, see docs/usage.md.
	IDMayMove bool `json:"id_may_move,omitempty"`

	RuleID  string  `json:"rule_id"`
	Outcome Outcome `json:"outcome"`
	// Code is a short kebab-case cause. For undecided it names the reason. The
	// codes in unlisted.go are reserved.
	Code string `json:"code"`
	// Message is the observation, or the question of a review finding. It never
	// quotes text from the document, because a report without document text
	// still shows it. Such text belongs in Location or Facts. It is UTF-8. Names
	// and element IDs from the file go through EscapeName and ElementIDText first.
	Message  string   `json:"message"`
	Location Location `json:"location"`
	// Facts are the observed values behind the finding, such as "Alt": nil.
	// Names and element IDs are written as in Message, because JSON would replace
	// bytes that are not UTF-8 without an error.
	Facts  map[string]any `json:"facts,omitempty"`
	Target Target         `json:"-"`
}

var findingIDPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)

// ValidateReported rejects what a rule may not write into a finding, without looking
// for its place.
func (f Finding) ValidateReported(ruleID string) error {
	if f.Target == nil {
		return errors.New("no target")
	}
	return f.validateText(ruleID)
}

// validate also checks what Complete derives. The target does not cross a process
// border, so it is not needed here.
func (f Finding) validate(ruleID string) error {
	if err := f.validateText(ruleID); err != nil {
		return err
	}
	if !findingIDPattern.MatchString(f.ID) {
		return fmt.Errorf("invalid finding id %q", f.ID)
	}
	return f.Location.validate()
}

func (f Finding) validateText(ruleID string) error {
	switch {
	case !f.Outcome.ofFinding():
		return fmt.Errorf("invalid finding outcome %q", f.Outcome)
	case f.RuleID != ruleID:
		return fmt.Errorf("finding belongs to rule %q", f.RuleID)
	case !kebabCase.MatchString(f.Code):
		return fmt.Errorf("invalid finding code %q", f.Code)
	case reservedCode(f.Code):
		return fmt.Errorf("finding code %s is reserved for reports", f.Code)
	case f.Message == "":
		return errors.New("finding has no message")
	case !utf8.ValidString(f.Message):
		return fmt.Errorf("finding message %q is not UTF-8", f.Message)
	}
	// One value JSON cannot hold, such as NaN, would lose the whole report.
	if _, err := json.Marshal(f.Facts); err != nil {
		return fmt.Errorf("invalid finding facts: %w", err)
	}
	return nil
}
