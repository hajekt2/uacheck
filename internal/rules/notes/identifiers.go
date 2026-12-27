// Package notes checks footnotes and endnotes.
package notes

import (
	"context"
	"unsafe"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// ID implements ISO 14289-1, 7.9: every note has an ID, which is a byte string
// (ISO 32000-1, Table 323).
func ID(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "note-id", rules.Alone, rules.OfType("Note"))
	if err != nil {
		return rule.Result{}, err
	}
	for _, e := range c.Elements {
		switch {
		case e.ID.State == facts.Unknown:
			c.Undecided(e, "id-unreadable", "The ID of this Note could not be read.")
		case e.ID.State == facts.Absent:
			c.Fail(e, "id-missing", "This Note has no ID.")
		case e.ID.Value == "":
			c.Fail(e, "id-empty", "The ID of this Note is empty.")
		default:
			c.Pass()
		}
	}
	return c.Done()
}

// UniqueIDs implements ISO 14289-1, 7.9. The ID entry it refers to is unique among
// all elements of the structure hierarchy, not only among notes (ISO 32000-1, Table
// 323). Of notes that share an ID with no other element, the first one passes.
func UniqueIDs(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "note-ids-unique", rules.Alone, rules.OfType("Note"))
	if err != nil {
		return rule.Result{}, err
	}
	if len(c.Elements) == 0 {
		return c.Done()
	}
	tree, err := doc.Tree(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	gap := tree.Gap()
	complete := gap == nil || !gap.Loses
	ids := identifiers{map[string]*use{}, map[stringID]*use{}}
	// Every element counts, also one in a Private element, where only the types are
	// not to be interpreted.
	for _, e := range tree.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		switch {
		case e.ID.Why == facts.WhyWrongType: // no byte string, so equal to none
		case e.ID.State == facts.Unknown:
			complete = false
		case e.ID.Value != "" && (e.Type != "Note" || e.Hidden()):
			ids.of(e.ID.Value).other = true
		}
	}
	for _, e := range c.Elements {
		if err := ctx.Err(); err != nil {
			return rule.Result{}, err
		}
		switch {
		case e.ID.State == facts.Unknown:
			c.Undecided(e, "id-unreadable", "The ID of this Note could not be read.")
		case e.ID.Value == "": // note-id reports it
		default:
			u := ids.of(e.ID.Value)
			switch {
			case u.other || u.note:
				c.Fail(e, "id-not-unique", "Another structure element has the same ID as this Note.")
			case !complete:
				c.Undecided(e, "uniqueness-unknown", "uacheck does not know whether another structure element has the same ID as this Note, because an ID or a part of the structure tree could not be read.")
			default:
				c.Pass()
			}
			u.note = true
		}
	}
	return c.Done()
}

// use says which elements have an ID.
type use struct {
	other bool // one that is not a Note that the rule judges
	note  bool // a Note that is judged already
}

type identifiers struct {
	byValue map[string]*use
	// byString finds a string that many elements share without reading it again: a
	// small file can give a very long one to each of its elements.
	byString map[stringID]*use
}

// stringID is where a string is stored and how long it is. The tree reads a string
// object once, so all elements that refer to it have the same storage. A map that is
// keyed by the string and holds more than a few hashes all of it at each lookup, and
// only unsafe tells where a string is stored. The pointer is compared, never read.
type stringID struct {
	data   *byte
	length int
}

func (i identifiers) of(id string) *use {
	key := stringID{unsafe.StringData(id), len(id)}
	u := i.byString[key]
	if u == nil {
		if u = i.byValue[id]; u == nil {
			u = &use{}
			i.byValue[id] = u
		}
		i.byString[key] = u
	}
	return u
}
