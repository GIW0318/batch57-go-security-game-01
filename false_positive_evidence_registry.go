package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidAlert     = errors.New("invalid alert")
	ErrAlertExists      = errors.New("alert already registered")
	ErrAlertNotFound    = errors.New("alert not found")
	ErrAlertLimit       = errors.New("alert limit reached")
	ErrInvalidEvidence  = errors.New("invalid evidence")
	ErrEvidenceExists   = errors.New("evidence already submitted")
	ErrEvidenceNotFound = errors.New("evidence not found")
	ErrEvidenceLimit    = errors.New("evidence limit reached")
	ErrUnknownClass     = errors.New("unknown evidence class")
	ErrTTLRange         = errors.New("evidence ttl outside range")
	ErrInvalidStep      = errors.New("invalid step")
	ErrRevisionOrder    = errors.New("advisory revision must increase")
	ErrAdvisoryNotFound = errors.New("advisory not found")
	ErrBadSnapshot      = errors.New("malformed registry snapshot")
)

// Evidence classes.
const (
	ClassReachability = "reachability"
	ClassVendorFix    = "vendor_fix"
)

// Alert states.
const (
	AlertPending   = "pending"
	AlertHold      = "hold"
	AlertConfirmed = "confirmed"
)

// Evidence states.
const (
	EvidenceEffective  = "effective"
	EvidenceWithdrawn  = "withdrawn"
	EvidenceExpired    = "expired"
	EvidenceHistorical = "historical"
)

const (
	snapshotFormatVersion = 1

	auditActionAlertRegistered   = "alert_registered"
	auditActionEvidenceSubmitted = "evidence_submitted"
	auditActionEvidenceWithdrawn = "evidence_withdrawn"
	auditActionEvidenceExpired   = "evidence_expired"
	auditActionAdvisoryRevised   = "advisory_revised"
	auditActionVerdictChanged    = "verdict_changed"
)

// RegistryConfig carries the hard limits of the registry.
type RegistryConfig struct {
	MaxAlerts           int
	MaxEvidencePerAlert int
	MaxTTLSteps         int
}

// AlertRecord is one alert under false positive evaluation.
type AlertRecord struct {
	ID              string
	AdvisoryID      string
	Revision        int
	State           string
	EvidenceVersion int
}

// Evidence is one piece of supporting or refuting evidence.
type Evidence struct {
	ID            string
	AlertID       string
	Class         string
	OriginID      string
	SubmittedStep int
	ExpiresAtStep int
	Revision      int
	State         string
}

// Verdict is the derived conclusion of one alert.
type Verdict struct {
	AlertID         string
	State           string
	Classes         []string
	Revision        int
	EvidenceVersion int
	EffectiveCount  int
}

// RegistryAuditEvent is one audit trail entry.
type RegistryAuditEvent struct {
	Seq     int
	Action  string
	AlertID string
	Detail  string
}

type snapshotData struct {
	Version  int                   `json:"version"`
	Step     int                   `json:"step"`
	Sequence int                   `json:"sequence"`
	Config   RegistryConfig        `json:"config"`
	Alerts   []AlertRecord         `json:"alerts"`
	Evidence map[string][]Evidence `json:"evidence"`
	Audit    []RegistryAuditEvent  `json:"audit"`
}

// FalsePositiveEvidenceRegistry tracks alerts, evidence and verdicts.
type FalsePositiveEvidenceRegistry struct {
	mu         sync.Mutex
	cfg        RegistryConfig
	step       int
	sequence   int
	alerts     map[string]AlertRecord
	alertOrder []string
	evidence   map[string][]Evidence
	audit      []RegistryAuditEvent
}

// NewFalsePositiveEvidenceRegistry builds an empty registry with the given limits.
func NewFalsePositiveEvidenceRegistry(cfg RegistryConfig) *FalsePositiveEvidenceRegistry {
	return &FalsePositiveEvidenceRegistry{
		cfg:      cfg,
		alerts:   make(map[string]AlertRecord),
		evidence: make(map[string][]Evidence),
	}
}

// Config returns the limits the registry was built with.
func (r *FalsePositiveEvidenceRegistry) Config() RegistryConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetStep moves the logical step used for evidence expiry.
func (r *FalsePositiveEvidenceRegistry) SetStep(step int) error {
	if step < 0 {
		return ErrInvalidStep
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.step = step
	return nil
}

// RegisterAlert registers one alert bound to an advisory revision.
func (r *FalsePositiveEvidenceRegistry) RegisterAlert(alertID, advisoryID string, revision int) (AlertRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlankIdentifier(alertID) || isBlankIdentifier(advisoryID) || revision < 1 {
		return AlertRecord{}, ErrInvalidAlert
	}
	if _, exists := r.alerts[alertID]; exists {
		return AlertRecord{}, ErrAlertExists
	}
	if len(r.alertOrder) >= r.cfg.MaxAlerts {
		return AlertRecord{}, ErrAlertLimit
	}

	record := AlertRecord{
		ID:         alertID,
		AdvisoryID: advisoryID,
		Revision:   revision,
		State:      AlertPending,
	}
	r.alerts[alertID] = record
	r.alertOrder = append(r.alertOrder, alertID)
	r.evidence[alertID] = make([]Evidence, 0)
	r.appendAuditEventLocked(alertID, auditActionAlertRegistered,
		fmt.Sprintf("advisory_id=%s;revision=%d", advisoryID, revision))

	return record, nil
}

// AlertOf returns one alert record.
func (r *FalsePositiveEvidenceRegistry) AlertOf(alertID string) (AlertRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.alerts[alertID]; !ok {
		return AlertRecord{}, false
	}
	r.expireDueLocked(alertID)
	return r.alerts[alertID], true
}

// SubmitEvidence adds one piece of evidence to an alert.
func (r *FalsePositiveEvidenceRegistry) SubmitEvidence(alertID, evidenceID, class, originID string, ttlSteps int) (Evidence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	alert, ok := r.alerts[alertID]
	if !ok {
		return Evidence{}, ErrAlertNotFound
	}
	if isBlankIdentifier(evidenceID) || isBlankIdentifier(class) || isBlankIdentifier(originID) {
		return Evidence{}, ErrInvalidEvidence
	}
	if class != ClassReachability && class != ClassVendorFix {
		return Evidence{}, ErrUnknownClass
	}
	if ttlSteps < 1 || ttlSteps > r.cfg.MaxTTLSteps {
		return Evidence{}, ErrTTLRange
	}

	items := r.evidence[alertID]
	for _, existing := range items {
		if existing.ID == evidenceID {
			return Evidence{}, ErrEvidenceExists
		}
	}
	if len(items) >= r.cfg.MaxEvidencePerAlert {
		return Evidence{}, ErrEvidenceLimit
	}

	r.expireDueLocked(alertID)
	alert = r.alerts[alertID]

	evidence := Evidence{
		ID:            evidenceID,
		AlertID:       alertID,
		Class:         class,
		OriginID:      originID,
		SubmittedStep: r.step,
		ExpiresAtStep: r.step + ttlSteps,
		Revision:      alert.Revision,
		State:         EvidenceEffective,
	}
	r.evidence[alertID] = append(items, evidence)

	alert.EvidenceVersion++
	r.alerts[alertID] = alert
	r.appendAuditEventLocked(alertID, auditActionEvidenceSubmitted,
		fmt.Sprintf("evidence_id=%s;class=%s;origin_id=%s;ttl_steps=%d", evidenceID, class, originID, ttlSteps))
	r.reconcileStateLocked(alertID)

	return evidence, nil
}

// WithdrawEvidence retires one effective evidence entry.
func (r *FalsePositiveEvidenceRegistry) WithdrawEvidence(alertID, evidenceID string) (Evidence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.alerts[alertID]; !ok {
		return Evidence{}, ErrAlertNotFound
	}
	r.expireDueLocked(alertID)

	items := r.evidence[alertID]
	index := -1
	for i := range items {
		if items[i].ID == evidenceID {
			index = i
			break
		}
	}
	if index < 0 {
		return Evidence{}, ErrEvidenceNotFound
	}

	current := items[index]
	if current.State == EvidenceWithdrawn {
		return current, nil
	}
	if current.State != EvidenceEffective {
		return Evidence{}, ErrEvidenceNotFound
	}

	items[index].State = EvidenceWithdrawn
	r.evidence[alertID] = items

	alert := r.alerts[alertID]
	alert.EvidenceVersion++
	r.alerts[alertID] = alert
	r.appendAuditEventLocked(alertID, auditActionEvidenceWithdrawn,
		fmt.Sprintf("evidence_id=%s", evidenceID))
	r.reconcileStateLocked(alertID)

	return items[index], nil
}

// EvidenceOf lists the retained evidence of one alert in ascending id order.
func (r *FalsePositiveEvidenceRegistry) EvidenceOf(alertID string) ([]Evidence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.alerts[alertID]; !ok {
		return nil, ErrAlertNotFound
	}
	r.expireDueLocked(alertID)

	items := cloneEvidenceSlice(r.evidence[alertID])
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].ID < items[j].ID
	})
	return items, nil
}

// EffectiveClasses lists the distinct classes of currently effective evidence.
func (r *FalsePositiveEvidenceRegistry) EffectiveClasses(alertID string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.alerts[alertID]; !ok {
		return nil, ErrAlertNotFound
	}
	r.expireDueLocked(alertID)

	_, classes, _ := r.evaluateLocked(alertID)
	return classes, nil
}

// Verdict derives the conclusion of one alert from its effective evidence.
func (r *FalsePositiveEvidenceRegistry) Verdict(alertID string) (Verdict, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.alerts[alertID]; !ok {
		return Verdict{}, ErrAlertNotFound
	}
	r.expireDueLocked(alertID)
	state := r.reconcileStateLocked(alertID)
	alert := r.alerts[alertID]
	_, classes, effectiveCount := r.evaluateLocked(alertID)

	return Verdict{
		AlertID:         alertID,
		State:           state,
		Classes:         classes,
		Revision:        alert.Revision,
		EvidenceVersion: alert.EvidenceVersion,
		EffectiveCount:  effectiveCount,
	}, nil
}

// ExpireDue sweeps due evidence and returns the alerts whose conclusion or
// effective evidence set changed, in ascending id order.
func (r *FalsePositiveEvidenceRegistry) ExpireDue() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	changed := make([]string, 0)
	for _, alertID := range r.sortedAlertIDsLocked() {
		if r.expireDueLocked(alertID) {
			changed = append(changed, alertID)
		}
	}
	return changed
}

// NotifyRevision advances one advisory revision and invalidates derived verdicts.
func (r *FalsePositiveEvidenceRegistry) NotifyRevision(advisoryID string, revision int) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	alertIDs := make([]string, 0)
	for alertID, alert := range r.alerts {
		if alert.AdvisoryID == advisoryID {
			alertIDs = append(alertIDs, alertID)
		}
	}
	if len(alertIDs) == 0 {
		return nil, ErrAdvisoryNotFound
	}
	sort.Strings(alertIDs)

	currentMaxRevision := 0
	for _, alertID := range alertIDs {
		if current := r.alerts[alertID].Revision; current > currentMaxRevision {
			currentMaxRevision = current
		}
	}
	if revision <= currentMaxRevision {
		return nil, ErrRevisionOrder
	}

	affected := make([]string, 0, len(alertIDs))
	for _, alertID := range alertIDs {
		items := r.evidence[alertID]
		for index := range items {
			items[index].State = EvidenceHistorical
		}

		alert := r.alerts[alertID]
		alert.Revision = revision
		alert.EvidenceVersion++
		r.alerts[alertID] = alert
		r.appendAuditEventLocked(alertID, auditActionAdvisoryRevised,
			fmt.Sprintf("advisory_id=%s;revision=%d", advisoryID, revision))
		r.reconcileStateLocked(alertID)
		affected = append(affected, alertID)
	}

	return affected, nil
}

// Audit returns the audit trail in sequence order.
func (r *FalsePositiveEvidenceRegistry) Audit() []RegistryAuditEvent {
	r.mu.Lock()
	defer r.mu.Unlock()

	events := make([]RegistryAuditEvent, len(r.audit))
	copy(events, r.audit)
	return events
}

// Snapshot exports alerts, evidence, the current step and audit events.
func (r *FalsePositiveEvidenceRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, alertID := range r.sortedAlertIDsLocked() {
		r.expireDueLocked(alertID)
	}

	snapshot := snapshotData{
		Version:  snapshotFormatVersion,
		Step:     r.step,
		Sequence: r.sequence,
		Config:   r.cfg,
		Alerts:   make([]AlertRecord, 0, len(r.alertOrder)),
		Evidence: make(map[string][]Evidence, len(r.alertOrder)),
		Audit:    cloneAuditEvents(r.audit),
	}
	for _, alertID := range r.alertOrder {
		snapshot.Alerts = append(snapshot.Alerts, r.alerts[alertID])
		snapshot.Evidence[alertID] = cloneEvidenceSlice(r.evidence[alertID])
	}

	return json.Marshal(snapshot)
}

// Restore loads a snapshot atomically.
func (r *FalsePositiveEvidenceRegistry) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	alerts := make(map[string]AlertRecord, len(snapshot.Alerts))
	alertOrder := make([]string, 0, len(snapshot.Alerts))
	evidence := make(map[string][]Evidence, len(snapshot.Alerts))
	for _, record := range snapshot.Alerts {
		alerts[record.ID] = record
		alertOrder = append(alertOrder, record.ID)
		evidence[record.ID] = cloneEvidenceSlice(snapshot.Evidence[record.ID])
	}
	audit := cloneAuditEvents(snapshot.Audit)

	r.mu.Lock()
	defer r.mu.Unlock()

	r.step = snapshot.Step
	r.sequence = snapshot.Sequence
	r.alerts = alerts
	r.alertOrder = alertOrder
	r.evidence = evidence
	r.audit = audit

	for _, alertID := range alertOrder {
		alert := r.alerts[alertID]
		alert.State, _, _ = r.evaluateLocked(alertID)
		r.alerts[alertID] = alert
	}
	return nil
}

func (r *FalsePositiveEvidenceRegistry) appendAuditEventLocked(alertID, action, detail string) {
	r.sequence++
	r.audit = append(r.audit, RegistryAuditEvent{
		Seq:     r.sequence,
		Action:  action,
		AlertID: alertID,
		Detail:  detail,
	})
}

func (r *FalsePositiveEvidenceRegistry) sortedAlertIDsLocked() []string {
	alertIDs := append([]string(nil), r.alertOrder...)
	sort.Strings(alertIDs)
	return alertIDs
}

// evaluateLocked derives the conclusion, sorted effective classes and count.
// A confirmation requires both classes and at least one cross-class origin pair
// with different origin identifiers.
func (r *FalsePositiveEvidenceRegistry) evaluateLocked(alertID string) (string, []string, int) {
	classSet := make(map[string]struct{})
	reachabilityOrigins := make(map[string]struct{})
	vendorFixOrigins := make(map[string]struct{})
	effectiveCount := 0

	for _, item := range r.evidence[alertID] {
		if item.State != EvidenceEffective {
			continue
		}
		effectiveCount++
		classSet[item.Class] = struct{}{}
		switch item.Class {
		case ClassReachability:
			reachabilityOrigins[item.OriginID] = struct{}{}
		case ClassVendorFix:
			vendorFixOrigins[item.OriginID] = struct{}{}
		}
	}

	classes := sortedStringSet(classSet)
	if effectiveCount == 0 {
		return AlertPending, classes, effectiveCount
	}
	if _, ok := classSet[ClassReachability]; !ok {
		return AlertHold, classes, effectiveCount
	}
	if _, ok := classSet[ClassVendorFix]; !ok {
		return AlertHold, classes, effectiveCount
	}

	for originID := range reachabilityOrigins {
		if _, sameOrigin := vendorFixOrigins[originID]; !sameOrigin {
			return AlertConfirmed, classes, effectiveCount
		}
	}
	return AlertHold, classes, effectiveCount
}

func (r *FalsePositiveEvidenceRegistry) reconcileStateLocked(alertID string) string {
	nextState, _, _ := r.evaluateLocked(alertID)
	alert := r.alerts[alertID]
	if alert.State == nextState {
		return nextState
	}

	previousState := alert.State
	alert.State = nextState
	r.alerts[alertID] = alert
	r.appendAuditEventLocked(alertID, auditActionVerdictChanged,
		fmt.Sprintf("state=%s->%s", previousState, nextState))
	return nextState
}

func (r *FalsePositiveEvidenceRegistry) expireDueLocked(alertID string) bool {
	items := r.evidence[alertID]
	changed := false

	for index := range items {
		item := &items[index]
		if item.State != EvidenceEffective || item.ExpiresAtStep > r.step {
			continue
		}
		item.State = EvidenceExpired
		changed = true
		r.appendAuditEventLocked(alertID, auditActionEvidenceExpired,
			fmt.Sprintf("evidence_id=%s;expires_at_step=%d", item.ID, item.ExpiresAtStep))
	}

	if !changed {
		return false
	}

	alert := r.alerts[alertID]
	alert.EvidenceVersion++
	r.alerts[alertID] = alert
	r.reconcileStateLocked(alertID)
	return true
}

func isBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func sortedStringSet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func cloneEvidenceSlice(items []Evidence) []Evidence {
	return append(make([]Evidence, 0, len(items)), items...)
}

func cloneAuditEvents(events []RegistryAuditEvent) []RegistryAuditEvent {
	return append(make([]RegistryAuditEvent, 0, len(events)), events...)
}

func validateSnapshot(snapshot snapshotData) error {
	if snapshot.Version != snapshotFormatVersion || snapshot.Step < 0 || snapshot.Sequence < 0 {
		return ErrBadSnapshot
	}
	if snapshot.Config.MaxAlerts <= 0 || snapshot.Config.MaxEvidencePerAlert <= 0 || snapshot.Config.MaxTTLSteps <= 0 {
		return ErrBadSnapshot
	}
	if len(snapshot.Alerts) > snapshot.Config.MaxAlerts {
		return ErrBadSnapshot
	}

	alertIDs := make(map[string]struct{}, len(snapshot.Alerts))
	for _, alert := range snapshot.Alerts {
		if isBlankIdentifier(alert.ID) || isBlankIdentifier(alert.AdvisoryID) ||
			alert.Revision < 1 || alert.EvidenceVersion < 0 {
			return ErrBadSnapshot
		}
		if _, exists := alertIDs[alert.ID]; exists {
			return ErrBadSnapshot
		}
		alertIDs[alert.ID] = struct{}{}
		if !validAlertState(alert.State) {
			return ErrBadSnapshot
		}
	}

	if len(snapshot.Evidence) != len(snapshot.Alerts) {
		return ErrBadSnapshot
	}
	for alertID := range snapshot.Evidence {
		if _, ok := alertIDs[alertID]; !ok {
			return ErrBadSnapshot
		}
	}

	for _, alert := range snapshot.Alerts {
		items, ok := snapshot.Evidence[alert.ID]
		if !ok {
			return ErrBadSnapshot
		}
		if len(items) > snapshot.Config.MaxEvidencePerAlert {
			return ErrBadSnapshot
		}
		evidenceIDs := make(map[string]struct{}, len(items))
		for _, item := range items {
			if item.AlertID != alert.ID || isBlankIdentifier(item.ID) ||
				isBlankIdentifier(item.Class) || isBlankIdentifier(item.OriginID) ||
				item.Revision < 1 || item.SubmittedStep < 0 ||
				item.ExpiresAtStep <= item.SubmittedStep {
				return ErrBadSnapshot
			}
			ttlSteps := item.ExpiresAtStep - item.SubmittedStep
			if ttlSteps > snapshot.Config.MaxTTLSteps {
				return ErrBadSnapshot
			}
			if item.Class != ClassReachability && item.Class != ClassVendorFix {
				return ErrBadSnapshot
			}
			if !validEvidenceState(item.State) {
				return ErrBadSnapshot
			}
			if _, exists := evidenceIDs[item.ID]; exists {
				return ErrBadSnapshot
			}
			evidenceIDs[item.ID] = struct{}{}
		}
	}

	lastSequence := 0
	for _, event := range snapshot.Audit {
		if event.Seq <= lastSequence || event.Action == "" || isBlankIdentifier(event.AlertID) {
			return ErrBadSnapshot
		}
		if _, ok := alertIDs[event.AlertID]; !ok {
			return ErrBadSnapshot
		}
		lastSequence = event.Seq
	}
	if snapshot.Sequence != lastSequence {
		return ErrBadSnapshot
	}

	return nil
}

func validAlertState(state string) bool {
	switch state {
	case AlertPending, AlertHold, AlertConfirmed:
		return true
	default:
		return false
	}
}

func validEvidenceState(state string) bool {
	switch state {
	case EvidenceEffective, EvidenceWithdrawn, EvidenceExpired, EvidenceHistorical:
		return true
	default:
		return false
	}
}
