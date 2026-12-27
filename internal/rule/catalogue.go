package rule

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const standardUA1 = "ISO 14289-1:2014"

// Catalogue is a validated, ordered set of rule definitions.
type Catalogue struct {
	defs  []Definition
	index map[string]int
}

// NewCatalogue validates defs and keeps their order.
func NewCatalogue(defs []Definition) (*Catalogue, error) {
	c := &Catalogue{index: make(map[string]int, len(defs))}
	var problems []error
	for _, def := range defs {
		if err := def.validate(); err != nil {
			problems = append(problems, fmt.Errorf("rule %q: %w", def.ID, err))
		}
		if _, dup := c.index[def.ID]; dup {
			problems = append(problems, fmt.Errorf("rule %q: duplicate id", def.ID))
		}
		c.index[def.ID] = len(c.defs)
		c.defs = append(c.defs, def.clone())
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	return c, nil
}

// Builtin returns the catalogue of every rule uacheck knows.
func Builtin() (*Catalogue, error) {
	return NewCatalogue(slices.Concat(
		documentRules, structureRules, headingRules, tableRules, listRules,
		textRules, figureRules, annotationRules, formRules, tocRules,
		fontRules, securityRules, qualityRules,
	))
}

// Lookup returns the definition of one rule.
func (c *Catalogue) Lookup(id string) (Definition, bool) {
	i, ok := c.index[id]
	if !ok {
		return Definition{}, false
	}
	return c.defs[i].clone(), true
}

// Definitions returns all definitions in catalogue order.
func (c *Catalogue) Definitions() []Definition {
	out := make([]Definition, len(c.defs))
	for i, def := range c.defs {
		out[i] = def.clone()
	}
	return out
}

func (d Definition) clone() Definition {
	d.Conditions = slices.Clone(d.Conditions)
	d.WCAG = slices.Clone(d.WCAG)
	return d
}

func (d Definition) validate() error {
	switch {
	case !kebabCase.MatchString(d.ID):
		return errors.New("id is not kebab-case")
	case blank(d.Title):
		return errors.New("no title")
	case blank(d.Description):
		return errors.New("no description")
	case blank(d.Remediation):
		return errors.New("no remediation")
	case d.Severity != SeverityError && d.Severity != SeverityWarning:
		return fmt.Errorf("invalid severity %q", d.Severity)
	}
	switch d.Category {
	case Quality:
	case Conformance:
		if blank(d.Standard) || blank(d.Clause) {
			return errors.New("conformance rule needs a standard and clause")
		}
		if slices.ContainsFunc(d.Conditions, blank) {
			return errors.New("blank condition")
		}
	default:
		return fmt.Errorf("invalid category %q", d.Category)
	}
	return nil
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func conformance(d Definition) Definition {
	d.Category, d.Standard, d.Severity = Conformance, standardUA1, SeverityError
	return d
}

func quality(d Definition) Definition {
	d.Category, d.Severity = Quality, SeverityWarning
	return d
}

func withSeverity(s Severity, d Definition) Definition {
	d.Severity = s
	return d
}
