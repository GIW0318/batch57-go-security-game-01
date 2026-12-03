package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-10"
)

func newDumpGuard() *impl.CoredumpPolicyGuard {
	return impl.NewCoredumpPolicyGuard(impl.DumpConfig{
		MaxProcesses: 8,
		MaxRegions:   16,
		MaxTargets:   4,
		MaxDumpBytes: 1 << 20,
	})
}

func registerProcess(t *testing.T, g *impl.CoredumpPolicyGuard, processID string, privileged, allowDump bool) impl.ProcessPolicy {
	t.Helper()
	policy, err := g.RegisterProcess(processID, privileged, allowDump)
	if err != nil {
		t.Fatalf("RegisterProcess(%q, %v, %v) failed: %v", processID, privileged, allowDump, err)
	}
	return policy
}

func registerRegion(t *testing.T, g *impl.CoredumpPolicyGuard, processID, regionID string, sizeBytes int64, class string, priority int) impl.Region {
	t.Helper()
	region, err := g.RegisterRegion(processID, regionID, sizeBytes, class, priority)
	if err != nil {
		t.Fatalf("RegisterRegion(%q, %q, %d, %q, %d) failed: %v", processID, regionID, sizeBytes, class, priority, err)
	}
	return region
}

func registerTarget(t *testing.T, g *impl.CoredumpPolicyGuard, targetID, path string) impl.DumpTarget {
	t.Helper()
	target, err := g.RegisterTarget(targetID, path)
	if err != nil {
		t.Fatalf("RegisterTarget(%q, %q) failed: %v", targetID, path, err)
	}
	return target
}

func verifyTarget(t *testing.T, g *impl.CoredumpPolicyGuard, targetID, path string) impl.DumpTarget {
	t.Helper()
	target, err := g.ValidateTarget(targetID, path)
	if err != nil {
		t.Fatalf("ValidateTarget(%q, %q) failed: %v", targetID, path, err)
	}
	return target
}

func evaluateDump(t *testing.T, g *impl.CoredumpPolicyGuard, processID, targetID string) impl.DumpDecision {
	t.Helper()
	decision, err := g.EvaluateDump(processID, targetID)
	if err != nil {
		t.Fatalf("EvaluateDump(%q, %q) failed: %v", processID, targetID, err)
	}
	return decision
}

func commitDump(t *testing.T, g *impl.CoredumpPolicyGuard, decisionID string) impl.DumpResult {
	t.Helper()
	result, err := g.CommitDump(decisionID)
	if err != nil {
		t.Fatalf("CommitDump(%q) failed: %v", decisionID, err)
	}
	return result
}

func setupVerifiedTarget(t *testing.T, g *impl.CoredumpPolicyGuard, targetID, path string) impl.DumpTarget {
	t.Helper()
	registerTarget(t, g, targetID, path)
	return verifyTarget(t, g, targetID, path)
}

func TestRegisterProcessValidation(t *testing.T) {
	g := newDumpGuard()
	cfg := g.Config()
	if cfg.MaxProcesses != 8 || cfg.MaxRegions != 16 || cfg.MaxTargets != 4 || cfg.MaxDumpBytes != 1<<20 {
		t.Fatalf("Config = %+v, want default limits", cfg)
	}
	if _, err := g.RegisterProcess("  ", false, false); !errors.Is(err, impl.ErrInvalidProcess) {
		t.Fatalf("blank process error = %v, want ErrInvalidProcess", err)
	}
	policy := registerProcess(t, g, "p-1", false, false)
	if policy.ProcessID != "p-1" || policy.Privileged || policy.AllowDump {
		t.Fatalf("policy = %+v, want plain process p-1", policy)
	}
	again, err := g.RegisterProcess("p-1", false, false)
	if err != nil {
		t.Fatalf("re-register same policy failed: %v", err)
	}
	if again != policy {
		t.Fatalf("re-registered policy = %+v, want %+v", again, policy)
	}
	if _, err := g.RegisterProcess("p-1", true, true); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("conflicting policy error = %v, want ErrProcessExists", err)
	}

	limited := impl.NewCoredumpPolicyGuard(impl.DumpConfig{MaxProcesses: 1, MaxRegions: 4, MaxTargets: 1, MaxDumpBytes: 1024})
	registerProcess(t, limited, "only", false, false)
	if _, err := limited.RegisterProcess("second", false, false); !errors.Is(err, impl.ErrProcessLimit) {
		t.Fatalf("process over limit error = %v, want ErrProcessLimit", err)
	}
}

func TestRegisterRegionValidation(t *testing.T) {
	g := newDumpGuard()
	if _, err := g.RegisterRegion("p-missing", "r-1", 10, impl.RegionClassPublic, 5); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process region error = %v, want ErrProcessNotFound", err)
	}
	registerProcess(t, g, "p-1", false, false)
	if _, err := g.RegisterRegion("p-1", " ", 10, impl.RegionClassPublic, 5); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("blank region error = %v, want ErrInvalidRegion", err)
	}
	if _, err := g.RegisterRegion("p-1", "r-1", 0, impl.RegionClassPublic, 5); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("zero size error = %v, want ErrInvalidRegion", err)
	}
	if _, err := g.RegisterRegion("p-1", "r-1", -8, impl.RegionClassPublic, 5); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("negative size error = %v, want ErrInvalidRegion", err)
	}
	if _, err := g.RegisterRegion("p-1", "r-1", 10, "kernel", 5); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("unknown class error = %v, want ErrInvalidRegion", err)
	}
	if _, err := g.RegisterRegion("p-1", "r-1", 10, impl.RegionClassPublic, 0); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("zero priority error = %v, want ErrInvalidRegion", err)
	}
	if _, err := g.RegisterRegion("p-1", "r-1", 10, impl.RegionClassPublic, 11); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("oversized priority error = %v, want ErrInvalidRegion", err)
	}
	region := registerRegion(t, g, "p-1", "r-1", 4096, impl.RegionClassPrivate, 7)
	if region.SizeBytes != 4096 || region.Class != impl.RegionClassPrivate || region.Priority != 7 {
		t.Fatalf("region = %+v, want private 4096 priority 7", region)
	}
	if _, err := g.RegisterRegion("p-1", "r-1", 8192, impl.RegionClassPublic, 3); !errors.Is(err, impl.ErrRegionExists) {
		t.Fatalf("duplicate region error = %v, want ErrRegionExists", err)
	}
	registerProcess(t, g, "p-2", false, false)
	other := registerRegion(t, g, "p-2", "r-1", 512, impl.RegionClassPublic, 3)
	if other.ProcessID != "p-2" {
		t.Fatalf("same region id under second process = %+v, want p-2", other)
	}
}

func TestRegionLimit(t *testing.T) {
	g := impl.NewCoredumpPolicyGuard(impl.DumpConfig{MaxProcesses: 2, MaxRegions: 1, MaxTargets: 1, MaxDumpBytes: 1024})
	registerProcess(t, g, "p-1", false, false)
	registerRegion(t, g, "p-1", "r-1", 10, impl.RegionClassPublic, 1)
	if _, err := g.RegisterRegion("p-1", "r-2", 10, impl.RegionClassPublic, 1); !errors.Is(err, impl.ErrRegionLimit) {
		t.Fatalf("region over limit error = %v, want ErrRegionLimit", err)
	}
}

func TestRegisterTargetValidation(t *testing.T) {
	g := newDumpGuard()
	if _, err := g.RegisterTarget(" ", "/var/crash/vmcore"); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank target error = %v, want ErrInvalidTarget", err)
	}
	if _, err := g.RegisterTarget("t-1", "  "); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank path error = %v, want ErrInvalidTarget", err)
	}
	target := registerTarget(t, g, "t-1", "/var/crash/vmcore")
	if target.Path != "/var/crash/vmcore" || target.Version < 1 {
		t.Fatalf("target = %+v, want path and positive version", target)
	}
	again, err := g.RegisterTarget("t-1", "/var/crash/vmcore")
	if err != nil {
		t.Fatalf("re-register same target failed: %v", err)
	}
	if again.Version != target.Version {
		t.Fatalf("re-registered version = %d, want %d", again.Version, target.Version)
	}

	limited := impl.NewCoredumpPolicyGuard(impl.DumpConfig{MaxProcesses: 2, MaxRegions: 4, MaxTargets: 1, MaxDumpBytes: 1024})
	registerTarget(t, limited, "only", "/tmp/core")
	if _, err := limited.RegisterTarget("second", "/tmp/core2"); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("target over limit error = %v, want ErrTargetLimit", err)
	}
}

func TestValidateTargetRules(t *testing.T) {
	g := newDumpGuard()
	if _, err := g.ValidateTarget("t-missing", "/tmp/core"); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unknown target validate error = %v, want ErrTargetNotFound", err)
	}
	registerTarget(t, g, "t-1", "/var/crash/vmcore")
	if _, err := g.ValidateTarget("t-1", "/var/crash/other"); !errors.Is(err, impl.ErrTargetPath) {
		t.Fatalf("path mismatch error = %v, want ErrTargetPath", err)
	}
	verified := verifyTarget(t, g, "t-1", "/var/crash/vmcore")
	if verified.Version < 1 || verified.Path != "/var/crash/vmcore" {
		t.Fatalf("verified target = %+v", verified)
	}
	again := verifyTarget(t, g, "t-1", "/var/crash/vmcore")
	if again != verified {
		t.Fatalf("second validate = %+v, want %+v", again, verified)
	}
}

func TestEvaluateRequiresValidatedTarget(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", false, false)
	registerRegion(t, g, "p-1", "r-pub", 100, impl.RegionClassPublic, 5)
	registerTarget(t, g, "t-1", "/var/crash/vmcore")
	if _, err := g.EvaluateDump("p-1", "t-1"); !errors.Is(err, impl.ErrTargetUnverified) {
		t.Fatalf("evaluate unverified target error = %v, want ErrTargetUnverified", err)
	}
	verifyTarget(t, g, "t-1", "/var/crash/vmcore")
	if _, err := g.EvaluateDump("p-missing", "t-1"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process evaluate error = %v, want ErrProcessNotFound", err)
	}
	if _, err := g.EvaluateDump("p-1", "t-missing"); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unknown target evaluate error = %v, want ErrTargetNotFound", err)
	}
}

func TestPrivilegedProcessDiscarded(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", true, false)
	registerRegion(t, g, "p-1", "r-pub", 100, impl.RegionClassPublic, 5)
	registerRegion(t, g, "p-1", "r-priv", 200, impl.RegionClassPrivate, 8)
	setupVerifiedTarget(t, g, "t-1", "/var/crash/vmcore")
	decision := evaluateDump(t, g, "p-1", "t-1")
	if !decision.Discarded || decision.Reason != impl.DiscardPrivileged {
		t.Fatalf("decision = %+v, want discarded for privileged process", decision)
	}
	if decision.TotalBytes != 0 || len(decision.KeptRegions) != 0 {
		t.Fatalf("discarded decision = %+v, want no retained bytes", decision)
	}
	if !reflect.DeepEqual(decision.TrimmedRegions, []string{"r-priv", "r-pub"}) {
		t.Fatalf("trimmed regions = %v, want [r-priv r-pub]", decision.TrimmedRegions)
	}
	if !decision.Sealed {
		t.Fatalf("decision sealed = false, want true")
	}
	if _, err := g.CommitDump(decision.DecisionID); !errors.Is(err, impl.ErrDecisionDiscarded) {
		t.Fatalf("commit discarded decision error = %v, want ErrDecisionDiscarded", err)
	}
}

func TestPrivilegedAllowedKeepsPublicOnly(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", true, true)
	registerRegion(t, g, "p-1", "r-pub", 100, impl.RegionClassPublic, 9)
	registerRegion(t, g, "p-1", "r-priv", 200, impl.RegionClassPrivate, 7)
	registerRegion(t, g, "p-1", "r-cred", 300, impl.RegionClassCredential, 10)
	setupVerifiedTarget(t, g, "t-1", "/var/crash/vmcore")
	decision := evaluateDump(t, g, "p-1", "t-1")
	if decision.Discarded {
		t.Fatalf("decision = %+v, want written dump", decision)
	}
	if !reflect.DeepEqual(decision.KeptRegions, []string{"r-pub"}) {
		t.Fatalf("kept regions = %v, want [r-pub]", decision.KeptRegions)
	}
	if !reflect.DeepEqual(decision.TrimmedRegions, []string{"r-cred", "r-priv"}) {
		t.Fatalf("trimmed regions = %v, want [r-cred r-priv]", decision.TrimmedRegions)
	}
	if decision.TotalBytes != 100 {
		t.Fatalf("total bytes = %d, want 100", decision.TotalBytes)
	}
}

func TestNonPrivilegedKeepsPublicAndPrivate(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", false, false)
	registerRegion(t, g, "p-1", "r-pub", 100, impl.RegionClassPublic, 4)
	registerRegion(t, g, "p-1", "r-priv", 200, impl.RegionClassPrivate, 6)
	registerRegion(t, g, "p-1", "r-cred", 300, impl.RegionClassCredential, 10)
	setupVerifiedTarget(t, g, "t-1", "/var/crash/vmcore")
	decision := evaluateDump(t, g, "p-1", "t-1")
	if !reflect.DeepEqual(decision.KeptRegions, []string{"r-priv", "r-pub"}) {
		t.Fatalf("kept regions = %v, want [r-priv r-pub]", decision.KeptRegions)
	}
	if !reflect.DeepEqual(decision.TrimmedRegions, []string{"r-cred"}) {
		t.Fatalf("trimmed regions = %v, want [r-cred]", decision.TrimmedRegions)
	}
	if decision.TotalBytes != 300 {
		t.Fatalf("total bytes = %d, want 300", decision.TotalBytes)
	}
}

func TestCredentialRegionAlwaysTrimmed(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", false, false)
	registerRegion(t, g, "p-1", "r-pub", 100, impl.RegionClassPublic, 2)
	registerRegion(t, g, "p-1", "r-cred", 900, impl.RegionClassCredential, 10)
	setupVerifiedTarget(t, g, "t-1", "/var/crash/vmcore")
	decision := evaluateDump(t, g, "p-1", "t-1")
	if !reflect.DeepEqual(decision.KeptRegions, []string{"r-pub"}) {
		t.Fatalf("kept regions = %v, want only r-pub", decision.KeptRegions)
	}
	if !reflect.DeepEqual(decision.TrimmedRegions, []string{"r-cred"}) {
		t.Fatalf("trimmed regions = %v, want [r-cred]", decision.TrimmedRegions)
	}
	if decision.TotalBytes != 100 {
		t.Fatalf("total bytes = %d, want 100", decision.TotalBytes)
	}
}

func TestDecisionManifestSortedAndSealed(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", false, false)
	registerRegion(t, g, "p-1", "r-z", 10, impl.RegionClassPublic, 1)
	registerRegion(t, g, "p-1", "r-a", 20, impl.RegionClassPublic, 2)
	registerRegion(t, g, "p-1", "r-m", 30, impl.RegionClassPrivate, 3)
	setupVerifiedTarget(t, g, "t-1", "/var/crash/vmcore")
	first := evaluateDump(t, g, "p-1", "t-1")
	if !reflect.DeepEqual(first.KeptRegions, []string{"r-a", "r-m", "r-z"}) {
		t.Fatalf("kept regions = %v, want sorted r-a r-m r-z", first.KeptRegions)
	}
	if first.TotalBytes != 60 {
		t.Fatalf("total bytes = %d, want 60", first.TotalBytes)
	}
	stored, ok := g.DecisionOf(first.DecisionID)
	if !ok || !reflect.DeepEqual(stored, first) {
		t.Fatalf("DecisionOf = %+v, %v; want %+v", stored, ok, first)
	}
	second := evaluateDump(t, g, "p-1", "t-1")
	if second.DecisionID == first.DecisionID {
		t.Fatalf("second decision id = %q, want a new id", second.DecisionID)
	}
	if !reflect.DeepEqual(second.KeptRegions, first.KeptRegions) {
		t.Fatalf("second kept regions = %v, want %v", second.KeptRegions, first.KeptRegions)
	}
}

func TestCommitWritesToValidatedTarget(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", false, false)
	registerRegion(t, g, "p-1", "r-pub", 4096, impl.RegionClassPublic, 5)
	setupVerifiedTarget(t, g, "t-1", "/var/crash/vmcore")
	decision := evaluateDump(t, g, "p-1", "t-1")
	result := commitDump(t, g, decision.DecisionID)
	if !result.Written || result.Path != "/var/crash/vmcore" || result.Bytes != 4096 {
		t.Fatalf("commit result = %+v, want written 4096 bytes to vmcore", result)
	}
	if !reflect.DeepEqual(result.Manifest, decision.KeptRegions) {
		t.Fatalf("commit manifest = %v, want %v", result.Manifest, decision.KeptRegions)
	}
	again := commitDump(t, g, decision.DecisionID)
	if !reflect.DeepEqual(again, result) {
		t.Fatalf("second commit = %+v, want %+v", again, result)
	}
}

func TestCommitUnknownDecision(t *testing.T) {
	g := newDumpGuard()
	if _, err := g.CommitDump("dump-999"); !errors.Is(err, impl.ErrDecisionNotFound) {
		t.Fatalf("unknown decision commit error = %v, want ErrDecisionNotFound", err)
	}
}

func TestConcurrentCommitSingleResult(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", false, false)
	registerRegion(t, g, "p-1", "r-pub", 2048, impl.RegionClassPublic, 5)
	setupVerifiedTarget(t, g, "t-1", "/var/crash/vmcore")
	decision := evaluateDump(t, g, "p-1", "t-1")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.DumpResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.CommitDump(decision.DecisionID)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent commit failed: %v", err)
		}
	}
	var want impl.DumpResult
	first := true
	for result := range results {
		if first {
			want = result
			first = false
			continue
		}
		if !reflect.DeepEqual(result, want) {
			t.Fatalf("concurrent result = %+v, want %+v", result, want)
		}
	}
	if !want.Written || want.Bytes != 2048 {
		t.Fatalf("committed result = %+v, want written 2048 bytes", want)
	}
}

func TestSnapshotRestoreKeepsState(t *testing.T) {
	g := newDumpGuard()
	registerProcess(t, g, "p-1", false, false)
	registerRegion(t, g, "p-1", "r-pub", 512, impl.RegionClassPublic, 5)
	setupVerifiedTarget(t, g, "t-1", "/var/crash/vmcore")
	decision := evaluateDump(t, g, "p-1", "t-1")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDumpGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.DecisionOf(decision.DecisionID)
	if !ok || !reflect.DeepEqual(stored, decision) {
		t.Fatalf("restored decision = %+v, %v; want %+v", stored, ok, decision)
	}
	if target, ok := restored.TargetOf("t-1"); !ok || target.Path != "/var/crash/vmcore" {
		t.Fatalf("restored target = %+v, %v", target, ok)
	}
	result := commitDump(t, restored, decision.DecisionID)
	if !result.Written || result.Bytes != 512 {
		t.Fatalf("restored commit = %+v, want written 512 bytes", result)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.DecisionOf(decision.DecisionID); !ok {
		t.Fatalf("decision lost after bad restore")
	}
}
