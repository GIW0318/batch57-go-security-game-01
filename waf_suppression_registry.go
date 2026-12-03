package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidTenant       = errors.New("invalid tenant")
	ErrInvalidFingerprint  = errors.New("invalid suppression fingerprint")
	ErrInvalidTTL          = errors.New("invalid suppression ttl")
	ErrSuppressionQuota    = errors.New("suppression quota exceeded")
	ErrSuppressionNotFound = errors.New("suppression not found")
	ErrSuppressionState    = errors.New("suppression state conflict")
	ErrRevisionStale       = errors.New("rule revision not greater than current")
	ErrInvalidHit          = errors.New("invalid hit observation")
	ErrBadSnapshot         = errors.New("malformed suppression snapshot")
)

// Suppression entry states.
const (
	SuppressionActive  = "active"
	SuppressionPending = "pending"
	SuppressionExpired = "expired"
)

// Hit verdict reasons.
const (
	ReasonSuppressed = "suppressed"
	ReasonPending    = "pending_confirmation"
	ReasonBlocked    = "blocked"
)

// Audit event kinds.
const (
	AuditRegistered = "suppression_registered"
	AuditPending    = "suppression_pending"
	AuditConfirmed  = "suppression_confirmed"
	AuditExpired    = "suppression_expired"
)

const suppressionSnapshotVersion = 1

// SuppressionConfig carries the hard limits of the module.
type SuppressionConfig struct {
	MaxPerTenant int
	MaxTTLHours  int
}

// SuppressionFingerprint is the three part identity of one suppression.
type SuppressionFingerprint struct {
	RuleID       string
	ParamName    string
	PathTemplate string
}

// HitObservation is one rule hit that asks for suppression.
type HitObservation struct {
	Tenant    string
	RuleID    string
	ParamName string
	Path      string
}

// SuppressionEntry is one registered suppression and its binding revision.
type SuppressionEntry struct {
	Tenant      string
	Fingerprint SuppressionFingerprint
	State       string
	Revision    int64
	CreatedAt   time.Time
	ExpiresAt   time.Time
	ConfirmedAt time.Time
}

// HitVerdict is the decision for one observed hit.
type HitVerdict struct {
	Suppressed  bool
	Reason      string
	Fingerprint SuppressionFingerprint
	Revision    int64
}

// RevisionResult reports what one revision advance changed.
type RevisionResult struct {
	Tenant         string
	Revision       int64
	MovedToPending int
}

// QuotaUsage reports suppression entries occupying the tenant quota.
type QuotaUsage struct {
	Tenant string
	Used   int
	Limit  int
}

// AuditEvent is one append only suppression audit record.
type AuditEvent struct {
	Kind        string
	Tenant      string
	Fingerprint SuppressionFingerprint
	Revision    int64
	At          time.Time
}

// WafSuppressionRegistry owns suppression entries and rule revisions per tenant.
type WafSuppressionRegistry struct {
	cfg SuppressionConfig
	now time.Time
	mu  sync.Mutex

	revisions map[string]int64
	entries   map[string]map[SuppressionFingerprint]*SuppressionEntry
	audit     []AuditEvent
}

type suppressionSnapshot struct {
	Version     int                `json:"version"`
	Revisions   map[string]int64   `json:"revisions"`
	Entries     []SuppressionEntry `json:"entries"`
	AuditEvents []AuditEvent       `json:"audit_events"`
}

type suppressionSnapshotInput struct {
	Version     *int                `json:"version"`
	Revisions   *map[string]int64   `json:"revisions"`
	Entries     *[]SuppressionEntry `json:"entries"`
	AuditEvents *[]AuditEvent       `json:"audit_events"`
}

// NewWafSuppressionRegistry builds an empty registry with the given limits.
func NewWafSuppressionRegistry(cfg SuppressionConfig) *WafSuppressionRegistry {
	return &WafSuppressionRegistry{
		cfg:       cfg,
		revisions: make(map[string]int64),
		entries:   make(map[string]map[SuppressionFingerprint]*SuppressionEntry),
		audit:     make([]AuditEvent, 0),
	}
}

// Config returns the limits the registry was built with.
func (r *WafSuppressionRegistry) Config() SuppressionConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow moves the module clock used for expiry comparison.
func (r *WafSuppressionRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// RegisterSuppression registers one suppression for an exact fingerprint.
func (r *WafSuppressionRegistry) RegisterSuppression(tenant string, fp SuppressionFingerprint, ttlHours int) (SuppressionEntry, error) {
	tenant, err := normalizeTenant(tenant)
	if err != nil {
		return SuppressionEntry{}, err
	}
	fp, err = normalizeFingerprint(fp)
	if err != nil {
		return SuppressionEntry{}, err
	}
	if ttlHours <= 0 || ttlHours > r.cfg.MaxTTLHours {
		return SuppressionEntry{}, ErrInvalidTTL
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.expireTenantDue(tenant)

	if existing := r.lookup(tenant, fp); existing != nil {
		return cloneEntry(existing), nil
	}

	if r.quotaUsed(tenant) >= r.cfg.MaxPerTenant {
		return SuppressionEntry{}, ErrSuppressionQuota
	}

	revision := r.revisionOf(tenant)
	entry := &SuppressionEntry{
		Tenant:      tenant,
		Fingerprint: fp,
		State:       SuppressionActive,
		Revision:    revision,
		CreatedAt:   r.now,
		ExpiresAt:   r.now.Add(time.Duration(ttlHours) * time.Hour),
	}
	r.tenantEntries(tenant)[fp] = entry
	r.audit = append(r.audit, AuditEvent{
		Kind:        AuditRegistered,
		Tenant:      tenant,
		Fingerprint: fp,
		Revision:    revision,
		At:          r.now,
	})
	return cloneEntry(entry), nil
}

// EvaluateHit decides whether one rule hit may pass under a suppression.
func (r *WafSuppressionRegistry) EvaluateHit(hit HitObservation) (HitVerdict, error) {
	tenant, err := normalizeTenant(hit.Tenant)
	if err != nil {
		return HitVerdict{}, ErrInvalidHit
	}
	fp, err := normalizeHitFingerprint(hit)
	if err != nil {
		return HitVerdict{}, ErrInvalidHit
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.expireTenantDue(tenant)
	entry := r.lookup(tenant, fp)
	if entry == nil || entry.State != SuppressionActive && entry.State != SuppressionPending {
		return HitVerdict{Reason: ReasonBlocked}, nil
	}
	if entry.State == SuppressionPending {
		return HitVerdict{
			Reason:      ReasonPending,
			Fingerprint: entry.Fingerprint,
			Revision:    entry.Revision,
		}, nil
	}
	return HitVerdict{
		Suppressed:  true,
		Reason:      ReasonSuppressed,
		Fingerprint: entry.Fingerprint,
		Revision:    entry.Revision,
	}, nil
}

// AdvanceRevision moves the tenant rule revision forward.
func (r *WafSuppressionRegistry) AdvanceRevision(tenant string, revision int64) (RevisionResult, error) {
	tenant, err := normalizeTenant(tenant)
	if err != nil {
		return RevisionResult{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	current := r.revisionOf(tenant)
	if revision <= current {
		return RevisionResult{}, ErrRevisionStale
	}

	r.expireTenantDue(tenant)
	r.revisions[tenant] = revision

	moved := 0
	for _, entry := range sortedEntryPointers(r.entries[tenant]) {
		if entry.State != SuppressionActive || entry.Revision >= revision {
			continue
		}
		entry.State = SuppressionPending
		moved++
		r.audit = append(r.audit, AuditEvent{
			Kind:        AuditPending,
			Tenant:      tenant,
			Fingerprint: entry.Fingerprint,
			Revision:    entry.Revision,
			At:          r.now,
		})
	}

	return RevisionResult{Tenant: tenant, Revision: revision, MovedToPending: moved}, nil
}

// ConfirmPending re-binds one pending suppression to the current revision.
func (r *WafSuppressionRegistry) ConfirmPending(tenant string, fp SuppressionFingerprint) (SuppressionEntry, error) {
	tenant, err := normalizeTenant(tenant)
	if err != nil {
		return SuppressionEntry{}, err
	}
	fp, err = normalizeFingerprint(fp)
	if err != nil {
		return SuppressionEntry{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.expireTenantDue(tenant)
	entry := r.lookup(tenant, fp)
	if entry == nil {
		return SuppressionEntry{}, ErrSuppressionNotFound
	}
	if entry.State != SuppressionPending {
		return SuppressionEntry{}, ErrSuppressionState
	}

	revision := r.revisionOf(tenant)
	entry.State = SuppressionActive
	entry.Revision = revision
	entry.ConfirmedAt = r.now
	r.audit = append(r.audit, AuditEvent{
		Kind:        AuditConfirmed,
		Tenant:      tenant,
		Fingerprint: entry.Fingerprint,
		Revision:    revision,
		At:          r.now,
	})
	return cloneEntry(entry), nil
}

// RevisionOf returns the current rule revision of one tenant.
func (r *WafSuppressionRegistry) RevisionOf(tenant string) (int64, bool) {
	tenant, err := normalizeTenant(tenant)
	if err != nil {
		return 0, false
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	revision, ok := r.revisions[tenant]
	return revision, ok
}

// QuotaUsage returns how many suppression entries occupy the tenant quota.
func (r *WafSuppressionRegistry) QuotaUsage(tenant string) (QuotaUsage, error) {
	tenant, err := normalizeTenant(tenant)
	if err != nil {
		return QuotaUsage{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.expireTenantDue(tenant)
	return QuotaUsage{Tenant: tenant, Used: r.quotaUsed(tenant), Limit: r.cfg.MaxPerTenant}, nil
}

// EntryOf returns the suppression registered for one fingerprint.
func (r *WafSuppressionRegistry) EntryOf(tenant string, fp SuppressionFingerprint) (SuppressionEntry, bool) {
	tenant, err := normalizeTenant(tenant)
	if err != nil {
		return SuppressionEntry{}, false
	}
	fp, err = normalizeFingerprint(fp)
	if err != nil {
		return SuppressionEntry{}, false
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.expireTenantDue(tenant)
	entry := r.lookup(tenant, fp)
	if entry == nil {
		return SuppressionEntry{}, false
	}
	return cloneEntry(entry), true
}

// Entries lists the suppressions of one tenant in stable order.
func (r *WafSuppressionRegistry) Entries(tenant string) []SuppressionEntry {
	tenant, err := normalizeTenant(tenant)
	if err != nil {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.expireTenantDue(tenant)

	entries := sortedEntries(r.entries[tenant])
	if len(entries) == 0 {
		return []SuppressionEntry{}
	}
	return entries
}

// SweepExpired turns every reached suppression into the expired state.
func (r *WafSuppressionRegistry) SweepExpired() []SuppressionEntry {
	r.mu.Lock()
	defer r.mu.Unlock()

	expired := r.expireAllDue()
	if len(expired) == 0 {
		return []SuppressionEntry{}
	}
	return expired
}

// AuditEvents returns the append only audit trail.
func (r *WafSuppressionRegistry) AuditEvents() []AuditEvent {
	r.mu.Lock()
	defer r.mu.Unlock()

	events := make([]AuditEvent, len(r.audit))
	copy(events, r.audit)
	return events
}

// Snapshot exports revisions, suppressions and audit events.
func (r *WafSuppressionRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.expireAllDue()

	entries := make([]SuppressionEntry, 0)
	for tenant := range r.entries {
		for _, entry := range r.entries[tenant] {
			entries = append(entries, cloneEntry(entry))
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Tenant != entries[j].Tenant {
			return entries[i].Tenant < entries[j].Tenant
		}
		return fingerprintLess(entries[i].Fingerprint, entries[j].Fingerprint)
	})

	revisions := make(map[string]int64, len(r.revisions))
	for tenant, revision := range r.revisions {
		revisions[tenant] = revision
	}
	events := make([]AuditEvent, len(r.audit))
	copy(events, r.audit)

	data, err := json.Marshal(suppressionSnapshot{
		Version:     suppressionSnapshotVersion,
		Revisions:   revisions,
		Entries:     entries,
		AuditEvents: events,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (r *WafSuppressionRegistry) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var input suppressionSnapshotInput
	if err := json.Unmarshal(data, &input); err != nil {
		return ErrBadSnapshot
	}
	if input.Version == nil || *input.Version != suppressionSnapshotVersion ||
		input.Revisions == nil || input.Entries == nil || input.AuditEvents == nil {
		return ErrBadSnapshot
	}

	revisions := make(map[string]int64, len(*input.Revisions))
	for tenant, revision := range *input.Revisions {
		if tenant != strings.TrimSpace(tenant) || tenant == "" || revision < 0 {
			return ErrBadSnapshot
		}
		revisions[tenant] = revision
	}

	entries := make(map[string]map[SuppressionFingerprint]*SuppressionEntry)
	for _, raw := range *input.Entries {
		if raw.Tenant != strings.TrimSpace(raw.Tenant) || raw.Tenant == "" || !validEntryState(raw.State) || raw.Revision < 0 {
			return ErrBadSnapshot
		}
		fp, err := normalizeFingerprint(raw.Fingerprint)
		if err != nil || fp != raw.Fingerprint {
			return ErrBadSnapshot
		}
		revision, ok := revisions[raw.Tenant]
		if !ok || raw.Revision > revision {
			return ErrBadSnapshot
		}
		tenantEntries := entries[raw.Tenant]
		if tenantEntries == nil {
			tenantEntries = make(map[SuppressionFingerprint]*SuppressionEntry)
			entries[raw.Tenant] = tenantEntries
		}
		if _, exists := tenantEntries[fp]; exists {
			return ErrBadSnapshot
		}
		entry := raw
		tenantEntries[fp] = &entry
	}

	events := make([]AuditEvent, 0, len(*input.AuditEvents))
	for _, event := range *input.AuditEvents {
		if !validAuditKind(event.Kind) || event.Tenant != strings.TrimSpace(event.Tenant) || event.Tenant == "" || event.Revision < 0 {
			return ErrBadSnapshot
		}
		fp, err := normalizeFingerprint(event.Fingerprint)
		if err != nil || fp != event.Fingerprint {
			return ErrBadSnapshot
		}
		if _, ok := revisions[event.Tenant]; !ok {
			return ErrBadSnapshot
		}
		events = append(events, event)
	}

	r.revisions = revisions
	r.entries = entries
	r.audit = events
	return nil
}

func normalizeTenant(tenant string) (string, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return "", ErrInvalidTenant
	}
	return tenant, nil
}

func normalizeFingerprint(fp SuppressionFingerprint) (SuppressionFingerprint, error) {
	ruleID := strings.TrimSpace(fp.RuleID)
	paramName := normalizeParamName(fp.ParamName)
	pathTemplate := normalizePathTemplate(fp.PathTemplate)
	if ruleID == "" || paramName == "" || pathTemplate == "" {
		return SuppressionFingerprint{}, ErrInvalidFingerprint
	}
	return SuppressionFingerprint{
		RuleID:       ruleID,
		ParamName:    paramName,
		PathTemplate: pathTemplate,
	}, nil
}

func normalizeHitFingerprint(hit HitObservation) (SuppressionFingerprint, error) {
	fp, err := normalizeFingerprint(SuppressionFingerprint{
		RuleID:       hit.RuleID,
		ParamName:    hit.ParamName,
		PathTemplate: hit.Path,
	})
	if err != nil {
		return SuppressionFingerprint{}, err
	}
	return fp, nil
}

func normalizeParamName(param string) string {
	param = strings.TrimSpace(param)
	param = strings.ToLower(param)
	for strings.HasSuffix(param, "[]") {
		param = strings.TrimSuffix(param, "[]")
	}
	return param
}

func normalizePathTemplate(path string) string {
	path = strings.TrimSpace(path)
	if cut := strings.IndexAny(path, "?#"); cut >= 0 {
		path = path[:cut]
	}
	if path == "" {
		return ""
	}

	var collapsed strings.Builder
	collapsed.Grow(len(path))
	previousSlash := false
	for i := 0; i < len(path); i++ {
		ch := path[i]
		if ch == '/' {
			if previousSlash {
				continue
			}
			previousSlash = true
		} else {
			previousSlash = false
		}
		collapsed.WriteByte(ch)
	}
	path = collapsed.String()

	if path == "/" {
		return "/"
	}
	path = strings.TrimRight(path, "/")
	if path == "" {
		return ""
	}

	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if isDecimalSegment(segment) || isLongHexSegment(segment) {
			segments[i] = "{id}"
		}
	}
	return strings.Join(segments, "/")
}

func isDecimalSegment(segment string) bool {
	if segment == "" {
		return false
	}
	for i := 0; i < len(segment); i++ {
		if segment[i] < '0' || segment[i] > '9' {
			return false
		}
	}
	return true
}

func isLongHexSegment(segment string) bool {
	if len(segment) < 8 {
		return false
	}
	for i := 0; i < len(segment); i++ {
		ch := segment[i]
		if ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f' || ch >= 'A' && ch <= 'F' {
			continue
		}
		return false
	}
	return true
}

func cloneEntry(entry *SuppressionEntry) SuppressionEntry {
	if entry == nil {
		return SuppressionEntry{}
	}
	return *entry
}

func (r *WafSuppressionRegistry) revisionOf(tenant string) int64 {
	if revision, ok := r.revisions[tenant]; ok {
		return revision
	}
	return 0
}

func (r *WafSuppressionRegistry) tenantEntries(tenant string) map[SuppressionFingerprint]*SuppressionEntry {
	entries := r.entries[tenant]
	if entries == nil {
		entries = make(map[SuppressionFingerprint]*SuppressionEntry)
		r.entries[tenant] = entries
		if _, ok := r.revisions[tenant]; !ok {
			r.revisions[tenant] = 0
		}
	}
	return entries
}

func (r *WafSuppressionRegistry) lookup(tenant string, fp SuppressionFingerprint) *SuppressionEntry {
	entries := r.entries[tenant]
	if entries == nil {
		return nil
	}
	return entries[fp]
}

func (r *WafSuppressionRegistry) quotaUsed(tenant string) int {
	used := 0
	for _, entry := range r.entries[tenant] {
		if entry.State == SuppressionActive || entry.State == SuppressionPending {
			used++
		}
	}
	return used
}

func (r *WafSuppressionRegistry) expireTenantDue(tenant string) {
	entries := r.entries[tenant]
	if len(entries) == 0 {
		return
	}
	for _, entry := range sortedEntryPointers(entries) {
		if isExpired(entry, r.now) {
			r.markExpired(entry)
		}
	}
}

func (r *WafSuppressionRegistry) expireAllDue() []SuppressionEntry {
	tenants := make([]string, 0, len(r.entries))
	for tenant := range r.entries {
		tenants = append(tenants, tenant)
	}
	sort.Strings(tenants)

	expired := make([]SuppressionEntry, 0)
	for _, tenant := range tenants {
		for _, entry := range sortedEntryPointers(r.entries[tenant]) {
			if !isExpired(entry, r.now) {
				continue
			}
			r.markExpired(entry)
			expired = append(expired, cloneEntry(entry))
		}
	}
	sort.Slice(expired, func(i, j int) bool {
		if expired[i].Tenant != expired[j].Tenant {
			return expired[i].Tenant < expired[j].Tenant
		}
		return fingerprintLess(expired[i].Fingerprint, expired[j].Fingerprint)
	})
	return expired
}

func isExpired(entry *SuppressionEntry, now time.Time) bool {
	if entry.State != SuppressionActive && entry.State != SuppressionPending {
		return false
	}
	return !now.Before(entry.ExpiresAt)
}

func (r *WafSuppressionRegistry) markExpired(entry *SuppressionEntry) {
	entry.State = SuppressionExpired
	r.audit = append(r.audit, AuditEvent{
		Kind:        AuditExpired,
		Tenant:      entry.Tenant,
		Fingerprint: entry.Fingerprint,
		Revision:    entry.Revision,
		At:          r.now,
	})
}

func sortedEntries(entries map[SuppressionFingerprint]*SuppressionEntry) []SuppressionEntry {
	pointers := sortedEntryPointers(entries)
	result := make([]SuppressionEntry, 0, len(pointers))
	for _, entry := range pointers {
		result = append(result, cloneEntry(entry))
	}
	return result
}

func sortedEntryPointers(entries map[SuppressionFingerprint]*SuppressionEntry) []*SuppressionEntry {
	result := make([]*SuppressionEntry, 0, len(entries))
	for _, entry := range entries {
		result = append(result, entry)
	}
	sort.Slice(result, func(i, j int) bool {
		return fingerprintLess(result[i].Fingerprint, result[j].Fingerprint)
	})
	return result
}

func fingerprintLess(a, b SuppressionFingerprint) bool {
	if a.RuleID != b.RuleID {
		return a.RuleID < b.RuleID
	}
	if a.ParamName != b.ParamName {
		return a.ParamName < b.ParamName
	}
	return a.PathTemplate < b.PathTemplate
}

func validEntryState(state string) bool {
	return state == SuppressionActive || state == SuppressionPending || state == SuppressionExpired
}

func validAuditKind(kind string) bool {
	return kind == AuditRegistered || kind == AuditPending || kind == AuditConfirmed || kind == AuditExpired
}
