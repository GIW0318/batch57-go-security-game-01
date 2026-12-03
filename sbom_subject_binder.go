package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidArtifact    = errors.New("invalid artifact")
	ErrArtifactExists     = errors.New("artifact already registered")
	ErrArtifactNotFound   = errors.New("artifact not found")
	ErrInvalidSBOM        = errors.New("invalid sbom submission")
	ErrInvalidDigest      = errors.New("invalid subject digest")
	ErrSameDigest         = errors.New("digest unchanged")
	ErrGenerationConflict = errors.New("generation conflict")
	ErrBadSnapshot        = errors.New("malformed binder snapshot")
)

// Binding states.
const (
	BindingActive     = "active"
	BindingPending    = "pending"
	BindingSuperseded = "superseded"
	BindingHistorical = "historical"
)

// Artifact is one registered artifact with its current subject digest.
type Artifact struct {
	ID     string
	Digest string
	Epoch  int
}

// Binding is one SBOM bound to a declared subject digest.
type Binding struct {
	SBOMID     string
	ArtifactID string
	Subjects   []string
	Primary    string
	Generation int
	Epoch      int
	State      string
	Components []string
}

// SbomSubjectBinder owns artifacts and SBOM bindings.
type SbomSubjectBinder struct {
	mu sync.Mutex
}

// NewSbomSubjectBinder builds an empty binder.
func NewSbomSubjectBinder() *SbomSubjectBinder {
	return &SbomSubjectBinder{}
}

// RegisterArtifact adds one artifact with its first subject digest.
func (b *SbomSubjectBinder) RegisterArtifact(artifactID, digest string) (Artifact, error) {
	return Artifact{}, errNotImplemented
}

// RebuildArtifact replaces the digest and retires all earlier bindings.
func (b *SbomSubjectBinder) RebuildArtifact(artifactID, newDigest string) (Artifact, error) {
	return Artifact{}, errNotImplemented
}

// SubmitSBOM declares one SBOM for an artifact at a generation.
func (b *SbomSubjectBinder) SubmitSBOM(sbomID, artifactID string, subjects []string, generation int, components []string) (Binding, error) {
	return Binding{}, errNotImplemented
}

// CurrentBinding returns the binding that participates in judgement.
func (b *SbomSubjectBinder) CurrentBinding(artifactID string) (Binding, bool) {
	return Binding{}, false
}

// CurrentComponents returns the components of the current binding.
func (b *SbomSubjectBinder) CurrentComponents(artifactID string) ([]string, bool) {
	return nil, false
}

// History lists the bindings retired by artifact rebuilds.
func (b *SbomSubjectBinder) History(artifactID string) []Binding {
	return nil
}

// PendingBindings lists bindings whose primary digest does not match.
func (b *SbomSubjectBinder) PendingBindings() []Binding {
	return nil
}

// BindingState returns one binding record.
func (b *SbomSubjectBinder) BindingState(sbomID string) (Binding, bool) {
	return Binding{}, false
}

// ArtifactState returns one artifact record.
func (b *SbomSubjectBinder) ArtifactState(artifactID string) (Artifact, bool) {
	return Artifact{}, false
}

// Snapshot exports artifacts and bindings.
func (b *SbomSubjectBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (b *SbomSubjectBinder) Restore(data []byte) error {
	return errNotImplemented
}
