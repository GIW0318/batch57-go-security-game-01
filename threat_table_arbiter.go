package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidEnemy   = errors.New("invalid enemy")
	ErrEnemyExists    = errors.New("enemy already present")
	ErrEnemyNotFound  = errors.New("enemy not found")
	ErrEnemyLimit     = errors.New("enemy limit reached")
	ErrInvalidPlayer  = errors.New("invalid player")
	ErrPlayerNotFound = errors.New("player not in threat table")
	ErrPlayerDead     = errors.New("player already dead")
	ErrPlayerLimit    = errors.New("player limit reached")
	ErrInvalidAmount  = errors.New("invalid threat amount")
	ErrInvalidTicks   = errors.New("invalid tick count")
	ErrTauntActive    = errors.New("taunt already active")
	ErrTauntDuration  = errors.New("taunt duration outside range")
	ErrBadSnapshot    = errors.New("malformed threat snapshot")
)

// Target selection reasons.
const (
	TargetReasonInitial      = "initial"
	TargetReasonCurrent      = "current"
	TargetReasonKept         = "kept"
	TargetReasonExceeded     = "threat_exceeded"
	TargetReasonWithin       = "within_threshold"
	TargetReasonTauntApplied = "taunt_applied"
	TargetReasonTauntLocked  = "taunt_locked"
	TargetReasonTauntExpired = "taunt_expired"
	TargetReasonTargetDead   = "target_dead"
)

// ThreatConfig carries the switch threshold and the hard limits.
type ThreatConfig struct {
	SwitchPercent      int
	MaxPlayersPerEnemy int
	MaxEnemies         int
	MaxTauntTicks      int
	MaxThreatPerPlayer int64
}

// EnemyState is the summary of one enemy and its current target.
type EnemyState struct {
	ID          string
	PlayerCount int
	TargetID    string
	Tick        int
}

// ThreatRecord is the accumulated threat of one player against one enemy.
type ThreatRecord struct {
	EnemyID  string
	PlayerID string
	Threat   int64
	Dead     bool
}

// TauntState is the forced-target window of one enemy.
type TauntState struct {
	EnemyID     string
	PlayerID    string
	StartTick   int
	ExpiresTick int
	Active      bool
}

// TargetChoice is the effective target together with the reason it holds.
type TargetChoice struct {
	EnemyID  string
	PlayerID string
	Reason   string
	Tick     int
}

// TargetChange is one recorded target transition.
type TargetChange struct {
	EnemyID string
	From    string
	To      string
	Reason  string
	Tick    int
}

// ThreatTableArbiter owns per-enemy threat tables, taunt windows and target
// transitions driven by an explicit tick counter.
type ThreatTableArbiter struct {
	cfg ThreatConfig
	mu  sync.Mutex
}

// NewThreatTableArbiter builds an empty arbiter with the given limits.
func NewThreatTableArbiter(cfg ThreatConfig) *ThreatTableArbiter {
	return &ThreatTableArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *ThreatTableArbiter) Config() ThreatConfig {
	return a.cfg
}

// AddEnemy registers one enemy.
func (a *ThreatTableArbiter) AddEnemy(enemyID string) (EnemyState, error) {
	return EnemyState{}, errNotImplemented
}

// AddThreat accumulates threat of one player against one enemy.
func (a *ThreatTableArbiter) AddThreat(enemyID, playerID string, amount int64) (ThreatRecord, error) {
	return ThreatRecord{}, errNotImplemented
}

// Taunt forces the target of one enemy for a fixed number of ticks.
func (a *ThreatTableArbiter) Taunt(enemyID, playerID string, durationTicks int) (TauntState, error) {
	return TauntState{}, errNotImplemented
}

// AdvanceTick moves the tick counter and expires finished taunt windows.
func (a *ThreatTableArbiter) AdvanceTick(ticks int) ([]TargetChange, error) {
	return nil, errNotImplemented
}

// TopTarget returns the effective target of one enemy.
func (a *ThreatTableArbiter) TopTarget(enemyID string) (TargetChoice, bool) {
	return TargetChoice{}, false
}

// SwitchIfOver re-evaluates the target against the switch threshold.
func (a *ThreatTableArbiter) SwitchIfOver(enemyID string) (TargetChoice, error) {
	return TargetChoice{}, errNotImplemented
}

// ClearOnDeath zeroes the threat of a dead player and clears a dead target.
func (a *ThreatTableArbiter) ClearOnDeath(enemyID, playerID string) (ThreatRecord, error) {
	return ThreatRecord{}, errNotImplemented
}

// ThreatOf returns the threat record of one player.
func (a *ThreatTableArbiter) ThreatOf(enemyID, playerID string) (ThreatRecord, bool) {
	return ThreatRecord{}, false
}

// ThreatTable lists the living players of one enemy by descending threat.
func (a *ThreatTableArbiter) ThreatTable(enemyID string) []ThreatRecord {
	return nil
}

// TauntOf returns the taunt window of one enemy, including expired windows.
func (a *ThreatTableArbiter) TauntOf(enemyID string) (TauntState, bool) {
	return TauntState{}, false
}

// TargetHistory lists the recorded target transitions of one enemy.
func (a *ThreatTableArbiter) TargetHistory(enemyID string) []TargetChange {
	return nil
}

// CurrentTick returns the current tick of the arbiter.
func (a *ThreatTableArbiter) CurrentTick() int {
	return 0
}

// Snapshot exports enemies, threat values, taunt windows and history.
func (a *ThreatTableArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates and loads a snapshot atomically.
func (a *ThreatTableArbiter) Restore(data []byte) error {
	return errNotImplemented
}
