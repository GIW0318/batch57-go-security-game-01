// Package task models a GPU buffer lease registry: buffers are handed out
// under numbered leases, returns only record a release frame, and reuse waits
// until the completed fence has passed the release frame plus the in-flight
// frame count.
package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg GpuRegistryConfig
	mu  sync.Mutex
}

// NewGpuBufferLeaseRegistry builds an empty registry with the given limits.
func NewGpuBufferLeaseRegistry(cfg GpuRegistryConfig) *GpuBufferLeaseRegistry {
	return &GpuBufferLeaseRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *GpuBufferLeaseRegistry) Config() GpuRegistryConfig {
	return r.cfg
}

// SetInFlight sets how many frames may still be using a returned buffer.
func (r *GpuBufferLeaseRegistry) SetInFlight(n int64) error {
	return errNotImplemented
}

// Acquire issues one lease on a free block with matching size class and usage
// bits, or creates a new block when allowed.
func (r *GpuBufferLeaseRegistry) Acquire(leaseID string, sizeClass int, usageBits uint32, frame int64) (Lease, error) {
	return Lease{}, errNotImplemented
}

// Release records the release frame of one lease; repeated returns are
// idempotent and never add a second reclaim entry.
func (r *GpuBufferLeaseRegistry) Release(leaseID string, frame int64) (Lease, error) {
	return Lease{}, errNotImplemented
}

// AdvanceFence moves the completed frame fence forward.
func (r *GpuBufferLeaseRegistry) AdvanceFence(frame int64) (int64, error) {
	return 0, errNotImplemented
}

// Reclaim frees returned blocks whose fence condition is satisfied.
func (r *GpuBufferLeaseRegistry) Reclaim() (ReclaimResult, error) {
	return ReclaimResult{}, errNotImplemented
}

// Stats returns current counters.
func (r *GpuBufferLeaseRegistry) Stats() RegistryStats {
	return RegistryStats{}
}

// ExplainLease explains one lease state and its reclaim frame.
func (r *GpuBufferLeaseRegistry) ExplainLease(leaseID string) (LeaseExplanation, bool) {
	return LeaseExplanation{}, false
}

// BufferOf returns one buffer block.
func (r *GpuBufferLeaseRegistry) BufferOf(bufferID string) (BufferBlock, bool) {
	return BufferBlock{}, false
}

// LeaseOf returns one lease.
func (r *GpuBufferLeaseRegistry) LeaseOf(leaseID string) (Lease, bool) {
	return Lease{}, false
}

// PendingReclaim lists returned blocks ordered by release frame then id.
func (r *GpuBufferLeaseRegistry) PendingReclaim() []string {
	return nil
}

// Snapshot exports buffers, leases, fence and counters.
func (r *GpuBufferLeaseRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot and keeps fence-gated reuse intact.
func (r *GpuBufferLeaseRegistry) Restore(data []byte) error {
	return errNotImplemented
}
