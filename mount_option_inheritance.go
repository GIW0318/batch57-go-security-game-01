package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return false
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

// MountOptionInheritance owns mounts, credentials and the audit trail.
type MountOptionInheritance struct {
	cfg InheritanceConfig
	mu  sync.Mutex
}

// NewMountOptionInheritance builds an empty module with the given limits.
func NewMountOptionInheritance(cfg InheritanceConfig) *MountOptionInheritance {
	return &MountOptionInheritance{cfg: cfg}
}

// Config returns the limits the module was built with.
func (m *MountOptionInheritance) Config() InheritanceConfig {
	return InheritanceConfig{}
}

// CreateMount adds one mount below the given parent, or a root mount.
func (m *MountOptionInheritance) CreateMount(mountID, parentID string, declared MountFlags) (MountPoint, error) {
	return MountPoint{}, errNotImplemented
}

// Tighten adds flags to one mount and bumps its generation.
func (m *MountOptionInheritance) Tighten(mountID string, add MountFlags) (MountPoint, error) {
	return MountPoint{}, errNotImplemented
}

// EffectiveOptions returns the effective flags of one mount.
func (m *MountOptionInheritance) EffectiveOptions(mountID string) (MountFlags, bool) {
	return 0, false
}

// MountInfo returns a copy of one mount record.
func (m *MountOptionInheritance) MountInfo(mountID string) (MountPoint, bool) {
	return MountPoint{}, false
}

// Children returns the direct children of one mount sorted by identifier.
func (m *MountOptionInheritance) Children(mountID string) []MountPoint {
	return nil
}

// IssueCredential issues one single-use relaxation credential.
func (m *MountOptionInheritance) IssueCredential(mountID string, relax MountFlags) (Credential, error) {
	return Credential{}, errNotImplemented
}

// Remount submits one credential to relax flags on its mount.
func (m *MountOptionInheritance) Remount(credentialID string) (RemountOutcome, error) {
	return RemountOutcome{}, errNotImplemented
}

// RevokeCredential retires one credential before use.
func (m *MountOptionInheritance) RevokeCredential(credentialID string) error {
	return errNotImplemented
}

// AuditEvents returns the ordered audit trail.
func (m *MountOptionInheritance) AuditEvents() []AuditEvent {
	return nil
}

// Snapshot exports mounts, credentials, audit events and generations.
func (m *MountOptionInheritance) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot as a whole.
func (m *MountOptionInheritance) Restore(data []byte) error {
	return errNotImplemented
}
