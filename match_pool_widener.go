package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

var (
	ErrInvalidEntry = errors.New("invalid pool entry")
	ErrEntryExists  = errors.New("pool entry already exists")
	ErrEntryState   = errors.New("pool entry state conflict")
	ErrPoolFull     = errors.New("match pool is full")
	ErrNoMatch      = errors.New("no pair inside current windows")
	ErrMatchMiss    = errors.New("match not found")
	ErrMatchState   = errors.New("match state conflict")
	ErrTickOrder    = errors.New("logical tick moved backwards")
	ErrBadSnapshot  = errors.New("malformed match pool snapshot")
)

// Entry states.
const (
	EntryWaiting   = "waiting"
	EntryReserved  = "reserved"
	EntryPaired    = "paired"
	EntryCancelled = "cancelled"
	EntryExpired   = "expired"
)

// Match states.
const (
	MatchReserved  = "reserved"
	MatchConfirmed = "confirmed"
	MatchReleased  = "released"
)

// MatchConfig carries the pool limits and window ladder.
type MatchConfig struct {
	MaxEntries   int
	BaseWindow   int
	StepWidth    int
	MaxWindow    int
	MatchSize    int
	MaxWaitTicks int64
}

// PoolEntry is one waiting party and its widening window step.
type PoolEntry struct {
	EntryID    string
	TeamID     string
	PartySize  int
	MMR        int
	JoinedTick int64
	WindowStep int
	State      string
	MatchID    string
}

// MatchPair is one reserved or confirmed pair of complementary parties.
type MatchPair struct {
	MatchID  string
	EntryIDs []string
	Window   int
	MMRDiff  int
	AtTick   int64
	State    string
}

// MatchPoolWidener owns waiting parties, widening windows and reserved pairs.
type MatchPoolWidener struct {
	cfg         MatchConfig
	mu          sync.Mutex
	entries     map[string]*PoolEntry
	matches     map[string]*MatchPair
	accounted   map[string]int64
	currentTick int64
	matchSeq    int
}

// NewMatchPoolWidener builds an empty pool with the given limits.
func NewMatchPoolWidener(cfg MatchConfig) *MatchPoolWidener {
	return &MatchPoolWidener{
		cfg:       normalizeConfig(cfg),
		entries:   map[string]*PoolEntry{},
		matches:   map[string]*MatchPair{},
		accounted: map[string]int64{},
	}
}

func normalizeConfig(cfg MatchConfig) MatchConfig {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 100
	}
	if cfg.BaseWindow <= 0 {
		cfg.BaseWindow = 50
	}
	if cfg.StepWidth <= 0 {
		cfg.StepWidth = 25
	}
	if cfg.MaxWindow <= 0 {
		cfg.MaxWindow = 200
	}
	if cfg.MatchSize <= 0 {
		cfg.MatchSize = 10
	}
	if cfg.MaxWaitTicks <= 0 {
		cfg.MaxWaitTicks = 30
	}
	return cfg
}

// Config returns the normalized limits.
func (m *MatchPoolWidener) Config() MatchConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *MatchPoolWidener) maxStep() int {
	span := m.cfg.MaxWindow - m.cfg.BaseWindow
	if span <= 0 || m.cfg.StepWidth <= 0 {
		return 0
	}
	return span / m.cfg.StepWidth
}

func (m *MatchPoolWidener) windowForStep(step int) int {
	window := m.cfg.BaseWindow + step*m.cfg.StepWidth
	if window > m.cfg.MaxWindow {
		window = m.cfg.MaxWindow
	}
	if window < 0 {
		window = 0
	}
	return window
}

func (m *MatchPoolWidener) poolCount() int {
	count := 0
	for _, entry := range m.entries {
		if entry.State == EntryWaiting || entry.State == EntryReserved {
			count++
		}
	}
	return count
}

// AddEntry adds one party at the given tick.
func (m *MatchPoolWidener) AddEntry(entryID, teamID string, partySize, mmr int, tick int64) (PoolEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entryID == "" || teamID == "" || partySize < 1 || partySize > m.cfg.MatchSize {
		return PoolEntry{}, ErrInvalidEntry
	}
	if _, ok := m.entries[entryID]; ok {
		return PoolEntry{}, ErrEntryExists
	}
	if tick < m.currentTick {
		return PoolEntry{}, ErrTickOrder
	}
	if m.poolCount() >= m.cfg.MaxEntries {
		return PoolEntry{}, ErrPoolFull
	}
	entry := &PoolEntry{
		EntryID:    entryID,
		TeamID:     teamID,
		PartySize:  partySize,
		MMR:        mmr,
		JoinedTick: tick,
		WindowStep: 0,
		State:      EntryWaiting,
	}
	m.entries[entryID] = entry
	m.accounted[entryID] = tick
	if tick > m.currentTick {
		m.currentTick = tick
	}
	return *entry, nil
}

// Advance moves every waiting party one window step per elapsed tick.
func (m *MatchPoolWidener) Advance(tick int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tick < m.currentTick {
		return 0, ErrTickOrder
	}
	if tick == m.currentTick {
		return 0, nil
	}
	advanced := 0
	capStep := m.maxStep()
	for _, entry := range m.entries {
		since := m.accounted[entry.EntryID]
		if tick > since {
			m.accounted[entry.EntryID] = tick
		}
		if entry.State != EntryWaiting {
			continue
		}
		elapsed := tick - since
		if elapsed <= 0 {
			continue
		}
		next := entry.WindowStep + int(elapsed)
		if next > capStep {
			next = capStep
		}
		if next > entry.WindowStep {
			entry.WindowStep = next
			advanced++
		}
	}
	m.currentTick = tick
	return advanced, nil
}

// WindowFor returns the currently allowed MMR delta of one entry.
func (m *MatchPoolWidener) WindowFor(entryID string) (int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[entryID]
	if !ok {
		return 0, false
	}
	return m.windowForStep(entry.WindowStep), true
}

// Pair reserves the closest complementary pair inside current windows.
func (m *MatchPoolWidener) Pair(tick int64) (MatchPair, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tick < m.currentTick {
		return MatchPair{}, ErrTickOrder
	}
	waiting := make([]*PoolEntry, 0, len(m.entries))
	for _, entry := range m.entries {
		if entry.State == EntryWaiting {
			waiting = append(waiting, entry)
		}
	}
	sort.Slice(waiting, func(i, j int) bool { return waiting[i].EntryID < waiting[j].EntryID })

	var bestA, bestB *PoolEntry
	bestDiff, bestWindow := 0, 0
	var bestOldest int64
	for i := 0; i < len(waiting); i++ {
		for j := i + 1; j < len(waiting); j++ {
			a, b := waiting[i], waiting[j]
			if a.PartySize+b.PartySize != m.cfg.MatchSize {
				continue
			}
			window := m.windowForStep(a.WindowStep)
			if other := m.windowForStep(b.WindowStep); other < window {
				window = other
			}
			diff := a.MMR - b.MMR
			if diff < 0 {
				diff = -diff
			}
			if diff > window {
				continue
			}
			oldest := a.JoinedTick
			if b.JoinedTick < oldest {
				oldest = b.JoinedTick
			}
			if bestA == nil || diff < bestDiff ||
				(diff == bestDiff && oldest < bestOldest) ||
				(diff == bestDiff && oldest == bestOldest &&
					(a.EntryID < bestA.EntryID ||
						(a.EntryID == bestA.EntryID && b.EntryID < bestB.EntryID))) {
				bestA, bestB = a, b
				bestDiff, bestWindow, bestOldest = diff, window, oldest
			}
		}
	}
	if bestA == nil {
		return MatchPair{}, ErrNoMatch
	}
	m.matchSeq++
	matchID := fmt.Sprintf("match-%d", m.matchSeq)
	pair := &MatchPair{
		MatchID:  matchID,
		EntryIDs: []string{bestA.EntryID, bestB.EntryID},
		Window:   bestWindow,
		MMRDiff:  bestDiff,
		AtTick:   tick,
		State:    MatchReserved,
	}
	m.matches[matchID] = pair
	bestA.State = EntryReserved
	bestA.MatchID = matchID
	bestB.State = EntryReserved
	bestB.MatchID = matchID
	if tick > m.currentTick {
		m.currentTick = tick
	}
	return *pair, nil
}

// Confirm turns one reserved pair into a confirmed match.
func (m *MatchPoolWidener) Confirm(matchID string) (MatchPair, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pair, ok := m.matches[matchID]
	if !ok {
		return MatchPair{}, ErrMatchMiss
	}
	switch pair.State {
	case MatchConfirmed:
		return *pair, nil
	case MatchReleased:
		return MatchPair{}, ErrMatchState
	}
	pair.State = MatchConfirmed
	for _, id := range pair.EntryIDs {
		if entry, ok := m.entries[id]; ok {
			entry.State = EntryPaired
		}
	}
	return *pair, nil
}

// Release returns a reserved pair to the pool when confirmation failed.
func (m *MatchPoolWidener) Release(matchID string, tick int64) ([]PoolEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tick < m.currentTick {
		return nil, ErrTickOrder
	}
	pair, ok := m.matches[matchID]
	if !ok {
		return nil, ErrMatchMiss
	}
	if pair.State != MatchReserved {
		return nil, ErrMatchState
	}
	released := make([]PoolEntry, 0, len(pair.EntryIDs))
	for _, id := range pair.EntryIDs {
		entry, ok := m.entries[id]
		if !ok {
			continue
		}
		entry.State = EntryWaiting
		entry.MatchID = ""
		m.accounted[id] = tick
		released = append(released, *entry)
	}
	pair.State = MatchReleased
	if tick > m.currentTick {
		m.currentTick = tick
	}
	return released, nil
}

// Cancel withdraws one waiting entry; repeated cancels are idempotent.
func (m *MatchPoolWidener) Cancel(entryID string) (PoolEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[entryID]
	if !ok {
		return PoolEntry{}, ErrInvalidEntry
	}
	if entry.State == EntryCancelled {
		return *entry, nil
	}
	if entry.State != EntryWaiting {
		return PoolEntry{}, ErrEntryState
	}
	entry.State = EntryCancelled
	entry.MatchID = ""
	return *entry, nil
}

// Expire retires waiting entries that exceeded the wait budget.
func (m *MatchPoolWidener) Expire(tick int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tick < m.currentTick {
		return 0, ErrTickOrder
	}
	expired := 0
	for _, entry := range m.entries {
		if entry.State != EntryWaiting {
			continue
		}
		if tick-entry.JoinedTick > m.cfg.MaxWaitTicks {
			entry.State = EntryExpired
			expired++
		}
	}
	if tick > m.currentTick {
		m.currentTick = tick
	}
	return expired, nil
}

// Entry returns one pool entry record.
func (m *MatchPoolWidener) Entry(entryID string) (PoolEntry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[entryID]
	if !ok {
		return PoolEntry{}, false
	}
	return *entry, true
}

// MatchState returns one match record.
func (m *MatchPoolWidener) MatchState(matchID string) (MatchPair, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pair, ok := m.matches[matchID]
	if !ok {
		return MatchPair{}, false
	}
	return *pair, true
}

const snapshotVersion = 1

type snapshotPayload struct {
	Version   int              `json:"version"`
	Tick      int64            `json:"tick"`
	MatchSeq  int              `json:"matchSeq"`
	Entries   []PoolEntry      `json:"entries"`
	Matches   []MatchPair      `json:"matches"`
	Accounted map[string]int64 `json:"accounted"`
}

// Snapshot exports entries, matches and the logical tick.
func (m *MatchPoolWidener) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	payload := snapshotPayload{
		Version:   snapshotVersion,
		Tick:      m.currentTick,
		MatchSeq:  m.matchSeq,
		Entries:   make([]PoolEntry, 0, len(m.entries)),
		Matches:   make([]MatchPair, 0, len(m.matches)),
		Accounted: map[string]int64{},
	}
	for _, entry := range m.entries {
		payload.Entries = append(payload.Entries, *entry)
	}
	sort.Slice(payload.Entries, func(i, j int) bool { return payload.Entries[i].EntryID < payload.Entries[j].EntryID })
	for _, pair := range m.matches {
		payload.Matches = append(payload.Matches, *pair)
	}
	sort.Slice(payload.Matches, func(i, j int) bool { return payload.Matches[i].MatchID < payload.Matches[j].MatchID })
	for id, tick := range m.accounted {
		payload.Accounted[id] = tick
	}
	return json.Marshal(payload)
}

func validEntryState(state string) bool {
	switch state {
	case EntryWaiting, EntryReserved, EntryPaired, EntryCancelled, EntryExpired:
		return true
	}
	return false
}

func validMatchState(state string) bool {
	switch state {
	case MatchReserved, MatchConfirmed, MatchReleased:
		return true
	}
	return false
}

// Restore loads a snapshot atomically.
func (m *MatchPoolWidener) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	entries := map[string]*PoolEntry{}
	for _, record := range payload.Entries {
		if record.EntryID == "" || record.TeamID == "" || !validEntryState(record.State) {
			return ErrBadSnapshot
		}
		if _, dup := entries[record.EntryID]; dup {
			return ErrBadSnapshot
		}
		entry := record
		entries[record.EntryID] = &entry
	}
	matches := map[string]*MatchPair{}
	for _, record := range payload.Matches {
		if record.MatchID == "" || !validMatchState(record.State) || len(record.EntryIDs) != 2 {
			return ErrBadSnapshot
		}
		if _, dup := matches[record.MatchID]; dup {
			return ErrBadSnapshot
		}
		for _, id := range record.EntryIDs {
			if _, ok := entries[id]; !ok {
				return ErrBadSnapshot
			}
		}
		pair := record
		matches[record.MatchID] = &pair
	}
	for _, entry := range entries {
		if entry.MatchID != "" {
			if _, ok := matches[entry.MatchID]; !ok {
				return ErrBadSnapshot
			}
		}
	}
	accounted := map[string]int64{}
	for id := range entries {
		tick, ok := payload.Accounted[id]
		if !ok {
			tick = entries[id].JoinedTick
		}
		accounted[id] = tick
	}
	m.entries = entries
	m.matches = matches
	m.accounted = accounted
	m.currentTick = payload.Tick
	m.matchSeq = payload.MatchSeq
	return nil
}
