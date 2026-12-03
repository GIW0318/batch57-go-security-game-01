package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// snapshotVersion guards the on-disk JSON shape produced by Snapshot.
const snapshotVersion = 1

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

// snapshotPayload is the serializable full state of the scheduler.
type snapshotPayload struct {
	Version     int             `json:"version"`
	Config      TurnConfig      `json:"config"`
	Actors      []Actor         `json:"actors"`
	Round       int             `json:"round"`
	RoundOpen   bool            `json:"round_open"`
	BaseOrder   []string        `json:"base_order"`
	Order       []TurnSlot      `json:"order"`
	Cursor      int             `json:"cursor"`
	Active      string          `json:"active"`
	InsertUsed  map[string]bool `json:"insert_used"`
	InsertCount int             `json:"insert_count"`
	DelayUsed   map[string]int  `json:"delay_used"`
}

// TurnOrderScheduler owns actors and the current round order.
type TurnOrderScheduler struct {
	cfg TurnConfig
	mu  sync.Mutex

	actors map[string]Actor

	// round is the number of rounds started so far; open is true between
	// StartRound and EndRound.
	round int
	open  bool

	// baseOrder is the frozen round-start order derived only from the
	// registered actors. In-round operations never mutate it.
	baseOrder []string
	order     []TurnSlot
	cursor    int

	// Per-round hard limits. InsertUsed marks actors that already inserted
	// once this round; InsertCount is the total insert budget consumed.
	// DelayUsed counts delay actions consumed per actor this round.
	insertUsed  map[string]bool
	insertCount int
	delayUsed   map[string]int
}

// NewTurnOrderScheduler builds an empty scheduler with the given limits.
func NewTurnOrderScheduler(cfg TurnConfig) *TurnOrderScheduler {
	return &TurnOrderScheduler{
		cfg:        cfg,
		actors:     make(map[string]Actor),
		insertUsed: make(map[string]bool),
		delayUsed:  make(map[string]int),
	}
}

// Config returns the limits the scheduler was built with.
func (s *TurnOrderScheduler) Config() TurnConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// sortedActors returns registered actors ordered by speed descending, then
// stable tie key ascending, then identifier ascending. The result depends
// only on registration data, never on round history.
func sortedActors(actors map[string]Actor) []Actor {
	list := make([]Actor, 0, len(actors))
	for _, actor := range actors {
		list = append(list, actor)
	}
	sort.Slice(list, func(i, j int) bool {
		left, right := list[i], list[j]
		if left.Speed != right.Speed {
			return left.Speed > right.Speed
		}
		if left.TieKey != right.TieKey {
			return left.TieKey < right.TieKey
		}
		return left.ID < right.ID
	})
	return list
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneSlots(in []TurnSlot) []TurnSlot {
	if in == nil {
		return nil
	}
	out := make([]TurnSlot, len(in))
	copy(out, in)
	return out
}

// activeIDLocked reports the actor owning the slot at the cursor. A cursor at
// or past the end means the round order is exhausted and no actor is active.
func (s *TurnOrderScheduler) activeIDLocked() string {
	if s.cursor >= 0 && s.cursor < len(s.order) {
		return s.order[s.cursor].ActorID
	}
	return ""
}

func (s *TurnOrderScheduler) roundStateLocked(closed bool) RoundState {
	return RoundState{
		Round:  s.round,
		Order:  cloneSlots(s.order),
		Cursor: s.cursor,
		Active: s.activeIDLocked(),
		Closed: closed,
	}
}

// AddActor registers one actor with its speed and stable tie key.
func (s *TurnOrderScheduler) AddActor(id string, speed int, tieKey string) (Actor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id = strings.TrimSpace(id)
	tieKey = strings.TrimSpace(tieKey)
	if id == "" || speed <= 0 || tieKey == "" {
		return Actor{}, ErrInvalidActor
	}
	if _, exists := s.actors[id]; exists {
		return Actor{}, ErrActorExists
	}
	if len(s.actors) >= s.cfg.MaxActors {
		return Actor{}, ErrActorLimit
	}

	actor := Actor{ID: id, Speed: speed, TieKey: tieKey}
	s.actors[id] = actor
	return actor, nil
}

// RemoveActor drops one actor from registration and removes its unexecuted
// slots from the live round order. The cursor lands on the next surviving
// slot at or after the removed position.
func (s *TurnOrderScheduler) RemoveActor(id string) (Actor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id = strings.TrimSpace(id)
	actor, ok := s.actors[id]
	if !ok {
		return Actor{}, ErrActorNotFound
	}
	delete(s.actors, id)
	delete(s.insertUsed, id)
	delete(s.delayUsed, id)

	if s.open {
		oldCursor := s.cursor
		kept := make([]TurnSlot, 0, len(s.order))
		for index, slot := range s.order {
			// Slots before the cursor are already executed history and are
			// retained as the round record; slots at/after the cursor are
			// unexecuted and are removed with the actor.
			if slot.ActorID == id && index >= oldCursor {
				continue
			}
			kept = append(kept, slot)
		}
		s.order = kept
		if s.cursor > len(s.order) {
			s.cursor = len(s.order)
		}
	}

	return actor, nil
}

// StartRound builds a fresh base order from the registered actors.
func (s *TurnOrderScheduler) StartRound() (RoundState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.open {
		return RoundState{}, ErrRoundOpen
	}
	if len(s.actors) == 0 {
		return RoundState{}, ErrNoActors
	}

	s.round++
	actors := sortedActors(s.actors)
	s.baseOrder = make([]string, 0, len(actors))
	s.order = make([]TurnSlot, 0, len(actors))
	for _, actor := range actors {
		s.baseOrder = append(s.baseOrder, actor.ID)
		s.order = append(s.order, TurnSlot{ActorID: actor.ID, Kind: SlotBase})
	}
	s.cursor = 0
	s.insertUsed = make(map[string]bool)
	s.insertCount = 0
	s.delayUsed = make(map[string]int)
	s.open = true

	return s.roundStateLocked(false), nil
}

// BaseOrder returns the frozen round-start order of the current/last round.
func (s *TurnOrderScheduler) BaseOrder() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneStrings(s.baseOrder)
}

// CurrentOrder returns the live action order of the current/last round.
func (s *TurnOrderScheduler) CurrentOrder() []TurnSlot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSlots(s.order)
}

// ActiveActor returns the actor currently owning the cursor slot.
func (s *TurnOrderScheduler) ActiveActor() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeIDLocked()
}

// InsertAct gives one actor an extra action slot immediately after the
// current cursor slot. It never touches the frozen base order.
func (s *TurnOrderScheduler) InsertAct(actorID string) (RoundState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.open {
		return RoundState{}, ErrNoOpenRound
	}
	id := strings.TrimSpace(actorID)
	if _, ok := s.actors[id]; !ok {
		return RoundState{}, ErrActorNotFound
	}
	if s.cursor >= len(s.order) {
		return RoundState{}, ErrRoundComplete
	}
	if s.insertUsed[id] {
		return RoundState{}, ErrInsertUsed
	}
	if s.insertCount >= s.cfg.MaxInserts {
		return RoundState{}, ErrInsertLimit
	}

	position := s.cursor + 1
	inserted := TurnSlot{ActorID: id, Kind: SlotInserted}
	next := make([]TurnSlot, 0, len(s.order)+1)
	next = append(next, s.order[:position]...)
	next = append(next, inserted)
	next = append(next, s.order[position:]...)
	s.order = next

	s.insertUsed[id] = true
	s.insertCount++

	return s.roundStateLocked(false), nil
}

// DelayAct moves the active actor's current slot to the end of the order and
// consumes one unit of that actor's per-round delay quota.
func (s *TurnOrderScheduler) DelayAct(actorID string) (RoundState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.open {
		return RoundState{}, ErrNoOpenRound
	}
	id := strings.TrimSpace(actorID)
	if _, ok := s.actors[id]; !ok {
		return RoundState{}, ErrActorNotFound
	}
	if s.cursor >= len(s.order) {
		return RoundState{}, ErrRoundComplete
	}
	if id != s.order[s.cursor].ActorID {
		return RoundState{}, ErrNotActive
	}
	if s.delayUsed[id] >= s.cfg.DelayQuota {
		return RoundState{}, ErrDelayQuota
	}

	moved := s.order[s.cursor]
	moved.Kind = SlotDelayed
	next := make([]TurnSlot, 0, len(s.order))
	next = append(next, s.order[:s.cursor]...)
	next = append(next, s.order[s.cursor+1:]...)
	next = append(next, moved)
	s.order = next

	s.delayUsed[id]++

	return s.roundStateLocked(false), nil
}

// Advance moves the cursor one logical slot forward. Once the cursor passes
// the last slot the round is exhausted and must be closed with EndRound.
func (s *TurnOrderScheduler) Advance() (RoundState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.open {
		return RoundState{}, ErrNoOpenRound
	}
	if s.cursor >= len(s.order) {
		return RoundState{}, ErrRoundComplete
	}
	s.cursor++
	return s.roundStateLocked(false), nil
}

// EndRound closes the open round, keeps the final order as the terminal
// record and parks the cursor at the end.
func (s *TurnOrderScheduler) EndRound() (RoundState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.open {
		return RoundState{}, ErrNoOpenRound
	}
	s.open = false
	s.cursor = len(s.order)
	return s.roundStateLocked(true), nil
}

// QuotaOf reports the remaining delay quota of one actor for this round.
func (s *TurnOrderScheduler) QuotaOf(actorID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := strings.TrimSpace(actorID)
	remaining := s.cfg.DelayQuota - s.delayUsed[id]
	if remaining < 0 {
		return 0
	}
	return remaining
}

// ActorOf returns one registered actor.
func (s *TurnOrderScheduler) ActorOf(actorID string) (Actor, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := strings.TrimSpace(actorID)
	actor, ok := s.actors[id]
	return actor, ok
}

// Snapshot exports the full scheduler state as JSON.
func (s *TurnOrderScheduler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	payload := snapshotPayload{
		Version:     snapshotVersion,
		Config:      s.cfg,
		Actors:      sortedActors(s.actors),
		Round:       s.round,
		RoundOpen:   s.open,
		BaseOrder:   cloneStrings(s.baseOrder),
		Order:       cloneSlots(s.order),
		Cursor:      s.cursor,
		Active:      s.activeIDLocked(),
		InsertUsed:  make(map[string]bool, len(s.insertUsed)),
		InsertCount: s.insertCount,
		DelayUsed:   make(map[string]int, len(s.delayUsed)),
	}
	for id, used := range s.insertUsed {
		if used {
			payload.InsertUsed[id] = true
		}
	}
	for id, count := range s.delayUsed {
		payload.DelayUsed[id] = count
	}
	return json.Marshal(payload)
}

// Restore loads a snapshot. The payload is fully validated before the live
// state is replaced, so a corrupted payload leaves the scheduler unchanged.
func (s *TurnOrderScheduler) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return ErrBadSnapshot
	}
	for _, key := range []string{
		"version", "config", "actors", "round", "round_open",
		"base_order", "order", "cursor", "active",
		"insert_used", "insert_count", "delay_used",
	} {
		if _, ok := raw[key]; !ok {
			return ErrBadSnapshot
		}
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshotPayload(&payload) {
		return ErrBadSnapshot
	}

	actors := make(map[string]Actor, len(payload.Actors))
	for _, actor := range payload.Actors {
		actors[actor.ID] = actor
	}
	insertUsed := make(map[string]bool, len(payload.InsertUsed))
	for id, used := range payload.InsertUsed {
		if used {
			insertUsed[id] = true
		}
	}
	delayUsed := make(map[string]int, len(payload.DelayUsed))
	for id, count := range payload.DelayUsed {
		delayUsed[id] = count
	}

	s.cfg = payload.Config
	s.actors = actors
	s.round = payload.Round
	s.open = payload.RoundOpen
	s.baseOrder = cloneStrings(payload.BaseOrder)
	s.order = cloneSlots(payload.Order)
	s.cursor = payload.Cursor
	s.insertUsed = insertUsed
	s.insertCount = payload.InsertCount
	s.delayUsed = delayUsed
	return nil
}

// validSnapshotPayload checks structural invariants of a decoded snapshot.
func validSnapshotPayload(p *snapshotPayload) bool {
	if p.Version != snapshotVersion {
		return false
	}
	if p.Config.MaxActors < 0 || p.Config.DelayQuota < 0 || p.Config.MaxInserts < 0 {
		return false
	}
	if p.Config.MaxActors > 0 && len(p.Actors) > p.Config.MaxActors {
		return false
	}
	if p.InsertCount > p.Config.MaxInserts {
		return false
	}
	if p.Round < 0 || p.Cursor < 0 || p.Cursor > len(p.Order) {
		return false
	}
	if p.RoundOpen && p.Round == 0 {
		return false
	}

	seenActors := make(map[string]bool, len(p.Actors))
	for _, actor := range p.Actors {
		if actor.ID == "" || actor.ID != strings.TrimSpace(actor.ID) {
			return false
		}
		if actor.Speed <= 0 || actor.TieKey == "" || actor.TieKey != strings.TrimSpace(actor.TieKey) {
			return false
		}
		if seenActors[actor.ID] {
			return false
		}
		seenActors[actor.ID] = true
	}

	seenBase := make(map[string]bool, len(p.BaseOrder))
	for _, id := range p.BaseOrder {
		if id == "" || seenBase[id] {
			return false
		}
		seenBase[id] = true
	}

	for _, slot := range p.Order {
		if slot.ActorID == "" {
			return false
		}
		switch slot.Kind {
		case SlotBase, SlotInserted, SlotDelayed:
		default:
			return false
		}
	}

	wantActive := ""
	if p.Cursor < len(p.Order) {
		wantActive = p.Order[p.Cursor].ActorID
	}
	if p.Active != wantActive {
		return false
	}

	for id, used := range p.InsertUsed {
		if id == "" || !used {
			return false
		}
	}
	if p.InsertCount < 0 {
		return false
	}
	for id, count := range p.DelayUsed {
		if id == "" || count < 0 {
			return false
		}
		if count > p.Config.DelayQuota {
			return false
		}
	}
	return true
}
