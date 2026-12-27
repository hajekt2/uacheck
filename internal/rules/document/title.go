package document

import (
	"context"
	"regexp"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// hostPath matches a network path written from the host name on, as in
// server\\share: one word, then two backslashes.
var hostPath = regexp.MustCompile(`^[^\s\pZ\x{85}\\]+\\\\`)

// TitleNotPath is a quality rule. It warns about a document title that is a file
// name or path, which a tool wrote there instead of a title: a reader hears and
// sees it first and learns nothing about the document from it.
//
// The title is dc:title of the XMP metadata. When that has none, it is Title of
// the document information dictionary.
func TitleNotPath(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "document-title-not-path"
	meta, err := doc.Metadata(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	why := meta.XMLWhy
	switch {
	case meta.State == facts.Unknown:
		why = meta.Why
	case meta.State == facts.Present && !meta.StreamReadable:
		why = meta.StreamWhy
	case why == "":
		why = meta.Title.Why
	}
	switch {
	case why != "":
		return titleUndecided(id, "xmp", why), nil
	case rules.Trimmed(meta.Title.Text) != "":
		return judgeTitle(id, "xmp", meta.Title.Text), nil
	}
	info, err := doc.InfoTitle(ctx)
	switch {
	case err != nil:
		return rule.Result{}, err
	case info.State == facts.Unknown:
		return titleUndecided(id, "info", info.Why), nil
	case rules.Trimmed(info.Text) == "":
		return rule.Result{RuleID: id, Outcome: rule.OutcomeNotApplicable}, nil
	}
	return judgeTitle(id, "info", info.Text), nil
}

// titlePlace names where a title comes from, for a message.
var titlePlace = map[string]string{
	"xmp":  "the XMP metadata (dc:title)",
	"info": "the document information dictionary (Title)",
}

// judgeTitle never puts the title into the finding: a path can name people and
// folders.
func judgeTitle(id, source, title string) rule.Result {
	title = rules.Trimmed(title)
	if !rules.IsPathOrFileName(title) && !hostPath.MatchString(title) {
		return passed(id)
	}
	r := found(id, rule.OutcomeWarn, rule.Counts{Warned: 1}, "title-is-path", "The title in "+titlePlace[source]+" looks like a file name or path.")
	r.Findings[0].Facts = map[string]any{"source": source}
	return r
}

func titleUndecided(id, source, why string) rule.Result {
	r := found(id, rule.OutcomeUndecided, rule.Counts{}, why, "uacheck could not read the title in "+titlePlace[source]+", so it does not know whether the title is a file name or path.")
	r.Findings[0].Facts = map[string]any{"source": source}
	return r
}
