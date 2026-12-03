package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidQuest     = errors.New("invalid quest")
	ErrQuestExists      = errors.New("quest already exists")
	ErrQuestNotFound    = errors.New("quest not found")
	ErrQuestLimit       = errors.New("quest limit reached")
	ErrInvalidStep      = errors.New("invalid step")
	ErrStepOrder        = errors.New("invalid step order")
	ErrVersionRegress   = errors.New("definition version did not advance")
	ErrMigrationPending = errors.New("migration already pending")
	ErrProgressLocked   = errors.New("quest progress is locked")
	ErrSubmissionLocked = errors.New("quest submission in progress")
	ErrNotMigratable    = errors.New("quest is not migratable")
	ErrNoPlan           = errors.New("migration plan is missing")
	ErrMigrationBlocked = errors.New("migration blocked by conflicts")
	ErrNotRemappable    = errors.New("step cannot be remapped")
	ErrNotArchivable    = errors.New("step cannot be archived")
	ErrNoConflict       = errors.New("no matching conflict")
	ErrConflictResolved = errors.New("conflict already resolved differently")
	ErrQuestState       = errors.New("quest state conflict")
	ErrBadSnapshot      = errors.New("malformed migration snapshot")
)

// Quest states.
const (
	QuestActive           = "active"
	QuestSubmitting       = "submitting"
	QuestPendingMigration = "pending_migration"
	QuestMigrated         = "migrated"
	QuestBlocked          = "blocked"
)

// Conflict codes.
const (
	CodeDuplicateTarget = "duplicate_target"
)

// MigratorConfig carries the hard limits of the migrator.
type MigratorConfig struct {
	MaxQuests int
	MaxSteps  int
}

// StepDef is one step of a quest definition.
type StepDef struct {
	ID    string
	Order int
}

// QuestState is one quest and its migration state.
type QuestState struct {
	ID             string
	Version        int
	State          string
	StepCount      int
	CompletedCount int
}

// StepMapping is one inherited step of a migration plan.
type StepMapping struct {
	OldStepID string
	NewStepID string
	NewOrder  int
}

// Conflict is one unresolved duplicate mapping target.
type Conflict struct {
	OldStepID string
	NewStepID string
	Code      string
}

// MigrationPlan is the mapping between the old and the new definition.
type MigrationPlan struct {
	QuestID     string
	FromVersion int
	ToVersion   int
	Mapped      []StepMapping
	Archived    []string
	Fresh       []string
	Conflicts   []Conflict
}

// MigrationRecord is the single committed migration of one quest.
type MigrationRecord struct {
	QuestID       string
	FromVersion   int
	ToVersion     int
	MappedCount   int
	ArchivedCount int
	Sequence      int64
}

// Progress is the read view of one quest after the current definition.
type Progress struct {
	QuestID   string
	Version   int
	Completed []string
	Archived  []string
	Pending   []string
}

type questRecord struct {
	id            string
	version       int
	state         string
	steps         []StepDef
	completed     map[string]bool
	archived      []string
	latestRecord  int
	pending       bool
	newVersion    int
	newSteps      []StepDef
	oldSteps      []StepDef
	oldCompleted  map[string]bool
	mappings      map[string]string
	archivedSteps map[string]bool
	resolutions   map[string]bool
	planned       bool
}

// QuestBranchMigrator owns quest definitions, progress and branch migrations.
type QuestBranchMigrator struct {
	cfg          MigratorConfig
	mu           sync.Mutex
	quests       map[string]*questRecord
	records      []MigrationRecord
	nextSequence int64
}

// NewQuestBranchMigrator builds an empty migrator with the given limits.
func NewQuestBranchMigrator(cfg MigratorConfig) *QuestBranchMigrator {
	return &QuestBranchMigrator{
		cfg:          cfg,
		quests:       make(map[string]*questRecord),
		nextSequence: 1,
	}
}

// Config returns the limits the migrator was built with.
func (m *QuestBranchMigrator) Config() MigratorConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// RegisterQuest adds one quest with its first step definition.
func (m *QuestBranchMigrator) RegisterQuest(questID string, version int, steps []StepDef) (QuestState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if questID == "" || version < 1 {
		return QuestState{}, ErrInvalidQuest
	}
	if _, ok := m.quests[questID]; ok {
		return QuestState{}, ErrQuestExists
	}
	if len(m.quests) >= m.cfg.MaxQuests {
		return QuestState{}, ErrQuestLimit
	}
	def, err := validateStepDefinition(steps, m.cfg.MaxSteps)
	if err != nil {
		return QuestState{}, err
	}

	r := &questRecord{
		id:           questID,
		version:      version,
		state:        QuestActive,
		steps:        def,
		completed:    make(map[string]bool),
		latestRecord: -1,
	}
	m.quests[questID] = r
	return stateOf(r), nil
}

// QuestStateOf returns one quest record.
func (m *QuestBranchMigrator) QuestStateOf(questID string) (QuestState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.quests[questID]
	if !ok {
		return QuestState{}, false
	}
	return stateOf(r), true
}

// ReplaceDefinition records a new step definition for one quest.
func (m *QuestBranchMigrator) ReplaceDefinition(questID string, version int, steps []StepDef) (QuestState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return QuestState{}, ErrQuestNotFound
	}
	switch r.state {
	case QuestSubmitting:
		return QuestState{}, ErrSubmissionLocked
	case QuestPendingMigration, QuestBlocked:
		return QuestState{}, ErrMigrationPending
	}
	if version <= r.version {
		return QuestState{}, ErrVersionRegress
	}
	def, err := validateStepDefinition(steps, m.cfg.MaxSteps)
	if err != nil {
		return QuestState{}, err
	}

	if len(r.completed) == 0 {
		r.version = version
		r.steps = def
		r.state = QuestActive
		r.archived = pruneArchived(r.archived, def)
		clearPending(r)
		return stateOf(r), nil
	}

	r.pending = true
	r.state = QuestPendingMigration
	r.newVersion = version
	r.newSteps = def
	r.oldSteps = copySteps(r.steps)
	r.oldCompleted = copySet(r.completed)
	r.mappings = make(map[string]string)
	r.archivedSteps = make(map[string]bool)
	r.resolutions = make(map[string]bool)
	r.planned = false
	return stateOf(r), nil
}

// CompleteStep marks one step as completed.
func (m *QuestBranchMigrator) CompleteStep(questID, stepID string) (QuestState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return QuestState{}, ErrQuestNotFound
	}
	if r.state != QuestActive && r.state != QuestMigrated {
		return QuestState{}, ErrProgressLocked
	}
	if !containsStep(r.steps, stepID) {
		return QuestState{}, ErrInvalidStep
	}
	if r.completed == nil {
		r.completed = make(map[string]bool)
	}
	r.completed[stepID] = true
	return stateOf(r), nil
}

// BeginSubmission moves one quest into its submission flow.
func (m *QuestBranchMigrator) BeginSubmission(questID string) (QuestState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return QuestState{}, ErrQuestNotFound
	}
	if r.state != QuestActive {
		return QuestState{}, ErrQuestState
	}
	r.state = QuestSubmitting
	return stateOf(r), nil
}

// EndSubmission leaves the submission flow of one quest.
func (m *QuestBranchMigrator) EndSubmission(questID string) (QuestState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return QuestState{}, ErrQuestNotFound
	}
	if r.state != QuestSubmitting {
		return QuestState{}, ErrQuestState
	}
	r.state = QuestActive
	return stateOf(r), nil
}

// PlanMigration builds the mapping plan of one pending quest.
func (m *QuestBranchMigrator) PlanMigration(questID string) (MigrationPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return MigrationPlan{}, ErrQuestNotFound
	}
	if err := ensureMigrationState(r); err != nil {
		return MigrationPlan{}, err
	}
	r.planned = true
	plan := r.buildPlan()
	refreshMigrationState(r, plan)
	return plan, nil
}

// MapStep maps one old completed step onto a step of the new definition.
func (m *QuestBranchMigrator) MapStep(questID, oldStepID, newStepID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return ErrQuestNotFound
	}
	if err := ensureMigrationState(r); err != nil {
		return err
	}
	if !r.oldCompleted[oldStepID] || !containsStep(r.oldSteps, oldStepID) {
		return ErrInvalidStep
	}
	if !containsStep(r.newSteps, newStepID) {
		return ErrInvalidStep
	}
	if containsStep(r.newSteps, oldStepID) {
		return ErrNotRemappable
	}

	r.mappings[oldStepID] = newStepID
	delete(r.archivedSteps, oldStepID)
	delete(r.resolutions, oldStepID)
	refreshMigrationState(r, r.buildPlan())
	return nil
}

// ArchiveStep archives one old completed step without a counterpart.
func (m *QuestBranchMigrator) ArchiveStep(questID, stepID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return ErrQuestNotFound
	}
	if err := ensureMigrationState(r); err != nil {
		return err
	}
	if !r.oldCompleted[stepID] || !containsStep(r.oldSteps, stepID) {
		return ErrInvalidStep
	}
	if _, mapped := r.mappingTarget(stepID); mapped {
		return ErrNotArchivable
	}
	if r.archivedSteps[stepID] {
		return nil
	}
	r.archivedSteps[stepID] = true
	refreshMigrationState(r, r.buildPlan())
	return nil
}

// ResolveConflict decides which side keeps the completion of one conflict.
func (m *QuestBranchMigrator) ResolveConflict(questID, oldStepID string, keepProgress bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return ErrQuestNotFound
	}
	if err := ensureMigrationState(r); err != nil {
		return err
	}
	plan := r.buildPlan()
	target := ""
	found := false
	for _, conflict := range plan.Conflicts {
		if conflict.OldStepID == oldStepID {
			target = conflict.NewStepID
			found = true
			break
		}
	}
	if previous, resolved := r.resolutions[oldStepID]; resolved {
		if previous != keepProgress {
			return ErrConflictResolved
		}
		if !found {
			return nil
		}
	} else if !found {
		return ErrNoConflict
	}

	group := make([]string, 0)
	for oldID := range r.oldCompleted {
		if mappedTarget, mapped := r.mappingTarget(oldID); mapped && mappedTarget == target {
			group = append(group, oldID)
		}
	}
	sort.Slice(group, func(i, j int) bool {
		oi, _ := stepOrder(r.oldSteps, group[i])
		oj, _ := stepOrder(r.oldSteps, group[j])
		if oi != oj {
			return oi < oj
		}
		return group[i] < group[j]
	})

	archiveStep := func(id string) {
		delete(r.mappings, id)
		r.archivedSteps[id] = true
		r.resolutions[id] = false
	}
	keepStep := func(id string) {
		delete(r.archivedSteps, id)
		r.resolutions[id] = true
	}

	if keepProgress {
		keepStep(oldStepID)
		for _, id := range group {
			if id != oldStepID {
				archiveStep(id)
			}
		}
	} else {
		archiveStep(oldStepID)
		winner := ""
		for _, id := range group {
			if id == oldStepID {
				continue
			}
			if winner == "" {
				winner = id
			} else {
				archiveStep(id)
			}
		}
		if winner != "" {
			keepStep(winner)
		}
	}

	refreshMigrationState(r, r.buildPlan())
	return nil
}

// CommitMigration applies the plan of one quest in a single step.
func (m *QuestBranchMigrator) CommitMigration(questID string) (MigrationRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return MigrationRecord{}, ErrQuestNotFound
	}
	if r.state == QuestSubmitting {
		return MigrationRecord{}, ErrSubmissionLocked
	}
	if r.state == QuestMigrated {
		if r.latestRecord >= 0 && r.latestRecord < len(m.records) {
			return m.records[r.latestRecord], nil
		}
		return MigrationRecord{}, ErrNoPlan
	}
	if r.state != QuestPendingMigration && r.state != QuestBlocked {
		return MigrationRecord{}, ErrNoPlan
	}
	if !r.planned {
		return MigrationRecord{}, ErrNoPlan
	}

	plan := r.buildPlan()
	if len(plan.Conflicts) != 0 {
		r.state = QuestBlocked
		return MigrationRecord{}, ErrMigrationBlocked
	}

	nextCompleted := make(map[string]bool, len(plan.Mapped))
	for _, mapping := range plan.Mapped {
		nextCompleted[mapping.NewStepID] = true
	}
	archived := pruneArchived(r.archived, r.newSteps)
	archived = mergeArchived(archived, plan.Archived)

	record := MigrationRecord{
		QuestID:       r.id,
		FromVersion:   r.version,
		ToVersion:     r.newVersion,
		MappedCount:   len(plan.Mapped),
		ArchivedCount: len(plan.Archived),
		Sequence:      m.nextSequence,
	}
	m.nextSequence++
	m.records = append(m.records, record)

	r.version = r.newVersion
	r.steps = copySteps(r.newSteps)
	r.completed = nextCompleted
	r.archived = archived
	r.state = QuestMigrated
	r.latestRecord = len(m.records) - 1
	clearPending(r)
	return record, nil
}

// ProgressView returns the completion view of one quest.
func (m *QuestBranchMigrator) ProgressView(questID string) (Progress, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok {
		return Progress{}, false
	}
	completed := make([]string, 0, len(r.completed))
	for _, step := range r.steps {
		if r.completed[step.ID] {
			completed = append(completed, step.ID)
		}
	}
	pending := make([]string, 0, len(r.steps)-len(completed))
	archivedSet := make(map[string]bool, len(r.archived))
	for _, id := range r.archived {
		archivedSet[id] = true
	}
	for _, step := range r.steps {
		if !r.completed[step.ID] && !archivedSet[step.ID] {
			pending = append(pending, step.ID)
		}
	}
	return Progress{
		QuestID:   r.id,
		Version:   r.version,
		Completed: completed,
		Archived:  append([]string(nil), r.archived...),
		Pending:   pending,
	}, true
}

// ConflictList lists the unresolved mapping conflicts of one quest.
func (m *QuestBranchMigrator) ConflictList(questID string) []Conflict {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.quests[questID]
	if !ok || r.state != QuestPendingMigration && r.state != QuestBlocked {
		return nil
	}
	conflicts := r.buildPlan().Conflicts
	if len(conflicts) == 0 {
		return nil
	}
	return conflicts
}

func stateOf(r *questRecord) QuestState {
	return QuestState{
		ID:             r.id,
		Version:        r.version,
		State:          r.state,
		StepCount:      len(r.steps),
		CompletedCount: len(r.completed),
	}
}

func ensureMigrationState(r *questRecord) error {
	switch r.state {
	case QuestPendingMigration, QuestBlocked:
		return nil
	case QuestSubmitting:
		return ErrSubmissionLocked
	default:
		return ErrNotMigratable
	}
}

func refreshMigrationState(r *questRecord, plan MigrationPlan) {
	if r.state != QuestPendingMigration && r.state != QuestBlocked {
		return
	}
	if len(plan.Conflicts) != 0 {
		r.state = QuestBlocked
	} else {
		r.state = QuestPendingMigration
	}
}

func (r *questRecord) mappingTarget(oldStepID string) (string, bool) {
	if r.archivedSteps[oldStepID] {
		return "", false
	}
	if target, ok := r.mappings[oldStepID]; ok {
		return target, true
	}
	if containsStep(r.newSteps, oldStepID) {
		return oldStepID, true
	}
	return "", false
}

func (r *questRecord) buildPlan() MigrationPlan {
	plan := MigrationPlan{
		QuestID:     r.id,
		FromVersion: r.version,
		ToVersion:   r.newVersion,
	}
	if !r.pending {
		return plan
	}

	oldIDs := make([]string, 0, len(r.oldCompleted))
	for id := range r.oldCompleted {
		oldIDs = append(oldIDs, id)
	}
	sort.Slice(oldIDs, func(i, j int) bool {
		oi, _ := stepOrder(r.oldSteps, oldIDs[i])
		oj, _ := stepOrder(r.oldSteps, oldIDs[j])
		if oi != oj {
			return oi < oj
		}
		return oldIDs[i] < oldIDs[j]
	})

	type mappedStep struct {
		oldID string
		newID string
		order int
	}
	mapped := make([]mappedStep, 0, len(oldIDs))
	targetCounts := make(map[string]int)
	for _, oldID := range oldIDs {
		target, ok := r.mappingTarget(oldID)
		if !ok {
			plan.Archived = append(plan.Archived, oldID)
			continue
		}
		order, _ := stepOrder(r.newSteps, target)
		mapped = append(mapped, mappedStep{oldID: oldID, newID: target, order: order})
		targetCounts[target]++
	}

	sort.Slice(mapped, func(i, j int) bool {
		if mapped[i].order != mapped[j].order {
			return mapped[i].order < mapped[j].order
		}
		oi, _ := stepOrder(r.oldSteps, mapped[i].oldID)
		oj, _ := stepOrder(r.oldSteps, mapped[j].oldID)
		if oi != oj {
			return oi < oj
		}
		return mapped[i].oldID < mapped[j].oldID
	})
	for _, item := range mapped {
		plan.Mapped = append(plan.Mapped, StepMapping{
			OldStepID: item.oldID,
			NewStepID: item.newID,
			NewOrder:  item.order,
		})
		if targetCounts[item.newID] > 1 {
			plan.Conflicts = append(plan.Conflicts, Conflict{
				OldStepID: item.oldID,
				NewStepID: item.newID,
				Code:      CodeDuplicateTarget,
			})
		}
	}
	sort.Slice(plan.Conflicts, func(i, j int) bool {
		return plan.Conflicts[i].OldStepID < plan.Conflicts[j].OldStepID
	})

	inherited := make(map[string]bool, len(targetCounts))
	for target := range targetCounts {
		inherited[target] = true
	}
	for _, step := range r.newSteps {
		if !inherited[step.ID] {
			plan.Fresh = append(plan.Fresh, step.ID)
		}
	}
	return plan
}

func validateStepDefinition(steps []StepDef, maxSteps int) ([]StepDef, error) {
	if len(steps) < 1 || len(steps) > maxSteps {
		return nil, ErrInvalidStep
	}
	ids := make(map[string]bool, len(steps))
	for _, step := range steps {
		if step.ID == "" || ids[step.ID] {
			return nil, ErrInvalidStep
		}
		ids[step.ID] = true
	}
	orders := make(map[int]bool, len(steps))
	for _, step := range steps {
		if step.Order < 1 || step.Order > len(steps) || orders[step.Order] {
			return nil, ErrStepOrder
		}
		orders[step.Order] = true
	}
	return copySteps(steps), nil
}

func copySteps(steps []StepDef) []StepDef {
	out := append([]StepDef(nil), steps...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func copySet(set map[string]bool) map[string]bool {
	out := make(map[string]bool, len(set))
	for id, value := range set {
		out[id] = value
	}
	return out
}

func containsStep(steps []StepDef, id string) bool {
	_, ok := stepOrder(steps, id)
	return ok
}

func stepOrder(steps []StepDef, id string) (int, bool) {
	for _, step := range steps {
		if step.ID == id {
			return step.Order, true
		}
	}
	return 0, false
}

func clearPending(r *questRecord) {
	r.pending = false
	r.newVersion = 0
	r.newSteps = nil
	r.oldSteps = nil
	r.oldCompleted = nil
	r.mappings = nil
	r.archivedSteps = nil
	r.resolutions = nil
	r.planned = false
}

func pruneArchived(archived []string, steps []StepDef) []string {
	current := make(map[string]bool, len(steps))
	for _, step := range steps {
		current[step.ID] = true
	}
	out := make([]string, 0, len(archived))
	seen := make(map[string]bool, len(archived))
	for _, id := range archived {
		if !current[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func mergeArchived(existing, added []string) []string {
	out := make([]string, 0, len(existing)+len(added))
	seen := make(map[string]bool, len(existing)+len(added))
	for _, id := range existing {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range added {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

const snapshotFormat = "quest_branch_migrator.v1"

type snapshotMapping struct {
	OldStepID string `json:"old_step_id"`
	NewStepID string `json:"new_step_id"`
}

type snapshotResolution struct {
	OldStepID    string `json:"old_step_id"`
	KeepProgress bool   `json:"keep_progress"`
}

type snapshotQuest struct {
	ID             string               `json:"id"`
	Version        int                  `json:"version"`
	State          string               `json:"state"`
	Steps          []StepDef            `json:"steps"`
	Completed      []string             `json:"completed"`
	Archived       []string             `json:"archived"`
	LatestRecord   int                  `json:"latest_record"`
	Pending        bool                 `json:"pending"`
	NewVersion     int                  `json:"new_version"`
	NewSteps       []StepDef            `json:"new_steps"`
	OldSteps       []StepDef            `json:"old_steps"`
	OldCompleted   []string             `json:"old_completed"`
	Mappings       []snapshotMapping    `json:"mappings"`
	ArchivedSteps  []string             `json:"archived_steps"`
	Resolutions    []snapshotResolution `json:"resolutions"`
	PlanWasCreated bool                 `json:"plan_was_created"`
}

type snapshotData struct {
	Format       string            `json:"format"`
	Config       MigratorConfig    `json:"config"`
	Quests       []snapshotQuest   `json:"quests"`
	Records      []MigrationRecord `json:"records"`
	NextSequence int64             `json:"next_sequence"`
}

// Snapshot exports quests, definitions, progress and migration records.
func (m *QuestBranchMigrator) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := make([]string, 0, len(m.quests))
	for id := range m.quests {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	data := snapshotData{
		Format:       snapshotFormat,
		Config:       m.cfg,
		Records:      append([]MigrationRecord(nil), m.records...),
		NextSequence: m.nextSequence,
	}
	for _, id := range ids {
		r := m.quests[id]
		q := snapshotQuest{
			ID:             r.id,
			Version:        r.version,
			State:          r.state,
			Steps:          copySteps(r.steps),
			Completed:      setIDsInOrder(r.completed, r.steps),
			Archived:       append([]string(nil), r.archived...),
			LatestRecord:   r.latestRecord,
			Pending:        r.pending,
			NewVersion:     r.newVersion,
			NewSteps:       copySteps(r.newSteps),
			OldSteps:       copySteps(r.oldSteps),
			OldCompleted:   setIDsInOrder(r.oldCompleted, r.oldSteps),
			PlanWasCreated: r.planned,
		}
		for oldID, newID := range r.mappings {
			q.Mappings = append(q.Mappings, snapshotMapping{OldStepID: oldID, NewStepID: newID})
		}
		sort.Slice(q.Mappings, func(i, j int) bool {
			return q.Mappings[i].OldStepID < q.Mappings[j].OldStepID
		})
		for oldID := range r.archivedSteps {
			q.ArchivedSteps = append(q.ArchivedSteps, oldID)
		}
		sort.Strings(q.ArchivedSteps)
		for oldID, keep := range r.resolutions {
			q.Resolutions = append(q.Resolutions, snapshotResolution{OldStepID: oldID, KeepProgress: keep})
		}
		sort.Slice(q.Resolutions, func(i, j int) bool {
			return q.Resolutions[i].OldStepID < q.Resolutions[j].OldStepID
		})
		data.Quests = append(data.Quests, q)
	}
	return json.Marshal(data)
}

// Restore loads a snapshot atomically.
func (m *QuestBranchMigrator) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	state, err := restoreState(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = state.cfg
	m.quests = state.quests
	m.records = state.records
	m.nextSequence = state.nextSequence
	return nil
}

func restoreState(snapshot snapshotData) (*QuestBranchMigrator, error) {
	if snapshot.Format != snapshotFormat || snapshot.NextSequence < 1 {
		return nil, ErrBadSnapshot
	}
	if snapshot.Config.MaxQuests < 0 || snapshot.Config.MaxSteps < 0 {
		return nil, ErrBadSnapshot
	}
	if len(snapshot.Quests) > snapshot.Config.MaxQuests {
		return nil, ErrBadSnapshot
	}

	records := append([]MigrationRecord(nil), snapshot.Records...)
	sequences := make(map[int64]bool, len(records))
	for _, record := range records {
		if record.QuestID == "" || record.FromVersion < 1 || record.ToVersion <= record.FromVersion ||
			record.MappedCount < 0 || record.ArchivedCount < 0 ||
			record.Sequence < 1 || record.Sequence >= snapshot.NextSequence || sequences[record.Sequence] {
			return nil, ErrBadSnapshot
		}
		sequences[record.Sequence] = true
	}

	quests := make(map[string]*questRecord, len(snapshot.Quests))
	for _, q := range snapshot.Quests {
		if q.ID == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := quests[q.ID]; exists {
			return nil, ErrBadSnapshot
		}
		if !validState(q.State) || q.Version < 1 {
			return nil, ErrBadSnapshot
		}
		steps, err := validateStepDefinition(q.Steps, snapshot.Config.MaxSteps)
		if err != nil {
			return nil, ErrBadSnapshot
		}
		completed, err := restoreSet(q.Completed, steps, false)
		if err != nil {
			return nil, ErrBadSnapshot
		}
		archived, err := restoreArchived(q.Archived)
		if err != nil {
			return nil, ErrBadSnapshot
		}
		if q.LatestRecord < -1 || q.LatestRecord >= len(records) {
			return nil, ErrBadSnapshot
		}
		if q.LatestRecord >= 0 && records[q.LatestRecord].QuestID != q.ID {
			return nil, ErrBadSnapshot
		}

		pendingState := q.State == QuestPendingMigration || q.State == QuestBlocked
		if q.Pending != pendingState {
			return nil, ErrBadSnapshot
		}
		r := &questRecord{
			id:           q.ID,
			version:      q.Version,
			state:        q.State,
			steps:        steps,
			completed:    completed,
			archived:     archived,
			latestRecord: q.LatestRecord,
			pending:      q.Pending,
		}
		if q.State == QuestMigrated {
			if q.LatestRecord < 0 || records[q.LatestRecord].ToVersion != q.Version {
				return nil, ErrBadSnapshot
			}
		}

		if q.Pending {
			if q.NewVersion <= q.Version || len(completed) == 0 {
				return nil, ErrBadSnapshot
			}
			newSteps, err := validateStepDefinition(q.NewSteps, snapshot.Config.MaxSteps)
			if err != nil {
				return nil, ErrBadSnapshot
			}
			oldSteps, err := validateStepDefinition(q.OldSteps, snapshot.Config.MaxSteps)
			if err != nil || !sameSteps(oldSteps, steps) {
				return nil, ErrBadSnapshot
			}
			oldCompleted, err := restoreSet(q.OldCompleted, oldSteps, false)
			if err != nil || !sameSet(oldCompleted, completed) {
				return nil, ErrBadSnapshot
			}
			mappings := make(map[string]string, len(q.Mappings))
			for _, mapping := range q.Mappings {
				if !oldCompleted[mapping.OldStepID] || !containsStep(newSteps, mapping.NewStepID) || containsStep(newSteps, mapping.OldStepID) {
					return nil, ErrBadSnapshot
				}
				if _, exists := mappings[mapping.OldStepID]; exists {
					return nil, ErrBadSnapshot
				}
				mappings[mapping.OldStepID] = mapping.NewStepID
			}
			archivedSteps, err := restoreSet(q.ArchivedSteps, oldSteps, true)
			if err != nil {
				return nil, ErrBadSnapshot
			}
			for oldID := range archivedSteps {
				if !oldCompleted[oldID] {
					return nil, ErrBadSnapshot
				}
				if _, mapped := mappings[oldID]; mapped {
					return nil, ErrBadSnapshot
				}
			}
			resolutions := make(map[string]bool, len(q.Resolutions))
			for _, resolution := range q.Resolutions {
				if !oldCompleted[resolution.OldStepID] {
					return nil, ErrBadSnapshot
				}
				if _, exists := resolutions[resolution.OldStepID]; exists {
					return nil, ErrBadSnapshot
				}
				resolutions[resolution.OldStepID] = resolution.KeepProgress
			}
			r.newVersion = q.NewVersion
			r.newSteps = newSteps
			r.oldSteps = oldSteps
			r.oldCompleted = oldCompleted
			r.mappings = mappings
			r.archivedSteps = archivedSteps
			r.resolutions = resolutions
			r.planned = q.PlanWasCreated
			plan := r.buildPlan()
			if len(plan.Conflicts) != 0 {
				if r.state != QuestBlocked {
					return nil, ErrBadSnapshot
				}
			} else if r.state != QuestPendingMigration {
				return nil, ErrBadSnapshot
			}
		} else {
			if q.NewVersion != 0 || len(q.NewSteps) != 0 || len(q.OldSteps) != 0 ||
				len(q.OldCompleted) != 0 || len(q.Mappings) != 0 || len(q.ArchivedSteps) != 0 ||
				len(q.Resolutions) != 0 || q.PlanWasCreated {
				return nil, ErrBadSnapshot
			}
		}
		quests[q.ID] = r
	}

	return &QuestBranchMigrator{
		cfg:          snapshot.Config,
		quests:       quests,
		records:      records,
		nextSequence: snapshot.NextSequence,
	}, nil
}

func validState(state string) bool {
	switch state {
	case QuestActive, QuestSubmitting, QuestPendingMigration, QuestMigrated, QuestBlocked:
		return true
	default:
		return false
	}
}

func restoreSet(ids []string, steps []StepDef, allowEmpty bool) (map[string]bool, error) {
	if !allowEmpty && len(ids) == 0 {
		return make(map[string]bool), nil
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || !containsStep(steps, id) || out[id] {
			return nil, ErrBadSnapshot
		}
		out[id] = true
	}
	return out, nil
}

func restoreArchived(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			return nil, ErrBadSnapshot
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

func sameSteps(a, b []StepDef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for id := range a {
		if !b[id] {
			return false
		}
	}
	return true
}

func setIDsInOrder(set map[string]bool, steps []StepDef) []string {
	if len(set) == 0 {
		return nil
	}
	ids := make([]string, 0, len(set))
	for _, step := range steps {
		if set[step.ID] {
			ids = append(ids, step.ID)
		}
	}
	return ids
}
