package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks behaviour that the package does not provide yet.
var errNotImplemented = errors.New("not implemented")

// Gate error codes.
var (
	ErrInvalidArtifact     = errors.New("invalid artifact")
	ErrInvalidDigest       = errors.New("invalid artifact digest")
	ErrArtifactExists      = errors.New("artifact already registered")
	ErrArtifactNotFound    = errors.New("artifact not found")
	ErrArtifactLimit       = errors.New("artifact limit reached")
	ErrSameDigest          = errors.New("rebuild keeps the same artifact digest")
	ErrInvalidProof        = errors.New("invalid attestation proof")
	ErrProofSource         = errors.New("unknown attestation source")
	ErrProofNotFound       = errors.New("attestation proof not found")
	ErrDigestMismatch      = errors.New("proof digest does not match artifact digest")
	ErrInvalidManual       = errors.New("invalid manual conclusion")
	ErrManualDigest        = errors.New("manual conclusion digest does not match artifact digest")
	ErrManualNotApplicable = errors.New("manual conclusion requires a source conflict")
	ErrManualConflict      = errors.New("manual conclusion conflicts with the stored conclusion")
	ErrArtifactState       = errors.New("artifact state conflict")
	ErrBadSnapshot         = errors.New("malformed attestation snapshot")
)

// Attestation sources.
const (
	SourcePackager = "packager"
	SourceBuild    = "build"
	SourceBoth     = "both"
	SourceManual   = "manual"
)

// Proof states.
const (
	ProofActive     = "active"
	ProofSuperseded = "superseded"
	ProofWithdrawn  = "withdrawn"
	ProofVoid       = "void"
)

// Verdict decisions.
const (
	DecisionProven        = "proven"
	DecisionInsufficient  = "insufficient"
	DecisionPendingManual = "pending_manual"
	DecisionBlocked       = "blocked"
)

// Manual conclusion choices.
const (
	ConclusionRelease = "release"
	ConclusionBlock   = "block"
)

// Verdict reason codes.
const (
	ReasonBothProofsMissing = "both_proofs_missing"
	ReasonPackagerMissing   = "packager_proof_missing"
	ReasonBuildMissing      = "build_proof_missing"
	ReasonSourcesAgree      = "sources_agree"
	ReasonSourceConflict    = "source_conflict"
	ReasonManualRelease     = "manual_release"
	ReasonManualBlock       = "manual_block"
)

// GateConfig carries the hard limits of the gate.
type GateConfig struct {
	MaxArtifacts int
}

// ArtifactRecord is one registered artifact and its digest generation.
type ArtifactRecord struct {
	ID         string
	Digest     string
	Generation int
	Seq        int
}

// AttestationProof is one patch presence proof bound to an artifact digest.
type AttestationProof struct {
	ID         string
	ArtifactID string
	Source     string
	PatchID    string
	Digest     string
	State      string
	Seq        int
}

// Verdict is the derived release decision for one artifact.
type Verdict struct {
	ArtifactID          string
	Digest              string
	Generation          int
	Decision            string
	PatchID             string
	AuthoritativeSource string
	Reasons             []string
}

// ManualConclusion is one human evidence decision bound to a digest.
type ManualConclusion struct {
	ArtifactID string
	Digest     string
	PatchID    string
	Conclusion string
	Reason     string
	Seq        int
}

// ArtifactStatus is a compact view of one artifact.
type ArtifactStatus struct {
	ArtifactID    string
	Digest        string
	Generation    int
	Decision      string
	PatchID       string
	ActiveProofs  int
	ManualApplied bool
}

// PatchAttestationGate owns artifacts, attestation proofs and verdicts.
type PatchAttestationGate struct {
	cfg GateConfig
	mu  sync.Mutex
}

// NewPatchAttestationGate builds an empty gate with the given limits.
func NewPatchAttestationGate(cfg GateConfig) *PatchAttestationGate {
	return &PatchAttestationGate{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *PatchAttestationGate) Config() GateConfig {
	return g.cfg
}

// RegisterArtifact records one artifact and its current digest.
func (g *PatchAttestationGate) RegisterArtifact(artifactID, digest string) (ArtifactRecord, error) {
	return ArtifactRecord{}, errNotImplemented
}

// RebuildArtifact replaces the digest, voids old proofs and clears the manual conclusion.
func (g *PatchAttestationGate) RebuildArtifact(artifactID, newDigest string) (ArtifactRecord, error) {
	return ArtifactRecord{}, errNotImplemented
}

// SubmitPackagerProof records a package-manager patch marker for one artifact.
func (g *PatchAttestationGate) SubmitPackagerProof(artifactID, patchID, digest string) (AttestationProof, error) {
	return AttestationProof{}, errNotImplemented
}

// SubmitBuildProof records a build-manifest patch proof for one artifact.
func (g *PatchAttestationGate) SubmitBuildProof(artifactID, patchID, digest string) (AttestationProof, error) {
	return AttestationProof{}, errNotImplemented
}

// WithdrawProof retires one proof and falls back to the remaining evidence.
func (g *PatchAttestationGate) WithdrawProof(proofID string) (AttestationProof, error) {
	return AttestationProof{}, errNotImplemented
}

// Evaluate derives the release decision from the current evidence.
func (g *PatchAttestationGate) Evaluate(artifactID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// SubmitManualConclusion records a human evidence decision for a source conflict.
func (g *PatchAttestationGate) SubmitManualConclusion(artifactID, digest, patchID, conclusion, reason string) (ManualConclusion, error) {
	return ManualConclusion{}, errNotImplemented
}

// Status returns the derived status of one artifact.
func (g *PatchAttestationGate) Status(artifactID string) (ArtifactStatus, bool) {
	return ArtifactStatus{}, false
}

// Evidence lists every proof recorded for one artifact in submission order.
func (g *PatchAttestationGate) Evidence(artifactID string) []AttestationProof {
	return nil
}

// Snapshot exports artifacts, proofs, manual conclusions and the audit sequence.
func (g *PatchAttestationGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot atomically.
func (g *PatchAttestationGate) Restore(data []byte) error {
	return errNotImplemented
}
