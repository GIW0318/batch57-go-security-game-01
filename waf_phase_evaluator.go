package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidRule    = errors.New("invalid waf rule")
	ErrRuleExists     = errors.New("waf rule already exists")
	ErrRuleLimit      = errors.New("waf rule limit reached")
	ErrInvalidPhase   = errors.New("invalid waf phase")
	ErrInvalidRequest = errors.New("invalid waf request")
	ErrRequestExists  = errors.New("waf request already evaluated")
	ErrRequestLimit   = errors.New("waf request limit reached")
	ErrBadSnapshot    = errors.New("malformed waf snapshot")
)

// Rule actions and verdict actions.
const (
	ActionBlock = "block"
	ActionAllow = "allow"
	ActionScore = "score"

	VerdictAllow = "allow"
	VerdictBlock = "block"
)

// Skip reasons recorded in the evaluation trace.
const (
	ReasonAllow   = "allow"
	ReasonBlocked = "blocked"
	ReasonScore   = "score"
)

// WafConfig carries the phase order and the hard limits of the evaluator.
type WafConfig struct {
	Phases         []string
	ScoreThreshold int
	MaxRules       int
	MaxRequests    int
}

// WafRule is one rule of one phase.
type WafRule struct {
	ID         string
	Phase      string
	Priority   int
	Action     string
	Score      int
	Match      string
	Generation int
}

// WafRequest is one request surface to evaluate.
type WafRequest struct {
	ID     string
	Method string
	Path   string
	Body   string
}

// WafVerdict is the final decision for one request.
type WafVerdict struct {
	RequestID    string
	Generation   int
	Action       string
	BlockedBy    string
	Phase        string
	Score        int
	ScoreBlocked bool
	Evaluated    int
}

// TraceEntry is one rule visited during evaluation.
type TraceEntry struct {
	RuleID   string
	Phase    string
	Priority int
	Action   string
	Matched  bool
	Skipped  bool
	Reason   string
	Score    int
}

// SkippedRule is one rule that was not evaluated and why.
type SkippedRule struct {
	RuleID string
	Phase  string
	Reason string
}

type requestRecord struct {
	Verdict    WafVerdict
	Trace      []TraceEntry
	InProgress bool
}

// WafPhaseEvaluator owns the rule set generations and per-request traces.
type WafPhaseEvaluator struct {
	mu         sync.Mutex
	cfg        WafConfig
	rules      []WafRule
	generation int
	requests   map[string]*requestRecord
}

// NewWafPhaseEvaluator builds an evaluator at generation one.
func NewWafPhaseEvaluator(cfg WafConfig) *WafPhaseEvaluator {
	if len(cfg.Phases) == 0 {
		cfg.Phases = []string{"headers", "body"}
	}
	cfg.Phases = append([]string(nil), cfg.Phases...)
	return &WafPhaseEvaluator{cfg: cfg, requests: make(map[string]*requestRecord)}
}

// Config returns the phase order and limits of the evaluator.
func (e *WafPhaseEvaluator) Config() WafConfig {
	cfg := e.cfg
	cfg.Phases = append([]string(nil), e.cfg.Phases...)
	return cfg
}

// Generation returns the current rule set generation.
func (e *WafPhaseEvaluator) Generation() int {
	return 0
}

// RegisterRule appends one rule to the current rule set.
func (e *WafPhaseEvaluator) RegisterRule(rule WafRule) (WafRule, error) {
	return WafRule{}, errNotImplemented
}

// RuleStateOf returns one registered rule.
func (e *WafPhaseEvaluator) RuleStateOf(ruleID string) (WafRule, bool) {
	return WafRule{}, false
}

// Rules returns the registered rules in registration order.
func (e *WafPhaseEvaluator) Rules() []WafRule {
	return nil
}

// ReplaceRuleSet atomically installs a new rule set and one new generation.
func (e *WafPhaseEvaluator) ReplaceRuleSet(rules []WafRule) (int, error) {
	return 0, errNotImplemented
}

// Evaluate runs one request through the pinned rule set generation.
func (e *WafPhaseEvaluator) Evaluate(req WafRequest) (WafVerdict, error) {
	return WafVerdict{}, errNotImplemented
}

// VerdictOf returns the stored verdict of one request.
func (e *WafPhaseEvaluator) VerdictOf(requestID string) (WafVerdict, bool) {
	return WafVerdict{}, false
}

// Trace returns the full evaluation trace of one request.
func (e *WafPhaseEvaluator) Trace(requestID string) ([]TraceEntry, bool) {
	return nil, false
}

// SkippedRules lists the rules that evaluation did not reach.
func (e *WafPhaseEvaluator) SkippedRules(requestID string) []SkippedRule {
	return nil
}

// Snapshot exports rules, generation and every stored trace.
func (e *WafPhaseEvaluator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (e *WafPhaseEvaluator) Restore(data []byte) error {
	return errNotImplemented
}
