package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidActor  = errors.New("invalid actor")
	ErrActorExists   = errors.New("actor already exists")
	ErrActorLimit    = errors.New("actor limit reached")
	ErrActorNotFound = errors.New("actor not found")
	ErrNoActors      = errors.New("no actors registered")
	ErrRoundOpen     = errors.New("round already open")
	ErrNoOpenRound   = errors.New("no open round")
	ErrRoundComplete = errors.New("round order exhausted")
	ErrInsertUsed    = errors.New("insert already used this round")
	ErrInsertLimit   = errors.New("insert limit reached")
	ErrDelayQuota    = errors.New("delay quota exhausted")
	ErrNotActive     = errors.New("actor is not active")
	ErrBadSnapshot   = errors.New("malformed turn order snapshot")
)

// Slot kinds inside one round.
const (
	SlotBase     = "base"
	SlotInserted = "inserted"
	SlotDelayed  = "delayed"
)

// TurnConfig carries the hard limits of the scheduler.
type TurnConfig struct {
	MaxActors  int
	DelayQuota int
	MaxInserts int
}

// Actor is one combatant in the turn order.
type Actor struct {
	ID     string `json:"id"`
	Speed  int    `json:"speed"`
	TieKey string `json:"tie_key"`
}

// TurnSlot is one action position inside the current round.
type TurnSlot struct {
	ActorID string `json:"actor_id"`
	Kind    string `json:"kind"`
}

// RoundState is the visible order and cursor of one round.
type RoundState struct {
	Round  int        `json:"round"`
	Order  []TurnSlot `json:"order"`
	Cursor int        `json:"cursor"`
	Active string     `json:"active"`
	Closed bool       `json:"closed"`
}

// TurnOrderScheduler owns actors and the current round order.
type TurnOrderScheduler struct {
	cfg TurnConfig
	mu  sync.Mutex
}

// NewTurnOrderScheduler builds an empty scheduler with the given limits.
func NewTurnOrderScheduler(cfg TurnConfig) *TurnOrderScheduler {
	return &TurnOrderScheduler{cfg: cfg}
}

// Config returns the limits the scheduler was built with.
func (s *TurnOrderScheduler) Config() TurnConfig {
	return TurnConfig{}
}

// AddActor registers one actor with its speed and stable tie key.
func (s *TurnOrderScheduler) AddActor(id string, speed int, tieKey string) (Actor, error) {
	return Actor{}, errNotImplemented
}

// RemoveActor drops one actor from later rounds and from the current order.
func (s *TurnOrderScheduler) RemoveActor(id string) (Actor, error) {
	return Actor{}, errNotImplemented
}

// StartRound builds a fresh base order from the registered actors.
func (s *TurnOrderScheduler) StartRound() (RoundState, error) {
	return RoundState{}, errNotImplemented
}

// BaseOrder returns the round-start order that the next round will reuse.
func (s *TurnOrderScheduler) BaseOrder() []string {
	return nil
}

// CurrentOrder returns the live action order of the current round.
func (s *TurnOrderScheduler) CurrentOrder() []TurnSlot {
	return nil
}

// ActiveActor returns the actor that is currently taking its action.
func (s *TurnOrderScheduler) ActiveActor() string {
	return ""
}

// InsertAct gives one actor an extra action right after the active slot.
func (s *TurnOrderScheduler) InsertAct(actorID string) (RoundState, error) {
	return RoundState{}, errNotImplemented
}

// DelayAct pushes the active actor to the end of the round order.
func (s *TurnOrderScheduler) DelayAct(actorID string) (RoundState, error) {
	return RoundState{}, errNotImplemented
}

// Advance moves the cursor to the next action slot.
func (s *TurnOrderScheduler) Advance() (RoundState, error) {
	return RoundState{}, errNotImplemented
}

// EndRound closes the current round.
func (s *TurnOrderScheduler) EndRound() (RoundState, error) {
	return RoundState{}, errNotImplemented
}

// QuotaOf reports the remaining delay quota of one actor this round.
func (s *TurnOrderScheduler) QuotaOf(actorID string) int {
	return 0
}

// ActorOf returns one registered actor.
func (s *TurnOrderScheduler) ActorOf(actorID string) (Actor, bool) {
	return Actor{}, false
}

// Snapshot exports actors and the current round order.
func (s *TurnOrderScheduler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically and rejects malformed payloads.
func (s *TurnOrderScheduler) Restore(data []byte) error {
	return errNotImplemented
}
