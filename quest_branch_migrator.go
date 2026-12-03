package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// QuestBranchMigrator owns quest definitions, progress and branch migrations.
type QuestBranchMigrator struct {
	cfg MigratorConfig
	mu  sync.Mutex
}

// NewQuestBranchMigrator builds an empty migrator with the given limits.
func NewQuestBranchMigrator(cfg MigratorConfig) *QuestBranchMigrator {
	return &QuestBranchMigrator{cfg: cfg}
}

// Config returns the limits the migrator was built with.
func (m *QuestBranchMigrator) Config() MigratorConfig {
	return m.cfg
}

// RegisterQuest adds one quest with its first step definition.
func (m *QuestBranchMigrator) RegisterQuest(questID string, version int, steps []StepDef) (QuestState, error) {
	return QuestState{}, errNotImplemented
}

// QuestStateOf returns one quest record.
func (m *QuestBranchMigrator) QuestStateOf(questID string) (QuestState, bool) {
	return QuestState{}, false
}

// ReplaceDefinition records a new step definition for one quest.
func (m *QuestBranchMigrator) ReplaceDefinition(questID string, version int, steps []StepDef) (QuestState, error) {
	return QuestState{}, errNotImplemented
}

// CompleteStep marks one step as completed.
func (m *QuestBranchMigrator) CompleteStep(questID, stepID string) (QuestState, error) {
	return QuestState{}, errNotImplemented
}

// BeginSubmission moves one quest into its submission flow.
func (m *QuestBranchMigrator) BeginSubmission(questID string) (QuestState, error) {
	return QuestState{}, errNotImplemented
}

// EndSubmission leaves the submission flow of one quest.
func (m *QuestBranchMigrator) EndSubmission(questID string) (QuestState, error) {
	return QuestState{}, errNotImplemented
}

// PlanMigration builds the mapping plan of one pending quest.
func (m *QuestBranchMigrator) PlanMigration(questID string) (MigrationPlan, error) {
	return MigrationPlan{}, errNotImplemented
}

// MapStep maps one old completed step onto a step of the new definition.
func (m *QuestBranchMigrator) MapStep(questID, oldStepID, newStepID string) error {
	return errNotImplemented
}

// ArchiveStep archives one old completed step without a counterpart.
func (m *QuestBranchMigrator) ArchiveStep(questID, stepID string) error {
	return errNotImplemented
}

// ResolveConflict decides which side keeps the completion of one conflict.
func (m *QuestBranchMigrator) ResolveConflict(questID, oldStepID string, keepProgress bool) error {
	return errNotImplemented
}

// CommitMigration applies the plan of one quest in a single step.
func (m *QuestBranchMigrator) CommitMigration(questID string) (MigrationRecord, error) {
	return MigrationRecord{}, errNotImplemented
}

// ProgressView returns the completion view of one quest.
func (m *QuestBranchMigrator) ProgressView(questID string) (Progress, bool) {
	return Progress{}, false
}

// ConflictList lists the unresolved mapping conflicts of one quest.
func (m *QuestBranchMigrator) ConflictList(questID string) []Conflict {
	return nil
}

// Snapshot exports quests, definitions, progress and migration records.
func (m *QuestBranchMigrator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (m *QuestBranchMigrator) Restore(data []byte) error {
	return errNotImplemented
}
