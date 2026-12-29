// Package facts holds what several rules need to know about one document.
package facts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"ua1.dev/uacheck/internal/pdf"
)

// Document is one parsed PDF file. Facts that rules share hang on it and are
// computed once, on first use. Rules run one after another and must not modify
// it, and it must not be used concurrently.
type Document struct {
	// Data is the file as it was read.
	Data []byte
	// SHA256 is the lower-case hex digest of Data.
	SHA256 string
	PDF    *pdf.Document
	// FormCut is set by Annotations when the form has more fields than it reads. Then
	// another field than the Field of an annotation may have it as a kid too.
	FormCut bool

	tree               *Tree
	roleMap            *RoleMap
	structureIntegrity *StructureIntegrity
	annotations        []*Annot
	annotByRef         map[pdf.Ref]*Annot
	annotParentTree    *annotParentTree
	annotStructIndex   *annotStructIndex
	formFields         *FormFields
	pageTabOrders      *PageTabOrders
	pageTreeChecked    bool
	pageTreeProblem    string
	fonts              *Fonts
	textMaps           map[*Font]*TextMap
	fontPrograms       map[*Font]*FontProgramInfo
	encryption         *Encryption
	metadata           *Metadata
	refXObjects        *ReferenceXObjects
	catalogLanguage    *CatalogLanguage
	contentLanguage    *ContentLanguage
	contentGeometry    *ContentGeometry
	expectGeometry     bool
	contentMarking     *ContentMarking
	readingPages       []ReadingPage
	paragraphs         *paragraphs
	formUses           *FormUses
	printerMarks       map[*Annot]MarkContent
	destinations       *destinationReader
}

// Open parses data. The caller must not change data afterwards.
func Open(ctx context.Context, data []byte) (*Document, error) {
	parsed, err := pdf.Read(ctx, data)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	return &Document{Data: data, SHA256: hex.EncodeToString(digest[:]), PDF: parsed}, nil
}
