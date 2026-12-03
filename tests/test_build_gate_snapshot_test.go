package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-05"
)

func newGate(t *testing.T) *impl.BuildGateSnapshot {
	t.Helper()
	gate := impl.NewBuildGateSnapshot(impl.GateConfig{MaxBuilds: 8, MaxSnapshots: 8, MaxCritical: 0})
	cfg := gate.Config()
	if cfg.MaxBuilds != 8 || cfg.MaxSnapshots != 8 || cfg.MaxCritical != 0 {
		t.Fatalf("Config() = %+v, want builds 8 snapshots 8 critical 0", cfg)
	}
	if gate.PolicyVersion() != 1 {
		t.Fatalf("initial PolicyVersion() = %d, want 1", gate.PolicyVersion())
	}
	return gate
}

func addSnapshot(t *testing.T, gate *impl.BuildGateSnapshot, id, digest string, vulnerabilities, critical int) impl.ScanSnapshot {
	t.Helper()
	snapshot, err := gate.RegisterSnapshot(id, digest, vulnerabilities, critical)
	if err != nil {
		t.Fatalf("RegisterSnapshot(%q) failed: %v", id, err)
	}
	return snapshot
}

func addBuild(t *testing.T, gate *impl.BuildGateSnapshot, buildID, digest string) impl.BuildRequest {
	t.Helper()
	build, err := gate.RegisterBuild(buildID, digest)
	if err != nil {
		t.Fatalf("RegisterBuild(%q) failed: %v", buildID, err)
	}
	return build
}

func pinSnapshot(t *testing.T, gate *impl.BuildGateSnapshot, buildID, snapshotID string) impl.BuildRequest {
	t.Helper()
	build, err := gate.PinSnapshot(buildID, snapshotID)
	if err != nil {
		t.Fatalf("PinSnapshot(%q, %q) failed: %v", buildID, snapshotID, err)
	}
	return build
}

func evaluate(t *testing.T, gate *impl.BuildGateSnapshot, buildID string) impl.GateDecision {
	t.Helper()
	decision, err := gate.Evaluate(buildID)
	if err != nil {
		t.Fatalf("Evaluate(%q) failed: %v", buildID, err)
	}
	return decision
}

func TestConfigAndSnapshotValidation(t *testing.T) {
	badConfigs := []impl.GateConfig{
		{MaxBuilds: 0, MaxSnapshots: 4, MaxCritical: 0},
		{MaxBuilds: 4, MaxSnapshots: 0, MaxCritical: 0},
		{MaxBuilds: 4, MaxSnapshots: 4, MaxCritical: -1},
	}
	for _, cfg := range badConfigs {
		gate := impl.NewBuildGateSnapshot(cfg)
		if _, err := gate.RegisterSnapshot("s", "d", 1, 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("RegisterSnapshot with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}

	gate := newGate(t)
	if _, err := gate.RegisterSnapshot("  ", "digest", 1, 0); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("blank snapshot id error = %v, want ErrInvalidSnapshot", err)
	}
	if _, err := gate.RegisterSnapshot("s", "  ", 1, 0); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidDigest", err)
	}
	if _, err := gate.RegisterSnapshot("s", "digest", -1, 0); !errors.Is(err, impl.ErrFindingRange) {
		t.Fatalf("negative finding count error = %v, want ErrFindingRange", err)
	}
	if _, err := gate.RegisterSnapshot("s", "digest", 1, -1); !errors.Is(err, impl.ErrFindingRange) {
		t.Fatalf("negative critical count error = %v, want ErrFindingRange", err)
	}
	if _, err := gate.RegisterSnapshot("s", "digest", 1, 2); !errors.Is(err, impl.ErrFindingRange) {
		t.Fatalf("critical above total error = %v, want ErrFindingRange", err)
	}
	snapshot := addSnapshot(t, gate, "snap-1", "digest-a", 3, 0)
	if snapshot.ID != "snap-1" || snapshot.LockDigest != "digest-a" || snapshot.PolicyVersion != 1 {
		t.Fatalf("registered snapshot = %+v, want snap-1 digest-a policy 1", snapshot)
	}
	if snapshot.Vulnerabilities != 3 || snapshot.Critical != 0 {
		t.Fatalf("registered findings = %+v, want 3 total 0 critical", snapshot)
	}
}

func TestSnapshotDuplicateAndLimit(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-1", "digest-a", 1, 0)
	if _, err := gate.RegisterSnapshot("snap-1", "digest-b", 1, 0); !errors.Is(err, impl.ErrSnapshotExists) {
		t.Fatalf("duplicate snapshot error = %v, want ErrSnapshotExists", err)
	}

	limited := impl.NewBuildGateSnapshot(impl.GateConfig{MaxBuilds: 4, MaxSnapshots: 1, MaxCritical: 0})
	addSnapshot(t, limited, "snap-1", "digest-a", 1, 0)
	if _, err := limited.RegisterSnapshot("snap-2", "digest-b", 1, 0); !errors.Is(err, impl.ErrSnapshotLimit) {
		t.Fatalf("snapshot over limit error = %v, want ErrSnapshotLimit", err)
	}
}

func TestRegisterBuildValidation(t *testing.T) {
	gate := newGate(t)
	if _, err := gate.RegisterBuild("  ", "digest-a"); !errors.Is(err, impl.ErrInvalidBuild) {
		t.Fatalf("blank build id error = %v, want ErrInvalidBuild", err)
	}
	if _, err := gate.RegisterBuild("build-1", "  "); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank build digest error = %v, want ErrInvalidDigest", err)
	}
	build := addBuild(t, gate, "build-1", "digest-a")
	if build.ID != "build-1" || build.LockDigest != "digest-a" || build.State != impl.BuildPendingPin || build.SnapshotID != "" {
		t.Fatalf("registered build = %+v, want pending pin with digest-a", build)
	}
	if _, err := gate.RegisterBuild("build-1", "digest-a"); !errors.Is(err, impl.ErrBuildExists) {
		t.Fatalf("duplicate build error = %v, want ErrBuildExists", err)
	}

	limited := impl.NewBuildGateSnapshot(impl.GateConfig{MaxBuilds: 1, MaxSnapshots: 4, MaxCritical: 0})
	addBuild(t, limited, "build-1", "digest-a")
	if _, err := limited.RegisterBuild("build-2", "digest-b"); !errors.Is(err, impl.ErrBuildLimit) {
		t.Fatalf("build over limit error = %v, want ErrBuildLimit", err)
	}
}

func TestPinSnapshotMismatch(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 1, 0)
	addSnapshot(t, gate, "snap-b", "digest-b", 1, 0)
	addBuild(t, gate, "build-1", "digest-a")

	if _, err := gate.PinSnapshot("build-missing", "snap-a"); !errors.Is(err, impl.ErrBuildNotFound) {
		t.Fatalf("pin unknown build error = %v, want ErrBuildNotFound", err)
	}
	if _, err := gate.PinSnapshot("build-1", "snap-missing"); !errors.Is(err, impl.ErrSnapshotNotFound) {
		t.Fatalf("pin unknown snapshot error = %v, want ErrSnapshotNotFound", err)
	}
	if _, err := gate.PinSnapshot("build-1", "snap-b"); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("pin digest mismatch error = %v, want ErrDigestMismatch", err)
	}
	build, ok := gate.BuildOf("build-1")
	if !ok || build.State != impl.BuildPendingPin || build.SnapshotID != "" {
		t.Fatalf("build after rejected pin = %+v, %v; want unchanged pending", build, ok)
	}
	pinned := pinSnapshot(t, gate, "build-1", "snap-a")
	if pinned.State != impl.BuildPinned || pinned.SnapshotID != "snap-a" {
		t.Fatalf("pinned build = %+v, want pinned snap-a", pinned)
	}
}

func TestEvaluateBeforePin(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 1, 0)
	addBuild(t, gate, "build-1", "digest-a")

	decision := evaluate(t, gate, "build-1")
	if decision.Decision != impl.DecisionPending || decision.Allowed {
		t.Fatalf("decision before pin = %+v, want pending denial", decision)
	}
	if decision.State != impl.BuildPendingPin || decision.Reason != impl.ReasonSnapshotNotPinned || decision.SnapshotID != "" {
		t.Fatalf("decision before pin = %+v, want pending_pin with snapshot_not_pinned", decision)
	}
	build, ok := gate.BuildOf("build-1")
	if !ok || build.State != impl.BuildPendingPin {
		t.Fatalf("build after evaluation = %+v, %v; want pending pin", build, ok)
	}
}

func TestEvaluateAllow(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 3, 0)
	addBuild(t, gate, "build-1", "digest-a")
	pinSnapshot(t, gate, "build-1", "snap-a")

	decision := evaluate(t, gate, "build-1")
	if !decision.Allowed || decision.Decision != impl.DecisionAllow {
		t.Fatalf("decision = %+v, want allow", decision)
	}
	if decision.State != impl.BuildReleasable || decision.Reason != impl.ReasonOK {
		t.Fatalf("decision state = %+v, want releasable ok", decision)
	}
	if decision.SnapshotID != "snap-a" || decision.PolicyVersion != 1 || decision.BuildID != "build-1" {
		t.Fatalf("decision binding = %+v, want build-1 snap-a policy 1", decision)
	}
}

func TestEvaluateCriticalDeny(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-bad", "digest-a", 5, 1)
	addBuild(t, gate, "build-1", "digest-a")
	pinSnapshot(t, gate, "build-1", "snap-bad")

	decision := evaluate(t, gate, "build-1")
	if decision.Allowed || decision.Decision != impl.DecisionDeny {
		t.Fatalf("critical decision = %+v, want deny", decision)
	}
	if decision.State != impl.BuildBlocked || decision.Reason != impl.ReasonCritical {
		t.Fatalf("critical decision = %+v, want blocked critical_over_budget", decision)
	}
}

func TestNotifyLockChangeInvalidates(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 1, 0)
	addBuild(t, gate, "build-1", "digest-a")
	pinSnapshot(t, gate, "build-1", "snap-a")
	if decision := evaluate(t, gate, "build-1"); !decision.Allowed {
		t.Fatalf("initial decision = %+v, want allow", decision)
	}

	changed, err := gate.NotifyLockChange("build-1", "digest-b")
	if err != nil {
		t.Fatalf("NotifyLockChange failed: %v", err)
	}
	if changed.State != impl.BuildPendingRescan || changed.Reason != impl.ReasonLockChanged {
		t.Fatalf("build after lock change = %+v, want pending rescan", changed)
	}
	if changed.LockDigest != "digest-b" {
		t.Fatalf("build digest after change = %q, want digest-b", changed.LockDigest)
	}
	decision := evaluate(t, gate, "build-1")
	if decision.Allowed || decision.Decision != impl.DecisionRescan || decision.Reason != impl.ReasonLockChanged {
		t.Fatalf("decision after lock change = %+v, want rescan lock_digest_changed", decision)
	}
	stored, ok := gate.DecisionOf("build-1")
	if !ok || stored.Decision != impl.DecisionRescan {
		t.Fatalf("DecisionOf = %+v, %v; want rescan", stored, ok)
	}
}

func TestEvaluateRepeatedIdempotent(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 2, 0)
	addBuild(t, gate, "build-1", "digest-a")
	pinSnapshot(t, gate, "build-1", "snap-a")

	first := evaluate(t, gate, "build-1")
	second := evaluate(t, gate, "build-1")
	if first != second {
		t.Fatalf("repeated decisions differ: %+v then %+v", first, second)
	}
	if stats := gate.Stats(); stats.Allowed != 1 || stats.Snapshots != 1 || stats.Builds != 1 {
		t.Fatalf("Stats() = %+v, want one allowed build", stats)
	}
}

func TestUpdatePolicyValidation(t *testing.T) {
	gate := newGate(t)
	if err := gate.UpdatePolicy(1); !errors.Is(err, impl.ErrPolicyVersion) {
		t.Fatalf("same policy version error = %v, want ErrPolicyVersion", err)
	}
	if err := gate.UpdatePolicy(0); !errors.Is(err, impl.ErrPolicyVersion) {
		t.Fatalf("lower policy version error = %v, want ErrPolicyVersion", err)
	}
	if err := gate.UpdatePolicy(3); err != nil {
		t.Fatalf("UpdatePolicy(3) failed: %v", err)
	}
	if got := gate.PolicyVersion(); got != 3 {
		t.Fatalf("PolicyVersion() = %d, want 3", got)
	}
}

func TestAuditTrail(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 1, 0)
	addBuild(t, gate, "build-1", "digest-a")
	pinSnapshot(t, gate, "build-1", "snap-a")
	evaluate(t, gate, "build-1")

	trail := gate.AuditTrail("build-1")
	if len(trail) < 4 {
		t.Fatalf("AuditTrail(build-1) has %d entries, want at least 4", len(trail))
	}
	joined := strings.Join(trail, "\n")
	for _, want := range []string{"snapshot_registered", "build_registered", "snapshot_pinned", "evaluated"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("AuditTrail(build-1) = %q, missing %q", joined, want)
		}
	}
}

func TestStats(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-ok", "digest-a", 2, 0)
	addSnapshot(t, gate, "snap-bad", "digest-b", 2, 1)
	addBuild(t, gate, "build-ok", "digest-a")
	addBuild(t, gate, "build-bad", "digest-b")
	pinSnapshot(t, gate, "build-ok", "snap-ok")
	pinSnapshot(t, gate, "build-bad", "snap-bad")
	if decision := evaluate(t, gate, "build-ok"); !decision.Allowed {
		t.Fatalf("build-ok decision = %+v, want allow", decision)
	}
	if decision := evaluate(t, gate, "build-bad"); decision.Allowed {
		t.Fatalf("build-bad decision = %+v, want deny", decision)
	}

	stats := gate.Stats()
	if stats.Builds != 2 || stats.Snapshots != 2 || stats.Allowed != 1 || stats.Denied != 1 {
		t.Fatalf("Stats() = %+v, want 2 builds 2 snapshots 1 allowed 1 denied", stats)
	}
	if stats.Rescan != 0 || stats.Pending != 0 || stats.PolicyVersion != 1 {
		t.Fatalf("Stats() = %+v, want no rescan pending with policy 1", stats)
	}
}

func TestSnapshotRestore(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 2, 0)
	addBuild(t, gate, "build-1", "digest-a")
	pinSnapshot(t, gate, "build-1", "snap-a")
	before := evaluate(t, gate, "build-1")
	if !before.Allowed {
		t.Fatalf("decision before snapshot = %+v, want allow", before)
	}
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := impl.NewBuildGateSnapshot(impl.GateConfig{MaxBuilds: 8, MaxSnapshots: 8, MaxCritical: 0})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := evaluate(t, restored, "build-1")
	if after != before {
		t.Fatalf("decision after restore = %+v, want %+v", after, before)
	}
	build, ok := restored.BuildOf("build-1")
	if !ok || build.State != impl.BuildReleasable || build.SnapshotID != "snap-a" {
		t.Fatalf("restored build = %+v, %v; want releasable snap-a", build, ok)
	}
	if got, want := restored.Stats(), gate.Stats(); got != want {
		t.Fatalf("restored Stats() = %+v, want %+v", got, want)
	}
	if _, err := restored.NotifyLockChange("build-1", "digest-b"); err != nil {
		t.Fatalf("NotifyLockChange after restore failed: %v", err)
	}
	if decision := evaluate(t, restored, "build-1"); decision.Decision != impl.DecisionRescan {
		t.Fatalf("decision after restored lock change = %+v, want rescan", decision)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 1, 0)
	addBuild(t, gate, "build-1", "digest-a")
	if err := gate.Restore([]byte("{bad-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if err := gate.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil payload error = %v, want ErrBadSnapshot", err)
	}
	if gate.PolicyVersion() != 1 {
		t.Fatalf("PolicyVersion() = %d after failed restore, want 1", gate.PolicyVersion())
	}
	if build, ok := gate.BuildOf("build-1"); !ok || build.LockDigest != "digest-a" {
		t.Fatalf("BuildOf(build-1) = %+v, %v after failed restore; want digest-a", build, ok)
	}
}

func TestConcurrentEvaluate(t *testing.T) {
	gate := newGate(t)
	addSnapshot(t, gate, "snap-a", "digest-a", 1, 0)
	addBuild(t, gate, "build-1", "digest-a")
	pinSnapshot(t, gate, "build-1", "snap-a")

	const workers = 12
	var wg sync.WaitGroup
	decisions := make(chan impl.GateDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := gate.Evaluate("build-1")
			decisions <- decision
			errs <- err
		}()
	}
	wg.Wait()
	close(decisions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Evaluate failed: %v", err)
		}
	}
	for decision := range decisions {
		if !decision.Allowed || decision.Decision != impl.DecisionAllow || decision.SnapshotID != "snap-a" {
			t.Fatalf("concurrent decision = %+v, want allow snap-a", decision)
		}
	}
	stats := gate.Stats()
	if stats.Allowed != 1 || stats.Builds != 1 || stats.Snapshots != 1 {
		t.Fatalf("Stats() after concurrent evaluation = %+v, want one allowed build", stats)
	}
}
