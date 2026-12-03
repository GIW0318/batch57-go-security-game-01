package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Merger error codes.
var (
	ErrInvalidBase   = errors.New("invalid revocation base")
	ErrInvalidEntry  = errors.New("invalid revocation entry")
	ErrBaseExists    = errors.New("revocation base already loaded")
	ErrBaseLimit     = errors.New("revocation base entry limit reached")
	ErrEntryLimit    = errors.New("revoked entry limit reached")
	ErrNoBase        = errors.New("revocation base not loaded")
	ErrInvalidDelta  = errors.New("invalid revocation delta")
	ErrBaseMismatch  = errors.New("delta base number does not match the current base")
	ErrDeltaGap      = errors.New("delta number skipped ahead")
	ErrDeltaStale    = errors.New("delta number is older than the applied chain")
	ErrDeltaLimit    = errors.New("delta limit reached")
	ErrSameBase      = errors.New("replacement base keeps the same number")
	ErrInvalidReason = errors.New("invalid full refresh reason")
	ErrBadSnapshot   = errors.New("malformed revocation snapshot")
)

// Merge trace event kinds.
const (
	EventBaseLoaded   = "base_loaded"
	EventBaseReplaced = "base_replaced"
	EventDeltaApplied = "delta_applied"
	EventDeltaReject  = "delta_rejected"
	EventFullRequest  = "full_requested"
)

// Rejection detail codes.
const (
	DetailBaseMismatch = "base_mismatch"
	DetailDeltaGap     = "delta_gap"
	DetailDeltaStale   = "delta_stale"
	DetailDeltaLimit   = "delta_limit"
	DetailEntryLimit   = "entry_limit"
)

// Snapshot format markers.
const (
	snapshotMagic   = "gsb/batch57-go-safety-other-02/crl-delta-merger"
	snapshotVersion = 1
)

// MergerConfig carries the entry and delta budgets.
type MergerConfig struct {
	MaxEntries int `json:"max_entries"`
	MaxDeltas  int `json:"max_deltas"`
}

// RevocationBase is one complete revocation list.
type RevocationBase struct {
	Number  int      `json:"number"`
	Entries []string `json:"entries"`
}

// BaseState summarises the loaded base.
type BaseState struct {
	Number  int `json:"number"`
	Entries int `json:"entries"`
	Deltas  int `json:"deltas"`
}

// RevocationDelta is one incremental list based on a declared base number.
type RevocationDelta struct {
	Number     int      `json:"number"`
	BaseNumber int      `json:"base_number"`
	Added      []string `json:"added"`
	Removed    []string `json:"removed"`
}

// DeltaResult reports how one delta was handled.
type DeltaResult struct {
	Number          int      `json:"number"`
	Applied         bool     `json:"applied"`
	Duplicate       bool     `json:"duplicate"`
	Added           int      `json:"added"`
	Removed         int      `json:"removed"`
	IgnoredRemovals []string `json:"ignored_removals"`
}

// DeltaRecord is one applied delta in the chain.
type DeltaRecord struct {
	Number     int      `json:"number"`
	BaseNumber int      `json:"base_number"`
	Added      []string `json:"added"`
	Removed    []string `json:"removed"`
	Ignored    []string `json:"ignored"`
}

// FullRefresh records a request for a complete revocation list.
type FullRefresh struct {
	Requested    bool   `json:"requested"`
	Reason       string `json:"reason"`
	ExpectedBase int    `json:"expected_base"`
	Seq          int    `json:"seq"`
}

// MergeEvent is one audit trace entry of the merger.
type MergeEvent struct {
	Seq    int    `json:"seq"`
	Kind   string `json:"kind"`
	Number int    `json:"number"`
	Detail string `json:"detail"`
}

// CrlDeltaMerger owns one base, its delta chain and the revoked entry set.
type CrlDeltaMerger struct {
	cfg MergerConfig
	mu  sync.Mutex

	loaded       bool
	baseNumber   int
	baseEntryCnt int
	baseEntryIDs []string
	revoked      map[string]struct{}
	chain        []DeltaRecord
	firstResults map[int]DeltaResult
	full         FullRefresh
	trace        []MergeEvent
	seq          int
}

// NewCrlDeltaMerger builds an empty merger with the given limits.
func NewCrlDeltaMerger(cfg MergerConfig) *CrlDeltaMerger {
	return &CrlDeltaMerger{
		cfg:          cfg,
		revoked:      make(map[string]struct{}),
		firstResults: make(map[int]DeltaResult),
	}
}

// Config returns the limits the merger was built with.
func (m *CrlDeltaMerger) Config() MergerConfig {
	return m.cfg
}

// LoadBase installs the first complete revocation list.
func (m *CrlDeltaMerger) LoadBase(base RevocationBase) (BaseState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if base.Number < 1 {
		return BaseState{}, ErrInvalidBase
	}
	entries, err := normalizeBaseEntries(base.Entries)
	if err != nil {
		return BaseState{}, err
	}
	if m.loaded {
		return BaseState{}, ErrBaseExists
	}
	if limit := m.entryLimit(); limit > 0 && len(entries) > limit {
		return BaseState{}, ErrBaseLimit
	}

	m.loaded = true
	m.baseNumber = base.Number
	m.baseEntryCnt = len(entries)
	m.baseEntryIDs = entries
	m.revoked = make(map[string]struct{}, len(entries))
	for _, id := range entries {
		m.revoked[id] = struct{}{}
	}
	m.chain = nil
	m.firstResults = make(map[int]DeltaResult)
	m.full = FullRefresh{}
	m.appendEventLocked(EventBaseLoaded, base.Number, "")

	return BaseState{Number: m.baseNumber, Entries: m.baseEntryCnt, Deltas: 0}, nil
}

// ReplaceBase installs a new base generation and drops the whole delta chain.
func (m *CrlDeltaMerger) ReplaceBase(base RevocationBase) (BaseState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded {
		return BaseState{}, ErrNoBase
	}
	if base.Number < 1 {
		return BaseState{}, ErrInvalidBase
	}
	entries, err := normalizeBaseEntries(base.Entries)
	if err != nil {
		return BaseState{}, err
	}
	if base.Number == m.baseNumber {
		return BaseState{}, ErrSameBase
	}
	if limit := m.entryLimit(); limit > 0 && len(entries) > limit {
		return BaseState{}, ErrBaseLimit
	}

	m.baseNumber = base.Number
	m.baseEntryCnt = len(entries)
	m.baseEntryIDs = entries
	m.revoked = make(map[string]struct{}, len(entries))
	for _, id := range entries {
		m.revoked[id] = struct{}{}
	}
	m.chain = nil
	m.firstResults = make(map[int]DeltaResult)
	m.full = FullRefresh{}
	m.appendEventLocked(EventBaseReplaced, base.Number, "")

	return BaseState{Number: m.baseNumber, Entries: m.baseEntryCnt, Deltas: 0}, nil
}

// SubmitDelta validates the base number and the chain position, then applies the delta.
func (m *CrlDeltaMerger) SubmitDelta(delta RevocationDelta) (DeltaResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded {
		return DeltaResult{}, ErrNoBase
	}
	if delta.Number < 1 || delta.BaseNumber < 1 {
		return DeltaResult{}, ErrInvalidDelta
	}
	if delta.BaseNumber != m.baseNumber {
		m.registerFullLocked(DetailBaseMismatch)
		m.rejectLocked(delta.Number, DetailBaseMismatch)
		return DeltaResult{}, ErrBaseMismatch
	}

	if len(m.chain) > 0 {
		last := m.chain[len(m.chain)-1]
		if delta.Number == last.Number {
			first := m.firstResults[delta.Number]
			first.Applied = false
			first.Duplicate = true
			return first, nil
		}
	}

	expected := m.nextDeltaNumberLocked()
	switch {
	case delta.Number > expected:
		m.registerFullLocked(DetailDeltaGap)
		m.rejectLocked(delta.Number, DetailDeltaGap)
		return DeltaResult{}, ErrDeltaGap
	case delta.Number < expected:
		m.registerFullLocked(DetailDeltaStale)
		m.rejectLocked(delta.Number, DetailDeltaStale)
		return DeltaResult{}, ErrDeltaStale
	}

	if limit := m.deltaLimit(); limit > 0 && len(m.chain) >= limit {
		m.rejectLocked(delta.Number, DetailDeltaLimit)
		return DeltaResult{}, ErrDeltaLimit
	}

	plan, err := m.buildPlanLocked(delta)
	if err != nil {
		m.rejectLocked(delta.Number, DetailEntryLimit)
		return DeltaResult{}, err
	}

	m.revoked = plan.revoked
	m.chain = append(m.chain, plan.record)
	m.firstResults[delta.Number] = plan.result
	m.appendEventLocked(EventDeltaApplied, delta.Number, "")

	return plan.result, nil
}

// Revoked reports whether one certificate entry is currently revoked.
func (m *CrlDeltaMerger) Revoked(certID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded {
		return false, ErrNoBase
	}
	if isBlankID(certID) {
		return false, ErrInvalidEntry
	}
	_, ok := m.revoked[certID]
	return ok, nil
}

// DeltaChain lists the applied deltas in chain order.
func (m *CrlDeltaMerger) DeltaChain() []DeltaRecord {
	m.mu.Lock()
	defer m.mu.Unlock()

	chain := make([]DeltaRecord, len(m.chain))
	for i, record := range m.chain {
		chain[i] = cloneDeltaRecord(record)
	}
	return chain
}

// RequiresFull reports whether a complete list is required before merging again.
func (m *CrlDeltaMerger) RequiresFull() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.full.Requested
}

// RequestFull asks for a complete revocation list and returns the pending request.
func (m *CrlDeltaMerger) RequestFull(reason string) (FullRefresh, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded {
		return FullRefresh{}, ErrNoBase
	}
	if isBlankID(reason) {
		return FullRefresh{}, ErrInvalidReason
	}
	if m.full.Requested {
		return m.full, nil
	}

	event := m.appendEventLocked(EventFullRequest, m.baseNumber, reason)
	m.full = FullRefresh{
		Requested:    true,
		Reason:       reason,
		ExpectedBase: m.baseNumber,
		Seq:          event.Seq,
	}
	return m.full, nil
}

// EntryCount returns the number of currently revoked entries.
func (m *CrlDeltaMerger) EntryCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.revoked)
}

// BaseStateOf returns the current base summary.
func (m *CrlDeltaMerger) BaseStateOf() (BaseState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded {
		return BaseState{}, false
	}
	return BaseState{
		Number:  m.baseNumber,
		Entries: m.baseEntryCnt,
		Deltas:  len(m.chain),
	}, true
}

// Trace lists audit events in append order.
func (m *CrlDeltaMerger) Trace() []MergeEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]MergeEvent(nil), m.trace...)
}

// Snapshot exports the base, the revoked set, the delta chain and the audit trace.
func (m *CrlDeltaMerger) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	revoked := make([]string, 0, len(m.revoked))
	for id := range m.revoked {
		revoked = append(revoked, id)
	}
	sort.Strings(revoked)

	chain := make([]DeltaRecord, len(m.chain))
	for i, record := range m.chain {
		chain[i] = cloneDeltaRecord(record)
	}

	results := make(map[int]DeltaResult, len(m.firstResults))
	for number, result := range m.firstResults {
		result.IgnoredRemovals = append([]string(nil), result.IgnoredRemovals...)
		results[number] = result
	}

	payload := snapshotPayload{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Config:       m.cfg,
		Loaded:       m.loaded,
		BaseNumber:   m.baseNumber,
		BaseEntries:  m.baseEntryCnt,
		BaseEntryIDs: append([]string(nil), m.baseEntryIDs...),
		Revoked:      revoked,
		Chain:        chain,
		Results:      results,
		Full:         m.full,
		Trace:        append([]MergeEvent(nil), m.trace...),
		Seq:          m.seq,
	}
	return json.Marshal(payload)
}

// Restore replaces the whole merger state from a snapshot atomically.
func (m *CrlDeltaMerger) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return ErrBadSnapshot
	}
	for _, key := range []string{
		"magic", "version", "config", "loaded", "base_number",
		"base_entries", "base_entry_ids", "revoked", "chain",
		"results", "full", "trace", "seq",
	} {
		if _, ok := raw[key]; !ok {
			return ErrBadSnapshot
		}
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := buildRestoredState(&payload)
	if restored == nil {
		return ErrBadSnapshot
	}

	m.loaded = restored.loaded
	m.baseNumber = restored.baseNumber
	m.baseEntryCnt = restored.baseEntryCnt
	m.baseEntryIDs = restored.baseEntryIDs
	m.revoked = restored.revoked
	m.chain = restored.chain
	m.firstResults = restored.firstResults
	m.full = restored.full
	m.trace = restored.trace
	m.seq = restored.seq
	return nil
}

type restoredState struct {
	loaded       bool
	baseNumber   int
	baseEntryCnt int
	baseEntryIDs []string
	revoked      map[string]struct{}
	chain        []DeltaRecord
	firstResults map[int]DeltaResult
	full         FullRefresh
	trace        []MergeEvent
	seq          int
}

func buildRestoredState(p *snapshotPayload) *restoredState {
	trace := append([]MergeEvent(nil), p.Trace...)
	for i := range trace {
		if trace[i].Seq < 1 || trace[i].Kind == "" {
			return nil
		}
		if i > 0 && trace[i].Seq <= trace[i-1].Seq {
			return nil
		}
	}

	if !p.Loaded {
		return &restoredState{
			loaded:       false,
			revoked:      make(map[string]struct{}),
			firstResults: make(map[int]DeltaResult),
			trace:        trace,
			seq:          p.Seq,
		}
	}

	if p.BaseNumber < 1 || p.BaseEntries < 0 || p.Seq < 0 {
		return nil
	}
	baseIDs, err := normalizeBaseEntries(p.BaseEntryIDs)
	if err != nil || len(baseIDs) != p.BaseEntries {
		return nil
	}

	revoked := make(map[string]struct{}, len(p.Revoked))
	for _, id := range p.Revoked {
		if isBlankID(id) {
			return nil
		}
		revoked[id] = struct{}{}
	}

	chain := make([]DeltaRecord, 0, len(p.Chain))
	expectedNumber := p.BaseNumber + 1
	for _, record := range p.Chain {
		if record.Number < 1 || record.BaseNumber < 1 {
			return nil
		}
		if record.Number != expectedNumber {
			return nil
		}
		expectedNumber++
		chain = append(chain, cloneDeltaRecord(record))
	}

	results := make(map[int]DeltaResult, len(p.Results))
	for number, result := range p.Results {
		if number < 1 {
			return nil
		}
		result.IgnoredRemovals = append([]string(nil), result.IgnoredRemovals...)
		results[number] = result
	}

	if p.Full.Requested && (p.Full.Seq < 1 || p.Full.ExpectedBase != p.BaseNumber) {
		return nil
	}

	return &restoredState{
		loaded:       true,
		baseNumber:   p.BaseNumber,
		baseEntryCnt: p.BaseEntries,
		baseEntryIDs: baseIDs,
		revoked:      revoked,
		chain:        chain,
		firstResults: results,
		full:         p.Full,
		trace:        trace,
		seq:          p.Seq,
	}
}

type snapshotPayload struct {
	Magic        string              `json:"magic"`
	Version      int                 `json:"version"`
	Config       MergerConfig        `json:"config"`
	Loaded       bool                `json:"loaded"`
	BaseNumber   int                 `json:"base_number"`
	BaseEntries  int                 `json:"base_entries"`
	BaseEntryIDs []string            `json:"base_entry_ids"`
	Revoked      []string            `json:"revoked"`
	Chain        []DeltaRecord       `json:"chain"`
	Results      map[int]DeltaResult `json:"results"`
	Full         FullRefresh         `json:"full"`
	Trace        []MergeEvent        `json:"trace"`
	Seq          int                 `json:"seq"`
}

type deltaPlan struct {
	revoked map[string]struct{}
	record  DeltaRecord
	result  DeltaResult
}

func (m *CrlDeltaMerger) buildPlanLocked(delta RevocationDelta) (*deltaPlan, error) {
	next := make(map[string]struct{}, len(m.revoked)+len(delta.Added))
	for id := range m.revoked {
		next[id] = struct{}{}
	}

	result := DeltaResult{Number: delta.Number, Applied: true}
	record := DeltaRecord{
		Number:     delta.Number,
		BaseNumber: delta.BaseNumber,
		Added:      append([]string(nil), delta.Added...),
		Removed:    append([]string(nil), delta.Removed...),
	}

	for _, id := range delta.Added {
		if isBlankID(id) {
			continue
		}
		if _, exists := next[id]; exists {
			continue
		}
		next[id] = struct{}{}
		result.Added++
	}

	for _, id := range delta.Removed {
		if isBlankID(id) {
			continue
		}
		if _, exists := next[id]; exists {
			delete(next, id)
			result.Removed++
		} else {
			result.IgnoredRemovals = append(result.IgnoredRemovals, id)
			record.Ignored = append(record.Ignored, id)
		}
	}

	if limit := m.entryLimit(); limit > 0 && len(next) > limit {
		return nil, ErrEntryLimit
	}

	return &deltaPlan{revoked: next, record: record, result: result}, nil
}

func (m *CrlDeltaMerger) nextDeltaNumberLocked() int {
	if len(m.chain) == 0 {
		return m.baseNumber + 1
	}
	return m.chain[len(m.chain)-1].Number + 1
}

func (m *CrlDeltaMerger) entryLimit() int {
	if m.cfg.MaxEntries > 0 {
		return m.cfg.MaxEntries
	}
	return 0
}

func (m *CrlDeltaMerger) deltaLimit() int {
	if m.cfg.MaxDeltas > 0 {
		return m.cfg.MaxDeltas
	}
	return 0
}

func (m *CrlDeltaMerger) appendEventLocked(kind string, number int, detail string) MergeEvent {
	m.seq++
	event := MergeEvent{Seq: m.seq, Kind: kind, Number: number, Detail: detail}
	m.trace = append(m.trace, event)
	return event
}

func (m *CrlDeltaMerger) rejectLocked(number int, detail string) {
	m.appendEventLocked(EventDeltaReject, number, detail)
}

func (m *CrlDeltaMerger) registerFullLocked(reason string) {
	if m.full.Requested {
		return
	}
	event := m.appendEventLocked(EventFullRequest, m.baseNumber, reason)
	m.full = FullRefresh{
		Requested:    true,
		Reason:       reason,
		ExpectedBase: m.baseNumber,
		Seq:          event.Seq,
	}
}

func normalizeBaseEntries(ids []string) ([]string, error) {
	seen := make(map[string]struct{}, len(ids))
	entries := make([]string, 0, len(ids))
	for _, id := range ids {
		if isBlankID(id) {
			return nil, ErrInvalidEntry
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		entries = append(entries, id)
	}
	return entries, nil
}

func isBlankID(id string) bool {
	return strings.TrimSpace(id) == ""
}

func cloneDeltaRecord(record DeltaRecord) DeltaRecord {
	record.Added = append([]string(nil), record.Added...)
	record.Removed = append([]string(nil), record.Removed...)
	record.Ignored = append([]string(nil), record.Ignored...)
	return record
}
