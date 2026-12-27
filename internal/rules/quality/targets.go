// Package quality checks practical PDF accessibility quality rules.
// Quality rules never change the conformance verdict or default exit code,
// and emit warnings (never failures) for quality findings.
package quality

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// finiteBBox returns a normalized copy of b when all four coordinates are
// finite, or nil otherwise so Location.BBox never carries NaN or Inf into JSON.
func finiteBBox(b [4]float64) *[4]float64 {
	for _, v := range b {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
	}
	out := [4]float64{
		min(b[0], b[2]),
		min(b[1], b[3]),
		max(b[0], b[2]),
		max(b[1], b[3]),
	}
	return &out
}

// pageRegionTarget locates a quality finding on a specific page and bounding
// box when no structure element owns the content (for example, an Artifact or
// an unlinked marked-content sequence). Identity never embeds raw PDF text.
type pageRegionTarget struct {
	page     int
	kind     string
	seqIndex int
	bbox     [4]float64
	mcid     int
	hasMCID  bool
	excerpt  string
}

func (t pageRegionTarget) Locate(context.Context) (rule.Location, rule.Identity, error) {
	loc := rule.Location{
		On:   rule.OnPage,
		Page: t.page,
		BBox: finiteBBox(t.bbox),
		Text: t.excerpt,
	}
	if t.hasMCID {
		loc.MCIDs = []int{t.mcid}
	}
	id := rule.Identity{
		Type:    t.kind,
		Content: fmt.Sprintf("page-%d-seq-%d", t.page, t.seqIndex),
		N:       1,
		MayMove: true,
	}
	return loc, id, nil
}

// elementRegionTarget locates a quality finding on an owning structure element
// while attaching the exact page, bounding box, and page-stream MCID of the
// marked-content sequence. Identity stays free of raw PDF text and stays unique
// even when one element owns multiple sequences on the same page.
type elementRegionTarget struct {
	elem     *facts.Element
	page     int
	seqIndex int
	bbox     [4]float64
	mcid     int
	hasMCID  bool
	excerpt  string
}

func (t elementRegionTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	loc, id, err := t.elem.Locate(ctx)
	if err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	loc.On = rule.OnElement
	loc.Why = ""
	loc.Page = t.page
	loc.BBox = finiteBBox(t.bbox)
	if t.hasMCID {
		loc.MCIDs = []int{t.mcid}
		loc.MCIDsTruncated = false
	} else {
		loc.MCIDs = nil
		loc.MCIDsTruncated = false
	}
	if t.excerpt != "" {
		loc.Text = t.excerpt
	}
	id.Content = fmt.Sprintf("%s#p%d-s%d", id.Content, t.page, t.seqIndex)
	id.MayMove = true
	return loc, id, nil
}

// sanitizeExcerpt returns a short, valid UTF-8, control-free excerpt suitable
// for Location.Text (which -no-text removes automatically).
func sanitizeExcerpt(text string) string {
	var b strings.Builder
	runes := 0
	inSpace := true
	for _, r := range text {
		if r == utf8.RuneError || unicode.IsControl(r) {
			continue
		}
		if unicode.IsSpace(r) {
			if !inSpace && runes < rule.MaxLocationText {
				b.WriteByte(' ')
				runes++
				inSpace = true
			}
			continue
		}
		if runes >= rule.MaxLocationText {
			break
		}
		b.WriteRune(r)
		runes++
		inSpace = false
	}
	s := strings.TrimRight(b.String(), " ")
	if s == "" || strings.Trim(s, " \ufffd") == "" {
		return ""
	}
	return s
}

// finishQuality sets the final rule outcome for a quality rule. Quality rules
// never emit OutcomeFail: warnings take precedence over undecided findings,
// undecided over pass, and zero counts with no findings yield not_applicable.
func finishQuality(r *rule.Result) rule.Result {
	hasUndecided := r.Dropped[rule.OutcomeUndecided] > 0
	if !hasUndecided {
		for _, f := range r.Findings {
			if f.Outcome == rule.OutcomeUndecided {
				hasUndecided = true
				break
			}
		}
	}
	switch {
	case r.Counts.Warned > 0:
		r.Outcome = rule.OutcomeWarn
	case hasUndecided:
		r.Outcome = rule.OutcomeUndecided
	case r.Counts.Passed > 0:
		r.Outcome = rule.OutcomePass
	default:
		r.Outcome = rule.OutcomeNotApplicable
	}
	return *r
}

const maxQualityDoubts = 100

// doubtTracker deduplicates and caps undecided findings so a damaged file
// cannot trigger duplicate finding IDs or blow up memory.
type doubtTracker struct {
	seen  map[doubtKey]bool
	count int
}

type doubtKey struct {
	page int
	code string
}

func (d *doubtTracker) addPage(r *rule.Result, page int, code, message string) {
	if d.seen == nil {
		d.seen = map[doubtKey]bool{}
	}
	k := doubtKey{page: page, code: code}
	if d.seen[k] {
		return
	}
	d.seen[k] = true
	if d.count >= maxQualityDoubts {
		r.Drop(rule.OutcomeUndecided, 1)
		return
	}
	d.count++
	target := rule.DocumentTarget()
	if page > 0 {
		target = rule.PageTarget(page)
	}
	r.Findings = append(r.Findings, rule.Finding{
		RuleID:  r.RuleID,
		Outcome: rule.OutcomeUndecided,
		Code:    code,
		Message: message,
		Target:  target,
	})
}

func (d *doubtTracker) addDoc(r *rule.Result, code, message string) {
	d.addPage(r, 0, code, message)
}
