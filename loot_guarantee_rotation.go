package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the rotation record.
var (
	ErrInvalidPlayer   = errors.New("invalid player")
	ErrPlayerExists    = errors.New("player already joined")
	ErrPlayerNotFound  = errors.New("player not found")
	ErrPlayerLimit     = errors.New("player limit reached")
	ErrPlayerState     = errors.New("player state conflict")
	ErrInvalidRound    = errors.New("invalid round")
	ErrRoundExists     = errors.New("round already exists")
	ErrRoundNotFound   = errors.New("round not found")
	ErrRoundState      = errors.New("round state conflict")
	ErrRoundLimit      = errors.New("round limit reached")
	ErrRoundNoPlayers  = errors.New("no active player in round")
	ErrInvalidItem     = errors.New("invalid item")
	ErrBudgetExhausted = errors.New("round guarantee budget exhausted")
	ErrBadSnapshot     = errors.New("malformed rotation snapshot")
)

// Player states.
const (
	PlayerActive    = "active"
	PlayerSuspended = "suspended"
)

// Round states.
const (
	RoundOpen      = "open"
	RoundAssigning = "assigning"
	RoundClosed    = "closed"
)

// Grant statuses.
const (
	GrantGranted        = "granted"
	GrantAlreadyCounted = "already_counted"
	GrantVacant         = "vacant"
)

// RotationConfig carries the hard limits of the rotation record.
type RotationConfig struct {
	MaxPlayers         int
	MaxRounds          int
	GuaranteesPerRound int
}

// Player is one roster entry and its guarantee bookkeeping.
type Player struct {
	ID             string
	JoinOrder      int
	State          string
	GuaranteeCount int
}

// Grant is one guarantee slot decision inside a round.
type Grant struct {
	RoundID  string
	ItemID   string
	PlayerID string
	Status   string
	Seq      int
}

// Round is one loot round and the grants it already handed out.
type Round struct {
	ID         string
	State      string
	StartStep  uint64
	Grants     []Grant
	GrantedIDs []string
}

// RotationState is the derived cursor view of one round.
type RotationState struct {
	RoundID      string
	State        string
	Step         uint64
	NextPlayerID string
	Grants       int
	Remaining    int
}

// LootGuaranteeRotation owns the roster, the rounds and the rotation cursor.
type LootGuaranteeRotation struct {
	cfg RotationConfig
	mu  sync.Mutex

	players    map[string]*Player
	roster     []string
	rounds     map[string]*Round
	roundOrder []string
	step       uint64
	nextOrder  int
}

// NewLootGuaranteeRotation builds an empty rotation record with the given limits.
func NewLootGuaranteeRotation(cfg RotationConfig) *LootGuaranteeRotation {
	return &LootGuaranteeRotation{
		cfg:     cfg,
		players: make(map[string]*Player),
		rounds:  make(map[string]*Round),
	}
}

// Config returns the limits the record was built with.
func (r *LootGuaranteeRotation) Config() RotationConfig {
	return r.cfg
}

// Join appends one player to the roster in call order.
func (r *LootGuaranteeRotation) Join(playerID string) (Player, error) {
	return Player{}, errNotImplemented
}

// SuspendPlayer takes one player out of the active ring but keeps its counts.
func (r *LootGuaranteeRotation) SuspendPlayer(playerID string) (Player, error) {
	return Player{}, errNotImplemented
}

// ResumePlayer puts one suspended player back into the active ring.
func (r *LootGuaranteeRotation) ResumePlayer(playerID string) (Player, error) {
	return Player{}, errNotImplemented
}

// OpenRound starts one round and pins the rotation step it began at.
func (r *LootGuaranteeRotation) OpenRound(roundID string) (Round, error) {
	return Round{}, errNotImplemented
}

// AssignGuarantee hands the round slot at the cursor to the next eligible player.
func (r *LootGuaranteeRotation) AssignGuarantee(roundID, itemID string) (Grant, error) {
	return Grant{}, errNotImplemented
}

// AdvanceCursor moves the rotation step forward by one position without a grant.
func (r *LootGuaranteeRotation) AdvanceCursor(roundID string) (RotationState, error) {
	return RotationState{}, errNotImplemented
}

// CloseRound seals one round so no further grant can be handed out.
func (r *LootGuaranteeRotation) CloseRound(roundID string) (Round, error) {
	return Round{}, errNotImplemented
}

// State derives the cursor view of one round without mutating it.
func (r *LootGuaranteeRotation) State(roundID string) (RotationState, bool) {
	return RotationState{}, false
}

// PlayerOf returns one roster entry.
func (r *LootGuaranteeRotation) PlayerOf(playerID string) (Player, bool) {
	return Player{}, false
}

// RoundOf returns one round record.
func (r *LootGuaranteeRotation) RoundOf(roundID string) (Round, bool) {
	return Round{}, false
}

// Snapshot exports the roster, rounds and cursor as JSON.
func (r *LootGuaranteeRotation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot without leaving a half applied state behind.
func (r *LootGuaranteeRotation) Restore(data []byte) error {
	return errNotImplemented
}
