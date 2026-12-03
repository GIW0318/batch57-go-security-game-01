package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidInstance   = errors.New("invalid instance id")
	ErrInstanceExists    = errors.New("instance already open")
	ErrInstanceLimit     = errors.New("instance limit reached")
	ErrInstanceNotFound  = errors.New("instance not found")
	ErrInstanceReclaimed = errors.New("instance already reclaimed")
	ErrInvalidMember     = errors.New("invalid member id")
	ErrMemberExists      = errors.New("member already inside")
	ErrMemberLimit       = errors.New("member limit reached")
	ErrMemberNotFound    = errors.New("member not inside")
	ErrLeaseExpiring     = errors.New("lease is expiring")
	ErrLeaseReclaimed    = errors.New("lease is reclaimed")
	ErrLeaseState        = errors.New("lease state conflict")
	ErrExtendUsed        = errors.New("extension already used")
	ErrBadSnapshot       = errors.New("malformed lease snapshot")
)

// Lease states.
const (
	LeaseActive    = "active"
	LeaseExpiring  = "expiring"
	LeaseReclaimed = "reclaimed"
)

// LeaseConfig carries the hard limits of the module.
type LeaseConfig struct {
	MaxInstances          int
	MaxMembersPerInstance int
	IdleBudgetTicks       int
	ExtendWindowTicks     int
}

// LeaseRecord is one instance lease and its countdown bookkeeping.
type LeaseRecord struct {
	InstanceID     string   `json:"instance_id"`
	State          string   `json:"state"`
	RemainingTicks int      `json:"remaining_ticks"`
	Members        []string `json:"members"`
	Extended       bool     `json:"extended"`
	OpenedTick     uint64   `json:"opened_tick"`
	ExpiringTick   uint64   `json:"expiring_tick"`
	ReclaimedTick  uint64   `json:"reclaimed_tick"`
}

// InstanceLeaseWarden owns instance leases, their members and the logical tick.
type InstanceLeaseWarden struct {
	mu        sync.Mutex
	cfg       LeaseConfig
	tick      uint64
	instances map[string]LeaseRecord
}

// NewInstanceLeaseWarden builds an empty module with the given limits.
func NewInstanceLeaseWarden(cfg LeaseConfig) *InstanceLeaseWarden {
	return &InstanceLeaseWarden{cfg: cfg, instances: make(map[string]LeaseRecord)}
}

// Config returns the limits the module was built with.
func (w *InstanceLeaseWarden) Config() LeaseConfig {
	return w.cfg
}

// OpenInstance opens one lease in the active state.
func (w *InstanceLeaseWarden) OpenInstance(instanceID string) (LeaseRecord, error) {
	return LeaseRecord{}, errNotImplemented
}

// EnterMember adds one member to an active lease.
func (w *InstanceLeaseWarden) EnterMember(instanceID, memberID string) (LeaseRecord, error) {
	return LeaseRecord{}, errNotImplemented
}

// LeaveMember removes one member from a live lease.
func (w *InstanceLeaseWarden) LeaveMember(instanceID, memberID string) (LeaseRecord, error) {
	return LeaseRecord{}, errNotImplemented
}

// TouchActivity renews one active lease on behalf of an inside member.
func (w *InstanceLeaseWarden) TouchActivity(instanceID, memberID string) (LeaseRecord, error) {
	return LeaseRecord{}, errNotImplemented
}

// AdvanceTick advances the logical tick and moves every live lease one step.
func (w *InstanceLeaseWarden) AdvanceTick() uint64 {
	return 0
}

// ExtendOnce gives one expiring lease a single full renewal.
func (w *InstanceLeaseWarden) ExtendOnce(instanceID string) (LeaseRecord, error) {
	return LeaseRecord{}, errNotImplemented
}

// Reclaim retires one lease; repeated calls are idempotent.
func (w *InstanceLeaseWarden) Reclaim(instanceID string) (LeaseRecord, error) {
	return LeaseRecord{}, errNotImplemented
}

// StateOf returns one lease record.
func (w *InstanceLeaseWarden) StateOf(instanceID string) (LeaseRecord, bool) {
	return LeaseRecord{}, false
}

// ListExpiring lists expiring leases ordered by instance id.
func (w *InstanceLeaseWarden) ListExpiring() []LeaseRecord {
	return nil
}

// Tick returns the current logical tick.
func (w *InstanceLeaseWarden) Tick() uint64 {
	return 0
}

// Snapshot exports the logical tick and every lease record.
func (w *InstanceLeaseWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (w *InstanceLeaseWarden) Restore(data []byte) error {
	return errNotImplemented
}
