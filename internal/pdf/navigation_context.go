package pdf

import "fmt"

// Context captures the complete reachable selected object graph, rather than
// projecting a finite key allowlist. References stay edges, so normal Parent
// cycles do not duplicate payloads. Partial closure cannot establish absence.
func (n *navigationReader) context() {
	g := n.g
	seen := map[Ref]bool{}
	for i, t := range n.d.trailers {
		if !g.charge(0) {
			break
		}
		v, err := syntaxValue(&g.w, t, 0)
		if err != nil {
			g.err = err
			break
		}
		path := fmt.Sprintf("trailers/%d", i)
		slot, _ := g.slot(v, path, "dictionary,stream", 0)
		n.f.Trailers = append(n.f.Trailers, slot)
		n.contextEdges(v, path, 0, seen)
	}
	// Trailer Root/Info may be inherited across revisions. Include selected roots
	// explicitly as well, preserving exact physical reference identities.
	for _, ref := range []*Ref{n.d.CatalogRef, n.d.InfoRef} {
		if ref != nil {
			n.contextEdges(SyntaxValue{Kind: "reference", Ref: ref}, "selected", 0, seen)
		}
	}
	if len(n.f.Trailers) == 0 {
		g.diagnostic("trailer_context_unavailable", "trailers", nil)
	}
}

func (n *navigationReader) contextEdges(v SyntaxValue, path string, depth int, seen map[Ref]bool) {
	g := n.g
	if !g.charge(depth) {
		return
	}
	switch v.Kind {
	case "reference":
		if v.Ref == nil {
			g.diagnostic("context_reference_unavailable", path, nil)
			return
		}
		if seen[*v.Ref] {
			return
		}
		seen[*v.Ref] = true
		if !n.node() {
			return
		}
		p := fmt.Sprintf("objects/%d:%d", v.Ref.Object, v.Ref.Generation)
		slot, resolved := g.slot(v, p, "", depth)
		object := SourceObject{Path: p, Slot: slot, PayloadState: "not_stream"}
		if slot.State == "unverified" {
			g.diagnostic("context_source_unavailable", p, v.Ref)
		}
		if resolved.Kind == "stream" {
			object.PayloadState = "unavailable"
			payload, known, err := g.w.contentStreamBytes(*v.Ref, resolved)
			if err != nil || !known {
				g.diagnostic("context_stream_unavailable", p, v.Ref)
			} else if int64(len(payload)) > g.w.limits.Bytes-n.decoded {
				g.err = errGraphByteLimit
			} else {
				n.decoded += int64(len(payload))
				object.Payload = g.copyBytes(payload)
				if g.err == nil {
					object.PayloadState = "decoded"
				}
			}
		}
		n.f.Context = append(n.f.Context, object)
		n.contextEdges(resolved, p, depth+1, seen)
	case "dictionary", "stream":
		if v.Duplicate {
			g.diagnostic("context_duplicate_keys", path, nil)
		}
		for _, key := range sortedSyntaxKeys(v.Dict) {
			if g.err != nil {
				break
			}
			n.contextEdges(v.Dict[key], fmt.Sprintf("%s/%x", path, []byte(key)), depth+1, seen)
		}
	case "array":
		for i, item := range v.Array {
			if g.err != nil {
				break
			}
			n.contextEdges(item, fmt.Sprintf("%s[%d]", path, i), depth+1, seen)
		}
	case "unverified":
		g.diagnostic("context_syntax_unavailable", path, nil)
	}
}
