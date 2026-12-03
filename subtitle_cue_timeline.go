package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Errors reported by the subtitle timeline.
var (
	ErrInvalidCue    = errors.New("invalid cue")
	ErrCueExists     = errors.New("cue already exists")
	ErrCueNotFound   = errors.New("cue not found")
	ErrInvalidTrack  = errors.New("invalid track")
	ErrInvalidOffset = errors.New("invalid offset")
	ErrInvalidLimits = errors.New("invalid track limits")
	ErrPublished     = errors.New("timeline already published")
	ErrNotPublished  = errors.New("timeline not published")
	ErrBadSnapshot   = errors.New("malformed timeline snapshot")
)

// Cue states.
const (
	CueDraft     = "draft"
	CueScheduled = "scheduled"
	CueMerged    = "merged"
	CueDropped   = "dropped"
)

// Drop and placement reasons.
const (
	ReasonScheduled  = "scheduled"
	ReasonMerged     = "merged"
	ReasonTrackLimit = "track_limit"
	ReasonMinDwell   = "min_dwell"
	ReasonPushedPast = "pushed_past_end"
)

const (
	snapshotFormat  = "gsb/subtitle-cue-timeline"
	snapshotVersion = 1
	maxTickValue    = ^uint64(0)
)

// TimelineConfig carries the dwell and track limits of the timeline.
type TimelineConfig struct {
	TicksPerChar  uint64
	MinDwellTicks uint64
	MaxTracks     int
}

// Limits carries the simultaneous display limit of one track.
type Limits struct {
	MaxPerTrack int
}

// Cue is one subtitle entry as it was added to the timeline.
type Cue struct {
	ID        string
	Track     int
	StartTick uint64
	EndTick   uint64
	Priority  int
	Text      string
	State     string
}

// ResolvedCue is one visible subtitle span after resolution.
type ResolvedCue struct {
	ID        string
	Track     int
	StartTick uint64
	EndTick   uint64
	Priority  int
}

// Decision explains what happened to one cue during resolution.
type Decision struct {
	CueID      string
	State      string
	Reason     string
	StartTick  uint64
	EndTick    uint64
	MergedInto string
}

// SubtitleCueTimeline owns entries, the global offset and the resolved spans.
type SubtitleCueTimeline struct {
	cfg TimelineConfig
	mu  sync.RWMutex

	limits      Limits
	offset      int64
	breakpoints []uint64
	cues        map[string]*Cue
	cueOrder    []string
	published   bool
	resolved    []ResolvedCue
	decisions   map[string]Decision
}

type mergeHead struct {
	cue *Cue
	end uint64
}

type cuePiece struct {
	id       string
	originID string
	seq      int
	track    int
	start    uint64
	end      uint64
	priority int
	minDwell uint64
	state    string
	reason   string
}

type pieceKey struct {
	origin string
	seq    int
}

type timelineSnapshot struct {
	Format      string         `json:"format"`
	Version     int            `json:"version"`
	Config      TimelineConfig `json:"config"`
	Limits      Limits         `json:"limits"`
	Offset      int64          `json:"offset"`
	Breakpoints []uint64       `json:"breakpoints"`
	Cues        []Cue          `json:"cues"`
	Published   bool           `json:"published"`
	Resolved    []ResolvedCue  `json:"resolved"`
	Decisions   []Decision     `json:"decisions"`
}

// NewSubtitleCueTimeline builds an empty timeline with the given limits.
func NewSubtitleCueTimeline(cfg TimelineConfig) *SubtitleCueTimeline {
	return &SubtitleCueTimeline{
		cfg:       cfg,
		limits:    Limits{MaxPerTrack: 1},
		cues:      make(map[string]*Cue),
		decisions: make(map[string]Decision),
	}
}

// Config returns the dwell and track limits the timeline was built with.
func (t *SubtitleCueTimeline) Config() TimelineConfig {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cfg
}

// Limits returns the current simultaneous display limit.
func (t *SubtitleCueTimeline) Limits() Limits {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.limits
}

// AddCue appends one subtitle entry to the draft timeline.
func (t *SubtitleCueTimeline) AddCue(cueID string, track int, start, end uint64, priority int, text string) (Cue, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.published {
		return Cue{}, ErrPublished
	}
	if track < 0 || track >= t.cfg.MaxTracks {
		return Cue{}, ErrInvalidTrack
	}
	if strings.TrimSpace(cueID) == "" || end < start {
		return Cue{}, ErrInvalidCue
	}
	if _, ok := t.cues[cueID]; ok {
		return Cue{}, ErrCueExists
	}

	t.invalidateLocked()
	cue := &Cue{
		ID:        cueID,
		Track:     track,
		StartTick: start,
		EndTick:   end,
		Priority:  priority,
		Text:      text,
		State:     CueDraft,
	}
	t.cues[cueID] = cue
	t.cueOrder = append(t.cueOrder, cueID)
	return *cue, nil
}

// SetOffset shifts every cue by the given number of ticks before resolution.
func (t *SubtitleCueTimeline) SetOffset(offset int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if offset < 0 {
		return ErrInvalidOffset
	}
	if t.published {
		return ErrPublished
	}
	t.offset = offset
	t.invalidateLocked()
	return nil
}

// SetBreakpoints replaces the breakpoints a shifted cue may not cross.
func (t *SubtitleCueTimeline) SetBreakpoints(points []uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.published {
		return ErrPublished
	}
	t.breakpoints = normalizeBreakpoints(points)
	t.invalidateLocked()
	return nil
}

// SetLimits replaces the simultaneous display limit per track.
func (t *SubtitleCueTimeline) SetLimits(limits Limits) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if limits.MaxPerTrack <= 0 {
		return ErrInvalidLimits
	}
	if t.published {
		return ErrPublished
	}
	t.limits = limits
	t.invalidateLocked()
	return nil
}

// Resolve applies the offset, merges, splits and orders every cue.
func (t *SubtitleCueTimeline) Resolve() ([]ResolvedCue, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.published {
		return cloneResolved(t.resolved), nil
	}
	resolved, decisions := t.resolveLocked()
	t.resolved = cloneResolved(resolved)
	t.decisions = decisions
	return cloneResolved(resolved), nil
}

// Publish freezes the resolved timeline and returns the visible spans.
func (t *SubtitleCueTimeline) Publish() ([]ResolvedCue, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.published {
		return cloneResolved(t.resolved), nil
	}
	resolved, decisions := t.resolveLocked()
	t.resolved = cloneResolved(resolved)
	t.decisions = decisions
	t.published = true
	return cloneResolved(t.resolved), nil
}

// AtTick lists the visible spans at one tick of the published timeline.
func (t *SubtitleCueTimeline) AtTick(tick uint64) ([]ResolvedCue, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if !t.published {
		return nil, ErrNotPublished
	}
	visible := make([]ResolvedCue, 0)
	for _, span := range t.resolved {
		if span.StartTick <= tick && tick < span.EndTick {
			visible = append(visible, span)
		}
	}
	sort.Slice(visible, func(i, j int) bool {
		if visible[i].Track != visible[j].Track {
			return visible[i].Track < visible[j].Track
		}
		if visible[i].StartTick != visible[j].StartTick {
			return visible[i].StartTick < visible[j].StartTick
		}
		if visible[i].ID != visible[j].ID {
			return visible[i].ID < visible[j].ID
		}
		if visible[i].EndTick != visible[j].EndTick {
			return visible[i].EndTick < visible[j].EndTick
		}
		return visible[i].Priority < visible[j].Priority
	})
	return visible, nil
}

// Explain returns the resolution decision of one cue.
func (t *SubtitleCueTimeline) Explain(cueID string) (Decision, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if decision, ok := t.decisions[cueID]; ok {
		return decision, true
	}
	cue, ok := t.cues[cueID]
	if !ok {
		return Decision{}, false
	}
	return Decision{
		CueID:     cue.ID,
		State:     cue.State,
		StartTick: cue.StartTick,
		EndTick:   cue.EndTick,
	}, true
}

// CueOf returns one cue as it was added.
func (t *SubtitleCueTimeline) CueOf(cueID string) (Cue, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	cue, ok := t.cues[cueID]
	if !ok {
		return Cue{}, false
	}
	return *cue, true
}

// Snapshot exports cues, offset, breakpoints and the published spans as JSON.
func (t *SubtitleCueTimeline) Snapshot() ([]byte, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	snap := timelineSnapshot{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      t.cfg,
		Limits:      t.limits,
		Offset:      t.offset,
		Breakpoints: append([]uint64(nil), t.breakpoints...),
		Cues:        make([]Cue, 0, len(t.cueOrder)),
		Published:   t.published,
		Resolved:    cloneResolved(t.resolved),
		Decisions:   make([]Decision, 0, len(t.decisions)),
	}
	for _, id := range t.cueOrder {
		if cue, ok := t.cues[id]; ok {
			snap.Cues = append(snap.Cues, *cue)
		}
	}
	for _, decision := range t.decisions {
		snap.Decisions = append(snap.Decisions, decision)
	}
	sort.Slice(snap.Decisions, func(i, j int) bool {
		return snap.Decisions[i].CueID < snap.Decisions[j].CueID
	})
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore loads a snapshot after validating cue identity and track bounds.
func (t *SubtitleCueTimeline) Restore(data []byte) error {
	state, err := decodeTimelineSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.cfg = state.cfg
	t.limits = state.limits
	t.offset = state.offset
	t.breakpoints = state.breakpoints
	t.cues = state.cues
	t.cueOrder = state.cueOrder
	t.published = state.published
	t.resolved = state.resolved
	t.decisions = state.decisions
	return nil
}

type decodedTimeline struct {
	cfg         TimelineConfig
	limits      Limits
	offset      int64
	breakpoints []uint64
	cues        map[string]*Cue
	cueOrder    []string
	published   bool
	resolved    []ResolvedCue
	decisions   map[string]Decision
}

func decodeTimelineSnapshot(data []byte) (*decodedTimeline, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snap timelineSnapshot
	if err := decoder.Decode(&snap); err != nil {
		return nil, ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	if snap.Format != snapshotFormat || snap.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if snap.Limits.MaxPerTrack <= 0 || snap.Offset < 0 {
		return nil, ErrBadSnapshot
	}
	if !strictlyIncreasing(snap.Breakpoints) {
		return nil, ErrBadSnapshot
	}

	state := &decodedTimeline{
		cfg:         snap.Config,
		limits:      snap.Limits,
		offset:      snap.Offset,
		breakpoints: append([]uint64(nil), snap.Breakpoints...),
		cues:        make(map[string]*Cue, len(snap.Cues)),
		cueOrder:    make([]string, 0, len(snap.Cues)),
		published:   snap.Published,
		resolved:    cloneResolved(snap.Resolved),
		decisions:   make(map[string]Decision, len(snap.Decisions)),
	}

	for i := range snap.Cues {
		cue := snap.Cues[i]
		if strings.TrimSpace(cue.ID) == "" || cue.Track < 0 || cue.Track >= snap.Config.MaxTracks || cue.EndTick < cue.StartTick {
			return nil, ErrBadSnapshot
		}
		if !validCueState(cue.State) {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.cues[cue.ID]; exists {
			return nil, ErrBadSnapshot
		}
		if snap.Published && cue.State == CueDraft {
			return nil, ErrBadSnapshot
		}
		copyCue := cue
		state.cues[cue.ID] = &copyCue
		state.cueOrder = append(state.cueOrder, cue.ID)
	}

	for _, span := range state.resolved {
		if span.ID == "" || span.Track < 0 || span.Track >= snap.Config.MaxTracks || span.EndTick < span.StartTick {
			return nil, ErrBadSnapshot
		}
	}
	for _, decision := range snap.Decisions {
		if decision.CueID == "" || !validCueState(decision.State) {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.decisions[decision.CueID]; exists {
			return nil, ErrBadSnapshot
		}
		if decision.MergedInto != "" {
			if _, exists := state.cues[decision.MergedInto]; !exists {
				return nil, ErrBadSnapshot
			}
		} else if decision.State == CueMerged {
			return nil, ErrBadSnapshot
		}
		state.decisions[decision.CueID] = decision
	}
	return state, nil
}

func (t *SubtitleCueTimeline) invalidateLocked() {
	t.resolved = nil
	t.decisions = make(map[string]Decision)
	for _, cue := range t.cues {
		cue.State = CueDraft
	}
}

func (t *SubtitleCueTimeline) resolveLocked() ([]ResolvedCue, map[string]Decision) {
	mergedInto := make(map[string]string)
	heads := make([]*mergeHead, 0, len(t.cues))

	ordered := make([]*Cue, 0, len(t.cues))
	for _, id := range t.cueOrder {
		if cue, ok := t.cues[id]; ok {
			cue.State = CueDraft
			ordered = append(ordered, cue)
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Track != ordered[j].Track {
			return ordered[i].Track < ordered[j].Track
		}
		if ordered[i].StartTick != ordered[j].StartTick {
			return ordered[i].StartTick < ordered[j].StartTick
		}
		if ordered[i].Priority != ordered[j].Priority {
			return ordered[i].Priority > ordered[j].Priority
		}
		return ordered[i].ID < ordered[j].ID
	})

	var head *mergeHead
	for _, cue := range ordered {
		if head != nil && head.cue.Track == cue.Track && head.cue.Text == cue.Text && head.end == cue.StartTick {
			cue.State = CueMerged
			mergedInto[cue.ID] = head.cue.ID
			head.end = cue.EndTick
			continue
		}
		head = &mergeHead{cue: cue, end: cue.EndTick}
		heads = append(heads, head)
	}

	allPieces := make([]*cuePiece, 0, len(heads))
	byTrack := make(map[int][]*cuePiece)
	for _, h := range heads {
		shiftedStart := shiftTick(h.cue.StartTick, t.offset)
		shiftedEnd := shiftTick(h.end, t.offset)
		segments := splitAtBreakpoints(shiftedStart, shiftedEnd, t.breakpoints)
		minDwell := requiredDwell(t.cfg, h.cue.Text)

		for i, segment := range segments {
			last := i == len(segments)-1
			id := h.cue.ID
			if i > 0 {
				id += "#" + strconv.Itoa(i+1)
			}
			piece := &cuePiece{
				id:       id,
				originID: h.cue.ID,
				seq:      i,
				track:    h.cue.Track,
				start:    segment[0],
				end:      segment[1],
				priority: h.cue.Priority,
				minDwell: minDwell,
				state:    CueScheduled,
				reason:   ReasonScheduled,
			}
			if piece.end-piece.start < minDwell {
				if !last {
					piece.state = CueDropped
					piece.reason = ReasonMinDwell
				} else {
					piece.end = saturatingAdd(piece.start, minDwell)
					if piece.end-piece.start < minDwell {
						piece.state = CueDropped
						piece.reason = ReasonMinDwell
					}
				}
			}
			allPieces = append(allPieces, piece)
			byTrack[piece.track] = append(byTrack[piece.track], piece)
		}
	}

	decisions := make(map[string]Decision, len(t.cues))
	for cueID, target := range mergedInto {
		cue := t.cues[cueID]
		decisions[cueID] = Decision{
			CueID:      cueID,
			State:      CueMerged,
			Reason:     ReasonMerged,
			StartTick:  shiftTick(cue.StartTick, t.offset),
			EndTick:    shiftTick(cue.EndTick, t.offset),
			MergedInto: target,
		}
	}

	scheduledByTrack := make(map[int][]*cuePiece)
	dropReasons := make(map[pieceKey]string)
	for track := 0; track < t.cfg.MaxTracks; track++ {
		pieces := byTrack[track]
		sort.Slice(pieces, func(i, j int) bool {
			if pieces[i].start != pieces[j].start {
				return pieces[i].start < pieces[j].start
			}
			if pieces[i].priority != pieces[j].priority {
				return pieces[i].priority > pieces[j].priority
			}
			if pieces[i].id != pieces[j].id {
				return pieces[i].id < pieces[j].id
			}
			if pieces[i].originID != pieces[j].originID {
				return pieces[i].originID < pieces[j].originID
			}
			return pieces[i].seq < pieces[j].seq
		})
		scheduledByTrack[track] = scheduleTrack(pieces, t.limits.MaxPerTrack, dropReasons)
	}

	scheduledKeys := make(map[pieceKey]*cuePiece)
	for _, pieces := range scheduledByTrack {
		for _, piece := range pieces {
			scheduledKeys[piece.key()] = piece
		}
	}

	scheduledOrigins := make(map[string][]*cuePiece)
	originDropReason := make(map[string]string)
	for _, piece := range allPieces {
		key := piece.key()
		if placed, ok := scheduledKeys[key]; ok {
			scheduledOrigins[piece.originID] = append(scheduledOrigins[piece.originID], placed)
			continue
		}
		reason := dropReasons[key]
		if reason == "" {
			reason = piece.reason
		}
		if reason == "" {
			reason = ReasonMinDwell
		}
		if _, exists := originDropReason[piece.originID]; !exists {
			originDropReason[piece.originID] = reason
		}
	}

	resolved := make([]ResolvedCue, 0, len(scheduledKeys))
	for _, pieces := range scheduledByTrack {
		for _, piece := range pieces {
			resolved = append(resolved, ResolvedCue{
				ID:        piece.id,
				Track:     piece.track,
				StartTick: piece.start,
				EndTick:   piece.end,
				Priority:  piece.priority,
			})
		}
	}
	sort.Slice(resolved, func(i, j int) bool {
		if resolved[i].StartTick != resolved[j].StartTick {
			return resolved[i].StartTick < resolved[j].StartTick
		}
		if resolved[i].Track != resolved[j].Track {
			return resolved[i].Track < resolved[j].Track
		}
		if resolved[i].ID != resolved[j].ID {
			return resolved[i].ID < resolved[j].ID
		}
		if resolved[i].EndTick != resolved[j].EndTick {
			return resolved[i].EndTick < resolved[j].EndTick
		}
		return resolved[i].Priority < resolved[j].Priority
	})

	for _, id := range t.cueOrder {
		cue, ok := t.cues[id]
		if !ok {
			continue
		}
		if _, merged := mergedInto[id]; merged {
			continue
		}
		pieces := scheduledOrigins[id]
		if len(pieces) == 0 {
			cue.State = CueDropped
			reason := originDropReason[id]
			if reason == "" {
				reason = ReasonMinDwell
			}
			decisions[id] = Decision{
				CueID:     id,
				State:     CueDropped,
				Reason:    reason,
				StartTick: shiftTick(cue.StartTick, t.offset),
				EndTick:   shiftTick(cue.EndTick, t.offset),
			}
			continue
		}

		cue.State = CueScheduled
		start := pieces[0].start
		end := pieces[0].end
		reason := pieces[0].reason
		for _, piece := range pieces[1:] {
			if piece.start < start {
				start = piece.start
			}
			if piece.end > end {
				end = piece.end
			}
			if piece.reason == ReasonPushedPast {
				reason = ReasonPushedPast
			}
		}
		if reason == "" {
			reason = ReasonScheduled
		}
		decisions[id] = Decision{
			CueID:     id,
			State:     cue.State,
			Reason:    reason,
			StartTick: start,
			EndTick:   end,
		}
	}
	return resolved, decisions
}

func scheduleTrack(pieces []*cuePiece, maxPerTrack int, dropReasons map[pieceKey]string) []*cuePiece {
	scheduled := make([]*cuePiece, 0, len(pieces))
	for _, piece := range pieces {
		key := piece.key()
		if piece.state == CueDropped {
			if _, exists := dropReasons[key]; !exists {
				dropReasons[key] = piece.reason
			}
			continue
		}
		placed, dropped, ok := tryPlace(piece, scheduled, maxPerTrack)
		if !ok {
			dropReasons[key] = ReasonTrackLimit
			continue
		}
		for _, droppedPiece := range dropped {
			dropReasons[droppedPiece.key()] = ReasonMinDwell
		}
		scheduled = placed
	}
	return scheduled
}

func tryPlace(candidate *cuePiece, current []*cuePiece, maxPerTrack int) ([]*cuePiece, []*cuePiece, bool) {
	trial := clonePieces(current)
	dropped := make([]*cuePiece, 0)
	initialStart := candidate.start
	placement := initialStart
	duration := candidate.end - candidate.start

	for {
		candidateEnd, ok := addDuration(placement, duration)
		if !ok {
			return nil, nil, false
		}

		active := activeAt(trial, placement)
		if len(active) >= maxPerTrack {
			next := earliestEnd(active)
			if next <= placement {
				return nil, nil, false
			}
			placement = next
			continue
		}

		truncated := false
		for _, existing := range active {
			if existing.priority >= candidate.priority {
				continue
			}
			existing.end = placement
			truncated = true
			if existing.end-existing.start < existing.minDwell {
				existing.state = CueDropped
				existing.reason = ReasonMinDwell
				dropped = append(dropped, existing)
			}
		}
		if truncated {
			kept := trial[:0]
			for _, existing := range trial {
				if existing.state != CueDropped {
					kept = append(kept, existing)
				}
			}
			trial = kept
		}

		active = activeAt(trial, placement)
		if len(active) >= maxPerTrack {
			next := earliestEnd(active)
			if next <= placement {
				return nil, nil, false
			}
			placement = next
			continue
		}

		if conflictTick, conflict := capacityConflict(trial, placement, candidateEnd, maxPerTrack); conflict {
			active = activeAt(trial, conflictTick)
			next := earliestEnd(active)
			if next <= placement {
				return nil, nil, false
			}
			placement = next
			continue
		}

		candidate.start = placement
		candidate.end = candidateEnd
		candidate.state = CueScheduled
		if placement > initialStart {
			candidate.reason = ReasonPushedPast
		} else {
			candidate.reason = ReasonScheduled
		}
		return append(trial, candidate), dropped, true
	}
}

func activeAt(pieces []*cuePiece, tick uint64) []*cuePiece {
	active := make([]*cuePiece, 0)
	for _, piece := range pieces {
		if piece.start <= tick && tick < piece.end {
			active = append(active, piece)
		}
	}
	return active
}

func earliestEnd(pieces []*cuePiece) uint64 {
	first := true
	var earliest uint64
	for _, piece := range pieces {
		if first || piece.end < earliest {
			earliest = piece.end
			first = false
		}
	}
	return earliest
}

func capacityConflict(pieces []*cuePiece, start, end uint64, maxPerTrack int) (uint64, bool) {
	if start >= end || maxPerTrack <= 0 {
		return 0, false
	}
	points := []uint64{start}
	for _, piece := range pieces {
		if piece.start < end && start < piece.end {
			if start < piece.start && piece.start < end {
				points = append(points, piece.start)
			}
			if start < piece.end && piece.end < end {
				points = append(points, piece.end)
			}
		}
	}
	sort.Slice(points, func(i, j int) bool { return points[i] < points[j] })
	points = dedupeSorted(points)
	for _, tick := range points {
		count := 0
		for _, piece := range pieces {
			if piece.start <= tick && tick < piece.end {
				count++
			}
		}
		if count >= maxPerTrack {
			return tick, true
		}
	}
	return 0, false
}

func clonePieces(pieces []*cuePiece) []*cuePiece {
	cloned := make([]*cuePiece, 0, len(pieces))
	for _, piece := range pieces {
		copyPiece := *piece
		cloned = append(cloned, &copyPiece)
	}
	return cloned
}

func (p *cuePiece) key() pieceKey {
	return pieceKey{origin: p.originID, seq: p.seq}
}

func cloneResolved(resolved []ResolvedCue) []ResolvedCue {
	if len(resolved) == 0 {
		return []ResolvedCue{}
	}
	return append([]ResolvedCue(nil), resolved...)
}

func normalizeBreakpoints(points []uint64) []uint64 {
	if len(points) == 0 {
		return []uint64{}
	}
	sorted := append([]uint64(nil), points...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return dedupeSorted(sorted)
}

func dedupeSorted(values []uint64) []uint64 {
	if len(values) == 0 {
		return values
	}
	out := values[:1]
	for _, value := range values[1:] {
		if value != out[len(out)-1] {
			out = append(out, value)
		}
	}
	return out
}

func strictlyIncreasing(values []uint64) bool {
	for i := 1; i < len(values); i++ {
		if values[i] <= values[i-1] {
			return false
		}
	}
	return true
}

func splitAtBreakpoints(start, end uint64, breakpoints []uint64) [][2]uint64 {
	if start >= end {
		return [][2]uint64{{start, end}}
	}
	segments := make([][2]uint64, 0, 1)
	segmentStart := start
	for _, point := range breakpoints {
		if point <= segmentStart || point >= end {
			continue
		}
		segments = append(segments, [2]uint64{segmentStart, point})
		segmentStart = point
	}
	segments = append(segments, [2]uint64{segmentStart, end})
	return segments
}

func requiredDwell(cfg TimelineConfig, text string) uint64 {
	chars := uint64(utf8.RuneCountInString(text))
	dwell := chars
	if cfg.TicksPerChar != 0 && chars > maxTickValue/cfg.TicksPerChar {
		dwell = maxTickValue
	} else {
		dwell = chars * cfg.TicksPerChar
	}
	if dwell < cfg.MinDwellTicks {
		dwell = cfg.MinDwellTicks
	}
	return dwell
}

func shiftTick(tick uint64, offset int64) uint64 {
	if offset <= 0 {
		return tick
	}
	return saturatingAdd(tick, uint64(offset))
}

func saturatingAdd(left, right uint64) uint64 {
	if left > maxTickValue-right {
		return maxTickValue
	}
	return left + right
}

func addDuration(start, duration uint64) (uint64, bool) {
	if start > maxTickValue-duration {
		return 0, false
	}
	return start + duration, true
}

func validCueState(state string) bool {
	switch state {
	case CueDraft, CueScheduled, CueMerged, CueDropped:
		return true
	default:
		return false
	}
}
