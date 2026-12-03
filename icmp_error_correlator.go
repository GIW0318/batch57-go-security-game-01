package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidFlow   = errors.New("invalid flow registration")
	ErrFlowExists    = errors.New("flow already registered")
	ErrFlowLimit     = errors.New("flow limit reached")
	ErrFlowNotFound  = errors.New("flow not found")
	ErrInvalidSend   = errors.New("invalid send record")
	ErrInvalidReport = errors.New("invalid error report")
	ErrBadSnapshot   = errors.New("malformed correlator snapshot")
)

// Flow states.
const (
	FlowOpen      = "open"
	FlowSoftError = "soft_error"
	FlowClosed    = "closed"
)

// Error report kinds.
const (
	ErrorUnreachable   = "unreachable"
	ErrorFragmentation = "fragmentation"
)

// Decision reasons.
const (
	ReasonApplied         = "applied"
	ReasonDuplicate       = "duplicate"
	ReasonBudgetExhausted = "budget_exhausted"
	ReasonQuoteTooShort   = "quote_too_short"
	ReasonFlowUnknown     = "flow_unknown"
	ReasonFlowClosed      = "flow_closed"
	ReasonSendWindowMiss  = "send_window_miss"
)

// CorrelatorConfig carries the hard limits of the module.
type CorrelatorConfig struct {
	MaxFlows      int
	MaxSendWindow int
	BudgetLimit   int
	BudgetWindow  time.Duration
	MinQuoteBytes int
}

// FlowRecord is one local flow and its state.
type FlowRecord struct {
	FlowID     string
	LocalPort  int
	PeerAddr   string
	State      string
	ErrorCount int
	ClosedAt   time.Time
}

// SendRecord is one recorded outbound packet of a flow.
type SendRecord struct {
	FlowID     string
	SendNumber int
	PayloadLen int
	RecordedAt time.Time
}

// ErrorReport is one received error message quoting a packet.
type ErrorReport struct {
	Kind             string
	SourceAddr       string
	FlowID           string
	QuotedSendNumber int
	QuotedBytes      int
}

// Decision is the correlation verdict for one report.
type Decision struct {
	Applied    bool
	Duplicate  bool
	Reason     string
	FlowID     string
	FlowState  string
	BudgetUsed int
}

// IcmpErrorCorrelator correlates error reports with local send windows.
type IcmpErrorCorrelator struct {
	cfg CorrelatorConfig
	now time.Time
	mu  sync.Mutex
}

// NewIcmpErrorCorrelator builds an empty correlator with the given limits.
func NewIcmpErrorCorrelator(cfg CorrelatorConfig) *IcmpErrorCorrelator {
	return &IcmpErrorCorrelator{cfg: cfg}
}

// Config returns the limits the correlator was built with.
func (c *IcmpErrorCorrelator) Config() CorrelatorConfig {
	return c.cfg
}

// SetNow moves the module clock used for the budget window.
func (c *IcmpErrorCorrelator) SetNow(now time.Time) {
	c.now = now
}

// RegisterFlow records one local flow.
func (c *IcmpErrorCorrelator) RegisterFlow(flowID string, localPort int, peerAddr string) (FlowRecord, error) {
	return FlowRecord{}, errNotImplemented
}

// RecordSend remembers one outbound packet number of a flow.
func (c *IcmpErrorCorrelator) RecordSend(flowID string, sendNumber, payloadLen int) (FlowRecord, error) {
	return FlowRecord{}, errNotImplemented
}

// SendWindow lists the retained send records of one flow.
func (c *IcmpErrorCorrelator) SendWindow(flowID string) ([]SendRecord, error) {
	return nil, errNotImplemented
}

// ReceiveReport correlates one error report and decides what to apply.
func (c *IcmpErrorCorrelator) ReceiveReport(report ErrorReport) (Decision, error) {
	return Decision{}, errNotImplemented
}

// FlowOf returns one flow record.
func (c *IcmpErrorCorrelator) FlowOf(flowID string) (FlowRecord, bool) {
	return FlowRecord{}, false
}

// Flows lists every flow in stable order.
func (c *IcmpErrorCorrelator) Flows() []FlowRecord {
	return nil
}

// DiscardedCount reports how many reports were dropped without being applied.
func (c *IcmpErrorCorrelator) DiscardedCount() int {
	return 0
}

// BudgetUsage reports the processed report count of the current window.
func (c *IcmpErrorCorrelator) BudgetUsage() (int, int) {
	return 0, 0
}

// Snapshot exports flows, send windows, decisions and budget state.
func (c *IcmpErrorCorrelator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (c *IcmpErrorCorrelator) Restore(data []byte) error {
	return errNotImplemented
}
