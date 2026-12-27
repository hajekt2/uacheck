package fonts

import (
	"context"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// The rules in this file implement ISO 14289-1, 7.21.3.3. They are about the CMaps that say
// which glyphs the text of a composite font shows: the one in its Encoding, and those that
// it builds on through UseCMap or usecmap. As in encoding.go, invisible text counts.
//
// ISO 32000-1, 9.7.5.1, counts a ToUnicode CMap as a special type of CMap, and 9.10.3 allows
// it to build on another one of its kind. This clause says "a CMap" and is about composite
// fonts. The text does not settle whether it forbids that. So PredefinedReferences is
// undecided about such a ToUnicode CMap, and the other two rules do not look at ToUnicode: its
// WMode has no meaning (9.10.3).

// predefined has the names in ISO 32000-1, Table 118.
var predefined = strings.Fields(`
GB-EUC-H GB-EUC-V GBpc-EUC-H GBpc-EUC-V GBK-EUC-H GBK-EUC-V GBKp-EUC-H GBKp-EUC-V GBK2K-H GBK2K-V
UniGB-UCS2-H UniGB-UCS2-V UniGB-UTF16-H UniGB-UTF16-V
B5pc-H B5pc-V HKscs-B5-H HKscs-B5-V ETen-B5-H ETen-B5-V ETenms-B5-H ETenms-B5-V CNS-EUC-H CNS-EUC-V
UniCNS-UCS2-H UniCNS-UCS2-V UniCNS-UTF16-H UniCNS-UTF16-V
83pv-RKSJ-H 90ms-RKSJ-H 90ms-RKSJ-V 90msp-RKSJ-H 90msp-RKSJ-V 90pv-RKSJ-H Add-RKSJ-H Add-RKSJ-V
EUC-H EUC-V Ext-RKSJ-H Ext-RKSJ-V H V
UniJIS-UCS2-H UniJIS-UCS2-V UniJIS-UCS2-HW-H UniJIS-UCS2-HW-V UniJIS-UTF16-H UniJIS-UTF16-V
KSC-EUC-H KSC-EUC-V KSCms-UHC-H KSCms-UHC-V KSCms-UHC-HW-H KSCms-UHC-HW-V KSCpc-EUC-H
UniKS-UCS2-H UniKS-UCS2-V UniKS-UTF16-H UniKS-UTF16-V
Identity-H Identity-V`)

func isPredefined(name string) bool { return slices.Contains(predefined, name) }

// firstOther returns the first name that is not predefined.
func firstOther(names []string) (string, bool) {
	i := slices.IndexFunc(names, func(name string) bool { return !isPredefined(name) })
	if i < 0 {
		return "", false
	}
	return names[i], true
}

// syntaxUnknown is the reason when the data of a CMap was read but not understood.
const syntaxUnknown = "cmap-syntax-unknown"

const (
	unreadCMap   = " could not be read: it is damaged, too large, or in a format that uacheck does not read."
	keepMappings = " Every character code of the text has to keep its glyph. If that is not possible, generate the font and the text again together."
)

// cmapAnswer is an answer about one CMap of a font, with what tells the CMap apart.
func cmapAnswer(outcome rule.Outcome, c *facts.CMap, name, code, message string) answer {
	a := answer{outcome, code, message, map[string]any{}}
	if c.Object != "" {
		a.values["cmap_object"] = c.Object
	}
	if name != "" && len(name) <= rule.MaxFont {
		a.values["cmap"] = rule.EscapeName(name)
	}
	return a
}

// aboutCMaps asks about each CMap of a composite font, first the one in Encoding and then its
// bases, which are those that it builds on. The font gets the first of the most serious
// answers.
func aboutCMaps(ctx context.Context, doc *facts.Document, id string, judge func(c *facts.CMap, base bool, subject string) answer) (rule.Result, error) {
	return fontsOfType(ctx, doc, id, "Type0", func(f *facts.Font) answer { return aboutEncoding(f, judge) })
}

func aboutEncoding(f *facts.Font, judge func(c *facts.CMap, base bool, subject string) answer) answer {
	list, more := f.CMaps()
	var worst answer
	take := func(a answer) { worst = worse(worst, a) }
	for i, c := range list {
		subject := "The CMap of this composite font"
		if i > 0 {
			subject = "Another CMap that the CMap of this composite font builds on"
		}
		take(judge(c, i > 0, subject))
	}
	if more {
		take(answer{rule.OutcomeUndecided, "cmap-chain-limit", "The CMap of this composite font builds on more CMaps than uacheck reads.", nil})
	}
	return worst
}

// worse returns the more serious answer, or the first of two that are equal.
func worse(a, b answer) answer {
	if severity(b.outcome) > severity(a.outcome) {
		return b
	}
	return a
}

func severity(o rule.Outcome) int {
	return slices.Index([]rule.Outcome{"", rule.OutcomePass, rule.OutcomeUndecided, rule.OutcomeFail}, o)
}

// merge is how to get rid of a reference. It is no use to embed the other CMap, because a
// reference to that is wrong too.
const merge = " Copy the codespace ranges and mappings of the other CMap into the one that refers to it, except for codes that are mapped there already. Then remove UseCMap and usecmap there."

// EmbeddedCMap requires that each CMap is predefined or in the file. What is in the file
// has to be a CMap file, but whether its mappings are right is not looked at.
func EmbeddedCMap(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutCMaps(ctx, doc, "cmap-predefined-or-embedded", func(c *facts.CMap, base bool, subject string) answer {
		switch {
		case c.Kind == facts.CMapUnknown:
			return answer{rule.OutcomeUndecided, c.Why, subject + unreadCMap, nil}
		case c.Kind == facts.CMapMissing:
			return answer{rule.OutcomeFail, "cmap-missing", "This composite font has no Encoding, which would name or contain its CMap." + keepMappings, nil}
		case c.Kind == facts.CMapInvalid && base: // PredefinedReferences reports it
			return answer{}
		case c.Kind == facts.CMapInvalid:
			return answer{rule.OutcomeFail, "cmap-invalid", "The Encoding of this composite font is neither the name of a CMap nor a stream with one." + keepMappings, nil}
		case c.Kind == facts.CMapNamed && isPredefined(c.Name):
			return answer{outcome: rule.OutcomePass}
		case c.Kind == facts.CMapNamed && base:
			return cmapAnswer(rule.OutcomeFail, c, c.Name, "base-cmap-not-embedded", subject+" is neither predefined nor in the file. To embed it would not be enough."+merge+keepMappings)
		case c.Kind == facts.CMapNamed:
			return cmapAnswer(rule.OutcomeFail, c, c.Name, "cmap-not-embedded", subject+" is neither predefined nor in the file. Embed it as a stream in Encoding. The name of another CMap can change the text."+keepMappings)
		case c.External:
			return cmapAnswer(rule.OutcomeFail, c, c.Name, "cmap-external", subject+" has its data in another file. Put the data into the stream."+keepMappings)
		case noCMapFile(c):
			return cmapAnswer(rule.OutcomeFail, c, c.Name, "cmap-invalid", subject+" is a stream whose data is no CMap file: it has no begincmap."+keepMappings)
		}
		return worse(allReferencesKnown(c, subject), embeddedBases(c, subject))
	})
}

// embeddedBases looks at the names in front of usecmap. A CMap that is not predefined is in the
// file when it is the one in UseCMap, which has an answer of its own.
//
// ISO 32000-1, 9.7.5.4, wants UseCMap to identify every CMap in front of usecmap. When it does
// not identify a predefined one, no CMap is missing. But the clause wants a CMap to be embedded
// "as described in" 9.7.5, and does not say whether that makes this an answer too.
func embeddedBases(c *facts.CMap, subject string) answer {
	var worst answer
	if c.File == nil {
		return worst
	}
	for _, name := range c.File.Uses {
		switch {
		case c.Base != nil && (c.Base.Kind == facts.CMapUnknown || isPredefined(name) && c.Base.Kind == facts.CMapNamed && c.Base.Name == name):
		case isPredefined(name) && (c.Base == nil || c.Base.Kind != facts.CMapStream || named(c.Base, name) == facts.Absent):
			worst = cmapAnswer(rule.OutcomeUndecided, c, name, "base-cmap-not-identified", subject+" builds on a predefined one in its data (usecmap), but UseCMap does not identify that. ISO 32000-1 requires it. ISO 14289-1 does not say clearly whether a CMap without it counts as embedded.")
		case c.Base == nil || c.Base.Kind != facts.CMapStream:
			return cmapAnswer(rule.OutcomeFail, c, name, "base-cmap-not-embedded", subject+" builds on another one (usecmap) that is neither predefined nor in the file. To embed it would not be enough."+merge+keepMappings)
		case named(c.Base, name) == facts.Absent:
			return cmapAnswer(rule.OutcomeFail, c, name, "base-cmaps-differ", subject+" builds on one CMap in its data (usecmap) and on another in its dictionary (UseCMap). The one in its data is neither predefined nor in the file. To embed it would not be enough. Find out which of the two gives the text its glyphs."+merge+keepMappings)
		case named(c.Base, name) == facts.Unknown:
			worst = cmapAnswer(rule.OutcomeUndecided, c, name, "base-cmap-name-unclear", subject+" builds on another one in its data (usecmap). uacheck does not know whether that is the one in UseCMap, because the name of that is missing, unreadable, or not the same in its dictionary and data.")
		}
	}
	return worst
}

// named says whether an embedded CMap has this name. It is unknown when the dictionary and the
// data do not agree about that, or do not tell.
func named(c *facts.CMap, name string) facts.State {
	if c.NameWhy != "" || c.File == nil || !c.File.NameKnown {
		return facts.Unknown
	}
	names := slices.DeleteFunc([]string{c.Name, c.File.Name}, func(n string) bool { return n == "" })
	same := slices.Contains(names, name)
	switch {
	case len(names) == 0, same && slices.ContainsFunc(names, func(n string) bool { return n != name }):
		return facts.Unknown
	case same:
		return facts.Present
	}
	return facts.Absent
}

// noCMapFile says that a stream proves to be something else than a CMap.
func noCMapFile(c *facts.CMap) bool {
	return c.File != nil && c.File.Complete && !c.File.Begins
}

// allReferencesKnown passes an embedded CMap when its data hides no reference to another one.
func allReferencesKnown(c *facts.CMap, subject string) answer {
	switch {
	case c.FileWhy != "":
		return cmapAnswer(rule.OutcomeUndecided, c, c.Name, c.FileWhy, subject+unreadCMap)
	case !c.File.UsesKnown:
		return cmapAnswer(rule.OutcomeUndecided, c, c.Name, syntaxUnknown, subject+" has something in its data that uacheck does not understand, so it may build on another CMap.")
	}
	return answer{outcome: rule.OutcomePass}
}

// PredefinedReferences requires that an embedded CMap refers only to predefined ones, in the
// UseCMap of its dictionary and with usecmap in its data. So another embedded CMap is wrong
// there.
func PredefinedReferences(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	encoding := func(c *facts.CMap, base bool, subject string) answer {
		if noCMapFile(c) {
			return answer{} // EmbeddedCMap reports it
		}
		return references(c, base, subject)
	}
	return fontsOfType(ctx, doc, "cmap-references-only-predefined-cmaps", "Type0", func(f *facts.Font) answer {
		return worse(aboutEncoding(f, encoding), unicodeReferences(f.ToUnicode()))
	})
}

func references(c *facts.CMap, base bool, subject string) answer {
	switch {
	case c.Kind != facts.CMapStream && base:
		return answer{} // the answer about the CMap with the reference says it all
	case c.Kind == facts.CMapUnknown:
		return answer{rule.OutcomeUndecided, c.Why, subject + unreadCMap, nil}
	case c.Kind == facts.CMapNamed && !isPredefined(c.Name):
		return cmapAnswer(rule.OutcomeUndecided, c, c.Name, "cmap-not-embedded", subject+" is neither predefined nor in the file, so uacheck does not know whether it builds on another one.")
	case c.Kind != facts.CMapStream:
		return answer{}
	}
	if c.File != nil {
		if name, found := firstOther(c.File.Uses); found {
			return cmapAnswer(rule.OutcomeFail, c, name, "cmap-reference-not-predefined", subject+" builds on another one (usecmap) that is not predefined."+merge+keepMappings)
		}
	}
	if a := entryReference(c, subject); a.outcome != "" {
		return a
	}
	if c.External {
		return cmapAnswer(rule.OutcomeUndecided, c, c.Name, "cmap-external", subject+" has its data in another file, so uacheck does not know whether it builds on another one.")
	}
	return allReferencesKnown(c, subject)
}

// unicodeReferences looks at a ToUnicode CMap. Only a reference that would be wrong for another
// CMap, or one that may be there, needs an answer.
func unicodeReferences(c *facts.CMap) answer {
	if c == nil || c.Kind != facts.CMapStream && c.Kind != facts.CMapUnknown {
		return answer{}
	}
	const subject = "The ToUnicode CMap of this composite font"
	a := references(c, false, subject)
	switch a.outcome {
	case rule.OutcomePass:
		return answer{}
	case rule.OutcomeFail:
		a.outcome, a.code = rule.OutcomeUndecided, "tounicode-reference"
		a.message = subject + " refers to something else than a predefined CMap, in UseCMap or with usecmap. ISO 14289-1 does not say clearly whether it forbids that for ToUnicode too."
	}
	return a
}

// entryReference looks at UseCMap, and has no answer when that is right or not there.
//
// An embedded CMap there can be a copy of the predefined one whose name it has. The clause
// does not say whether that is one of "those listed", so it is undecided.
func entryReference(c *facts.CMap, subject string) answer {
	other := c.Base
	switch {
	case other == nil, other.Kind == facts.CMapNamed && isPredefined(other.Name):
		return answer{}
	case other.Kind == facts.CMapUnknown:
		return cmapAnswer(rule.OutcomeUndecided, c, "", other.Why, subject+" has a UseCMap that could not be read.")
	case other.Kind == facts.CMapInvalid:
		return cmapAnswer(rule.OutcomeFail, c, "", "cmap-reference-invalid", subject+" has a UseCMap that is neither the name of a predefined CMap nor a stream. Remove it if this CMap has all its mappings itself."+keepMappings)
	case other.Kind == facts.CMapNamed:
		return cmapAnswer(rule.OutcomeFail, c, other.Name, "cmap-reference-not-predefined", subject+" builds on another one (UseCMap) that is not predefined."+merge+keepMappings)
	}
	names := []string{other.Name}
	if other.File != nil {
		names = append(names, other.File.Name)
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !isPredefined(name) })
	unnamed := other.NameWhy != "" || other.File == nil || !other.File.NameKnown
	switch {
	case slices.ContainsFunc(names, func(name string) bool { return !contradicts(other, name) }):
		return cmapAnswer(rule.OutcomeUndecided, c, other.Name, "cmap-reference-copy", subject+" builds on another one in the file (UseCMap) that has the name of a predefined CMap. uacheck does not know whether it is the same.")
	case unnamed && (other.Name == "" || len(names) > 0):
		return cmapAnswer(rule.OutcomeUndecided, c, "", "cmap-reference-unnamed", subject+" builds on another one in the file (UseCMap) whose name could not be read.")
	case len(names) > 0:
		return cmapAnswer(rule.OutcomeFail, c, names[0], "cmap-reference-not-predefined", subject+" builds on another one in the file (UseCMap) that has the name of a predefined CMap, but is not the same: its data has another writing mode or is no CMap file."+merge+keepMappings)
	}
	return cmapAnswer(rule.OutcomeFail, c, other.Name, "cmap-reference-not-predefined", subject+" builds on another one (UseCMap) that is not predefined."+merge+keepMappings)
}

// contradicts says that an embedded CMap cannot be the predefined one with this name. The last
// letter of these names is the writing mode (ISO 32000-1, 9.7.5.2). Only the one in the data
// counts, because the data is the CMap. The mappings are not compared.
func contradicts(c *facts.CMap, name string) bool {
	if noCMapFile(c) {
		return true
	}
	if c.File == nil || !c.File.WModeKnown {
		return false
	}
	want := int64(0)
	if strings.HasSuffix(name, "V") {
		want = 1
	}
	return orZero(c.File.WMode) != want
}

// orZero returns the writing mode that a missing WMode means.
func orZero(mode *int64) int64 {
	if mode == nil {
		return 0
	}
	return *mode
}

// SameWritingMode requires that the dictionary of an embedded CMap and its data have the
// same WMode. Without one it is 0 in both (ISO 32000-1, Table 120, and PostScript Language
// Reference, third edition, Table 5.18).
func SameWritingMode(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return aboutCMaps(ctx, doc, "cmap-writing-mode-consistent", func(c *facts.CMap, _ bool, subject string) answer {
		switch file := c.File; {
		case c.Kind == facts.CMapUnknown:
			return answer{rule.OutcomeUndecided, c.Why, subject + unreadCMap, nil}
		case c.Kind != facts.CMapStream || c.External || noCMapFile(c):
			return answer{} // the clause is about embedded CMaps
		case file == nil || !file.Begins:
			return cmapAnswer(rule.OutcomeUndecided, c, c.Name, c.FileWhy, subject+unreadCMap)
		case c.WMode.State == facts.Unknown:
			return cmapAnswer(rule.OutcomeUndecided, c, c.Name, c.WMode.Why, subject+" has a WMode in its dictionary that could not be read.")
		case c.WMode.State == facts.Present && c.WMode.Value == nil:
			return cmapAnswer(rule.OutcomeFail, c, c.Name, "writing-mode-invalid", subject+" has a WMode in its dictionary that is no integer."+setWMode)
		case !file.WModeKnown && c.FileWhy != "":
			return cmapAnswer(rule.OutcomeUndecided, c, c.Name, c.FileWhy, subject+unreadCMap)
		case !file.WModeKnown:
			return cmapAnswer(rule.OutcomeUndecided, c, c.Name, syntaxUnknown, subject+" has something in its data that uacheck does not understand, so its WMode there is not known.")
		}
		dictionary, data, missing := orZero(c.WMode.Value), orZero(c.File.WMode), ""
		switch {
		case c.WMode.Value == nil:
			missing = " The dictionary has none, which means 0."
		case c.File.WMode == nil:
			missing = " The data has none, which means 0."
		}
		if dictionary == data {
			return answer{outcome: rule.OutcomePass}
		}
		a := cmapAnswer(rule.OutcomeFail, c, c.Name, "writing-modes-differ", subject+" has another writing mode (WMode) in its dictionary than in its data."+missing+setWMode)
		a.values["dictionary_wmode"], a.values["data_wmode"] = dictionary, data
		return a
	})
}

const setWMode = " Find out whether the text runs horizontally (0) or vertically (1), and give both that WMode. Keep the mappings of the CMap."
