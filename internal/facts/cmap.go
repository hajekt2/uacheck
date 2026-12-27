package facts

import "ua1.dev/uacheck/internal/pdf"

// CMap is one of a composite font: the one in Encoding, which tells which glyphs its text
// shows (ISO 32000-1, 9.7.5), the one in ToUnicode (9.10.3), or another that one of these
// builds on.
type CMap struct {
	Kind CMapKind
	// Why is the reason when Kind is CMapUnknown.
	Why string
	// Name is that of a CMapNamed or, for a CMapStream, the CMapName in its dictionary. It
	// is empty when there is none or it is not known, and then NameWhy has a reason in the
	// second case.
	Name    string
	NameWhy string

	// The others are only for a CMapStream.

	// Object is the stream, written like "12 0 R".
	Object string
	// WMode and SystemInfo are entries of its dictionary.
	WMode      WMode
	SystemInfo SystemInfo
	// Base is the CMap in its UseCMap entry, nil when it has none. Bases can form a circle.
	Base *CMap
	// External says that the data is in another file. File is what the data declares, nil
	// when it is not known. FileWhy has a reason when that is not known, or not all of it.
	External bool
	File     *pdf.CMapFile
	FileWhy  string
}

// CMapKind is how a font or CMap gives a CMap.
type CMapKind int

const (
	CMapUnknown CMapKind = iota
	CMapMissing          // there is no entry
	CMapInvalid          // the entry is neither a name nor a stream
	CMapNamed
	CMapStream
)

// WMode is the entry of a dictionary for the writing mode. State is Present for any value,
// and Value is nil when that is no integer.
type WMode struct {
	State State
	Value *int64
	Why   string // the reason when State is Unknown
}

// WhyCMapLimit is a reason in FileWhy: the CMaps of the document take more work than
// uacheck does.
const WhyCMapLimit = "cmap-limit"

// maxCMapSteps bounds the work on the data of the CMaps of one document. It is no part of
// maxFontSteps, because it must not take anything from the pages. A CMap of the largest
// size with a short token for every four bytes takes about 400,000.
const maxCMapSteps = 16 << 20

// maxUnicodeSteps is the same for ToUnicode CMaps. Nearly every font has one, and they must not
// take the steps of those that decide which glyphs a text shows. It is enough for about 250
// MiB, which the reader keeps in memory.
const maxUnicodeSteps = 8 << 20

// maxBases is the most CMaps that CMaps returns. A CMap can build on others in up to five
// levels (Adobe Technical Note 5014, usecmap).
const maxBases = 8

// CMaps returns the CMap in the Encoding of a composite font and those that it builds on,
// each once. There are none for another font. More says that others follow.
func (f *Font) CMaps() (list []*CMap, more bool) {
	seen := map[*CMap]bool{}
	for c := f.cmap; c != nil && !seen[c]; c = c.Base {
		if len(list) == maxBases {
			return list, true
		}
		seen[c] = true
		list = append(list, c)
	}
	return list, false
}

// ToUnicode is the CMap in the ToUnicode of a composite font, and nil for another font.
func (f *Font) ToUnicode() *CMap { return f.unicode }

// cmapReader has the CMaps of one kind that were read. Many fonts can share one.
type cmapReader struct {
	steps pdf.ContentSteps // left of maxCMapSteps or maxUnicodeSteps
	seen  map[pdf.Ref]*CMap
}

func newCMapReader(steps int) cmapReader {
	return cmapReader{steps: pdf.ContentSteps{Left: steps}, seen: map[pdf.Ref]*CMap{}}
}

// cmap reads the CMap of an entry and those that it builds on.
func (r *fontReader) cmap(from *cmapReader, d dict, key string) *CMap {
	first, base := r.oneCMap(from, d, key)
	for c := first; base != nil; c = c.Base {
		c.Base, base = r.oneCMap(from, *base, "UseCMap")
	}
	return first
}

// oneCMap returns the dictionary with UseCMap too, when there is one that was not read
// before.
func (r *fontReader) oneCMap(from *cmapReader, d dict, key string) (*CMap, *dict) {
	v, why := r.get(d, key)
	switch {
	case why != "":
		return &CMap{Why: why}, nil
	case v.Kind == "":
		return &CMap{Kind: CMapMissing}, nil
	case v.Kind == "name":
		return &CMap{Kind: CMapNamed, Name: v.Name}, nil
	case v.Kind != "stream":
		return &CMap{Kind: CMapInvalid}, nil
	}
	if c := from.seen[*v.ref]; c != nil {
		return c, nil
	}
	c := &CMap{Kind: CMapStream, WMode: WMode{State: Present}}
	from.seen[*v.ref] = c
	if v.ref.Generation <= maxGeneration {
		c.Object = objectName(*v.ref)
	}
	entries := r.newDict(v)
	name, why := r.get(entries, "CMapName", "name")
	c.Name, c.NameWhy = name.Name, why
	mode, why := r.get(entries, "WMode")
	switch {
	case why != "":
		c.WMode = WMode{State: Unknown, Why: why}
	case mode.Kind == "":
		c.WMode.State = Absent
	case mode.Kind == "integer":
		c.WMode.Value = mode.Integer
	}
	c.SystemInfo = r.systemInfo(entries)
	other, why := r.get(entries, "F")
	c.External = other.Kind == "string" || other.Kind == "dictionary"
	if c.FileWhy = why; why == "" && !c.External {
		c.File, c.FileWhy = r.cmapFile(from, *v.ref)
	}
	if base, why := r.get(entries, "UseCMap"); why == "" && base.Kind == "" {
		return c, nil
	}
	return c, &entries
}

// cmapFile returns what is known, with a reason when that is not all.
func (r *fontReader) cmapFile(from *cmapReader, ref pdf.Ref) (*pdf.CMapFile, string) {
	if from.steps.Left <= 0 {
		return nil, WhyCMapLimit
	}
	file, known, err := r.doc.CMapFile(r.ctx, ref, &from.steps)
	r.source.note(err)
	switch {
	case known && file.Complete:
		return file, ""
	case from.steps.Left <= 0:
		return file, WhyCMapLimit
	}
	return file, WhyUnreadable
}
