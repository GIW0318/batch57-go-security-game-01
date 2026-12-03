package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidContext   = errors.New("invalid browser context")
	ErrInvalidSubject   = errors.New("invalid subject")
	ErrInvalidFlow      = errors.New("invalid login flow")
	ErrFlowNotFound     = errors.New("login flow not found")
	ErrFlowState        = errors.New("login flow state conflict")
	ErrFlowUsed         = errors.New("login flow already used")
	ErrFlowVoided       = errors.New("login flow voided")
	ErrFlowExpired      = errors.New("login flow expired")
	ErrFlowLimit        = errors.New("login flow limit reached")
	ErrContextBusy      = errors.New("browser context already has an active flow")
	ErrStepConflict     = errors.New("step assertion conflict")
	ErrInvalidAssertion = errors.New("invalid assertion")
	ErrMethodNotAllowed = errors.New("second factor method not allowed")
	ErrBadSnapshot      = errors.New("malformed login flow snapshot")
)

// Login flow states.
const (
	FlowCreated       = "created"
	FlowPrimaryPassed = "primary_passed"
	FlowSecondPending = "second_pending"
	FlowCompleted     = "completed"
	FlowVoided        = "voided"
)

// Step names.
const (
	StepPrimary = "primary"
	StepSecond  = "second"
)

// Step outcomes.
const (
	OutcomeAccepted = "accepted"
	OutcomeReplayed = "replayed"
)

// Flow void reasons.
const (
	VoidRestarted = "restarted"
	VoidSwitched  = "switched"
	VoidCancelled = "cancelled"
	VoidExpired   = "expired"
)

const loginFlowSnapshotVersion = 1

// FlowConfig carries the hard limits of the coordinator.
type FlowConfig struct {
	MaxFlows int
	FlowTTL  time.Duration
}

// BrowserContext identifies the page a login flow is bound to.
type BrowserContext struct {
	ContextID string
	TabID     string
}

// StepResult records the first accepted result of one login step.
type StepResult struct {
	FlowID     string
	Step       string
	Outcome    string
	State      string
	Assertion  string
	AcceptedAt time.Time
}

// LoginFlow is one multi-step login attempt.
type LoginFlow struct {
	FlowID       string
	SubjectID    string
	ContextID    string
	TabID        string
	TargetAction string
	SecondMethod string
	State        string
	Generation   int
	VoidReason   string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	Steps        []StepResult
}

// LoginFlowCoordinator owns login flows, their bound browser contexts and
// their step results.
type LoginFlowCoordinator struct {
	cfg FlowConfig

	mu         sync.Mutex
	now        time.Time
	nextFlowID uint64
	flows      map[string]*LoginFlow
	active     map[string]string
}

type loginFlowSnapshot struct {
	Version    int         `json:"version"`
	Now        time.Time   `json:"now"`
	NextFlowID uint64      `json:"next_flow_id"`
	Flows      []LoginFlow `json:"flows"`
}

// NewLoginFlowCoordinator builds an empty coordinator with the given limits.
func NewLoginFlowCoordinator(cfg FlowConfig) *LoginFlowCoordinator {
	return &LoginFlowCoordinator{
		cfg:    cfg,
		flows:  make(map[string]*LoginFlow),
		active: make(map[string]string),
	}
}

// Config returns the limits the coordinator was built with.
func (c *LoginFlowCoordinator) Config() FlowConfig {
	return c.cfg
}

// SetNow moves the logical clock used for expiry comparison.
func (c *LoginFlowCoordinator) SetNow(now time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// CreateFlow opens a new login flow bound to one browser context.
func (c *LoginFlowCoordinator) CreateFlow(ctx BrowserContext, subjectID, targetAction string) (LoginFlow, error) {
	if strings.TrimSpace(ctx.ContextID) == "" {
		return LoginFlow{}, ErrInvalidContext
	}
	if strings.TrimSpace(subjectID) == "" {
		return LoginFlow{}, ErrInvalidSubject
	}
	if strings.TrimSpace(targetAction) == "" {
		return LoginFlow{}, ErrInvalidFlow
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.expireContextLocked(ctx.ContextID)
	if _, ok := c.active[ctx.ContextID]; ok {
		return LoginFlow{}, ErrContextBusy
	}

	return c.createFlowLocked(ctx, subjectID, targetAction, "", 1)
}

// SubmitPrimary records the primary factor result and moves the flow forward.
func (c *LoginFlowCoordinator) SubmitPrimary(flowID, assertion string) (StepResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	flow, expired, err := c.flowForUpdateLocked(flowID)
	if err != nil {
		return StepResult{}, err
	}
	if expired {
		return StepResult{}, ErrFlowExpired
	}
	if flow.State == FlowVoided {
		return StepResult{}, ErrFlowVoided
	}
	if strings.TrimSpace(assertion) == "" {
		return StepResult{}, ErrInvalidAssertion
	}

	if first, ok := primaryStep(flow); ok {
		if first.Assertion != assertion {
			return StepResult{}, ErrStepConflict
		}
		first.Outcome = OutcomeReplayed
		return first, nil
	}
	if flow.State != FlowCreated {
		return StepResult{}, ErrFlowState
	}

	step := StepResult{
		FlowID:     flow.FlowID,
		Step:       StepPrimary,
		Outcome:    OutcomeAccepted,
		State:      FlowPrimaryPassed,
		Assertion:  assertion,
		AcceptedAt: c.now,
	}
	flow.Steps = append(flow.Steps, step)
	flow.State = FlowPrimaryPassed
	return step, nil
}

// PrepareSecond opens the second factor stage with one method.
func (c *LoginFlowCoordinator) PrepareSecond(flowID, method string) (LoginFlow, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	flow, expired, err := c.flowForUpdateLocked(flowID)
	if err != nil {
		return LoginFlow{}, err
	}
	if expired {
		return LoginFlow{}, ErrFlowExpired
	}
	if !validSecondMethod(method) {
		return LoginFlow{}, ErrMethodNotAllowed
	}
	if flow.State == FlowVoided {
		return LoginFlow{}, ErrFlowVoided
	}
	if flow.State == FlowCompleted {
		return LoginFlow{}, ErrFlowUsed
	}
	if flow.State != FlowPrimaryPassed {
		return LoginFlow{}, ErrFlowState
	}

	flow.SecondMethod = method
	flow.State = FlowSecondPending
	return cloneFlow(flow), nil
}

// SubmitSecond records the second factor result and completes the flow once.
func (c *LoginFlowCoordinator) SubmitSecond(flowID, assertion string) (StepResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	flow, expired, err := c.flowForUpdateLocked(flowID)
	if err != nil {
		return StepResult{}, err
	}
	if expired {
		return StepResult{}, ErrFlowExpired
	}
	if flow.State == FlowVoided {
		return StepResult{}, ErrFlowVoided
	}
	if flow.State == FlowCompleted {
		return StepResult{}, ErrFlowUsed
	}
	if flow.State != FlowSecondPending {
		return StepResult{}, ErrFlowState
	}
	if strings.TrimSpace(assertion) == "" {
		return StepResult{}, ErrInvalidAssertion
	}

	step := StepResult{
		FlowID:     flow.FlowID,
		Step:       StepSecond,
		Outcome:    OutcomeAccepted,
		State:      FlowCompleted,
		Assertion:  assertion,
		AcceptedAt: c.now,
	}
	flow.Steps = append(flow.Steps, step)
	flow.State = FlowCompleted
	delete(c.active, flow.ContextID)
	return step, nil
}

// SwitchMethod voids the flow and starts a new one with another method.
func (c *LoginFlowCoordinator) SwitchMethod(flowID, method string) (LoginFlow, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	flow, expired, err := c.flowForUpdateLocked(flowID)
	if err != nil {
		return LoginFlow{}, err
	}
	if expired {
		return LoginFlow{}, ErrFlowExpired
	}
	if !validSecondMethod(method) {
		return LoginFlow{}, ErrMethodNotAllowed
	}
	if flow.State == FlowVoided {
		return LoginFlow{}, ErrFlowVoided
	}
	if flow.State == FlowCompleted {
		return LoginFlow{}, ErrFlowUsed
	}
	if flow.State != FlowPrimaryPassed && flow.State != FlowSecondPending {
		return LoginFlow{}, ErrFlowState
	}
	if c.limitReachedLocked() {
		return LoginFlow{}, ErrFlowLimit
	}

	ctx := BrowserContext{ContextID: flow.ContextID, TabID: flow.TabID}
	subjectID := flow.SubjectID
	targetAction := flow.TargetAction
	generation := flow.Generation + 1
	c.voidLocked(flow, VoidSwitched)
	return c.createFlowLocked(ctx, subjectID, targetAction, method, generation)
}

// RestartFlow voids the flow and starts a new generation in the same context.
func (c *LoginFlowCoordinator) RestartFlow(flowID string) (LoginFlow, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	flow, expired, err := c.flowForUpdateLocked(flowID)
	if err != nil {
		return LoginFlow{}, err
	}
	if expired {
		return LoginFlow{}, ErrFlowExpired
	}
	if flow.State == FlowVoided {
		return LoginFlow{}, ErrFlowVoided
	}
	if flow.State == FlowCompleted {
		return LoginFlow{}, ErrFlowUsed
	}
	if c.limitReachedLocked() {
		return LoginFlow{}, ErrFlowLimit
	}

	ctx := BrowserContext{ContextID: flow.ContextID, TabID: flow.TabID}
	subjectID := flow.SubjectID
	targetAction := flow.TargetAction
	generation := flow.Generation + 1
	c.voidLocked(flow, VoidRestarted)
	return c.createFlowLocked(ctx, subjectID, targetAction, "", generation)
}

// CancelFlow voids an active flow and keeps it as a terminal record.
func (c *LoginFlowCoordinator) CancelFlow(flowID string) (LoginFlow, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	flow, expired, err := c.flowForUpdateLocked(flowID)
	if err != nil {
		return LoginFlow{}, err
	}
	if expired {
		return LoginFlow{}, ErrFlowExpired
	}
	if flow.State == FlowVoided {
		if flow.VoidReason == VoidCancelled {
			return cloneFlow(flow), nil
		}
		return LoginFlow{}, ErrFlowVoided
	}
	if flow.State == FlowCompleted {
		return LoginFlow{}, ErrFlowUsed
	}

	c.voidLocked(flow, VoidCancelled)
	return cloneFlow(flow), nil
}

// StateOf returns one flow record.
func (c *LoginFlowCoordinator) StateOf(flowID string) (LoginFlow, bool) {
	if strings.TrimSpace(flowID) == "" {
		return LoginFlow{}, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	flow, ok := c.flows[flowID]
	if !ok {
		return LoginFlow{}, false
	}
	c.expireFlowLocked(flow)
	return cloneFlow(flow), true
}

// ActiveFlow returns the single active flow bound to one browser context.
func (c *LoginFlowCoordinator) ActiveFlow(contextID string) (LoginFlow, bool) {
	if strings.TrimSpace(contextID) == "" {
		return LoginFlow{}, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	id, ok := c.active[contextID]
	if !ok {
		return LoginFlow{}, false
	}
	flow, ok := c.flows[id]
	if !ok {
		delete(c.active, contextID)
		return LoginFlow{}, false
	}
	c.expireFlowLocked(flow)
	if _, stillActive := c.active[contextID]; !stillActive {
		return LoginFlow{}, false
	}
	return cloneFlow(flow), true
}

// ExpireDue voids every live flow whose deadline has passed.
func (c *LoginFlowCoordinator) ExpireDue() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.expireAllDueLocked()
}

// Snapshot exports flows, step results, clock and generation counters.
func (c *LoginFlowCoordinator) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.expireAllDueLocked()

	snapshot := loginFlowSnapshot{
		Version:    loginFlowSnapshotVersion,
		Now:        c.now,
		NextFlowID: c.nextFlowID,
		Flows:      make([]LoginFlow, 0, len(c.flows)),
	}
	for _, flow := range c.flows {
		snapshot.Flows = append(snapshot.Flows, cloneFlow(flow))
	}
	sort.Slice(snapshot.Flows, func(i, j int) bool {
		return snapshot.Flows[i].FlowID < snapshot.Flows[j].FlowID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("snapshot login flows: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (c *LoginFlowCoordinator) Restore(data []byte) error {
	var snapshot loginFlowSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	flows, active, err := validateSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	c.now = snapshot.Now
	c.nextFlowID = snapshot.NextFlowID
	c.flows = flows
	c.active = active
	c.mu.Unlock()
	return nil
}

func (c *LoginFlowCoordinator) flowForUpdateLocked(flowID string) (*LoginFlow, bool, error) {
	if strings.TrimSpace(flowID) == "" {
		return nil, false, ErrInvalidFlow
	}
	flow, ok := c.flows[flowID]
	if !ok {
		return nil, false, ErrFlowNotFound
	}
	return flow, c.expireFlowLocked(flow), nil
}

func (c *LoginFlowCoordinator) createFlowLocked(ctx BrowserContext, subjectID, targetAction, method string, generation int) (LoginFlow, error) {
	if c.limitReachedLocked() {
		return LoginFlow{}, ErrFlowLimit
	}

	flow := &LoginFlow{
		FlowID:       c.newFlowIDLocked(),
		SubjectID:    subjectID,
		ContextID:    ctx.ContextID,
		TabID:        ctx.TabID,
		TargetAction: targetAction,
		SecondMethod: method,
		State:        FlowCreated,
		Generation:   generation,
		CreatedAt:    c.now,
		ExpiresAt:    c.now.Add(c.cfg.FlowTTL),
	}
	c.flows[flow.FlowID] = flow
	c.active[flow.ContextID] = flow.FlowID
	return cloneFlow(flow), nil
}

func (c *LoginFlowCoordinator) newFlowIDLocked() string {
	for {
		c.nextFlowID++
		id := fmt.Sprintf("flow-%d", c.nextFlowID)
		if _, exists := c.flows[id]; !exists {
			return id
		}
	}
}

func (c *LoginFlowCoordinator) limitReachedLocked() bool {
	return c.cfg.MaxFlows > 0 && len(c.flows) >= c.cfg.MaxFlows
}

func (c *LoginFlowCoordinator) expireContextLocked(contextID string) {
	id, ok := c.active[contextID]
	if !ok {
		return
	}
	flow, ok := c.flows[id]
	if !ok {
		delete(c.active, contextID)
		return
	}
	c.expireFlowLocked(flow)
}

func (c *LoginFlowCoordinator) expireAllDueLocked() int {
	expired := 0
	for _, flow := range c.flows {
		if c.expireFlowLocked(flow) {
			expired++
		}
	}
	return expired
}

func (c *LoginFlowCoordinator) expireFlowLocked(flow *LoginFlow) bool {
	if !liveState(flow.State) || c.now.Before(flow.ExpiresAt) {
		return false
	}
	c.voidLocked(flow, VoidExpired)
	return true
}

func (c *LoginFlowCoordinator) voidLocked(flow *LoginFlow, reason string) {
	flow.State = FlowVoided
	flow.VoidReason = reason
	if id, ok := c.active[flow.ContextID]; ok && id == flow.FlowID {
		delete(c.active, flow.ContextID)
	}
}

func liveState(state string) bool {
	switch state {
	case FlowCreated, FlowPrimaryPassed, FlowSecondPending:
		return true
	default:
		return false
	}
}

func validSecondMethod(method string) bool {
	switch method {
	case "totp", "push", "webauthn":
		return true
	default:
		return false
	}
}

func primaryStep(flow *LoginFlow) (StepResult, bool) {
	for _, step := range flow.Steps {
		if step.Step == StepPrimary {
			return step, true
		}
	}
	return StepResult{}, false
}

func cloneFlow(flow *LoginFlow) LoginFlow {
	copied := *flow
	if flow.Steps != nil {
		copied.Steps = make([]StepResult, len(flow.Steps))
		copy(copied.Steps, flow.Steps)
	}
	return copied
}

func validateSnapshot(snapshot loginFlowSnapshot) (map[string]*LoginFlow, map[string]string, error) {
	if snapshot.Version != loginFlowSnapshotVersion {
		return nil, nil, ErrBadSnapshot
	}

	flows := make(map[string]*LoginFlow, len(snapshot.Flows))
	active := make(map[string]string)
	for i := range snapshot.Flows {
		f := snapshot.Flows[i]
		if strings.TrimSpace(f.FlowID) == "" ||
			strings.TrimSpace(f.SubjectID) == "" ||
			strings.TrimSpace(f.ContextID) == "" ||
			strings.TrimSpace(f.TargetAction) == "" ||
			f.Generation < 1 {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := flows[f.FlowID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		if err := validateFlowRecord(&f); err != nil {
			return nil, nil, err
		}

		if liveState(f.State) {
			if _, exists := active[f.ContextID]; exists {
				return nil, nil, ErrBadSnapshot
			}
			active[f.ContextID] = f.FlowID
		}

		copied := cloneFlow(&f)
		flows[f.FlowID] = &copied
	}
	return flows, active, nil
}

func validateFlowRecord(flow *LoginFlow) error {
	switch flow.State {
	case FlowCreated, FlowPrimaryPassed, FlowSecondPending, FlowCompleted:
		if flow.VoidReason != "" {
			return ErrBadSnapshot
		}
	case FlowVoided:
		switch flow.VoidReason {
		case VoidRestarted, VoidSwitched, VoidCancelled, VoidExpired:
		default:
			return ErrBadSnapshot
		}
	default:
		return ErrBadSnapshot
	}

	if flow.SecondMethod != "" && !validSecondMethod(flow.SecondMethod) {
		return ErrBadSnapshot
	}

	primaryCount, secondCount := 0, 0
	for _, step := range flow.Steps {
		if step.FlowID != flow.FlowID || strings.TrimSpace(step.Assertion) == "" || step.Outcome != OutcomeAccepted {
			return ErrBadSnapshot
		}
		switch step.Step {
		case StepPrimary:
			primaryCount++
		case StepSecond:
			secondCount++
		default:
			return ErrBadSnapshot
		}
	}
	if primaryCount > 1 || secondCount > 1 {
		return ErrBadSnapshot
	}

	switch flow.State {
	case FlowCreated:
		if len(flow.Steps) != 0 {
			return ErrBadSnapshot
		}
	case FlowPrimaryPassed:
		if primaryCount != 1 || secondCount != 0 {
			return ErrBadSnapshot
		}
	case FlowSecondPending:
		if primaryCount != 1 || secondCount != 0 || !validSecondMethod(flow.SecondMethod) {
			return ErrBadSnapshot
		}
	case FlowCompleted:
		if primaryCount != 1 || secondCount != 1 || !validSecondMethod(flow.SecondMethod) {
			return ErrBadSnapshot
		}
	}
	return nil
}
