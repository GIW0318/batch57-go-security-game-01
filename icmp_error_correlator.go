package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// reportDigest identifies one error message independently of its arrival.
type reportDigest struct {
	Kind             string `json:"kind"`
	SourceAddr       string `json:"source_addr"`
	FlowID           string `json:"flow_id"`
	QuotedSendNumber int    `json:"quoted_send_number"`
	QuotedBytes      int    `json:"quoted_bytes"`
}

// IcmpErrorCorrelator correlates error reports with local send windows.
type IcmpErrorCorrelator struct {
	cfg CorrelatorConfig
	now time.Time
	mu  sync.Mutex

	flows map[string]*flowState

	decided map[reportDigest]struct{}

	budgetWindowStart time.Time
	budgetUsed        int
	discarded         int
}

type flowState struct {
	record FlowRecord
	sends  map[int]SendRecord
}

// NewIcmpErrorCorrelator builds an empty correlator with the given limits.
func NewIcmpErrorCorrelator(cfg CorrelatorConfig) *IcmpErrorCorrelator {
	return &IcmpErrorCorrelator{
		cfg:     cfg,
		flows:   make(map[string]*flowState),
		decided: make(map[reportDigest]struct{}),
	}
}

// Config returns the limits the correlator was built with.
func (c *IcmpErrorCorrelator) Config() CorrelatorConfig {
	return c.cfg
}

// SetNow moves the module clock used for the budget window.
func (c *IcmpErrorCorrelator) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	c.now = now
	c.rollBudgetLocked()
}

// RegisterFlow records one local flow.
func (c *IcmpErrorCorrelator) RegisterFlow(flowID string, localPort int, peerAddr string) (FlowRecord, error) {
	if strings.TrimSpace(flowID) == "" || localPort < 1 || localPort > 65535 || strings.TrimSpace(peerAddr) == "" {
		return FlowRecord{}, ErrInvalidFlow
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	if _, ok := c.flows[flowID]; ok {
		return FlowRecord{}, ErrFlowExists
	}
	if len(c.flows) >= c.cfg.MaxFlows {
		return FlowRecord{}, ErrFlowLimit
	}

	record := FlowRecord{
		FlowID:    flowID,
		LocalPort: localPort,
		PeerAddr:  peerAddr,
		State:     FlowOpen,
	}
	c.flows[flowID] = &flowState{
		record: record,
		sends:  make(map[int]SendRecord),
	}
	return record, nil
}

// RecordSend remembers one outbound packet number of a flow.
func (c *IcmpErrorCorrelator) RecordSend(flowID string, sendNumber, payloadLen int) (FlowRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	flow, ok := c.flows[flowID]
	if !ok {
		return FlowRecord{}, ErrFlowNotFound
	}
	if sendNumber <= 0 || payloadLen < 0 {
		return FlowRecord{}, ErrInvalidSend
	}

	flow.sends[sendNumber] = SendRecord{
		FlowID:     flowID,
		SendNumber: sendNumber,
		PayloadLen: payloadLen,
		RecordedAt: c.now,
	}
	c.pruneSendsLocked(flow)
	return flow.record, nil
}

// SendWindow lists the retained send records of one flow.
func (c *IcmpErrorCorrelator) SendWindow(flowID string) ([]SendRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	flow, ok := c.flows[flowID]
	if !ok {
		return nil, ErrFlowNotFound
	}
	return sortedSends(flow.sends), nil
}

// ReceiveReport correlates one error report and decides what to apply.
func (c *IcmpErrorCorrelator) ReceiveReport(report ErrorReport) (Decision, error) {
	if !validReport(report) {
		return Decision{}, ErrInvalidReport
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	c.rollBudgetLocked()
	digest := digestOf(report)
	if _, seen := c.decided[digest]; seen {
		return c.decisionLocked(report, false, true, ReasonDuplicate), nil
	}
	c.decided[digest] = struct{}{}

	if c.budgetUsed >= c.cfg.BudgetLimit {
		c.discarded++
		return c.decisionLocked(report, false, false, ReasonBudgetExhausted), nil
	}

	if report.QuotedBytes < c.cfg.MinQuoteBytes {
		c.discarded++
		return c.decisionLocked(report, false, false, ReasonQuoteTooShort), nil
	}

	flow, ok := c.flows[report.FlowID]
	if !ok {
		c.discarded++
		return c.decisionLocked(report, false, false, ReasonFlowUnknown), nil
	}
	if flow.record.State == FlowClosed {
		c.discarded++
		return c.decisionLocked(report, false, false, ReasonFlowClosed), nil
	}
	if !sendNumberInWindow(flow.sends, report.QuotedSendNumber) {
		c.discarded++
		return c.decisionLocked(report, false, false, ReasonSendWindowMiss), nil
	}

	c.budgetUsed++
	flow.record.ErrorCount++
	switch report.Kind {
	case ErrorUnreachable:
		flow.record.State = FlowClosed
		flow.record.ClosedAt = c.now
	case ErrorFragmentation:
		flow.record.State = FlowSoftError
		flow.record.ClosedAt = time.Time{}
	}

	return Decision{
		Applied:    true,
		Reason:     ReasonApplied,
		FlowID:     report.FlowID,
		FlowState:  flow.record.State,
		BudgetUsed: c.budgetUsed,
	}, nil
}

// FlowOf returns one flow record.
func (c *IcmpErrorCorrelator) FlowOf(flowID string) (FlowRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	flow, ok := c.flows[flowID]
	if !ok {
		return FlowRecord{}, false
	}
	return flow.record, true
}

// Flows lists every flow in stable order.
func (c *IcmpErrorCorrelator) Flows() []FlowRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	records := make([]FlowRecord, 0, len(c.flows))
	for _, flow := range c.flows {
		records = append(records, flow.record)
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].FlowID < records[j].FlowID
	})
	return records
}

// DiscardedCount reports how many reports were dropped without being applied.
func (c *IcmpErrorCorrelator) DiscardedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	return c.discarded
}

// BudgetUsage reports the processed report count of the current window.
func (c *IcmpErrorCorrelator) BudgetUsage() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	c.rollBudgetLocked()
	return c.budgetUsed, c.cfg.BudgetLimit
}

type snapshotFlow struct {
	Flow  FlowRecord   `json:"flow"`
	Sends []SendRecord `json:"sends"`
}

type snapshotState struct {
	Now               time.Time      `json:"now"`
	BudgetWindowStart time.Time      `json:"budget_window_start"`
	BudgetUsed        int            `json:"budget_used"`
	Discarded         int            `json:"discarded"`
	Flows             []snapshotFlow `json:"flows"`
	Decisions         []reportDigest `json:"decisions"`
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

const snapshotVersion = 1

// Snapshot exports flows, send windows, decisions and budget state.
func (c *IcmpErrorCorrelator) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	c.rollBudgetLocked()

	state := snapshotState{
		Now:               c.now,
		BudgetWindowStart: c.budgetWindowStart,
		BudgetUsed:        c.budgetUsed,
		Discarded:         c.discarded,
	}

	flowIDs := make([]string, 0, len(c.flows))
	for flowID := range c.flows {
		flowIDs = append(flowIDs, flowID)
	}
	sort.Strings(flowIDs)
	for _, flowID := range flowIDs {
		flow := c.flows[flowID]
		state.Flows = append(state.Flows, snapshotFlow{
			Flow:  flow.record,
			Sends: sortedSends(flow.sends),
		})
	}

	state.Decisions = make([]reportDigest, 0, len(c.decided))
	for digest := range c.decided {
		state.Decisions = append(state.Decisions, digest)
	}
	sortDigests(state.Decisions)

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	}
	return json.Marshal(envelope)
}

// Restore loads a snapshot atomically.
func (c *IcmpErrorCorrelator) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.Payload) == 0 || envelope.Checksum == "" {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	checksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || !bytes.Equal(sum[:], checksum) {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return ErrBadSnapshot
	}

	flows, decided, err := c.buildRestoredStateLocked(state)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	c.now = state.Now
	c.budgetWindowStart = state.BudgetWindowStart
	c.budgetUsed = state.BudgetUsed
	c.discarded = state.Discarded
	c.flows = flows
	c.decided = decided
	return nil
}

func (c *IcmpErrorCorrelator) buildRestoredStateLocked(state snapshotState) (map[string]*flowState, map[reportDigest]struct{}, error) {
	if state.BudgetUsed < 0 || state.Discarded < 0 {
		return nil, nil, fmt.Errorf("negative counter")
	}

	maxFlows := c.cfg.MaxFlows
	if maxFlows < 0 {
		maxFlows = 0
	}
	if len(state.Flows) > maxFlows {
		return nil, nil, fmt.Errorf("flow limit exceeded")
	}

	flows := make(map[string]*flowState, len(state.Flows))
	for _, restored := range state.Flows {
		record := restored.Flow
		if strings.TrimSpace(record.FlowID) == "" || record.LocalPort < 1 || record.LocalPort > 65535 || strings.TrimSpace(record.PeerAddr) == "" {
			return nil, nil, fmt.Errorf("invalid restored flow")
		}
		if record.State != FlowOpen && record.State != FlowSoftError && record.State != FlowClosed {
			return nil, nil, fmt.Errorf("invalid restored flow state")
		}
		if record.ErrorCount < 0 {
			return nil, nil, fmt.Errorf("invalid restored error count")
		}
		if _, exists := flows[record.FlowID]; exists {
			return nil, nil, fmt.Errorf("duplicate restored flow")
		}

		maxSends := c.cfg.MaxSendWindow
		if maxSends < 0 {
			maxSends = 0
		}
		if len(restored.Sends) > maxSends {
			return nil, nil, fmt.Errorf("send window limit exceeded")
		}
		flow := &flowState{
			record: record,
			sends:  make(map[int]SendRecord, len(restored.Sends)),
		}
		for _, send := range restored.Sends {
			if send.FlowID != record.FlowID || send.SendNumber <= 0 || send.PayloadLen < 0 {
				return nil, nil, fmt.Errorf("invalid restored send")
			}
			if _, exists := flow.sends[send.SendNumber]; exists {
				return nil, nil, fmt.Errorf("duplicate restored send")
			}
			flow.sends[send.SendNumber] = send
		}
		flows[record.FlowID] = flow
	}

	decided := make(map[reportDigest]struct{}, len(state.Decisions))
	for _, digest := range state.Decisions {
		if digest.Kind != ErrorUnreachable && digest.Kind != ErrorFragmentation {
			return nil, nil, fmt.Errorf("invalid restored decision")
		}
		if strings.TrimSpace(digest.SourceAddr) == "" || strings.TrimSpace(digest.FlowID) == "" || digest.QuotedSendNumber <= 0 || digest.QuotedBytes < 0 {
			return nil, nil, fmt.Errorf("invalid restored decision")
		}
		if _, exists := decided[digest]; exists {
			return nil, nil, fmt.Errorf("duplicate restored decision")
		}
		decided[digest] = struct{}{}
	}

	return flows, decided, nil
}

func (c *IcmpErrorCorrelator) initLocked() {
	if c.flows == nil {
		c.flows = make(map[string]*flowState)
	}
	if c.decided == nil {
		c.decided = make(map[reportDigest]struct{})
	}
}

func (c *IcmpErrorCorrelator) rollBudgetLocked() {
	if c.cfg.BudgetWindow <= 0 {
		return
	}
	start := c.now.Truncate(c.cfg.BudgetWindow)
	if !c.budgetWindowStart.Equal(start) {
		c.budgetWindowStart = start
		c.budgetUsed = 0
	}
}

func (c *IcmpErrorCorrelator) pruneSendsLocked(flow *flowState) {
	maxSends := c.cfg.MaxSendWindow
	if maxSends < 0 {
		maxSends = 0
	}
	for len(flow.sends) > maxSends {
		minNumber := 0
		for number := range flow.sends {
			if minNumber == 0 || number < minNumber {
				minNumber = number
			}
		}
		delete(flow.sends, minNumber)
	}
}

func (c *IcmpErrorCorrelator) decisionLocked(report ErrorReport, applied, duplicate bool, reason string) Decision {
	state := ""
	if flow, ok := c.flows[report.FlowID]; ok {
		state = flow.record.State
	}
	return Decision{
		Applied:    applied,
		Duplicate:  duplicate,
		Reason:     reason,
		FlowID:     report.FlowID,
		FlowState:  state,
		BudgetUsed: c.budgetUsed,
	}
}

func validReport(report ErrorReport) bool {
	if report.Kind != ErrorUnreachable && report.Kind != ErrorFragmentation {
		return false
	}
	return strings.TrimSpace(report.SourceAddr) != "" &&
		strings.TrimSpace(report.FlowID) != "" &&
		report.QuotedSendNumber > 0 &&
		report.QuotedBytes >= 0
}

func digestOf(report ErrorReport) reportDigest {
	return reportDigest{
		Kind:             report.Kind,
		SourceAddr:       report.SourceAddr,
		FlowID:           report.FlowID,
		QuotedSendNumber: report.QuotedSendNumber,
		QuotedBytes:      report.QuotedBytes,
	}
}

func sortedSends(sends map[int]SendRecord) []SendRecord {
	records := make([]SendRecord, 0, len(sends))
	for _, send := range sends {
		records = append(records, send)
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].SendNumber < records[j].SendNumber
	})
	return records
}

func sendNumberInWindow(sends map[int]SendRecord, sendNumber int) bool {
	if len(sends) == 0 {
		return false
	}
	minNumber, maxNumber := 0, 0
	for number := range sends {
		if minNumber == 0 || number < minNumber {
			minNumber = number
		}
		if number > maxNumber {
			maxNumber = number
		}
	}
	return sendNumber >= minNumber && sendNumber <= maxNumber
}

func sortDigests(digests []reportDigest) {
	sort.Slice(digests, func(i, j int) bool {
		a, b := digests[i], digests[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.SourceAddr != b.SourceAddr {
			return a.SourceAddr < b.SourceAddr
		}
		if a.FlowID != b.FlowID {
			return a.FlowID < b.FlowID
		}
		if a.QuotedSendNumber != b.QuotedSendNumber {
			return a.QuotedSendNumber < b.QuotedSendNumber
		}
		return a.QuotedBytes < b.QuotedBytes
	})
}
