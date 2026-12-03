package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidPayload  = errors.New("invalid event payload")
	ErrInvalidSeq      = errors.New("invalid sequence number")
	ErrNoOpenSegment   = errors.New("no open audit segment")
	ErrSegmentOpen     = errors.New("audit segment already open")
	ErrSegmentLimit    = errors.New("audit segment limit reached")
	ErrSegmentFull     = errors.New("audit segment event budget exhausted")
	ErrSegmentNotFound = errors.New("audit segment not found")
	ErrEmptySegment    = errors.New("audit segment has no events")
	ErrSeqOrder        = errors.New("sequence number out of order")
	ErrSeqConflict     = errors.New("sequence number already used")
	ErrSeqJumpTooLarge = errors.New("sequence jump exceeds budget")
	ErrBadSnapshot     = errors.New("malformed audit snapshot")
)

// Segment states.
const (
	SegmentOpenState   = "open"
	SegmentSealedState = "sealed"
)

// Sequence entry kinds.
const (
	EntryEvent = "event"
	EntryGap   = "gap"
)

// Gap notes.
const (
	GapNoteUnobserved = "unobserved"
	GapNoteManual     = "manual"
)

const (
	snapshotMagic   = "GSB-AUDIT-SEALER-SNAPSHOT"
	snapshotVersion = 1

	digestDomain    = "gsb/batch57-go-safety-sys-19:audit-segment-digest:v1"
	signatureDomain = "gsb/batch57-go-safety-sys-19:chain-signature:v1"
)

// SealerConfig carries the hard limits and the chain signing key.
type SealerConfig struct {
	MaxSegments         int
	MaxEventsPerSegment int
	MaxSeqJump          uint64
	SigningKey          string
}

// SegmentInfo describes one audit segment.
type SegmentInfo struct {
	ID         string
	Index      int
	State      string
	FirstSeq   uint64
	LastSeq    uint64
	EventCount int
	LateCount  int
	Digest     string
	PrevDigest string
}

// EventRecord is one audit event stored inside a segment.
type EventRecord struct {
	Seq             uint64
	Payload         string
	SegmentID       string
	Late            bool
	OriginSegmentID string
}

// GapMark records one sequence number that carries no event.
type GapMark struct {
	Seq    uint64
	Note   string
	Filled bool
}

// SequenceEntry is one position of the unified sequence.
type SequenceEntry struct {
	Kind            string
	Seq             uint64
	SegmentID       string
	Late            bool
	OriginSegmentID string
	Note            string
}

// ChainHead is the signed head of the segment digest chain.
type ChainHead struct {
	SegmentID  string
	Digest     string
	PrevDigest string
	Signature  string
}

// segmentState is the mutable runtime representation of one segment.
type segmentState struct {
	index      int
	id         string
	events     []EventRecord
	sealed     bool
	digest     string
	prevDigest string
}

// snapshotFile is the on-disk/bytes envelope of a snapshot.
type snapshotFile struct {
	Magic    string        `json:"magic"`
	Version  int           `json:"version"`
	Checksum string        `json:"checksum"`
	State    snapshotState `json:"state"`
}

// snapshotState is the fully serializable sealer state.
type snapshotState struct {
	Config   SealerConfig  `json:"config"`
	NextSeg  int           `json:"next_segment"`
	Segments []snapSegment `json:"segments"`
	Gaps     []GapMark     `json:"gaps"`
}

// snapSegment pairs a segment's metadata with its write-ordered events.
type snapSegment struct {
	Info   SegmentInfo   `json:"info"`
	Events []EventRecord `json:"events"`
}

// AuditSegmentSealer owns audit segments, a unified event sequence and the
// digest chain over sealed segments.
type AuditSegmentSealer struct {
	cfg     SealerConfig
	mu      sync.Mutex
	segs    []*segmentState
	byID    map[string]*segmentState
	open    *segmentState
	events  map[uint64]EventRecord
	gaps    map[uint64]*GapMark
	nextSeg int
}

// NewAuditSegmentSealer builds an empty sealer with the given limits.
func NewAuditSegmentSealer(cfg SealerConfig) *AuditSegmentSealer {
	return &AuditSegmentSealer{
		cfg:     cfg,
		byID:    make(map[string]*segmentState),
		events:  make(map[uint64]EventRecord),
		gaps:    make(map[uint64]*GapMark),
		nextSeg: 1,
	}
}

// Config returns the limits the sealer was built with.
func (s *AuditSegmentSealer) Config() SealerConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// OpenSegment opens the next audit segment.
func (s *AuditSegmentSealer) OpenSegment() (SegmentInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.open != nil {
		return SegmentInfo{}, ErrSegmentOpen
	}
	if len(s.segs) >= s.cfg.MaxSegments {
		return SegmentInfo{}, ErrSegmentLimit
	}

	seg := &segmentState{
		index:  s.nextSeg,
		id:     fmt.Sprintf("seg-%d", s.nextSeg),
		events: []EventRecord{},
	}
	s.segs = append(s.segs, seg)
	s.byID[seg.id] = seg
	s.open = seg
	s.nextSeg++

	return segmentInfoOf(seg), nil
}

// AppendEvent stores one event either in the open segment as a regular
// event or, when its number belongs to the sealed watermark range, as a
// relocated late event carrying its origin segment.
func (s *AuditSegmentSealer) AppendEvent(seq uint64, payload string) (EventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(payload) == "" {
		return EventRecord{}, ErrInvalidPayload
	}
	if seq == 0 {
		return EventRecord{}, ErrInvalidSeq
	}
	if s.open == nil {
		return EventRecord{}, ErrNoOpenSegment
	}
	if _, exists := s.events[seq]; exists {
		return EventRecord{}, ErrSeqConflict
	}
	if len(s.open.events) >= s.cfg.MaxEventsPerSegment {
		return EventRecord{}, ErrSegmentFull
	}

	watermark := s.sealedWatermarkLocked()

	if seq > watermark {
		return s.appendRegularLocked(seq, payload)
	}
	return s.appendLateLocked(seq, payload)
}

// appendRegularLocked handles a sequence above the sealed watermark. The
// caller holds s.mu.
func (s *AuditSegmentSealer) appendRegularLocked(seq uint64, payload string) (EventRecord, error) {
	lastWrite := uint64(0)
	if n := len(s.open.events); n > 0 {
		lastWrite = s.open.events[n-1].Seq
	}
	if seq <= lastWrite {
		return EventRecord{}, ErrSeqOrder
	}

	// The jump anchor is the last number written into the open segment; for
	// a freshly opened segment the chain frontier is the sealed watermark.
	prev := s.sealedWatermarkLocked()
	if len(s.open.events) > 0 {
		prev = lastWrite
	}

	skipped := seq - prev - 1
	if skipped > s.cfg.MaxSeqJump {
		return EventRecord{}, ErrSeqJumpTooLarge
	}

	for missing := prev + 1; missing < seq; missing++ {
		if _, occupied := s.events[missing]; occupied {
			continue
		}
		if _, marked := s.gaps[missing]; marked {
			continue
		}
		s.gaps[missing] = &GapMark{Seq: missing, Note: GapNoteUnobserved}
	}

	rec := EventRecord{
		Seq:       seq,
		Payload:   payload,
		SegmentID: s.open.id,
		Late:      false,
	}
	s.commitEventLocked(rec)
	return rec, nil
}

// appendLateLocked handles a sequence at or below the sealed watermark that
// no event occupies. It is stored in the current open segment without ever
// touching sealed segments. The caller holds s.mu.
func (s *AuditSegmentSealer) appendLateLocked(seq uint64, payload string) (EventRecord, error) {
	origin := s.resolveOriginLocked(seq)
	rec := EventRecord{
		Seq:             seq,
		Payload:         payload,
		SegmentID:       s.open.id,
		Late:            true,
		OriginSegmentID: origin,
	}
	s.commitEventLocked(rec)

	if mark, ok := s.gaps[seq]; ok {
		mark.Filled = true
	}
	return rec, nil
}

// commitEventLocked appends the record to the open segment and the global
// sequence index. The caller holds s.mu.
func (s *AuditSegmentSealer) commitEventLocked(rec EventRecord) {
	s.open.events = append(s.open.events, rec)
	s.events[rec.Seq] = rec
}

// SealSegment freezes the open segment, computes its digest once and links
// it to the previous sealed segment.
func (s *AuditSegmentSealer) SealSegment() (SegmentInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.open == nil {
		return SegmentInfo{}, ErrNoOpenSegment
	}
	if len(s.open.events) == 0 {
		return SegmentInfo{}, ErrEmptySegment
	}

	prevDigest := ""
	if last := s.lastSealedLocked(); last != nil {
		prevDigest = last.digest
	}

	s.open.digest = computeSegmentDigest(s.open.events)
	s.open.prevDigest = prevDigest
	s.open.sealed = true
	sealed := s.open
	s.open = nil

	return segmentInfoOf(sealed), nil
}

// SegmentInfoOf returns one segment record.
func (s *AuditSegmentSealer) SegmentInfoOf(segmentID string) (SegmentInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	seg, ok := s.byID[segmentID]
	if !ok {
		return SegmentInfo{}, false
	}
	return segmentInfoOf(seg), true
}

// Segments lists all segments in creation order.
func (s *AuditSegmentSealer) Segments() []SegmentInfo {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]SegmentInfo, 0, len(s.segs))
	for _, seg := range s.segs {
		out = append(out, segmentInfoOf(seg))
	}
	return out
}

// ChainHead returns the signed head of the sealed digest chain.
func (s *AuditSegmentSealer) ChainHead() (ChainHead, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	last := s.lastSealedLocked()
	if last == nil {
		return ChainHead{}, false
	}
	return ChainHead{
		SegmentID:  last.id,
		Digest:     last.digest,
		PrevDigest: last.prevDigest,
		Signature:  computeChainSignature(s.cfg.SigningKey, last.id, last.digest),
	}, true
}

// RegisterGap records one missing sequence number explicitly.
func (s *AuditSegmentSealer) RegisterGap(seq uint64, note string) (GapMark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if seq == 0 {
		return GapMark{}, ErrInvalidSeq
	}
	if _, exists := s.events[seq]; exists {
		return GapMark{}, ErrSeqConflict
	}
	if mark, ok := s.gaps[seq]; ok {
		return *mark, nil
	}
	if strings.TrimSpace(note) == "" {
		note = GapNoteManual
	}
	mark := &GapMark{Seq: seq, Note: note}
	s.gaps[seq] = mark
	return *mark, nil
}

// Gaps lists known gap marks in sequence order.
func (s *AuditSegmentSealer) Gaps() []GapMark {
	s.mu.Lock()
	defer s.mu.Unlock()

	seqs := make([]uint64, 0, len(s.gaps))
	for seq := range s.gaps {
		seqs = append(seqs, seq)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })

	out := make([]GapMark, 0, len(seqs))
	for _, seq := range seqs {
		out = append(out, *s.gaps[seq])
	}
	return out
}

// EventsOf lists the events stored in one segment in arrival order.
func (s *AuditSegmentSealer) EventsOf(segmentID string) []EventRecord {
	s.mu.Lock()
	defer s.mu.Unlock()

	seg, ok := s.byID[segmentID]
	if !ok {
		return nil
	}
	return append([]EventRecord{}, seg.events...)
}

// LateEvents lists the relocated late events of one segment.
func (s *AuditSegmentSealer) LateEvents(segmentID string) []EventRecord {
	s.mu.Lock()
	defer s.mu.Unlock()

	seg, ok := s.byID[segmentID]
	if !ok {
		return nil
	}
	out := []EventRecord{}
	for _, rec := range seg.events {
		if rec.Late {
			out = append(out, rec)
		}
	}
	return out
}

// Sequence returns the unified sequence of events and gap marks in number
// order. A filled gap is represented solely by its event.
func (s *AuditSegmentSealer) Sequence() []SequenceEntry {
	s.mu.Lock()
	defer s.mu.Unlock()

	seqs := make([]uint64, 0, len(s.events)+len(s.gaps))
	seen := make(map[uint64]struct{}, len(s.events)+len(s.gaps))
	for seq := range s.events {
		if _, ok := seen[seq]; !ok {
			seen[seq] = struct{}{}
			seqs = append(seqs, seq)
		}
	}
	for seq := range s.gaps {
		if _, eventExists := s.events[seq]; eventExists {
			continue
		}
		if _, ok := seen[seq]; !ok {
			seen[seq] = struct{}{}
			seqs = append(seqs, seq)
		}
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })

	out := make([]SequenceEntry, 0, len(seqs))
	for _, seq := range seqs {
		if rec, ok := s.events[seq]; ok {
			out = append(out, SequenceEntry{
				Kind:            EntryEvent,
				Seq:             seq,
				SegmentID:       rec.SegmentID,
				Late:            rec.Late,
				OriginSegmentID: rec.OriginSegmentID,
			})
			continue
		}
		mark := s.gaps[seq]
		out = append(out, SequenceEntry{
			Kind: EntryGap,
			Seq:  seq,
			Note: mark.Note,
		})
	}
	return out
}

// Snapshot exports segments, events, gaps, counters and limits.
func (s *AuditSegmentSealer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := snapshotState{
		Config:   s.cfg,
		NextSeg:  s.nextSeg,
		Segments: make([]snapSegment, 0, len(s.segs)),
		Gaps:     make([]GapMark, 0, len(s.gaps)),
	}
	for _, seg := range s.segs {
		state.Segments = append(state.Segments, snapSegment{
			Info:   segmentInfoOf(seg),
			Events: append([]EventRecord{}, seg.events...),
		})
	}

	gapSeqs := make([]uint64, 0, len(s.gaps))
	for seq := range s.gaps {
		gapSeqs = append(gapSeqs, seq)
	}
	sort.Slice(gapSeqs, func(i, j int) bool { return gapSeqs[i] < gapSeqs[j] })
	for _, seq := range gapSeqs {
		state.Gaps = append(state.Gaps, *s.gaps[seq])
	}

	stateBytes, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(stateBytes)
	envelope := snapshotFile{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    state,
	}
	return json.Marshal(envelope)
}

// Restore validates a snapshot and replaces the current state atomically.
// Any validation failure leaves the existing content untouched.
func (s *AuditSegmentSealer) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var envelope snapshotFile
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	stateBytes, err := json.Marshal(envelope.State)
	if err != nil {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(stateBytes)
	if hex.EncodeToString(sum[:]) != envelope.Checksum {
		return ErrBadSnapshot
	}

	loaded, err := validateSnapshotState(&envelope.State)
	if err != nil {
		return err
	}

	s.cfg = loaded.cfg
	s.segs = loaded.segs
	s.byID = loaded.byID
	s.open = loaded.open
	s.events = loaded.events
	s.gaps = loaded.gaps
	s.nextSeg = loaded.nextSeg
	return nil
}

// loadedSnapshot is the validated runtime state rebuilt from a snapshot.
type loadedSnapshot struct {
	cfg     SealerConfig
	segs    []*segmentState
	byID    map[string]*segmentState
	open    *segmentState
	events  map[uint64]EventRecord
	gaps    map[uint64]*GapMark
	nextSeg int
}

// validateSnapshotState checks every snapshot invariant and builds the
// replacement runtime state. It never mutates the receiver.
func validateSnapshotState(state *snapshotState) (*loadedSnapshot, error) {
	if state == nil {
		return nil, ErrBadSnapshot
	}

	segmentCount := len(state.Segments)
	if state.NextSeg != segmentCount+1 {
		return nil, ErrBadSnapshot
	}

	loaded := &loadedSnapshot{
		cfg:     state.Config,
		segs:    make([]*segmentState, 0, segmentCount),
		byID:    make(map[string]*segmentState, segmentCount),
		events:  make(map[uint64]EventRecord),
		gaps:    make(map[uint64]*GapMark, len(state.Gaps)),
		nextSeg: state.NextSeg,
	}

	seenEventSeq := make(map[uint64]struct{})
	openCount := 0
	var chainPrevDigest string

	for i, snap := range state.Segments {
		wantID := fmt.Sprintf("seg-%d", i+1)
		if snap.Info.ID != wantID || snap.Info.Index != i+1 {
			return nil, ErrBadSnapshot
		}
		if snap.Info.State != SegmentOpenState && snap.Info.State != SegmentSealedState {
			return nil, ErrBadSnapshot
		}
		if snap.Info.EventCount != len(snap.Events) {
			return nil, ErrBadSnapshot
		}

		seg := &segmentState{
			index:      i + 1,
			id:         wantID,
			events:     append([]EventRecord{}, snap.Events...),
			sealed:     snap.Info.State == SegmentSealedState,
			digest:     snap.Info.Digest,
			prevDigest: snap.Info.PrevDigest,
		}

		var firstSeq, lastSeq uint64
		lateCount := 0
		for j, rec := range seg.events {
			if rec.Seq == 0 {
				return nil, ErrBadSnapshot
			}
			if rec.SegmentID != wantID {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := seenEventSeq[rec.Seq]; duplicate {
				return nil, ErrBadSnapshot
			}
			seenEventSeq[rec.Seq] = struct{}{}
			loaded.events[rec.Seq] = rec

			if rec.Late {
				lateCount++
			}
			if j == 0 {
				firstSeq, lastSeq = rec.Seq, rec.Seq
			} else {
				if rec.Seq < firstSeq {
					firstSeq = rec.Seq
				}
				if rec.Seq > lastSeq {
					lastSeq = rec.Seq
				}
			}
		}

		if snap.Info.LateCount != lateCount ||
			snap.Info.FirstSeq != firstSeq ||
			snap.Info.LastSeq != lastSeq {
			return nil, ErrBadSnapshot
		}

		if seg.sealed {
			if len(seg.events) == 0 || snap.Info.Digest == "" {
				return nil, ErrBadSnapshot
			}
			if snap.Info.PrevDigest != chainPrevDigest {
				return nil, ErrBadSnapshot
			}
			if computeSegmentDigest(seg.events) != snap.Info.Digest {
				return nil, ErrBadSnapshot
			}
			chainPrevDigest = snap.Info.Digest
		} else {
			openCount++
			if i != segmentCount-1 {
				return nil, ErrBadSnapshot
			}
			if snap.Info.Digest != "" || snap.Info.PrevDigest != "" {
				return nil, ErrBadSnapshot
			}
			loaded.open = seg
		}

		loaded.segs = append(loaded.segs, seg)
		loaded.byID[wantID] = seg
	}

	if openCount > 1 {
		return nil, ErrBadSnapshot
	}

	seenGapSeq := make(map[uint64]struct{})
	for _, mark := range state.Gaps {
		if mark.Seq == 0 {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := seenGapSeq[mark.Seq]; duplicate {
			return nil, ErrBadSnapshot
		}
		seenGapSeq[mark.Seq] = struct{}{}

		_, eventExists := loaded.events[mark.Seq]
		if eventExists && !mark.Filled {
			return nil, ErrBadSnapshot
		}
		if !eventExists && mark.Filled {
			return nil, ErrBadSnapshot
		}
		gap := mark
		loaded.gaps[mark.Seq] = &gap
	}

	return loaded, nil
}

// segmentInfoOf builds a fresh SegmentInfo snapshot for a runtime segment.
func segmentInfoOf(seg *segmentState) SegmentInfo {
	info := SegmentInfo{
		ID:         seg.id,
		Index:      seg.index,
		State:      SegmentOpenState,
		Digest:     seg.digest,
		PrevDigest: seg.prevDigest,
	}
	if seg.sealed {
		info.State = SegmentSealedState
	}

	info.EventCount = len(seg.events)
	if len(seg.events) > 0 {
		firstSeq := seg.events[0].Seq
		lastSeq := seg.events[0].Seq
		for _, rec := range seg.events {
			if rec.Seq < firstSeq {
				firstSeq = rec.Seq
			}
			if rec.Seq > lastSeq {
				lastSeq = rec.Seq
			}
			if rec.Late {
				info.LateCount++
			}
		}
		info.FirstSeq = firstSeq
		info.LastSeq = lastSeq
	}
	return info
}

// sealedWatermarkLocked returns the largest event sequence number stored in
// a sealed segment, or zero when no segment is sealed. The caller holds s.mu.
func (s *AuditSegmentSealer) sealedWatermarkLocked() uint64 {
	var watermark uint64
	for _, seg := range s.segs {
		if !seg.sealed {
			continue
		}
		for _, rec := range seg.events {
			if rec.Seq > watermark {
				watermark = rec.Seq
			}
		}
	}
	return watermark
}

// lastSealedLocked returns the most recently sealed segment, or nil. The
// caller holds s.mu.
func (s *AuditSegmentSealer) lastSealedLocked() *segmentState {
	var last *segmentState
	for _, seg := range s.segs {
		if seg.sealed {
			last = seg
		}
	}
	return last
}

// resolveOriginLocked finds the earliest sealed segment whose number range
// covers seq; when none covers it, the last sealed segment is used.
// Coverage tie at a shared boundary is resolved by creation order, so the
// earlier sealed segment wins. The caller holds s.mu.
func (s *AuditSegmentSealer) resolveOriginLocked(seq uint64) string {
	fallback := ""
	for _, seg := range s.segs {
		if !seg.sealed {
			continue
		}
		fallback = seg.id
		firstSeq, lastSeq := segmentRange(seg.events)
		if seq >= firstSeq && seq <= lastSeq {
			return seg.id
		}
	}
	return fallback
}

// segmentRange returns the min and max sequence numbers of the events.
func segmentRange(events []EventRecord) (uint64, uint64) {
	if len(events) == 0 {
		return 0, 0
	}
	firstSeq := events[0].Seq
	lastSeq := events[0].Seq
	for _, rec := range events[1:] {
		if rec.Seq < firstSeq {
			firstSeq = rec.Seq
		}
		if rec.Seq > lastSeq {
			lastSeq = rec.Seq
		}
	}
	return firstSeq, lastSeq
}

// computeSegmentDigest hashes the segment events in write order. The digest
// depends only on sequence numbers, payloads, late flags and origin
// segments; it is independent of the signing key, clock and map order.
func computeSegmentDigest(events []EventRecord) string {
	h := sha256.New()
	writeHashValue(h, digestDomain)
	var lengthBuffer [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(lengthBuffer[:], uint64(len(events)))
	h.Write(lengthBuffer[:n])

	for _, rec := range events {
		n = binary.PutUvarint(lengthBuffer[:], rec.Seq)
		h.Write(lengthBuffer[:n])
		writeHashValue(h, rec.Payload)
		if rec.Late {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		writeHashValue(h, rec.OriginSegmentID)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// computeChainSignature signs the segment id and digest with the configured
// key using deterministic HMAC-SHA256.
func computeChainSignature(signingKey, segmentID, digest string) string {
	mac := hmac.New(sha256.New, []byte(signingKey))
	writeHashValue(mac, signatureDomain)
	mac.Write([]byte{0})
	writeHashValue(mac, segmentID)
	mac.Write([]byte{0})
	writeHashValue(mac, digest)
	return hex.EncodeToString(mac.Sum(nil))
}

// writeHashValue writes a length-prefixed string into h so that payloads
// containing separator bytes cannot make two encodings ambiguous.
func writeHashValue(h hash.Hash, value string) {
	var lengthBuffer [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(lengthBuffer[:], uint64(len(value)))
	h.Write(lengthBuffer[:n])
	h.Write([]byte(value))
}
