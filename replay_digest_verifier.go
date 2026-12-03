package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Verifier error codes.
var (
	ErrInvalidReplay    = errors.New("invalid replay")
	ErrReplayExists     = errors.New("replay already opened")
	ErrReplayLimit      = errors.New("replay limit reached")
	ErrReplayNotFound   = errors.New("replay not found")
	ErrReplayClosed     = errors.New("replay closed")
	ErrSegmentBudget    = errors.New("segment budget exceeded")
	ErrFrameBudget      = errors.New("frame budget exceeded")
	ErrInvalidSegment   = errors.New("invalid segment")
	ErrSegmentReplay    = errors.New("segment replay id does not match")
	ErrSegmentOrder     = errors.New("segment number out of order")
	ErrFrameRange       = errors.New("segment frame range invalid")
	ErrSegmentMissing   = errors.New("segment missing before verification can finish")
	ErrFramesIncomplete = errors.New("verified segments do not cover the declared frame plan")
	ErrSegmentMismatch  = errors.New("segment digest mismatch")
	ErrBadSnapshot      = errors.New("malformed replay snapshot")
)

// Replay states.
const (
	StateUnverified = "unverified"
	StateVerifying  = "verifying"
	StateVerified   = "verified"
	StateMismatch   = "mismatch"
	StateIncomplete = "incomplete"
	StateClosed     = "closed"
)

// snapshotVersion marks the encoding layout produced by Snapshot.
const snapshotVersion = 1

// VerifierConfig carries the replay, segment and frame budgets.
type VerifierConfig struct {
	MaxReplays  int `json:"max_replays"`
	MaxSegments int `json:"max_segments"`
	MaxFrames   int `json:"max_frames"`
	MaxSpan     int `json:"max_span"`
}

// ReplayState is the declared plan and derived state of one replay.
type ReplayState struct {
	ReplayID         string `json:"replay_id"`
	State            string `json:"state"`
	ExpectedSegments int    `json:"expected_segments"`
	TotalFrames      int    `json:"total_frames"`
	AppendedSegments int    `json:"appended_segments"`
	Watermark        int    `json:"watermark"`
	Complete         bool   `json:"complete"`
	CreatedSeq       int    `json:"created_seq"`
}

// ReplaySegment is one frame segment and its digest inputs.
type ReplaySegment struct {
	ReplayID    string `json:"replay_id"`
	Number      int    `json:"number"`
	StartFrame  int    `json:"start_frame"`
	EndFrame    int    `json:"end_frame"`
	InputDigest string `json:"input_digest"`
	SeedValue   string `json:"seed_value"`
	Digest      string `json:"digest"`
}

// SegmentRecord is one appended segment and its verification flag.
type SegmentRecord struct {
	Segment  ReplaySegment `json:"segment"`
	Verified bool          `json:"verified"`
}

// VerifyResult reports one verification step.
type VerifyResult struct {
	ReplayID      string `json:"replay_id"`
	State         string `json:"state"`
	SegmentNumber int    `json:"segment_number"`
	Watermark     int    `json:"watermark"`
	Complete      bool   `json:"complete"`
}

// MismatchReport locates the first segment whose digest does not match.
type MismatchReport struct {
	ReplayID       string `json:"replay_id"`
	HasMismatch    bool   `json:"has_mismatch"`
	SegmentNumber  int    `json:"segment_number"`
	ExpectedDigest string `json:"expected_digest"`
	ActualDigest   string `json:"actual_digest"`
	StartFrame     int    `json:"start_frame"`
	EndFrame       int    `json:"end_frame"`
}

// ReplaySummary is a compact conclusion for one replay.
type ReplaySummary struct {
	ReplayID         string `json:"replay_id"`
	State            string `json:"state"`
	ExpectedSegments int    `json:"expected_segments"`
	AppendedSegments int    `json:"appended_segments"`
	VerifiedSegments int    `json:"verified_segments"`
	TotalFrames      int    `json:"total_frames"`
	CoveredFrames    int    `json:"covered_frames"`
	Complete         bool   `json:"complete"`
	MismatchSegment  int    `json:"mismatch_segment"`
}

// digestInput is the fixed-order canonical projection of a segment. The
// carried Digest is the claimed value under test and is intentionally excluded
// so that recomputing it cannot be circular.
type digestInput struct {
	ReplayID    string `json:"replay_id"`
	Number      int    `json:"number"`
	StartFrame  int    `json:"start_frame"`
	EndFrame    int    `json:"end_frame"`
	InputDigest string `json:"input_digest"`
	SeedValue   string `json:"seed_value"`
}

// replayChain is the mutable state of one registered replay.
type replayChain struct {
	ID        string          `json:"replay_id"`
	Seq       int             `json:"created_seq"`
	Expected  int             `json:"expected_segments"`
	Total     int             `json:"total_frames"`
	Closed    bool            `json:"closed"`
	Completed bool            `json:"completed"`
	Watermark int             `json:"watermark"`
	Segments  []SegmentRecord `json:"segments"`
	Mismatch  *MismatchReport `json:"mismatch"`
}

// snapshotData is the atomic export payload of the whole verifier.
type snapshotData struct {
	Version int            `json:"version"`
	Config  VerifierConfig `json:"config"`
	Replays []*replayChain `json:"replays"`
}

// ReplayDigestVerifier owns replays, their segment chains and verification progress.
// All exported methods are safe for concurrent use; every state transition is
// performed while holding the single verifier mutex.
type ReplayDigestVerifier struct {
	cfg     VerifierConfig
	mu      sync.Mutex
	replays map[string]*replayChain
	order   []string
	seq     int
}

// NewReplayDigestVerifier builds an empty verifier with the given limits.
func NewReplayDigestVerifier(cfg VerifierConfig) *ReplayDigestVerifier {
	return &ReplayDigestVerifier{
		cfg:     cfg,
		replays: make(map[string]*replayChain),
	}
}

// Config returns the limits the verifier was built with.
func (v *ReplayDigestVerifier) Config() VerifierConfig {
	return v.cfg
}

// SegmentDigest is the verifier-method form of the canonical segment digest.
func (v *ReplayDigestVerifier) SegmentDigest(segment ReplaySegment) string {
	return SegmentDigest(segment)
}

// SegmentDigest derives the deterministic chain digest of one segment from the
// replay identifier, segment number, inclusive frame range, input digest and
// seed-derived value. The encoding is order-fixed and unambiguous, so equal
// inputs always hash equal and any changed field changes the result.
func SegmentDigest(segment ReplaySegment) string {
	payload, _ := json.Marshal(digestInput{
		ReplayID:    segment.ReplayID,
		Number:      segment.Number,
		StartFrame:  segment.StartFrame,
		EndFrame:    segment.EndFrame,
		InputDigest: segment.InputDigest,
		SeedValue:   segment.SeedValue,
	})
	sum := sha256.Sum256(append([]byte("gsb/batch57-go-game-dev-03/segment-digest/v1\n"), payload...))
	return hex.EncodeToString(sum[:])
}

// OpenReplay registers one replay plan with its expected segment and frame counts.
func (v *ReplayDigestVerifier) OpenReplay(replayID string, expectedSegments, totalFrames int) (ReplayState, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if strings.TrimSpace(replayID) == "" {
		return ReplayState{}, ErrInvalidReplay
	}
	if expectedSegments < 1 || expectedSegments > v.cfg.MaxSegments {
		return ReplayState{}, ErrSegmentBudget
	}
	if totalFrames < 1 || totalFrames > v.cfg.MaxFrames {
		return ReplayState{}, ErrFrameBudget
	}
	if _, exists := v.replays[replayID]; exists {
		return ReplayState{}, ErrReplayExists
	}
	if len(v.replays) >= v.cfg.MaxReplays {
		return ReplayState{}, ErrReplayLimit
	}

	v.seq++
	chain := &replayChain{
		ID:       replayID,
		Seq:      v.seq,
		Expected: expectedSegments,
		Total:    totalFrames,
		Segments: make([]SegmentRecord, 0, expectedSegments),
	}
	v.replays[replayID] = chain
	v.order = append(v.order, replayID)
	return chain.state(), nil
}

// AppendSegment appends the next contiguous segment of one replay. Segment
// numbers must be exactly the running count plus one, and frame ranges must
// continue the chain from frame 1 without gaps or overlaps.
func (v *ReplayDigestVerifier) AppendSegment(replayID string, segment ReplaySegment) (SegmentRecord, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	chain, ok := v.replays[replayID]
	if !ok {
		return SegmentRecord{}, ErrReplayNotFound
	}
	if chain.Closed {
		return SegmentRecord{}, ErrReplayClosed
	}

	appended := len(chain.Segments)
	if segment.Number != appended+1 {
		return SegmentRecord{}, ErrSegmentOrder
	}
	if segment.ReplayID != replayID {
		return SegmentRecord{}, ErrSegmentReplay
	}
	if strings.TrimSpace(segment.InputDigest) == "" ||
		strings.TrimSpace(segment.SeedValue) == "" ||
		strings.TrimSpace(segment.Digest) == "" {
		return SegmentRecord{}, ErrInvalidSegment
	}

	if appended == 0 {
		if segment.StartFrame != 1 {
			return SegmentRecord{}, ErrFrameRange
		}
	} else {
		previousEnd := chain.Segments[appended-1].Segment.EndFrame
		if segment.StartFrame != previousEnd+1 {
			return SegmentRecord{}, ErrFrameRange
		}
	}
	if segment.EndFrame < segment.StartFrame || segment.EndFrame > chain.Total {
		return SegmentRecord{}, ErrFrameRange
	}
	// A segment covers the inclusive frame interval [StartFrame, EndFrame].
	if segment.EndFrame-segment.StartFrame+1 > v.cfg.MaxSpan {
		return SegmentRecord{}, ErrFrameBudget
	}
	if appended+1 > chain.Expected {
		return SegmentRecord{}, ErrSegmentBudget
	}

	record := SegmentRecord{Segment: segment, Verified: false}
	chain.Segments = append(chain.Segments, record)
	return record, nil
}

// VerifyNext verifies exactly the segment immediately after the watermark. A
// matching digest advances the watermark by one; a mismatch stops the chain at
// that segment and records the report without touching any later segment.
func (v *ReplayDigestVerifier) VerifyNext(replayID string) (VerifyResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	chain, ok := v.replays[replayID]
	if !ok {
		return VerifyResult{ReplayID: replayID}, ErrReplayNotFound
	}
	if chain.Closed {
		return VerifyResult{ReplayID: replayID}, ErrReplayClosed
	}

	// Plan boundary already reached: replay the same conclusion idempotently
	// instead of advancing the watermark again.
	if chain.Watermark >= chain.Expected {
		return chain.boundaryResult(), chain.boundaryError()
	}

	number := chain.Watermark + 1
	if number > len(chain.Segments) {
		// The next required segment has not been appended yet.
		return VerifyResult{
			ReplayID:      replayID,
			State:         StateIncomplete,
			SegmentNumber: number,
			Watermark:     chain.Watermark,
		}, ErrSegmentMissing
	}

	record := &chain.Segments[number-1]
	computed := SegmentDigest(record.Segment)
	if record.Segment.Digest != computed {
		chain.Mismatch = &MismatchReport{
			ReplayID:       replayID,
			HasMismatch:    true,
			SegmentNumber:  number,
			ExpectedDigest: record.Segment.Digest,
			ActualDigest:   computed,
			StartFrame:     record.Segment.StartFrame,
			EndFrame:       record.Segment.EndFrame,
		}
		return VerifyResult{
			ReplayID:      replayID,
			State:         StateMismatch,
			SegmentNumber: number,
			Watermark:     chain.Watermark,
		}, ErrSegmentMismatch
	}

	record.Verified = true
	chain.Watermark = number

	if number == chain.Expected {
		if record.Segment.EndFrame != chain.Total {
			// Every expected digest matched, but the chain does not reach the
			// declared total frame count.
			return VerifyResult{
				ReplayID:      replayID,
				State:         StateIncomplete,
				SegmentNumber: number,
				Watermark:     chain.Watermark,
				Complete:      false,
			}, ErrFramesIncomplete
		}
		chain.Completed = true
		return VerifyResult{
			ReplayID:      replayID,
			State:         StateVerified,
			SegmentNumber: number,
			Watermark:     chain.Watermark,
			Complete:      true,
		}, nil
	}

	// More plan segments remain. If the next segment is already appended the
	// caller may verify it on the next call; otherwise delivery is lagging.
	if number >= len(chain.Segments) {
		return VerifyResult{
			ReplayID:      replayID,
			State:         StateIncomplete,
			SegmentNumber: number,
			Watermark:     chain.Watermark,
		}, ErrSegmentMissing
	}

	return VerifyResult{
		ReplayID:      replayID,
		State:         StateVerifying,
		SegmentNumber: number,
		Watermark:     chain.Watermark,
	}, nil
}

// Watermark returns the number of segments already verified in order.
func (v *ReplayDigestVerifier) Watermark(replayID string) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	chain, ok := v.replays[replayID]
	if !ok {
		return 0, ErrReplayNotFound
	}
	return chain.Watermark, nil
}

// ReportMismatch returns the recorded first digest mismatch, or a report with
// HasMismatch=false when the chain currently has no mismatch.
func (v *ReplayDigestVerifier) ReportMismatch(replayID string) (MismatchReport, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	chain, ok := v.replays[replayID]
	if !ok {
		return MismatchReport{}, ErrReplayNotFound
	}
	if chain.Mismatch == nil {
		return MismatchReport{ReplayID: replayID, HasMismatch: false}, nil
	}
	return *chain.Mismatch, nil
}

// Summary returns the compact conclusion for one replay.
func (v *ReplayDigestVerifier) Summary(replayID string) (ReplaySummary, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	chain, ok := v.replays[replayID]
	if !ok {
		return ReplaySummary{}, ErrReplayNotFound
	}
	return chain.summary(), nil
}

// SegmentAt returns the appended segment with the given 1-based number and its
// verification flag. Out-of-range or unknown replays report not found.
func (v *ReplayDigestVerifier) SegmentAt(replayID string, number int) (SegmentRecord, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	chain, ok := v.replays[replayID]
	if !ok || number < 1 || number > len(chain.Segments) {
		return SegmentRecord{}, false
	}
	return chain.Segments[number-1], true
}

// SegmentCount returns how many segments have been appended to one replay.
func (v *ReplayDigestVerifier) SegmentCount(replayID string) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	chain, ok := v.replays[replayID]
	if !ok {
		return 0, ErrReplayNotFound
	}
	return len(chain.Segments), nil
}

// CloseReplay freezes a replay against further appends and verification. It is
// idempotent: closing an already closed replay returns the same closed state.
func (v *ReplayDigestVerifier) CloseReplay(replayID string) (ReplayState, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	chain, ok := v.replays[replayID]
	if !ok {
		return ReplayState{}, ErrReplayNotFound
	}
	chain.Closed = true
	return chain.state(), nil
}

// Snapshot exports the replay plans, segment chains, watermarks and mismatch
// records as one JSON payload.
func (v *ReplayDigestVerifier) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	snapshot := snapshotData{
		Version: snapshotVersion,
		Config:  v.cfg,
		Replays: make([]*replayChain, 0, len(v.order)),
	}
	for _, replayID := range v.order {
		if chain := v.replays[replayID]; chain != nil {
			snapshot.Replays = append(snapshot.Replays, chain)
		}
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole verifier state from a snapshot. The payload is
// fully decoded and validated before the live state is touched, so a corrupt
// payload returns ErrBadSnapshot and leaves the current state intact.
func (v *ReplayDigestVerifier) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	replays, order, maxSeq, err := decodeSnapshot(&snapshot)
	if err != nil {
		return err
	}

	v.mu.Lock()
	v.replays = replays
	v.order = order
	v.seq = maxSeq
	v.mu.Unlock()
	return nil
}

// decodeSnapshot validates a decoded payload and builds the indexed state.
func decodeSnapshot(snapshot *snapshotData) (map[string]*replayChain, []string, int, error) {
	if snapshot.Version != snapshotVersion {
		return nil, nil, 0, ErrBadSnapshot
	}
	replays := make(map[string]*replayChain, len(snapshot.Replays))
	order := make([]string, 0, len(snapshot.Replays))
	maxSeq := 0

	for _, chain := range snapshot.Replays {
		if chain == nil || strings.TrimSpace(chain.ID) == "" {
			return nil, nil, 0, ErrBadSnapshot
		}
		if _, duplicate := replays[chain.ID]; duplicate {
			return nil, nil, 0, ErrBadSnapshot
		}
		if chain.Expected < 1 || chain.Total < 1 {
			return nil, nil, 0, ErrBadSnapshot
		}
		if len(chain.Segments) > chain.Expected {
			return nil, nil, 0, ErrBadSnapshot
		}
		if chain.Watermark < 0 || chain.Watermark > len(chain.Segments) {
			return nil, nil, 0, ErrBadSnapshot
		}
		for index := range chain.Segments {
			record := &chain.Segments[index]
			if record.Segment.Number != index+1 {
				return nil, nil, 0, ErrBadSnapshot
			}
			// The watermark is the single source of truth for verified flags.
			record.Verified = index < chain.Watermark
		}
		if chain.Seq > maxSeq {
			maxSeq = chain.Seq
		}
		replays[chain.ID] = chain
		order = append(order, chain.ID)
	}
	return replays, order, maxSeq, nil
}

// deriveState computes the current conclusion of a chain from its immutable
// plan, appended chain, watermark and mismatch record.
func (chain *replayChain) deriveState() string {
	switch {
	case chain.Closed:
		return StateClosed
	case chain.Mismatch != nil:
		return StateMismatch
	case chain.Watermark >= chain.Expected:
		if chain.Segments[chain.Expected-1].Segment.EndFrame == chain.Total {
			return StateVerified
		}
		return StateIncomplete
	case chain.Watermark < len(chain.Segments):
		return StateVerifying
	case chain.Watermark == 0:
		return StateUnverified
	default:
		return StateIncomplete
	}
}

// state builds the exported ReplayState snapshot of one chain.
func (chain *replayChain) state() ReplayState {
	state := chain.deriveState()
	return ReplayState{
		ReplayID:         chain.ID,
		State:            state,
		ExpectedSegments: chain.Expected,
		TotalFrames:      chain.Total,
		AppendedSegments: len(chain.Segments),
		Watermark:        chain.Watermark,
		Complete:         state == StateVerified || chain.Completed,
		CreatedSeq:       chain.Seq,
	}
}

// summary builds the exported ReplaySummary of one chain.
func (chain *replayChain) summary() ReplaySummary {
	summary := ReplaySummary{
		ReplayID:         chain.ID,
		State:            chain.deriveState(),
		ExpectedSegments: chain.Expected,
		AppendedSegments: len(chain.Segments),
		VerifiedSegments: chain.Watermark,
		TotalFrames:      chain.Total,
		Complete:         chain.Completed,
	}
	if chain.Watermark > 0 {
		summary.CoveredFrames = chain.Segments[chain.Watermark-1].Segment.EndFrame
	}
	if chain.Mismatch != nil {
		summary.MismatchSegment = chain.Mismatch.SegmentNumber
		summary.Complete = false
	}
	if summary.State == StateVerified {
		summary.Complete = true
	}
	return summary
}

// boundaryResult returns the idempotent conclusion once the watermark has
// reached the declared segment plan.
func (chain *replayChain) boundaryResult() VerifyResult {
	result := VerifyResult{
		ReplayID:      chain.ID,
		State:         StateIncomplete,
		SegmentNumber: chain.Watermark,
		Watermark:     chain.Watermark,
	}
	if chain.Watermark >= chain.Expected &&
		chain.Segments[chain.Expected-1].Segment.EndFrame == chain.Total {
		result.State = StateVerified
		result.Complete = true
	}
	return result
}

// boundaryError reports the coverage error for a plan whose digests all matched
// but whose last segment falls short of the declared total frame count.
func (chain *replayChain) boundaryError() error {
	if chain.Watermark >= chain.Expected &&
		chain.Segments[chain.Expected-1].Segment.EndFrame != chain.Total {
		return ErrFramesIncomplete
	}
	return nil
}
