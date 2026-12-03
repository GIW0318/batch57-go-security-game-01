package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned by the material variant key registry.
var (
	ErrInvalidGroups   = errors.New("invalid variant groups")
	ErrGroupLimit      = errors.New("variant group limit reached")
	ErrFeatureLimit    = errors.New("variant feature limit reached")
	ErrInvalidLimits   = errors.New("invalid variant limits")
	ErrUnknownFeature  = errors.New("unknown variant feature")
	ErrKeyTooLong      = errors.New("variant key too long")
	ErrBudgetExhausted = errors.New("variant request budget exhausted")
	ErrUnknownVariant  = errors.New("unknown variant key")
	ErrParentCycle     = errors.New("variant parent cycle")
	ErrParentDepth     = errors.New("variant parent depth exceeded")
	ErrBadSnapshot     = errors.New("malformed variant snapshot")
)

// Variant states.
const (
	VariantPending  = "pending"
	VariantReady    = "ready"
	VariantFallback = "fallback"
)

// VariantGroup is one mutually exclusive feature group.
type VariantGroup struct {
	Name     string
	Features []string
	Default  string
}

// KeyLimits carries the hard limits of the module.
type KeyLimits struct {
	MaxGroups           int
	MaxFeaturesPerGroup int
	MaxKeyLen           int
	MaxParents          int
	MaxRequestsPerFrame int
}

// NormalizedKey is the canonical variant key of one feature set.
type NormalizedKey struct {
	Key     string
	Ignored []string
}

// VariantRequest is one build request booked for the current frame.
type VariantRequest struct {
	Key    string
	Frame  int
	Merged bool
}

// VariantState is one variant table entry.
type VariantState struct {
	Key            string
	State          string
	Parent         string
	RequestedFrame int
	ReadyFrame     int
}

// FrameReport summarises one settled frame.
type FrameReport struct {
	Frame     int
	Requested int
	Merged    int
	Dropped   int
	Satisfied int
}

// VariantStats accumulates module wide counters.
type VariantStats struct {
	Normalized int
	Requested  int
	Merged     int
	Dropped    int
	Ready      int
	Fallbacks  int
}

// MaterialVariantKeyRegistry normalizes shader feature keys, books bounded
// per frame build requests and resolves ready variants with parent fallback.
type MaterialVariantKeyRegistry struct {
	mu sync.Mutex
}

// NewMaterialVariantKeyRegistry builds a registry from mutually exclusive
// feature groups and the given limits.
func NewMaterialVariantKeyRegistry(groups []VariantGroup, limits KeyLimits) (*MaterialVariantKeyRegistry, error) {
	return nil, errNotImplemented
}

// Groups returns the registered feature groups.
func (r *MaterialVariantKeyRegistry) Groups() []VariantGroup {
	return nil
}

// Normalize fills group defaults and folds mutually exclusive features into
// one canonical key.
func (r *MaterialVariantKeyRegistry) Normalize(features []string) (NormalizedKey, error) {
	return NormalizedKey{}, errNotImplemented
}

// Request books one build request for the canonical key in the current frame.
func (r *MaterialVariantKeyRegistry) Request(normalized string) (VariantRequest, error) {
	return VariantRequest{}, errNotImplemented
}

// Resolve returns the usable variant of one key, falling back to its parent
// key and booking a missing build request when needed.
func (r *MaterialVariantKeyRegistry) Resolve(normalized string) (VariantState, bool) {
	return VariantState{}, false
}

// MarkReady moves one requested key into the ready state.
func (r *MaterialVariantKeyRegistry) MarkReady(normalized string) (VariantState, error) {
	return VariantState{}, errNotImplemented
}

// SetParent links a fallback parent for one canonical key.
func (r *MaterialVariantKeyRegistry) SetParent(child, parent string) error {
	return errNotImplemented
}

// AdvanceFrame settles the current frame and opens the next one.
func (r *MaterialVariantKeyRegistry) AdvanceFrame() FrameReport {
	return FrameReport{}
}

// SetBudget replaces the per frame request budget.
func (r *MaterialVariantKeyRegistry) SetBudget(maxRequests int) error {
	return errNotImplemented
}

// Stats returns a copy of the registry counters.
func (r *MaterialVariantKeyRegistry) Stats() VariantStats {
	return VariantStats{}
}

// Snapshot exports groups, entries, parents, counters and the frame number.
func (r *MaterialVariantKeyRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registry state atomically from a snapshot.
func (r *MaterialVariantKeyRegistry) Restore(data []byte) error {
	return errNotImplemented
}
