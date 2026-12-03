// Package task models a rate decision journal: every decision is bound to a
// window sequence and a pinned configuration revision, can be replayed from
// its recorded input, and sealed windows reject further appends.
package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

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

const snapshotVersion = 1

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

type journalWindow struct {
	windowSeq uint64
	revision  Revision
	used      map[string]int
	decisions int
	allowed   int
	blocked   int
	sealed    bool
}

type snapshotWindow struct {
	WindowSeq  uint64         `json:"WindowSeq"`
	RevisionID string         `json:"RevisionID"`
	Limit      int            `json:"Limit"`
	Used       map[string]int `json:"Used"`
	Decisions  int            `json:"Decisions"`
	Allowed    int            `json:"Allowed"`
	Blocked    int            `json:"Blocked"`
	Sealed     bool           `json:"Sealed"`
}

type journalSnapshot struct {
	Version   int              `json:"Version"`
	Revisions []Revision       `json:"Revisions"`
	Windows   []snapshotWindow `json:"Windows"`
	Decisions []Decision       `json:"Decisions"`
	NextSeq   uint64           `json:"NextSeq"`
}

// RateDecisionJournal owns windows, pinned revisions and decision records.
type RateDecisionJournal struct {
	cfg RateJournalConfig
	mu  sync.Mutex

	revisions    []Revision
	revisionByID map[string]Revision
	windows      map[uint64]*journalWindow
	latestWindow uint64
	hasWindow    bool
	decisions    []Decision
	decisionByID map[uint64]Decision
	bySubject    map[string][]uint64
	nextSeq      uint64
}

// NewRateDecisionJournal builds an empty journal with the given limits.
func NewRateDecisionJournal(cfg RateJournalConfig) *RateDecisionJournal {
	j := &RateDecisionJournal{
		cfg:          cfg,
		revisions:    make([]Revision, 0, 1),
		revisionByID: make(map[string]Revision),
		windows:      make(map[uint64]*journalWindow),
		decisionByID: make(map[uint64]Decision),
		bySubject:    make(map[string][]uint64),
		nextSeq:      1,
	}
	j.addDefaultRevisionLocked()
	return j
}

// Config returns the limits the journal was built with.
func (j *RateDecisionJournal) Config() RateJournalConfig {
	return j.cfg
}

// PinRevision registers one revision; it applies to windows opened afterwards.
func (j *RateDecisionJournal) PinRevision(revisionID string, limit int) (Revision, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if revisionID == "" || limit <= 0 {
		return Revision{}, ErrInvalidRevision
	}
	if _, exists := j.revisionByID[revisionID]; exists {
		return Revision{}, ErrRevisionExists
	}
	pinned := len(j.revisions) - 1
	if pinned < 0 {
		pinned = 0
	}
	if pinned >= j.cfg.MaxRevisions {
		return Revision{}, ErrRevisionLimit
	}

	revision := Revision{
		ID:    revisionID,
		Limit: limit,
		Seq:   j.revisions[len(j.revisions)-1].Seq + 1,
	}
	j.revisions = append(j.revisions, revision)
	j.revisionByID[revision.ID] = revision
	return revision, nil
}

// CurrentRevision returns the latest pinned revision or the default one.
func (j *RateDecisionJournal) CurrentRevision() Revision {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.currentRevisionLocked()
}

// Evaluate records one rate decision for the window that contains tick.
func (j *RateDecisionJournal) Evaluate(subject string, tick int64) (Decision, error) {
	if subject == "" {
		return Decision{}, ErrInvalidSubject
	}
	if tick < 0 {
		return Decision{}, ErrInvalidTick
	}
	if j.cfg.WindowTicks <= 0 {
		return Decision{}, ErrInvalidConfig
	}

	windowSeq := uint64(tick / j.cfg.WindowTicks)

	j.mu.Lock()
	defer j.mu.Unlock()

	window, exists := j.windows[windowSeq]
	if exists {
		if window.sealed || windowSeq != j.latestWindow {
			return Decision{}, ErrWindowSealed
		}
	} else if j.hasWindow && windowSeq <= j.latestWindow {
		return Decision{}, ErrWindowSealed
	}

	if len(j.decisions) >= j.cfg.MaxRecords {
		return Decision{}, ErrRecordLimit
	}

	if exists {
		if _, known := window.used[subject]; !known && len(window.used) >= j.cfg.MaxSubjects {
			return Decision{}, ErrSubjectLimit
		}
	} else if j.cfg.MaxSubjects <= 0 {
		return Decision{}, ErrSubjectLimit
	}

	if !exists {
		if j.hasWindow {
			if current := j.windows[j.latestWindow]; current != nil {
				current.sealed = true
			}
		}
		revision := j.currentRevisionLocked()
		window = &journalWindow{
			windowSeq: windowSeq,
			revision:  revision,
			used:      make(map[string]int),
		}
		j.windows[windowSeq] = window
		j.latestWindow = windowSeq
		j.hasWindow = true
	}

	usedBefore := window.used[subject]
	allowed := usedBefore < window.revision.Limit
	usedAfter := usedBefore
	if allowed {
		usedAfter++
	}
	window.used[subject] = usedAfter

	decision := Decision{
		Seq:        j.nextSeq,
		Subject:    subject,
		Tick:       tick,
		WindowSeq:  windowSeq,
		RevisionID: window.revision.ID,
		Limit:      window.revision.Limit,
		UsedBefore: usedBefore,
		UsedAfter:  usedAfter,
		Allowed:    allowed,
	}

	j.nextSeq++
	j.decisions = append(j.decisions, decision)
	j.decisionByID[decision.Seq] = decision
	j.bySubject[subject] = append(j.bySubject[subject], decision.Seq)
	window.decisions++
	if allowed {
		window.allowed++
	} else {
		window.blocked++
	}
	return decision, nil
}

// SealWindow seals the currently open window.
func (j *RateDecisionJournal) SealWindow() (WindowSummary, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if !j.hasWindow {
		return WindowSummary{}, ErrNoOpenWindow
	}
	window := j.windows[j.latestWindow]
	if window == nil {
		return WindowSummary{}, ErrNoOpenWindow
	}
	if window.sealed {
		return WindowSummary{}, ErrWindowSealed
	}
	window.sealed = true
	return window.summary(), nil
}

// Replay recomputes one recorded decision from its stored input.
func (j *RateDecisionJournal) Replay(seq uint64) (ReplayResult, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	decision, ok := j.decisionByID[seq]
	if !ok {
		return ReplayResult{}, ErrDecisionNotFound
	}
	replayed := decision.UsedBefore < decision.Limit
	return ReplayResult{
		Seq:             decision.Seq,
		WindowSeq:       decision.WindowSeq,
		RevisionID:      decision.RevisionID,
		Limit:           decision.Limit,
		UsedBefore:      decision.UsedBefore,
		RecordedAllowed: decision.Allowed,
		ReplayedAllowed: replayed,
		Consistent:      replayed == decision.Allowed,
	}, nil
}

// Explain returns the revision provenance and consistency of one decision.
func (j *RateDecisionJournal) Explain(seq uint64) (Explanation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	decision, ok := j.decisionByID[seq]
	if !ok {
		return Explanation{}, ErrDecisionNotFound
	}
	replayed := decision.UsedBefore < decision.Limit
	consistent := replayed == decision.Allowed
	cause := ""
	if !consistent {
		cause = fmt.Sprintf("recorded allowed=%t but replay of revision %s (limit=%d, usedBefore=%d) allowed=%t",
			decision.Allowed, decision.RevisionID, decision.Limit, decision.UsedBefore, replayed)
	}
	sealed := false
	if window := j.windows[decision.WindowSeq]; window != nil {
		sealed = window.sealed
	}
	return Explanation{
		Seq:        decision.Seq,
		WindowSeq:  decision.WindowSeq,
		RevisionID: decision.RevisionID,
		Limit:      decision.Limit,
		UsedBefore: decision.UsedBefore,
		UsedAfter:  decision.UsedAfter,
		Allowed:    decision.Allowed,
		Consistent: consistent,
		Cause:      cause,
		Sealed:     sealed,
	}, nil
}

// Decision returns one recorded decision.
func (j *RateDecisionJournal) Decision(seq uint64) (Decision, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	decision, ok := j.decisionByID[seq]
	return decision, ok
}

// DecisionsBySubject lists one subject's decisions ordered by sequence.
func (j *RateDecisionJournal) DecisionsBySubject(subject string) []Decision {
	j.mu.Lock()
	defer j.mu.Unlock()

	seqs := j.bySubject[subject]
	if len(seqs) == 0 {
		return nil
	}
	decisions := make([]Decision, 0, len(seqs))
	for _, seq := range seqs {
		decisions = append(decisions, j.decisionByID[seq])
	}
	return decisions
}

// WindowSummaryOf returns one window summary.
func (j *RateDecisionJournal) WindowSummaryOf(windowSeq uint64) (WindowSummary, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	window, ok := j.windows[windowSeq]
	if !ok {
		return WindowSummary{}, false
	}
	return window.summary(), true
}

// RevisionOf returns the revision pinned for one window.
func (j *RateDecisionJournal) RevisionOf(windowSeq uint64) (Revision, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	window, ok := j.windows[windowSeq]
	if !ok {
		return Revision{}, false
	}
	return window.revision, true
}

// Snapshot exports revisions, windows, decisions and counters.
func (j *RateDecisionJournal) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	revisions := append([]Revision(nil), j.revisions...)
	sort.Slice(revisions, func(i, k int) bool { return revisions[i].Seq < revisions[k].Seq })

	windowSeqs := make([]uint64, 0, len(j.windows))
	for seq := range j.windows {
		windowSeqs = append(windowSeqs, seq)
	}
	sort.Slice(windowSeqs, func(i, k int) bool { return windowSeqs[i] < windowSeqs[k] })

	windows := make([]snapshotWindow, 0, len(windowSeqs))
	for _, seq := range windowSeqs {
		window := j.windows[seq]
		windows = append(windows, snapshotWindow{
			WindowSeq:  window.windowSeq,
			RevisionID: window.revision.ID,
			Limit:      window.revision.Limit,
			Used:       cloneUsed(window.used),
			Decisions:  window.decisions,
			Allowed:    window.allowed,
			Blocked:    window.blocked,
			Sealed:     window.sealed,
		})
	}

	decisions := append([]Decision(nil), j.decisions...)
	snapshot := journalSnapshot{
		Version:   snapshotVersion,
		Revisions: revisions,
		Windows:   windows,
		Decisions: decisions,
		NextSeq:   j.nextSeq,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot; sealed windows stay sealed and are not recounted.
func (j *RateDecisionJournal) Restore(data []byte) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	var snapshot journalSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	revisions, revisionByID, err := restoreRevisions(snapshot.Revisions)
	if err != nil {
		return err
	}

	windows, latestWindow, hasWindow, err := restoreWindows(snapshot.Windows, revisionByID)
	if err != nil {
		return err
	}
	if len(snapshot.Windows) > 0 {
		openFound := false
		for seq, window := range windows {
			if !window.sealed {
				if seq != latestWindow || openFound {
					return ErrBadSnapshot
				}
				openFound = true
			}
		}
	}

	decisions := append([]Decision(nil), snapshot.Decisions...)
	for index := range decisions {
		if index > 0 && decisions[index].Seq <= decisions[index-1].Seq {
			return ErrBadSnapshot
		}
		decision := &decisions[index]
		if decision.Seq == 0 || decision.Subject == "" || decision.Tick < 0 || j.cfg.WindowTicks <= 0 {
			return ErrBadSnapshot
		}
		calculatedWindow := uint64(decision.Tick / j.cfg.WindowTicks)
		if decision.WindowSeq != calculatedWindow {
			return ErrBadSnapshot
		}
		window, ok := windows[decision.WindowSeq]
		if !ok || decision.RevisionID != window.revision.ID || decision.Limit != window.revision.Limit {
			return ErrBadSnapshot
		}
		if decision.UsedBefore < 0 || decision.UsedAfter < 0 {
			return ErrBadSnapshot
		}
		usedAfter := decision.UsedBefore
		if decision.Allowed {
			usedAfter++
		}
		if decision.UsedAfter != usedAfter {
			return ErrBadSnapshot
		}

		window.decisions++
		if decision.Allowed {
			window.allowed++
		} else {
			window.blocked++
		}
	}

	for _, window := range windows {
		if window.decisions == 0 {
			return ErrBadSnapshot
		}
	}

	var lastSeq uint64
	if len(decisions) > 0 {
		lastSeq = decisions[len(decisions)-1].Seq
	}
	if snapshot.NextSeq == 0 || snapshot.NextSeq <= lastSeq {
		return ErrBadSnapshot
	}

	decisionByID := make(map[uint64]Decision, len(decisions))
	bySubject := make(map[string][]uint64)
	for _, decision := range decisions {
		decisionByID[decision.Seq] = decision
		bySubject[decision.Subject] = append(bySubject[decision.Subject], decision.Seq)
	}

	j.revisions = revisions
	j.revisionByID = revisionByID
	j.windows = windows
	j.latestWindow = latestWindow
	j.hasWindow = hasWindow
	j.decisions = decisions
	j.decisionByID = decisionByID
	j.bySubject = bySubject
	j.nextSeq = snapshot.NextSeq
	return nil
}

func (j *RateDecisionJournal) addDefaultRevisionLocked() {
	revision := Revision{
		ID:    DefaultRevisionID,
		Limit: j.cfg.DefaultLimit,
		Seq:   0,
	}
	j.revisions = append(j.revisions, revision)
	j.revisionByID[revision.ID] = revision
}

func (j *RateDecisionJournal) currentRevisionLocked() Revision {
	if len(j.revisions) == 0 {
		return Revision{ID: DefaultRevisionID, Limit: j.cfg.DefaultLimit, Seq: 0}
	}
	return j.revisions[len(j.revisions)-1]
}

func (w *journalWindow) summary() WindowSummary {
	return WindowSummary{
		WindowSeq:  w.windowSeq,
		RevisionID: w.revision.ID,
		Limit:      w.revision.Limit,
		Used:       cloneUsed(w.used),
		Decisions:  w.decisions,
		Allowed:    w.allowed,
		Blocked:    w.blocked,
		Sealed:     w.sealed,
	}
}

func cloneUsed(used map[string]int) map[string]int {
	clone := make(map[string]int, len(used))
	for subject, count := range used {
		clone[subject] = count
	}
	return clone
}

func restoreRevisions(snapshot []Revision) ([]Revision, map[string]Revision, error) {
	if len(snapshot) == 0 {
		return nil, nil, ErrBadSnapshot
	}
	revisions := append([]Revision(nil), snapshot...)
	sort.Slice(revisions, func(i, k int) bool { return revisions[i].Seq < revisions[k].Seq })

	revisionByID := make(map[string]Revision, len(revisions))
	for index, revision := range revisions {
		if revision.ID == "" || revision.Seq != uint64(index) {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := revisionByID[revision.ID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		if index == 0 && revision.ID != DefaultRevisionID {
			return nil, nil, ErrBadSnapshot
		}
		if index > 0 && revision.Limit <= 0 {
			return nil, nil, ErrBadSnapshot
		}
		revisionByID[revision.ID] = revision
	}
	return revisions, revisionByID, nil
}

func restoreWindows(snapshot []snapshotWindow, revisionByID map[string]Revision) (map[uint64]*journalWindow, uint64, bool, error) {
	windows := make(map[uint64]*journalWindow, len(snapshot))
	var latest uint64
	hasWindow := false
	for _, item := range snapshot {
		if _, exists := windows[item.WindowSeq]; exists {
			return nil, 0, false, ErrBadSnapshot
		}
		revision, exists := revisionByID[item.RevisionID]
		if !exists || item.Limit != revision.Limit {
			return nil, 0, false, ErrBadSnapshot
		}
		used := make(map[string]int, len(item.Used))
		for subject, count := range item.Used {
			if subject == "" || count < 0 {
				return nil, 0, false, ErrBadSnapshot
			}
			used[subject] = count
		}
		windows[item.WindowSeq] = &journalWindow{
			windowSeq: item.WindowSeq,
			revision:  revision,
			used:      used,
			sealed:    item.Sealed,
		}
		if !hasWindow || item.WindowSeq > latest {
			latest = item.WindowSeq
			hasWindow = true
		}
	}
	return windows, latest, hasWindow, nil
}
