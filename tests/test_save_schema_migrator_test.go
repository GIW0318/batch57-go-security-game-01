package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-other-02"
)

func newMigrator() *impl.SaveSchemaMigrator {
	return impl.NewSaveSchemaMigrator(impl.MigratorConfig{TargetVersion: 3, MaxSteps: 8})
}

func registerSteps(t *testing.T, m *impl.SaveSchemaMigrator) {
	t.Helper()
	if err := m.RegisterStep(impl.MigrationStep{
		FromVersion:    1,
		RequiredFields: []string{"name"},
		AddedFields:    map[string]string{"origin": "verdant"},
	}); err != nil {
		t.Fatalf("RegisterStep(1) failed: %v", err)
	}
	if err := m.RegisterStep(impl.MigrationStep{
		FromVersion:    2,
		RequiredFields: []string{"sigil"},
		AddedFields:    map[string]string{"rank": "bronze"},
	}); err != nil {
		t.Fatalf("RegisterStep(2) failed: %v", err)
	}
}

func loadSave(t *testing.T, m *impl.SaveSchemaMigrator, data string) impl.SaveRecord {
	t.Helper()
	record, err := m.Load([]byte(data))
	if err != nil {
		t.Fatalf("Load(%s) failed: %v", data, err)
	}
	return record
}

func TestRegisterStepValidation(t *testing.T) {
	m := newMigrator()
	if err := m.RegisterStep(impl.MigrationStep{FromVersion: 0}); !errors.Is(err, impl.ErrInvalidStep) {
		t.Fatalf("zero source step error = %v, want ErrInvalidStep", err)
	}
	if err := m.RegisterStep(impl.MigrationStep{FromVersion: 3}); !errors.Is(err, impl.ErrInvalidStep) {
		t.Fatalf("target source step error = %v, want ErrInvalidStep", err)
	}
	if err := m.RegisterStep(impl.MigrationStep{FromVersion: 1, RequiredFields: []string{" "}}); !errors.Is(err, impl.ErrInvalidStep) {
		t.Fatalf("blank required field error = %v, want ErrInvalidStep", err)
	}
	if err := m.RegisterStep(impl.MigrationStep{FromVersion: 1, RequiredFields: []string{"name"}}); err != nil {
		t.Fatalf("valid step failed: %v", err)
	}
	if err := m.RegisterStep(impl.MigrationStep{FromVersion: 1}); !errors.Is(err, impl.ErrStepExists) {
		t.Fatalf("duplicate step error = %v, want ErrStepExists", err)
	}
	limited := impl.NewSaveSchemaMigrator(impl.MigratorConfig{TargetVersion: 5, MaxSteps: 1})
	if err := limited.RegisterStep(impl.MigrationStep{FromVersion: 1}); err != nil {
		t.Fatalf("first limited step failed: %v", err)
	}
	if err := limited.RegisterStep(impl.MigrationStep{FromVersion: 2}); !errors.Is(err, impl.ErrStepLimit) {
		t.Fatalf("step over limit error = %v, want ErrStepLimit", err)
	}
	outOfOrder := newMigrator()
	if err := outOfOrder.RegisterStep(impl.MigrationStep{FromVersion: 2}); err != nil {
		t.Fatalf("step 2 failed: %v", err)
	}
	if err := outOfOrder.RegisterStep(impl.MigrationStep{FromVersion: 1}); err != nil {
		t.Fatalf("step 1 failed: %v", err)
	}
	steps := outOfOrder.Steps()
	if len(steps) != 2 || steps[0].FromVersion != 1 || steps[1].FromVersion != 2 {
		t.Fatalf("steps = %+v, want source versions 1 then 2", steps)
	}
}

func TestLoadRejectsMalformedSaves(t *testing.T) {
	m := newMigrator()
	if _, err := m.Load([]byte("nope")); !errors.Is(err, impl.ErrBadSave) {
		t.Fatalf("malformed save error = %v, want ErrBadSave", err)
	}
	if _, err := m.Load([]byte(`{"fields":{}}`)); !errors.Is(err, impl.ErrBadSave) {
		t.Fatalf("missing version error = %v, want ErrBadSave", err)
	}
	if _, err := m.Load([]byte(`{"version":0}`)); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("zero version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := m.Load([]byte(`{"version":1,"fields":{"name":5}}`)); !errors.Is(err, impl.ErrBadSave) {
		t.Fatalf("wrong field type error = %v, want ErrBadSave", err)
	}
}

func TestLoadComputesChecksum(t *testing.T) {
	m := newMigrator()
	first := loadSave(t, m, `{"version":1,"fields":{"name":"aria"}}`)
	second := loadSave(t, m, `{"version":1,"fields":{"name":"aria"}}`)
	if first.Checksum == "" {
		t.Fatal("loaded checksum is empty")
	}
	if first.Checksum != second.Checksum {
		t.Fatalf("checksums = %q and %q, want stable", first.Checksum, second.Checksum)
	}
	if m.Version(first) != 1 {
		t.Fatalf("Version = %d, want 1", m.Version(first))
	}
	other := loadSave(t, m, `{"version":1,"fields":{"name":"bran"}}`)
	if other.Checksum == first.Checksum {
		t.Fatal("different field values produced the same checksum")
	}
}

func TestLoadReadOnlyForNewerVersion(t *testing.T) {
	m := newMigrator()
	record := loadSave(t, m, `{"version":5,"fields":{"name":"aria"}}`)
	if !record.ReadOnly {
		t.Fatalf("newer save = %+v, want read-only", record)
	}
	if _, err := m.Migrate(record); !errors.Is(err, impl.ErrVersionTooNew) {
		t.Fatalf("migrate newer save error = %v, want ErrVersionTooNew", err)
	}
	if _, err := m.Save(record); !errors.Is(err, impl.ErrVersionTooNew) {
		t.Fatalf("save newer save error = %v, want ErrVersionTooNew", err)
	}
	if status := m.Status(record); !status.ReadOnly || status.Version != 5 {
		t.Fatalf("status = %+v, want read-only version 5", status)
	}
}

func TestMigrateStepByStep(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	record := loadSave(t, m, `{"version":1,"fields":{"name":"aria","sigil":"sun"}}`)
	migrated, err := m.Migrate(record)
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if migrated.Version != 3 {
		t.Fatalf("migrated version = %d, want 3", migrated.Version)
	}
	if migrated.Fields["name"] != "aria" || migrated.Fields["origin"] != "verdant" || migrated.Fields["rank"] != "bronze" {
		t.Fatalf("migrated fields = %+v, want name, origin and rank", migrated.Fields)
	}
	if migrated.Checksum == record.Checksum || migrated.Checksum == "" {
		t.Fatalf("migrated checksum = %q, want a new checksum", migrated.Checksum)
	}
	if status := m.Status(migrated); status.PendingSteps != 0 || !status.ChecksumValid {
		t.Fatalf("status = %+v, want no pending steps and a valid checksum", status)
	}
}

func TestMigrateMissingRequiredField(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	record := loadSave(t, m, `{"version":1,"fields":{"sigil":"sun"}}`)
	failed, err := m.Migrate(record)
	if !errors.Is(err, impl.ErrMissingField) {
		t.Fatalf("Migrate error = %v, want ErrMissingField", err)
	}
	if failed.Version != 1 {
		t.Fatalf("failed migration version = %d, want 1", failed.Version)
	}
	if _, ok := failed.Fields["origin"]; ok {
		t.Fatalf("failed migration fields = %+v, want no origin added", failed.Fields)
	}
}

func TestMigrateMidwayFailureReverts(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	record := loadSave(t, m, `{"version":1,"fields":{"name":"aria"}}`)
	failed, err := m.Migrate(record)
	if !errors.Is(err, impl.ErrMissingField) {
		t.Fatalf("Migrate error = %v, want ErrMissingField", err)
	}
	if failed.Version != 1 {
		t.Fatalf("reverted version = %d, want 1", failed.Version)
	}
	if _, ok := failed.Fields["origin"]; ok {
		t.Fatalf("reverted fields = %+v, want the step 1 change removed", failed.Fields)
	}
	if failed.Checksum != record.Checksum {
		t.Fatalf("reverted checksum = %q, want %q", failed.Checksum, record.Checksum)
	}
}

func TestMigrateIdempotentAtTarget(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	record := loadSave(t, m, `{"version":1,"fields":{"name":"aria","sigil":"sun"}}`)
	first, err := m.Migrate(record)
	if err != nil {
		t.Fatalf("first Migrate failed: %v", err)
	}
	second, err := m.Migrate(first)
	if err != nil {
		t.Fatalf("second Migrate failed: %v", err)
	}
	if second.Version != first.Version || second.Checksum != first.Checksum {
		t.Fatalf("second migration = %+v, want the first result", second)
	}
	for key, value := range first.Fields {
		if second.Fields[key] != value {
			t.Fatalf("second migration field %q = %q, want %q", key, second.Fields[key], value)
		}
	}
}

func TestMigrateMissingStepFails(t *testing.T) {
	m := newMigrator()
	if err := m.RegisterStep(impl.MigrationStep{FromVersion: 1, RequiredFields: []string{"name"}}); err != nil {
		t.Fatalf("RegisterStep failed: %v", err)
	}
	record := loadSave(t, m, `{"version":1,"fields":{"name":"aria","sigil":"sun"}}`)
	failed, err := m.Migrate(record)
	if !errors.Is(err, impl.ErrNoStep) {
		t.Fatalf("Migrate error = %v, want ErrNoStep", err)
	}
	if failed.Version != 1 {
		t.Fatalf("failed version = %d, want 1", failed.Version)
	}
}

func TestUnknownFieldsPreserved(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	const raw = `{"version":1,"fields":{"name":"aria","sigil":"sun"},"unknown":{"cosmetic":"keep","nested":{"a":1}}}`
	record := loadSave(t, m, raw)
	want := `{"cosmetic":"keep","nested":{"a":1}}`
	if string(record.Unknown) != want {
		t.Fatalf("loaded unknown = %s, want %s", record.Unknown, want)
	}
	migrated, err := m.Migrate(record)
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if string(migrated.Unknown) != want {
		t.Fatalf("migrated unknown = %s, want %s", migrated.Unknown, want)
	}
	saved, err := m.Save(migrated)
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	reloaded := loadSave(t, m, string(saved))
	if string(reloaded.Unknown) != want {
		t.Fatalf("reloaded unknown = %s, want %s", reloaded.Unknown, want)
	}
}

func TestSaveRequiresFullMigration(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	record := loadSave(t, m, `{"version":1,"fields":{"name":"aria","sigil":"sun"}}`)
	if _, err := m.Save(record); !errors.Is(err, impl.ErrNotMigrated) {
		t.Fatalf("save before migration error = %v, want ErrNotMigrated", err)
	}
	migrated, err := m.Migrate(record)
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	saved, err := m.Save(migrated)
	if err != nil {
		t.Fatalf("Save after migration failed: %v", err)
	}
	reloaded := loadSave(t, m, string(saved))
	if reloaded.Version != 3 || reloaded.Fields["rank"] != "bronze" {
		t.Fatalf("reloaded save = %+v, want version 3 with rank", reloaded)
	}
	if reloaded.Checksum != migrated.Checksum {
		t.Fatalf("reloaded checksum = %q, want %q", reloaded.Checksum, migrated.Checksum)
	}
}

func TestSaveRejectsTamperedFields(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	record := loadSave(t, m, `{"version":1,"fields":{"name":"aria","sigil":"sun"}}`)
	migrated, err := m.Migrate(record)
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	migrated.Fields["name"] = "tampered"
	if _, err := m.Save(migrated); !errors.Is(err, impl.ErrChecksumMismatch) {
		t.Fatalf("tampered save error = %v, want ErrChecksumMismatch", err)
	}
	if err := m.Validate(migrated); !errors.Is(err, impl.ErrChecksumMismatch) {
		t.Fatalf("tampered validate error = %v, want ErrChecksumMismatch", err)
	}
}

func TestValidateChecksumAndVersion(t *testing.T) {
	m := newMigrator()
	record := loadSave(t, m, `{"version":1,"fields":{"name":"aria"}}`)
	if err := m.Validate(record); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	bad := record
	bad.Checksum = "deadbeef"
	if err := m.Validate(bad); !errors.Is(err, impl.ErrChecksumMismatch) {
		t.Fatalf("bad checksum error = %v, want ErrChecksumMismatch", err)
	}
	badVersion := record
	badVersion.Version = 0
	if err := m.Validate(badVersion); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("bad version error = %v, want ErrInvalidVersion", err)
	}
}

func TestExplainPlan(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	plan, err := m.Explain(1, 3)
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if len(plan.Steps) != 2 || plan.Steps[0].FromVersion != 1 || plan.Steps[1].FromVersion != 2 {
		t.Fatalf("plan steps = %+v, want sources 1 then 2", plan.Steps)
	}
	same, err := m.Explain(2, 2)
	if err != nil || len(same.Steps) != 0 {
		t.Fatalf("same version plan = %+v, %v; want empty", same, err)
	}
	if _, err := m.Explain(3, 1); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("reverse plan error = %v, want ErrInvalidVersion", err)
	}
	if _, err := m.Explain(1, 9); !errors.Is(err, impl.ErrVersionTooNew) {
		t.Fatalf("future plan error = %v, want ErrVersionTooNew", err)
	}
	gapped := newMigrator()
	if err := gapped.RegisterStep(impl.MigrationStep{FromVersion: 1}); err != nil {
		t.Fatalf("RegisterStep failed: %v", err)
	}
	if _, err := gapped.Explain(1, 3); !errors.Is(err, impl.ErrNoStep) {
		t.Fatalf("gapped plan error = %v, want ErrNoStep", err)
	}
}

func TestSnapshotRestoreSteps(t *testing.T) {
	m := newMigrator()
	registerSteps(t, m)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMigrator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if steps := restored.Steps(); len(steps) != 2 {
		t.Fatalf("restored steps = %+v, want 2", steps)
	}
	record := loadSave(t, restored, `{"version":1,"fields":{"name":"aria","sigil":"sun"}}`)
	migrated, err := restored.Migrate(record)
	if err != nil {
		t.Fatalf("migration after restore failed: %v", err)
	}
	if migrated.Version != 3 {
		t.Fatalf("migrated version after restore = %d, want 3", migrated.Version)
	}
	if err := restored.Restore([]byte("nope")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if steps := restored.Steps(); len(steps) != 2 {
		t.Fatalf("steps after bad restore = %+v, want 2", steps)
	}
}
