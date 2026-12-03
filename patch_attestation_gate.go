package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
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

const snapshotVersion = 1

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

// snapshotSchema is the persisted representation of the whole gate.
type snapshotSchema struct {
	Version   int                `json:"version"`
	Seq       int                `json:"seq"`
	Config    GateConfig         `json:"config"`
	Artifacts []ArtifactRecord   `json:"artifacts"`
	Proofs    []AttestationProof `json:"proofs"`
	Manuals   []ManualConclusion `json:"manuals"`
}

// PatchAttestationGate owns artifacts, attestation proofs and verdicts.
type PatchAttestationGate struct {
	cfg       GateConfig
	mu        sync.Mutex
	artifacts map[string]*ArtifactRecord
	proofs    []*AttestationProof
	byID      map[string]*AttestationProof
	manuals   map[string]*ManualConclusion
	seq       int
}

// NewPatchAttestationGate builds an empty gate with the given limits.
func NewPatchAttestationGate(cfg GateConfig) *PatchAttestationGate {
	return &PatchAttestationGate{
		cfg:       cfg,
		artifacts: make(map[string]*ArtifactRecord),
		byID:      make(map[string]*AttestationProof),
		manuals:   make(map[string]*ManualConclusion),
	}
}

// Config returns the limits the gate was built with.
func (g *PatchAttestationGate) Config() GateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func proofIDForSeq(seq int) string {
	return fmt.Sprintf("proof-%d", seq)
}

// RegisterArtifact records one artifact and its current digest.
func (g *PatchAttestationGate) RegisterArtifact(artifactID, digest string) (ArtifactRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(artifactID) {
		return ArtifactRecord{}, ErrInvalidArtifact
	}
	if isBlank(digest) {
		return ArtifactRecord{}, ErrInvalidDigest
	}
	if _, exists := g.artifacts[artifactID]; exists {
		return ArtifactRecord{}, ErrArtifactExists
	}
	if len(g.artifacts) >= g.cfg.MaxArtifacts {
		return ArtifactRecord{}, ErrArtifactLimit
	}

	g.seq++
	record := ArtifactRecord{
		ID:         artifactID,
		Digest:     digest,
		Generation: 1,
		Seq:        g.seq,
	}
	g.artifacts[artifactID] = &record
	return record, nil
}

// RebuildArtifact replaces the digest, voids old proofs and clears the manual conclusion.
func (g *PatchAttestationGate) RebuildArtifact(artifactID, newDigest string) (ArtifactRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	artifact, ok := g.artifacts[artifactID]
	if !ok {
		return ArtifactRecord{}, ErrArtifactNotFound
	}
	if isBlank(newDigest) {
		return ArtifactRecord{}, ErrInvalidDigest
	}
	if newDigest == artifact.Digest {
		return ArtifactRecord{}, ErrSameDigest
	}

	artifact.Digest = newDigest
	artifact.Generation++
	for _, proof := range g.proofs {
		if proof.ArtifactID == artifactID {
			proof.State = ProofVoid
		}
	}
	delete(g.manuals, artifactID)

	return *artifact, nil
}

// SubmitPackagerProof records a package-manager patch marker for one artifact.
func (g *PatchAttestationGate) SubmitPackagerProof(artifactID, patchID, digest string) (AttestationProof, error) {
	return g.submitProof(artifactID, patchID, digest, SourcePackager)
}

// SubmitBuildProof records a build-manifest patch proof for one artifact.
func (g *PatchAttestationGate) SubmitBuildProof(artifactID, patchID, digest string) (AttestationProof, error) {
	return g.submitProof(artifactID, patchID, digest, SourceBuild)
}

// submitProof is the serialized, atomic proof intake for one source.
func (g *PatchAttestationGate) submitProof(artifactID, patchID, digest, source string) (AttestationProof, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	artifact, ok := g.artifacts[artifactID]
	if !ok {
		return AttestationProof{}, ErrArtifactNotFound
	}
	if isBlank(patchID) {
		return AttestationProof{}, ErrInvalidProof
	}
	if isBlank(digest) {
		return AttestationProof{}, ErrInvalidDigest
	}
	if digest != artifact.Digest {
		return AttestationProof{}, ErrDigestMismatch
	}

	var current *AttestationProof
	for _, proof := range g.proofs {
		if proof.ArtifactID == artifactID && proof.Source == source && proof.State == ProofActive {
			current = proof
			break
		}
	}
	if current != nil && current.PatchID == patchID {
		return *current, nil
	}
	if current != nil {
		current.State = ProofSuperseded
	}

	g.seq++
	proof := AttestationProof{
		ID:         proofIDForSeq(g.seq),
		ArtifactID: artifactID,
		Source:     source,
		PatchID:    patchID,
		Digest:     digest,
		State:      ProofActive,
		Seq:        g.seq,
	}
	g.proofs = append(g.proofs, &proof)
	g.byID[proof.ID] = &proof
	return proof, nil
}

// WithdrawProof retires one proof and falls back to the remaining evidence.
func (g *PatchAttestationGate) WithdrawProof(proofID string) (AttestationProof, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	proof, ok := g.byID[proofID]
	if !ok {
		return AttestationProof{}, ErrProofNotFound
	}
	if proof.State == ProofActive {
		proof.State = ProofWithdrawn
	}
	return *proof, nil
}

// Evaluate derives the release decision from the current evidence.
func (g *PatchAttestationGate) Evaluate(artifactID string) (Verdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	artifact, ok := g.artifacts[artifactID]
	if !ok {
		return Verdict{}, ErrArtifactNotFound
	}
	return g.evaluateLocked(artifact), nil
}

// evaluateLocked derives the verdict without mutating any state. The caller holds g.mu.
func (g *PatchAttestationGate) evaluateLocked(artifact *ArtifactRecord) Verdict {
	verdict := Verdict{
		ArtifactID: artifact.ID,
		Digest:     artifact.Digest,
		Generation: artifact.Generation,
		Reasons:    []string{},
	}

	var packagerProof *AttestationProof
	var buildProof *AttestationProof
	for _, proof := range g.proofs {
		if proof.ArtifactID != artifact.ID || proof.State != ProofActive {
			continue
		}
		switch proof.Source {
		case SourcePackager:
			packagerProof = proof
		case SourceBuild:
			buildProof = proof
		}
	}

	manual := g.manuals[artifact.ID]
	manualCurrent := manual != nil && manual.Digest == artifact.Digest

	switch {
	case packagerProof != nil && buildProof != nil:
		if packagerProof.PatchID == buildProof.PatchID {
			verdict.Decision = DecisionProven
			verdict.PatchID = packagerProof.PatchID
			verdict.AuthoritativeSource = SourceBoth
			verdict.Reasons = []string{ReasonSourcesAgree}
			return verdict
		}

		if manualCurrent {
			verdict.PatchID = manual.PatchID
			verdict.AuthoritativeSource = SourceManual
			if manual.Conclusion == ConclusionBlock {
				verdict.Decision = DecisionBlocked
				verdict.Reasons = []string{ReasonManualBlock}
			} else {
				verdict.Decision = DecisionProven
				verdict.Reasons = []string{ReasonManualRelease}
			}
			return verdict
		}

		// The build manifest patch is the object handed to the human reviewer.
		verdict.Decision = DecisionPendingManual
		verdict.PatchID = buildProof.PatchID
		verdict.Reasons = []string{ReasonSourceConflict}
		return verdict

	case packagerProof != nil:
		verdict.Decision = DecisionInsufficient
		verdict.PatchID = packagerProof.PatchID
		verdict.AuthoritativeSource = SourcePackager
		verdict.Reasons = []string{ReasonBuildMissing}
		return verdict

	case buildProof != nil:
		verdict.Decision = DecisionInsufficient
		verdict.PatchID = buildProof.PatchID
		verdict.AuthoritativeSource = SourceBuild
		verdict.Reasons = []string{ReasonPackagerMissing}
		return verdict

	default:
		verdict.Decision = DecisionInsufficient
		verdict.Reasons = []string{ReasonBothProofsMissing}
		return verdict
	}
}

// SubmitManualConclusion records a human evidence decision for a source conflict.
func (g *PatchAttestationGate) SubmitManualConclusion(artifactID, digest, patchID, conclusion, reason string) (ManualConclusion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	artifact, ok := g.artifacts[artifactID]
	if !ok {
		return ManualConclusion{}, ErrArtifactNotFound
	}
	if digest != artifact.Digest {
		return ManualConclusion{}, ErrManualDigest
	}
	if isBlank(patchID) {
		return ManualConclusion{}, ErrInvalidManual
	}
	if conclusion != ConclusionRelease && conclusion != ConclusionBlock {
		return ManualConclusion{}, ErrInvalidManual
	}
	if isBlank(reason) {
		return ManualConclusion{}, ErrInvalidManual
	}

	verdict := g.evaluateLocked(artifact)
	if verdict.Decision != DecisionPendingManual {
		return ManualConclusion{}, ErrManualNotApplicable
	}

	g.seq++
	conclusionRecord := ManualConclusion{
		ArtifactID: artifactID,
		Digest:     artifact.Digest,
		PatchID:    patchID,
		Conclusion: conclusion,
		Reason:     reason,
		Seq:        g.seq,
	}
	g.manuals[artifactID] = &conclusionRecord
	return conclusionRecord, nil
}

// Status returns the derived status of one artifact.
func (g *PatchAttestationGate) Status(artifactID string) (ArtifactStatus, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	artifact, ok := g.artifacts[artifactID]
	if !ok {
		return ArtifactStatus{}, false
	}
	verdict := g.evaluateLocked(artifact)

	activeProofs := 0
	for _, proof := range g.proofs {
		if proof.ArtifactID == artifactID && proof.State == ProofActive {
			activeProofs++
		}
	}
	manual := g.manuals[artifactID]

	return ArtifactStatus{
		ArtifactID:    artifact.ID,
		Digest:        artifact.Digest,
		Generation:    artifact.Generation,
		Decision:      verdict.Decision,
		PatchID:       verdict.PatchID,
		ActiveProofs:  activeProofs,
		ManualApplied: manual != nil && manual.Digest == artifact.Digest,
	}, true
}

// Evidence lists every proof recorded for one artifact in submission order.
func (g *PatchAttestationGate) Evidence(artifactID string) []AttestationProof {
	g.mu.Lock()
	defer g.mu.Unlock()

	evidence := make([]AttestationProof, 0)
	for _, proof := range g.proofs {
		if proof.ArtifactID == artifactID {
			evidence = append(evidence, *proof)
		}
	}
	return evidence
}

// Snapshot exports artifacts, proofs, manual conclusions and the audit sequence.
func (g *PatchAttestationGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := snapshotSchema{
		Version:   snapshotVersion,
		Seq:       g.seq,
		Config:    g.cfg,
		Artifacts: make([]ArtifactRecord, 0, len(g.artifacts)),
		Proofs:    make([]AttestationProof, 0, len(g.proofs)),
		Manuals:   make([]ManualConclusion, 0, len(g.manuals)),
	}

	artifactIDs := make([]string, 0, len(g.artifacts))
	for artifactID := range g.artifacts {
		artifactIDs = append(artifactIDs, artifactID)
	}
	sort.Strings(artifactIDs)
	for _, artifactID := range artifactIDs {
		snapshot.Artifacts = append(snapshot.Artifacts, *g.artifacts[artifactID])
	}

	for _, proof := range g.proofs {
		snapshot.Proofs = append(snapshot.Proofs, *proof)
	}

	manualIDs := make([]string, 0, len(g.manuals))
	for artifactID := range g.manuals {
		manualIDs = append(manualIDs, artifactID)
	}
	sort.Strings(manualIDs)
	for _, artifactID := range manualIDs {
		snapshot.Manuals = append(snapshot.Manuals, *g.manuals[artifactID])
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole gate state from a snapshot atomically.
func (g *PatchAttestationGate) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snapshot snapshotSchema
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	artifacts := make(map[string]*ArtifactRecord, len(snapshot.Artifacts))
	for i := range snapshot.Artifacts {
		record := snapshot.Artifacts[i]
		artifacts[record.ID] = &record
	}

	proofs := make([]*AttestationProof, 0, len(snapshot.Proofs))
	byID := make(map[string]*AttestationProof, len(snapshot.Proofs))
	for i := range snapshot.Proofs {
		proof := snapshot.Proofs[i]
		proofs = append(proofs, &proof)
		byID[proof.ID] = &proof
	}

	manuals := make(map[string]*ManualConclusion, len(snapshot.Manuals))
	for i := range snapshot.Manuals {
		conclusion := snapshot.Manuals[i]
		manuals[conclusion.ArtifactID] = &conclusion
	}

	g.cfg = snapshot.Config
	g.artifacts = artifacts
	g.proofs = proofs
	g.byID = byID
	g.manuals = manuals
	g.seq = snapshot.Seq
	return nil
}

func validateSnapshot(snapshot *snapshotSchema) error {
	if snapshot.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if snapshot.Seq < 0 {
		return errors.New("invalid audit sequence")
	}

	artifactIDs := make(map[string]struct{}, len(snapshot.Artifacts))
	artifactDigests := make(map[string]string, len(snapshot.Artifacts))
	maxSeq := snapshot.Seq
	for i := range snapshot.Artifacts {
		record := &snapshot.Artifacts[i]
		if isBlank(record.ID) || isBlank(record.Digest) || record.Generation < 1 {
			return errors.New("invalid artifact record")
		}
		if _, duplicate := artifactIDs[record.ID]; duplicate {
			return errors.New("duplicate artifact record")
		}
		artifactIDs[record.ID] = struct{}{}
		artifactDigests[record.ID] = record.Digest
		if record.Seq > maxSeq {
			maxSeq = record.Seq
		}
	}

	proofIDs := make(map[string]struct{}, len(snapshot.Proofs))
	for i := range snapshot.Proofs {
		proof := &snapshot.Proofs[i]
		if proof.ID == "" || isBlank(proof.ArtifactID) || isBlank(proof.PatchID) || isBlank(proof.Digest) {
			return errors.New("invalid proof record")
		}
		if _, known := artifactIDs[proof.ArtifactID]; !known {
			return errors.New("proof references unknown artifact")
		}
		if proof.State == ProofActive && proof.Digest != artifactDigests[proof.ArtifactID] {
			return errors.New("active proof is not bound to the current artifact digest")
		}
		if proof.Source != SourcePackager && proof.Source != SourceBuild {
			return errors.New("unknown proof source")
		}
		switch proof.State {
		case ProofActive, ProofSuperseded, ProofWithdrawn, ProofVoid:
		default:
			return errors.New("unknown proof state")
		}
		if _, duplicate := proofIDs[proof.ID]; duplicate {
			return errors.New("duplicate proof identifier")
		}
		proofIDs[proof.ID] = struct{}{}
		if proof.Seq > maxSeq {
			maxSeq = proof.Seq
		}
	}

	manualArtifacts := make(map[string]struct{}, len(snapshot.Manuals))
	for i := range snapshot.Manuals {
		conclusion := &snapshot.Manuals[i]
		if isBlank(conclusion.ArtifactID) || isBlank(conclusion.Digest) ||
			isBlank(conclusion.PatchID) || isBlank(conclusion.Reason) {
			return errors.New("invalid manual conclusion")
		}
		if _, known := artifactIDs[conclusion.ArtifactID]; !known {
			return errors.New("manual conclusion references unknown artifact")
		}
		if conclusion.Conclusion != ConclusionRelease && conclusion.Conclusion != ConclusionBlock {
			return errors.New("invalid manual conclusion choice")
		}
		if _, duplicate := manualArtifacts[conclusion.ArtifactID]; duplicate {
			return errors.New("duplicate manual conclusion")
		}
		manualArtifacts[conclusion.ArtifactID] = struct{}{}
		if conclusion.Seq > maxSeq {
			maxSeq = conclusion.Seq
		}
	}

	if snapshot.Seq < maxSeq {
		snapshot.Seq = maxSeq
	}
	return nil
}
