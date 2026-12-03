package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks behaviour that the package does not provide yet.
var errNotImplemented = errors.New("not implemented")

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
}

// NewCrlDeltaMerger builds an empty merger with the given limits.
func NewCrlDeltaMerger(cfg MergerConfig) *CrlDeltaMerger {
	return &CrlDeltaMerger{cfg: cfg}
}

// Config returns the limits the merger was built with.
func (m *CrlDeltaMerger) Config() MergerConfig {
	return m.cfg
}

// LoadBase installs the first complete revocation list.
func (m *CrlDeltaMerger) LoadBase(base RevocationBase) (BaseState, error) {
	return BaseState{}, errNotImplemented
}

// ReplaceBase installs a new base generation and drops the whole delta chain.
func (m *CrlDeltaMerger) ReplaceBase(base RevocationBase) (BaseState, error) {
	return BaseState{}, errNotImplemented
}

// SubmitDelta validates the base number and the chain position, then applies the delta.
func (m *CrlDeltaMerger) SubmitDelta(delta RevocationDelta) (DeltaResult, error) {
	return DeltaResult{}, errNotImplemented
}

// Revoked reports whether one certificate entry is currently revoked.
func (m *CrlDeltaMerger) Revoked(certID string) (bool, error) {
	return false, errNotImplemented
}

// DeltaChain lists the applied deltas in chain order.
func (m *CrlDeltaMerger) DeltaChain() []DeltaRecord {
	return nil
}

// RequiresFull reports whether a complete list is required before merging again.
func (m *CrlDeltaMerger) RequiresFull() bool {
	return false
}

// RequestFull asks for a complete revocation list and returns the pending request.
func (m *CrlDeltaMerger) RequestFull(reason string) (FullRefresh, error) {
	return FullRefresh{}, errNotImplemented
}

// EntryCount returns the number of currently revoked entries.
func (m *CrlDeltaMerger) EntryCount() int {
	return 0
}

// BaseStateOf returns the current base summary.
func (m *CrlDeltaMerger) BaseStateOf() (BaseState, bool) {
	return BaseState{}, false
}

// Trace lists audit events in append order.
func (m *CrlDeltaMerger) Trace() []MergeEvent {
	return nil
}

// Snapshot exports the base, the revoked set, the delta chain and the audit trace.
func (m *CrlDeltaMerger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole merger state from a snapshot atomically.
func (m *CrlDeltaMerger) Restore(data []byte) error {
	return errNotImplemented
}
