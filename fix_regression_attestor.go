package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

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

// Snapshot envelope markers.
const (
	snapshotKind    = "gsb/batch57-go-safety-vuln-13/fix_regression_attestor"
	snapshotVersion = 1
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

// evidenceKeyRecord binds an idempotent evidence key to the outcome of its
// first submission. Replaying the same key with the same payload returns the
// recorded verdict without appending any record.
type evidenceKeyRecord struct {
	Evidence      Evidence `json:"evidence"`
	ConclusionSeq uint64   `json:"conclusion_seq"`
	EvidenceSeq   uint64   `json:"evidence_seq"`
	Accepted      bool     `json:"accepted"`
	State         string   `json:"state"`
	Reason        string   `json:"reason"`
}

// instanceRecord is the mutable aggregate for one vulnerability instance.
// Every mutation happens while the attestor mutex is held.
type instanceRecord struct {
	ID             string
	State          string
	PatchDigest    string
	SuiteRevision  string
	ArtifactDigest string

	conclusionSeq uint64
	evidenceSeq   uint64

	// conclusions holds every conclusion in submission order, including
	// failed and subsequently invalidated passes (read-only audit trail).
	conclusions []Conclusion
	// failed holds every failed evidence payload in arrival order; entries are
	// never overwritten or removed.
	failed []Evidence
	// keys maps an evidence key to its first-submission record.
	keys map[string]*evidenceKeyRecord
}

// FixRegressionAttestor binds fix verification conclusions to three digests.
type FixRegressionAttestor struct {
	cfg       AttestorConfig
	mu        sync.Mutex
	instances map[string]*instanceRecord
}

// NewFixRegressionAttestor builds an empty attestor.
func NewFixRegressionAttestor(cfg AttestorConfig) *FixRegressionAttestor {
	return &FixRegressionAttestor{
		cfg:       cfg,
		instances: make(map[string]*instanceRecord),
	}
}

// Config returns the caps the attestor was built with.
func (a *FixRegressionAttestor) Config() AttestorConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// view builds a defensive public snapshot of one instance record.
func (a *FixRegressionAttestor) view(rec *instanceRecord) Instance {
	return Instance{
		ID:             rec.ID,
		State:          rec.State,
		PatchDigest:    rec.PatchDigest,
		SuiteRevision:  rec.SuiteRevision,
		ArtifactDigest: rec.ArtifactDigest,
		Conclusions:    len(rec.conclusions),
		Failures:       len(rec.failed),
	}
}

// OpenInstance registers one instance in the open state with its patch digest.
func (a *FixRegressionAttestor) OpenInstance(instanceID, patchDigest string) (Instance, error) {
	if isBlank(instanceID) {
		return Instance{}, ErrInvalidInstance
	}
	if isBlank(patchDigest) {
		return Instance{}, ErrInvalidDigest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.instances == nil {
		a.instances = make(map[string]*instanceRecord)
	}
	if _, exists := a.instances[instanceID]; exists {
		return Instance{}, ErrInstanceExists
	}
	if len(a.instances) >= a.cfg.MaxInstances {
		return Instance{}, ErrInstanceLimit
	}

	rec := &instanceRecord{
		ID:          instanceID,
		State:       StateOpen,
		PatchDigest: patchDigest,
		keys:        make(map[string]*evidenceKeyRecord),
	}
	a.instances[instanceID] = rec
	return a.view(rec), nil
}

// updateBinding replaces one of the three binding values. A value equal to the
// current one is a no-op. A real change on a verified instance invalidates the
// current effective conclusion (with a change-specific reason) and moves the
// instance back to pending verification.
func (a *FixRegressionAttestor) updateBinding(instanceID, value, invalidReason string,
	current func(*instanceRecord) string, assign func(*instanceRecord, string)) (Instance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.instances[instanceID]
	if !ok {
		return Instance{}, ErrInstanceNotFound
	}
	if isBlank(value) {
		return Instance{}, ErrInvalidDigest
	}
	if current(rec) == value {
		return a.view(rec), nil
	}

	assign(rec, value)

	if rec.State == StateVerified {
		for i := range rec.conclusions {
			if rec.conclusions[i].Valid {
				rec.conclusions[i].Valid = false
				rec.conclusions[i].InvalidReason = invalidReason
			}
		}
		rec.State = StatePending
	}
	return a.view(rec), nil
}

// SetPatchDigest replaces the patch digest and invalidates a verified outcome.
func (a *FixRegressionAttestor) SetPatchDigest(instanceID, digest string) (Instance, error) {
	return a.updateBinding(instanceID, digest, ReasonPatchChanged,
		func(r *instanceRecord) string { return r.PatchDigest },
		func(r *instanceRecord, v string) { r.PatchDigest = v })
}

// SetSuiteRevision replaces the suite revision and invalidates a verified outcome.
// Two runs sharing the same revision string are treated as the same revision
// even if the underlying case set changed; only a revision-string change fires.
func (a *FixRegressionAttestor) SetSuiteRevision(instanceID, revision string) (Instance, error) {
	return a.updateBinding(instanceID, revision, ReasonSuiteChanged,
		func(r *instanceRecord) string { return r.SuiteRevision },
		func(r *instanceRecord, v string) { r.SuiteRevision = v })
}

// SetArtifactDigest replaces the artifact digest and invalidates a verified outcome.
func (a *FixRegressionAttestor) SetArtifactDigest(instanceID, digest string) (Instance, error) {
	return a.updateBinding(instanceID, digest, ReasonArtifactChanged,
		func(r *instanceRecord) string { return r.ArtifactDigest },
		func(r *instanceRecord, v string) { r.ArtifactDigest = v })
}

// BeginVerification moves an open instance into pending verification. Repeated
// calls while pending are idempotent; a verified instance rejects the move.
func (a *FixRegressionAttestor) BeginVerification(instanceID string) (Instance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.instances[instanceID]
	if !ok {
		return Instance{}, ErrInstanceNotFound
	}

	switch rec.State {
	case StateOpen:
		rec.State = StatePending
	case StatePending:
		// Already awaiting evidence: return the same state.
	case StateVerified:
		return Instance{}, ErrInstanceState
	default:
		return Instance{}, ErrInstanceState
	}
	return a.view(rec), nil
}

// bindingsMatch reports whether the submitted evidence binds exactly the
// instance's current three values, all of which must be non-empty.
func bindingsMatch(rec *instanceRecord, evidence Evidence) bool {
	return evidence.PatchDigest != "" &&
		evidence.SuiteRevision != "" &&
		evidence.ArtifactDigest != "" &&
		evidence.PatchDigest == rec.PatchDigest &&
		evidence.SuiteRevision == rec.SuiteRevision &&
		evidence.ArtifactDigest == rec.ArtifactDigest
}

// SubmitEvidence records one regression result.
func (a *FixRegressionAttestor) SubmitEvidence(instanceID, key string, evidence Evidence) (Verdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.instances[instanceID]
	if !ok {
		return Verdict{}, ErrInstanceNotFound
	}
	if isBlank(key) {
		return Verdict{}, ErrInvalidKey
	}

	// Key idempotency/conflict is resolved before the state gate so that a
	// replay of an already-known key keeps returning its original verdict even
	// after the instance moved on, while a reused key with another payload
	// always conflicts.
	if prior, exists := rec.keys[key]; exists {
		if prior.Evidence == evidence {
			return Verdict{
				InstanceID:    instanceID,
				Accepted:      prior.Accepted,
				State:         prior.State,
				ConclusionSeq: prior.ConclusionSeq,
				Reason:        prior.Reason,
			}, nil
		}
		return Verdict{}, ErrEvidenceConflict
	}

	if rec.State != StatePending {
		return Verdict{}, ErrInstanceState
	}

	if len(rec.keys) >= a.cfg.MaxEvidencePerInstance {
		return Verdict{}, ErrEvidenceLimit
	}

	// A binding mismatch writes nothing: no conclusion, no key, no state move.
	if !bindingsMatch(rec, evidence) {
		return Verdict{}, ErrEvidenceMismatch
	}

	// Commit the whole submission atomically. Counters, conclusion, failure
	// trail, key binding and state transition are updated together.
	rec.evidenceSeq++
	rec.conclusionSeq++
	seq := rec.conclusionSeq
	evidenceSeq := rec.evidenceSeq

	conclusion := Conclusion{
		InstanceID:     instanceID,
		Seq:            seq,
		EvidenceSeq:    evidenceSeq,
		PatchDigest:    evidence.PatchDigest,
		SuiteRevision:  evidence.SuiteRevision,
		ArtifactDigest: evidence.ArtifactDigest,
		Passed:         evidence.Passed,
	}
	record := &evidenceKeyRecord{
		Evidence:      evidence,
		ConclusionSeq: seq,
		EvidenceSeq:   evidenceSeq,
		Accepted:      true,
	}
	verdict := Verdict{
		InstanceID:    instanceID,
		Accepted:      true,
		ConclusionSeq: seq,
	}

	if evidence.Passed {
		conclusion.Valid = true
		rec.State = StateVerified
		verdict.State = StateVerified
		verdict.Reason = ReasonPassed
		record.State = StateVerified
		record.Reason = ReasonPassed
	} else {
		// Failure reopens the instance and retains the payload in arrival
		// order; the Detail is appended verbatim and never overwritten.
		conclusion.Valid = false
		conclusion.InvalidReason = ReasonRegressionFailed
		rec.State = StateOpen
		rec.failed = append(rec.failed, evidence)
		verdict.State = StateOpen
		verdict.Reason = ReasonRegressionFailed
		record.State = StateOpen
		record.Reason = ReasonRegressionFailed
	}

	rec.conclusions = append(rec.conclusions, conclusion)
	rec.keys[key] = record

	return verdict, nil
}

// InstanceOf returns one instance record.
func (a *FixRegressionAttestor) InstanceOf(instanceID string) (Instance, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.instances[instanceID]
	if !ok {
		return Instance{}, false
	}
	return a.view(rec), true
}

// Conclusion returns the current valid passing conclusion of one instance.
// Invalidated and failed conclusions are never returned here; they remain
// available through History.
func (a *FixRegressionAttestor) Conclusion(instanceID string) (Conclusion, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.instances[instanceID]
	if !ok {
		return Conclusion{}, false
	}
	for i := range rec.conclusions {
		if rec.conclusions[i].Valid && rec.conclusions[i].Passed {
			return rec.conclusions[i], true
		}
	}
	return Conclusion{}, false
}

// History returns all conclusions in submission order.
func (a *FixRegressionAttestor) History(instanceID string) []Conclusion {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.instances[instanceID]
	if !ok {
		return nil
	}
	return append([]Conclusion(nil), rec.conclusions...)
}

// FailedEvidence returns every failed submission in arrival order.
func (a *FixRegressionAttestor) FailedEvidence(instanceID string) []Evidence {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.instances[instanceID]
	if !ok {
		return nil
	}
	return append([]Evidence(nil), rec.failed...)
}

type snapshotFile struct {
	Kind      string             `json:"kind"`
	Version   int                `json:"version"`
	Instances []instanceSnapshot `json:"instances"`
}

type instanceSnapshot struct {
	ID             string             `json:"id"`
	State          string             `json:"state"`
	PatchDigest    string             `json:"patch_digest"`
	SuiteRevision  string             `json:"suite_revision"`
	ArtifactDigest string             `json:"artifact_digest"`
	ConclusionSeq  uint64             `json:"conclusion_seq"`
	EvidenceSeq    uint64             `json:"evidence_seq"`
	Conclusions    []Conclusion       `json:"conclusions"`
	Failed         []Evidence         `json:"failed_evidence"`
	Keys           []keySnapshotEntry `json:"keys"`
}

type keySnapshotEntry struct {
	Key    string            `json:"key"`
	Record evidenceKeyRecord `json:"record"`
}

// Snapshot exports instances, states, the three digests, conclusions, failed
// evidence and evidence-key bindings as one JSON document.
func (a *FixRegressionAttestor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	env := snapshotFile{
		Kind:    snapshotKind,
		Version: snapshotVersion,
	}

	for _, rec := range a.instances {
		entry := instanceSnapshot{
			ID:             rec.ID,
			State:          rec.State,
			PatchDigest:    rec.PatchDigest,
			SuiteRevision:  rec.SuiteRevision,
			ArtifactDigest: rec.ArtifactDigest,
			ConclusionSeq:  rec.conclusionSeq,
			EvidenceSeq:    rec.evidenceSeq,
			Conclusions:    append([]Conclusion(nil), rec.conclusions...),
			Failed:         append([]Evidence(nil), rec.failed...),
		}
		for key, record := range rec.keys {
			entry.Keys = append(entry.Keys, keySnapshotEntry{
				Key:    key,
				Record: *record,
			})
		}
		env.Instances = append(env.Instances, entry)
	}

	data, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("snapshot fix regression attestor: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot atomically. The document is fully decoded and
// validated into a fresh aggregate before the live state is swapped; any
// malformed payload returns ErrBadSnapshot and leaves existing content intact.
func (a *FixRegressionAttestor) Restore(data []byte) error {
	var env snapshotFile
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if env.Kind != snapshotKind || env.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*instanceRecord, len(env.Instances))
	for _, entry := range env.Instances {
		if isBlank(entry.ID) {
			return ErrBadSnapshot
		}
		switch entry.State {
		case StateOpen, StatePending, StateVerified:
		default:
			return ErrBadSnapshot
		}
		if entry.PatchDigest == "" {
			return ErrBadSnapshot
		}
		if _, duplicated := restored[entry.ID]; duplicated {
			return ErrBadSnapshot
		}

		rec := &instanceRecord{
			ID:             entry.ID,
			State:          entry.State,
			PatchDigest:    entry.PatchDigest,
			SuiteRevision:  entry.SuiteRevision,
			ArtifactDigest: entry.ArtifactDigest,
			conclusionSeq:  entry.ConclusionSeq,
			evidenceSeq:    entry.EvidenceSeq,
			conclusions:    append([]Conclusion(nil), entry.Conclusions...),
			failed:         append([]Evidence(nil), entry.Failed...),
			keys:           make(map[string]*evidenceKeyRecord, len(entry.Keys)),
		}

		for _, keyEntry := range entry.Keys {
			if isBlank(keyEntry.Key) {
				return ErrBadSnapshot
			}
			if _, duplicated := rec.keys[keyEntry.Key]; duplicated {
				return ErrBadSnapshot
			}
			record := keyEntry.Record
			rec.keys[keyEntry.Key] = &record
		}

		restored[entry.ID] = rec
	}

	a.mu.Lock()
	a.instances = restored
	a.mu.Unlock()
	return nil
}
