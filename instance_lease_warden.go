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

const leaseSnapshotVersion = 1

type leaseSnapshot struct {
	Version   int                    `json:"version"`
	Tick      uint64                 `json:"tick"`
	Instances map[string]LeaseRecord `json:"instances"`
}

// NewInstanceLeaseWarden builds an empty module with the given limits.
func NewInstanceLeaseWarden(cfg LeaseConfig) *InstanceLeaseWarden {
	return &InstanceLeaseWarden{cfg: cfg, instances: make(map[string]LeaseRecord)}
}

// Config returns the limits the module was built with.
func (w *InstanceLeaseWarden) Config() LeaseConfig {
	return w.cfg
}

func normalizeIdentifier(value string) string {
	return strings.TrimSpace(value)
}

func cloneLeaseRecord(record LeaseRecord) LeaseRecord {
	if record.Members != nil {
		record.Members = append([]string(nil), record.Members...)
	}
	return record
}

func sortedMembers(members []string) []string {
	result := append([]string(nil), members...)
	sort.Strings(result)
	return result
}

func containsMember(members []string, memberID string) bool {
	for _, member := range members {
		if member == memberID {
			return true
		}
	}
	return false
}

// OpenInstance opens one lease in the active state.
func (w *InstanceLeaseWarden) OpenInstance(instanceID string) (LeaseRecord, error) {
	instanceID = normalizeIdentifier(instanceID)
	if instanceID == "" {
		return LeaseRecord{}, ErrInvalidInstance
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if existing, ok := w.instances[instanceID]; ok {
		if existing.State == LeaseReclaimed {
			return LeaseRecord{}, ErrInstanceReclaimed
		}
		return LeaseRecord{}, ErrInstanceExists
	}

	if len(w.instances) >= w.cfg.MaxInstances {
		return LeaseRecord{}, ErrInstanceLimit
	}

	record := LeaseRecord{
		InstanceID:     instanceID,
		State:          LeaseActive,
		RemainingTicks: w.cfg.IdleBudgetTicks,
		Members:        []string{},
		Extended:       false,
		OpenedTick:     w.tick,
	}
	w.instances[instanceID] = record
	return cloneLeaseRecord(record), nil
}

// EnterMember adds one member to an active lease.
func (w *InstanceLeaseWarden) EnterMember(instanceID, memberID string) (LeaseRecord, error) {
	instanceID = normalizeIdentifier(instanceID)
	memberID = normalizeIdentifier(memberID)
	if memberID == "" {
		return LeaseRecord{}, ErrInvalidMember
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.instances[instanceID]
	if !ok {
		return LeaseRecord{}, ErrInstanceNotFound
	}

	switch record.State {
	case LeaseActive:
	case LeaseExpiring:
		return LeaseRecord{}, ErrLeaseExpiring
	case LeaseReclaimed:
		return LeaseRecord{}, ErrLeaseReclaimed
	default:
		return LeaseRecord{}, ErrLeaseState
	}

	if containsMember(record.Members, memberID) {
		return LeaseRecord{}, ErrMemberExists
	}
	if len(record.Members) >= w.cfg.MaxMembersPerInstance {
		return LeaseRecord{}, ErrMemberLimit
	}

	record.Members = sortedMembers(append(record.Members, memberID))
	w.instances[instanceID] = record
	return cloneLeaseRecord(record), nil
}

// LeaveMember removes one member from a live lease.
func (w *InstanceLeaseWarden) LeaveMember(instanceID, memberID string) (LeaseRecord, error) {
	instanceID = normalizeIdentifier(instanceID)
	memberID = normalizeIdentifier(memberID)
	if memberID == "" {
		return LeaseRecord{}, ErrInvalidMember
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.instances[instanceID]
	if !ok {
		return LeaseRecord{}, ErrInstanceNotFound
	}

	index := -1
	for i, member := range record.Members {
		if member == memberID {
			index = i
			break
		}
	}
	if index < 0 {
		return LeaseRecord{}, ErrMemberNotFound
	}

	record.Members = append(record.Members[:index], record.Members[index+1:]...)
	w.instances[instanceID] = record
	return cloneLeaseRecord(record), nil
}

// TouchActivity renews one active lease on behalf of an inside member.
func (w *InstanceLeaseWarden) TouchActivity(instanceID, memberID string) (LeaseRecord, error) {
	instanceID = normalizeIdentifier(instanceID)
	memberID = normalizeIdentifier(memberID)

	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.instances[instanceID]
	if !ok {
		return LeaseRecord{}, ErrInstanceNotFound
	}

	if !containsMember(record.Members, memberID) {
		return LeaseRecord{}, ErrMemberNotFound
	}

	switch record.State {
	case LeaseActive:
	case LeaseExpiring:
		return LeaseRecord{}, ErrLeaseExpiring
	case LeaseReclaimed:
		return LeaseRecord{}, ErrLeaseReclaimed
	default:
		return LeaseRecord{}, ErrLeaseState
	}

	record.State = LeaseActive
	record.RemainingTicks = w.cfg.IdleBudgetTicks
	w.instances[instanceID] = record
	return cloneLeaseRecord(record), nil
}

// AdvanceTick advances the logical tick and moves every live lease one step.
func (w *InstanceLeaseWarden) AdvanceTick() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.tick++
	currentTick := w.tick

	for instanceID, record := range w.instances {
		switch record.State {
		case LeaseActive:
			if record.RemainingTicks > 0 {
				record.RemainingTicks--
			}
			if record.RemainingTicks == 0 {
				record.State = LeaseExpiring
				record.RemainingTicks = w.cfg.ExtendWindowTicks
				record.ExpiringTick = currentTick
			}
		case LeaseExpiring:
			if record.RemainingTicks > 0 {
				record.RemainingTicks--
			}
			if record.RemainingTicks == 0 {
				record.State = LeaseReclaimed
				record.RemainingTicks = 0
				record.ReclaimedTick = currentTick
			}
		case LeaseReclaimed:
			// Tombstones and already-reclaimed leases never move again.
		}
		w.instances[instanceID] = record
	}

	return currentTick
}

// ExtendOnce gives one expiring lease a single full renewal.
func (w *InstanceLeaseWarden) ExtendOnce(instanceID string) (LeaseRecord, error) {
	instanceID = normalizeIdentifier(instanceID)

	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.instances[instanceID]
	if !ok {
		return LeaseRecord{}, ErrInstanceNotFound
	}

	switch record.State {
	case LeaseExpiring:
		if record.Extended {
			return LeaseRecord{}, ErrExtendUsed
		}
	case LeaseActive:
		return LeaseRecord{}, ErrLeaseState
	case LeaseReclaimed:
		return LeaseRecord{}, ErrLeaseReclaimed
	default:
		return LeaseRecord{}, ErrLeaseState
	}

	record.State = LeaseActive
	record.RemainingTicks = w.cfg.IdleBudgetTicks
	record.Extended = true
	w.instances[instanceID] = record
	return cloneLeaseRecord(record), nil
}

// Reclaim retires one lease; repeated calls are idempotent.
func (w *InstanceLeaseWarden) Reclaim(instanceID string) (LeaseRecord, error) {
	instanceID = normalizeIdentifier(instanceID)

	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.instances[instanceID]
	if !ok {
		return LeaseRecord{}, ErrInstanceNotFound
	}

	if record.State == LeaseReclaimed {
		return cloneLeaseRecord(record), nil
	}

	record.State = LeaseReclaimed
	record.RemainingTicks = 0
	record.ReclaimedTick = w.tick
	w.instances[instanceID] = record
	return cloneLeaseRecord(record), nil
}

// StateOf returns one lease record.
func (w *InstanceLeaseWarden) StateOf(instanceID string) (LeaseRecord, bool) {
	instanceID = normalizeIdentifier(instanceID)

	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.instances[instanceID]
	if !ok {
		return LeaseRecord{}, false
	}
	return cloneLeaseRecord(record), true
}

// ListExpiring lists expiring leases ordered by instance id.
func (w *InstanceLeaseWarden) ListExpiring() []LeaseRecord {
	w.mu.Lock()
	defer w.mu.Unlock()

	result := make([]LeaseRecord, 0)
	for _, record := range w.instances {
		if record.State == LeaseExpiring {
			result = append(result, cloneLeaseRecord(record))
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].InstanceID < result[j].InstanceID
	})
	return result
}

// Tick returns the current logical tick.
func (w *InstanceLeaseWarden) Tick() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.tick
}

// Snapshot exports the logical tick and every lease record.
func (w *InstanceLeaseWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	snapshot := leaseSnapshot{
		Version:   leaseSnapshotVersion,
		Tick:      w.tick,
		Instances: make(map[string]LeaseRecord, len(w.instances)),
	}
	for instanceID, record := range w.instances {
		snapshot.Instances[instanceID] = cloneLeaseRecord(record)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode lease snapshot: %w", err)
	}
	return data, nil
}

func validLeaseState(state string) bool {
	switch state {
	case LeaseActive, LeaseExpiring, LeaseReclaimed:
		return true
	default:
		return false
	}
}

func validateLeaseSnapshot(snapshot *leaseSnapshot) error {
	if snapshot.Version != leaseSnapshotVersion || snapshot.Instances == nil {
		return ErrBadSnapshot
	}

	for instanceID, record := range snapshot.Instances {
		if strings.TrimSpace(instanceID) == "" || instanceID != strings.TrimSpace(instanceID) {
			return ErrBadSnapshot
		}
		if record.InstanceID != instanceID || !validLeaseState(record.State) {
			return ErrBadSnapshot
		}
		if record.RemainingTicks < 0 || record.OpenedTick > snapshot.Tick {
			return ErrBadSnapshot
		}
		if record.ExpiringTick > snapshot.Tick || record.ReclaimedTick > snapshot.Tick {
			return ErrBadSnapshot
		}
		seenMembers := make(map[string]struct{}, len(record.Members))
		for _, memberID := range record.Members {
			if strings.TrimSpace(memberID) == "" {
				return ErrBadSnapshot
			}
			if _, exists := seenMembers[memberID]; exists {
				return ErrBadSnapshot
			}
			seenMembers[memberID] = struct{}{}
		}
	}
	return nil
}

// Restore loads a snapshot atomically.
func (w *InstanceLeaseWarden) Restore(data []byte) error {
	var snapshot leaseSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateLeaseSnapshot(&snapshot); err != nil {
		return err
	}

	restoredInstances := make(map[string]LeaseRecord, len(snapshot.Instances))
	for instanceID, record := range snapshot.Instances {
		record.Members = sortedMembers(record.Members)
		restoredInstances[instanceID] = record
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick = snapshot.Tick
	w.instances = restoredInstances
	return nil
}
