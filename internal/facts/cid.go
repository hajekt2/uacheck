package facts

// CIDFont is the descendant of a composite font, which has its glyphs (ISO 32000-1, 9.7.4).
type CIDFont struct {
	// State says whether DescendantFonts has a dictionary. The others are empty when it has
	// none. Why has the reason when it is Unknown.
	State State
	Why   string
	// Object is written like "12 0 R", and empty for a dictionary inside another object.
	Object      string
	Subtype     RawEntry
	SystemInfo  SystemInfo
	CIDToGIDMap RawEntry
}

// SystemInfo is the CIDSystemInfo of a CIDFont or of the dictionary of a CMap (ISO 32000-1,
// 9.7.3). It names the character collection that the CIDs belong to.
type SystemInfo struct {
	RawEntry
	// The others are empty when that is no dictionary.
	Registry, Ordering, Supplement RawEntry
}

// RawEntry is the value of an entry in a dictionary, whatever its type is.
type RawEntry struct {
	// Kind is the type, such as "name" or "stream". It is empty when there is no value or it
	// is not known, and then Why has a reason in the second case.
	Kind, Why string
	Name      string // of a name
	Bytes     []byte // of a string, read-only
	Integer   *int64 // of an integer
}

// CIDFont is nil for a font that is not composite.
func (f *Font) CIDFont() *CIDFont { return f.cid }

func (r *fontReader) rawEntry(d dict, key string) (RawEntry, value) {
	v, why := r.get(d, key)
	return RawEntry{Kind: v.Kind, Why: why, Name: v.Name, Bytes: v.Bytes, Integer: v.Integer}, v
}

func (r *fontReader) systemInfo(d dict) SystemInfo {
	e, v := r.rawEntry(d, "CIDSystemInfo")
	info := SystemInfo{RawEntry: e}
	if e.Kind == "dictionary" {
		entries := r.newDict(v)
		info.Registry, _ = r.rawEntry(entries, "Registry")
		info.Ordering, _ = r.rawEntry(entries, "Ordering")
		info.Supplement, _ = r.rawEntry(entries, "Supplement")
	}
	return info
}

// WhySeveralDescendants is a reason in CIDFont. DescendantFonts has to be an array with one
// entry (ISO 32000-1, Table 121), and nothing says which one counts when there are more.
const WhySeveralDescendants = "several-descendant-fonts"

func (r *fontReader) cidFont(font dict) *CIDFont {
	list, why := r.get(font, "DescendantFonts")
	switch {
	case why != "":
		return &CIDFont{Why: why}
	case len(list.Array) == 0: // or it is no array
		return &CIDFont{State: Absent}
	case len(list.Array) > 1:
		return &CIDFont{Why: WhySeveralDescendants}
	}
	v, why := r.resolve(list.Array[0])
	switch {
	case why != "":
		return &CIDFont{Why: why}
	case v.Kind != "dictionary":
		return &CIDFont{State: Absent}
	}
	c, d := &CIDFont{State: Present}, r.newDict(v)
	if v.ref != nil && v.ref.Generation <= maxGeneration {
		c.Object = objectName(*v.ref)
	}
	c.Subtype, _ = r.rawEntry(d, "Subtype")
	c.SystemInfo = r.systemInfo(d)
	c.CIDToGIDMap, _ = r.rawEntry(d, "CIDToGIDMap")
	return c
}
