package inspect

import "ua1.dev/uacheck/internal/facts"

func isFigure(e *facts.Element) bool { return e.Type == "Figure" || e.Type == "Formula" }

func (b *builder) showFigures() error {
	b.out.Figures = []Figure{}
	on := b.onPage()
	for _, e := range b.tree.Elements {
		if !isFigure(e) || e.Hidden() || on != nil && !on[e.Index()] {
			continue
		}
		b.out.Total++
		if b.full() {
			b.out.Truncated = true
			continue
		}
		figure, err := b.figure(e)
		if err != nil {
			return err
		}
		if ok, err := b.admit(figure); err != nil {
			return err
		} else if ok {
			b.out.Figures = append(b.out.Figures, figure)
		}
	}
	b.out.Shown = len(b.out.Figures)
	return nil
}

func (b *builder) figure(e *facts.Element) (Figure, error) {
	base, err := b.elementWith(e, true)
	if err != nil {
		return Figure{}, err
	}
	content, err := b.link(e, b.request.Page)
	return Figure{Element: base, Content: content}, err
}
