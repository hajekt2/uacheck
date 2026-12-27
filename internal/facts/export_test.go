package facts

import "context"

// LimitGlyphNames reads the fonts with fewer steps for Differences, for tests of the rules
// that use them.
func (d *Document) LimitGlyphNames(ctx context.Context, steps int) error {
	fonts, err := d.readFonts(ctx, nil, maxFontSteps, steps, maxCMapSteps, maxUnicodeSteps)
	d.fonts = fonts
	return err
}

// LimitCMaps reads the fonts with fewer steps for the data of the CMaps in Encoding, and in
// ToUnicode.
func (d *Document) LimitCMaps(ctx context.Context, encodings, unicode int) error {
	fonts, err := d.readFonts(ctx, nil, maxFontSteps, maxNameSteps, encodings, unicode)
	d.fonts = fonts
	return err
}

// LimitText reads the fonts with fewer steps for the codes that text shows, and for what
// these mean.
func (d *Document) LimitText(ctx context.Context, notes, maps int) error {
	var err error
	if d.fonts, err = d.readFontsWithText(ctx, nil, maxFontSteps, maxNameSteps, maxCMapSteps, maxUnicodeSteps, notes, maxElsewhereSteps); err == nil {
		d.textMaps, err = d.readTextMaps(ctx, maps)
	}
	return err
}

// LimitReads reads the fonts with fewer steps for them, and for the shared drawings that are
// read again for what is replaced.
func (d *Document) LimitReads(ctx context.Context, fonts, elsewhere int) error {
	annotations, err := d.Annotations(ctx)
	if err == nil {
		d.fonts, err = d.readFontsWithText(ctx, annotations, fonts, maxNameSteps, maxCMapSteps, maxUnicodeSteps, maxNoteSteps, elsewhere)
	}
	return err
}

// MaxFontSteps are the steps for the fonts of a document.
const MaxFontSteps = maxFontSteps

// LimitForms reads the uses of forms with fewer steps for appearances, patterns, glyphs and masks.
func (d *Document) LimitForms(ctx context.Context, steps int) error {
	content, err := d.ContentMarking(ctx)
	if err != nil {
		return err
	}
	annotations, err := d.Annotations(ctx)
	if err != nil {
		return err
	}
	tree, err := d.Tree(ctx)
	if err == nil {
		d.formUses, err = readFormUses(ctx, d.PDF, content, annotations, tree, steps)
	}
	return err
}

// LimitPrinterMarks reads the appearances of printer's marks with fewer steps.
func (d *Document) LimitPrinterMarks(ctx context.Context, steps int) error {
	list, err := d.Annotations(ctx)
	if err == nil {
		d.printerMarks, err = d.readPrinterMarks(ctx, list, steps)
	}
	return err
}
