package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// RuntimeReachMerger merges static reachability with runtime hit evidence.
type RuntimeReachMerger struct {
	cfg ReachConfig
	mu  sync.Mutex
}

// NewRuntimeReachMerger builds an empty merger with the given limits.
func NewRuntimeReachMerger(cfg ReachConfig) *RuntimeReachMerger {
	return &RuntimeReachMerger{cfg: cfg}
}

// Config returns the limits the merger was built with.
func (m *RuntimeReachMerger) Config() ReachConfig {
	return m.cfg
}

// RegisterStatic records the static baseline of one symbol.
func (m *RuntimeReachMerger) RegisterStatic(symbol string, reachable bool) (StaticConclusion, error) {
	return StaticConclusion{}, errNotImplemented
}

// SubmitHit records one runtime hit of a symbol at a logical tick.
func (m *RuntimeReachMerger) SubmitHit(symbol string, tick int64) (Observation, error) {
	return Observation{}, errNotImplemented
}

// Advance moves the logical clock and settles closed windows and expired evidence.
func (m *RuntimeReachMerger) Advance(tick int64) ([]EvidenceExpiry, error) {
	return nil, errNotImplemented
}

// Merge reports the merged conclusion of one symbol.
func (m *RuntimeReachMerger) Merge(symbol string) (MergedConclusion, bool) {
	return MergedConclusion{}, false
}

// Sources audits the static and runtime sources of one symbol.
func (m *RuntimeReachMerger) Sources(symbol string) []SourceRef {
	return nil
}

// Pending lists the symbols under an open observation window.
func (m *RuntimeReachMerger) Pending() []Observation {
	return nil
}

// Snapshot exports baselines, windows, evidence and the logical clock.
func (m *RuntimeReachMerger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (m *RuntimeReachMerger) Restore(data []byte) error {
	return errNotImplemented
}
