package tables

import (
	"context"
	"slices"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// HeaderAssociation implements ISO 14289-1, 7.5: unless Headers and IDs tell the
// structure of a table, each of its header cells needs a Scope. They tell it when each
// data cell with content names header cells of the same table, and no data cell, also
// an empty one, has a wrong link. It does not matter then if no cell names a header
// cell. What heads a header cell also heads the cells that name it (ISO 32000-1, Table
// 349), but the clause does not say what a wrong link of a header cell means, so that
// is undecided. Header cells that name each other in a circle pass, because every link
// leads to one. A wrong ID breaks no requirement of the clause when every header cell
// has a Scope.
func HeaderAssociation(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	c, err := rules.Start(ctx, doc, "table-header-association", rules.Alone, rules.OfType("Table"))
	if err != nil {
		return rule.Result{}, err
	}
	tree, err := doc.Tree(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	grids := make([]*grid, len(c.Elements))
	for i, e := range c.Elements {
		grids[i] = gridOf(e)
	}
	n := newNames(tree, grids)
	for i, e := range c.Elements {
		if err := associate(ctx, c, n, e, grids[i]); err != nil {
			return rule.Result{}, err
		}
	}
	return c.Done()
}

// routes says where the Headers attributes in a table lead.
type routes struct {
	links []link // of each data cell
	count [malformed + 1]int
	// wrong has the message for each header cell with a wrong link itself, if the
	// data cells lead to it. When one of these cannot be read, that counts as unread.
	wrong map[*facts.Element]string
	// mayName is set when a cell may name more header cells than it is known to.
	mayName bool
}

func (n *names) routes(ctx context.Context, g *grid) (*routes, error) {
	r := &routes{links: make([]link, len(g.data)), wrong: map[*facts.Element]string{}}
	var headers []*facts.Element // that the data cells lead to
	for i, td := range g.data {
		l, named := n.follow(td, g)
		r.links[i], headers = l, append(headers, named...)
		r.count[l]++
	}
	for i := 0; i < len(headers); i++ {
		l, named := n.follow(headers[i], g)
		headers = append(headers, named...)
		if message := wrongLinks[l]; message != "" {
			r.wrong[headers[i]] = message
		} else if l == unread {
			r.count[unread]++
		}
	}
	r.mayName = r.count[unread] > 0
	for _, th := range g.headers {
		l, _ := n.follow(th, g)
		r.mayName = r.mayName || l == unread
	}
	// A table without any link fails, whatever is in the cells.
	fails := r.count[right]+r.count[unread] == 0
	for i, td := range g.data {
		if fails || r.links[i] != none {
			continue
		}
		shown, err := n.filled(ctx, td)
		if err != nil {
			return nil, err
		}
		if shown < facts.ShowsContent {
			r.links[i] = unclear
			if shown == facts.ShowsNothing {
				r.links[i] = needless
			}
			r.count[none]--
			r.count[r.links[i]]++
		}
	}
	return r, nil
}

// associate judges one table.
func associate(ctx context.Context, c *rules.Check, n *names, table *facts.Element, g *grid) error {
	scopes := map[facts.State]int{}
	for _, th := range g.headers {
		scopes[scope(th)]++
	}
	pass := func(cells int) {
		for range cells {
			c.Pass()
		}
	}
	switch {
	case !g.whole: // what is missing may need a header, or make this a table that uses both ways
		pass(scopes[facts.Present])
		c.Undecided(table, codeUnknown, messageUnknown)
		return nil
	case scopes[facts.Present] == len(g.headers):
		pass(len(g.headers))
		return nil
	}
	r, err := n.routes(ctx, g)
	if err != nil {
		return err
	}
	lacking := r.count[none] + r.count[wrong] + r.count[malformed] // data cells
	switch {
	case lacking+len(r.wrong) > 0:
	case r.count[unread]+r.count[unclear] > 0 || r.count[right] > 0 && !n.sure:
		pass(scopes[facts.Present])
		c.Undecided(table, "headers-unknown", "Some header cells of this table have no Scope, and uacheck does not know whether each data cell with content names its header cells in a Headers attribute, by an ID that no other element has.")
		return nil
	case r.count[right] > 0:
		pass(len(g.headers))
		return nil
	}

	certain := scopes[facts.Absent] > 0 // whether a wrong link matters
	if !certain {
		clear(r.wrong)
	}
	// Lead to what is less work. In a table that uses Headers, that is the few
	// cells without.
	usesHeaders := r.count[right] > r.count[none]
	message := "This header cell has no Scope of Row, Column or Both, and not every data cell of its table names its header cells in a Headers attribute."
	if len(g.data) == 0 {
		message = "This header cell has no Scope of Row, Column or Both, and its table has no data cell that could name it in a Headers attribute."
	}
	for i, td := range g.data {
		if message := wrongLinks[r.links[i]]; certain && message != "" {
			c.Fail(td, "headers-wrong", message+" "+noScope)
		}
	}
	linked := lacking == 0 && r.count[right] > 0 // so only a link of a header cell is wrong
	open := false                                // whether a header cell certainly needs a Scope
	for _, th := range g.headers {
		broken := r.wrong[th]
		if broken != "" {
			c.Undecided(th, "header-chain-broken", broken+" Data cells name this header cell, so its headers are theirs too, but the standard does not say what a wrong link here means. Correct it, or give every header cell of the table a Scope.")
		}
		switch state := scope(th); {
		case state == facts.Present:
			if broken == "" {
				c.Pass()
			}
		case state == facts.Unknown:
			c.Undecided(th, "scope-unknown", "The attributes of this header cell could not be read or contradict each other, so uacheck does not know its Scope.")
		case linked:
		case n.named[th] && scopes[facts.Present] > 0:
			c.Undecided(th, "scope-and-headers-mixed", "This header cell has no Scope, but some cells name it in a Headers attribute. Other cells rely on the Scope of other header cells, so a person has to check whether each data cell still finds all its headers.")
		case (n.named[th] || r.mayName) && scopes[facts.Absent] < len(g.headers):
			c.Undecided(th, "headers-unknown", "This header cell has no Scope. An attribute of another cell in the table could not be read or contradicts itself, so uacheck does not know whether the table uses Headers for some cells and Scope for the others.")
		default:
			if open = true; !usesHeaders {
				c.Fail(th, "scope-missing", message)
			}
		}
	}
	for i, td := range g.data {
		if open && usesHeaders && r.links[i] == none {
			c.Fail(td, "headers-missing", "This data cell does not name its header cells in a Headers attribute, as others in the table do. "+noScope)
		}
	}
	return nil
}

const noScope = "Some header cells of the table have no Scope, so the links between its cells are incomplete."

// scope says whether a header cell has a Scope that is allowed (ISO 32000-1, Table 349).
func scope(th *facts.Element) facts.State {
	a := th.Attribute("Table", "Scope")
	if a.State == facts.Present && !slices.Contains([]string{"Row", "Column", "Both"}, a.Value.Name) {
		return facts.Absent
	}
	return a.State
}

// filled says what an element shows, also by a text that stands for it. A cell that
// shows nothing has nothing that a header could be for. What is in a Private element
// is not to be interpreted, so nobody knows whether it belongs to the cell.
func (n *names) filled(ctx context.Context, e *facts.Element) (facts.Shown, error) {
	if shown, known := n.shown[e]; known { // it is in a table in another cell
		return shown, nil
	}
	shown := facts.ShowsNothing
	if e.Gap() != nil {
		shown = facts.ShowsUnread
	}
	for _, entry := range []facts.Entry{e.ActualText, e.Alt, e.E} {
		switch rules.Text(entry) {
		case facts.Present:
			return facts.ShowsContent, nil
		case facts.Unknown:
			shown = facts.ShowsUnread
		}
	}
	own, err := e.ShowsOwn(ctx)
	shown = max(shown, own)
	for i := 0; i < len(e.Children) && err == nil && shown < facts.ShowsContent; i++ {
		kid := e.Children[i]
		var below facts.Shown
		below, err = n.filled(ctx, kid)
		if kid.TypeUnknown() || kid.Type == "Private" && below > facts.ShowsNothing {
			below = facts.ShowsUnread
		}
		shown = max(shown, below)
	}
	n.shown[e] = shown
	return shown, err
}

// link says where the Headers attribute of a cell leads.
type link int

const (
	none     link = iota // it has none, or an empty one
	needless             // it has none, and the cell has no content
	unclear              // it has none, and the cell may have content
	right                // to header cells of the same table only
	unread
	wrong
	malformed
)

var wrongLinks = map[link]string{
	wrong:     "The Headers attribute of this cell names something that is not the ID of a header cell of this table, or that several elements have as their ID.",
	malformed: "The Headers attribute of this cell is not an array of IDs.",
}

// names finds the header cells that Headers attributes name.
type names struct {
	byID  map[string]*facts.Element      // nil for an ID that several elements have
	sure  bool                           // no other element can have an ID in byID too
	home  map[*facts.Element]*grid       // of each header cell in a table
	noID  map[*grid]bool                 // the tables with a header cell whose ID is not in byID, but may be named
	lists map[*pdf.SyntaxValue]*list     // by first member, because many cells may share a long one
	named map[*facts.Element]bool        // the header cells in lists without a wrong link, of a cell in their table
	shown map[*facts.Element]facts.Shown // see filled
}

// list is the array of a Headers attribute.
type list struct {
	malformed bool
	cells     map[*grid][]*facts.Element // the header cells by table. Nil has what is none.
}

// maxID is the longest ID in bytes that is compared. Many cells of a small file can
// name the same very long one.
const maxID = 4096

func newNames(tree *facts.Tree, grids []*grid) *names {
	gap := tree.Gap()
	n := &names{map[string]*facts.Element{}, gap == nil || !gap.Loses, map[*facts.Element]*grid{}, map[*grid]bool{}, map[*pdf.SyntaxValue]*list{}, map[*facts.Element]bool{}, map[*facts.Element]facts.Shown{}}
	for _, g := range grids {
		for _, th := range g.headers {
			n.home[th] = g
		}
	}
	for _, e := range tree.Elements {
		switch id := e.ID; {
		case id.State == facts.Absent || id.Why == facts.WhyWrongType:
		case id.State == facts.Unknown || len(id.Value) > maxID:
			n.sure = n.sure && id.State != facts.Unknown // a long one is none of those in byID
			n.noID[n.home[e]] = true
		default:
			if _, met := n.byID[id.Value]; met {
				e = nil
			}
			n.byID[id.Value] = e
		}
	}
	return n
}

// follow says where the Headers of a cell in a table lead, of which no header cell is
// missing. If there is no wrong link, it also returns the header cells that no cell has
// named before. Whatever has an ID that no header cell of the table has, it is a wrong
// link, so nothing else in the document has to be known.
func (n *names) follow(cell *facts.Element, g *grid) (link, []*facts.Element) {
	a := cell.Attribute("Table", "Headers")
	switch {
	case a.State == facts.Unknown:
		return unread, nil
	case a.State == facts.Absent || a.Value.Kind == "array" && len(a.Value.Array) == 0:
		return none, nil
	case a.Value.Kind != "array":
		return malformed, nil
	}
	first := &a.Value.Array[0]
	l := n.lists[first]
	if l == nil {
		l = &list{cells: map[*grid][]*facts.Element{}}
		for _, id := range a.Value.Array {
			l.malformed = l.malformed || id.Kind != "string"
			e := n.byID[string(id.Bytes[:min(len(id.Bytes), maxID+1)])]
			l.cells[n.home[e]] = append(l.cells[n.home[e]], e)
		}
		n.lists[first] = l
	}
	cells, here := l.cells[g]
	switch {
	case l.malformed:
		return malformed, nil
	case (!here || len(l.cells) > 1) && n.noID[g]:
		return unread, nil
	case !here || len(l.cells) > 1:
		return wrong, nil
	}
	l.cells[g] = nil // the next cell with this list names no more
	return right, slices.DeleteFunc(cells, func(th *facts.Element) bool {
		again := n.named[th]
		n.named[th] = true
		return again
	})
}
