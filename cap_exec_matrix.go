package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Errors returned by the capability execution matrix.
var (
	ErrInvalidState       = errors.New("invalid capability state")
	ErrInvalidSet         = errors.New("unknown capability set")
	ErrInvalidFile        = errors.New("invalid file capability record")
	ErrFileExists         = errors.New("file capability record exists")
	ErrFileNotFound       = errors.New("file capability record not found")
	ErrInvalidRequest     = errors.New("invalid execution request")
	ErrDeclaredViolation  = errors.New("capability exceeds declaration")
	ErrDropUnknown        = errors.New("drop of unheld capability")
	ErrWiden              = errors.New("narrow would widen a capability set")
	ErrReWiden            = errors.New("re-widen within single execution")
	ErrAmbientNotEligible = errors.New("ambient raise not eligible")
	ErrAmbientConflict    = errors.New("ambient raise conflicts with file capability")
	ErrOverrun            = errors.New("capability set overrun")
	ErrBadSnapshot        = errors.New("malformed capability snapshot")
)

// Capability set names.
const (
	SetInheritable = "inheritable"
	SetPermitted   = "permitted"
	SetEffective   = "effective"
	SetAmbient     = "ambient"

	snapshotKind    = "cap-exec-matrix-snapshot"
	snapshotVersion = 1
)

// capabilitySetOrder is the fixed evaluation and output order.
var capabilitySetOrder = []string{
	SetInheritable,
	SetPermitted,
	SetEffective,
	SetAmbient,
}

// CapDeclaration is the declared ceiling of the four capability sets.
type CapDeclaration struct {
	Inheritable []string
	Permitted   []string
	Effective   []string
	Ambient     []string
}

// CapSnapshot is one full four set capability state.
type CapSnapshot struct {
	Inheritable []string
	Permitted   []string
	Effective   []string
	Ambient     []string
}

// FileCap is the capability part of one executable file record.
type FileCap struct {
	Name        string
	Permitted   bool
	Inheritable bool
}

// ExecRequest is one execution transition request.
type ExecRequest struct {
	ID              string
	FileID          string
	DropInheritable []string
	DropAmbient     []string
	RaiseAmbient    []string
	KeepEffective   bool
}

// CapDelta is the per set change of one accepted execution.
type CapDelta struct {
	Set     string
	Added   []string
	Removed []string
}

// ExecOutcome is the committed or rolled back result of one execution.
type ExecOutcome struct {
	RequestID string
	Accepted  bool
	Reason    string
	Before    CapSnapshot
	After     CapSnapshot
	Deltas    []CapDelta
}

// SetStats accumulates counters for one capability set.
type SetStats struct {
	Added    int `json:"added"`
	Removed  int `json:"removed"`
	Rejected int `json:"rejected"`
	Overruns int `json:"overruns"`
}

// ExecStats accumulates module wide counters.
type ExecStats struct {
	Accepted  int                 `json:"accepted"`
	Rejected  int                 `json:"rejected"`
	Rollbacks int                 `json:"rollbacks"`
	Overruns  int                 `json:"overruns"`
	BySet     map[string]SetStats `json:"by_set,omitempty"`
}

// CapExecMatrix evaluates the transfer of the four capability sets across an
// execution boundary and commits it as one atomic transition.
type CapExecMatrix struct {
	mu        sync.Mutex
	decl      CapDeclaration
	state     CapSnapshot
	files     map[string][]FileCap
	committed map[string]ExecOutcome
	stats     ExecStats
}

type snapshotPayload struct {
	Kind        string                 `json:"kind"`
	Version     int                    `json:"version"`
	Declaration CapDeclaration         `json:"declaration"`
	State       CapSnapshot            `json:"state"`
	Files       map[string][]FileCap   `json:"files"`
	Committed   map[string]ExecOutcome `json:"committed"`
	Stats       ExecStats              `json:"stats"`
}

// NewCapExecMatrix builds a matrix from the declared ceiling and the initial
// capability state.
func NewCapExecMatrix(decl CapDeclaration, initial CapSnapshot) (*CapExecMatrix, error) {
	declaration := normalizeDeclaration(decl)
	state := normalizeSnapshot(initial)
	if err := validateInitialState(declaration, state); err != nil {
		return nil, err
	}

	return &CapExecMatrix{
		decl:      declaration,
		state:     state,
		files:     make(map[string][]FileCap),
		committed: make(map[string]ExecOutcome),
		stats:     newExecStats(),
	}, nil
}

// Declaration returns the current declared ceiling.
func (m *CapExecMatrix) Declaration() CapDeclaration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneDeclaration(m.decl)
}

// Current returns the current four set capability state.
func (m *CapExecMatrix) Current() CapSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneSnapshot(m.state)
}

// RegisterFile records the capability part of one executable file.
func (m *CapExecMatrix) RegisterFile(fileID string, caps []FileCap) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(fileID) == "" {
		return fmt.Errorf("%w: blank file id", ErrInvalidFile)
	}

	record := make([]FileCap, 0, len(caps))
	for _, capRecord := range caps {
		if strings.TrimSpace(capRecord.Name) == "" {
			return fmt.Errorf("%w: blank capability name", ErrInvalidFile)
		}
		record = append(record, capRecord)
	}

	if _, exists := m.files[fileID]; exists {
		return fmt.Errorf("%w: %q", ErrFileExists, fileID)
	}

	m.files[fileID] = record
	return nil
}

// FileCaps returns the registered capability record of one file.
func (m *CapExecMatrix) FileCaps(fileID string) ([]FileCap, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	caps, ok := m.files[fileID]
	if !ok {
		return nil, false
	}
	return cloneFileCaps(caps), true
}

// Execute evaluates one execution transition and commits it atomically, or
// rolls all four sets back on rejection.
func (m *CapExecMatrix) Execute(req ExecRequest) (ExecOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(req.ID) == "" {
		return m.rejectLocked(req, CapSnapshot{}, fmt.Errorf("%w: blank request id", ErrInvalidRequest), "")
	}

	if cached, ok := m.committed[req.ID]; ok {
		return cloneOutcome(cached), nil
	}

	before := cloneSnapshot(m.state)
	after := cloneSnapshot(before)
	droppedInheritable := make(map[string]struct{})
	droppedAmbient := make(map[string]struct{})

	for _, name := range req.DropInheritable {
		if !containsString(before.Inheritable, name) {
			return m.rejectLocked(req, before, fmt.Errorf("%w: %s %q", ErrDropUnknown, SetInheritable, name), SetInheritable)
		}
		droppedInheritable[name] = struct{}{}
		after.Inheritable = removeString(after.Inheritable, name)
	}

	for _, name := range req.DropAmbient {
		if !containsString(before.Ambient, name) {
			return m.rejectLocked(req, before, fmt.Errorf("%w: %s %q", ErrDropUnknown, SetAmbient, name), SetAmbient)
		}
		droppedAmbient[name] = struct{}{}
		after.Ambient = removeString(after.Ambient, name)
	}

	var fileCaps []FileCap
	if req.FileID != "" {
		storedCaps, ok := m.files[req.FileID]
		if !ok {
			return m.rejectLocked(req, before, fmt.Errorf("%w: %q", ErrFileNotFound, req.FileID), "")
		}
		fileCaps = cloneFileCaps(storedCaps)
	}

	filePermittedGrowth := make([]string, 0)
	for _, capRecord := range fileCaps {
		if capRecord.Permitted && !containsString(before.Permitted, capRecord.Name) &&
			!containsString(filePermittedGrowth, capRecord.Name) {
			filePermittedGrowth = append(filePermittedGrowth, capRecord.Name)
		}

		if capRecord.Inheritable {
			if _, dropped := droppedInheritable[capRecord.Name]; dropped {
				return m.rejectLocked(req, before,
					fmt.Errorf("%w: %s %q", ErrReWiden, SetInheritable, capRecord.Name), SetInheritable)
			}
		}
	}

	if len(filePermittedGrowth) > 0 && len(req.RaiseAmbient) > 0 {
		return m.rejectLocked(req, before,
			fmt.Errorf("%w: file permitted growth %v with ambient raise", ErrAmbientConflict, filePermittedGrowth), SetPermitted)
	}

	for _, capRecord := range fileCaps {
		if capRecord.Permitted {
			after.Permitted = addUniqueString(after.Permitted, capRecord.Name)
		}
		if capRecord.Inheritable {
			after.Inheritable = addUniqueString(after.Inheritable, capRecord.Name)
		}
	}

	for _, name := range req.RaiseAmbient {
		if _, dropped := droppedAmbient[name]; dropped {
			return m.rejectLocked(req, before, fmt.Errorf("%w: %s %q", ErrReWiden, SetAmbient, name), SetAmbient)
		}
	}

	for _, name := range req.RaiseAmbient {
		if !containsString(before.Permitted, name) || !containsString(before.Inheritable, name) {
			return m.rejectLocked(req, before, fmt.Errorf("%w: %q", ErrAmbientNotEligible, name), SetAmbient)
		}
	}

	for _, name := range req.RaiseAmbient {
		after.Ambient = addUniqueString(after.Ambient, name)
	}

	if req.KeepEffective {
		after.Effective = cloneStrings(after.Permitted)
	} else {
		after.Effective = []string{}
	}

	newIntersection := stringSetIntersection(after.Permitted, after.Inheritable)
	after.Ambient = filterStrings(after.Ambient, func(name string) bool {
		_, ok := newIntersection[name]
		return ok
	})
	after = normalizeSnapshot(after)

	for _, setName := range capabilitySetOrder {
		got := snapshotSet(&after, setName)
		declared := declarationSet(&m.decl, setName)
		if !isSubset(got, declared) {
			return m.rejectLocked(req, before, fmt.Errorf("%w: %s", ErrOverrun, setName), setName)
		}
	}

	deltas := make([]CapDelta, 0, len(capabilitySetOrder))
	for _, setName := range capabilitySetOrder {
		beforeSet := snapshotSet(&before, setName)
		afterSet := snapshotSet(&after, setName)
		deltas = append(deltas, CapDelta{
			Set:     setName,
			Added:   orderedDifference(afterSet, beforeSet),
			Removed: orderedDifference(beforeSet, afterSet),
		})
	}

	outcome := ExecOutcome{
		RequestID: req.ID,
		Accepted:  true,
		Before:    cloneSnapshot(before),
		After:     cloneSnapshot(after),
		Deltas:    deltas,
	}

	m.state = cloneSnapshot(after)
	m.stats.Accepted++
	for _, delta := range deltas {
		setStats := m.stats.BySet[delta.Set]
		setStats.Added += len(delta.Added)
		setStats.Removed += len(delta.Removed)
		m.stats.BySet[delta.Set] = setStats
	}
	m.committed[req.ID] = cloneOutcome(outcome)

	return cloneOutcome(outcome), nil
}

// Narrow shrinks one capability set to a subset of its current value.
func (m *CapExecMatrix) Narrow(set string, caps []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !isKnownSet(set) {
		return fmt.Errorf("%w: %q", ErrInvalidSet, set)
	}

	target := normalizeStrings(caps)
	current := snapshotSet(&m.state, set)
	if !isSubset(target, current) {
		return fmt.Errorf("%w: %s", ErrWiden, set)
	}

	setSnapshotField(&m.state, set, target)
	return nil
}

// UpdateDeclaration replaces the declared ceiling for later executions.
func (m *CapExecMatrix) UpdateDeclaration(decl CapDeclaration) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := normalizeDeclaration(decl)
	if !declarationAmbientAllowed(next) {
		return fmt.Errorf("%w: declaration ambient is outside permitted/inheritable intersection", ErrDeclaredViolation)
	}

	for _, setName := range capabilitySetOrder {
		current := snapshotSet(&m.state, setName)
		ceiling := declarationSet(&next, setName)
		if !isSubset(current, ceiling) {
			return fmt.Errorf("%w: %s", ErrDeclaredViolation, setName)
		}
	}

	m.decl = next
	return nil
}

// Stats returns a copy of the module counters.
func (m *CapExecMatrix) Stats() ExecStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneStats(m.stats)
}

// Snapshot exports declaration, sets, file records and committed requests.
func (m *CapExecMatrix) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	payload := snapshotPayload{
		Kind:        snapshotKind,
		Version:     snapshotVersion,
		Declaration: cloneDeclaration(m.decl),
		State:       cloneSnapshot(m.state),
		Files:       cloneFileTable(m.files),
		Committed:   cloneCommitted(m.committed),
		Stats:       cloneStats(m.stats),
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal capability snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the module state atomically from a snapshot.
func (m *CapExecMatrix) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Kind != snapshotKind || payload.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot format", ErrBadSnapshot)
	}

	declaration := normalizeDeclaration(payload.Declaration)
	state := normalizeSnapshot(payload.State)
	if !declarationAmbientAllowed(declaration) {
		return fmt.Errorf("%w: invalid declaration ambient ceiling", ErrBadSnapshot)
	}
	for _, setName := range capabilitySetOrder {
		if !isSubset(snapshotSet(&state, setName), declarationSet(&declaration, setName)) {
			return fmt.Errorf("%w: state %s exceeds declaration", ErrBadSnapshot, setName)
		}
	}

	files := make(map[string][]FileCap, len(payload.Files))
	for fileID, caps := range payload.Files {
		files[fileID] = cloneFileCaps(caps)
	}

	committed := make(map[string]ExecOutcome, len(payload.Committed))
	for requestID, outcome := range payload.Committed {
		committed[requestID] = cloneOutcome(outcome)
	}

	stats := normalizeStats(payload.Stats)

	m.decl = declaration
	m.state = state
	m.files = files
	m.committed = committed
	m.stats = stats
	return nil
}

func (m *CapExecMatrix) rejectLocked(req ExecRequest, before CapSnapshot, cause error, setName string) (ExecOutcome, error) {
	m.stats.Rejected++
	m.stats.Rollbacks++

	if m.stats.BySet == nil {
		m.stats.BySet = newSetStatsMap()
	}
	if setName != "" && isKnownSet(setName) {
		setStats := m.stats.BySet[setName]
		setStats.Rejected++
		if errors.Is(cause, ErrOverrun) {
			setStats.Overruns++
			m.stats.Overruns++
		}
		m.stats.BySet[setName] = setStats
	} else if errors.Is(cause, ErrOverrun) {
		m.stats.Overruns++
	}

	outcome := ExecOutcome{
		RequestID: req.ID,
		Accepted:  false,
		Reason:    cause.Error(),
		Before:    cloneSnapshot(before),
		After:     cloneSnapshot(before),
		Deltas:    []CapDelta{},
	}
	return outcome, cause
}

func newExecStats() ExecStats {
	return ExecStats{BySet: newSetStatsMap()}
}

func newSetStatsMap() map[string]SetStats {
	result := make(map[string]SetStats, len(capabilitySetOrder))
	for _, setName := range capabilitySetOrder {
		result[setName] = SetStats{}
	}
	return result
}

func normalizeStats(stats ExecStats) ExecStats {
	if stats.BySet == nil {
		stats.BySet = newSetStatsMap()
		return stats
	}
	for _, setName := range capabilitySetOrder {
		if _, ok := stats.BySet[setName]; !ok {
			stats.BySet[setName] = SetStats{}
		}
	}
	return stats
}

func cloneStats(stats ExecStats) ExecStats {
	result := stats
	if stats.BySet != nil {
		result.BySet = make(map[string]SetStats, len(stats.BySet))
		for setName, setStats := range stats.BySet {
			result.BySet[setName] = setStats
		}
	}
	return result
}

func validateInitialState(decl CapDeclaration, state CapSnapshot) error {
	if !declarationAmbientAllowed(decl) {
		return fmt.Errorf("%w: declaration ambient must be within permitted and inheritable", ErrInvalidState)
	}

	for _, setName := range capabilitySetOrder {
		if !isSubset(snapshotSet(&state, setName), declarationSet(&decl, setName)) {
			return fmt.Errorf("%w: initial %s exceeds declaration", ErrInvalidState, setName)
		}
	}

	if !isSubset(state.Ambient, state.Permitted) || !isSubset(state.Ambient, state.Inheritable) {
		return fmt.Errorf("%w: initial ambient must be within permitted and inheritable", ErrInvalidState)
	}
	return nil
}

func declarationAmbientAllowed(decl CapDeclaration) bool {
	intersection := stringSetIntersection(decl.Permitted, decl.Inheritable)
	for _, name := range decl.Ambient {
		if _, ok := intersection[name]; !ok {
			return false
		}
	}
	return true
}

func isKnownSet(set string) bool {
	for _, candidate := range capabilitySetOrder {
		if candidate == set {
			return true
		}
	}
	return false
}

func snapshotSet(snapshot *CapSnapshot, set string) []string {
	switch set {
	case SetInheritable:
		return snapshot.Inheritable
	case SetPermitted:
		return snapshot.Permitted
	case SetEffective:
		return snapshot.Effective
	case SetAmbient:
		return snapshot.Ambient
	default:
		return nil
	}
}

func setSnapshotField(snapshot *CapSnapshot, set string, value []string) {
	switch set {
	case SetInheritable:
		snapshot.Inheritable = value
	case SetPermitted:
		snapshot.Permitted = value
	case SetEffective:
		snapshot.Effective = value
	case SetAmbient:
		snapshot.Ambient = value
	}
}

func declarationSet(decl *CapDeclaration, set string) []string {
	switch set {
	case SetInheritable:
		return decl.Inheritable
	case SetPermitted:
		return decl.Permitted
	case SetEffective:
		return decl.Effective
	case SetAmbient:
		return decl.Ambient
	default:
		return nil
	}
}

func normalizeDeclaration(decl CapDeclaration) CapDeclaration {
	return CapDeclaration{
		Inheritable: normalizeStrings(decl.Inheritable),
		Permitted:   normalizeStrings(decl.Permitted),
		Effective:   normalizeStrings(decl.Effective),
		Ambient:     normalizeStrings(decl.Ambient),
	}
}

func normalizeSnapshot(snapshot CapSnapshot) CapSnapshot {
	return CapSnapshot{
		Inheritable: normalizeStrings(snapshot.Inheritable),
		Permitted:   normalizeStrings(snapshot.Permitted),
		Effective:   normalizeStrings(snapshot.Effective),
		Ambient:     normalizeStrings(snapshot.Ambient),
	}
}

func normalizeStrings(values []string) []string {
	return uniqueStrings(values)
}

func uniqueStrings(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	copy(result, values)
	return result
}

func cloneDeclaration(decl CapDeclaration) CapDeclaration {
	return CapDeclaration{
		Inheritable: cloneStrings(decl.Inheritable),
		Permitted:   cloneStrings(decl.Permitted),
		Effective:   cloneStrings(decl.Effective),
		Ambient:     cloneStrings(decl.Ambient),
	}
}

func cloneSnapshot(snapshot CapSnapshot) CapSnapshot {
	return CapSnapshot{
		Inheritable: cloneStrings(snapshot.Inheritable),
		Permitted:   cloneStrings(snapshot.Permitted),
		Effective:   cloneStrings(snapshot.Effective),
		Ambient:     cloneStrings(snapshot.Ambient),
	}
}

func cloneFileCaps(caps []FileCap) []FileCap {
	if caps == nil {
		return nil
	}
	result := make([]FileCap, len(caps))
	copy(result, caps)
	return result
}

func cloneFileTable(files map[string][]FileCap) map[string][]FileCap {
	result := make(map[string][]FileCap, len(files))
	for fileID, caps := range files {
		result[fileID] = cloneFileCaps(caps)
	}
	return result
}

func cloneOutcome(outcome ExecOutcome) ExecOutcome {
	result := outcome
	result.Before = cloneSnapshot(outcome.Before)
	result.After = cloneSnapshot(outcome.After)
	if outcome.Deltas != nil {
		result.Deltas = make([]CapDelta, len(outcome.Deltas))
		for i, delta := range outcome.Deltas {
			result.Deltas[i] = CapDelta{
				Set:     delta.Set,
				Added:   cloneStrings(delta.Added),
				Removed: cloneStrings(delta.Removed),
			}
		}
	}
	return result
}

func cloneCommitted(committed map[string]ExecOutcome) map[string]ExecOutcome {
	result := make(map[string]ExecOutcome, len(committed))
	for requestID, outcome := range committed {
		result[requestID] = cloneOutcome(outcome)
	}
	return result
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func addUniqueString(values []string, value string) []string {
	if containsString(values, value) {
		return values
	}
	return append(values, value)
}

func removeString(values []string, target string) []string {
	result := values[:0:0]
	for _, value := range values {
		if value == target {
			continue
		}
		result = append(result, value)
	}
	return result
}

func filterStrings(values []string, keep func(string) bool) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, duplicate := seen[value]; duplicate || !keep(value) {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func stringSetIntersection(left []string, right []string) map[string]struct{} {
	rightSet := make(map[string]struct{}, len(right))
	for _, value := range right {
		rightSet[value] = struct{}{}
	}
	result := make(map[string]struct{})
	for _, value := range left {
		if _, ok := rightSet[value]; ok {
			result[value] = struct{}{}
		}
	}
	return result
}

func isSubset(candidate []string, ceiling []string) bool {
	allowed := make(map[string]struct{}, len(ceiling))
	for _, value := range ceiling {
		allowed[value] = struct{}{}
	}
	for _, value := range candidate {
		if _, ok := allowed[value]; !ok {
			return false
		}
	}
	return true
}

func orderedDifference(left []string, right []string) []string {
	rightSet := make(map[string]struct{}, len(right))
	for _, value := range right {
		rightSet[value] = struct{}{}
	}
	result := make([]string, 0)
	seen := make(map[string]struct{})
	for _, value := range left {
		if _, inRight := rightSet[value]; inRight {
			continue
		}
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
