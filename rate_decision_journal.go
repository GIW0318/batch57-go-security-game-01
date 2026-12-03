// Package task models a rate decision journal: every decision is bound to a
// window sequence and a pinned configuration revision, can be replayed from
// its recorded input, and sealed windows reject further appends.
package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned by RateDecisionJournal.
var (
	ErrInvalidConfig    = errors.New("invalid journal configuration")
	ErrInvalidSubject   = errors.New("invalid subject")
	ErrInvalidTick      = errors.New("invalid tick")
	ErrInvalidRevision  = errors.New("invalid revision")
	ErrRevisionExists   = errors.New("revision already pinned")
	ErrRevisionLimit    = errors.New("revision limit reached")
	ErrWindowSealed     = errors.New("window already sealed")
	ErrNoOpenWindow     = errors.New("no open window")
	ErrDecisionNotFound = errors.New("decision not found")
	ErrRecordLimit      = errors.New("decision record limit reached")
	ErrSubjectLimit     = errors.New("window subject limit reached")
	ErrBadSnapshot      = errors.New("malformed journal snapshot")
)

// DefaultRevisionID is the revision used until another one is pinned.
const DefaultRevisionID = "rev-default"

// RateJournalConfig carries the hard limits of the module.
type RateJournalConfig struct {
	WindowTicks  int64
	DefaultLimit int
	MaxSubjects  int
	MaxRecords   int
	MaxRevisions int
}

// Revision is one pinned rate limit revision.
type Revision struct {
	ID    string
	Limit int
	Seq   uint64
}

// WindowSummary reports one window and its pinned revision.
type WindowSummary struct {
	WindowSeq  uint64
	RevisionID string
	Limit      int
	Used       map[string]int
	Decisions  int
	Allowed    int
	Blocked    int
	Sealed     bool
}

// Decision is one recorded rate decision.
type Decision struct {
	Seq        uint64
	Subject    string
	Tick       int64
	WindowSeq  uint64
	RevisionID string
	Limit      int
	UsedBefore int
	UsedAfter  int
	Allowed    bool
}

// ReplayResult reports a recomputation of one recorded decision.
type ReplayResult struct {
	Seq             uint64
	WindowSeq       uint64
	RevisionID      string
	Limit           int
	UsedBefore      int
	RecordedAllowed bool
	ReplayedAllowed bool
	Consistent      bool
}

// Explanation reports why one decision was allowed or blocked.
type Explanation struct {
	Seq        uint64
	WindowSeq  uint64
	RevisionID string
	Limit      int
	UsedBefore int
	UsedAfter  int
	Allowed    bool
	Consistent bool
	Cause      string
	Sealed     bool
}

// RateDecisionJournal owns windows, pinned revisions and decision records.
type RateDecisionJournal struct {
	cfg RateJournalConfig
	mu  sync.Mutex
}

// NewRateDecisionJournal builds an empty journal with the given limits.
func NewRateDecisionJournal(cfg RateJournalConfig) *RateDecisionJournal {
	return &RateDecisionJournal{cfg: cfg}
}

// Config returns the limits the journal was built with.
func (j *RateDecisionJournal) Config() RateJournalConfig {
	return j.cfg
}

// PinRevision registers one revision; it applies to windows opened afterwards.
func (j *RateDecisionJournal) PinRevision(revisionID string, limit int) (Revision, error) {
	return Revision{}, errNotImplemented
}

// CurrentRevision returns the latest pinned revision or the default one.
func (j *RateDecisionJournal) CurrentRevision() Revision {
	return Revision{}
}

// Evaluate records one rate decision for the window that contains tick.
func (j *RateDecisionJournal) Evaluate(subject string, tick int64) (Decision, error) {
	return Decision{}, errNotImplemented
}

// SealWindow seals the currently open window.
func (j *RateDecisionJournal) SealWindow() (WindowSummary, error) {
	return WindowSummary{}, errNotImplemented
}

// Replay recomputes one recorded decision from its stored input.
func (j *RateDecisionJournal) Replay(seq uint64) (ReplayResult, error) {
	return ReplayResult{}, errNotImplemented
}

// Explain returns the revision provenance and consistency of one decision.
func (j *RateDecisionJournal) Explain(seq uint64) (Explanation, error) {
	return Explanation{}, errNotImplemented
}

// Decision returns one recorded decision.
func (j *RateDecisionJournal) Decision(seq uint64) (Decision, bool) {
	return Decision{}, false
}

// DecisionsBySubject lists one subject's decisions ordered by sequence.
func (j *RateDecisionJournal) DecisionsBySubject(subject string) []Decision {
	return nil
}

// WindowSummaryOf returns one window summary.
func (j *RateDecisionJournal) WindowSummaryOf(windowSeq uint64) (WindowSummary, bool) {
	return WindowSummary{}, false
}

// RevisionOf returns the revision pinned for one window.
func (j *RateDecisionJournal) RevisionOf(windowSeq uint64) (Revision, bool) {
	return Revision{}, false
}

// Snapshot exports revisions, windows, decisions and counters.
func (j *RateDecisionJournal) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot; sealed windows stay sealed and are not recounted.
func (j *RateDecisionJournal) Restore(data []byte) error {
	return errNotImplemented
}
