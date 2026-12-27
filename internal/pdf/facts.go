package pdf

import (
	"strconv"
)

// EffectiveFacts describes the parser-selected document; it is not a conformance
// proof. Counts include only xref sections reached through offsets.
type EffectiveFacts struct {
	XRefKind                        string              `json:"xref_kind"`
	XRefSectionsSeen                int                 `json:"xref_sections_seen"`
	RevisionsSeen                   *int                `json:"revisions_seen"`
	XRefChainComplete               bool                `json:"xref_chain_complete"`
	ObjectStreamsUsed               bool                `json:"object_streams_used"`
	Linearized                      bool                `json:"linearized"`
	Linearization                   *LinearizationFacts `json:"linearization,omitempty"`
	Encryption                      EncryptionFacts     `json:"encryption"`
	Recovery                        RecoveryFacts       `json:"recovery"`
	RevisionChainPhysicallyVerified bool                `json:"revision_chain_physically_verified"`
	RevisionChainReason             string              `json:"revision_chain_reason,omitempty"`
	Revisions                       []RevisionFacts     `json:"revisions"`
	// XRefEntriesVerified is true when the physical cross-reference chain and its
	// entries were verified. It does not depend on the revision identity of a
	// linearized file, and it is not part of the published facts.
	XRefEntriesVerified bool `json:"-"`
	// XRefChainLimited says that a reader limit left the chain incomplete.
	XRefChainLimited bool `json:"-"`
}

type EncryptionFacts struct {
	State    string         `json:"state"`
	Handler  string         `json:"handler,omitempty"`
	Security *SecurityFacts `json:"security,omitempty"`
}

type RecoveryFacts struct {
	RepairOffset          int64                  `json:"repair_offset"`
	DiscardRecords        int                    `json:"discard_records"`
	SaturatedSources      int                    `json:"saturated_sources"`
	SaturatedTrailerKeys  int                    `json:"saturated_trailer_keys"`
	Reason                string                 `json:"reason"`
	NoRepairReadVerified  bool                   `json:"no_repair_read_verified"`
	NoRepairReadAttempted bool                   `json:"no_repair_read_attempted"`
	Refusal               *NoRepairRefusal       `json:"no_repair_refusal,omitempty"`
	Normalizations        NoRepairNormalizations `json:"normalizations"`
}

func (w *walker) effectiveFacts() (EffectiveFacts, error) {
	r := w.cpu.Read
	f := EffectiveFacts{XRefKind: "classic", ObjectStreamsUsed: r.UsingObjectStreams, Linearized: r.Linearized, Encryption: EncryptionFacts{State: "unencrypted"}, Recovery: RecoveryFacts{RepairOffset: r.RepairOffset, DiscardRecords: len(w.doc.Provenance.Replacements), SaturatedSources: len(w.doc.Provenance.Saturated), SaturatedTrailerKeys: len(w.doc.Provenance.SaturatedTrailerKeys)}}
	if r.UsingXRefStreams {
		f.XRefKind = "stream"
	}
	if r.Hybrid {
		f.XRefKind = "hybrid"
	}
	if w.cpu.Encrypt != nil {
		f.Encryption = EncryptionFacts{State: "decrypted_empty_password", Handler: "Standard"}
	}
	w.xrefCounts(&f)
	f.Recovery.Reason = "no_repair_not_requested"
	w.observeReaderProofs(&f)
	return f, w.ctx.Err()
}

// sectionLink returns the Prev or XRefStm entry of a trailer. A null value is the
// same as no entry (ISO 32000-1, 7.3.7).
func sectionLink(w *walker, trailer objectRawNode, key string) (objectRawNode, bool, error) {
	n, found, err := readerTopLevelEntry(w.ctx, w, trailer.data, key)
	if string(n.data) == "null" {
		return objectRawNode{}, false, err
	}
	return n, found, err
}

// xrefCounts walks syntax at startxref, Prev and XRefStm offsets. It never
// counts marker-looking bytes inside strings or stream payloads. A complete
// offset walk still does not establish full effective-trailer lineage.
func (w *walker) xrefCounts(f *EffectiveFacts) {
	w.rawTooLong = false
	defer func() { f.XRefChainLimited = !f.XRefChainComplete && (w.nodes > w.limits.Nodes || w.rawTooLong) }()
	offset, _, err := classicStartXRef(w.checkInput)
	if err != nil {
		return
	}
	type section struct {
		offset   int64
		revision bool
	}
	revisions := 0
	var primary []int64
	sections := map[int64]objectRawNode{}
	pending := []section{{offset, true}}
	seen := map[int64]bool{}
	for len(pending) > 0 {
		s := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		// The file starts with its header, so no section stands at offset 0.
		if seen[s.offset] || s.offset <= 0 || s.offset >= int64(len(w.checkInput)) {
			return
		}
		if err := w.budget(0); err != nil {
			return
		}
		seen[s.offset] = true
		l := objectRawLexer{w: w, data: w.checkInput[s.offset:], skipNestedCharges: true}
		word, err := l.word()
		if err != nil {
			return
		}
		if word == "xref" {
			for {
				word, err = l.word()
				if err != nil || word == "" {
					return
				}
				if word == "trailer" {
					break
				}
			}
		} else {
			// A cross-reference stream starts at an indirect-object header.
			if _, err = strconv.Atoi(word); err != nil {
				return
			}
			if word, err = l.word(); err != nil {
				return
			}
			if _, err = strconv.Atoi(word); err != nil {
				return
			}
			if word, err = l.word(); err != nil || word != "obj" {
				return
			}
		}
		node, err := l.value(0)
		if err != nil || node.kind != 'd' {
			return
		}
		if word != "trailer" {
			kind, found, err := readerTopLevelEntry(w.ctx, w, node.data, "Type")
			if err != nil || !found || !rawPDFNameIs(kind, "XRef") {
				return
			}
		}
		// Preserve the first physically present Info entry, including null and
		// wrong types that the generic trailer representation may drop.
		if w.doc.trailerInfo == nil {
			info, found, err := readerTopLevelEntry(w.ctx, w, node.data, "Info")
			if err != nil {
				return
			}
			if found {
				w.doc.trailerInfo = &info
			}
		}
		f.XRefSectionsSeen++
		w.doc.trailers = append(w.doc.trailers, node)
		sections[s.offset] = node
		if s.revision {
			revisions++
			primary = append(primary, s.offset)
		}
		for _, key := range []string{"Prev", "XRefStm"} {
			n, found, err := sectionLink(w, node, key)
			if err != nil {
				return
			}
			if !found {
				continue
			}
			next, err := strconv.ParseInt(string(n.data), 10, 64)
			if err != nil || next <= 0 {
				return
			}
			// The supplemental stream belongs to the table's revision. Its Prev
			// duplicates the table chain in some writers; only the primary follows it.
			if key == "Prev" && !s.revision {
				continue
			}
			pending = append(pending, section{next, key == "Prev"})
		}
	}
	f.XRefChainComplete = true
	w.doc.trailerInfoKnown = true
	if !w.linearizedRevisions(f, primary, sections) {
		return
	}
	if f.Linearization != nil {
		revisions-- // Annex F's first-page and main sections form one revision.
	}
	f.RevisionsSeen = &revisions
}
