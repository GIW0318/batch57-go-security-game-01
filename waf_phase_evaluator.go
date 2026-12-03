package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch57-go-safety-vuln-07/waf-phase-evaluator"
	snapshotVersion = 1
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

type snapshotRequest struct {
	ID      string       `json:"id"`
	Verdict WafVerdict   `json:"verdict"`
	Trace   []TraceEntry `json:"trace"`
}

type snapshotEnvelope struct {
	Magic      string            `json:"magic"`
	Version    int               `json:"version"`
	Config     WafConfig         `json:"config"`
	Generation int               `json:"generation"`
	Rules      []WafRule         `json:"rules"`
	Requests   []snapshotRequest `json:"requests"`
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
	return &WafPhaseEvaluator{
		cfg:        cfg,
		generation: 1,
		requests:   make(map[string]*requestRecord),
	}
}

// Config returns the phase order and limits of the evaluator.
func (e *WafPhaseEvaluator) Config() WafConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	cfg := e.cfg
	cfg.Phases = append([]string(nil), e.cfg.Phases...)
	return cfg
}

// Generation returns the current rule set generation.
func (e *WafPhaseEvaluator) Generation() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.generation
}

// validateRule canonicalizes and checks one rule against the declared phases.
func validateRule(rule WafRule, phases []string) (WafRule, error) {
	rule.ID = strings.TrimSpace(rule.ID)
	if rule.ID == "" {
		return WafRule{}, ErrInvalidRule
	}

	phaseKnown := false
	for _, phase := range phases {
		if rule.Phase == phase {
			phaseKnown = true
			break
		}
	}
	if !phaseKnown {
		return WafRule{}, ErrInvalidPhase
	}

	if rule.Priority < 0 {
		return WafRule{}, ErrInvalidRule
	}

	switch rule.Action {
	case ActionBlock, ActionAllow, ActionScore:
	default:
		return WafRule{}, ErrInvalidRule
	}

	if rule.Action == ActionScore {
		if rule.Score <= 0 {
			return WafRule{}, ErrInvalidRule
		}
	} else if rule.Score != 0 {
		return WafRule{}, ErrInvalidRule
	}

	return rule, nil
}

func (e *WafPhaseEvaluator) ruleIDExists(id string) bool {
	for _, rule := range e.rules {
		if rule.ID == id {
			return true
		}
	}
	return false
}

// RegisterRule appends one rule to the current rule set.
func (e *WafPhaseEvaluator) RegisterRule(rule WafRule) (WafRule, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	canonical, err := validateRule(rule, e.cfg.Phases)
	if err != nil {
		return WafRule{}, err
	}
	if e.ruleIDExists(canonical.ID) {
		return WafRule{}, ErrRuleExists
	}
	if e.cfg.MaxRules > 0 && len(e.rules) >= e.cfg.MaxRules {
		return WafRule{}, ErrRuleLimit
	}

	canonical.Generation = e.generation
	e.rules = append(e.rules, canonical)
	return canonical, nil
}

// RuleStateOf returns one registered rule.
func (e *WafPhaseEvaluator) RuleStateOf(ruleID string) (WafRule, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	id := strings.TrimSpace(ruleID)
	for _, rule := range e.rules {
		if rule.ID == id {
			return rule, true
		}
	}
	return WafRule{}, false
}

// Rules returns the registered rules in registration order.
func (e *WafPhaseEvaluator) Rules() []WafRule {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]WafRule(nil), e.rules...)
}

// ReplaceRuleSet atomically installs a new rule set and one new generation.
func (e *WafPhaseEvaluator) ReplaceRuleSet(rules []WafRule) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	installed := make([]WafRule, 0, len(rules))
	seen := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		canonical, err := validateRule(rule, e.cfg.Phases)
		if err != nil {
			return 0, err
		}
		if _, duplicated := seen[canonical.ID]; duplicated {
			return 0, ErrRuleExists
		}
		seen[canonical.ID] = struct{}{}
		installed = append(installed, canonical)
	}

	if e.cfg.MaxRules > 0 && len(installed) > e.cfg.MaxRules {
		return 0, ErrRuleLimit
	}

	nextGeneration := e.generation + 1
	for index := range installed {
		installed[index].Generation = nextGeneration
	}

	e.rules = installed
	e.generation = nextGeneration
	return nextGeneration, nil
}

// orderRules returns a pinned copy sorted by phase order, priority and
// registration position (the stable sort preserves slice order on ties).
func orderRules(rules []WafRule, phases []string) []WafRule {
	phaseRank := make(map[string]int, len(phases))
	for index, phase := range phases {
		phaseRank[phase] = index
	}

	ordered := append([]WafRule(nil), rules...)
	sort.SliceStable(ordered, func(i, j int) bool {
		rankI := phaseRank[ordered[i].Phase]
		rankJ := phaseRank[ordered[j].Phase]
		if rankI != rankJ {
			return rankI < rankJ
		}
		if ordered[i].Priority != ordered[j].Priority {
			return ordered[i].Priority < ordered[j].Priority
		}
		return false
	})
	return ordered
}

// ruleMatches reports whether a rule's match needle occurs on the request
// surface. An empty match expression matches every request.
func ruleMatches(rule WafRule, req WafRequest) bool {
	if rule.Match == "" {
		return true
	}
	needle := rule.Match
	return strings.Contains(req.Method, needle) ||
		strings.Contains(req.Path, needle) ||
		strings.Contains(req.Body, needle)
}

func skippedEntry(rule WafRule, reason string) TraceEntry {
	return TraceEntry{
		RuleID:   rule.ID,
		Phase:    rule.Phase,
		Priority: rule.Priority,
		Action:   rule.Action,
		Skipped:  true,
		Reason:   reason,
	}
}

// appendBlockedRest records every rule not yet visited after a blocking hit:
// the remaining rules of the current phase and all rules of later phases.
func appendBlockedRest(trace *[]TraceEntry, groups [][]WafRule, phaseIndex, ruleIndex int) {
	for index := ruleIndex + 1; index < len(groups[phaseIndex]); index++ {
		*trace = append(*trace, skippedEntry(groups[phaseIndex][index], ReasonBlocked))
	}
	for phase := phaseIndex + 1; phase < len(groups); phase++ {
		for _, rule := range groups[phase] {
			*trace = append(*trace, skippedEntry(rule, ReasonBlocked))
		}
	}
}

// appendScoreRest records all rules of phases after a phase-end score block.
func appendScoreRest(trace *[]TraceEntry, groups [][]WafRule, fromPhase int) {
	for phase := fromPhase; phase < len(groups); phase++ {
		for _, rule := range groups[phase] {
			*trace = append(*trace, skippedEntry(rule, ReasonScore))
		}
	}
}

// evaluateRequest runs one request against a pinned, ordered rule set and
// returns the verdict together with the full ordered audit trace.
func evaluateRequest(req WafRequest, requestID string, generation int, cfg WafConfig, ordered []WafRule) (WafVerdict, []TraceEntry) {
	verdict := WafVerdict{
		RequestID:  requestID,
		Generation: generation,
		Action:     VerdictAllow,
	}
	trace := make([]TraceEntry, 0, len(ordered))

	groups := make([][]WafRule, len(cfg.Phases))
	phaseRank := make(map[string]int, len(cfg.Phases))
	for index, phase := range cfg.Phases {
		phaseRank[phase] = index
	}
	for _, rule := range ordered {
		groups[phaseRank[rule.Phase]] = append(groups[phaseRank[rule.Phase]], rule)
	}

	score := 0
	evaluated := 0

	for phaseIndex, phaseName := range cfg.Phases {
		// phaseSkipReason is non-empty once an allow rule has matched in this
		// phase; every later rule of the same phase is then recorded skipped.
		phaseSkipReason := ""

		for ruleIndex, rule := range groups[phaseIndex] {
			entry := TraceEntry{
				RuleID:   rule.ID,
				Phase:    rule.Phase,
				Priority: rule.Priority,
				Action:   rule.Action,
			}

			if phaseSkipReason != "" {
				entry.Skipped = true
				entry.Reason = phaseSkipReason
				trace = append(trace, entry)
				continue
			}

			evaluated++
			matched := ruleMatches(rule, req)
			entry.Matched = matched

			if matched {
				switch rule.Action {
				case ActionScore:
					score += rule.Score
				case ActionAllow:
					phaseSkipReason = ReasonAllow
				case ActionBlock:
					entry.Score = score
					trace = append(trace, entry)
					appendBlockedRest(&trace, groups, phaseIndex, ruleIndex)

					verdict.Action = VerdictBlock
					verdict.BlockedBy = rule.ID
					verdict.Phase = rule.Phase
					verdict.Score = score
					verdict.ScoreBlocked = false
					verdict.Evaluated = evaluated
					return verdict, trace
				}
			}

			// Running request score at this audit point; skipped entries keep
			// the zero value because they never contribute.
			entry.Score = score
			trace = append(trace, entry)
		}

		// Phase end: score decides only now. A blocking hit inside the phase
		// already returned above, so an exact-threshold tie is won by block.
		if score >= cfg.ScoreThreshold {
			appendScoreRest(&trace, groups, phaseIndex+1)

			verdict.Action = VerdictBlock
			verdict.BlockedBy = ""
			verdict.Phase = phaseName
			verdict.Score = score
			verdict.ScoreBlocked = true
			verdict.Evaluated = evaluated
			return verdict, trace
		}
	}

	verdict.Score = score
	verdict.ScoreBlocked = false
	verdict.Evaluated = evaluated
	return verdict, trace
}

// Evaluate runs one request through the pinned rule set generation.
func (e *WafPhaseEvaluator) Evaluate(req WafRequest) (WafVerdict, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	requestID := strings.TrimSpace(req.ID)
	if requestID == "" {
		return WafVerdict{}, ErrInvalidRequest
	}
	if _, exists := e.requests[requestID]; exists {
		return WafVerdict{}, ErrRequestExists
	}
	if e.cfg.MaxRequests > 0 && len(e.requests) >= e.cfg.MaxRequests {
		return WafVerdict{}, ErrRequestLimit
	}

	// Pin the generation and a private ordered copy before evaluation so a
	// concurrent ReplaceRuleSet cannot change this request's result.
	generation := e.generation
	pinned := orderRules(e.rules, e.cfg.Phases)

	record := &requestRecord{InProgress: true}
	e.requests[requestID] = record

	verdict, trace := evaluateRequest(req, requestID, generation, e.cfg, pinned)
	record.Verdict = verdict
	record.Trace = trace
	record.InProgress = false

	return verdict, nil
}

// VerdictOf returns the stored verdict of one request.
func (e *WafPhaseEvaluator) VerdictOf(requestID string) (WafVerdict, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	record, ok := e.requests[strings.TrimSpace(requestID)]
	if !ok {
		return WafVerdict{}, false
	}
	return record.Verdict, true
}

// Trace returns the full evaluation trace of one request.
func (e *WafPhaseEvaluator) Trace(requestID string) ([]TraceEntry, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	record, ok := e.requests[strings.TrimSpace(requestID)]
	if !ok {
		return nil, false
	}
	return append([]TraceEntry(nil), record.Trace...), true
}

// SkippedRules lists the rules that evaluation did not reach.
func (e *WafPhaseEvaluator) SkippedRules(requestID string) []SkippedRule {
	e.mu.Lock()
	defer e.mu.Unlock()

	record, ok := e.requests[strings.TrimSpace(requestID)]
	if !ok {
		return nil
	}

	skipped := make([]SkippedRule, 0)
	for _, entry := range record.Trace {
		if entry.Skipped {
			skipped = append(skipped, SkippedRule{
				RuleID: entry.RuleID,
				Phase:  entry.Phase,
				Reason: entry.Reason,
			})
		}
	}
	return skipped
}

// Snapshot exports config, generation, rules and every stored request trace.
func (e *WafPhaseEvaluator) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	requestIDs := make([]string, 0, len(e.requests))
	for requestID := range e.requests {
		requestIDs = append(requestIDs, requestID)
	}
	sort.Strings(requestIDs)

	envelope := snapshotEnvelope{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		Config:     e.cfg,
		Generation: e.generation,
		Rules:      append([]WafRule(nil), e.rules...),
		Requests:   make([]snapshotRequest, 0, len(requestIDs)),
	}
	envelope.Config.Phases = append([]string(nil), e.cfg.Phases...)

	for _, requestID := range requestIDs {
		record := e.requests[requestID]
		envelope.Requests = append(envelope.Requests, snapshotRequest{
			ID:      requestID,
			Verdict: record.Verdict,
			Trace:   append([]TraceEntry(nil), record.Trace...),
		})
	}

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically; any malformed payload leaves the
// current evaluator state untouched.
func (e *WafPhaseEvaluator) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if envelope.Generation < 1 || len(envelope.Config.Phases) == 0 {
		return ErrBadSnapshot
	}

	installedRules := make([]WafRule, 0, len(envelope.Rules))
	seenRules := make(map[string]struct{}, len(envelope.Rules))
	for _, rule := range envelope.Rules {
		canonical, err := validateRule(rule, envelope.Config.Phases)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, duplicated := seenRules[canonical.ID]; duplicated {
			return ErrBadSnapshot
		}
		seenRules[canonical.ID] = struct{}{}
		installedRules = append(installedRules, canonical)
	}
	if envelope.Config.MaxRules > 0 && len(installedRules) > envelope.Config.MaxRules {
		return ErrBadSnapshot
	}

	restoredRequests := make(map[string]*requestRecord, len(envelope.Requests))
	for _, item := range envelope.Requests {
		requestID := strings.TrimSpace(item.ID)
		if requestID == "" || item.Verdict.RequestID != item.ID {
			return ErrBadSnapshot
		}
		if _, duplicated := restoredRequests[requestID]; duplicated {
			return ErrBadSnapshot
		}
		trace := append([]TraceEntry(nil), item.Trace...)
		restoredRequests[requestID] = &requestRecord{
			Verdict:    item.Verdict,
			Trace:      trace,
			InProgress: false,
		}
	}

	config := envelope.Config
	config.Phases = append([]string(nil), envelope.Config.Phases...)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg = config
	e.rules = installedRules
	e.generation = envelope.Generation
	e.requests = restoredRequests
	return nil
}
