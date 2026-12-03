package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidTarget   = errors.New("invalid target")
	ErrTargetExists    = errors.New("target already exists")
	ErrTargetLimit     = errors.New("target limit reached")
	ErrTargetNotFound  = errors.New("target not found")
	ErrInvalidSample   = errors.New("invalid position sample")
	ErrInvalidAttack   = errors.New("invalid attack")
	ErrPendingLimit    = errors.New("pending attack limit reached")
	ErrAttackNotFound  = errors.New("attack not found")
	ErrAlreadyResolved = errors.New("attack already resolved")
	ErrNotResolved     = errors.New("attack not resolved")
	ErrAttackRejected  = errors.New("attack rejected")
	ErrAlreadyApplied  = errors.New("damage already applied")
	ErrBadSnapshot     = errors.New("malformed hit registration snapshot")
)

// Hit states.
const (
	HitPending     = "pending"
	HitResolved    = "resolved"
	HitRejected    = "rejected"
	HitOutOfWindow = "out_of_window"
	HitDeduped     = "deduped"
)

// HitConfig carries the hard limits of the arbiter.
type HitConfig struct {
	HistoryWindow int
	MaxPending    int
	MaxTargets    int
}

// PositionSample is one sampled target position at a fixed tick.
type PositionSample struct {
	TargetID string `json:"target_id"`
	Frame    int64  `json:"frame"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
}

// Attack is one submitted attack with its attack frame and reach.
type Attack struct {
	Seq        int64  `json:"seq"`
	AttackerID string `json:"attacker_id"`
	TargetID   string `json:"target_id"`
	Frame      int64  `json:"frame"`
	Damage     int    `json:"damage"`
	OriginX    int    `json:"origin_x"`
	OriginY    int    `json:"origin_y"`
	Range      int    `json:"range"`
}

// HitRecord is the verdict and damage split of one attack.
type HitRecord struct {
	Seq            int64  `json:"seq"`
	AttackerID     string `json:"attacker_id"`
	TargetID       string `json:"target_id"`
	AttackFrame    int64  `json:"attack_frame"`
	ResolvedFrame  int64  `json:"resolved_frame"`
	State          string `json:"state"`
	Damage         int    `json:"damage"`
	OriginX        int    `json:"origin_x"`
	OriginY        int    `json:"origin_y"`
	Range          int    `json:"range"`
	ShieldAbsorbed int    `json:"shield_absorbed"`
	HealthDamage   int    `json:"health_damage"`
	Applied        bool   `json:"applied"`
}

// TargetState is one target with its current shield and health.
type TargetState struct {
	ID     string `json:"id"`
	Health int    `json:"health"`
	Shield int    `json:"shield"`
}

// HitRegistrationArbiter owns targets, sampled positions and hit records.
type HitRegistrationArbiter struct {
	cfg HitConfig
	mu  sync.Mutex
}

// NewHitRegistrationArbiter builds an empty arbiter with the given limits.
func NewHitRegistrationArbiter(cfg HitConfig) *HitRegistrationArbiter {
	return &HitRegistrationArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (h *HitRegistrationArbiter) Config() HitConfig {
	return HitConfig{}
}

// HistoryWindow returns the number of ticks kept for delayed resolution.
func (h *HitRegistrationArbiter) HistoryWindow() int {
	return 0
}

// AddTarget registers one target with its shield and health.
func (h *HitRegistrationArbiter) AddTarget(id string, health, shield int) (TargetState, error) {
	return TargetState{}, errNotImplemented
}

// TargetStateOf returns one target record.
func (h *HitRegistrationArbiter) TargetStateOf(id string) (TargetState, bool) {
	return TargetState{}, false
}

// SamplePosition records one target position at a fixed tick.
func (h *HitRegistrationArbiter) SamplePosition(targetID string, frame int64, x, y int) (PositionSample, error) {
	return PositionSample{}, errNotImplemented
}

// RegisterAttack records one attack for later resolution.
func (h *HitRegistrationArbiter) RegisterAttack(attack Attack) (HitRecord, error) {
	return HitRecord{}, errNotImplemented
}

// ResolveHit decides one attack against the target history window.
func (h *HitRegistrationArbiter) ResolveHit(seq int64, targetID string, frame int64) (HitRecord, error) {
	return HitRecord{}, errNotImplemented
}

// ApplyDamage settles one resolved hit exactly once.
func (h *HitRegistrationArbiter) ApplyDamage(seq int64, targetID string) (TargetState, error) {
	return TargetState{}, errNotImplemented
}

// Dedupe reports whether one attack number already exists for a target.
func (h *HitRegistrationArbiter) Dedupe(seq int64, targetID string) bool {
	return false
}

// AttackRecord returns one stored attack record.
func (h *HitRegistrationArbiter) AttackRecord(seq int64, targetID string) (HitRecord, bool) {
	return HitRecord{}, false
}

// PendingCount reports how many attacks still wait for resolution.
func (h *HitRegistrationArbiter) PendingCount() int {
	return 0
}

// Snapshot exports targets, sampled positions and attack records.
func (h *HitRegistrationArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically and rejects malformed payloads.
func (h *HitRegistrationArbiter) Restore(data []byte) error {
	return errNotImplemented
}
