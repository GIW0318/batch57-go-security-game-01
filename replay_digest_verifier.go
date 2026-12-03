package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks behaviour that the package does not provide yet.
var errNotImplemented = errors.New("not implemented")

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

// ReplayDigestVerifier owns replays, their segment chains and verification progress.
type ReplayDigestVerifier struct {
	cfg VerifierConfig
	mu  sync.Mutex
}

// NewReplayDigestVerifier builds an empty verifier with the given limits.
func NewReplayDigestVerifier(cfg VerifierConfig) *ReplayDigestVerifier {
	return &ReplayDigestVerifier{cfg: cfg}
}

// Config returns the limits the verifier was built with.
func (v *ReplayDigestVerifier) Config() VerifierConfig {
	return v.cfg
}

// SegmentDigest derives the canonical digest of one segment.
func SegmentDigest(segment ReplaySegment) string {
	return ""
}

// OpenReplay registers one replay plan with its expected segment and frame counts.
func (v *ReplayDigestVerifier) OpenReplay(replayID string, expectedSegments, totalFrames int) (ReplayState, error) {
	return ReplayState{}, errNotImplemented
}

// AppendSegment appends the next contiguous segment of one replay.
func (v *ReplayDigestVerifier) AppendSegment(replayID string, segment ReplaySegment) (SegmentRecord, error) {
	return SegmentRecord{}, errNotImplemented
}

// VerifyNext verifies the next segment in frame order.
func (v *ReplayDigestVerifier) VerifyNext(replayID string) (VerifyResult, error) {
	return VerifyResult{}, errNotImplemented
}

// Watermark returns the number of verified segments of one replay.
func (v *ReplayDigestVerifier) Watermark(replayID string) (int, error) {
	return 0, errNotImplemented
}

// ReportMismatch returns the first digest mismatch of one replay.
func (v *ReplayDigestVerifier) ReportMismatch(replayID string) (MismatchReport, error) {
	return MismatchReport{}, errNotImplemented
}

// Summary returns the conclusion for one replay.
func (v *ReplayDigestVerifier) Summary(replayID string) (ReplaySummary, error) {
	return ReplaySummary{}, errNotImplemented
}

// SegmentAt returns one appended segment by its 1-based number.
func (v *ReplayDigestVerifier) SegmentAt(replayID string, number int) (SegmentRecord, bool) {
	return SegmentRecord{}, false
}

// SegmentCount returns how many segments were appended to one replay.
func (v *ReplayDigestVerifier) SegmentCount(replayID string) (int, error) {
	return 0, errNotImplemented
}

// CloseReplay freezes one replay against further appends and verification.
func (v *ReplayDigestVerifier) CloseReplay(replayID string) (ReplayState, error) {
	return ReplayState{}, errNotImplemented
}

// Snapshot exports every replay, its segments and the verification progress.
func (v *ReplayDigestVerifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole verifier state from a snapshot atomically.
func (v *ReplayDigestVerifier) Restore(data []byte) error {
	return errNotImplemented
}
