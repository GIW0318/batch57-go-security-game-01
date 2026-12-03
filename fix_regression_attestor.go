package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidInstance  = errors.New("invalid instance")
	ErrInstanceExists   = errors.New("instance already exists")
	ErrInstanceNotFound = errors.New("instance not found")
	ErrInstanceState    = errors.New("instance state conflict")
	ErrInstanceLimit    = errors.New("instance limit reached")
	ErrInvalidDigest    = errors.New("invalid digest")
	ErrInvalidKey       = errors.New("invalid evidence key")
	ErrEvidenceMismatch = errors.New("evidence digests do not match the instance")
	ErrEvidenceConflict = errors.New("evidence key already used with another payload")
	ErrEvidenceLimit    = errors.New("evidence limit reached")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// Instance states.
const (
	StateOpen     = "open"
	StatePending  = "pending_verification"
	StateVerified = "verified"
)

// Verdict and invalidation reasons.
const (
	ReasonPassed           = "passed"
	ReasonRegressionFailed = "regression_failed"
	ReasonPatchChanged     = "patch_digest_changed"
	ReasonSuiteChanged     = "suite_revision_changed"
	ReasonArtifactChanged  = "artifact_digest_changed"
)

// AttestorConfig carries the hard caps of the module.
type AttestorConfig struct {
	MaxInstances           int
	MaxEvidencePerInstance int
}

// Evidence is one regression submission bound to three digests.
type Evidence struct {
	PatchDigest    string
	SuiteRevision  string
	ArtifactDigest string
	Passed         bool
	Detail         string
}

// Conclusion is one immutable verification conclusion.
type Conclusion struct {
	InstanceID     string
	Seq            uint64
	EvidenceSeq    uint64
	PatchDigest    string
	SuiteRevision  string
	ArtifactDigest string
	Passed         bool
	Valid          bool
	InvalidReason  string
}

// Instance is the public view of one fix instance.
type Instance struct {
	ID             string
	State          string
	PatchDigest    string
	SuiteRevision  string
	ArtifactDigest string
	Conclusions    int
	Failures       int
}

// Verdict reports the result of one evidence submission.
type Verdict struct {
	InstanceID    string
	Accepted      bool
	State         string
	ConclusionSeq uint64
	Reason        string
}

// FixRegressionAttestor binds fix verification conclusions to three digests.
type FixRegressionAttestor struct {
	cfg AttestorConfig
	mu  sync.Mutex
}

// NewFixRegressionAttestor builds an empty attestor.
func NewFixRegressionAttestor(cfg AttestorConfig) *FixRegressionAttestor {
	return &FixRegressionAttestor{cfg: cfg}
}

// Config returns the caps the attestor was built with.
func (a *FixRegressionAttestor) Config() AttestorConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// OpenInstance registers one instance in the open state with its patch digest.
func (a *FixRegressionAttestor) OpenInstance(instanceID, patchDigest string) (Instance, error) {
	return Instance{}, errNotImplemented
}

// SetPatchDigest replaces the patch digest and invalidates a verified outcome.
func (a *FixRegressionAttestor) SetPatchDigest(instanceID, digest string) (Instance, error) {
	return Instance{}, errNotImplemented
}

// SetSuiteRevision replaces the suite revision and invalidates a verified outcome.
func (a *FixRegressionAttestor) SetSuiteRevision(instanceID, revision string) (Instance, error) {
	return Instance{}, errNotImplemented
}

// SetArtifactDigest replaces the artifact digest and invalidates a verified outcome.
func (a *FixRegressionAttestor) SetArtifactDigest(instanceID, digest string) (Instance, error) {
	return Instance{}, errNotImplemented
}

// BeginVerification moves an open instance into pending verification.
func (a *FixRegressionAttestor) BeginVerification(instanceID string) (Instance, error) {
	return Instance{}, errNotImplemented
}

// SubmitEvidence records one regression result.
func (a *FixRegressionAttestor) SubmitEvidence(instanceID, key string, evidence Evidence) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// InstanceOf returns one instance record.
func (a *FixRegressionAttestor) InstanceOf(instanceID string) (Instance, bool) {
	return Instance{}, false
}

// Conclusion returns the current valid passing conclusion of one instance.
func (a *FixRegressionAttestor) Conclusion(instanceID string) (Conclusion, bool) {
	return Conclusion{}, false
}

// History returns all conclusions in submission order.
func (a *FixRegressionAttestor) History(instanceID string) []Conclusion {
	return nil
}

// FailedEvidence returns every failed submission in arrival order.
func (a *FixRegressionAttestor) FailedEvidence(instanceID string) []Evidence {
	return nil
}

// Snapshot exports instances, conclusions, failures and evidence keys.
func (a *FixRegressionAttestor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (a *FixRegressionAttestor) Restore(data []byte) error {
	return errNotImplemented
}
