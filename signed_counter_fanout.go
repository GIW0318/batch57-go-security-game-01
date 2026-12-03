package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Configuration, range and consumption errors.
var (
	ErrBadConfig         = errors.New("invalid fanout config")
	ErrInvalidRequest    = errors.New("invalid request id")
	ErrRequestExists     = errors.New("request already issued")
	ErrRequestNotFound   = errors.New("request not found")
	ErrInvalidReceiver   = errors.New("invalid receiver id")
	ErrDuplicateReceiver = errors.New("duplicate receiver")
	ErrInvalidRange      = errors.New("invalid counter range")
	ErrRangeOverlap      = errors.New("counter ranges overlap")
	ErrCounterLimit      = errors.New("counter total over limit")
	ErrReceiverLimit     = errors.New("receiver count over limit")
	ErrReceiverNotFound  = errors.New("receiver not found")
	ErrRangeClosed       = errors.New("counter range closed")
	ErrRequestClosed     = errors.New("request closed")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// Range states.
const (
	RangeIssued    = "issued"
	RangePartial   = "partial"
	RangeExhausted = "exhausted"
	RangeClosed    = "closed"
)

// Consumption reasons.
const (
	ReasonOK             = "ok"
	ReasonDuplicate      = "duplicate"
	ReasonBelowWatermark = "below_watermark"
	ReasonOutOfRange     = "out_of_range"
)

// FanoutConfig carries the hard limits of one fanout owner.
type FanoutConfig struct {
	MaxReceivers int
	MaxCounter   uint64
}

// RangeSpec is one requested counter range for one receiver.
type RangeSpec struct {
	ReceiverID string
	Start      uint64
	End        uint64
}

// RangeInfo is the live state of one receiver range.
type RangeInfo struct {
	ReceiverID string
	Start      uint64
	End        uint64
	Consumed   int
	Watermark  uint64
	State      string
}

// Grant is one issued request with all receiver ranges.
type Grant struct {
	RequestID string
	Total     uint64
	Ranges    []RangeInfo
	Closed    bool
}

// ConsumeResult reports the outcome of one counter consumption.
type ConsumeResult struct {
	ReceiverID string
	Sequence   uint64
	Accepted   bool
	Duplicate  bool
	Reason     string
	Watermark  uint64
}

type fanoutGrant struct {
	RequestID  string
	Total      uint64
	Closed     bool
	Ranges     []RangeInfo
	Rejections []string
}

// snapshotEnvelope is the exported snapshot shape. Field names mirror the
// public struct fields so hand-written and produced payloads share schema.
type snapshotEnvelope struct {
	Grants []*fanoutGrant `json:"Grants"`
}

// SignedCounterFanout splits one signed request into disjoint per-receiver
// counter ranges and enforces a monotonic watermark on each receiver.
type SignedCounterFanout struct {
	mu     sync.Mutex
	cfg    FanoutConfig
	grants map[string]*fanoutGrant
}

// NewSignedCounterFanout builds an empty fanout owner with the given limits.
func NewSignedCounterFanout(cfg FanoutConfig) *SignedCounterFanout {
	return &SignedCounterFanout{
		cfg:    cfg,
		grants: make(map[string]*fanoutGrant),
	}
}

// Config returns the limits the owner was built with.
func (f *SignedCounterFanout) Config() FanoutConfig {
	return f.cfg
}

func isBlankID(id string) bool {
	return strings.TrimSpace(id) == ""
}

// grantView returns a value copy of a grant so callers cannot mutate live
// state through the returned slice.
func grantView(g *fanoutGrant) Grant {
	ranges := make([]RangeInfo, len(g.Ranges))
	copy(ranges, g.Ranges)
	return Grant{
		RequestID: g.RequestID,
		Total:     g.Total,
		Ranges:    ranges,
		Closed:    g.Closed,
	}
}

// findRange returns the live range slot for a receiver. Callers must hold
// f.mu. The returned pointer stays valid because range slices are never
// resized after a grant is inserted.
func findRange(g *fanoutGrant, receiverID string) *RangeInfo {
	for i := range g.Ranges {
		if g.Ranges[i].ReceiverID == receiverID {
			return &g.Ranges[i]
		}
	}
	return nil
}

func appendRejection(g *fanoutGrant, receiverID string, seq uint64, reason string) {
	g.Rejections = append(g.Rejections, fmt.Sprintf(
		"request=%s receiver=%s seq=%d reason=%s",
		g.RequestID, receiverID, seq, reason,
	))
}

// Issue allocates all receiver ranges of one request atomically: every
// check runs before the grant is inserted, so a failed issue leaves no
// range or half-grant behind.
func (f *SignedCounterFanout) Issue(requestID string, total uint64, specs []RangeSpec) (Grant, error) {
	if isBlankID(requestID) {
		return Grant{}, ErrInvalidRequest
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, exists := f.grants[requestID]; exists {
		return Grant{}, ErrRequestExists
	}

	if total == 0 || total > f.cfg.MaxCounter {
		return Grant{}, ErrCounterLimit
	}
	if len(specs) > f.cfg.MaxReceivers {
		return Grant{}, ErrReceiverLimit
	}

	ranges := make([]RangeInfo, 0, len(specs))
	seenReceivers := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		if isBlankID(spec.ReceiverID) {
			return Grant{}, ErrInvalidReceiver
		}
		if _, duplicated := seenReceivers[spec.ReceiverID]; duplicated {
			return Grant{}, ErrDuplicateReceiver
		}
		seenReceivers[spec.ReceiverID] = struct{}{}

		if spec.Start == 0 || spec.End < spec.Start || spec.End > total {
			return Grant{}, ErrInvalidRange
		}

		ranges = append(ranges, RangeInfo{
			ReceiverID: spec.ReceiverID,
			Start:      spec.Start,
			End:        spec.End,
			Consumed:   0,
			Watermark:  0,
			State:      RangeIssued,
		})
	}

	// Inclusive integer intervals overlap when neither ends before the
	// other starts. Gaps between ranges are allowed and stay unallocated.
	for i := 0; i < len(ranges); i++ {
		for j := i + 1; j < len(ranges); j++ {
			if ranges[i].Start <= ranges[j].End && ranges[j].Start <= ranges[i].End {
				return Grant{}, ErrRangeOverlap
			}
		}
	}

	grant := &fanoutGrant{
		RequestID: requestID,
		Total:     total,
		Ranges:    ranges,
	}
	f.grants[requestID] = grant
	return grantView(grant), nil
}

// GrantOf returns one issued grant.
func (f *SignedCounterFanout) GrantOf(requestID string) (Grant, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	grant, ok := f.grants[requestID]
	if !ok {
		return Grant{}, false
	}
	return grantView(grant), true
}

// RangeOf returns one receiver range inside a request.
func (f *SignedCounterFanout) RangeOf(requestID, receiverID string) (RangeInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	grant, ok := f.grants[requestID]
	if !ok {
		return RangeInfo{}, false
	}
	rng := findRange(grant, receiverID)
	if rng == nil {
		return RangeInfo{}, false
	}
	return *rng, true
}

// Consume consumes one sequence inside the receiver's own range. The whole
// decision and watermark advance happen under one lock, so a sequence can
// only produce one valid consumption.
func (f *SignedCounterFanout) Consume(requestID, receiverID string, seq uint64) (ConsumeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	grant, ok := f.grants[requestID]
	if !ok {
		return ConsumeResult{}, ErrRequestNotFound
	}
	if grant.Closed {
		return ConsumeResult{}, ErrRequestClosed
	}
	rng := findRange(grant, receiverID)
	if rng == nil {
		return ConsumeResult{}, ErrReceiverNotFound
	}

	result := ConsumeResult{
		ReceiverID: receiverID,
		Sequence:   seq,
		Watermark:  rng.Watermark,
	}

	if rng.State == RangeClosed {
		return result, ErrRangeClosed
	}

	// Range membership is decided first: a sequence outside this receiver's
	// own interval never touches the watermark.
	if seq < rng.Start || seq > rng.End {
		appendRejection(grant, receiverID, seq, ReasonOutOfRange)
		result.Reason = ReasonOutOfRange
		return result, nil
	}

	// Exactly the current high-water mark is an idempotent redelivery,
	// including the losing side of two concurrent submissions of one seq.
	if seq == rng.Watermark {
		result.Accepted = true
		result.Duplicate = true
		result.Reason = ReasonDuplicate
		return result, nil
	}

	// Anything below the high-water mark is a replay of an older sequence.
	if seq < rng.Watermark {
		appendRejection(grant, receiverID, seq, ReasonBelowWatermark)
		result.Reason = ReasonBelowWatermark
		return result, nil
	}

	// seq > watermark and inside the range: the single valid consumption.
	rng.Watermark = seq
	rng.Consumed++
	if seq == rng.End {
		rng.State = RangeExhausted
	} else {
		rng.State = RangePartial
	}

	result.Accepted = true
	result.Reason = ReasonOK
	result.Watermark = seq
	return result, nil
}

// Watermark returns one receiver's current consuming watermark.
func (f *SignedCounterFanout) Watermark(requestID, receiverID string) (uint64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	grant, ok := f.grants[requestID]
	if !ok {
		return 0, false
	}
	rng := findRange(grant, receiverID)
	if rng == nil {
		return 0, false
	}
	return rng.Watermark, true
}

// ConsumedCount returns how many sequences one receiver accepted.
func (f *SignedCounterFanout) ConsumedCount(requestID, receiverID string) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	grant, ok := f.grants[requestID]
	if !ok {
		return 0, false
	}
	rng := findRange(grant, receiverID)
	if rng == nil {
		return 0, false
	}
	return rng.Consumed, true
}

// ReturnRange closes the unused tail of one receiver range. An already
// closed range is reported as ErrRangeClosed; an exhausted range simply
// moves to closed without ever regressing to partial.
func (f *SignedCounterFanout) ReturnRange(requestID, receiverID string) (RangeInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	grant, ok := f.grants[requestID]
	if !ok {
		return RangeInfo{}, ErrRequestNotFound
	}
	if grant.Closed {
		return RangeInfo{}, ErrRequestClosed
	}
	rng := findRange(grant, receiverID)
	if rng == nil {
		return RangeInfo{}, ErrReceiverNotFound
	}
	if rng.State == RangeClosed {
		return RangeInfo{}, ErrRangeClosed
	}

	rng.State = RangeClosed
	return *rng, nil
}

// Close closes one request and every range under it. Closing an already
// closed request returns the same closed credential without error.
func (f *SignedCounterFanout) Close(requestID string) (Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	grant, ok := f.grants[requestID]
	if !ok {
		return Grant{}, ErrRequestNotFound
	}
	if grant.Closed {
		return grantView(grant), nil
	}

	grant.Closed = true
	for i := range grant.Ranges {
		grant.Ranges[i].State = RangeClosed
	}
	return grantView(grant), nil
}

// Rejections lists the rejected sequence attempts of one request in
// chronological order across all of its receivers.
func (f *SignedCounterFanout) Rejections(requestID string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	grant, ok := f.grants[requestID]
	if !ok || len(grant.Rejections) == 0 {
		return nil
	}
	rejections := make([]string, len(grant.Rejections))
	copy(rejections, grant.Rejections)
	return rejections
}

// Snapshot exports every grant with its range boundaries, watermarks,
// consumed counts, range states and rejection records.
func (f *SignedCounterFanout) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	envelope := snapshotEnvelope{Grants: make([]*fanoutGrant, 0, len(f.grants))}
	for _, grant := range f.grants {
		envelope.Grants = append(envelope.Grants, grant)
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("marshal signed counter snapshot: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot atomically. The payload is fully decoded and
// validated before the live map is swapped, so a corrupt payload leaves
// every existing request and watermark untouched.
func (f *SignedCounterFanout) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotEnvelope(&envelope); err != nil {
		return ErrBadSnapshot
	}

	restored := make(map[string]*fanoutGrant, len(envelope.Grants))
	for _, grant := range envelope.Grants {
		restored[grant.RequestID] = grant
	}

	f.mu.Lock()
	f.grants = restored
	f.mu.Unlock()
	return nil
}

// validateSnapshotEnvelope checks structural and state-machine consistency
// of a decoded snapshot without touching the live fanout.
func validateSnapshotEnvelope(envelope *snapshotEnvelope) error {
	seenRequests := make(map[string]struct{}, len(envelope.Grants))
	for _, grant := range envelope.Grants {
		if grant == nil {
			return ErrBadSnapshot
		}
		if isBlankID(grant.RequestID) {
			return ErrBadSnapshot
		}
		if _, duplicated := seenRequests[grant.RequestID]; duplicated {
			return ErrBadSnapshot
		}
		seenRequests[grant.RequestID] = struct{}{}

		if grant.Total == 0 {
			return ErrBadSnapshot
		}

		seenReceivers := make(map[string]struct{}, len(grant.Ranges))
		for i := range grant.Ranges {
			rng := &grant.Ranges[i]
			if isBlankID(rng.ReceiverID) {
				return ErrBadSnapshot
			}
			if _, duplicated := seenReceivers[rng.ReceiverID]; duplicated {
				return ErrBadSnapshot
			}
			seenReceivers[rng.ReceiverID] = struct{}{}

			if rng.Start == 0 || rng.End < rng.Start || rng.End > grant.Total {
				return ErrBadSnapshot
			}
			if rng.Watermark > rng.End {
				return ErrBadSnapshot
			}
			// Every accepted consumption advanced the watermark to a strictly
			// larger positive sequence, so the count can never exceed it.
			if rng.Consumed < 0 || uint64(rng.Consumed) > rng.Watermark {
				return ErrBadSnapshot
			}

			switch rng.State {
			case RangeIssued:
				if rng.Watermark != 0 || rng.Consumed != 0 {
					return ErrBadSnapshot
				}
			case RangePartial:
				if rng.Watermark == 0 || rng.Watermark < rng.Start || rng.Watermark >= rng.End {
					return ErrBadSnapshot
				}
			case RangeExhausted:
				if rng.Watermark != rng.End {
					return ErrBadSnapshot
				}
			case RangeClosed:
				// A closed tail may carry any watermark inside [Start, End].
			default:
				return ErrBadSnapshot
			}
		}

		for i := 0; i < len(grant.Ranges); i++ {
			for j := i + 1; j < len(grant.Ranges); j++ {
				left := grant.Ranges[i]
				right := grant.Ranges[j]
				if left.Start <= right.End && right.Start <= left.End {
					return ErrBadSnapshot
				}
			}
		}

		if grant.Closed {
			for i := range grant.Ranges {
				if grant.Ranges[i].State != RangeClosed {
					return ErrBadSnapshot
				}
			}
		}
	}
	return nil
}
