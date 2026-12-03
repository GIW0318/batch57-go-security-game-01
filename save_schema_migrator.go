package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

// RegisterStep adds one step that moves FromVersion to FromVersion+1.
func (m *SaveSchemaMigrator) RegisterStep(step MigrationStep) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if step.FromVersion < 1 || step.FromVersion >= m.cfg.TargetVersion {
		return ErrInvalidStep
	}
	if _, ok := m.steps[step.FromVersion]; ok {
		return ErrStepExists
	}
	for _, field := range step.RequiredFields {
		if strings.TrimSpace(field) == "" {
			return ErrInvalidStep
		}
	}
	if m.cfg.MaxSteps > 0 && len(m.steps) >= m.cfg.MaxSteps {
		return ErrStepLimit
	}

	cloned := cloneStep(step)
	m.steps[step.FromVersion] = &cloned
	return nil
}

// Steps lists the registered steps ordered by source version.
func (m *SaveSchemaMigrator) Steps() []MigrationStep {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.stepsLocked()
}

// stepsLocked returns a sorted, independent copy of the registered steps.
// The caller must hold at least a read lock.
func (m *SaveSchemaMigrator) stepsLocked() []MigrationStep {
	versions := make([]int, 0, len(m.steps))
	for version := range m.steps {
		versions = append(versions, version)
	}
	sort.Ints(versions)

	steps := make([]MigrationStep, 0, len(versions))
	for _, version := range versions {
		steps = append(steps, cloneStep(*m.steps[version]))
	}
	return steps
}

// Load decodes a save record, computes its checksum and marks newer versions read-only.
func (m *SaveSchemaMigrator) Load(data []byte) (SaveRecord, error) {
	var payload struct {
		Version *int              `json:"version"`
		Fields  map[string]string `json:"fields"`
		Unknown json.RawMessage   `json:"unknown"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return SaveRecord{}, ErrBadSave
	}
	if payload.Version == nil {
		return SaveRecord{}, ErrBadSave
	}
	if *payload.Version < 1 {
		return SaveRecord{}, ErrInvalidVersion
	}

	fields := payload.Fields
	if fields == nil {
		fields = make(map[string]string)
	}
	checksum, err := checksumFor(*payload.Version, fields, payload.Unknown)
	if err != nil {
		return SaveRecord{}, ErrBadSave
	}

	m.mu.RLock()
	target := m.cfg.TargetVersion
	m.mu.RUnlock()

	return SaveRecord{
		Version:  *payload.Version,
		Fields:   fields,
		Unknown:  cloneRawMessage(payload.Unknown),
		Checksum: checksum,
		ReadOnly: *payload.Version > target,
	}, nil
}

// Validate verifies the version and checksum integrity of one record.
func (m *SaveSchemaMigrator) Validate(record SaveRecord) error {
	if record.Version < 1 {
		return ErrInvalidVersion
	}
	checksum, err := checksumFor(record.Version, record.Fields, record.Unknown)
	if err != nil {
		return ErrChecksumMismatch
	}
	if record.Checksum == "" || record.Checksum != checksum {
		return ErrChecksumMismatch
	}
	return nil
}

// Migrate walks the chain step by step and returns the original record on any failure.
func (m *SaveSchemaMigrator) Migrate(record SaveRecord) (SaveRecord, error) {
	original := cloneRecord(record)

	m.mu.RLock()
	target := m.cfg.TargetVersion
	m.mu.RUnlock()

	if record.Version > target {
		return original, ErrVersionTooNew
	}
	if record.Version < 1 {
		return original, ErrInvalidVersion
	}
	if record.Version == target {
		return original, nil
	}

	working := cloneRecord(record)
	if working.Fields == nil {
		working.Fields = make(map[string]string)
	}

	for working.Version < target {
		m.mu.RLock()
		registered, ok := m.steps[working.Version]
		if !ok {
			m.mu.RUnlock()
			return original, ErrNoStep
		}
		step := cloneStep(*registered)
		m.mu.RUnlock()

		for _, field := range step.RequiredFields {
			value, present := working.Fields[field]
			if !present || strings.TrimSpace(value) == "" {
				return original, ErrMissingField
			}
		}

		for key, value := range step.AddedFields {
			working.Fields[key] = value
		}
		working.Version++

		checksum, err := checksumFor(working.Version, working.Fields, working.Unknown)
		if err != nil {
			return original, ErrChecksumMismatch
		}
		working.Checksum = checksum
	}

	working.ReadOnly = false
	return working, nil
}

// Save serialises one fully migrated record.
func (m *SaveSchemaMigrator) Save(record SaveRecord) ([]byte, error) {
	m.mu.RLock()
	target := m.cfg.TargetVersion
	m.mu.RUnlock()

	if record.Version > target {
		return nil, ErrVersionTooNew
	}
	if record.Version != target {
		return nil, ErrNotMigrated
	}
	if err := m.Validate(record); err != nil {
		return nil, err
	}

	fields := record.Fields
	if fields == nil {
		fields = make(map[string]string)
	}
	payload := struct {
		Version  int               `json:"version"`
		Fields   map[string]string `json:"fields"`
		Unknown  json.RawMessage   `json:"unknown,omitempty"`
		Checksum string            `json:"checksum"`
	}{
		Version:  record.Version,
		Fields:   fields,
		Unknown:  cloneRawMessage(record.Unknown),
		Checksum: record.Checksum,
	}
	return json.Marshal(payload)
}

// Version returns the version of one record.
func (m *SaveSchemaMigrator) Version(record SaveRecord) int {
	return record.Version
}

// Explain returns the ordered step chain between two versions.
func (m *SaveSchemaMigrator) Explain(fromVersion, toVersion int) (MigrationPlan, error) {
	if fromVersion < 1 || toVersion < fromVersion {
		return MigrationPlan{}, ErrInvalidVersion
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if toVersion > m.cfg.TargetVersion {
		return MigrationPlan{}, ErrVersionTooNew
	}

	plan := MigrationPlan{FromVersion: fromVersion, ToVersion: toVersion}
	plan.Steps = make([]MigrationStep, 0, toVersion-fromVersion)
	for version := fromVersion; version < toVersion; version++ {
		step, ok := m.steps[version]
		if !ok {
			return MigrationPlan{}, ErrNoStep
		}
		plan.Steps = append(plan.Steps, cloneStep(*step))
	}
	return plan, nil
}

// Status summarises one record against the configured target.
func (m *SaveSchemaMigrator) Status(record SaveRecord) MigrationStatus {
	m.mu.RLock()
	target := m.cfg.TargetVersion
	status := MigrationStatus{
		Version:       record.Version,
		TargetVersion: target,
		ReadOnly:      record.ReadOnly || record.Version > target,
		ChecksumValid: m.Validate(record) == nil,
	}
	if record.Version == target {
		status.PendingSteps = 0
	} else if record.Version > target {
		status.PendingSteps = 0
	} else if record.Version < 1 {
		status.PendingSteps = -1
	} else {
		status.PendingSteps = target - record.Version
		for version := record.Version; version < target; version++ {
			if _, ok := m.steps[version]; !ok {
				status.PendingSteps = -1
				break
			}
		}
	}
	m.mu.RUnlock()
	return status
}

type snapshotPayload struct {
	TargetVersion int             `json:"target_version"`
	MaxSteps      int             `json:"max_steps"`
	Steps         []MigrationStep `json:"steps"`
}

type snapshotEnvelope struct {
	TargetVersion int             `json:"target_version"`
	MaxSteps      int             `json:"max_steps"`
	Steps         []MigrationStep `json:"steps"`
	Checksum      string          `json:"checksum,omitempty"`
}

// Snapshot exports the configured target and the registered steps.
func (m *SaveSchemaMigrator) Snapshot() ([]byte, error) {
	m.mu.RLock()
	payload := snapshotPayload{
		TargetVersion: m.cfg.TargetVersion,
		MaxSteps:      m.cfg.MaxSteps,
		Steps:         m.stepsLocked(),
	}
	m.mu.RUnlock()

	checksum, err := checksumForSnapshot(payload)
	if err != nil {
		return nil, err
	}
	envelope := snapshotEnvelope{
		TargetVersion: payload.TargetVersion,
		MaxSteps:      payload.MaxSteps,
		Steps:         payload.Steps,
		Checksum:      checksum,
	}
	return json.Marshal(envelope)
}

// Restore replaces the configuration and step table from a snapshot atomically.
func (m *SaveSchemaMigrator) Restore(data []byte) error {
	var envelope struct {
		TargetVersion *int            `json:"target_version"`
		MaxSteps      *int            `json:"max_steps"`
		Steps         []MigrationStep `json:"steps"`
		Checksum      *string         `json:"checksum"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.TargetVersion == nil {
		return ErrBadSnapshot
	}

	target := *envelope.TargetVersion
	limit := 0
	if envelope.MaxSteps != nil {
		limit = *envelope.MaxSteps
	}
	if target < 0 || limit < 0 {
		return ErrBadSnapshot
	}

	steps := envelope.Steps
	if steps == nil {
		steps = make([]MigrationStep, 0)
	}
	if limit > 0 && len(steps) > limit {
		return ErrBadSnapshot
	}

	candidate := make(map[int]*MigrationStep, len(steps))
	for _, step := range steps {
		if step.FromVersion < 1 || step.FromVersion >= target {
			return ErrBadSnapshot
		}
		if _, ok := candidate[step.FromVersion]; ok {
			return ErrBadSnapshot
		}
		for _, field := range step.RequiredFields {
			if strings.TrimSpace(field) == "" {
				return ErrBadSnapshot
			}
		}
		cloned := cloneStep(step)
		candidate[step.FromVersion] = &cloned
	}

	if envelope.Checksum != nil {
		payload := snapshotPayload{TargetVersion: target, MaxSteps: limit, Steps: steps}
		checksum, err := checksumForSnapshot(payload)
		if err != nil || checksum != *envelope.Checksum {
			return ErrBadSnapshot
		}
	}

	m.mu.Lock()
	m.cfg = MigratorConfig{TargetVersion: target, MaxSteps: limit}
	m.steps = candidate
	m.mu.Unlock()
	return nil
}

func checksumFor(version int, fields map[string]string, unknown json.RawMessage) (string, error) {
	if fields == nil {
		fields = make(map[string]string)
	}
	payload := struct {
		Version int               `json:"version"`
		Fields  map[string]string `json:"fields"`
		Unknown json.RawMessage   `json:"unknown"`
	}{
		Version: version,
		Fields:  fields,
		Unknown: unknown,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return hashBytes(data), nil
}

func checksumForSnapshot(payload snapshotPayload) (string, error) {
	if payload.Steps == nil {
		payload.Steps = make([]MigrationStep, 0)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return hashBytes(data), nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func cloneStep(step MigrationStep) MigrationStep {
	cloned := MigrationStep{FromVersion: step.FromVersion}
	if step.RequiredFields != nil {
		cloned.RequiredFields = append([]string(nil), step.RequiredFields...)
	}
	if step.AddedFields != nil {
		cloned.AddedFields = make(map[string]string, len(step.AddedFields))
		for key, value := range step.AddedFields {
			cloned.AddedFields[key] = value
		}
	}
	return cloned
}

func cloneRecord(record SaveRecord) SaveRecord {
	var fields map[string]string
	if record.Fields != nil {
		fields = make(map[string]string, len(record.Fields))
		for key, value := range record.Fields {
			fields[key] = value
		}
	}
	return SaveRecord{
		Version:  record.Version,
		Fields:   fields,
		Unknown:  cloneRawMessage(record.Unknown),
		Checksum: record.Checksum,
		ReadOnly: record.ReadOnly,
	}
}

func cloneRawMessage(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	cloned := make(json.RawMessage, len(raw))
	copy(cloned, raw)
	return cloned
}
