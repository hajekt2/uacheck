package pdf

const (
	ReaderRecoveryProof        = "reader_recovery_proof"
	ReaderRevisionLineageProof = "reader_revision_lineage_proof"
)

// ProofCapabilities reports which prerequisites the reader can supply. This is
// availability, not proof that a particular document satisfies a prerequisite.
func ProofCapabilities() map[string]bool {
	return map[string]bool{ReaderRecoveryProof: true, ReaderRevisionLineageProof: true}
}
