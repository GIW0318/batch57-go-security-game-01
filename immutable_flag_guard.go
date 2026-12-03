// Package task models temporary removal and automatic restoration of a
// read-only attribute: a grant makes one protected object writable only for
// allowed paths and until a deadline, and every grant is bound to exactly one
// restore result. A failed restore locks the object down until an explicit
// recovery repairs it.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
)

// Errors returned by ImmutableFlagGuard.
var (
	ErrInvalidObject  = errors.New("invalid protected object")
	ErrObjectExists   = errors.New("protected object already registered")
	ErrObjectNotFound = errors.New("protected object not found")
	ErrObjectLimit    = errors.New("protected object limit reached")
	ErrInvalidGrant   = errors.New("invalid grant")
	ErrInvalidPath    = errors.New("invalid grant path")
	ErrGrantNotFound  = errors.New("grant not found")
	ErrGrantState     = errors.New("grant state conflict")
	ErrGrantActive    = errors.New("another grant is live for the object")
	ErrGrantLimit     = errors.New("live grant limit reached")
	ErrGrantLifetime  = errors.New("grant lifetime exceeds the maximum")
	ErrGrantExpired   = errors.New("grant expired")
	ErrFlagRestricted = errors.New("object is restricted after a failed restore")
	ErrPathNotAllowed = errors.New("write path outside the grant")
	ErrRestoreFailed  = errors.New("flag restore failed")
	ErrBadSnapshot    = errors.New("malformed flag snapshot")
)

// Flag states.
const (
	FlagReadOnly   = "readonly"
	FlagWritable   = "writable"
	FlagRestoring  = "restoring"
	FlagRestricted = "restricted"
)

// Grant states.
const (
	GrantIssued   = "issued"
	GrantActive   = "active"
	GrantRestored = "restored"
	GrantFailed   = "failed"
	GrantExpired  = "expired"
)

// Restore result states.
const (
	RestoreNone     = "none"
	RestoreRestored = "restored"
	RestoreFailed   = "failed"
	RestoreRepaired = "repaired"
)

const (
	snapshotFormat  = "immutable-flag-guard-snapshot"
	snapshotVersion = 1
)

// FlagConfig carries the hard limits of the module.
type FlagConfig struct {
	MaxObjects       int
	MaxActiveGrants  int
	MaxPathsPerGrant int
	MaxGrantTicks    int64
}

// ProtectedFlag is one protected object and its read-only attribute state.
type ProtectedFlag struct {
	ObjectID     string
	Attribute    string
	State        string
	GrantID      string
	GrantUntil   int64
	RestoreState string
	RestoredAt   int64
}

// Grant is one temporary write grant.
type Grant struct {
	ID         string
	ObjectID   string
	Attribute  string
	Paths      []string
	State      string
	IssuedAt   int64
	ExpiresAt  int64
	RestoredAt int64
	Seq        uint64
}

// RestoreResult reports one restore attempt.
type RestoreResult struct {
	ObjectID string
	GrantID  string
	State    string
	Tick     int64
	Attempts int
	Detail   string
}

// snapshotEnvelope is the serialized guard state: objects, grants, the shared
// logical clock, armed failure markers and the bound restore results.
type snapshotEnvelope struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Now     int64           `json:"now"`
	Seq     uint64          `json:"seq"`
	Objects []ProtectedFlag `json:"objects"`
	Grants  []Grant         `json:"grants"`
	Results []RestoreResult `json:"results"`
	Faults  []string        `json:"faults"`
}

// ImmutableFlagGuard owns protected objects, grants and restore latches.
// Every public method is serialized by mu so that concurrent issuance for the
// same object has exactly one winner and snapshot/restore never observes a
// half-finished transition.
type ImmutableFlagGuard struct {
	cfg     FlagConfig
	mu      sync.Mutex
	now     int64
	seq     uint64
	objects map[string]*ProtectedFlag
	grants  map[string]*Grant
	order   []string
	results map[string]RestoreResult
	faults  map[string]bool
}

// NewImmutableFlagGuard builds an empty guard with the given limits.
func NewImmutableFlagGuard(cfg FlagConfig) *ImmutableFlagGuard {
	return &ImmutableFlagGuard{
		cfg:     cfg,
		objects: make(map[string]*ProtectedFlag),
		grants:  make(map[string]*Grant),
		results: make(map[string]RestoreResult),
		faults:  make(map[string]bool),
	}
}

// Config returns the limits the guard was built with.
func (g *ImmutableFlagGuard) Config() FlagConfig {
	return g.cfg
}

// SetNow moves the logical clock used for every deadline comparison.
func (g *ImmutableFlagGuard) SetNow(tick int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = tick
}

// RegisterObject registers one protected object with a read-only attribute.
func (g *ImmutableFlagGuard) RegisterObject(objectID, attribute string) (ProtectedFlag, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if objectID == "" || attribute == "" {
		return ProtectedFlag{}, ErrInvalidObject
	}
	if _, exists := g.objects[objectID]; exists {
		return ProtectedFlag{}, ErrObjectExists
	}
	if len(g.objects) >= g.cfg.MaxObjects {
		return ProtectedFlag{}, ErrObjectLimit
	}

	flag := &ProtectedFlag{
		ObjectID:     objectID,
		Attribute:    attribute,
		State:        FlagReadOnly,
		RestoreState: RestoreNone,
	}
	g.objects[objectID] = flag
	return *flag, nil
}

// IssueGrant opens one temporary write grant for a read-only object. Issuing
// never changes the object state; activation is a separate explicit step.
func (g *ImmutableFlagGuard) IssueGrant(objectID string, paths []string, expiresAt int64) (Grant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	object, ok := g.objects[objectID]
	if !ok {
		return Grant{}, ErrObjectNotFound
	}
	switch object.State {
	case FlagRestricted:
		return Grant{}, ErrFlagRestricted
	case FlagWritable, FlagRestoring:
		return Grant{}, ErrGrantActive
	}

	if len(paths) == 0 || len(paths) > g.cfg.MaxPathsPerGrant {
		return Grant{}, ErrInvalidGrant
	}
	seen := make(map[string]struct{}, len(paths))
	for _, raw := range paths {
		if !validGrantPath(raw) {
			return Grant{}, ErrInvalidPath
		}
		if _, duplicated := seen[raw]; duplicated {
			return Grant{}, ErrInvalidPath
		}
		seen[raw] = struct{}{}
	}

	if expiresAt <= g.now {
		return Grant{}, ErrInvalidGrant
	}
	if expiresAt-g.now > g.cfg.MaxGrantTicks {
		return Grant{}, ErrGrantLifetime
	}

	if g.liveGrantForObjectLocked(objectID) != nil {
		return Grant{}, ErrGrantActive
	}
	if g.liveGrantCountLocked() >= g.cfg.MaxActiveGrants {
		return Grant{}, ErrGrantLimit
	}

	g.seq++
	grant := &Grant{
		ID:        fmt.Sprintf("grant-%d", g.seq),
		ObjectID:  objectID,
		Attribute: object.Attribute,
		Paths:     append([]string(nil), paths...),
		State:     GrantIssued,
		IssuedAt:  g.now,
		ExpiresAt: expiresAt,
		Seq:       g.seq,
	}
	g.grants[grant.ID] = grant
	g.order = append(g.order, grant.ID)
	return cloneGrant(grant), nil
}

// ActivateGrant turns an issued grant into an active relaxation and marks the
// object writable with the grant number and deadline recorded on the flag.
func (g *ImmutableFlagGuard) ActivateGrant(grantID string) (Grant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	grant, ok := g.grants[grantID]
	if !ok {
		return Grant{}, ErrGrantNotFound
	}
	if grant.State != GrantIssued {
		return cloneGrant(grant), ErrGrantState
	}
	if g.now >= grant.ExpiresAt {
		grant.State = GrantExpired
		return cloneGrant(grant), ErrGrantExpired
	}

	grant.State = GrantActive
	object := g.objects[grant.ObjectID]
	object.State = FlagWritable
	object.GrantID = grant.ID
	object.GrantUntil = grant.ExpiresAt
	object.RestoreState = RestoreNone
	object.RestoredAt = 0
	return cloneGrant(grant), nil
}

// AuthorizeWrite checks one write path against an active grant. A write
// attempted at or after the deadline first triggers the bound restore and
// then reports expiry.
func (g *ImmutableFlagGuard) AuthorizeWrite(grantID, writePath string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	grant, ok := g.grants[grantID]
	if !ok {
		return ErrGrantNotFound
	}
	if grant.State != GrantActive {
		return ErrGrantState
	}
	if !writePathAllowed(grant.Paths, writePath) {
		return ErrPathNotAllowed
	}
	if g.now >= grant.ExpiresAt {
		if _, err := g.restoreLocked(grantID); err != nil {
			return err
		}
		return ErrGrantExpired
	}
	return nil
}

// CompleteWrite runs the single paired restore for an active grant and returns
// the bound result. Repeated calls return the same result without touching the
// object attribute again.
func (g *ImmutableFlagGuard) CompleteWrite(grantID string) (RestoreResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	grant, ok := g.grants[grantID]
	if !ok {
		return RestoreResult{}, ErrGrantNotFound
	}
	if grant.State == GrantIssued {
		return RestoreResult{}, ErrGrantState
	}
	return g.restoreLocked(grantID)
}

// RestoreGrant is the explicit restore entry point. It shares the exact same
// one-shot restore latch as CompleteWrite.
func (g *ImmutableFlagGuard) RestoreGrant(grantID string) (RestoreResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	grant, ok := g.grants[grantID]
	if !ok {
		return RestoreResult{}, ErrGrantNotFound
	}
	if grant.State == GrantIssued {
		return RestoreResult{}, ErrGrantState
	}
	return g.restoreLocked(grantID)
}

// ExpireGrants sweeps due grants in deadline order (ties broken by issue
// sequence). Issued grants are closed as expired without a restore result;
// active grants go through the paired restore and their results are returned.
// A repeated sweep returns nothing because every processed grant is terminal.
func (g *ImmutableFlagGuard) ExpireGrants() []RestoreResult {
	g.mu.Lock()
	defer g.mu.Unlock()

	type dueGrant struct {
		id       string
		deadline int64
		seq      uint64
	}
	due := make([]dueGrant, 0)
	for _, id := range g.order {
		grant := g.grants[id]
		if !grantLive(grant.State) {
			continue
		}
		if grant.ExpiresAt > g.now {
			continue
		}
		due = append(due, dueGrant{id: id, deadline: grant.ExpiresAt, seq: grant.Seq})
	}
	sort.SliceStable(due, func(i, j int) bool {
		if due[i].deadline != due[j].deadline {
			return due[i].deadline < due[j].deadline
		}
		return due[i].seq < due[j].seq
	})

	results := make([]RestoreResult, 0)
	for _, item := range due {
		grant := g.grants[item.id]
		switch grant.State {
		case GrantIssued:
			grant.State = GrantExpired
		case GrantActive:
			result, _ := g.restoreLocked(item.id)
			results = append(results, result)
		}
	}
	return results
}

// FaultNextRestore arms a one-shot underlying-storage rejection for the next
// restore of objectID.
func (g *ImmutableFlagGuard) FaultNextRestore(objectID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.objects[objectID]; !ok {
		return ErrObjectNotFound
	}
	g.faults[objectID] = true
	return nil
}

// RecoverObject repairs a restricted object back to read-only and records the
// repair. Historical failed grants keep their failed state and result.
func (g *ImmutableFlagGuard) RecoverObject(objectID string) (ProtectedFlag, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	object, ok := g.objects[objectID]
	if !ok {
		return ProtectedFlag{}, ErrObjectNotFound
	}
	if object.State != FlagRestricted {
		return ProtectedFlag{}, ErrGrantState
	}

	delete(g.faults, objectID)
	object.State = FlagReadOnly
	object.RestoreState = RestoreRepaired
	object.RestoredAt = g.now
	object.GrantUntil = 0
	return *object, nil
}

// FlagOf returns one protected object.
func (g *ImmutableFlagGuard) FlagOf(objectID string) (ProtectedFlag, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	object, ok := g.objects[objectID]
	if !ok {
		return ProtectedFlag{}, false
	}
	return *object, true
}

// GrantOf returns one grant.
func (g *ImmutableFlagGuard) GrantOf(grantID string) (Grant, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	grant, ok := g.grants[grantID]
	if !ok {
		return Grant{}, false
	}
	return cloneGrant(grant), true
}

// GrantHistory lists one object's grants ordered by issue sequence.
func (g *ImmutableFlagGuard) GrantHistory(objectID string) []Grant {
	g.mu.Lock()
	defer g.mu.Unlock()

	history := make([]Grant, 0)
	for _, id := range g.order {
		grant := g.grants[id]
		if grant.ObjectID == objectID {
			history = append(history, cloneGrant(grant))
		}
	}
	return history
}

// Snapshot exports objects, grants, the logical clock, armed failure markers
// and every bound restore result as JSON bytes.
func (g *ImmutableFlagGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	envelope := snapshotEnvelope{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Now:     g.now,
		Seq:     g.seq,
		Objects: make([]ProtectedFlag, 0, len(g.objects)),
		Grants:  make([]Grant, 0, len(g.order)),
		Results: make([]RestoreResult, 0, len(g.results)),
		Faults:  make([]string, 0, len(g.faults)),
	}

	objectIDs := make([]string, 0, len(g.objects))
	for objectID := range g.objects {
		objectIDs = append(objectIDs, objectID)
	}
	sort.Strings(objectIDs)
	for _, objectID := range objectIDs {
		envelope.Objects = append(envelope.Objects, *g.objects[objectID])
	}
	for _, id := range g.order {
		envelope.Grants = append(envelope.Grants, cloneGrant(g.grants[id]))
	}
	for _, id := range g.order {
		if result, ok := g.results[id]; ok {
			envelope.Results = append(envelope.Results, result)
		}
	}
	for objectID := range g.faults {
		envelope.Faults = append(envelope.Faults, objectID)
	}
	sort.Strings(envelope.Faults)

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot. Malformed bytes or internally inconsistent state
// yield ErrBadSnapshot. After loading, any object still writable from the
// snapshot has its paired restore completed before new grants are allowed.
func (g *ImmutableFlagGuard) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&envelope); err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.now = envelope.Now
	g.seq = envelope.Seq
	g.objects = make(map[string]*ProtectedFlag, len(envelope.Objects))
	for i := range envelope.Objects {
		flag := envelope.Objects[i]
		g.objects[flag.ObjectID] = &flag
	}
	g.grants = make(map[string]*Grant, len(envelope.Grants))
	g.order = make([]string, 0, len(envelope.Grants))
	for i := range envelope.Grants {
		grant := envelope.Grants[i]
		g.grants[grant.ID] = &grant
		g.order = append(g.order, grant.ID)
	}
	g.results = make(map[string]RestoreResult, len(envelope.Results))
	for _, result := range envelope.Results {
		g.results[result.GrantID] = result
	}
	g.faults = make(map[string]bool, len(envelope.Faults))
	for _, objectID := range envelope.Faults {
		g.faults[objectID] = true
	}

	for i := range envelope.Objects {
		flag := &envelope.Objects[i]
		if flag.State == FlagWritable && flag.GrantID != "" {
			_, _ = g.restoreLocked(flag.GrantID)
		}
	}
	return nil
}

// restoreLocked executes the single restore bound to a grant. The caller must
// hold g.mu. The result latch makes every repeated trigger return the same
// RestoreResult and guarantees the object attribute is rewritten at most once
// per grant.
func (g *ImmutableFlagGuard) restoreLocked(grantID string) (RestoreResult, error) {
	grant, ok := g.grants[grantID]
	if !ok {
		return RestoreResult{}, ErrGrantNotFound
	}
	if result, bound := g.results[grantID]; bound {
		if result.State == RestoreFailed {
			return result, ErrRestoreFailed
		}
		return result, nil
	}
	if grant.State != GrantActive {
		return RestoreResult{}, ErrGrantState
	}

	object := g.objects[grant.ObjectID]
	result := RestoreResult{
		ObjectID: grant.ObjectID,
		GrantID:  grant.ID,
		Tick:     g.now,
		Attempts: 1,
	}

	if g.faults[grant.ObjectID] {
		delete(g.faults, grant.ObjectID)
		result.State = RestoreFailed
		result.Detail = "underlying storage rejected the read-only attribute restore"
		g.results[grantID] = result
		grant.State = GrantFailed
		grant.RestoredAt = g.now
		object.State = FlagRestricted
		object.RestoreState = RestoreFailed
		object.RestoredAt = g.now
		object.GrantUntil = 0
		return result, ErrRestoreFailed
	}

	result.State = RestoreRestored
	result.Detail = "read-only attribute restored after grant closure"
	g.results[grantID] = result
	grant.State = GrantRestored
	grant.RestoredAt = g.now
	object.State = FlagReadOnly
	object.RestoreState = RestoreRestored
	object.RestoredAt = g.now
	object.GrantUntil = 0
	return result, nil
}

func cloneGrant(grant *Grant) Grant {
	copied := *grant
	if grant.Paths != nil {
		copied.Paths = append([]string(nil), grant.Paths...)
	}
	return copied
}

func grantLive(state string) bool {
	return state == GrantIssued || state == GrantActive
}

func (g *ImmutableFlagGuard) liveGrantForObjectLocked(objectID string) *Grant {
	for _, id := range g.order {
		grant := g.grants[id]
		if grant.ObjectID == objectID && grantLive(grant.State) {
			return grant
		}
	}
	return nil
}

func (g *ImmutableFlagGuard) liveGrantCountLocked() int {
	count := 0
	for _, id := range g.order {
		if grantLive(g.grants[id].State) {
			count++
		}
	}
	return count
}

// validGrantPath enforces the issue-time path rules: absolute, no ".."
// segment. Duplicates are checked by the caller.
func validGrantPath(raw string) bool {
	if raw == "" || !strings.HasPrefix(raw, "/") {
		return false
	}
	for _, segment := range strings.Split(raw, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}

// writePathAllowed checks the write boundary with path cleaning so lexical
// traversal (for example /data/app/../secret) cannot escape an allowed root.
func writePathAllowed(roots []string, target string) bool {
	if target == "" || !strings.HasPrefix(target, "/") {
		return false
	}
	cleaned := path.Clean(target)
	if cleaned == "." || !strings.HasPrefix(cleaned, "/") {
		return false
	}
	for _, root := range roots {
		rootClean := path.Clean(root)
		if rootClean == "/" {
			return true
		}
		if cleaned == rootClean || strings.HasPrefix(cleaned, rootClean+"/") {
			return true
		}
	}
	return false
}

// validateSnapshot checks envelope shape and cross-entity consistency so that
// Restore never loads a state the guard could not have produced.
func validateSnapshot(envelope *snapshotEnvelope) error {
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	validFlagState := map[string]bool{
		FlagReadOnly: true, FlagWritable: true, FlagRestoring: true, FlagRestricted: true,
	}
	validGrantState := map[string]bool{
		GrantIssued: true, GrantActive: true, GrantRestored: true, GrantFailed: true, GrantExpired: true,
	}
	validResultState := map[string]bool{
		RestoreRestored: true, RestoreFailed: true,
	}

	objects := make(map[string]ProtectedFlag, len(envelope.Objects))
	for _, flag := range envelope.Objects {
		if flag.ObjectID == "" || flag.Attribute == "" || !validFlagState[flag.State] {
			return ErrBadSnapshot
		}
		if _, exists := objects[flag.ObjectID]; exists {
			return ErrBadSnapshot
		}
		objects[flag.ObjectID] = flag
	}

	grants := make(map[string]Grant, len(envelope.Grants))
	for _, grant := range envelope.Grants {
		if grant.ID == "" || grant.ObjectID == "" || !validGrantState[grant.State] {
			return ErrBadSnapshot
		}
		if _, exists := grants[grant.ID]; exists {
			return ErrBadSnapshot
		}
		object, ok := objects[grant.ObjectID]
		if !ok || grant.Attribute != object.Attribute {
			return ErrBadSnapshot
		}
		if len(grant.Paths) == 0 {
			return ErrBadSnapshot
		}
		for _, raw := range grant.Paths {
			if !validGrantPath(raw) {
				return ErrBadSnapshot
			}
		}
		if grant.ExpiresAt <= grant.IssuedAt {
			return ErrBadSnapshot
		}
		grants[grant.ID] = grant
	}

	for _, flag := range envelope.Objects {
		if flag.GrantID == "" {
			continue
		}
		grant, ok := grants[flag.GrantID]
		if !ok || grant.ObjectID != flag.ObjectID {
			return ErrBadSnapshot
		}
		switch flag.State {
		case FlagWritable:
			if grant.State != GrantActive {
				return ErrBadSnapshot
			}
		case FlagRestricted:
			if grant.State != GrantFailed {
				return ErrBadSnapshot
			}
		}
	}

	for _, result := range envelope.Results {
		grant, ok := grants[result.GrantID]
		if !ok || result.ObjectID != grant.ObjectID {
			return ErrBadSnapshot
		}
		if !validResultState[result.State] || result.Attempts < 1 {
			return ErrBadSnapshot
		}
	}

	for _, objectID := range envelope.Faults {
		if _, ok := objects[objectID]; !ok {
			return ErrBadSnapshot
		}
	}
	return nil
}
