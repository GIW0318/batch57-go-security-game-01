package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidMount       = errors.New("invalid mount")
	ErrMountExists        = errors.New("mount already exists")
	ErrMountNotFound      = errors.New("mount not found")
	ErrMountLimit         = errors.New("mount limit reached")
	ErrDepthLimit         = errors.New("mount depth limit reached")
	ErrNoFlags            = errors.New("no flags given")
	ErrInheritedFlag      = errors.New("flag is inherited from parent")
	ErrCredentialInvalid  = errors.New("credential invalid")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrBadSnapshot        = errors.New("malformed mount snapshot")
)

// Mount option flags.
const (
	FlagReadOnly MountFlags = 1 << iota
	FlagNoDevice
	FlagNoExec
	FlagNoSetUID
)

// validFlagMask is the union of the four permitted option classes.
const validFlagMask MountFlags = FlagReadOnly | FlagNoDevice | FlagNoExec | FlagNoSetUID

// snapshotVersion is the only supported snapshot format version.
const snapshotVersion = 1

// Audit event kinds.
const (
	EventMountCreated       = "mount_created"
	EventMountTightened     = "mount_tightened"
	EventCredentialIssued   = "credential_issued"
	EventCredentialConsumed = "credential_consumed"
	EventCredentialRevoked  = "credential_revoked"
)

// Remount rejection reason codes.
const (
	ReasonInheritedFlagLocked = "inherited_flag_locked"
	ReasonNothingToRelax      = "nothing_to_relax"
	ReasonStaleGeneration     = "stale_generation"
)

// MountFlags is a bit set of the four option classes.
type MountFlags uint32

// Has reports whether all the given flags are present.
func (f MountFlags) Has(flags MountFlags) bool {
	return f&flags == flags
}

// validFlagSet reports whether every set bit belongs to the four known classes.
func validFlagSet(flags MountFlags) bool {
	return flags&^validFlagMask == 0
}

// InheritanceConfig fixes the limits of the mount module.
type InheritanceConfig struct {
	MaxMounts int
	MaxDepth  int
}

// MountPoint is one mount and its effective option snapshot.
type MountPoint struct {
	MountID    string
	ParentID   string
	Declared   MountFlags
	Effective  MountFlags
	Generation int64
	Depth      int
}

// Credential is one single-use permission to relax mount flags.
type Credential struct {
	CredentialID string
	MountID      string
	Relax        MountFlags
	Generation   int64
	Used         bool
	Revoked      bool
}

// RemountOutcome is the result of one remount attempt.
type RemountOutcome struct {
	MountID    string
	Accepted   bool
	Before     MountFlags
	After      MountFlags
	Relax      MountFlags
	ReasonCode string
	Generation int64
}

// AuditEvent is one ordered record of a mount change.
type AuditEvent struct {
	Seq          int64
	Kind         string
	MountID      string
	Flags        MountFlags
	Generation   int64
	CredentialID string
	Accepted     bool
	ReasonCode   string
}

// mountRecord stores one mount together with the parent effective options
// frozen at its creation. The frozen base keeps existing children immune to
// later tighten or relax changes on their parent.
type mountRecord struct {
	MountPoint
	inherited MountFlags
}

// MountOptionInheritance owns mounts, credentials and the audit trail.
type MountOptionInheritance struct {
	cfg      InheritanceConfig
	mu       sync.Mutex
	mounts   map[string]*mountRecord
	creds    map[string]*Credential
	audit    []AuditEvent
	auditSeq int64
	credSeq  int64
}

// NewMountOptionInheritance builds an empty module with the given limits.
func NewMountOptionInheritance(cfg InheritanceConfig) *MountOptionInheritance {
	if cfg.MaxMounts <= 0 {
		cfg.MaxMounts = 1024
	}
	if cfg.MaxDepth <= 0 {
		cfg.MaxDepth = 64
	}
	return &MountOptionInheritance{
		cfg:    cfg,
		mounts: make(map[string]*mountRecord),
		creds:  make(map[string]*Credential),
		audit:  make([]AuditEvent, 0),
	}
}

// Config returns the limits the module was built with.
func (m *MountOptionInheritance) Config() InheritanceConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// CreateMount adds one mount below the given parent, or a root mount when
// parentID is blank. The child snapshots the parent's current effective
// options as its frozen inheritance base.
func (m *MountOptionInheritance) CreateMount(mountID, parentID string, declared MountFlags) (MountPoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := strings.TrimSpace(mountID)
	parent := strings.TrimSpace(parentID)
	if id == "" {
		return MountPoint{}, ErrInvalidMount
	}
	if !validFlagSet(declared) {
		return MountPoint{}, ErrInvalidMount
	}
	if _, exists := m.mounts[id]; exists {
		return MountPoint{}, ErrMountExists
	}

	inherited := MountFlags(0)
	depth := 0
	if parent != "" {
		parentRecord, ok := m.mounts[parent]
		if !ok {
			return MountPoint{}, ErrMountNotFound
		}
		inherited = parentRecord.Effective
		depth = parentRecord.Depth + 1
	}

	if len(m.mounts) >= m.cfg.MaxMounts {
		return MountPoint{}, ErrMountLimit
	}
	if depth > m.cfg.MaxDepth {
		return MountPoint{}, ErrDepthLimit
	}

	record := &mountRecord{
		MountPoint: MountPoint{
			MountID:    id,
			ParentID:   parent,
			Declared:   declared,
			Effective:  inherited | declared,
			Generation: 1,
			Depth:      depth,
		},
		inherited: inherited,
	}
	m.mounts[id] = record
	m.appendAuditLocked(EventMountCreated, id, declared, record.Generation, "", false, "")
	return record.MountPoint, nil
}

// Tighten merges flags into the mount's own declaration and recomputes its
// effective options. A no-op merge (all flags already declared) leaves the
// generation and audit trail untouched.
func (m *MountOptionInheritance) Tighten(mountID string, add MountFlags) (MountPoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := strings.TrimSpace(mountID)
	record, ok := m.mounts[id]
	if !ok {
		return MountPoint{}, ErrMountNotFound
	}
	if add == 0 {
		return MountPoint{}, ErrNoFlags
	}
	if !validFlagSet(add) {
		return MountPoint{}, ErrInvalidMount
	}
	if add&^record.Declared == 0 {
		return record.MountPoint, nil
	}

	record.Declared |= add
	record.Effective = record.inherited | record.Declared
	record.Generation++
	m.appendAuditLocked(EventMountTightened, id, add, record.Generation, "", false, "")
	return record.MountPoint, nil
}

// EffectiveOptions returns the effective flags of one mount.
func (m *MountOptionInheritance) EffectiveOptions(mountID string) (MountFlags, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.mounts[strings.TrimSpace(mountID)]
	if !ok {
		return 0, false
	}
	return record.Effective, true
}

// MountInfo returns a copy of one mount record.
func (m *MountOptionInheritance) MountInfo(mountID string) (MountPoint, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.mounts[strings.TrimSpace(mountID)]
	if !ok {
		return MountPoint{}, false
	}
	return record.MountPoint, true
}

// Children returns the direct children of one mount sorted by identifier.
func (m *MountOptionInheritance) Children(mountID string) []MountPoint {
	m.mu.Lock()
	defer m.mu.Unlock()

	parent := strings.TrimSpace(mountID)
	children := make([]MountPoint, 0)
	for _, record := range m.mounts {
		if record.ParentID == parent {
			children = append(children, record.MountPoint)
		}
	}
	sort.Slice(children, func(i, j int) bool {
		return children[i].MountID < children[j].MountID
	})
	return children
}

// IssueCredential issues one single-use relaxation credential bound to the
// mount's current generation. A relaxation flag already present in the live
// parent effective options is rejected as inherited.
func (m *MountOptionInheritance) IssueCredential(mountID string, relax MountFlags) (Credential, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := strings.TrimSpace(mountID)
	record, ok := m.mounts[id]
	if !ok {
		return Credential{}, ErrMountNotFound
	}
	if relax == 0 {
		return Credential{}, ErrNoFlags
	}
	if !validFlagSet(relax) {
		return Credential{}, ErrInvalidMount
	}
	if record.ParentID != "" {
		parent, ok := m.mounts[record.ParentID]
		if !ok || relax&parent.Effective != 0 {
			return Credential{}, ErrInheritedFlag
		}
	}

	m.credSeq++
	credential := &Credential{
		CredentialID: "cred-" + strconv.FormatInt(m.credSeq, 10),
		MountID:      id,
		Relax:        relax,
		Generation:   record.Generation,
	}
	m.creds[credential.CredentialID] = credential
	m.appendAuditLocked(EventCredentialIssued, id, relax, record.Generation, credential.CredentialID, false, "")
	return *credential, nil
}

// Remount submits one credential. The credential is consumed on submission
// regardless of whether the relaxation is accepted.
func (m *MountOptionInheritance) Remount(credentialID string) (RemountOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cid := strings.TrimSpace(credentialID)
	credential, ok := m.creds[cid]
	if !ok || credential.Used || credential.Revoked {
		return RemountOutcome{}, ErrCredentialInvalid
	}

	// One-time use: claim the credential before any decision so concurrent
	// submissions can never both succeed.
	credential.Used = true

	record, ok := m.mounts[credential.MountID]
	if !ok {
		return RemountOutcome{}, ErrCredentialInvalid
	}

	outcome := RemountOutcome{
		MountID:    record.MountID,
		Before:     record.Effective,
		Generation: record.Generation,
	}

	switch {
	case credential.Generation != record.Generation:
		outcome.ReasonCode = ReasonStaleGeneration
		outcome.After = outcome.Before
	case credential.Relax&record.Declared == 0:
		outcome.ReasonCode = ReasonNothingToRelax
		outcome.After = outcome.Before
	case credential.Relax&record.inherited != 0:
		outcome.ReasonCode = ReasonInheritedFlagLocked
		outcome.After = outcome.Before
	default:
		relaxed := credential.Relax & record.Declared
		record.Declared &^= credential.Relax
		record.Generation++
		record.Effective = record.inherited | record.Declared
		outcome.Accepted = true
		outcome.After = record.Effective
		outcome.Relax = relaxed
		outcome.Generation = record.Generation
	}

	m.appendAuditLocked(EventCredentialConsumed, record.MountID, credential.Relax,
		outcome.Generation, credential.CredentialID, outcome.Accepted, outcome.ReasonCode)
	return outcome, nil
}

// RevokeCredential retires one credential before it is submitted.
func (m *MountOptionInheritance) RevokeCredential(credentialID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cid := strings.TrimSpace(credentialID)
	credential, ok := m.creds[cid]
	if !ok {
		return ErrCredentialNotFound
	}
	credential.Revoked = true

	generation := int64(0)
	if record, ok := m.mounts[credential.MountID]; ok {
		generation = record.Generation
	}
	m.appendAuditLocked(EventCredentialRevoked, credential.MountID, credential.Relax,
		generation, credential.CredentialID, false, "")
	return nil
}

// AuditEvents returns a copy of the ordered audit trail.
func (m *MountOptionInheritance) AuditEvents() []AuditEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]AuditEvent(nil), m.audit...)
}

// appendAuditLocked appends one sequentially numbered event. The caller holds m.mu.
func (m *MountOptionInheritance) appendAuditLocked(kind, mountID string, flags MountFlags,
	generation int64, credentialID string, accepted bool, reasonCode string,
) {
	m.auditSeq++
	m.audit = append(m.audit, AuditEvent{
		Seq:          m.auditSeq,
		Kind:         kind,
		MountID:      mountID,
		Flags:        flags,
		Generation:   generation,
		CredentialID: credentialID,
		Accepted:     accepted,
		ReasonCode:   reasonCode,
	})
}

// snapshotMount is the persisted form of a mount plus its frozen inheritance base.
type snapshotMount struct {
	MountID    string     `json:"mount_id"`
	ParentID   string     `json:"parent_id"`
	Declared   MountFlags `json:"declared"`
	Effective  MountFlags `json:"effective"`
	Generation int64      `json:"generation"`
	Depth      int        `json:"depth"`
	Inherited  MountFlags `json:"inherited"`
}

// snapshotData is the whole serializable state of the module.
type snapshotData struct {
	Version     int             `json:"version"`
	MaxMounts   int             `json:"max_mounts"`
	MaxDepth    int             `json:"max_depth"`
	AuditSeq    int64           `json:"audit_seq"`
	CredSeq     int64           `json:"cred_seq"`
	Mounts      []snapshotMount `json:"mounts"`
	Credentials []Credential    `json:"credentials"`
	Audit       []AuditEvent    `json:"audit"`
}

// Snapshot exports mounts, credentials, audit events and generations.
func (m *MountOptionInheritance) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := snapshotData{
		Version:     snapshotVersion,
		MaxMounts:   m.cfg.MaxMounts,
		MaxDepth:    m.cfg.MaxDepth,
		AuditSeq:    m.auditSeq,
		CredSeq:     m.credSeq,
		Mounts:      make([]snapshotMount, 0, len(m.mounts)),
		Credentials: make([]Credential, 0, len(m.creds)),
		Audit:       append([]AuditEvent(nil), m.audit...),
	}
	for _, record := range m.mounts {
		snap.Mounts = append(snap.Mounts, snapshotMount{
			MountID:    record.MountID,
			ParentID:   record.ParentID,
			Declared:   record.Declared,
			Effective:  record.Effective,
			Generation: record.Generation,
			Depth:      record.Depth,
			Inherited:  record.inherited,
		})
	}
	for _, credential := range m.creds {
		snap.Credentials = append(snap.Credentials, *credential)
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot as a whole. Any malformed payload returns
// ErrBadSnapshot and leaves the current state untouched.
func (m *MountOptionInheritance) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	mounts := make(map[string]*mountRecord, len(snap.Mounts))
	for _, item := range snap.Mounts {
		if item.MountID == "" || strings.TrimSpace(item.MountID) != item.MountID {
			return ErrBadSnapshot
		}
		if !validFlagSet(item.Declared) || !validFlagSet(item.Inherited) || !validFlagSet(item.Effective) {
			return ErrBadSnapshot
		}
		if item.Generation < 1 || item.Depth < 0 {
			return ErrBadSnapshot
		}
		if _, duplicated := mounts[item.MountID]; duplicated {
			return ErrBadSnapshot
		}
		mounts[item.MountID] = &mountRecord{
			MountPoint: MountPoint{
				MountID:    item.MountID,
				ParentID:   item.ParentID,
				Declared:   item.Declared,
				Effective:  item.Inherited | item.Declared,
				Generation: item.Generation,
				Depth:      item.Depth,
			},
			inherited: item.Inherited,
		}
	}
	for _, item := range snap.Mounts {
		if item.ParentID == "" {
			if item.Depth != 0 {
				return ErrBadSnapshot
			}
			continue
		}
		parent, ok := mounts[item.ParentID]
		if !ok || parent.Depth+1 != item.Depth {
			return ErrBadSnapshot
		}
	}

	credentials := make(map[string]*Credential, len(snap.Credentials))
	for _, item := range snap.Credentials {
		if item.CredentialID == "" {
			return ErrBadSnapshot
		}
		if _, duplicated := credentials[item.CredentialID]; duplicated {
			return ErrBadSnapshot
		}
		if _, ok := mounts[item.MountID]; !ok {
			return ErrBadSnapshot
		}
		if item.Relax == 0 || !validFlagSet(item.Relax) || item.Generation < 1 {
			return ErrBadSnapshot
		}
		credential := item
		credentials[item.CredentialID] = &credential
	}

	audit := append([]AuditEvent(nil), snap.Audit...)
	for index, event := range audit {
		if event.Seq != int64(index+1) {
			return ErrBadSnapshot
		}
	}

	cfg := InheritanceConfig{MaxMounts: snap.MaxMounts, MaxDepth: snap.MaxDepth}
	if cfg.MaxMounts <= 0 {
		cfg.MaxMounts = 1024
	}
	if cfg.MaxDepth <= 0 {
		cfg.MaxDepth = 64
	}

	m.cfg = cfg
	m.mounts = mounts
	m.creds = credentials
	m.audit = audit
	m.auditSeq = snap.AuditSeq
	m.credSeq = snap.CredSeq
	return nil
}
