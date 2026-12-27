package rule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

// Target is the thing a rule judged. A rule hands it over instead of a finished
// location, so that every rule describes the same thing in the same way.
type Target interface {
	// Locate returns context.Canceled or context.DeadlineExceeded when it was
	// stopped before it had read everything, because half the content would give
	// another ID. That may be ctx or a time limit of the reader itself. A place
	// that cannot be established is no error but an OnUnknown location.
	Locate(ctx context.Context) (Location, Identity, error)
}

// Identity recognises a target in this file and in later versions of it.
type Identity struct {
	// Type is the kind of thing, such as the structure type "Figure". Only an
	// element may leave it empty, because a structure type can be an empty name.
	// Its place may be OnUnknown.
	Type string
	// Content is what the target holds, such as its text and image digests. It
	// must not depend on object numbers, pages, the place on a page or attributes.
	// A target whose content does not tell it from others adds what is before it in
	// the document.
	Content string
	// N is the 1-based position among all things in the document with the same
	// type and content. Counting only things with a finding would be wrong:
	// after the first is fixed, the second would take over its identity.
	N int
	// MayMove says that type and content alone do not tell the target from every other
	// thing, that some content is unread or not only its own, or that the place is not
	// known. See Finding.IDMayMove.
	MayMove bool
}

type fixedTarget struct {
	location Location
	identity Identity
}

func (t fixedTarget) Locate(context.Context) (Location, Identity, error) {
	return t.location, t.identity, nil
}

// DocumentTarget is the document as a whole.
func DocumentTarget() Target {
	return fixedTarget{
		location: Location{On: OnDocument},
		identity: Identity{Type: string(OnDocument), N: 1},
	}
}

// PageTarget is the page with this number, counted from 1. An edit can give the
// number to another page.
func PageTarget(number int) Target {
	return fixedTarget{
		location: Location{On: OnPage, Page: number},
		identity: Identity{Type: string(OnPage), N: number, MayMove: true},
	}
}

// UnknownTarget is something whose place could not be established. Why is the
// kebab-case reason and the only thing that tells two unknown targets apart, so
// a rule reports one finding per code and reason.
func UnknownTarget(why string) Target {
	return fixedTarget{
		location: Location{On: OnUnknown, Why: why},
		identity: Identity{Type: string(OnUnknown), Content: why, N: 1, MayMove: true},
	}
}

// Complete fills the location and ID of every finding from its target, then
// validates the result.
//
// An error that is context.Canceled or context.DeadlineExceeded means that the
// work was stopped. It is not a rule error. Any other error is a mistake in the
// rule, for example two findings with the same ID, and must be reported as a
// rule error.
//
// After any error no finding has a location or ID, so a result with findings
// does not pass Validate. The caller may still use what the rule wrote itself:
// the outcome, the counts, and the outcome, code, message and facts of each
// finding. A failure in there still counts.
func (r *Result) Complete(ctx context.Context) error {
	err := r.locate(ctx)
	if err == nil {
		err = r.Validate()
	}
	if err != nil {
		for i := range r.Findings {
			f := &r.Findings[i]
			f.Location, f.ID, f.IDMayMove = Location{}, "", false
		}
	}
	return err
}

func (r *Result) locate(ctx context.Context) error {
	for i := range r.Findings {
		f := &r.Findings[i]
		if f.Target == nil {
			return fmt.Errorf("rule: result %s: finding %d: no target", r.RuleID, i)
		}
		location, identity, err := f.Target.Locate(ctx)
		if err == nil {
			// The target may not have noticed the stop.
			err = ctx.Err()
		}
		if err == nil {
			err = identity.validate(location.On)
		}
		if err != nil {
			return fmt.Errorf("rule: result %s: finding %d: %w", r.RuleID, i, err)
		}
		f.Location, f.ID = location, findingID(f.RuleID, f.Code, location.On, identity)
		f.IDMayMove = identity.MayMove
	}
	return nil
}

func (i Identity) validate(on Place) error {
	if i.Type == "" && on != OnElement && on != OnUnknown {
		return errors.New("target identity has no type")
	}
	if i.N < 1 {
		return errors.New("target identity is not counted from 1")
	}
	return nil
}

// findingID is the start of a digest over the rule, the cause, the kind of place
// and the identity. The place keeps a Link element and a Link annotation apart.
//
// It survives renumbered objects, edits elsewhere and most repairs of other
// findings. When the content is unique, it survives a move to another page or
// parent too.
//
// It does not survive changed text, an image with another size or other data, another
// structure type or kind of place, or a renamed rule or code. The data is not the
// picture that a reader sees: the same picture encoded again can change the ID, and
// another mask or Decode entry does not. An element that is empty or equal to another
// one is recognised by the text before it, so an edit of that text changes its ID, and
// so does one more or less of the equal elements near it, or a move past such a text. An
// edit can also give the ID to a different element, so MayMove is set then, see
// Finding.IDMayMove. The structure path helps to match what is left over.
func findingID(ruleID, code string, on Place, identity Identity) string {
	h := sha256.New()
	// The length in front of each part keeps "a"+"bc" apart from "ab"+"c".
	for _, part := range []string{ruleID, code, string(on), identity.Type, identity.Content} {
		fmt.Fprintf(h, "%d:", len(part))
		io.WriteString(h, part)
	}
	fmt.Fprintf(h, "%d", identity.N)
	return hex.EncodeToString(h.Sum(nil)[:6])
}
