package pdftest

// DocumentFlagObjects returns the objects of a synthetic one-page document for
// tests of catalog and page entries. A test may append objects from number 6 on
// and refer to them from those entries.
func DocumentFlagObjects(catalogEntry, pageEntry string) []string {
	return []string{
		"<< /Type /Catalog /Pages 2 0 R " + catalogEntry + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Contents 4 0 R " + pageEntry + " >>",
		Stream("", ""),
		"<< /Title (Synthetic document flag test) >>",
	}
}
