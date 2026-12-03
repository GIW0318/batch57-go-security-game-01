package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidVersionID   = errors.New("invalid key version")
	ErrVersionExists      = errors.New("key version already exists")
	ErrVersionLimit       = errors.New("key version limit reached")
	ErrVersionNotFound    = errors.New("key version not found")
	ErrPhaseConflict      = errors.New("key version phase conflict")
	ErrVersionSealed      = errors.New("key version does not accept new references")
	ErrInvalidCiphertext  = errors.New("invalid ciphertext reference")
	ErrCiphertextExists   = errors.New("ciphertext already exists")
	ErrCiphertextNotFound = errors.New("ciphertext not found")
	ErrReferenceLimit     = errors.New("ciphertext reference limit reached")
	ErrRewrapNotFound     = errors.New("rewrap record not found")
	ErrRewrapExists       = errors.New("ciphertext already has a pending rewrap")
	ErrRetirementBlocked  = errors.New("retirement blocked by references")
	ErrCensusStale        = errors.New("census generation is stale")
	ErrBadSnapshot        = errors.New("malformed census snapshot")
)

// Key version phases.
const (
	PhaseActive            = "active"
	PhaseDecryptOnly       = "decrypt_only"
	PhasePendingRetirement = "pending_retirement"
	PhaseRetired           = "retired"
)

// Rewrap states.
const (
	RewrapPending   = "pending"
	RewrapConfirmed = "confirmed"
)

// Audit actions.
const (
	AuditRetirementRequested = "retirement_requested"
	AuditRetirementApproved  = "retirement_approved"
	AuditRetirementRejected  = "retirement_rejected"
)

const (
	snapshotFormat = "key-version-census"
	snapshotSchema = 1
)

// CensusConfig carries the hard limits of the census.
type CensusConfig struct {
	MaxVersions   int
	MaxReferences int
}

// KeyVersion is one key version and its phase bookkeeping.
type KeyVersion struct {
	ID                   string
	Phase                string
	References           int
	RetirementGeneration int64
}

// CiphertextRef is one ciphertext reference held by one key version.
type CiphertextRef struct {
	CiphertextID  string
	VersionID     string
	RewrappedFrom string
}

// CensusReport is the reference census of one key version at one generation.
type CensusReport struct {
	VersionID      string
	Generation     int64
	References     int
	Ciphertexts    []string
	PendingRewraps int
	RetireAllowed  bool
}

// RewrapRecord is one rewrap of a ciphertext from an old version to a new one.
type RewrapRecord struct {
	CiphertextID string
	FromVersion  string
	ToVersion    string
	State        string
	Generation   int64
}

// AuditEntry is one retirement decision.
type AuditEntry struct {
	VersionID  string
	Action     string
	Generation int64
	Allowed    bool
	Detail     string
}

type versionState struct {
	ID                   string
	Phase                string
	RetirementGeneration int64
	References           map[string]CiphertextRef
}

// KeyVersionCensus tracks key versions, ciphertext references and rewrap
// migrations so that a version can only be retired on an empty census.
type KeyVersionCensus struct {
	mu sync.Mutex

	cfg        CensusConfig
	generation int64
	versions   map[string]*versionState
	refCount   int
	rewraps    map[string]RewrapRecord
	audit      []AuditEntry
}

type snapshotVersion struct {
	Version    KeyVersion      `json:"version"`
	References []CiphertextRef `json:"references"`
}

type censusSnapshot struct {
	Format     string            `json:"format"`
	Schema     int               `json:"schema"`
	Config     CensusConfig      `json:"config"`
	Generation int64             `json:"generation"`
	Versions   []snapshotVersion `json:"versions"`
	Rewraps    []RewrapRecord    `json:"rewraps"`
	Audit      []AuditEntry      `json:"audit"`
}

// NewKeyVersionCensus builds an empty census with the given limits.
func NewKeyVersionCensus(cfg CensusConfig) *KeyVersionCensus {
	return &KeyVersionCensus{
		cfg:      cfg,
		versions: make(map[string]*versionState),
		rewraps:  make(map[string]RewrapRecord),
		audit:    make([]AuditEntry, 0),
	}
}

// Config returns the limits the census was built with.
func (c *KeyVersionCensus) Config() CensusConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// RegisterVersion adds one key version in the active phase.
func (c *KeyVersionCensus) RegisterVersion(versionID string) (KeyVersion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(versionID) == "" {
		return KeyVersion{}, ErrInvalidVersionID
	}
	if _, exists := c.versions[versionID]; exists {
		return KeyVersion{}, ErrVersionExists
	}
	if len(c.versions) >= c.cfg.MaxVersions {
		return KeyVersion{}, ErrVersionLimit
	}

	state := &versionState{
		ID:         versionID,
		Phase:      PhaseActive,
		References: make(map[string]CiphertextRef),
	}
	c.versions[versionID] = state
	return c.versionView(state), nil
}

// SetVersionPhase moves one active version into the decrypt-only phase.
func (c *KeyVersionCensus) SetVersionPhase(versionID, phase string) (KeyVersion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.versions[versionID]
	if !ok {
		return KeyVersion{}, ErrVersionNotFound
	}
	if state.Phase != PhaseActive || phase != PhaseDecryptOnly {
		return KeyVersion{}, ErrPhaseConflict
	}

	state.Phase = PhaseDecryptOnly
	return c.versionView(state), nil
}

// RegisterCiphertext adds one ciphertext reference under an active version.
func (c *KeyVersionCensus) RegisterCiphertext(ciphertextID, versionID string) (CiphertextRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(ciphertextID) == "" {
		return CiphertextRef{}, ErrInvalidCiphertext
	}
	state, ok := c.versions[versionID]
	if !ok {
		return CiphertextRef{}, ErrVersionNotFound
	}
	if state.Phase != PhaseActive {
		return CiphertextRef{}, ErrVersionSealed
	}
	if c.hasCiphertext(ciphertextID) {
		return CiphertextRef{}, ErrCiphertextExists
	}
	if c.refCount >= c.cfg.MaxReferences {
		return CiphertextRef{}, ErrReferenceLimit
	}

	ref := CiphertextRef{
		CiphertextID: ciphertextID,
		VersionID:    versionID,
	}
	state.References[ciphertextID] = ref
	c.refCount++
	c.generation++
	return ref, nil
}

// Rewrap starts moving one ciphertext to a new version and keeps both references.
func (c *KeyVersionCensus) Rewrap(ciphertextID, newVersionID string) (RewrapRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(ciphertextID) == "" {
		return RewrapRecord{}, ErrCiphertextNotFound
	}

	record, hasRecord := c.rewraps[ciphertextID]
	if hasRecord && record.ToVersion == newVersionID {
		return record, nil
	}
	if hasRecord && record.State == RewrapPending {
		return RewrapRecord{}, ErrRewrapExists
	}

	var fromVersion string
	if hasRecord {
		state, ok := c.versions[record.ToVersion]
		if !ok {
			return RewrapRecord{}, ErrCiphertextNotFound
		}
		if _, ok := state.References[ciphertextID]; !ok {
			return RewrapRecord{}, ErrCiphertextNotFound
		}
		fromVersion = record.ToVersion
	} else {
		var ok bool
		fromVersion, ok = c.singleReferenceVersion(ciphertextID)
		if !ok {
			return RewrapRecord{}, ErrCiphertextNotFound
		}
	}

	target, ok := c.versions[newVersionID]
	if !ok {
		return RewrapRecord{}, ErrVersionNotFound
	}
	if target.Phase != PhaseActive {
		return RewrapRecord{}, ErrVersionSealed
	}
	if newVersionID == fromVersion {
		return RewrapRecord{}, ErrInvalidCiphertext
	}
	if c.refCount >= c.cfg.MaxReferences {
		return RewrapRecord{}, ErrReferenceLimit
	}

	ref := CiphertextRef{
		CiphertextID:  ciphertextID,
		VersionID:     newVersionID,
		RewrappedFrom: fromVersion,
	}
	target.References[ciphertextID] = ref
	c.refCount++
	c.generation++

	record = RewrapRecord{
		CiphertextID: ciphertextID,
		FromVersion:  fromVersion,
		ToVersion:    newVersionID,
		State:        RewrapPending,
		Generation:   c.generation,
	}
	c.rewraps[ciphertextID] = record
	return record, nil
}

// ConfirmRewrap drops the old reference of one completed rewrap.
func (c *KeyVersionCensus) ConfirmRewrap(ciphertextID string) (RewrapRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.rewraps[ciphertextID]
	if !ok {
		return RewrapRecord{}, ErrRewrapNotFound
	}
	if record.State == RewrapConfirmed {
		return record, nil
	}

	if from, ok := c.versions[record.FromVersion]; ok {
		if _, exists := from.References[ciphertextID]; exists {
			delete(from.References, ciphertextID)
			c.refCount--
		}
	}

	c.generation++
	record.State = RewrapConfirmed
	record.Generation = c.generation
	c.rewraps[ciphertextID] = record
	return record, nil
}

// Census reports the current reference census of one version.
func (c *KeyVersionCensus) Census(versionID string) (CensusReport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.versions[versionID]
	if !ok {
		return CensusReport{}, ErrVersionNotFound
	}

	refs := state.sortedReferences()
	report := CensusReport{
		VersionID:      versionID,
		Generation:     c.generation,
		References:     len(refs),
		Ciphertexts:    make([]string, 0, len(refs)),
		PendingRewraps: c.pendingRewrapsFor(versionID),
	}
	for _, ref := range refs {
		report.Ciphertexts = append(report.Ciphertexts, ref.CiphertextID)
	}

	switch state.Phase {
	case PhaseDecryptOnly:
		report.RetireAllowed = len(refs) == 0
	case PhasePendingRetirement:
		report.RetireAllowed = len(refs) == 0 &&
			state.RetirementGeneration == c.generation
	}
	return report, nil
}

// RequestRetirement asks to retire one version with an empty census.
func (c *KeyVersionCensus) RequestRetirement(versionID string) (KeyVersion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.versions[versionID]
	if !ok {
		return KeyVersion{}, ErrVersionNotFound
	}
	if state.Phase != PhaseDecryptOnly {
		return KeyVersion{}, ErrPhaseConflict
	}
	if len(state.References) != 0 {
		c.audit = append(c.audit, AuditEntry{
			VersionID:  versionID,
			Action:     AuditRetirementRequested,
			Generation: c.generation,
			Allowed:    false,
			Detail:     "census still has ciphertext references",
		})
		return KeyVersion{}, ErrRetirementBlocked
	}

	state.Phase = PhasePendingRetirement
	state.RetirementGeneration = c.generation
	c.audit = append(c.audit, AuditEntry{
		VersionID:  versionID,
		Action:     AuditRetirementRequested,
		Generation: c.generation,
		Allowed:    true,
		Detail:     "empty census recorded for retirement",
	})
	return c.versionView(state), nil
}

// Retire moves a pending version to retired when the census is still empty.
func (c *KeyVersionCensus) Retire(versionID string) (KeyVersion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.versions[versionID]
	if !ok {
		return KeyVersion{}, ErrVersionNotFound
	}
	if state.Phase != PhasePendingRetirement {
		return KeyVersion{}, ErrPhaseConflict
	}
	if state.RetirementGeneration != c.generation {
		c.audit = append(c.audit, AuditEntry{
			VersionID:  versionID,
			Action:     AuditRetirementRejected,
			Generation: c.generation,
			Allowed:    false,
			Detail:     "census generation changed after the retirement request",
		})
		return KeyVersion{}, ErrCensusStale
	}
	if len(state.References) != 0 {
		c.audit = append(c.audit, AuditEntry{
			VersionID:  versionID,
			Action:     AuditRetirementRejected,
			Generation: c.generation,
			Allowed:    false,
			Detail:     "census still has ciphertext references",
		})
		return KeyVersion{}, ErrRetirementBlocked
	}

	state.Phase = PhaseRetired
	c.audit = append(c.audit, AuditEntry{
		VersionID:  versionID,
		Action:     AuditRetirementApproved,
		Generation: c.generation,
		Allowed:    true,
		Detail:     "retirement approved on a fresh empty census",
	})
	return c.versionView(state), nil
}

// Generation returns the current reference list generation.
func (c *KeyVersionCensus) Generation() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// Version returns one key version record.
func (c *KeyVersionCensus) Version(versionID string) (KeyVersion, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.versions[versionID]
	if !ok {
		return KeyVersion{}, false
	}
	return c.versionView(state), true
}

// References lists the ciphertext references of one version in identifier order.
func (c *KeyVersionCensus) References(versionID string) []CiphertextRef {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.versions[versionID]
	if !ok {
		return nil
	}
	return state.sortedReferences()
}

// Audit lists retirement decisions in order.
func (c *KeyVersionCensus) Audit() []AuditEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	entries := make([]AuditEntry, len(c.audit))
	copy(entries, c.audit)
	return entries
}

// RewrapRecordOf returns the rewrap record of one ciphertext.
func (c *KeyVersionCensus) RewrapRecordOf(ciphertextID string) (RewrapRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.rewraps[ciphertextID]
	return record, ok
}

// Snapshot exports versions, references, rewraps and audit entries.
func (c *KeyVersionCensus) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	versionIDs := make([]string, 0, len(c.versions))
	for id := range c.versions {
		versionIDs = append(versionIDs, id)
	}
	sort.Strings(versionIDs)

	payload := censusSnapshot{
		Format:     snapshotFormat,
		Schema:     snapshotSchema,
		Config:     c.cfg,
		Generation: c.generation,
		Versions:   make([]snapshotVersion, 0, len(c.versions)),
		Rewraps:    make([]RewrapRecord, 0, len(c.rewraps)),
		Audit:      make([]AuditEntry, len(c.audit)),
	}
	copy(payload.Audit, c.audit)

	for _, id := range versionIDs {
		state := c.versions[id]
		payload.Versions = append(payload.Versions, snapshotVersion{
			Version:    c.versionView(state),
			References: state.sortedReferences(),
		})
	}

	rewrapIDs := make([]string, 0, len(c.rewraps))
	for id := range c.rewraps {
		rewrapIDs = append(rewrapIDs, id)
	}
	sort.Strings(rewrapIDs)
	for _, id := range rewrapIDs {
		payload.Rewraps = append(payload.Rewraps, c.rewraps[id])
	}

	return json.Marshal(payload)
}

// Restore loads a snapshot atomically.
func (c *KeyVersionCensus) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var payload censusSnapshot
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Schema != snapshotSchema {
		return ErrBadSnapshot
	}

	restored, err := restoreSnapshot(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = restored.cfg
	c.generation = restored.generation
	c.versions = restored.versions
	c.refCount = restored.refCount
	c.rewraps = restored.rewraps
	c.audit = restored.audit
	return nil
}

func (c *KeyVersionCensus) versionView(state *versionState) KeyVersion {
	return KeyVersion{
		ID:                   state.ID,
		Phase:                state.Phase,
		References:           len(state.References),
		RetirementGeneration: state.RetirementGeneration,
	}
}

func (c *KeyVersionCensus) hasCiphertext(ciphertextID string) bool {
	for _, state := range c.versions {
		if _, ok := state.References[ciphertextID]; ok {
			return true
		}
	}
	return false
}

func (c *KeyVersionCensus) singleReferenceVersion(ciphertextID string) (string, bool) {
	var found string
	for id, state := range c.versions {
		if _, ok := state.References[ciphertextID]; ok {
			if found != "" {
				return "", false
			}
			found = id
		}
	}
	return found, found != ""
}

func (c *KeyVersionCensus) pendingRewrapsFor(versionID string) int {
	pending := 0
	for _, record := range c.rewraps {
		if record.State == RewrapPending &&
			(record.FromVersion == versionID || record.ToVersion == versionID) {
			pending++
		}
	}
	return pending
}

func (state *versionState) sortedReferences() []CiphertextRef {
	ids := make([]string, 0, len(state.References))
	for id := range state.References {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	refs := make([]CiphertextRef, 0, len(ids))
	for _, id := range ids {
		refs = append(refs, state.References[id])
	}
	return refs
}

func restoreSnapshot(payload censusSnapshot) (*KeyVersionCensus, error) {
	if payload.Generation < 0 {
		return nil, ErrBadSnapshot
	}
	if len(payload.Versions) > payload.Config.MaxVersions {
		return nil, ErrBadSnapshot
	}

	state := &KeyVersionCensus{
		cfg:        payload.Config,
		generation: payload.Generation,
		versions:   make(map[string]*versionState, len(payload.Versions)),
		rewraps:    make(map[string]RewrapRecord, len(payload.Rewraps)),
		audit:      make([]AuditEntry, len(payload.Audit)),
	}
	copy(state.audit, payload.Audit)

	for _, saved := range payload.Versions {
		version := saved.Version
		if strings.TrimSpace(version.ID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.versions[version.ID]; exists {
			return nil, ErrBadSnapshot
		}
		if !validPhase(version.Phase) {
			return nil, ErrBadSnapshot
		}
		if version.References != len(saved.References) {
			return nil, ErrBadSnapshot
		}
		if version.RetirementGeneration < 0 || version.RetirementGeneration > payload.Generation {
			return nil, ErrBadSnapshot
		}
		if (version.Phase == PhaseActive || version.Phase == PhaseDecryptOnly) &&
			version.RetirementGeneration != 0 {
			return nil, ErrBadSnapshot
		}

		savedState := &versionState{
			ID:                   version.ID,
			Phase:                version.Phase,
			RetirementGeneration: version.RetirementGeneration,
			References:           make(map[string]CiphertextRef, len(saved.References)),
		}
		for _, ref := range saved.References {
			if strings.TrimSpace(ref.CiphertextID) == "" || ref.VersionID != version.ID {
				return nil, ErrBadSnapshot
			}
			if _, exists := savedState.References[ref.CiphertextID]; exists {
				return nil, ErrBadSnapshot
			}
			savedState.References[ref.CiphertextID] = ref
			state.refCount++
		}
		if (version.Phase == PhasePendingRetirement || version.Phase == PhaseRetired) &&
			len(savedState.References) != 0 {
			return nil, ErrBadSnapshot
		}
		state.versions[version.ID] = savedState
	}

	if state.refCount > payload.Config.MaxReferences {
		return nil, ErrBadSnapshot
	}

	ciphertextVersions := make(map[string][]string)
	for versionID, version := range state.versions {
		for ciphertextID, ref := range version.References {
			if ref.RewrappedFrom != "" {
				if _, ok := state.versions[ref.RewrappedFrom]; !ok {
					return nil, ErrBadSnapshot
				}
			}
			ciphertextVersions[ciphertextID] = append(ciphertextVersions[ciphertextID], versionID)
		}
	}
	for _, versions := range ciphertextVersions {
		if len(versions) > 2 {
			return nil, ErrBadSnapshot
		}
	}

	for _, record := range payload.Rewraps {
		if strings.TrimSpace(record.CiphertextID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.rewraps[record.CiphertextID]; exists {
			return nil, ErrBadSnapshot
		}
		if record.State != RewrapPending && record.State != RewrapConfirmed {
			return nil, ErrBadSnapshot
		}
		if record.Generation < 0 || record.Generation > payload.Generation {
			return nil, ErrBadSnapshot
		}
		if record.FromVersion == record.ToVersion {
			return nil, ErrBadSnapshot
		}
		from, fromOK := state.versions[record.FromVersion]
		to, toOK := state.versions[record.ToVersion]
		if !fromOK || !toOK {
			return nil, ErrBadSnapshot
		}
		_, fromReference := from.References[record.CiphertextID]
		toReference, toReferenceOK := to.References[record.CiphertextID]
		if !toReferenceOK || toReference.RewrappedFrom != record.FromVersion {
			return nil, ErrBadSnapshot
		}
		if record.State == RewrapPending {
			if !fromReference {
				return nil, ErrBadSnapshot
			}
			if len(ciphertextVersions[record.CiphertextID]) != 2 {
				return nil, ErrBadSnapshot
			}
		} else {
			if fromReference {
				return nil, ErrBadSnapshot
			}
			if len(ciphertextVersions[record.CiphertextID]) != 1 {
				return nil, ErrBadSnapshot
			}
		}
		state.rewraps[record.CiphertextID] = record
	}

	for ciphertextID, versions := range ciphertextVersions {
		record, rewrapped := state.rewraps[ciphertextID]
		switch {
		case rewrapped && record.State == RewrapPending && len(versions) != 2:
			return nil, ErrBadSnapshot
		case rewrapped && record.State == RewrapConfirmed && len(versions) != 1:
			return nil, ErrBadSnapshot
		case !rewrapped && len(versions) != 1:
			return nil, ErrBadSnapshot
		}
	}

	for _, entry := range state.audit {
		if _, ok := state.versions[entry.VersionID]; !ok {
			return nil, ErrBadSnapshot
		}
		if entry.Generation < 0 || entry.Generation > payload.Generation {
			return nil, ErrBadSnapshot
		}
		switch entry.Action {
		case AuditRetirementRequested:
		case AuditRetirementApproved:
			if !entry.Allowed {
				return nil, ErrBadSnapshot
			}
		case AuditRetirementRejected:
			if entry.Allowed {
				return nil, ErrBadSnapshot
			}
		default:
			return nil, ErrBadSnapshot
		}
	}

	return state, nil
}

func validPhase(phase string) bool {
	switch phase {
	case PhaseActive, PhaseDecryptOnly, PhasePendingRetirement, PhaseRetired:
		return true
	default:
		return false
	}
}
