package quality

import (
	"cmp"
	"context"
	"strings"
	"unicode"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// whitespaceCheckedRoles is the set of 19 text-bearing standard structure roles
// checked by tagged-text-not-only-whitespace.
var whitespaceCheckedRoles = []string{
	"H", "H1", "H2", "H3", "H4", "H5", "H6",
	"P", "Lbl", "Quote", "Note", "Reference", "BibEntry", "Code",
	"Annot", "L", "Table", "Caption", "BlockQuote",
}

// BodyTextNotArtifact checks whether Artifact marked-content sequences contain
// text with Unicode letters inside the page body area (the visible page box
// inset by 15% from top and bottom). Artifact text covered by a Figure element
// with alternative text on the same page is exempt and counts as passed.
// uacheck excludes the outer bands to avoid flagging running headers and footers as body text.
func BodyTextNotArtifact(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	geo, err := doc.ContentGeometry(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	tree, err := doc.Tree(ctx)
	if err != nil {
		return rule.Result{}, err
	}

	res := rule.Result{RuleID: "body-text-not-artifact"}
	var doubts doubtTracker

	if geo.PageTreeWhy != "" {
		doubts.addDoc(&res, geo.PageTreeWhy, "The page tree is incomplete or unreadable, so some pages could not be checked for artifacted body text.")
	}

	// Collect non-hidden Figure elements with Alt text (or unknown Alt) by page.
	type figureRecord struct {
		elem *facts.Element
	}
	figuresByPage := map[int][]figureRecord{}
	unknownAltFiguresByPage := map[int]string{}
	for _, e := range tree.Elements {
		if e.Hidden() || e.Type != "Figure" {
			continue
		}
		switch rules.Text(e.Alt) {
		case facts.Absent:
			continue
		case facts.Unknown:
			page := geo.ElementFirstPage(e)
			if page >= 1 {
				unknownAltFiguresByPage[page] = cmp.Or(unknownAltFiguresByPage[page], cmp.Or(e.Alt.Why, facts.WhyUnreadable))
			}
			continue
		case facts.Present:
			page := geo.ElementFirstPage(e)
			if page >= 1 {
				figuresByPage[page] = append(figuresByPage[page], figureRecord{elem: e})
			}
		}
	}

	for _, pg := range geo.Pages {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if pg.BoxWhy != "" {
			doubts.addPage(&res, pg.Page, pg.BoxWhy, "The visible area of this page could not be determined, so artifacted body text could not be checked here.")
			continue
		}
		if pg.ContentWhy != "" {
			doubts.addPage(&res, pg.Page, pg.ContentWhy, "The content of this page could not be fully read, so some artifacted body text may have been missed.")
		}
		body := pg.VisibleBox.BodyArea()

		// Lazily compute Figure bounding boxes on this page only if an artifact
		// candidate appears on the page.
		var figureBoxes []facts.Rect
		var figureBoxWhy string
		figuresLoaded := false
		loadFigures := func() error {
			if figuresLoaded {
				return nil
			}
			figuresLoaded = true
			for _, rec := range figuresByPage[pg.Page] {
				box, why, err := geo.ElementBox(ctx, rec.elem, pg.Page)
				if err != nil {
					return err
				}
				if why != "" {
					figureBoxWhy = cmp.Or(figureBoxWhy, why)
					continue
				}
				if box != nil {
					figureBoxes = append(figureBoxes, *box)
				}
			}
			return nil
		}

		for _, seq := range pg.Sequences {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			if !seq.UnderArtifact {
				continue
			}
			var hasBodyLetter bool
			var bodyBox facts.Rect
			var bodyText strings.Builder
			var seqUndecidedWhy string

			// Inspect direct text runs of this Artifact sequence; nested sequences
			// are visited separately in pg.Sequences so no run is double-counted.
			for _, item := range seq.Items {
				if item.Kind != facts.ItemTextRun {
					continue
				}
				if item.TextWhy != "" {
					if item.Box == nil || item.Box.Overlaps(body) {
						seqUndecidedWhy = cmp.Or(seqUndecidedWhy, item.TextWhy)
					}
				}
				if item.BoxWhy != "" {
					if hasLetter(item.Text) || item.TextWhy != "" {
						seqUndecidedWhy = cmp.Or(seqUndecidedWhy, item.BoxWhy)
					}
				}
				if item.Box != nil && hasLetter(item.Text) && item.Box.Overlaps(body) {
					if !hasBodyLetter {
						bodyBox = *item.Box
						hasBodyLetter = true
					} else {
						bodyBox = bodyBox.Union(*item.Box)
					}
					if bodyText.Len() < 4*rule.MaxLocationText {
						if bodyText.Len() > 0 {
							bodyText.WriteByte(' ')
						}
						bodyText.WriteString(item.Text)
					}
				}
			}

			if !hasBodyLetter {
				if seqUndecidedWhy != "" {
					doubts.addPage(&res, pg.Page, seqUndecidedWhy, "Some artifact text or its position on this page could not be determined.")
				}
				continue
			}

			// Check Figure-with-Alt exemption against the enclosing Artifact box.
			checkBox := bodyBox
			if seq.Box != nil {
				checkBox = *seq.Box
			}
			if err := loadFigures(); err != nil {
				return rule.Result{}, err
			}
			exempt := false
			for _, fb := range figureBoxes {
				if fb.Overlaps(checkBox) {
					exempt = true
					break
				}
			}
			if exempt {
				res.Counts.Passed++
				continue
			}
			if why := cmp.Or(unknownAltFiguresByPage[pg.Page], figureBoxWhy); why != "" {
				doubts.addPage(&res, pg.Page, why, "A figure on this page could not be fully read, so uacheck cannot confirm whether it covers this artifact text.")
				continue
			}

			res.Counts.Warned++
			res.Findings = append(res.Findings, rule.Finding{
				RuleID:  res.RuleID,
				Outcome: rule.OutcomeWarn,
				Code:    "artifact-body-text",
				Message: "Text in the body area of this page is marked as an artifact, so assistive technology skips it.",
				Target: pageRegionTarget{
					page:     pg.Page,
					kind:     "artifact",
					seqIndex: seq.SeqIndex,
					bbox:     bodyBox.BBox(),
					excerpt:  sanitizeExcerpt(bodyText.String()),
				},
			})
		}
	}

	return finishQuality(&res), tree.Err()
}

// TaggedContentStaysOnPage checks that tagged (non-Artifact, MCID-associated)
// painted content overlaps the visible area of its page (CropBox clipped to
// MediaBox).
func TaggedContentStaysOnPage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	geo, err := doc.ContentGeometry(ctx)
	if err != nil {
		return rule.Result{}, err
	}

	res := rule.Result{RuleID: "tagged-content-stays-on-page"}
	var doubts doubtTracker

	if geo.PageTreeWhy != "" {
		doubts.addDoc(&res, geo.PageTreeWhy, "The page tree is incomplete or unreadable, so some pages could not be checked for off-page tagged content.")
	}

	for _, pg := range geo.Pages {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if pg.BoxWhy != "" {
			doubts.addPage(&res, pg.Page, pg.BoxWhy, "The visible area of this page could not be determined, so tagged content positions could not be checked here.")
			continue
		}
		if pg.ContentWhy != "" {
			doubts.addPage(&res, pg.Page, pg.ContentWhy, "The content of this page could not be fully read, so some off-page tagged content may have been missed.")
		}
		visible := *pg.VisibleBox

		for _, seq := range pg.Sequences {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			if seq.UnderArtifact || !seq.HasMCID {
				continue
			}
			if seq.OwnerState == facts.Absent && seq.HasEnclosingMCID() {
				continue
			}
			if seq.HasSameOwnerEnclosingMCID() {
				continue
			}
			if seq.OwnBoxWhy != "" {
				doubts.addPage(&res, pg.Page, seq.OwnBoxWhy, "The bounding box of some tagged content on this page could not be determined.")
				continue
			}
			if seq.OwnBox == nil {
				continue
			}
			if seq.OwnBox.Overlaps(visible) {
				res.Counts.Passed++
				continue
			}
			// Completely outside the visible page box. Skip invisible whitespace-only
			// text when no non-text visual content is painted.
			if !seq.OwnHasVisualNonText {
				if seq.OwnTextWhy != "" {
					doubts.addPage(&res, pg.Page, seq.OwnTextWhy, "Tagged content outside this page could not be decoded, so uacheck cannot confirm whether it holds visible text.")
					continue
				}
				if !seq.OwnHasNonWS {
					continue
				}
			}

			var target rule.Target
			excerpt := sanitizeExcerpt(seq.OwnText)
			if seq.Owner != nil {
				target = elementRegionTarget{
					elem:     seq.Owner,
					page:     pg.Page,
					seqIndex: seq.SeqIndex,
					bbox:     seq.OwnBox.BBox(),
					mcid:     seq.MCID,
					hasMCID:  seq.Stream == nil,
					excerpt:  excerpt,
				}
			} else {
				target = pageRegionTarget{
					page:     pg.Page,
					kind:     "tagged-content",
					seqIndex: seq.SeqIndex,
					bbox:     seq.OwnBox.BBox(),
					mcid:     seq.MCID,
					hasMCID:  seq.Stream == nil,
					excerpt:  excerpt,
				}
			}

			res.Counts.Warned++
			res.Findings = append(res.Findings, rule.Finding{
				RuleID:  res.RuleID,
				Outcome: rule.OutcomeWarn,
				Code:    "content-outside-page",
				Message: "Tagged content lies completely outside the visible area of this page.",
				Target:  target,
			})
		}
	}

	return finishQuality(&res), nil
}

// TaggedTextNotOnlyWhitespace checks that visited text-bearing structure
// elements (skipping Private subtrees) contain readable text, alternative or
// replacement text, or visual content rather than being empty or holding only
// whitespace.
func TaggedTextNotOnlyWhitespace(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "tagged-text-not-only-whitespace", rules.Alone, rules.OfType(whitespaceCheckedRoles...))
	if err != nil {
		return rule.Result{}, err
	}
	geo, err := doc.ContentGeometry(ctx)
	if err != nil {
		return rule.Result{}, err
	}

	tree, err := doc.Tree(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	// Record losing tree gaps that c.Done() will emit on the same element with
	// the same reason code so we never emit duplicate finding IDs.
	type elemGapKey struct {
		elem *facts.Element
		code string
	}
	doneWillEmit := map[elemGapKey]bool{}
	for _, gap := range tree.Gaps() {
		if gap.Loses && gap.Element != nil && gap.Element.Type != "Private" && !gap.Element.Hidden() {
			doneWillEmit[elemGapKey{elem: gap.Element, code: gap.Reason}] = true
		}
	}

	nonWSMemo := map[*facts.Element]nonWSResult{}
	visualMemo := map[*facts.Element]nonWSResult{}
	for _, e := range c.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		res := elementHasNonWhitespace(e, geo, map[*facts.Element]bool{}, nonWSMemo, visualMemo)
		switch {
		case res.hasContent:
			c.Pass()
		case res.why != "":
			if !doneWillEmit[elemGapKey{elem: e, code: res.why}] {
				c.Undecided(e, res.why, "The content of this element could not be fully read, so uacheck cannot confirm whether it holds more than whitespace.")
			}
		default:
			c.Warn(e, "whitespace-only-tag", "This text-bearing structure element is empty or holds only whitespace.")
		}
	}
	return c.Done()
}

type nonWSResult struct {
	hasContent bool
	why        string
}

func elementHasNonWhitespace(
	e *facts.Element,
	geo *facts.ContentGeometry,
	visiting map[*facts.Element]bool,
	memo map[*facts.Element]nonWSResult,
	visualMemo map[*facts.Element]nonWSResult,
) nonWSResult {
	if e == nil || visiting[e] {
		return nonWSResult{}
	}
	if cached, ok := memo[e]; ok {
		return cached
	}
	visiting[e] = true
	defer delete(visiting, e)

	ret := func(r nonWSResult) nonWSResult {
		memo[e] = r
		return r
	}

	// Alternative text (Alt) supplies readable text for the element.
	altWhy := ""
	switch rules.Text(e.Alt) {
	case facts.Present:
		return ret(nonWSResult{hasContent: true})
	case facts.Unknown:
		altWhy = cmp.Or(e.Alt.Why, facts.WhyUnreadable)
	}

	// ActualText replaces the element's text content (ISO 32000-1, 14.9.4).
	actualState := rules.Text(e.ActualText)
	if actualState == facts.Present {
		return ret(nonWSResult{hasContent: true})
	}
	if e.ActualText.State == facts.Present {
		// Present undecodable, empty, or whitespace-only ActualText replaces
		// descendant text unless the element carries non-text visual content.
		vis := elementHasVisualNonText(e, geo, map[*facts.Element]bool{}, visualMemo)
		if vis.hasContent {
			return ret(nonWSResult{hasContent: true})
		}
		if actualState == facts.Unknown {
			return ret(nonWSResult{why: cmp.Or(e.ActualText.Why, facts.WhyUnreadable)})
		}
		if vis.why != "" {
			return ret(nonWSResult{why: vis.why})
		}
		if altWhy != "" {
			return ret(nonWSResult{why: altWhy})
		}
		return ret(nonWSResult{})
	}

	unknownWhy := altWhy
	if actualState == facts.Unknown {
		unknownWhy = cmp.Or(unknownWhy, cmp.Or(e.ActualText.Why, facts.WhyUnreadable))
	}

	for _, item := range e.Content {
		switch item.Kind {
		case facts.Annotation, facts.XObject:
			return ret(nonWSResult{hasContent: true})
		case facts.OtherObject:
			if e.DroppedContent() != nil {
				unknownWhy = cmp.Or(unknownWhy, facts.WhyUnreadable)
			} else {
				return ret(nonWSResult{hasContent: true})
			}
		case facts.MarkedContent:
			if item.Page == 0 {
				unknownWhy = cmp.Or(unknownWhy, cmp.Or(geo.PageTreeWhy, facts.WhyPageMissing))
				continue
			}
			pg := geo.Page(item.Page)
			if pg == nil {
				unknownWhy = cmp.Or(unknownWhy, cmp.Or(geo.PageTreeWhy, facts.WhyPageTreeIncomplete))
				continue
			}
			seqs := geo.SequencesFor(item.Page, item.Stream, item.MCID)
			if len(seqs) == 0 {
				seqs = geo.OwnedFormSequencesFor(item.Page, e, item.MCID)
			}
			if len(seqs) == 0 {
				if pg.ContentWhy != "" || pg.Truncated {
					unknownWhy = cmp.Or(unknownWhy, cmp.Or(pg.ContentWhy, facts.WhyPageContentLimit))
				} else if pg.UnknownFormOwnerWhy != "" {
					unknownWhy = cmp.Or(unknownWhy, pg.UnknownFormOwnerWhy)
				}
				continue
			}
			for _, seq := range seqs {
				if rules.Text(seq.Alt) == facts.Present || rules.Text(seq.ActualText) == facts.Present {
					return ret(nonWSResult{hasContent: true})
				}
				if seq.HasVisualNonText {
					return ret(nonWSResult{hasContent: true})
				}
				if seq.MarkedTextWhy != "" {
					unknownWhy = cmp.Or(unknownWhy, seq.MarkedTextWhy)
				} else if seq.MarkedHasReadableNonWS {
					return ret(nonWSResult{hasContent: true})
				}
				if rules.Text(seq.Alt) == facts.Unknown {
					unknownWhy = cmp.Or(unknownWhy, cmp.Or(seq.Alt.Why, facts.WhyUnreadable))
				}
				if rules.Text(seq.ActualText) == facts.Unknown {
					unknownWhy = cmp.Or(unknownWhy, cmp.Or(seq.ActualText.Why, facts.WhyUnreadable))
				}
				if !seq.Closed || pg.ContentWhy != "" || pg.Truncated {
					unknownWhy = cmp.Or(unknownWhy, cmp.Or(pg.ContentWhy, facts.WhyPageContentUnread))
				}
			}
		}
	}

	for _, child := range e.Children {
		if child.Type == "Private" {
			continue
		}
		if child.TypeUnknown() {
			unknownWhy = cmp.Or(unknownWhy, child.TypeWhy)
		}
		childRes := elementHasNonWhitespace(child, geo, visiting, memo, visualMemo)
		if childRes.hasContent {
			return ret(nonWSResult{hasContent: true})
		}
		if childRes.why != "" {
			unknownWhy = cmp.Or(unknownWhy, childRes.why)
		}
	}

	if !e.ChildrenKnown() || e.DroppedContent() != nil || e.Gap() != nil {
		why := facts.WhyUnreadable
		if gap := e.Gap(); gap != nil && gap.Reason != "" {
			why = gap.Reason
		}
		unknownWhy = cmp.Or(unknownWhy, why)
	}
	return ret(nonWSResult{why: unknownWhy})
}

func elementHasVisualNonText(
	e *facts.Element,
	geo *facts.ContentGeometry,
	visiting map[*facts.Element]bool,
	memo map[*facts.Element]nonWSResult,
) nonWSResult {
	if e == nil || visiting[e] {
		return nonWSResult{}
	}
	if cached, ok := memo[e]; ok {
		return cached
	}
	visiting[e] = true
	defer delete(visiting, e)

	ret := func(r nonWSResult) nonWSResult {
		memo[e] = r
		return r
	}

	unknownWhy := ""
	for _, item := range e.Content {
		switch item.Kind {
		case facts.Annotation, facts.XObject:
			return ret(nonWSResult{hasContent: true})
		case facts.OtherObject:
			if e.DroppedContent() != nil {
				unknownWhy = cmp.Or(unknownWhy, facts.WhyUnreadable)
			} else {
				return ret(nonWSResult{hasContent: true})
			}
		case facts.MarkedContent:
			if item.Page == 0 {
				unknownWhy = cmp.Or(unknownWhy, cmp.Or(geo.PageTreeWhy, facts.WhyPageMissing))
				continue
			}
			pg := geo.Page(item.Page)
			if pg == nil {
				unknownWhy = cmp.Or(unknownWhy, cmp.Or(geo.PageTreeWhy, facts.WhyPageTreeIncomplete))
				continue
			}
			seqs := geo.SequencesFor(item.Page, item.Stream, item.MCID)
			if len(seqs) == 0 {
				seqs = geo.OwnedFormSequencesFor(item.Page, e, item.MCID)
			}
			if len(seqs) == 0 {
				if pg.ContentWhy != "" || pg.Truncated {
					unknownWhy = cmp.Or(unknownWhy, cmp.Or(pg.ContentWhy, facts.WhyPageContentLimit))
				} else if pg.UnknownFormOwnerWhy != "" {
					unknownWhy = cmp.Or(unknownWhy, pg.UnknownFormOwnerWhy)
				}
				continue
			}
			for _, seq := range seqs {
				if seq.HasVisualNonText {
					return ret(nonWSResult{hasContent: true})
				}
				if !seq.Closed || pg.ContentWhy != "" || pg.Truncated {
					unknownWhy = cmp.Or(unknownWhy, cmp.Or(pg.ContentWhy, facts.WhyPageContentUnread))
				}
			}
		}
	}
	for _, child := range e.Children {
		if child.Type == "Private" {
			continue
		}
		if child.TypeUnknown() {
			unknownWhy = cmp.Or(unknownWhy, child.TypeWhy)
		}
		childRes := elementHasVisualNonText(child, geo, visiting, memo)
		if childRes.hasContent {
			return ret(nonWSResult{hasContent: true})
		}
		if childRes.why != "" {
			unknownWhy = cmp.Or(unknownWhy, childRes.why)
		}
	}
	if !e.ChildrenKnown() || e.DroppedContent() != nil || e.Gap() != nil {
		why := facts.WhyUnreadable
		if gap := e.Gap(); gap != nil && gap.Reason != "" {
			why = gap.Reason
		}
		unknownWhy = cmp.Or(unknownWhy, why)
	}
	return ret(nonWSResult{why: unknownWhy})
}

func hasLetter(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}
