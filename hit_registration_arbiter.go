package task

import (
	"encoding/json"
	"errors"
	"strings"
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

// attackKey is the dedupe identity: attack sequence plus target id.
type attackKey struct {
	seq    int64
	target string
}

// targetRuntime keeps the mutable target state together with its ordered samples.
type targetRuntime struct {
	state   TargetState
	samples []PositionSample
}

// snapshotEnvelope is the deterministic JSON representation of all arbiter state.
type snapshotEnvelope struct {
	Format  string           `json:"format"`
	Version int              `json:"version"`
	Config  HitConfig        `json:"config"`
	Targets []TargetState    `json:"targets"`
	Samples []PositionSample `json:"samples"`
	Records []HitRecord      `json:"records"`
}

const (
	snapshotFormat  = "hit-registration-arbiter"
	snapshotVersion = 1
)

// HitRegistrationArbiter owns targets, sampled positions and hit records.
type HitRegistrationArbiter struct {
	cfg         HitConfig
	mu          sync.Mutex
	targets     map[string]*targetRuntime
	targetOrder []string
	records     map[attackKey]*HitRecord
	keyOrder    []attackKey
}

// NewHitRegistrationArbiter builds an empty arbiter with the given limits.
func NewHitRegistrationArbiter(cfg HitConfig) *HitRegistrationArbiter {
	return &HitRegistrationArbiter{
		cfg:     cfg,
		targets: make(map[string]*targetRuntime),
		records: make(map[attackKey]*HitRecord),
	}
}

// Config returns the limits the arbiter was built with.
func (h *HitRegistrationArbiter) Config() HitConfig {
	return h.cfg
}

// HistoryWindow returns the number of ticks kept for delayed resolution.
func (h *HitRegistrationArbiter) HistoryWindow() int {
	return h.cfg.HistoryWindow
}

func isBlankID(id string) bool {
	return strings.TrimSpace(id) == ""
}

// AddTarget registers one target with its shield and health.
func (h *HitRegistrationArbiter) AddTarget(id string, health, shield int) (TargetState, error) {
	if isBlankID(id) || health < 0 || shield < 0 {
		return TargetState{}, ErrInvalidTarget
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if _, exists := h.targets[id]; exists {
		return TargetState{}, ErrTargetExists
	}
	if len(h.targetOrder) >= h.cfg.MaxTargets {
		return TargetState{}, ErrTargetLimit
	}

	runtime := &targetRuntime{state: TargetState{ID: id, Health: health, Shield: shield}}
	h.targets[id] = runtime
	h.targetOrder = append(h.targetOrder, id)
	return runtime.state, nil
}

// TargetStateOf returns one target record.
func (h *HitRegistrationArbiter) TargetStateOf(id string) (TargetState, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	runtime, ok := h.targets[id]
	if !ok {
		return TargetState{}, false
	}
	return runtime.state, true
}

// SamplePosition records one target position at a fixed tick.
func (h *HitRegistrationArbiter) SamplePosition(targetID string, frame int64, x, y int) (PositionSample, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	runtime, ok := h.targets[targetID]
	if !ok {
		return PositionSample{}, ErrTargetNotFound
	}
	if frame < 0 {
		return PositionSample{}, ErrInvalidSample
	}
	if count := len(runtime.samples); count > 0 && frame <= runtime.samples[count-1].Frame {
		return PositionSample{}, ErrInvalidSample
	}

	sample := PositionSample{TargetID: targetID, Frame: frame, X: x, Y: y}
	runtime.samples = append(runtime.samples, sample)
	return sample, nil
}

// pendingCountLocked counts records still waiting for resolution. The caller holds h.mu.
func (h *HitRegistrationArbiter) pendingCountLocked() int {
	pending := 0
	for _, key := range h.keyOrder {
		if h.records[key].State == HitPending {
			pending++
		}
	}
	return pending
}

// RegisterAttack records one attack for later resolution. A repeated
// (seq, target) submission is reported as deduped and never creates a record.
func (h *HitRegistrationArbiter) RegisterAttack(attack Attack) (HitRecord, error) {
	if attack.Seq <= 0 ||
		isBlankID(attack.AttackerID) ||
		isBlankID(attack.TargetID) ||
		attack.Frame < 0 ||
		attack.Damage <= 0 ||
		attack.Range <= 0 {
		return HitRecord{}, ErrInvalidAttack
	}

	key := attackKey{seq: attack.Seq, target: attack.TargetID}

	h.mu.Lock()
	defer h.mu.Unlock()

	if existing, ok := h.records[key]; ok {
		deduped := *existing
		deduped.State = HitDeduped
		return deduped, nil
	}
	if _, ok := h.targets[attack.TargetID]; !ok {
		return HitRecord{}, ErrTargetNotFound
	}
	if h.pendingCountLocked() >= h.cfg.MaxPending {
		return HitRecord{}, ErrPendingLimit
	}

	record := &HitRecord{
		Seq:         attack.Seq,
		AttackerID:  attack.AttackerID,
		TargetID:    attack.TargetID,
		AttackFrame: attack.Frame,
		State:       HitPending,
		Damage:      attack.Damage,
		OriginX:     attack.OriginX,
		OriginY:     attack.OriginY,
		Range:       attack.Range,
	}
	h.records[key] = record
	h.keyOrder = append(h.keyOrder, key)
	return *record, nil
}

// latestSampleAtOrBefore returns the newest sample at or before attackFrame.
// Samples are stored in strictly increasing frame order.
func latestSampleAtOrBefore(samples []PositionSample, attackFrame int64) (PositionSample, bool) {
	for index := len(samples) - 1; index >= 0; index-- {
		if samples[index].Frame <= attackFrame {
			return samples[index], true
		}
	}
	return PositionSample{}, false
}

// reachExceeded reports whether the squared coordinate distance is strictly
// greater than the squared reach, keeping the boundary (distance == reach) a hit.
func reachExceeded(dx, dy, reach int) bool {
	return dx*dx+dy*dy > reach*reach
}

// ResolveHit decides one attack against the target history window.
// A verdict only moves the record out of the pending state; no damage is applied.
func (h *HitRegistrationArbiter) ResolveHit(seq int64, targetID string, frame int64) (HitRecord, error) {
	key := attackKey{seq: seq, target: targetID}

	h.mu.Lock()
	defer h.mu.Unlock()

	record, ok := h.records[key]
	if !ok {
		return HitRecord{}, ErrAttackNotFound
	}
	if record.State != HitPending {
		return HitRecord{}, ErrAlreadyResolved
	}
	record.ResolvedFrame = frame

	window := int64(h.cfg.HistoryWindow)

	// Judgment before the attack frame, or older than the window, is out of
	// window and must never consume damage or change target state.
	if frame < record.AttackFrame || frame-record.AttackFrame > window {
		record.State = HitOutOfWindow
		return *record, nil
	}

	// Anchor the historical position to the attack frame itself; a later
	// teleport sample must not replace the position at attack time.
	runtime := h.targets[targetID]
	sample, hasHistory := latestSampleAtOrBefore(runtime.samples, record.AttackFrame)
	if !hasHistory || record.AttackFrame-sample.Frame > window {
		record.State = HitRejected
		return *record, nil
	}

	// Range check against the historical position, never the current one.
	if reachExceeded(sample.X-record.OriginX, sample.Y-record.OriginY, record.Range) {
		record.State = HitRejected
		return *record, nil
	}

	record.State = HitResolved
	return *record, nil
}

// ApplyDamage settles one resolved hit exactly once. Shield absorbs first and
// only the remainder reaches health; health is never allowed below zero.
func (h *HitRegistrationArbiter) ApplyDamage(seq int64, targetID string) (TargetState, error) {
	key := attackKey{seq: seq, target: targetID}

	h.mu.Lock()
	defer h.mu.Unlock()

	record, ok := h.records[key]
	if !ok {
		return TargetState{}, ErrAttackNotFound
	}
	runtime := h.targets[targetID]

	if record.Applied {
		return runtime.state, ErrAlreadyApplied
	}

	switch record.State {
	case HitPending:
		return TargetState{}, ErrNotResolved
	case HitResolved:
		shieldAbsorbed := record.Damage
		if runtime.state.Shield < shieldAbsorbed {
			shieldAbsorbed = runtime.state.Shield
		}
		healthDamage := record.Damage - shieldAbsorbed

		runtime.state.Shield -= shieldAbsorbed
		runtime.state.Health -= healthDamage
		if runtime.state.Health < 0 {
			runtime.state.Health = 0
		}

		record.ShieldAbsorbed = shieldAbsorbed
		record.HealthDamage = healthDamage
		record.Applied = true
		return runtime.state, nil
	case HitRejected, HitOutOfWindow:
		return TargetState{}, ErrAttackRejected
	default:
		return TargetState{}, ErrAttackRejected
	}
}

// Dedupe reports whether one attack number already exists for a target.
func (h *HitRegistrationArbiter) Dedupe(seq int64, targetID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.records[attackKey{seq: seq, target: targetID}]
	return ok
}

// AttackRecord returns one stored attack record.
func (h *HitRegistrationArbiter) AttackRecord(seq int64, targetID string) (HitRecord, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	record, ok := h.records[attackKey{seq: seq, target: targetID}]
	if !ok {
		return HitRecord{}, false
	}
	return *record, true
}

// PendingCount reports how many attacks still wait for resolution.
func (h *HitRegistrationArbiter) PendingCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pendingCountLocked()
}

// Snapshot exports targets, sampled positions and attack records in a
// deterministic order, including verdict and settlement flags.
func (h *HitRegistrationArbiter) Snapshot() ([]byte, error) {
	h.mu.Lock()
	envelope := snapshotEnvelope{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Config:  h.cfg,
		Targets: make([]TargetState, 0, len(h.targetOrder)),
		Records: make([]HitRecord, 0, len(h.keyOrder)),
	}
	for _, id := range h.targetOrder {
		runtime := h.targets[id]
		envelope.Targets = append(envelope.Targets, runtime.state)
		envelope.Samples = append(envelope.Samples, runtime.samples...)
	}
	for _, key := range h.keyOrder {
		envelope.Records = append(envelope.Records, *h.records[key])
	}
	h.mu.Unlock()

	return json.Marshal(envelope)
}

// Restore loads a snapshot atomically: the payload is fully decoded and
// validated into fresh state before the arbiter swaps its contents.
func (h *HitRegistrationArbiter) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	targets := make(map[string]*targetRuntime, len(envelope.Targets))
	targetOrder := make([]string, 0, len(envelope.Targets))
	for _, target := range envelope.Targets {
		if isBlankID(target.ID) || target.Health < 0 || target.Shield < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := targets[target.ID]; duplicate {
			return ErrBadSnapshot
		}
		targets[target.ID] = &targetRuntime{state: target}
		targetOrder = append(targetOrder, target.ID)
	}

	for _, sample := range envelope.Samples {
		runtime, ok := targets[sample.TargetID]
		if !ok || sample.Frame < 0 {
			return ErrBadSnapshot
		}
		if count := len(runtime.samples); count > 0 && sample.Frame <= runtime.samples[count-1].Frame {
			return ErrBadSnapshot
		}
		runtime.samples = append(runtime.samples, sample)
	}

	records := make(map[attackKey]*HitRecord, len(envelope.Records))
	keyOrder := make([]attackKey, 0, len(envelope.Records))
	for _, stored := range envelope.Records {
		if stored.Seq <= 0 || isBlankID(stored.TargetID) {
			return ErrBadSnapshot
		}
		if _, ok := targets[stored.TargetID]; !ok {
			return ErrBadSnapshot
		}
		switch stored.State {
		case HitPending, HitResolved, HitRejected, HitOutOfWindow:
		default:
			return ErrBadSnapshot
		}
		if stored.Applied && stored.State != HitResolved {
			return ErrBadSnapshot
		}

		key := attackKey{seq: stored.Seq, target: stored.TargetID}
		if _, duplicate := records[key]; duplicate {
			return ErrBadSnapshot
		}
		record := stored
		records[key] = &record
		keyOrder = append(keyOrder, key)
	}

	h.mu.Lock()
	h.targets = targets
	h.targetOrder = targetOrder
	h.records = records
	h.keyOrder = keyOrder
	h.mu.Unlock()
	return nil
}
