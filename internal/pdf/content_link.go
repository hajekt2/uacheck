package pdf

import (
	"fmt"
	"strings"
)

type contentKey struct {
	Owner Ref
	MCID  int64
}
type structureContentRef struct {
	key     contentKey
	page    Ref
	path    string
	parent  *Ref
	matched bool
}
type parentContentRef struct {
	key     contentKey
	path    string
	target  *Ref
	matched bool
}

func integerSlot(slot GraphSlot) *int64 {
	if slot.State == "present" && slot.Value != nil && slot.Value.Kind == "integer" {
		return slot.Value.Integer
	}
	return nil
}

func presentRef(slot GraphSlot) *Ref {
	if slot.State != "present" {
		return nil
	}
	return slotRef(slot)
}

func contextOwner(ctx ContentContext) Ref {
	if ctx.Form != nil {
		return *ctx.Form
	}
	return ctx.Page
}

func structureAncestor(path string, nodes map[string]GraphNode) *GraphNode {
	for {
		i := strings.LastIndex(path, "/K")
		if i < 0 {
			return nil
		}
		path = path[:i]
		if n, ok := nodes[path]; ok {
			return &n
		}
	}
}

func (c *contentReader) link(s *StructureFacts) {
	if c.g.err != nil {
		c.f.Parsed = false
		c.diag("linkage_budget_unavailable", "content", nil)
		return
	}
	conclusive := c.f.Parsed && s != nil && s.Complete
	if !conclusive {
		c.diag("linkage_inconclusive", "content", nil)
	}
	byKey := map[contentKey][]*structureContentRef{}
	refs := []*structureContentRef{}
	nodes := map[string]GraphNode{}
	if s != nil {
		for _, n := range s.Nodes {
			if !c.g.charge(0) {
				break
			}
			nodes[n.Path] = n
			if n.Kind != "mcid" && n.Kind != "mcr" {
				continue
			}
			id := integerSlot(n.Fields["MCID"])
			if id == nil || *id < 0 {
				c.diag("structure_mcid_invalid", n.Path, nil)
				continue
			}
			parent := structureAncestor(n.Path, nodes)
			pg := n.Fields["Pg"]
			if pg.State == "" || pg.State == "absent" || pg.State == "null" {
				if parent != nil {
					pg = parent.Fields["Pg"]
				}
			}
			page := presentRef(pg)
			owner := page
			stm := n.Fields["Stm"]
			if stm.State != "absent" && stm.State != "" && stm.State != "null" {
				owner = presentRef(stm)
			}
			if page == nil || owner == nil {
				c.diag("structure_context_unavailable", n.Path, nil)
				conclusive = false
				continue
			}
			r := &structureContentRef{key: contentKey{*owner, *id}, page: *page, path: n.Path}
			if parent != nil {
				r.parent = copyPointer(parent.Ref)
			}
			refs = append(refs, r)
			byKey[r.key] = append(byKey[r.key], r)
		}
	}
	owners := map[int64][]Ref{}
	ownerKeys := map[Ref]int64{}
	for _, ctx := range c.f.Contexts {
		if !c.g.charge(0) {
			break
		}
		key := integerSlot(ctx.StructParents)
		owner := contextOwner(ctx)
		if key == nil {
			continue
		}
		if _, seen := ownerKeys[owner]; !seen {
			ownerKeys[owner] = *key
			owners[*key] = append(owners[*key], owner)
			if len(owners[*key]) > 1 {
				c.diag("duplicate_struct_parents_context", ctx.Path, nil)
				conclusive = false
			}
		}
	}
	parents := []*parentContentRef{}
	parentKeys := map[contentKey][]*parentContentRef{}
	if s != nil {
		for _, entry := range s.ParentTree {
			if !c.g.charge(0) {
				break
			}
			key := integerSlot(entry.Key)
			if key == nil || entry.Value.State != "present" || entry.Value.Value == nil || entry.Value.Value.Kind != "array" {
				continue
			}
			for id, target := range entry.Targets {
				if !c.g.charge(0) {
					break
				}
				if target.State == "null" {
					continue
				}
				path := fmt.Sprintf("%s/value[%d]", entry.Path, id)
				if len(owners[*key]) == 0 {
					if conclusive {
						c.diag("parent_tree_context_unobserved", path, nil)
					}
					continue
				}
				for _, owner := range owners[*key] {
					if !c.g.charge(0) {
						break
					}
					r := &parentContentRef{key: contentKey{owner, int64(id)}, path: path, target: presentRef(target)}
					parents = append(parents, r)
					parentKeys[r.key] = append(parentKeys[r.key], r)
				}
			}
		}
	}
	definitions := map[contentKey]ContentPosition{}
	for ci, ctx := range c.f.Contexts {
		for mi, m := range ctx.Marked {
			if !c.event() {
				break
			}
			if m.MCID == nil {
				continue
			}
			key := contentKey{contextOwner(ctx), *m.MCID}
			unambiguous := true
			if parentKey, ok := ownerKeys[key.Owner]; ok {
				unambiguous = len(owners[parentKey]) == 1
			}
			if previous, ok := definitions[key]; ok && previous != m.Start {
				c.diag("duplicate_mcid", ctx.Path, &m.Start)
			}
			definitions[key] = m.Start
			link := ContentLink{Context: copyPointer(&ci), Marked: copyPointer(&mi), MCID: *m.MCID, StructurePaths: []string{}, ParentTreePaths: []string{}, Conclusive: conclusive && ctx.Complete && unambiguous}
			for _, r := range byKey[key] {
				if !c.g.charge(0) {
					break
				}
				if r.page != ctx.Page {
					continue
				}
				r.matched = true
				link.StructurePaths = append(link.StructurePaths, r.path)
			}
			for _, r := range parentKeys[key] {
				if !c.g.charge(0) {
					break
				}
				r.matched = true
				link.ParentTreePaths = append(link.ParentTreePaths, r.path)
				if r.target == nil {
					c.diag("parent_tree_target_unverified", r.path, &m.Start)
					continue
				}
				match := false
				for _, sr := range byKey[key] {
					if !c.g.charge(0) {
						break
					}
					if sr.page == ctx.Page && sr.parent != nil && *sr.parent == *r.target {
						match = true
					}
				}
				if !match && link.Conclusive {
					c.diag("parent_tree_structure_mismatch", r.path, &m.Start)
				}
			}
			if link.Conclusive {
				if len(link.StructurePaths) == 0 {
					c.diag("mcid_unreferenced", ctx.Path, &m.Start)
				}
				if len(link.ParentTreePaths) == 0 {
					c.diag("parent_tree_entry_missing", ctx.Path, &m.Start)
				}
			}
			c.f.Links = append(c.f.Links, link)
		}
	}
	for _, r := range refs {
		if !c.event() {
			break
		}
		if r.matched {
			continue
		}
		c.f.Links = append(c.f.Links, ContentLink{MCID: r.key.MCID, StructurePaths: []string{r.path}, ParentTreePaths: []string{}, Conclusive: conclusive})
		if conclusive {
			c.diag("structure_mcid_unobserved", r.path, nil)
		}
	}
	for _, r := range parents {
		if !c.event() {
			break
		}
		if r.matched {
			continue
		}
		c.f.Links = append(c.f.Links, ContentLink{MCID: r.key.MCID, StructurePaths: []string{}, ParentTreePaths: []string{r.path}, Conclusive: conclusive})
		if conclusive {
			c.diag("parent_tree_mcid_unobserved", r.path, nil)
		}
	}
	if c.g.err != nil {
		for i := range c.f.Links {
			c.f.Links[i].Conclusive = false
		}
		c.f.Parsed = false
		c.diag("linkage_work_limit", "content", nil)
	}
}
