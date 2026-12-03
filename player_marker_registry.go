package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidConfig = errors.New("invalid marker config")
	ErrInvalidTarget = errors.New("invalid target id")
	ErrInvalidSource = errors.New("invalid marker source")
	ErrInvalidKind   = errors.New("invalid marker kind")
	ErrMatchRange    = errors.New("remaining matches out of range")
	ErrTargetBlocked = errors.New("target is blocked")
	ErrBlockLimit    = errors.New("block limit reached")
	ErrMarkerLimit   = errors.New("marker limit reached")
	ErrBadSnapshot   = errors.New("malformed marker snapshot")
)

// Marker kinds.
const (
	MarkerWatch = "watch"
	MarkerAvoid = "avoid"
	MarkerBlock = "block"
)

// reasonExpired explains a target whose entries all ran out of matches.
const reasonExpired = "expired"

// MarkerConfig carries the per-kind entry limits.
type MarkerConfig struct {
	WatchLimit int
	AvoidLimit int
	BlockLimit int
}

// Marker is one entry in the player marker registry.
type Marker struct {
	TargetID         string
	Kind             string
	Source           string
	CreatedMatch     uint64
	RemainingMatches int
}

// MarkerQuota is the quota view of one marker kind.
type MarkerQuota struct {
	Kind      string
	Limit     int
	Used      int
	Remaining int
}

// MarkerExplanation explains the effective marker of one target.
type MarkerExplanation struct {
	TargetID  string
	Effective string
	Reason    string
	Entries   []Marker
}

// MatchResult reports one match advance and how many entries expired.
type MatchResult struct {
	Match   uint64
	Expired int
}

// markerEntry is the internal stored marker plus its registration order.
type markerEntry struct {
	Marker
	Seq uint64
}

// snapshotFormat is the serialized form of a registry.
type snapshotFormat struct {
	Config      MarkerConfig  `json:"config"`
	MatchNumber uint64        `json:"match_number"`
	Entries     []markerEntry `json:"entries"`
}

// PlayerMarkerRegistry owns watch, avoid and block markers together with their
// per-kind limits and match-based expiry.
type PlayerMarkerRegistry struct {
	cfg     MarkerConfig
	mu      sync.Mutex
	match   uint64
	seq     uint64
	entries map[string]map[string]*markerEntry
}

// NewPlayerMarkerRegistry builds an empty registry with the given limits.
func NewPlayerMarkerRegistry(cfg MarkerConfig) *PlayerMarkerRegistry {
	return &PlayerMarkerRegistry{
		cfg:     cfg,
		entries: make(map[string]map[string]*markerEntry),
	}
}

// Config returns the limits the registry was built with.
func (r *PlayerMarkerRegistry) Config() MarkerConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

func validConfig(cfg MarkerConfig) bool {
	return cfg.WatchLimit > 0 && cfg.AvoidLimit > 0 && cfg.BlockLimit > 0
}

func limitOf(cfg MarkerConfig, kind string) int {
	switch kind {
	case MarkerWatch:
		return cfg.WatchLimit
	case MarkerAvoid:
		return cfg.AvoidLimit
	case MarkerBlock:
		return cfg.BlockLimit
	default:
		return 0
	}
}

// Mark adds a watch or avoid marker for one target.
func (r *PlayerMarkerRegistry) Mark(targetID, kind, source string, matches int) (Marker, error) {
	target := strings.TrimSpace(targetID)
	src := strings.TrimSpace(source)

	r.mu.Lock()
	defer r.mu.Unlock()

	if !validConfig(r.cfg) {
		return Marker{}, ErrInvalidConfig
	}
	if target == "" {
		return Marker{}, ErrInvalidTarget
	}
	if src == "" {
		return Marker{}, ErrInvalidSource
	}
	if kind != MarkerWatch && kind != MarkerAvoid {
		return Marker{}, ErrInvalidKind
	}
	if matches < 0 {
		return Marker{}, ErrMatchRange
	}

	if _, blocked := r.entries[target][MarkerBlock]; blocked {
		return Marker{}, ErrTargetBlocked
	}
	if existing, ok := r.entries[target][kind]; ok {
		return existing.Marker, nil
	}

	if r.countKind(kind) >= limitOf(r.cfg, kind) {
		r.recycleEarliest(kind)
	}

	entry := r.storeEntry(target, kind, src, matches)
	return entry.Marker, nil
}

// Block replaces all other markers of one target with a block marker.
func (r *PlayerMarkerRegistry) Block(targetID, source string, matches int) (Marker, error) {
	target := strings.TrimSpace(targetID)
	src := strings.TrimSpace(source)

	r.mu.Lock()
	defer r.mu.Unlock()

	if !validConfig(r.cfg) {
		return Marker{}, ErrInvalidConfig
	}
	if target == "" {
		return Marker{}, ErrInvalidTarget
	}
	if src == "" {
		return Marker{}, ErrInvalidSource
	}
	if matches < 0 {
		return Marker{}, ErrMatchRange
	}

	if existing, ok := r.entries[target][MarkerBlock]; ok {
		return existing.Marker, nil
	}
	if r.countKind(MarkerBlock) >= r.cfg.BlockLimit {
		return Marker{}, ErrBlockLimit
	}

	delete(r.entries[target], MarkerWatch)
	delete(r.entries[target], MarkerAvoid)
	if len(r.entries[target]) == 0 {
		delete(r.entries, target)
	}

	entry := r.storeEntry(target, MarkerBlock, src, matches)
	return entry.Marker, nil
}

// Unmark removes a watch or avoid marker of one target.
func (r *PlayerMarkerRegistry) Unmark(targetID, kind string) (bool, error) {
	target := strings.TrimSpace(targetID)

	r.mu.Lock()
	defer r.mu.Unlock()

	if kind != MarkerWatch && kind != MarkerAvoid {
		return false, ErrInvalidKind
	}
	if target == "" {
		return false, nil
	}
	if _, ok := r.entries[target][kind]; !ok {
		return false, nil
	}
	delete(r.entries[target], kind)
	if len(r.entries[target]) == 0 {
		delete(r.entries, target)
	}
	return true, nil
}

// Unblock removes the block marker of one target.
func (r *PlayerMarkerRegistry) Unblock(targetID string) (bool, error) {
	target := strings.TrimSpace(targetID)

	r.mu.Lock()
	defer r.mu.Unlock()

	if target == "" {
		return false, nil
	}
	if _, ok := r.entries[target][MarkerBlock]; !ok {
		return false, nil
	}
	delete(r.entries[target], MarkerBlock)
	if len(r.entries[target]) == 0 {
		delete(r.entries, target)
	}
	return true, nil
}

// Effective returns the effective marker kind of one target.
func (r *PlayerMarkerRegistry) Effective(targetID string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.effectiveLocked(targetID)
}

func (r *PlayerMarkerRegistry) effectiveLocked(targetID string) (string, bool) {
	for _, kind := range []string{MarkerBlock, MarkerAvoid, MarkerWatch} {
		if entry, ok := r.entries[targetID][kind]; ok && entry.RemainingMatches > 0 {
			return kind, true
		}
	}
	return "", false
}

// AdvanceMatch moves to the next match and decrements remaining matches.
func (r *PlayerMarkerRegistry) AdvanceMatch() (MatchResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.match++
	expired := 0
	for _, byKind := range r.entries {
		for _, entry := range byKind {
			if entry.RemainingMatches > 0 {
				entry.RemainingMatches--
				if entry.RemainingMatches == 0 {
					expired++
				}
			}
		}
	}
	return MatchResult{Match: r.match, Expired: expired}, nil
}

// Quota returns the quota view of one marker kind.
func (r *PlayerMarkerRegistry) Quota(kind string) (MarkerQuota, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	limit := limitOf(r.cfg, kind)
	if limit == 0 {
		return MarkerQuota{}, ErrInvalidKind
	}
	used := r.countKind(kind)
	return MarkerQuota{Kind: kind, Limit: limit, Used: used, Remaining: limit - used}, nil
}

// Quotas returns all quota views in watch, avoid, block order.
func (r *PlayerMarkerRegistry) Quotas() []MarkerQuota {
	r.mu.Lock()
	defer r.mu.Unlock()

	kinds := []string{MarkerWatch, MarkerAvoid, MarkerBlock}
	quotas := make([]MarkerQuota, 0, len(kinds))
	for _, kind := range kinds {
		limit := limitOf(r.cfg, kind)
		used := r.countKind(kind)
		quotas = append(quotas, MarkerQuota{
			Kind:      kind,
			Limit:     limit,
			Used:      used,
			Remaining: limit - used,
		})
	}
	return quotas
}

// Explain returns the effective marker and entries of one target.
func (r *PlayerMarkerRegistry) Explain(targetID string) (MarkerExplanation, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	byKind, ok := r.entries[targetID]
	if !ok || len(byKind) == 0 {
		return MarkerExplanation{}, false
	}

	entries := make([]Marker, 0, len(byKind))
	for _, entry := range byKind {
		entries = append(entries, entry.Marker)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].CreatedMatch < entries[j].CreatedMatch ||
			(entries[i].CreatedMatch == entries[j].CreatedMatch &&
				registrationSeq(byKind, entries[i]) < registrationSeq(byKind, entries[j]))
	})

	effective, ok := r.effectiveLocked(targetID)
	reason := reasonExpired
	if ok {
		reason = effective
	}
	return MarkerExplanation{
		TargetID:  targetID,
		Effective: effective,
		Reason:    reason,
		Entries:   entries,
	}, true
}

func registrationSeq(byKind map[string]*markerEntry, marker Marker) uint64 {
	if entry, ok := byKind[marker.Kind]; ok {
		return entry.Seq
	}
	return 0
}

// MarkerOf returns one marker entry of a target and kind.
func (r *PlayerMarkerRegistry) MarkerOf(targetID, kind string) (Marker, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.entries[targetID][kind]
	if !ok {
		return Marker{}, false
	}
	return entry.Marker, true
}

// MatchNumber returns the current match number.
func (r *PlayerMarkerRegistry) MatchNumber() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.match
}

// Snapshot exports the config, match number and all entries.
func (r *PlayerMarkerRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entries := make([]markerEntry, 0)
	for _, byKind := range r.entries {
		for _, entry := range byKind {
			entries = append(entries, *entry)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Seq < entries[j].Seq })

	return json.Marshal(snapshotFormat{
		Config:      r.cfg,
		MatchNumber: r.match,
		Entries:     entries,
	})
}

// Restore loads a snapshot atomically.
func (r *PlayerMarkerRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFormat
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validConfig(snapshot.Config) {
		return ErrBadSnapshot
	}

	entries := make(map[string]map[string]*markerEntry)
	var maxSeq uint64
	for i := range snapshot.Entries {
		stored := snapshot.Entries[i]
		switch stored.Kind {
		case MarkerWatch, MarkerAvoid, MarkerBlock:
		default:
			return ErrBadSnapshot
		}
		if strings.TrimSpace(stored.TargetID) == "" || strings.TrimSpace(stored.Source) == "" {
			return ErrBadSnapshot
		}
		if stored.RemainingMatches < 0 {
			return ErrBadSnapshot
		}
		if stored.CreatedMatch > snapshot.MatchNumber {
			return ErrBadSnapshot
		}
		if stored.Seq == 0 {
			return ErrBadSnapshot
		}
		if stored.Seq > maxSeq {
			maxSeq = stored.Seq
		}
		if _, dup := entries[stored.TargetID][stored.Kind]; dup {
			return ErrBadSnapshot
		}
		if entries[stored.TargetID] == nil {
			entries[stored.TargetID] = make(map[string]*markerEntry)
		}
		entry := stored
		entries[stored.TargetID][stored.Kind] = &entry
	}
	for _, byKind := range entries {
		if _, hasBlock := byKind[MarkerBlock]; hasBlock {
			if _, hasWatch := byKind[MarkerWatch]; hasWatch {
				return ErrBadSnapshot
			}
			if _, hasAvoid := byKind[MarkerAvoid]; hasAvoid {
				return ErrBadSnapshot
			}
		}
	}
	for _, kind := range []string{MarkerWatch, MarkerAvoid, MarkerBlock} {
		if countEntries(entries, kind) > limitOf(snapshot.Config, kind) {
			return ErrBadSnapshot
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = snapshot.Config
	r.match = snapshot.MatchNumber
	r.seq = maxSeq
	r.entries = entries
	return nil
}

func countEntries(entries map[string]map[string]*markerEntry, kind string) int {
	total := 0
	for _, byKind := range entries {
		if _, ok := byKind[kind]; ok {
			total++
		}
	}
	return total
}

func (r *PlayerMarkerRegistry) storeEntry(target, kind, source string, matches int) *markerEntry {
	r.seq++
	entry := &markerEntry{
		Marker: Marker{
			TargetID:         target,
			Kind:             kind,
			Source:           source,
			CreatedMatch:     r.match,
			RemainingMatches: matches,
		},
		Seq: r.seq,
	}
	if r.entries[target] == nil {
		r.entries[target] = make(map[string]*markerEntry)
	}
	r.entries[target][kind] = entry
	return entry
}

func (r *PlayerMarkerRegistry) countKind(kind string) int {
	return countEntries(r.entries, kind)
}

// recycleEarliest removes the earliest-registered non-block entry of the given
// watch/avoid kind to free one slot.
func (r *PlayerMarkerRegistry) recycleEarliest(kind string) {
	var victim *markerEntry
	for _, byKind := range r.entries {
		entry, ok := byKind[kind]
		if !ok {
			continue
		}
		if victim == nil || entry.CreatedMatch < victim.CreatedMatch ||
			(entry.CreatedMatch == victim.CreatedMatch && entry.Seq < victim.Seq) {
			victim = entry
		}
	}
	if victim == nil {
		return
	}
	delete(r.entries[victim.TargetID], kind)
	if len(r.entries[victim.TargetID]) == 0 {
		delete(r.entries, victim.TargetID)
	}
}
