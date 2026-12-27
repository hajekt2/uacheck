package document

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// identifiedAsPDFUA2 does not say that the document follows PDF/UA-2: nothing
// here checks that, and the identifier alone proves no conformance (ISO 14289-1,
// clause 5).
const identifiedAsPDFUA2 = "The document identifies itself as PDF/UA-2, but this check tests PDF/UA-1. " +
	"Use a checker for PDF/UA-2 to find out whether the document follows that part."

// MetadataStreamPresent checks that the document catalog contains an XMP
// metadata stream with Type /Metadata and Subtype /XML (ISO 14289-1:2014, 6.2
// and 7.1; Matterhorn 06-001; ISO 32000-1:2008, Table 28 and 14.3.2 Table 315).
// Stream presence is independent of XMP XML extraction, and a document
// information dictionary (Info) is not a substitute.
func MetadataStreamPresent(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "metadata-stream-present"
	meta, err := doc.Metadata(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	switch meta.State {
	case facts.Unknown:
		return metadataUndecided(id, meta, meta.Why, "whether the document catalog has an XMP metadata stream"), nil
	case facts.Absent:
		return failed(id, "metadata-stream-missing", "The document catalog has no XMP metadata stream. A document information dictionary (Info) does not substitute for a catalog Metadata stream. If the Metadata key is present with null or a reference to an undefined object, replace that value with an indirect reference to an XML metadata stream; add the Metadata key only if it is absent."), nil
	}

	// ISO 32000-1, 14.3.2 Table 315: Type /Metadata and Subtype /XML are required.
	// Proven missing/null-equivalent or wrong declarations fail even if a sibling
	// entry or stream payload is unreadable.
	badType := meta.TypeState == facts.MetadataDeclMissing || meta.TypeState == facts.MetadataDeclWrong
	badSubtype := meta.SubtypeState == facts.MetadataDeclMissing || meta.SubtypeState == facts.MetadataDeclWrong
	switch {
	case badType && badSubtype:
		return failed(id, "metadata-type-and-subtype-invalid", "The catalog metadata stream dictionary does not declare both required entries Type /Metadata and Subtype /XML (ISO 32000-1, 14.3.2 Table 315). Set Type to /Metadata and Subtype to /XML on the metadata stream dictionary (replacing any null, undefined or wrong value in place; add a key only if absent)."), nil
	case meta.TypeState == facts.MetadataDeclMissing:
		return failed(id, "metadata-type-missing", "The catalog metadata stream dictionary is missing the required Type entry (ISO 32000-1, 14.3.2 Table 315). Set Type to /Metadata on the metadata stream dictionary (replacing any null or undefined Type value in place; add the key only if absent) and keep Subtype /XML."), nil
	case meta.TypeState == facts.MetadataDeclWrong:
		return failed(id, "metadata-type-invalid", "The catalog metadata stream dictionary has a Type entry whose value is not the name /Metadata (ISO 32000-1, 14.3.2 Table 315). Change Type to the name /Metadata on the metadata stream dictionary and keep Subtype /XML."), nil
	case meta.SubtypeState == facts.MetadataDeclMissing:
		return failed(id, "metadata-subtype-missing", "The catalog metadata stream dictionary is missing the required Subtype entry (ISO 32000-1, 14.3.2 Table 315). Set Subtype to /XML on the metadata stream dictionary (replacing any null or undefined Subtype value in place; add the key only if absent) and keep Type /Metadata."), nil
	case meta.SubtypeState == facts.MetadataDeclWrong:
		return failed(id, "metadata-subtype-invalid", "The catalog metadata stream dictionary has a Subtype entry whose value is not the name /XML (ISO 32000-1, 14.3.2 Table 315). Change Subtype to the name /XML on the metadata stream dictionary and keep Type /Metadata."), nil
	case meta.TypeState == facts.MetadataDeclUnknown:
		return metadataDeclUndecided(id, "Type", "/Metadata", meta.TypeWhy), nil
	case meta.SubtypeState == facts.MetadataDeclUnknown:
		return metadataDeclUndecided(id, "Subtype", "/XML", meta.SubtypeWhy), nil
	case !meta.StreamReadable:
		return metadataUndecided(id, meta, meta.StreamWhy, "whether the document catalog has an XMP metadata stream"), nil
	}
	return passed(id), nil
}

// PDFUAIdentifier checks that the catalog metadata stream declares PDF/UA-1
// using the PDF/UA Identification extension schema (ISO 14289-1:2014, clause 5
// including Table 1; Matterhorn 06-002): pdfuaid:part is the integer 1 in
// http://www.aiim.org/pdfua/ns/id/, and part, amd and corr use the required
// pdfuaid prefix and each occur at most once.
func PDFUAIdentifier(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "pdf-ua-version-identifier-present"
	meta, err := doc.Metadata(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	switch {
	case meta.State == facts.Unknown:
		return metadataUndecided(id, meta, meta.Why, "whether the catalog metadata stream declares the PDF/UA-1 version identifier"), nil
	case meta.State == facts.Absent:
		return failed(id, "metadata-stream-missing", "The document catalog has no XMP metadata stream, so it does not declare a PDF/UA-1 version identifier. Add a catalog Metadata stream (replacing any null or undefined Metadata value in place) and set pdfuaid:part to 1 only when the document conforms to PDF/UA-1."), nil
	case !meta.StreamReadable:
		return metadataUndecided(id, meta, meta.StreamWhy, "whether the catalog metadata stream declares the PDF/UA-1 version identifier"), nil
	case meta.XMLWhy != "":
		return metadataXMLUndecided(id, meta.XMLWhy, "whether the document declares the PDF/UA-1 version identifier", true), nil
	}

	ident := meta.Identification
	if ident.PartSet && ident.Part == 1 {
		return passed(id), nil
	}
	if ident.PartSet && ident.Part == 2 && !ident.Unclear {
		return rule.Result{
			RuleID:  id,
			Outcome: rule.OutcomeFail,
			Counts:  rule.Counts{Failed: 1},
			Findings: []rule.Finding{{
				Outcome: rule.OutcomeFail,
				Code:    "identified-as-pdf-ua-2",
				Message: identifiedAsPDFUA2,
				Facts:   map[string]any{"items": 1, "part": 2},
				Target:  rule.DocumentTarget(),
			}},
		}, nil
	}
	switch {
	case !meta.XMLWellFormed:
		return failed(id, "metadata-xml-malformed", "The catalog metadata stream could not be parsed as UTF-8 XML, so uacheck did not find a valid PDF/UA-1 identifier. Write a well-formed UTF-8 XMP metadata packet and set pdfuaid:part to 1 only when the document conforms to PDF/UA-1."), nil
	case !meta.HasRDF:
		return failed(id, "metadata-rdf-missing", "The catalog metadata stream does not contain an rdf:RDF container, so it does not declare a PDF/UA-1 identifier. Write a valid XMP packet with an rdf:RDF description and set pdfuaid:part to 1 only when the document conforms to PDF/UA-1."), nil
	case ident.WrongPrefix:
		return failed(id, "pdf-ua-identifier-wrong-prefix", "A PDF/UA identification schema property (part, amd or corr) uses a namespace prefix other than pdfuaid, which ISO 14289-1 clause 5 requires. Bind the prefix pdfuaid to http://www.aiim.org/pdfua/ns/id/ and use it for part, amd and corr; leave the part number unchanged if the document targets another part of PDF/UA."), nil
	case ident.RepeatedProperty:
		return failed(id, "pdf-ua-identifier-repeated", "A PDF/UA identification schema property (part, amd or corr) appears more than once in the catalog metadata stream. Keep a single pdfuaid:part (and at most one pdfuaid:amd and pdfuaid:corr) on the document description; set pdfuaid:part to 1 only when the document conforms to PDF/UA-1."), nil
	case !ident.HasPart:
		return failed(id, "pdf-ua-identifier-missing", "The catalog metadata stream does not contain a pdfuaid:part property in http://www.aiim.org/pdfua/ns/id/. Set pdfuaid:part to 1 in the catalog XMP metadata only when the document conforms to PDF/UA-1."), nil
	case ident.ConflictingSubject:
		return failed(id, "pdf-ua-identifier-subject-conflict", "Descriptions in the catalog metadata stream name different rdf:about subjects, so the PDF/UA-1 identifier is not valid for a single document. Use one consistent rdf:about value across the document's XMP descriptions and set pdfuaid:part to 1 only when the document conforms to PDF/UA-1."), nil
	default:
		return failed(id, "pdf-ua-identifier-invalid", "The catalog metadata stream does not declare pdfuaid:part as the integer 1 in http://www.aiim.org/pdfua/ns/id/. If the document targets another part of PDF/UA, leave its identifier as it is and use a checker for that part; set pdfuaid:part to 1 only when the document conforms to PDF/UA-1."), nil
	}
}

// MetadataTitle checks that the catalog metadata stream contains a non-empty
// dc:title entry (ISO 14289-1:2014, 7.1; Matterhorn 06-003). A document
// information dictionary (Info) Title entry is ignored by ISO 14289-1 readers
// and is not a substitute.
func MetadataTitle(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "document-title-metadata"
	meta, err := doc.Metadata(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	switch {
	case meta.State == facts.Unknown:
		return metadataUndecided(id, meta, meta.Why, "whether the catalog metadata stream contains a dc:title entry"), nil
	case meta.State == facts.Absent:
		return failed(id, "metadata-stream-missing", "The document catalog has no XMP metadata stream, so it does not provide a dc:title entry. A document information dictionary (Info) Title entry is ignored by ISO 14289-1 readers. Add a catalog Metadata stream (replacing any null or undefined Metadata value in place) with a descriptive dc:title entry."), nil
	case !meta.StreamReadable:
		return metadataUndecided(id, meta, meta.StreamWhy, "whether the catalog metadata stream contains a dc:title entry"), nil
	case meta.XMLWhy != "":
		return metadataXMLUndecided(id, meta.XMLWhy, "whether the document has a dc:title entry", false), nil
	}
	if meta.Title.HasText {
		return passed(id), nil
	}
	switch {
	case !meta.XMLWellFormed:
		return failed(id, "metadata-xml-malformed", "The catalog metadata stream could not be parsed as UTF-8 XML, so uacheck could not read dc:title. Write a well-formed UTF-8 XMP metadata packet with a descriptive dc:title entry."), nil
	case !meta.HasRDF:
		return failed(id, "metadata-rdf-missing", "The catalog metadata stream does not contain an rdf:RDF container, so it does not provide a dc:title entry. Write a valid XMP packet with a descriptive dc:title entry."), nil
	case meta.Title.ElementSeen:
		return failed(id, "document-title-empty", "The dc:title entry in the catalog metadata stream is empty or contains only white space. Set a non-empty descriptive title in dc:title (for example in an rdf:Alt rdf:li element)."), nil
	case meta.Title.AttributeSeen:
		return failed(id, "document-title-attribute", "The catalog metadata stream writes dc:title as an attribute rather than a dc:title child element. Write dc:title as a child element of rdf:Description containing a non-empty descriptive title (for example in an rdf:Alt rdf:li element)."), nil
	default:
		return failed(id, "document-title-missing", "The catalog metadata stream does not contain a dc:title entry in http://purl.org/dc/elements/1.1/. A document information dictionary (Info) Title entry is not a substitute. Set a descriptive title in dc:title."), nil
	}
}

// MetadataLanguage implements ISO 14289-1:2014, 7.2 (Matterhorn 11-006): the
// natural language of natural-language text in catalog XMP metadata (dc:title
// and all rdf:Alt language-alternative properties such as dc:description,
// dc:rights, and xmpRights:UsageTerms) shall be determinable, either from a
// well-formed specific xml:lang attribute in XMP (other than x-default or und)
// or from the document catalog Lang entry (ISO 32000-1, 14.9.2).
func MetadataLanguage(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "metadata-text-declares-language"
	meta, err := doc.Metadata(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	switch {
	case meta.State == facts.Unknown:
		return metadataUndecided(id, meta, meta.Why, "whether the catalog metadata stream declares a natural language"), nil
	case meta.State == facts.Absent:
		return rule.Result{RuleID: id, Outcome: rule.OutcomeNotApplicable}, nil
	case !meta.StreamReadable:
		return metadataUndecided(id, meta, meta.StreamWhy, "whether the catalog metadata stream declares a natural language"), nil
	case meta.XMLWhy != "":
		return metadataXMLUndecided(id, meta.XMLWhy, "whether the document metadata declares a natural language", false), nil
	case !meta.XMLWellFormed || !meta.HasRDF || !meta.Language.HasText:
		return rule.Result{RuleID: id, Outcome: rule.OutcomeNotApplicable}, nil
	case meta.Language.Malformed:
		return failed(id, "language-malformed", "A language-alternative entry in XMP metadata carries an xml:lang attribute that is not a well-formed language tag. Write xml:lang as a language tag such as 'en' or 'en-GB'."), nil
	case meta.Language.State == facts.Present:
		return passed(id), nil
	}

	lang, err := doc.CatalogLanguage(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	switch lang.Declared() {
	case facts.Present:
		return passed(id), nil
	case facts.Unknown:
		return metadataCatalogLangUndecided(id, lang), nil
	}
	if meta.Language.State == facts.Unknown {
		return found(id, rule.OutcomeUndecided, rule.Counts{}, facts.WhyTitleForm,
			"The dc:title entry in the catalog metadata stream uses a structure that uacheck does not interpret, and the document catalog declares no Lang entry, so uacheck cannot determine the natural language of the metadata text. Set the catalog Lang entry or write dc:title as an rdf:Alt with a specific xml:lang attribute."), nil
	}
	if lang.EmptyOrBlank() {
		return failed(id, "language-empty", "Natural-language text in XMP metadata has no specific xml:lang attribute (x-default and und do not name a natural language) and the document catalog Lang entry is empty. Set the catalog Lang entry to a language tag such as 'en' or 'en-GB', or give each XMP language-alternative entry a specific xml:lang attribute."), nil
	}
	return failed(id, "language-missing", "Natural-language text in XMP metadata has no specific xml:lang attribute (x-default and und do not name a natural language) and the document catalog has no Lang entry. Set the catalog Lang entry to a language tag such as 'en' or 'en-GB', or give each XMP language-alternative entry a specific xml:lang attribute."), nil
}

func metadataCatalogLangUndecided(id string, lang *facts.CatalogLanguage) rule.Result {
	if !lang.CatalogUnknown && lang.State == facts.TagMalformed {
		if lang.Problem == facts.TagNotDecodable || lang.DeclaredWhy() == facts.WhyBadText {
			return languageFinding(id, lang, rule.OutcomeUndecided, rule.Counts{}, "catalog-lang-undecodable",
				"The document catalog Lang entry is not a valid text string, so uacheck could not determine the inherited natural language for metadata.",
				map[string]any{"entry": "Lang"})
		}
		if lang.DeclaredWhy() == facts.WhyOutlineLangEscape {
			return languageFinding(id, lang, rule.OutcomeUndecided, rule.Counts{}, "catalog-lang-escape",
				"The document catalog Lang entry contains a Unicode language escape sequence, so uacheck does not decide what inherited natural language applies to metadata. Write the catalog Lang entry as a plain language tag.",
				map[string]any{"entry": "Lang"})
		}
	}
	return languageUndecided(id, lang)
}

func metadataXMLUndecided(id, why, concern string, preservePart bool) rule.Result {
	tail := ""
	if preservePart {
		tail = " without changing a non-PDF/UA-1 part identifier"
	}
	var message string
	switch why {
	case facts.WhyMetadataXMLEncoding:
		message = "The catalog metadata stream uses an XML character encoding other than UTF-8 (such as UTF-16, UTF-32 or another declared encoding), which uacheck does not decode, so it cannot determine " + concern + ". Inspect the XMP metadata separately or re-export it as UTF-8" + tail + "."
	case facts.WhyMetadataXMLVersion:
		message = "The catalog metadata stream declares an XML version other than 1.0, which uacheck does not parse, so it cannot determine " + concern + ". Inspect the XMP metadata separately or re-export it as XML 1.0 UTF-8" + tail + "."
	case facts.WhyMetadataXMLUnsupported:
		message = "The catalog metadata stream uses well-formed XML constructs that uacheck's XML parser does not support, so it cannot determine " + concern + ". Inspect the XMP metadata separately."
	case facts.WhyMetadataXMLDTD:
		message = "The catalog metadata stream includes an XML DOCTYPE declaration, which uacheck does not process, so it cannot determine " + concern + ". Inspect the XMP metadata separately or remove the DOCTYPE declaration" + tail + "."
	case facts.WhyMetadataXMLDepth:
		message = "The catalog metadata stream exceeds uacheck's XML nesting depth limit, so it cannot determine " + concern + ". Inspect the XMP metadata separately or simplify its XML nesting" + tail + "."
	case facts.WhyMetadataLimit:
		message = "The catalog metadata stream exceeds uacheck's 1 MiB XML reading limit, so it cannot determine " + concern + ". Reduce the size of the XMP metadata stream or inspect it separately."
	default:
		message = "uacheck did not parse the catalog metadata stream's XML, so it cannot determine " + concern + ". Inspect the XMP metadata separately."
	}
	return found(id, rule.OutcomeUndecided, rule.Counts{}, why, message)
}

func metadataDeclUndecided(id, key, wantName, why string) rule.Result {
	const chain = "References may form a loop or exceed the limit of 32 in a row."
	var cause string
	switch why {
	case facts.WhyDuplicateKey:
		cause = "The " + key + " key is listed more than once in the metadata stream dictionary. Remove the duplicate key and set " + key + " to " + wantName + "."
	case facts.WhyMissing:
		cause = "uacheck could not find the indirect object referenced by the metadata stream's " + key + " entry. Check the reference or set " + key + " directly to " + wantName + "."
	default:
		cause = "The " + key + " entry or its references may be unreadable or exceed a reader limit. " + chain + " Export the file again, or set " + key + " to " + wantName + " with a PDF tool."
	}
	return found(id, rule.OutcomeUndecided, rule.Counts{}, why, "uacheck could not read the "+key+" entry of the catalog metadata stream dictionary, so it cannot verify ISO 32000-1 Table 315. "+cause)
}

func metadataUndecided(id string, meta facts.Metadata, why, concern string) rule.Result {
	const chain = "References may form a loop or exceed the limit of 32 in a row."
	if meta.NoCatalog {
		var cause string
		if why == facts.WhyMissing {
			cause = "uacheck could not find the catalog object or found a null value."
		} else {
			cause = "The catalog may not be a dictionary, may be unreadable or may exceed a reader limit. " + chain
		}
		return found(id, rule.OutcomeUndecided, rule.Counts{}, why, "uacheck could not read the document catalog, so it cannot determine "+concern+". "+cause+" Export the file again, or correct this with a PDF tool.")
	}
	var message string
	switch why {
	case facts.WhyWrongType:
		message = "The Metadata entry of the document catalog is not an indirect stream object, so uacheck does not decide this rule. Set Metadata to an indirect reference to a metadata stream with Type /Metadata and Subtype /XML."
	case facts.WhyDuplicateKey:
		message = "uacheck could not read the catalog metadata stream because Metadata or a stream dictionary entry is listed more than once, so it cannot determine " + concern + ". Remove the duplicate key or export the file again."
	case facts.WhyMissing:
		message = "uacheck could not find the object referenced by the catalog's Metadata entry, so it cannot determine " + concern + ". Check the Metadata reference or export the file again."
	case facts.WhyMetadataLimit:
		message = "The catalog metadata stream exceeds uacheck's 1 MiB reading limit, so it cannot determine " + concern + ". Reduce the size of the XMP metadata stream or inspect it separately."
	case facts.WhyMetadataSubtype:
		message = "The catalog metadata stream does not declare Subtype /XML, so uacheck cannot extract XMP to determine " + concern + ". Set Subtype to /XML (and Type to /Metadata) on the catalog metadata stream dictionary."
	case facts.WhyMetadataFilter:
		message = "The catalog metadata stream uses a filter that uacheck does not decode, so it cannot determine " + concern + ". Store the XMP metadata stream uncompressed or with a standard lossless filter."
	case facts.WhyMetadataCryptFilter:
		message = "The catalog metadata stream uses a Crypt filter configuration that uacheck does not decode, so it cannot determine " + concern + ". Store the XMP metadata stream unencrypted or with a standard crypt filter."
	case facts.WhyEncryptionUnverified:
		message = "uacheck could not verify which encryption dictionary applies to this file, so it could not decrypt the catalog metadata stream and cannot determine " + concern + ". Open the file with its password in a PDF tool and save it again."
	case facts.WhyMetadataExternal:
		message = "The catalog metadata stream references an external file (F entry), which uacheck does not read, so it cannot determine " + concern + ". Embed the XMP metadata directly inside the PDF stream."
	case facts.WhyMetadataDecode:
		message = "uacheck could not decode the catalog metadata stream, so it cannot determine " + concern + ". Export the file again so its XMP metadata stream is valid and readable."
	default:
		message = "uacheck could not read the catalog metadata stream, so it cannot determine " + concern + ". The stream or its references may be unreadable or exceed a reader limit. " + chain + " Export the file again, or correct this with a PDF tool."
	}
	return found(id, rule.OutcomeUndecided, rule.Counts{}, why, message)
}
