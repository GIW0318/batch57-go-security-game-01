package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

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

// SignedCounterFanout splits one signed request into disjoint per-receiver
// counter ranges and enforces a monotonic watermark on each receiver.
type SignedCounterFanout struct {
	cfg    FanoutConfig
	grants map[string]*fanoutGrant
}

// NewSignedCounterFanout builds an empty fanout owner with the given limits.
func NewSignedCounterFanout(cfg FanoutConfig) *SignedCounterFanout {
	return &SignedCounterFanout{cfg: cfg, grants: make(map[string]*fanoutGrant)}
}

// Config returns the limits the owner was built with.
func (f *SignedCounterFanout) Config() FanoutConfig {
	return f.cfg
}

// Issue allocates all receiver ranges of one request atomically.
func (f *SignedCounterFanout) Issue(requestID string, total uint64, specs []RangeSpec) (Grant, error) {
	return Grant{}, errNotImplemented
}

// GrantOf returns one issued grant.
func (f *SignedCounterFanout) GrantOf(requestID string) (Grant, bool) {
	return Grant{}, false
}

// RangeOf returns one receiver range inside a request.
func (f *SignedCounterFanout) RangeOf(requestID, receiverID string) (RangeInfo, bool) {
	return RangeInfo{}, false
}

// Consume consumes one sequence inside the receiver's own range.
func (f *SignedCounterFanout) Consume(requestID, receiverID string, seq uint64) (ConsumeResult, error) {
	return ConsumeResult{}, errNotImplemented
}

// Watermark returns one receiver's current consuming watermark.
func (f *SignedCounterFanout) Watermark(requestID, receiverID string) (uint64, bool) {
	return 0, false
}

// ConsumedCount returns how many sequences one receiver accepted.
func (f *SignedCounterFanout) ConsumedCount(requestID, receiverID string) (int, bool) {
	return 0, false
}

// ReturnRange closes the unused tail of one receiver range.
func (f *SignedCounterFanout) ReturnRange(requestID, receiverID string) (RangeInfo, error) {
	return RangeInfo{}, errNotImplemented
}

// Close closes one request and every range under it.
func (f *SignedCounterFanout) Close(requestID string) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Rejections lists the rejected sequence attempts of one request.
func (f *SignedCounterFanout) Rejections(requestID string) []string {
	return nil
}

// Snapshot exports every grant with its range watermarks.
func (f *SignedCounterFanout) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (f *SignedCounterFanout) Restore(data []byte) error {
	return errNotImplemented
}
