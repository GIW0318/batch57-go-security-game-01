package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks behaviour that the package does not provide yet.
var errNotImplemented = errors.New("not implemented")

// Migrator error codes.
var (
	ErrInvalidStep      = errors.New("invalid migration step")
	ErrStepExists       = errors.New("migration step already registered")
	ErrStepLimit        = errors.New("migration step limit reached")
	ErrNoStep           = errors.New("migration step missing")
	ErrInvalidVersion   = errors.New("invalid save version")
	ErrVersionTooNew    = errors.New("save version is newer than supported")
	ErrMissingField     = errors.New("required field missing")
	ErrBadSave          = errors.New("malformed save record")
	ErrNotMigrated      = errors.New("save record is not at the target version")
	ErrChecksumMismatch = errors.New("save checksum mismatch")
	ErrBadSnapshot      = errors.New("malformed migration snapshot")
)

// MigratorConfig carries the target version and the step budget.
type MigratorConfig struct {
	TargetVersion int `json:"target_version"`
	MaxSteps      int `json:"max_steps"`
}

// SaveRecord is one decoded save with its version, known fields and unknown fields.
type SaveRecord struct {
	Version  int
	Fields   map[string]string
	Unknown  json.RawMessage
	Checksum string
	ReadOnly bool
}

// MigrationStep moves one source version to the next version.
type MigrationStep struct {
	FromVersion    int               `json:"from_version"`
	RequiredFields []string          `json:"required_fields"`
	AddedFields    map[string]string `json:"added_fields"`
}

// MigrationPlan is the ordered step chain between two versions.
type MigrationPlan struct {
	FromVersion int             `json:"from_version"`
	ToVersion   int             `json:"to_version"`
	Steps       []MigrationStep `json:"steps"`
}

// MigrationStatus summarises one save record against the configured target.
type MigrationStatus struct {
	Version       int  `json:"version"`
	TargetVersion int  `json:"target_version"`
	ReadOnly      bool `json:"read_only"`
	PendingSteps  int  `json:"pending_steps"`
	ChecksumValid bool `json:"checksum_valid"`
}

// SaveSchemaMigrator owns the migration step table.
type SaveSchemaMigrator struct {
	cfg   MigratorConfig
	mu    sync.RWMutex
	steps map[int]*MigrationStep
}

// NewSaveSchemaMigrator builds an empty migrator with the given limits.
func NewSaveSchemaMigrator(cfg MigratorConfig) *SaveSchemaMigrator {
	return &SaveSchemaMigrator{cfg: cfg, steps: make(map[int]*MigrationStep)}
}

// Config returns the limits the migrator was built with.
func (m *SaveSchemaMigrator) Config() MigratorConfig {
	return m.cfg
}

// RegisterStep adds one step that moves FromVersion to FromVersion+1.
func (m *SaveSchemaMigrator) RegisterStep(step MigrationStep) error {
	return errNotImplemented
}

// Steps lists the registered steps ordered by source version.
func (m *SaveSchemaMigrator) Steps() []MigrationStep {
	return nil
}

// Load decodes a save record, computes its checksum and marks newer versions read-only.
func (m *SaveSchemaMigrator) Load(data []byte) (SaveRecord, error) {
	return SaveRecord{}, errNotImplemented
}

// Validate verifies the version and checksum integrity of one record.
func (m *SaveSchemaMigrator) Validate(record SaveRecord) error {
	return errNotImplemented
}

// Migrate walks the chain step by step and returns the original record on any failure.
func (m *SaveSchemaMigrator) Migrate(record SaveRecord) (SaveRecord, error) {
	return SaveRecord{}, errNotImplemented
}

// Save serialises one fully migrated record.
func (m *SaveSchemaMigrator) Save(record SaveRecord) ([]byte, error) {
	return nil, errNotImplemented
}

// Version returns the version of one record.
func (m *SaveSchemaMigrator) Version(record SaveRecord) int {
	return 0
}

// Explain returns the ordered step chain between two versions.
func (m *SaveSchemaMigrator) Explain(fromVersion, toVersion int) (MigrationPlan, error) {
	return MigrationPlan{}, errNotImplemented
}

// Status summarises one record against the configured target.
func (m *SaveSchemaMigrator) Status(record SaveRecord) MigrationStatus {
	return MigrationStatus{}
}

// Snapshot exports the configured target and the registered steps.
func (m *SaveSchemaMigrator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the configuration and step table from a snapshot atomically.
func (m *SaveSchemaMigrator) Restore(data []byte) error {
	return errNotImplemented
}
