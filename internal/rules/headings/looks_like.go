package headings

import (
	"context"
	"fmt"
	"strconv"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// question asks whether a paragraph is a heading and says what it looks like.
func question(p facts.HeadingLike) string {
	size, body := number(p.Size), number(p.BodySize)
	look := fmt.Sprintf("Its font size is %s", size)
	if p.Bold && !p.BodyBold {
		look = fmt.Sprintf("It is bold and its font size is %s", size)
	}
	return fmt.Sprintf("Should this paragraph be tagged as a heading? %s, while most running text has size %s or less.", look, body)
}

func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func evidence(p facts.HeadingLike) map[string]any {
	values := map[string]any{
		"tag": "P", "font_size": p.Size, "bold": p.Bold, "lines": p.Lines, "characters": p.Characters,
		"body_font_size": p.BodySize, "body_bold": p.BodyBold,
	}
	if p.Font != "" {
		values["font"] = p.Font
	}
	if p.BodyFont != "" {
		values["body_font"] = p.BodyFont
	}
	return values
}

// paragraphTarget adds the area of the text to the place of a paragraph.
type paragraphTarget struct{ facts.HeadingLike }

func (t paragraphTarget) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	l, id, err := t.Element.Locate(ctx)
	if err == nil && t.Box != nil && l.On == rule.OnElement && l.Page == t.Page {
		box := t.Box.BBox()
		l.BBox = &box
	}
	return l, id, err
}
