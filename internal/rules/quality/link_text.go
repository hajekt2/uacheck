package quality

import (
	"cmp"
	"context"
	"regexp"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// maxLinkScanBytes bounds how many bytes of marked text are scanned per
// marked-content sequence. maxDocLinkScanBytes bounds total uncached regex scan
// bytes across one document so hostile inputs cannot stall on repeated scans.
const (
	maxLinkScanBytes    = 256 << 10
	maxDocLinkScanBytes = 32 << 20
)

type linkScanOutcome struct {
	matched   bool
	truncated bool
	excerpt   string
}

// linkTextPatterns match web addresses and email addresses in visible tagged
// text. Both patterns are linear-time RE2 expressions and case-insensitive.
var linkTextPatterns = []*regexp.Regexp{
	// Web address: www., http://, or https:// followed by host, TLD, and optional path/query.
	regexp.MustCompile(`(?i)(?:www\.|http://|https://)[-@:%._+~#=a-z0-9]{1,256}\.[a-z0-9()]{1,6}\b[-()@:%_+.~#?&/=a-z0-9]*`),
	// Email address: local part, @, host, dot, and letter top-level domain.
	regexp.MustCompile(`(?i)[^\s@]+@[A-Za-z0-9._%+]+\.[a-z]+`),
}

// matchesLinkText reports whether text contains a web address or email address.
func matchesLinkText(text string) bool {
	for _, p := range linkTextPatterns {
		if p.MatchString(text) {
			return true
		}
	}
	return false
}

// LinkLikeTextTaggedLink checks visible, non-Artifact, MCID-associated
// marked-content sequences whose marked text (Alt > ActualText > decoded text)
// looks like a web or email address, and warns when neither the owning structure
// element nor any of its ancestors up to StructTreeRoot has standard role Link.
func LinkLikeTextTaggedLink(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	geo, err := doc.ContentGeometry(ctx)
	if err != nil {
		return rule.Result{}, err
	}

	res := rule.Result{RuleID: "link-like-text-tagged-link"}
	var doubts doubtTracker
	matchCache := map[uint64]linkScanOutcome{}
	docScanBytes := 0

	if geo.PageTreeWhy != "" {
		doubts.addDoc(&res, geo.PageTreeWhy, "The page tree is incomplete or unreadable, so some pages could not be checked for untagged link text.")
	}

	for _, pg := range geo.Pages {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		if pg.BoxWhy != "" {
			doubts.addPage(&res, pg.Page, pg.BoxWhy, "The visible area of this page could not be determined, so link-like text could not be checked here.")
			continue
		}
		if pg.ContentWhy != "" {
			doubts.addPage(&res, pg.Page, pg.ContentWhy, "The content of this page could not be fully read, so some link-like text may have been missed.")
		}
		visible := *pg.VisibleBox

		for _, seq := range pg.Sequences {
			if err := ctx.Err(); err != nil {
				return rule.Result{}, err
			}
			if seq.Artifact || seq.UnderArtifact {
				continue
			}
			if seq.MCIDWhy != "" {
				doubts.addPage(&res, pg.Page, seq.MCIDWhy, "A marked-content identifier on this page is invalid, so its owning structure element could not be checked.")
				continue
			}
			if !seq.HasMCID {
				continue
			}
			if seq.OwnerState == facts.Absent && seq.HasEnclosingMCID() {
				continue
			}
			if seq.HasSameOwnerEnclosingMCID() {
				continue
			}
			if seq.BoxWhy != "" {
				doubts.addPage(&res, pg.Page, seq.BoxWhy, "The bounding box of some tagged content on this page could not be determined.")
				continue
			}
			if seq.Box == nil || !seq.Box.Overlaps(visible) {
				continue
			}
			if seq.MarkedTextWhy != "" {
				doubts.addPage(&res, pg.Page, seq.MarkedTextWhy, "Some tagged text on this page could not be decoded, so uacheck cannot confirm whether it contains a web or email address.")
				continue
			}
			scanned := seq.MarkedText
			truncated := false
			if len(scanned) > maxLinkScanBytes {
				scanned = scanned[:maxLinkScanBytes]
				truncated = true
			}
			var outcome linkScanOutcome
			if seq.MarkedTextID != 0 {
				if cached, ok := matchCache[seq.MarkedTextID]; ok {
					outcome = cached
				} else {
					if docScanBytes >= maxDocLinkScanBytes || len(scanned) > maxDocLinkScanBytes-docScanBytes {
						doubts.addPage(&res, pg.Page, "text-scan-limit", "Tagged text on this document exceeded the text scan limit before link-like text could be fully checked.")
						continue
					}
					docScanBytes += len(scanned)
					matched := matchesLinkText(scanned)
					var excerpt string
					if matched {
						excerpt = sanitizeExcerpt(scanned)
					}
					outcome = linkScanOutcome{matched: matched, truncated: truncated, excerpt: excerpt}
					matchCache[seq.MarkedTextID] = outcome
				}
			} else {
				if docScanBytes >= maxDocLinkScanBytes || len(scanned) > maxDocLinkScanBytes-docScanBytes {
					doubts.addPage(&res, pg.Page, "text-scan-limit", "Tagged text on this document exceeded the text scan limit before link-like text could be fully checked.")
					continue
				}
				docScanBytes += len(scanned)
				matched := matchesLinkText(scanned)
				var excerpt string
				if matched {
					excerpt = sanitizeExcerpt(scanned)
				}
				outcome = linkScanOutcome{matched: matched, truncated: truncated, excerpt: excerpt}
			}
			if !outcome.matched {
				if outcome.truncated {
					doubts.addPage(&res, pg.Page, "text-scan-limit", "A tagged text sequence on this page exceeded the text scan limit before any web or email address was found.")
				}
				continue
			}

			switch seq.OwnerInLink {
			case facts.Present:
				res.Counts.Passed++
			case facts.Unknown:
				why := cmp.Or(seq.OwnerLinkWhy, seq.OwnerWhy, facts.WhyOwnerUnreadable)
				doubts.addPage(&res, pg.Page, why, "The structure element or ancestor chain for link-like text on this page could not be fully resolved.")
			case facts.Absent:
				var target rule.Target
				excerpt := outcome.excerpt
				if seq.Owner != nil {
					target = elementRegionTarget{
						elem:     seq.Owner,
						page:     pg.Page,
						seqIndex: seq.SeqIndex,
						bbox:     seq.Box.BBox(),
						mcid:     seq.MCID,
						hasMCID:  seq.Stream == nil,
						excerpt:  excerpt,
					}
				} else {
					target = pageRegionTarget{
						page:     pg.Page,
						kind:     "link-text",
						seqIndex: seq.SeqIndex,
						bbox:     seq.Box.BBox(),
						mcid:     seq.MCID,
						hasMCID:  seq.Stream == nil,
						excerpt:  excerpt,
					}
				}
				res.Counts.Warned++
				res.Findings = append(res.Findings, rule.Finding{
					RuleID:  res.RuleID,
					Outcome: rule.OutcomeWarn,
					Code:    "untagged-link-text",
					Message: "Text that looks like a web address or email address is not inside a Link structure element.",
					Target:  target,
				})
			}
		}
	}

	return finishQuality(&res), nil
}
