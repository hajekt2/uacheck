package structure

import (
	"context"
	"fmt"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

const (
	ruleContentTaggedOrArtifact = "content-tagged-or-artifact"
	ruleTaggedContentNotArt     = "tagged-content-not-artifact"
	ruleArtifactContentNotTag   = "artifact-content-not-tagged"
	ruleMarkedContentLegalPos   = "marked-content-sits-legal-position"
)

// ContentTaggedOrArtifact checks ISO 14289-1:2014, 7.1 (Matterhorn 01-005):
// every piece of real content (text-showing, painted path, image, inline image,
// or shading operator) in a page content stream or invoked Form XObject must
// belong to the structure tree or be enclosed in an Artifact marked-content
// sequence. Content belongs to the structure tree when an element refers to it
// (ISO 32000-1, 14.7.4). An entry in the parent tree alone is not enough, but only
// content that can be seen counts then.
func ContentTaggedOrArtifact(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	cm, err := doc.ContentMarking(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	res := rule.Result{
		RuleID: ruleContentTaggedOrArtifact,
		Counts: rule.Counts{Passed: cm.LeavesPassed, Failed: cm.LeavesFailed},
	}
	for _, item := range cm.Untagged {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		observed := map[string]any{
			"kind":  string(item.Kind),
			"items": item.Count,
		}
		if item.FormRef != nil {
			observed["in_form"] = true
		}
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  ruleContentTaggedOrArtifact,
			Outcome: rule.OutcomeFail,
			Code:    untaggedCode(item.Kind),
			Message: untaggedMessage(item),
			Facts:   observed,
			Target: pageMarkingTarget{
				page:    item.Page,
				formRef: item.FormRef,
				formOrd: item.FormOrdinal,
				kind:    string(item.Kind),
			},
		})
	}
	if cm.UntaggedDropped > 0 {
		res.Drop(rule.OutcomeFail, cm.UntaggedDropped)
	}
	const concern = "whether all content is tagged or marked as an artifact"
	appendMarkingGaps(&res, cm.UntaggedGaps, cm.UntaggedGapDrops, concern)

	unlisted, gaps, err := doc.UnlistedText(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	for _, item := range unlisted {
		res.Counts.Failed += item.Count
		res.Counts.Passed = max(0, res.Counts.Passed-item.Count) // its entry in the parent tree let it pass
		observed := map[string]any{"items": item.Count, "mcids": item.MCIDs}
		place := fmt.Sprintf("page %d", item.Page)
		if item.FormRef != nil {
			observed["in_form"] = true
			place = "a Form XObject on " + place
		}
		subject, them, it := "A visible text on "+place+" is", "it", "identifier"
		if item.Count > 1 {
			subject, them, it = fmt.Sprintf("%d visible texts on %s are", item.Count, place), "them", "identifiers"
		}
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  ruleContentTaggedOrArtifact,
			Outcome: rule.OutcomeFail,
			Code:    "text-not-in-structure-tree",
			Message: fmt.Sprintf("%s marked for the structure tree, but no structure element refers to %s, so assistive technology does not read %s. Add the marked-content %s to the K entry of the element where the content belongs, or mark the content as an artifact if it is not meant to be read.", subject, them, them, it),
			Facts:   observed,
			Target:  pageMarkingTarget{page: item.Page, formRef: item.FormRef, formOrd: item.FormOrdinal, kind: "unlisted-text"},
		})
	}
	// Whether a page could be read is said once.
	said := map[facts.ContentMarkingGap]bool{}
	for _, g := range cm.UntaggedGaps {
		said[facts.ContentMarkingGap{Page: g.Page, Why: g.Why}] = true
	}
	appendMarkingGaps(&res, slices.DeleteFunc(gaps, func(g facts.ContentMarkingGap) bool {
		return said[facts.ContentMarkingGap{Page: g.Page, Why: g.Why}]
	}), 0, concern)
	return finishMarkingResult(res), nil
}

// TaggedContentNotArtifact checks ISO 14289-1:2014, 7.1 (Matterhorn 01-003):
// an Artifact marked-content sequence shall not be nested inside a tagged
// marked-content sequence (or itself be associated with a structure element).
func TaggedContentNotArtifact(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	cm, err := doc.ContentMarking(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	res := rule.Result{
		RuleID: ruleTaggedContentNotArt,
		Counts: rule.Counts{Passed: cm.ArtifactsPassed, Failed: cm.ArtifactsFailed},
	}
	var byRef map[pdf.Ref]*facts.Element
	if len(cm.ArtifactsInTagged) > 0 {
		byRef, err = elementsByRef(ctx, doc)
		if err != nil {
			return rule.Result{}, err
		}
	}
	for i, item := range cm.ArtifactsInTagged {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		code := "artifact-in-tagged-content"
		msg := artifactInTaggedMessage(item)
		observed := map[string]any{"items": item.Count}
		if item.InForm {
			observed["in_form"] = true
		}
		if item.SelfAssociated {
			code = "artifact-tagged-as-content"
			observed["self_associated"] = true
		}
		var elem *facts.Element
		if item.OwnerElemRef != nil {
			elem = byRef[*item.OwnerElemRef]
		}
		objRef := item.OwnerElemRef
		if objRef == nil {
			objRef = item.FormRef
		}
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  ruleTaggedContentNotArt,
			Outcome: rule.OutcomeFail,
			Code:    code,
			Message: msg,
			Facts:   observed,
			Target: nestedMarkingTarget{
				page:    item.Page,
				formOrd: item.FormOrdinal,
				elem:    elem,
				objRef:  objRef,
				mcid:    item.OwnerMCID,
				seq:     i + 1,
			},
		})
	}
	if cm.ArtifactsInTaggedDropped > 0 {
		res.Drop(rule.OutcomeFail, cm.ArtifactsInTaggedDropped)
	}
	appendMarkingGaps(&res, cm.ArtifactInTaggedGaps, cm.ArtifactInTaggedGapDrops, "whether any artifact is nested inside tagged content")
	return finishMarkingResult(res), nil
}

// ArtifactContentNotTagged checks ISO 14289-1:2014, 7.1 (Matterhorn 01-004):
// tagged content (a marked-content sequence or XObject associated with a
// structure element) shall not be nested inside an Artifact marked-content
// sequence (or itself be marked Artifact).
func ArtifactContentNotTagged(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	cm, err := doc.ContentMarking(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	res := rule.Result{
		RuleID: ruleArtifactContentNotTag,
		Counts: rule.Counts{Passed: cm.TaggedPassed, Failed: cm.TaggedFailed},
	}
	var byRef map[pdf.Ref]*facts.Element
	if len(cm.TaggedInArtifact) > 0 {
		byRef, err = elementsByRef(ctx, doc)
		if err != nil {
			return rule.Result{}, err
		}
	}
	for i, item := range cm.TaggedInArtifact {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		code := "tagged-content-in-artifact"
		observed := map[string]any{"items": item.Count}
		if item.InForm {
			observed["in_form"] = true
		}
		if item.SelfArtifact {
			code = "artifact-tagged-as-content"
			observed["self_artifact"] = true
		} else if item.IsXObject {
			code = "tagged-xobject-in-artifact"
			observed["is_xobject"] = true
		}
		var elem *facts.Element
		if item.ElemRef != nil {
			elem = byRef[*item.ElemRef]
		}
		objRef := item.ElemRef
		if objRef == nil {
			objRef = item.XObjectRef
		}
		if objRef == nil {
			objRef = item.FormRef
		}
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  ruleArtifactContentNotTag,
			Outcome: rule.OutcomeFail,
			Code:    code,
			Message: taggedInArtifactMessage(item),
			Facts:   observed,
			Target: nestedMarkingTarget{
				page:    item.Page,
				formOrd: item.FormOrdinal,
				elem:    elem,
				objRef:  objRef,
				mcid:    item.MCID,
				seq:     i + 1,
			},
		})
	}
	if cm.TaggedInArtifactDropped > 0 {
		res.Drop(rule.OutcomeFail, cm.TaggedInArtifactDropped)
	}
	appendMarkingGaps(&res, cm.TaggedInArtifactGaps, cm.TaggedInArtifactGapDrops, "whether any tagged content sits inside an artifact")
	return finishMarkingResult(res), nil
}

var (
	structuralContainerTypes = map[string]bool{
		"Table": true, "THead": true, "TBody": true, "TFoot": true, "TR": true, "L": true, "TOC": true,
	}
	groupingContainerTypes = map[string]bool{
		"Document": true, "Part": true, "Art": true, "Sect": true, "Div": true,
	}
)

// MarkedContentInLegalPosition is a quality rule that advises against attaching
// marked page content directly to structural containers (Table, THead, TBody,
// TFoot, TR, L, TOC) or grouping containers (Document, Part, Art, Sect, Div)
// instead of placing it in a child element that holds content. Because it is a
// quality rule, it emits warnings only and never affects the conformance
// verdict or default exit code.
func MarkedContentInLegalPosition(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, ruleMarkedContentLegalPos, rules.Alone, func(e *facts.Element) bool {
		return structuralContainerTypes[e.Type] || groupingContainerTypes[e.Type]
	})
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		mcCount := 0
		for _, item := range e.Content {
			if item.Kind == facts.MarkedContent {
				mcCount++
			}
		}
		if mcCount > 0 {
			code := "content-in-grouping-container"
			if structuralContainerTypes[e.Type] {
				code = "content-in-structural-container"
			}
			c.Warn(e, code, containerContentMessage(e.Type, mcCount))
			observed := map[string]any{
				"role":                 e.Type,
				"marked_content_items": mcCount,
			}
			if e.OriginalType != e.Type {
				setNameFact(observed, "original_type", e.OriginalType)
			}
			c.Observed(observed)
		}
		// Only direct marked content triggers this warning. Other containers leave the rule not_applicable.
		if dropped := e.DroppedContent(); dropped != nil {
			c.Undecided(dropped, "content-reference-unreadable", "This "+e.Type+" element has a damaged content reference that uacheck could not read, so uacheck could not tell whether it holds marked content directly.")
		}
	}
	return c.Done()
}

func elementsByRef(ctx context.Context, doc *facts.Document) (map[pdf.Ref]*facts.Element, error) {
	tree, err := doc.Tree(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[pdf.Ref]*facts.Element, len(tree.Elements))
	for _, e := range tree.Elements {
		if e.Ref != nil {
			m[*e.Ref] = e
		}
	}
	return m, nil
}

func finishMarkingResult(r rule.Result) rule.Result {
	switch {
	case r.Counts.Failed > 0:
		r.Outcome = rule.OutcomeFail
	case len(r.Findings) > 0 || r.Dropped[rule.OutcomeUndecided] > 0:
		r.Outcome = rule.OutcomeUndecided
	case r.Counts.Passed > 0:
		r.Outcome = rule.OutcomePass
	default:
		r.Outcome = rule.OutcomeNotApplicable
	}
	return r
}

func appendMarkingGaps(res *rule.Result, gaps []facts.ContentMarkingGap, dropped int, concern string) {
	for _, g := range gaps {
		var target rule.Target
		if g.Page == 0 {
			target = rule.DocumentTarget()
		} else {
			target = rule.PageTarget(g.Page)
		}
		msg := markingGapMessage(g, concern)
		var observed map[string]any
		if g.Later > 0 {
			observed = map[string]any{"later_pages": g.Later}
		}
		res.Findings = append(res.Findings, rule.Finding{
			RuleID:  res.RuleID,
			Outcome: rule.OutcomeUndecided,
			Code:    g.Why,
			Message: msg,
			Facts:   observed,
			Target:  target,
		})
	}
	if dropped > 0 {
		res.Drop(rule.OutcomeUndecided, dropped)
	}
}

func markingGapMessage(g facts.ContentMarkingGap, concern string) string {
	var msg string
	switch g.Why {
	case facts.WhyPageTreeIncomplete:
		msg = "The PDF page tree is incomplete or inconsistent, so uacheck could not check every page to determine " + concern + "."
	case facts.WhyContentLimit:
		if g.Page == 0 {
			msg = "The document exceeded uacheck's content inspection budget, so uacheck could not finish checking " + concern + "."
		} else {
			msg = fmt.Sprintf("Page %d exceeded uacheck's content inspection budget, so uacheck could not finish checking %s.", g.Page, concern)
		}
	case facts.WhyContentDecodeUnavailable:
		msg = fmt.Sprintf("A content stream on page %d could not be decoded with a supported filter, so uacheck could not determine %s.", g.Page, concern)
	case facts.WhyContentInvalid, facts.WhyMarkedUnclosed, facts.WhyMarkedUnderflow, facts.WhyInlineImageUnreadable:
		msg = fmt.Sprintf("Page %d contains malformed or unsupported content stream syntax, so uacheck could not determine %s.", g.Page, concern)
	case facts.WhyFormCycle:
		msg = fmt.Sprintf("A Form XObject referenced on page %d invokes itself recursively, so uacheck could not determine %s.", g.Page, concern)
	case facts.WhyXObjectUnsupported:
		msg = fmt.Sprintf("Page %d invokes an XObject with an unsupported Subtype, so uacheck could not determine %s.", g.Page, concern)
	case facts.WhyUnlistedGraphics:
		msg = fmt.Sprintf("Page %d paints images or drawings that are marked for the structure tree, but no structure element refers to them. uacheck cannot tell whether they show anything, so it could not determine %s. If they show content, add them to the structure tree, and if not, mark them as artifacts.", g.Page, concern)
	case facts.WhyUnlistedObject:
		msg = fmt.Sprintf("Page %d paints an image or a Form XObject that the parent tree gives to a structure element, but no structure element refers to it. uacheck could not determine %s. If it shows content, add an object reference to it to the K entry of the element.", g.Page, concern)
	case facts.WhyRepeatedMCID:
		msg = fmt.Sprintf("Page %d has several texts with the same marked-content identifier in one content stream, and a structure element refers to that identifier. It may mean only one of them, so uacheck could not determine %s. Give each of them an identifier of its own.", g.Page, concern)
	case facts.WhyClipped:
		msg = fmt.Sprintf("Page %d has text that is marked for the structure tree, but no structure element refers to it. A clipping path may hide it, so uacheck could not determine %s.", g.Page, concern)
	case facts.WhyPartUnreadable:
		msg = fmt.Sprintf("A referenced resource or XObject on page %d could not be read, so uacheck could not determine %s.", g.Page, concern)
	default:
		if g.Page == 0 {
			msg = "uacheck could not read all required structure or ParentTree entries, so it could not determine " + concern + "."
		} else {
			msg = fmt.Sprintf("uacheck could not read all required content or structure associations on page %d, so it could not determine %s.", g.Page, concern)
		}
	}
	if g.Later > 0 {
		msg += fmt.Sprintf(" The same is true for %d later page(s).", g.Later)
	}
	return msg
}

func untaggedCode(kind facts.ContentLeafKind) string {
	switch kind {
	case facts.ContentLeafText:
		return "untagged-text"
	case facts.ContentLeafPath:
		return "untagged-path"
	case facts.ContentLeafImage:
		return "untagged-image"
	case facts.ContentLeafInlineImage:
		return "untagged-inline-image"
	case facts.ContentLeafShading:
		return "untagged-shading"
	default:
		return "untagged-content"
	}
}

func untaggedMessage(item facts.UntaggedContent) string {
	place := fmt.Sprintf("page %d", item.Page)
	if item.FormRef != nil {
		place = fmt.Sprintf("a Form XObject on page %d", item.Page)
	}
	singular, plural := "A content item", "content items"
	switch item.Kind {
	case facts.ContentLeafText:
		singular, plural = "A text operation", "text operations"
	case facts.ContentLeafPath:
		singular, plural = "A painted path", "painted paths"
	case facts.ContentLeafImage:
		singular, plural = "An image", "images"
	case facts.ContentLeafInlineImage:
		singular, plural = "An inline image", "inline images"
	case facts.ContentLeafShading:
		singular, plural = "A shading", "shadings"
	}
	if item.Count == 1 {
		return fmt.Sprintf("%s on %s is neither tagged as real content nor marked as an artifact. Tag meaningful content in the structure tree, or enclose decorative content in an Artifact marked-content sequence.", singular, place)
	}
	return fmt.Sprintf("%d %s on %s are neither tagged as real content nor marked as artifacts. Tag meaningful content in the structure tree, or enclose decorative content in an Artifact marked-content sequence.", item.Count, plural, place)
}

func artifactInTaggedMessage(item facts.ArtifactInTagged) string {
	place := fmt.Sprintf("page %d", item.Page)
	if item.InForm {
		place = fmt.Sprintf("a Form XObject on page %d", item.Page)
	}
	if item.SelfAssociated {
		if item.Count == 1 {
			return fmt.Sprintf("An Artifact marked-content sequence on %s is also associated with a structure element. Remove the structure association if the content is decorative, or use a real structure tag instead of Artifact.", place)
		}
		return fmt.Sprintf("%d Artifact marked-content sequences on %s are also associated with a structure element. Remove the structure association if the content is decorative, or use real structure tags instead of Artifact.", item.Count, place)
	}
	if item.Count == 1 {
		return fmt.Sprintf("An Artifact marked-content sequence on %s is nested inside tagged content. End the tagged marked-content sequence before starting the Artifact sequence.", place)
	}
	return fmt.Sprintf("%d Artifact marked-content sequences on %s are nested inside tagged content. End the tagged marked-content sequence before starting each Artifact sequence.", item.Count, place)
}

func taggedInArtifactMessage(item facts.TaggedInArtifact) string {
	place := fmt.Sprintf("page %d", item.Page)
	if item.InForm {
		place = fmt.Sprintf("a Form XObject on page %d", item.Page)
	}
	if item.SelfArtifact {
		if item.Count == 1 {
			return fmt.Sprintf("A tagged marked-content sequence on %s uses the Artifact tag while associated with a structure element. Remove the structure association if the content is decorative, or replace the Artifact tag with a real structure tag.", place)
		}
		return fmt.Sprintf("%d tagged marked-content sequences on %s use the Artifact tag while associated with a structure element. Remove the structure association if the content is decorative, or replace the Artifact tag with real structure tags.", item.Count, place)
	}
	if item.IsXObject {
		if item.Count == 1 {
			return fmt.Sprintf("A tagged XObject on %s is invoked inside an Artifact marked-content sequence. End the Artifact sequence before invoking the tagged XObject, or remove it from the structure tree if it is decorative.", place)
		}
		return fmt.Sprintf("%d tagged XObject invocations on %s sit inside an Artifact marked-content sequence. End the Artifact sequence before invoking tagged XObjects, or remove them from the structure tree if they are decorative.", item.Count, place)
	}
	if item.Count == 1 {
		return fmt.Sprintf("A tagged marked-content sequence on %s is nested inside an Artifact marked-content sequence. End the Artifact sequence before starting the tagged sequence, or remove the tag if the content is decorative.", place)
	}
	return fmt.Sprintf("%d tagged marked-content sequences on %s are nested inside an Artifact marked-content sequence. End the Artifact sequence before starting tagged content, or remove the tags if the content is decorative.", item.Count, place)
}

func containerContentMessage(role string, count int) string {
	itemWord := "a marked-content sequence"
	if count > 1 {
		itemWord = fmt.Sprintf("%d marked-content sequences", count)
	}
	switch role {
	case "Table", "THead", "TBody", "TFoot", "TR":
		return fmt.Sprintf("This %s element holds %s directly. Place table content inside table cell elements such as TD or TH (or Caption for a table caption) rather than directly on %s.", role, itemWord, role)
	case "L":
		return fmt.Sprintf("This L element holds %s directly. Place list content inside list item (LI) child elements such as Lbl or LBody rather than directly on L.", itemWord)
	case "TOC":
		return fmt.Sprintf("This TOC element holds %s directly. Place table-of-contents content inside TOCI child elements rather than directly on TOC.", itemWord)
	default:
		return fmt.Sprintf("This %s element holds %s directly. Consider placing page content inside a block or inline child element such as P or Span.", role, itemWord)
	}
}

type pageMarkingTarget struct {
	page    int
	formRef *pdf.Ref
	formOrd int
	kind    string
}

func (t pageMarkingTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	loc := rule.Location{
		On:     rule.OnPage,
		Page:   t.page,
		Object: facts.ObjectName(t.formRef),
	}
	id := rule.Identity{
		Type:    "page-content",
		Content: fmt.Sprintf("p%d-f%d-%s", t.page, t.formOrd, t.kind),
		N:       1,
		MayMove: true,
	}
	return loc, id, nil
}

type nestedMarkingTarget struct {
	page    int
	formOrd int
	elem    *facts.Element
	objRef  *pdf.Ref
	mcid    *int
	seq     int
}

func (t nestedMarkingTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	if t.elem != nil {
		loc, id, err := t.elem.Locate(ctx)
		if err != nil {
			return rule.Location{}, rule.Identity{}, err
		}
		// Never expose page text or heading text in content-marking findings.
		loc.Text = ""
		loc.Under = ""
		if t.page > 0 {
			loc.Page = t.page
			if loc.On == rule.OnUnknown {
				loc.On = rule.OnElement
				loc.Why = ""
			}
		}
		if t.mcid != nil && loc.Page > 0 {
			loc.MCIDs = []int{*t.mcid}
			loc.MCIDsTruncated = false
		} else {
			loc.MCIDs = nil
			loc.MCIDsTruncated = false
		}
		// Disambiguate when multiple nested-marking findings reference the same element.
		id.Content = fmt.Sprintf("%s|p%d-f%d-s%d", id.Content, t.page, t.formOrd, t.seq)
		id.MayMove = true
		return loc, id, nil
	}
	loc := rule.Location{
		On:     rule.OnPage,
		Page:   t.page,
		Object: facts.ObjectName(t.objRef),
	}
	if t.mcid != nil && t.page > 0 {
		loc.MCIDs = []int{*t.mcid}
	}
	id := rule.Identity{
		Type:    "marked-content",
		Content: fmt.Sprintf("p%d-f%d-s%d", t.page, t.formOrd, t.seq),
		N:       1,
		MayMove: true,
	}
	return loc, id, nil
}
