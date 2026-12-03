package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidCredential   = errors.New("invalid passkey credential")
	ErrCredentialExists    = errors.New("passkey credential already exists")
	ErrCredentialNotFound  = errors.New("passkey credential not found")
	ErrCredentialSuspended = errors.New("passkey credential suspended")
	ErrCredentialRetired   = errors.New("passkey credential retired")
	ErrSubjectMismatch     = errors.New("assertion subject does not own credential")
	ErrSubjectLimit        = errors.New("per-subject credential limit reached")
	ErrCredentialLimit     = errors.New("credential limit reached")
	ErrCounterReplay       = errors.New("signature counter not greater than watermark")
	ErrCounterRegressed    = errors.New("signature counter regressed")
	ErrTickOrder           = errors.New("logical tick moved backwards")
	ErrBadSnapshot         = errors.New("malformed counter snapshot")
)

// Credential states.
const (
	CredentialActive    = "active"
	CredentialSuspended = "suspended"
	CredentialReplaced  = "replaced"
)

// Assertion decisions.
const (
	DecisionAccepted  = "accepted"
	DecisionSuspended = "suspended"
	DecisionRejected  = "rejected"
)

// Suspension reasons.
const (
	ReasonReplay    = "counter_replay"
	ReasonRegressed = "counter_regressed"
	ReasonManual    = "manual_suspension"
)

// Gate rejection reason codes carried by AssertionResult.Reason.
const (
	reasonCredentialNotFound = "credential_not_found"
	reasonSubjectMismatch    = "subject_mismatch"
	reasonCredentialRetired  = "credential_retired"
)

const (
	defaultMaxCredentials = 1000
	defaultMaxPerSubject  = 10

	snapshotKind    = "signature_counter_guard_snapshot"
	snapshotVersion = 1
)

// CounterConfig carries the hard limits of the module.
type CounterConfig struct {
	MaxCredentials int
	MaxPerSubject  int
}

// PasskeyCredential is one registered passkey and its counter watermark.
type PasskeyCredential struct {
	CredentialID    string
	SubjectID       string
	State           string
	CounterCapable  bool
	Watermark       uint32
	SuspendedReason string
	ReplacedBy      string
	RetiredAt       int64
	CreatedAt       int64
}

// AssertionResult is the admission decision for one assertion counter.
type AssertionResult struct {
	CredentialID string
	Decision     string
	Counter      uint32
	Watermark    uint32
	Reason       string
}

// snapshotDoc is the serialized form of the whole guard.
type snapshotDoc struct {
	Kind        string              `json:"kind"`
	Version     int                 `json:"version"`
	Tick        int64               `json:"tick"`
	Config      CounterConfig       `json:"config"`
	Credentials []PasskeyCredential `json:"credentials"`
}

// SignatureCounterGuard owns passkey credentials and their counter watermarks.
type SignatureCounterGuard struct {
	cfg   CounterConfig
	creds map[string]*PasskeyCredential
	now   int64
	mu    sync.Mutex
}

// NewSignatureCounterGuard builds an empty module with the given limits.
func NewSignatureCounterGuard(cfg CounterConfig) *SignatureCounterGuard {
	return &SignatureCounterGuard{
		cfg:   normalizeConfig(cfg),
		creds: make(map[string]*PasskeyCredential),
	}
}

// Config returns the normalized limits.
func (g *SignatureCounterGuard) Config() CounterConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetTick moves the logical clock forward. Ticks are logical values and never
// read the system clock; moving backwards is rejected.
func (g *SignatureCounterGuard) SetTick(tick int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if tick < g.now {
		return ErrTickOrder
	}
	g.now = tick
	return nil
}

// RegisterCredential adds one active passkey credential for a subject.
func (g *SignatureCounterGuard) RegisterCredential(subjectID, credentialID string, counterCapable bool) (PasskeyCredential, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(subjectID) || isBlank(credentialID) {
		return PasskeyCredential{}, ErrInvalidCredential
	}
	if _, exists := g.creds[credentialID]; exists {
		return PasskeyCredential{}, ErrCredentialExists
	}

	subjectCount := 0
	for _, cred := range g.creds {
		if cred.SubjectID == subjectID {
			subjectCount++
		}
	}
	if subjectCount >= g.cfg.MaxPerSubject {
		return PasskeyCredential{}, ErrSubjectLimit
	}
	if len(g.creds) >= g.cfg.MaxCredentials {
		return PasskeyCredential{}, ErrCredentialLimit
	}

	cred := &PasskeyCredential{
		CredentialID:   credentialID,
		SubjectID:      subjectID,
		State:          CredentialActive,
		CounterCapable: counterCapable,
		Watermark:      0,
		CreatedAt:      g.now,
	}
	g.creds[credentialID] = cred
	return *cred, nil
}

// SubmitAssertion admits one signature counter against the stored watermark.
// Lookup, subject/state gates and the counter compare-and-advance all run
// under the same lock, so the watermark transition is atomic.
func (g *SignatureCounterGuard) SubmitAssertion(subjectID, credentialID string, counter uint32) (AssertionResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	cred, found := g.creds[credentialID]
	if !found {
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionRejected,
			Counter:      counter,
			Reason:       reasonCredentialNotFound,
		}, ErrCredentialNotFound
	}

	if cred.SubjectID != subjectID {
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionRejected,
			Counter:      counter,
			Watermark:    cred.Watermark,
			Reason:       reasonSubjectMismatch,
		}, ErrSubjectMismatch
	}

	switch cred.State {
	case CredentialSuspended:
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionRejected,
			Counter:      counter,
			Watermark:    cred.Watermark,
			Reason:       cred.SuspendedReason,
		}, ErrCredentialSuspended
	case CredentialReplaced:
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionRejected,
			Counter:      counter,
			Watermark:    cred.Watermark,
			Reason:       reasonCredentialRetired,
		}, ErrCredentialRetired
	}

	// Counter-free path: an authenticator that never reports a usable counter
	// is always admitted and its watermark stays zero. Zero-equals-zero is a
	// normal no-advance and must never be treated as replay.
	if !cred.CounterCapable {
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionAccepted,
			Counter:      counter,
			Watermark:    0,
		}, nil
	}

	// Counter-capable path: strict greater advances the watermark; equality
	// at a non-zero watermark is replay; a smaller counter is regression.
	switch {
	case counter > cred.Watermark:
		cred.Watermark = counter
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionAccepted,
			Counter:      counter,
			Watermark:    counter,
		}, nil
	case counter == cred.Watermark && counter != 0:
		cred.State = CredentialSuspended
		cred.SuspendedReason = ReasonReplay
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionSuspended,
			Counter:      counter,
			Watermark:    cred.Watermark,
			Reason:       ReasonReplay,
		}, ErrCounterReplay
	case counter < cred.Watermark:
		cred.State = CredentialSuspended
		cred.SuspendedReason = ReasonRegressed
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionSuspended,
			Counter:      counter,
			Watermark:    cred.Watermark,
			Reason:       ReasonRegressed,
		}, ErrCounterRegressed
	default:
		// counter == watermark == 0: no advancement, still accepted.
		return AssertionResult{
			CredentialID: credentialID,
			Decision:     DecisionAccepted,
			Counter:      counter,
			Watermark:    0,
		}, nil
	}
}

// CredentialState returns one credential record.
func (g *SignatureCounterGuard) CredentialState(credentialID string) (PasskeyCredential, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	cred, ok := g.creds[credentialID]
	if !ok {
		return PasskeyCredential{}, false
	}
	return *cred, true
}

// SuspendCredential suspends one credential with an explicit reason. A
// repeated suspension returns the stored record unchanged.
func (g *SignatureCounterGuard) SuspendCredential(credentialID, reason string) (PasskeyCredential, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	cred, ok := g.creds[credentialID]
	if !ok {
		return PasskeyCredential{}, ErrCredentialNotFound
	}
	if cred.State == CredentialReplaced {
		return PasskeyCredential{}, ErrCredentialRetired
	}
	if cred.State == CredentialSuspended {
		return *cred, nil
	}
	if isBlank(reason) {
		reason = ReasonManual
	}

	cred.State = CredentialSuspended
	cred.SuspendedReason = reason
	return *cred, nil
}

// ReplaceCredential retires oldCredentialID and registers a fresh identity
// that inherits the subject and the counter-capability. Suspension is only
// lifted through this replacement path.
func (g *SignatureCounterGuard) ReplaceCredential(oldCredentialID, newCredentialID string) (PasskeyCredential, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	old, ok := g.creds[oldCredentialID]
	if !ok {
		return PasskeyCredential{}, ErrCredentialNotFound
	}
	if old.State == CredentialReplaced {
		return PasskeyCredential{}, ErrCredentialRetired
	}
	if isBlank(newCredentialID) {
		return PasskeyCredential{}, ErrInvalidCredential
	}
	if newCredentialID == oldCredentialID {
		return PasskeyCredential{}, ErrInvalidCredential
	}
	if _, occupied := g.creds[newCredentialID]; occupied {
		return PasskeyCredential{}, ErrCredentialExists
	}

	old.State = CredentialReplaced
	old.ReplacedBy = newCredentialID
	old.RetiredAt = g.now

	fresh := &PasskeyCredential{
		CredentialID:   newCredentialID,
		SubjectID:      old.SubjectID,
		State:          CredentialActive,
		CounterCapable: old.CounterCapable,
		Watermark:      0,
		CreatedAt:      g.now,
	}
	g.creds[newCredentialID] = fresh
	return *fresh, nil
}

// CredentialsBySubject lists all records of one subject in credential-ID order.
func (g *SignatureCounterGuard) CredentialsBySubject(subjectID string) []PasskeyCredential {
	g.mu.Lock()
	defer g.mu.Unlock()

	listed := make([]PasskeyCredential, 0, len(g.creds))
	for _, cred := range g.creds {
		if cred.SubjectID == subjectID {
			listed = append(listed, *cred)
		}
	}
	sort.Slice(listed, func(i, j int) bool {
		return listed[i].CredentialID < listed[j].CredentialID
	})
	return listed
}

// SweepRetired drops replaced records retired at or before the given tick.
// Active and suspended records are never touched.
func (g *SignatureCounterGuard) SweepRetired(upToTick int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := 0
	for credentialID, cred := range g.creds {
		if cred.State == CredentialReplaced && cred.RetiredAt <= upToTick {
			delete(g.creds, credentialID)
			removed++
		}
	}
	return removed
}

// ActiveCount returns the number of currently active credentials.
func (g *SignatureCounterGuard) ActiveCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	active := 0
	for _, cred := range g.creds {
		if cred.State == CredentialActive {
			active++
		}
	}
	return active
}

// Snapshot exports every credential record with its state, watermark,
// suspension reason and replacement relation.
func (g *SignatureCounterGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc := snapshotDoc{
		Kind:        snapshotKind,
		Version:     snapshotVersion,
		Tick:        g.now,
		Config:      g.cfg,
		Credentials: make([]PasskeyCredential, 0, len(g.creds)),
	}
	for _, cred := range g.creds {
		doc.Credentials = append(doc.Credentials, *cred)
	}
	sort.Slice(doc.Credentials, func(i, j int) bool {
		return doc.Credentials[i].CredentialID < doc.Credentials[j].CredentialID
	})

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore loads a snapshot atomically: the existing guard state is left
// untouched unless the whole document is valid and fully built.
func (g *SignatureCounterGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&doc); err != nil {
		return err
	}

	next := make(map[string]*PasskeyCredential, len(doc.Credentials))
	for i := range doc.Credentials {
		record := doc.Credentials[i]
		if _, duplicate := next[record.CredentialID]; duplicate {
			return fmt.Errorf("%w: duplicate credential %q", ErrBadSnapshot, record.CredentialID)
		}
		cred := record
		next[cred.CredentialID] = &cred
	}

	g.creds = next
	g.now = doc.Tick
	g.cfg = normalizeConfig(doc.Config)
	return nil
}

func validateSnapshot(doc *snapshotDoc) error {
	for i := range doc.Credentials {
		cred := &doc.Credentials[i]
		if isBlank(cred.CredentialID) || isBlank(cred.SubjectID) {
			return fmt.Errorf("%w: credential at index %d is missing identity", ErrBadSnapshot, i)
		}
		switch cred.State {
		case CredentialActive, CredentialSuspended, CredentialReplaced:
		default:
			return fmt.Errorf("%w: credential %q has unknown state %q", ErrBadSnapshot, cred.CredentialID, cred.State)
		}
		if cred.State == CredentialSuspended && isBlank(cred.SuspendedReason) {
			return fmt.Errorf("%w: suspended credential %q is missing its reason", ErrBadSnapshot, cred.CredentialID)
		}
	}
	return nil
}

func normalizeConfig(cfg CounterConfig) CounterConfig {
	if cfg.MaxCredentials <= 0 {
		cfg.MaxCredentials = defaultMaxCredentials
	}
	if cfg.MaxPerSubject <= 0 {
		cfg.MaxPerSubject = defaultMaxPerSubject
	}
	return cfg
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
