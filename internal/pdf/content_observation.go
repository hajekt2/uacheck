package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
)

// ContentObservation is a bounded inventory of all selected objects, including
// unreachable objects. No payload decoding or accessibility decision is implied.
type ContentObservation struct {
	Schema            string            `json:"schema"`
	Complete          bool              `json:"complete"`
	SourcesComplete   bool              `json:"sources_complete"`
	OperatorsComplete bool              `json:"operators_complete"`
	Certificate       bool              `json:"no_repair_verified"`
	CatalogLang       GraphSlot         `json:"catalog_lang"`
	CatalogMarkInfo   GraphSlot         `json:"catalog_mark_info"`
	InfoTitle         GraphSlot         `json:"info_title"`
	Trailers          []ContentTrailer  `json:"trailers"`
	Objects           []ContentSource   `json:"objects"`
	Diagnostics       []GraphDiagnostic `json:"diagnostics"`
}

type ContentSource struct {
	Ref      Ref          `json:"ref"`
	Source   ObjectSource `json:"source"`
	Slot     GraphSlot    `json:"slot"`
	Complete bool         `json:"complete"`
}

// Selected is true only for the terminal startxref section. Omitted IDs are
// retained as absent, never inherited from a previous revision or supplement.
type ContentTrailer struct {
	Offset             int64     `json:"offset"`
	Kind               string    `json:"kind"`
	Selected           bool      `json:"selected"`
	PhysicallyVerified bool      `json:"physically_verified"`
	Slot               GraphSlot `json:"slot"`
	ID                 GraphSlot `json:"id"`
	Equal              *bool     `json:"id_equal,omitempty"`
}

// ObserveContent requests certification before taking any content/source
// snapshots. Ordinary Read, ReadStructure and ContentSyntax do not call it.
// Like Document's other reader APIs this method is not safe for concurrent use.
func (d *Document) ObserveContent(ctx context.Context) error {
	if err := metadataContext(ctx); err != nil {
		return err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return err
	}
	if err := d.VerifyNoRepair(ctx); err != nil {
		return err
	}
	s, err := d.StructureSyntax(ctx)
	if err != nil {
		return err
	}
	limits := ContentLimits{Depth: d.reader.limits.Depth, Events: min(10000, d.reader.limits.Nodes), Work: d.reader.limits.Nodes, Bytes: d.reader.limits.Bytes}
	c, err := d.contentSyntax(ctx, s, limits, contentTraceFull, nil)
	if err != nil {
		return err
	}
	f, err := d.ContentSources(ctx, c, GraphLimits{Depth: d.reader.limits.Depth, Nodes: min(10000, d.reader.limits.Nodes), Work: d.reader.limits.Nodes})
	if err != nil {
		return err
	}
	d.Structure, d.Content, d.ContentObservation = s, c, f
	return nil
}

// ContentSources retains full typed dictionaries with unexpanded reference
// edges. Each selected object has its own identity-checked record. Limits and
// malformed sources leave explicit partial records and diagnostics.
func (d *Document) ContentSources(ctx context.Context, content *ContentFacts, limits GraphLimits) (*ContentObservation, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	if limits.Depth <= 0 || limits.Depth > d.reader.limits.Depth || limits.Nodes <= 0 || limits.Nodes > d.reader.limits.Nodes || limits.Work <= 0 || (limits.Work-1)/8 >= d.reader.limits.Nodes {
		return nil, fmt.Errorf("invalid content source limits")
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	g := &graphReader{w: *d.reader, cache: map[Ref]SyntaxValue{}, identities: map[Ref]bool{}, sources: map[int]ObjectSource{}, facts: &StructureFacts{Complete: true, Diagnostics: []GraphDiagnostic{}}}
	g.w.ctx, g.w.nodes = ctx, 0
	g.w.limits.Depth, g.w.limits.Nodes = limits.Depth, limits.Work
	f := &ContentObservation{Schema: "content-observation-1", Certificate: d.Facts.Recovery.NoRepairReadVerified, CatalogLang: GraphSlot{State: "unverified"}, CatalogMarkInfo: GraphSlot{State: "unverified"}, InfoTitle: GraphSlot{State: "unverified"}, Objects: []ContentSource{}, Trailers: []ContentTrailer{}}
	for _, src := range d.Objects {
		if !g.charge(0) {
			break
		}
		g.sources[src.Object] = src
	}
	terminal, _, terminalErr := classicStartXRef(g.w.checkInput)
	for _, revision := range d.Facts.Revisions {
		for _, section := range revision.Sections {
			if !g.charge(0) {
				break
			}
			path := fmt.Sprintf("trailers/%d", section.Offset)
			t := ContentTrailer{Offset: section.Offset, Kind: section.Kind, Selected: terminalErr == nil && section.Offset == terminal, PhysicallyVerified: revision.PhysicallyVerified, Slot: GraphSlot{State: "unverified"}, ID: GraphSlot{State: "unverified"}}
			if revision.PhysicallyVerified {
				raw, err := g.w.contentTrailer(section.Offset, section.Kind)
				if err != nil {
					var syntaxError objectRawSyntaxError
					if errors.As(err, &syntaxError) {
						g.diagnostic("source_syntax_invalid", path, nil)
					} else {
						// Retain resource stops from both the physical scan and
						// typed decoding. They must not become syntax failures.
						g.err = err
					}
					g.diagnostic("trailer_source_unavailable", path, nil)
				} else {
					g.contentSourceShape(raw, path, 0)
					t.Slot, _ = g.slot(raw, path, "dictionary", 0)
					t.ID, _ = g.slot(raw.Dict["ID"], path+"/ID", "array", 0)
					// IDs are direct string pairs in standard trailer syntax. Retain every
					// other shape intact, but do not manufacture an equality observation.
					id := raw.Dict["ID"]
					if id.Kind == "array" && len(id.Array) == 2 && id.Array[0].Kind == "string" && id.Array[1].Kind == "string" && t.ID.State == "present" {
						equal := bytes.Equal(id.Array[0].Bytes, id.Array[1].Bytes)
						t.Equal = &equal
					}
				}
			} else {
				g.diagnostic("trailer_identity_unverified", path, nil)
			}
			f.Trailers = append(f.Trailers, t)
		}
	}
	if len(f.Trailers) == 0 {
		g.diagnostic("trailer_source_unavailable", "trailers", nil)
	}
	for _, src := range d.Objects {
		if !g.charge(0) {
			break
		}
		if src.Free {
			continue
		}
		if len(f.Objects) >= limits.Nodes {
			g.err = errGraphNodeLimit
			break
		}
		if src.Generation == nil {
			g.diagnostic("object_generation_unavailable", "objects", nil)
			continue
		}
		ref := Ref{src.Object, *src.Generation}
		path := fmt.Sprintf("objects/%d:%d", ref.Object, ref.Generation)
		before := len(g.facts.Diagnostics)
		slot, v := g.slot(SyntaxValue{Kind: "reference", Ref: &ref}, path, "", 0)
		g.contentSourceShape(v, path, 0)
		complete := g.err == nil && slot.State != "unverified" && len(g.facts.Diagnostics) == before
		f.Objects = append(f.Objects, ContentSource{Ref: ref, Source: src, Slot: slot, Complete: complete})
		if d.CatalogRef != nil && ref == *d.CatalogRef {
			if v.Kind == "dictionary" && complete {
				f.CatalogLang = g.textField(v, "Lang", "catalog", 0)
				f.CatalogMarkInfo = g.field(v, "MarkInfo", "catalog", "dictionary", 0)
			} else {
				g.diagnostic("catalog_source_unavailable", "catalog", &ref)
			}
		}
		if d.InfoRef != nil && ref == *d.InfoRef && v.Kind == "dictionary" && complete {
			f.InfoTitle = g.textField(v, "Title", "info", 0)
		}
	}
	// Trailer Info absence is separate from an unavailable or wrong-type source.
	if d.InfoRef == nil && d.Facts.RevisionChainPhysicallyVerified && d.trailerInfoKnown && d.trailerInfo == nil {
		f.InfoTitle = GraphSlot{State: "absent"}
	}
	if g.err != nil {
		g.diagnostic("content_source_resource_stop", "content_observation", nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.Diagnostics = g.facts.Diagnostics
	f.SourcesComplete = g.err == nil && g.facts.Complete
	f.OperatorsComplete = content != nil && content.Schema == "content-2" && content.OperatorsComplete != nil && *content.OperatorsComplete
	if content != nil {
		for _, c := range content.Contexts {
			if c.Operators == nil || !c.Operators.Complete {
				f.OperatorsComplete = false
			}
		}
	}
	f.Complete = f.SourcesComplete && f.OperatorsComplete && f.Certificate && d.Provenance.RevisionLineageKnown
	return f, nil
}

// Reparse only the dictionary at an already physically verified xref section.
// This retains explicit null and duplicate keys that a parser map can drop.
func (w *walker) contentTrailer(offset int64, kind string) (SyntaxValue, error) {
	if offset < 0 || offset >= int64(len(w.checkInput)) {
		return SyntaxValue{}, fmt.Errorf("trailer_offset_invalid")
	}
	l := objectRawLexer{w: w, data: w.checkInput[offset:], skipNestedCharges: true}
	if kind == "classic" {
		for {
			word, err := l.word()
			if err != nil {
				return SyntaxValue{}, err
			}
			if word == "trailer" {
				break
			}
			if word == "" {
				return SyntaxValue{}, fmt.Errorf("trailer_missing")
			}
		}
	} else {
		for range 3 {
			if _, err := l.word(); err != nil {
				return SyntaxValue{}, err
			}
		}
	}
	raw, err := l.value(0)
	if err != nil {
		return SyntaxValue{}, err
	}
	return syntaxValue(w, raw, 0)
}

func (g *graphReader) contentSourceShape(v SyntaxValue, path string, depth int) {
	if !g.charge(depth) {
		return
	}
	if v.Duplicate {
		g.diagnostic("source_duplicate_keys", path, nil)
	}
	if v.Kind == "unverified" {
		g.diagnostic("source_syntax_unavailable", path, nil)
	}
	if v.Kind == "invalid" {
		g.diagnostic("source_syntax_invalid", path, nil)
	}
	for _, key := range sortedSyntaxKeys(v.Dict) {
		if g.err != nil {
			break
		}
		g.contentSourceShape(v.Dict[key], fmt.Sprintf("%s/%x", path, []byte(key)), depth+1)
	}
	for i, item := range v.Array {
		if g.err != nil {
			break
		}
		g.contentSourceShape(item, fmt.Sprintf("%s[%d]", path, i), depth+1)
	}
}
