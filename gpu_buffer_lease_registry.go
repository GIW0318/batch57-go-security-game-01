// Package task models a GPU buffer lease registry: buffers are handed out
// under numbered leases, returns only record a release frame, and reuse waits
// until the completed fence has passed the release frame plus the in-flight
// frame count.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors returned by GpuBufferLeaseRegistry.
var (
	ErrInvalidLease    = errors.New("invalid lease")
	ErrLeaseExists     = errors.New("lease already issued")
	ErrLeaseNotFound   = errors.New("lease not found")
	ErrLeaseLimit      = errors.New("active lease limit reached")
	ErrInvalidSize     = errors.New("invalid size class")
	ErrInvalidUsage    = errors.New("invalid usage bits")
	ErrInvalidFrame    = errors.New("invalid frame")
	ErrFrameOrder      = errors.New("frame order conflict")
	ErrFenceRegression = errors.New("fence cannot move backwards")
	ErrInvalidInFlight = errors.New("invalid in-flight frame count")
	ErrBufferLimit     = errors.New("buffer limit reached")
	ErrBadSnapshot     = errors.New("malformed buffer registry snapshot")
)

// Buffer states.
const (
	BufferFree     = "free"
	BufferLeased   = "leased"
	BufferReleased = "released"
)

// Lease states.
const (
	LeaseActive   = "active"
	LeaseReturned = "returned"
)

// GpuRegistryConfig carries the hard limits of the module.
type GpuRegistryConfig struct {
	MaxBuffers        int
	MaxActiveLeases   int
	MaxReclaimPerCall int
	MaxInFlightFrames int64
}

// BufferBlock is one reusable buffer block.
type BufferBlock struct {
	ID           string
	SizeClass    int
	UsageBits    uint32
	State        string
	Generation   uint64
	ReleaseFrame int64
}

// Lease is one issued buffer lease.
type Lease struct {
	ID            string
	BufferID      string
	Generation    uint64
	SizeClass     int
	UsageBits     uint32
	State         string
	AcquiredFrame int64
	ReleasedFrame int64
}

// ReclaimResult reports one reclaim pass.
type ReclaimResult struct {
	Fence     int64
	Reclaimed []string
	LimitHit  bool
}

// RegistryStats reports current registry counters.
type RegistryStats struct {
	Buffers         int
	Free            int
	Leased          int
	AwaitingReclaim int
	ActiveLeases    int
	Fence           int64
	InFlight        int64
}

// LeaseExplanation explains one lease and its reclaimability.
type LeaseExplanation struct {
	LeaseID       string
	BufferID      string
	Generation    uint64
	State         string
	ReleaseFrame  int64
	ReclaimableAt int64
	Reason        string
}

// GpuBufferLeaseRegistry owns buffers, leases and the completed frame fence.
type GpuBufferLeaseRegistry struct {
	cfg           GpuRegistryConfig
	mu            sync.Mutex
	buffers       []BufferBlock
	leases        map[string]Lease
	fence         int64
	inFlight      int64
	nextBufferSeq int
}

// NewGpuBufferLeaseRegistry builds an empty registry with the given limits.
func NewGpuBufferLeaseRegistry(cfg GpuRegistryConfig) *GpuBufferLeaseRegistry {
	return &GpuBufferLeaseRegistry{cfg: cfg, leases: make(map[string]Lease)}
}

// Config returns the limits the registry was built with.
func (r *GpuBufferLeaseRegistry) Config() GpuRegistryConfig {
	return r.cfg
}

// SetInFlight sets how many frames may still be using a returned buffer.
func (r *GpuBufferLeaseRegistry) SetInFlight(n int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n < 0 || n > r.cfg.MaxInFlightFrames {
		return ErrInvalidInFlight
	}
	r.inFlight = n
	return nil
}

// Acquire issues one lease on a free block with matching size class and usage
// bits, or creates a new block when allowed.
func (r *GpuBufferLeaseRegistry) Acquire(leaseID string, sizeClass int, usageBits uint32, frame int64) (Lease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if leaseID == "" {
		return Lease{}, ErrInvalidLease
	}
	if sizeClass <= 0 {
		return Lease{}, ErrInvalidSize
	}
	if usageBits == 0 {
		return Lease{}, ErrInvalidUsage
	}
	if frame < 0 {
		return Lease{}, ErrInvalidFrame
	}
	if _, ok := r.leases[leaseID]; ok {
		return Lease{}, ErrLeaseExists
	}
	if frame < r.fence {
		return Lease{}, ErrFrameOrder
	}
	if r.activeLeasesLocked() >= r.cfg.MaxActiveLeases {
		return Lease{}, ErrLeaseLimit
	}
	idx := -1
	for i := range r.buffers {
		b := &r.buffers[i]
		if b.State == BufferFree && b.SizeClass == sizeClass && b.UsageBits == usageBits {
			idx = i
			break
		}
	}
	if idx < 0 {
		if len(r.buffers) >= r.cfg.MaxBuffers {
			return Lease{}, ErrBufferLimit
		}
		r.nextBufferSeq++
		r.buffers = append(r.buffers, BufferBlock{
			ID:        fmt.Sprintf("buffer-%d", r.nextBufferSeq),
			SizeClass: sizeClass,
			UsageBits: usageBits,
			State:     BufferFree,
		})
		idx = len(r.buffers) - 1
	}
	block := &r.buffers[idx]
	block.Generation++
	block.State = BufferLeased
	lease := Lease{
		ID:            leaseID,
		BufferID:      block.ID,
		Generation:    block.Generation,
		SizeClass:     sizeClass,
		UsageBits:     usageBits,
		State:         LeaseActive,
		AcquiredFrame: frame,
		ReleasedFrame: -1,
	}
	r.leases[leaseID] = lease
	return lease, nil
}

// Release records the release frame of one lease; repeated returns are
// idempotent and never add a second reclaim entry.
func (r *GpuBufferLeaseRegistry) Release(leaseID string, frame int64) (Lease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease, ok := r.leases[leaseID]
	if !ok {
		return Lease{}, ErrLeaseNotFound
	}
	if lease.State == LeaseReturned {
		return lease, nil
	}
	if frame < lease.AcquiredFrame {
		return Lease{}, ErrFrameOrder
	}
	lease.State = LeaseReturned
	lease.ReleasedFrame = frame
	r.leases[leaseID] = lease
	for i := range r.buffers {
		b := &r.buffers[i]
		if b.ID == lease.BufferID && b.State == BufferLeased && b.Generation == lease.Generation {
			b.State = BufferReleased
			b.ReleaseFrame = frame
			break
		}
	}
	return lease, nil
}

// AdvanceFence moves the completed frame fence forward.
func (r *GpuBufferLeaseRegistry) AdvanceFence(frame int64) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if frame < 0 {
		return 0, ErrInvalidFrame
	}
	if frame < r.fence {
		return 0, ErrFenceRegression
	}
	r.fence = frame
	return r.fence, nil
}

// Reclaim frees returned blocks whose fence condition is satisfied.
func (r *GpuBufferLeaseRegistry) Reclaim() (ReclaimResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var candidates []int
	for i := range r.buffers {
		b := &r.buffers[i]
		if b.State == BufferReleased && r.fence >= b.ReleaseFrame+r.inFlight {
			candidates = append(candidates, i)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return r.buffers[candidates[i]].ReleaseFrame < r.buffers[candidates[j]].ReleaseFrame
	})
	limit := r.cfg.MaxReclaimPerCall
	if limit < 0 {
		limit = 0
	}
	result := ReclaimResult{Fence: r.fence}
	take := len(candidates)
	if take > limit {
		take = limit
		result.LimitHit = true
	}
	for _, i := range candidates[:take] {
		b := &r.buffers[i]
		b.State = BufferFree
		b.ReleaseFrame = 0
		result.Reclaimed = append(result.Reclaimed, b.ID)
	}
	return result, nil
}

// Stats returns current counters.
func (r *GpuBufferLeaseRegistry) Stats() RegistryStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := RegistryStats{
		Buffers:      len(r.buffers),
		Fence:        r.fence,
		InFlight:     r.inFlight,
		ActiveLeases: r.activeLeasesLocked(),
	}
	for i := range r.buffers {
		switch r.buffers[i].State {
		case BufferFree:
			stats.Free++
		case BufferLeased:
			stats.Leased++
		case BufferReleased:
			stats.AwaitingReclaim++
		}
	}
	return stats
}

// ExplainLease explains one lease state and its reclaim frame.
func (r *GpuBufferLeaseRegistry) ExplainLease(leaseID string) (LeaseExplanation, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease, ok := r.leases[leaseID]
	if !ok {
		return LeaseExplanation{}, false
	}
	explanation := LeaseExplanation{
		LeaseID:      lease.ID,
		BufferID:     lease.BufferID,
		Generation:   lease.Generation,
		State:        lease.State,
		ReleaseFrame: lease.ReleasedFrame,
	}
	if lease.State == LeaseActive {
		explanation.Reason = "leased"
		explanation.ReclaimableAt = -1
		return explanation, true
	}
	explanation.ReclaimableAt = lease.ReleasedFrame + r.inFlight
	if r.fence >= explanation.ReclaimableAt {
		explanation.Reason = "ready"
	} else {
		explanation.Reason = "waiting_fence"
	}
	return explanation, true
}

// BufferOf returns one buffer block.
func (r *GpuBufferLeaseRegistry) BufferOf(bufferID string) (BufferBlock, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.buffers {
		if r.buffers[i].ID == bufferID {
			return r.buffers[i], true
		}
	}
	return BufferBlock{}, false
}

// LeaseOf returns one lease.
func (r *GpuBufferLeaseRegistry) LeaseOf(leaseID string) (Lease, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease, ok := r.leases[leaseID]
	return lease, ok
}

// PendingReclaim lists returned blocks ordered by release frame then id.
func (r *GpuBufferLeaseRegistry) PendingReclaim() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var pending []int
	for i := range r.buffers {
		if r.buffers[i].State == BufferReleased {
			pending = append(pending, i)
		}
	}
	sort.SliceStable(pending, func(i, j int) bool {
		return r.buffers[pending[i]].ReleaseFrame < r.buffers[pending[j]].ReleaseFrame
	})
	ids := make([]string, 0, len(pending))
	for _, i := range pending {
		ids = append(ids, r.buffers[i].ID)
	}
	return ids
}

// registrySnapshot is the serialized form of the registry state.
type registrySnapshot struct {
	Buffers       []BufferBlock `json:"buffers"`
	Leases        []Lease       `json:"leases"`
	Fence         int64         `json:"fence"`
	InFlight      int64         `json:"in_flight"`
	NextBufferSeq int           `json:"next_buffer_seq"`
}

// Snapshot exports buffers, leases, fence and counters.
func (r *GpuBufferLeaseRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	snap := registrySnapshot{
		Buffers:       append([]BufferBlock(nil), r.buffers...),
		Fence:         r.fence,
		InFlight:      r.inFlight,
		NextBufferSeq: r.nextBufferSeq,
	}
	for _, lease := range r.leases {
		snap.Leases = append(snap.Leases, lease)
	}
	sort.Slice(snap.Leases, func(i, j int) bool { return snap.Leases[i].ID < snap.Leases[j].ID })
	return json.Marshal(snap)
}

// Restore loads a snapshot and keeps fence-gated reuse intact.
func (r *GpuBufferLeaseRegistry) Restore(data []byte) error {
	var snap registrySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Fence < 0 || snap.InFlight < 0 || snap.NextBufferSeq < 0 {
		return ErrBadSnapshot
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if snap.InFlight > r.cfg.MaxInFlightFrames {
		return ErrBadSnapshot
	}
	if r.cfg.MaxBuffers > 0 && len(snap.Buffers) > r.cfg.MaxBuffers {
		return ErrBadSnapshot
	}
	if snap.NextBufferSeq < len(snap.Buffers) {
		return ErrBadSnapshot
	}
	bufferIDs := make(map[string]bool, len(snap.Buffers))
	for _, b := range snap.Buffers {
		if b.ID == "" || bufferIDs[b.ID] {
			return ErrBadSnapshot
		}
		bufferIDs[b.ID] = true
		if b.SizeClass <= 0 || b.UsageBits == 0 || b.Generation == 0 || b.ReleaseFrame < 0 {
			return ErrBadSnapshot
		}
		switch b.State {
		case BufferFree, BufferLeased, BufferReleased:
		default:
			return ErrBadSnapshot
		}
	}
	leaseIDs := make(map[string]bool, len(snap.Leases))
	active := 0
	for _, lease := range snap.Leases {
		if lease.ID == "" || leaseIDs[lease.ID] {
			return ErrBadSnapshot
		}
		leaseIDs[lease.ID] = true
		if !bufferIDs[lease.BufferID] || lease.Generation == 0 || lease.AcquiredFrame < 0 {
			return ErrBadSnapshot
		}
		switch lease.State {
		case LeaseActive:
			active++
			if lease.ReleasedFrame != -1 {
				return ErrBadSnapshot
			}
		case LeaseReturned:
			if lease.ReleasedFrame < lease.AcquiredFrame {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
	}
	if r.cfg.MaxActiveLeases > 0 && active > r.cfg.MaxActiveLeases {
		return ErrBadSnapshot
	}
	r.buffers = append([]BufferBlock(nil), snap.Buffers...)
	r.leases = make(map[string]Lease, len(snap.Leases))
	for _, lease := range snap.Leases {
		r.leases[lease.ID] = lease
	}
	r.fence = snap.Fence
	r.inFlight = snap.InFlight
	r.nextBufferSeq = snap.NextBufferSeq
	return nil
}

// activeLeasesLocked counts leases still checked out; caller holds the lock.
func (r *GpuBufferLeaseRegistry) activeLeasesLocked() int {
	count := 0
	for _, lease := range r.leases {
		if lease.State == LeaseActive {
			count++
		}
	}
	return count
}
