package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidSymbol  = errors.New("invalid symbol")
	ErrSymbolExists   = errors.New("symbol already registered")
	ErrSymbolLimit    = errors.New("symbol limit reached")
	ErrSymbolNotFound = errors.New("symbol not found")
	ErrTickRegression = errors.New("tick went backwards")
	ErrPendingLimit   = errors.New("observation limit reached")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

// Static and merged verdicts of one symbol.
const (
	VerdictReachable   = "reachable"
	VerdictUnreachable = "unreachable"
	VerdictSuspected   = "suspected"
)

// Origins reported by the source audit.
const (
	OriginStatic  = "static"
	OriginRuntime = "runtime"
)

// Settlement kinds returned by Advance.
const (
	SettleWindowClosed    = "window_closed"
	SettleEvidenceExpired = "evidence_expired"
)

// ReachConfig carries the hard limits of the merger.
type ReachConfig struct {
	MaxSymbols       int
	MaxPending       int
	WindowTicks      int64
	PromoteThreshold int
	EvidenceTicks    int64
}

// StaticConclusion is the baseline verdict registered by static analysis.
type StaticConclusion struct {
	Symbol    string
	Reachable bool
	Verdict   string
}

// Observation is one runtime hit and the state of its observation window.
type Observation struct {
	Symbol         string
	Tick           int64
	HitCount       int
	Counted        bool
	Verdict        string
	WindowStart    int64
	WindowEnd      int64
	EvidenceExpiry int64
}

// SourceRef is one audit entry of the merge result.
type SourceRef struct {
	Origin         string
	Verdict        string
	FirstTick      int64
	LastTick       int64
	HitCount       int
	EvidenceExpiry int64
}

// MergedConclusion is the merged verdict plus both source verdicts.
type MergedConclusion struct {
	Symbol         string
	Verdict        string
	StaticVerdict  string
	RuntimeVerdict string
	HitCount       int
	WindowEnd      int64
	EvidenceExpiry int64
	Sources        []SourceRef
}

// EvidenceExpiry is one settlement produced by Advance.
type EvidenceExpiry struct {
	Symbol string
	Kind   string
	Tick   int64
}

// runtimeState holds the per-symbol state guarded by RuntimeReachMerger.mu.
type runtimeState struct {
	Symbol    string
	Reachable bool

	// Total counted runtime hits across every window; retained after reset.
	TotalHits int
	HasHits   bool
	FirstTick int64
	LastTick  int64

	// Last accepted SubmitHit tick, used for same-tick idempotency.
	HasSeenTick  bool
	LastSeenTick int64

	// Current observation window (static-unreachable symbols only).
	WindowOpen  bool
	WindowStart int64
	WindowEnd   int64
	WindowHits  int

	// Live promotion evidence; EvidenceActive means suspected is in effect.
	EvidenceActive bool
	EvidenceExpiry int64
}

// snapshotDoc is the serialized merger payload.
type snapshotDoc struct {
	Version  int              `json:"version"`
	Clock    int64            `json:"clock"`
	ClockSet bool             `json:"clock_set"`
	Config   ReachConfig      `json:"config"`
	Symbols  []snapshotSymbol `json:"symbols"`
}

type snapshotSymbol struct {
	Symbol         string `json:"symbol"`
	Reachable      bool   `json:"reachable"`
	TotalHits      int    `json:"total_hits"`
	HasHits        bool   `json:"has_hits"`
	FirstTick      int64  `json:"first_tick"`
	LastTick       int64  `json:"last_tick"`
	HasSeenTick    bool   `json:"has_seen_tick"`
	LastSeenTick   int64  `json:"last_seen_tick"`
	WindowOpen     bool   `json:"window_open"`
	WindowStart    int64  `json:"window_start"`
	WindowEnd      int64  `json:"window_end"`
	WindowHits     int    `json:"window_hits"`
	EvidenceActive bool   `json:"evidence_active"`
	EvidenceExpiry int64  `json:"evidence_expiry"`
}

// RuntimeReachMerger merges static reachability with runtime hit evidence.
type RuntimeReachMerger struct {
	cfg      ReachConfig
	mu       sync.Mutex
	clock    int64
	hasClock bool
	states   map[string]*runtimeState
}

// NewRuntimeReachMerger builds an empty merger with the given limits.
func NewRuntimeReachMerger(cfg ReachConfig) *RuntimeReachMerger {
	return &RuntimeReachMerger{
		cfg:    cfg,
		states: make(map[string]*runtimeState),
	}
}

// Config returns the limits the merger was built with.
func (m *RuntimeReachMerger) Config() ReachConfig {
	return m.cfg
}

// RegisterStatic records the static baseline of one symbol.
func (m *RuntimeReachMerger) RegisterStatic(symbol string, reachable bool) (StaticConclusion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := strings.TrimSpace(symbol)
	if key == "" {
		return StaticConclusion{}, ErrInvalidSymbol
	}
	if _, exists := m.states[key]; exists {
		return StaticConclusion{}, ErrSymbolExists
	}
	if len(m.states) >= m.cfg.MaxSymbols {
		return StaticConclusion{}, ErrSymbolLimit
	}

	st := &runtimeState{Symbol: key, Reachable: reachable}
	m.states[key] = st

	return StaticConclusion{
		Symbol:    key,
		Reachable: reachable,
		Verdict:   staticVerdict(reachable),
	}, nil
}

// SubmitHit records one runtime hit of a symbol at a logical tick.
func (m *RuntimeReachMerger) SubmitHit(symbol string, tick int64) (Observation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := strings.TrimSpace(symbol)
	st, ok := m.states[key]
	if !ok {
		return Observation{}, ErrSymbolNotFound
	}
	if m.hasClock && tick < m.clock {
		return Observation{}, ErrTickRegression
	}

	// Catch this symbol's fixed deadlines up to the submission tick so the
	// returned observation sees window rollover and evidence expiry.
	settleState(st, tick)

	// One symbol at one tick is counted at most once.
	if st.HasSeenTick && st.LastSeenTick == tick {
		return m.makeObservation(st, tick, false), nil
	}

	if st.Reachable {
		// A static-reachable baseline is never demoted or promoted by runtime
		// evidence; hits only append to the source audit trail.
		m.commitTick(st, tick)
		recordCountedHit(st, tick)
		return m.makeObservation(st, tick, true), nil
	}

	if st.WindowOpen {
		// settleState closes any window whose end is at or before tick, so a
		// surviving open window is exactly the window this hit belongs to.
		m.commitTick(st, tick)
		recordCountedHit(st, tick)
		st.WindowHits++
		m.maybePromote(st)
		return m.makeObservation(st, tick, true), nil
	}

	if st.EvidenceActive {
		// The window has ended and promoted evidence is still valid: hits
		// outside the window are not counted and never move the expiry.
		m.commitTick(st, tick)
		return m.makeObservation(st, tick, false), nil
	}

	// No open window and no live evidence: this hit starts a new window.
	if m.activeWindowCount() >= m.cfg.MaxPending {
		return Observation{}, ErrPendingLimit
	}

	st.WindowOpen = true
	st.WindowStart = tick
	st.WindowEnd = tick + m.cfg.WindowTicks
	st.WindowHits = 1
	m.commitTick(st, tick)
	recordCountedHit(st, tick)
	m.maybePromote(st)
	return m.makeObservation(st, tick, true), nil
}

// Advance moves the logical clock to tick and settles every due window and
// evidence expiry. Repeated calls at an already-settled tick produce no
// records because transitions are one-shot.
func (m *RuntimeReachMerger) Advance(tick int64) ([]EvidenceExpiry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.hasClock && tick < m.clock {
		return nil, ErrTickRegression
	}

	m.clock = tick
	m.hasClock = true

	records := make([]EvidenceExpiry, 0)
	for _, key := range m.sortedSymbolKeys() {
		records = append(records, settleState(m.states[key], tick)...)
	}
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].Symbol != records[j].Symbol {
			return records[i].Symbol < records[j].Symbol
		}
		return records[i].Tick < records[j].Tick
	})
	return records, nil
}

// Merge reports the merged conclusion of one symbol.
func (m *RuntimeReachMerger) Merge(symbol string) (MergedConclusion, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := strings.TrimSpace(symbol)
	st, ok := m.states[key]
	if !ok {
		return MergedConclusion{}, false
	}
	return m.buildMerged(st), true
}

// Sources audits the static and runtime sources of one symbol.
func (m *RuntimeReachMerger) Sources(symbol string) []SourceRef {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := strings.TrimSpace(symbol)
	st, ok := m.states[key]
	if !ok {
		return nil
	}
	return m.buildSources(st)
}

// Pending lists the observations whose window is currently open.
func (m *RuntimeReachMerger) Pending() []Observation {
	m.mu.Lock()
	defer m.mu.Unlock()

	pending := make([]Observation, 0)
	for _, key := range m.sortedSymbolKeys() {
		st := m.states[key]
		if st.Reachable || !st.WindowOpen {
			continue
		}
		tick := st.WindowStart
		if st.HasSeenTick {
			tick = st.LastSeenTick
		}
		pending = append(pending, m.makeObservation(st, tick, false))
	}
	return pending
}

// Snapshot exports baselines, windows, hit counts, evidence expiry and clock.
func (m *RuntimeReachMerger) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	doc := snapshotDoc{
		Version:  1,
		Clock:    m.clock,
		ClockSet: m.hasClock,
		Config:   m.cfg,
		Symbols:  make([]snapshotSymbol, 0, len(m.states)),
	}
	for _, key := range m.sortedSymbolKeys() {
		st := m.states[key]
		doc.Symbols = append(doc.Symbols, snapshotSymbol{
			Symbol:         st.Symbol,
			Reachable:      st.Reachable,
			TotalHits:      st.TotalHits,
			HasHits:        st.HasHits,
			FirstTick:      st.FirstTick,
			LastTick:       st.LastTick,
			HasSeenTick:    st.HasSeenTick,
			LastSeenTick:   st.LastSeenTick,
			WindowOpen:     st.WindowOpen,
			WindowStart:    st.WindowStart,
			WindowEnd:      st.WindowEnd,
			WindowHits:     st.WindowHits,
			EvidenceActive: st.EvidenceActive,
			EvidenceExpiry: st.EvidenceExpiry,
		})
	}
	return json.Marshal(doc)
}

// Restore loads a snapshot atomically; any malformed payload leaves the
// current merger untouched and returns ErrBadSnapshot.
func (m *RuntimeReachMerger) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Version != 1 {
		return ErrBadSnapshot
	}

	states := make(map[string]*runtimeState, len(doc.Symbols))
	for _, ss := range doc.Symbols {
		key := strings.TrimSpace(ss.Symbol)
		if key == "" || key != ss.Symbol {
			return ErrBadSnapshot
		}
		if _, exists := states[key]; exists {
			return ErrBadSnapshot
		}
		if ss.TotalHits < 0 || ss.WindowHits < 0 || ss.WindowStart > ss.WindowEnd {
			return ErrBadSnapshot
		}
		if ss.EvidenceActive && ss.EvidenceExpiry <= 0 {
			return ErrBadSnapshot
		}
		states[key] = &runtimeState{
			Symbol:         key,
			Reachable:      ss.Reachable,
			TotalHits:      ss.TotalHits,
			HasHits:        ss.HasHits,
			FirstTick:      ss.FirstTick,
			LastTick:       ss.LastTick,
			HasSeenTick:    ss.HasSeenTick,
			LastSeenTick:   ss.LastSeenTick,
			WindowOpen:     ss.WindowOpen,
			WindowStart:    ss.WindowStart,
			WindowEnd:      ss.WindowEnd,
			WindowHits:     ss.WindowHits,
			EvidenceActive: ss.EvidenceActive,
			EvidenceExpiry: ss.EvidenceExpiry,
		}
	}

	m.states = states
	m.clock = doc.Clock
	m.hasClock = doc.ClockSet
	return nil
}

func (m *RuntimeReachMerger) sortedSymbolKeys() []string {
	keys := make([]string, 0, len(m.states))
	for key := range m.states {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (m *RuntimeReachMerger) activeWindowCount() int {
	count := 0
	for _, st := range m.states {
		if !st.Reachable && st.WindowOpen {
			count++
		}
	}
	return count
}

func (m *RuntimeReachMerger) commitTick(st *runtimeState, tick int64) {
	st.HasSeenTick = true
	st.LastSeenTick = tick
	if !m.hasClock || tick > m.clock {
		m.clock = tick
	}
	m.hasClock = true
}

func recordCountedHit(st *runtimeState, tick int64) {
	st.TotalHits++
	if !st.HasHits {
		st.HasHits = true
		st.FirstTick = tick
	}
	st.LastTick = tick
}

func (m *RuntimeReachMerger) maybePromote(st *runtimeState) {
	if st.EvidenceActive || st.WindowHits < m.cfg.PromoteThreshold {
		return
	}
	st.EvidenceActive = true
	st.EvidenceExpiry = st.WindowEnd + m.cfg.EvidenceTicks
}

// settleState applies the fixed window and evidence deadlines due at now and
// returns the settlement records for the transitions it performs.
func settleState(st *runtimeState, now int64) []EvidenceExpiry {
	records := make([]EvidenceExpiry, 0)

	if !st.Reachable && st.WindowOpen && now >= st.WindowEnd {
		if st.EvidenceActive {
			// A promoted window closes without a window_closed record; the
			// evidence tail keeps the suspected verdict alive.
			st.WindowOpen = false
		} else {
			records = append(records, EvidenceExpiry{
				Symbol: st.Symbol,
				Kind:   SettleWindowClosed,
				Tick:   st.WindowEnd,
			})
			st.WindowOpen = false
			st.WindowStart = 0
			st.WindowEnd = 0
			st.WindowHits = 0
		}
	}

	if st.EvidenceActive && now >= st.EvidenceExpiry {
		records = append(records, EvidenceExpiry{
			Symbol: st.Symbol,
			Kind:   SettleEvidenceExpired,
			Tick:   st.EvidenceExpiry,
		})
		st.EvidenceActive = false
		st.EvidenceExpiry = 0
	}

	return records
}

func staticVerdict(reachable bool) string {
	if reachable {
		return VerdictReachable
	}
	return VerdictUnreachable
}

func (m *RuntimeReachMerger) mergedVerdict(st *runtimeState) string {
	if st.Reachable {
		return VerdictReachable
	}
	if st.EvidenceActive {
		return VerdictSuspected
	}
	return VerdictUnreachable
}

func (m *RuntimeReachMerger) runtimeVerdict(st *runtimeState) string {
	if !st.HasHits {
		return ""
	}
	if st.Reachable {
		return VerdictReachable
	}
	if st.EvidenceActive {
		return VerdictSuspected
	}
	return VerdictUnreachable
}

func (m *RuntimeReachMerger) buildMerged(st *runtimeState) MergedConclusion {
	merged := MergedConclusion{
		Symbol:         st.Symbol,
		Verdict:        m.mergedVerdict(st),
		StaticVerdict:  staticVerdict(st.Reachable),
		RuntimeVerdict: m.runtimeVerdict(st),
		HitCount:       st.TotalHits,
		EvidenceExpiry: st.EvidenceExpiry,
		Sources:        m.buildSources(st),
	}
	if st.WindowOpen {
		merged.WindowEnd = st.WindowEnd
	}
	return merged
}

func (m *RuntimeReachMerger) buildSources(st *runtimeState) []SourceRef {
	refs := make([]SourceRef, 0, 2)
	refs = append(refs, SourceRef{
		Origin:  OriginStatic,
		Verdict: staticVerdict(st.Reachable),
	})
	if st.HasHits {
		refs = append(refs, SourceRef{
			Origin:         OriginRuntime,
			Verdict:        m.runtimeVerdict(st),
			FirstTick:      st.FirstTick,
			LastTick:       st.LastTick,
			HitCount:       st.TotalHits,
			EvidenceExpiry: st.EvidenceExpiry,
		})
	}
	return refs
}

func (m *RuntimeReachMerger) makeObservation(st *runtimeState, tick int64, counted bool) Observation {
	obs := Observation{
		Symbol:         st.Symbol,
		Tick:           tick,
		Counted:        counted,
		Verdict:        m.mergedVerdict(st),
		WindowStart:    st.WindowStart,
		WindowEnd:      st.WindowEnd,
		EvidenceExpiry: st.EvidenceExpiry,
	}
	switch {
	case st.Reachable:
		obs.HitCount = st.TotalHits
	case st.WindowOpen:
		obs.HitCount = st.WindowHits
	default:
		obs.HitCount = st.TotalHits
	}
	return obs
}
