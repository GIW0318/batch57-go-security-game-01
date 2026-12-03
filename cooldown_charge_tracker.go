package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidSkill  = errors.New("invalid skill")
	ErrSkillExists   = errors.New("skill already registered")
	ErrSkillNotFound = errors.New("skill not found")
	ErrSkillLimit    = errors.New("skill limit reached")
	ErrChargeLimit   = errors.New("charge count outside limit")
	ErrRecoverRange  = errors.New("recover ticks outside range")
	ErrNoCharge      = errors.New("no charge available")
	ErrCooldownRange = errors.New("cooldown reduction outside limit")
	ErrInvalidTicks  = errors.New("invalid tick count")
	ErrInvalidScene  = errors.New("invalid scene")
	ErrBadSnapshot   = errors.New("malformed charge snapshot")
)

// ChargeConfig carries the hard limits of the tracker.
type ChargeConfig struct {
	MaxSkills           int
	MaxCharges          int
	MinRecoverTicks     int
	MaxRecoverTicks     int
	MaxReductionPercent int
}

// SkillCharge is one skill and its charge bookkeeping.
type SkillCharge struct {
	SkillID          string
	MaxCharges       int
	Charges          int
	BaseRecoverTicks int
	RecoverStep      int
	Progress         int
	ReductionPercent int
	KeepAcrossScenes bool
}

// CastReceipt reports one skill right after a cast.
type CastReceipt struct {
	SkillID  string
	Charges  int
	Progress int
}

// TickChange reports one skill after a tick advance.
type TickChange struct {
	SkillID  string
	Charges  int
	Progress int
}

// SceneChange reports one skill after a scene switch.
type SceneChange struct {
	SkillID  string
	SceneID  string
	Charges  int
	Progress int
	Carried  bool
}

// CooldownChargeTracker owns skill charge layers and per-tick recovery progress.
type CooldownChargeTracker struct {
	cfg ChargeConfig
	mu  sync.Mutex
}

// NewCooldownChargeTracker builds an empty tracker with the given limits.
func NewCooldownChargeTracker(cfg ChargeConfig) *CooldownChargeTracker {
	return &CooldownChargeTracker{cfg: cfg}
}

// Config returns the limits the tracker was built with.
func (t *CooldownChargeTracker) Config() ChargeConfig {
	return t.cfg
}

// RegisterSkill adds one chargeable skill.
func (t *CooldownChargeTracker) RegisterSkill(skillID string, maxCharges, baseRecoverTicks int, keepAcrossScenes bool) (SkillCharge, error) {
	return SkillCharge{}, errNotImplemented
}

// Cast spends one charge of a skill.
func (t *CooldownChargeTracker) Cast(skillID string) (CastReceipt, error) {
	return CastReceipt{}, errNotImplemented
}

// AdvanceTick moves the logical clock forward and settles recovery.
func (t *CooldownChargeTracker) AdvanceTick(ticks int) ([]TickChange, error) {
	return nil, errNotImplemented
}

// ChargeOf reports the current charge layers of one skill.
func (t *CooldownChargeTracker) ChargeOf(skillID string) (int, bool) {
	return 0, false
}

// ProgressOf reports the accumulated recovery ticks of one skill.
func (t *CooldownChargeTracker) ProgressOf(skillID string) (int, bool) {
	return 0, false
}

// ReduceCooldown adds cooldown reduction to one skill and re-settles progress.
func (t *CooldownChargeTracker) ReduceCooldown(skillID string, percent int) (SkillCharge, error) {
	return SkillCharge{}, errNotImplemented
}

// SceneSwitch applies keep or reset rules to every skill.
func (t *CooldownChargeTracker) SceneSwitch(sceneID string) ([]SceneChange, error) {
	return nil, errNotImplemented
}

// SkillStateOf returns one skill record.
func (t *CooldownChargeTracker) SkillStateOf(skillID string) (SkillCharge, bool) {
	return SkillCharge{}, false
}

// Snapshot exports every skill record.
func (t *CooldownChargeTracker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (t *CooldownChargeTracker) Restore(data []byte) error {
	return errNotImplemented
}
