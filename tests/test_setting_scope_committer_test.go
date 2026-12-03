package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-04"
)

func newCommitter() *impl.SettingScopeCommitter {
	return impl.NewSettingScopeCommitter()
}

func defineSetting(t *testing.T, c *impl.SettingScopeCommitter, key, scope string, deps []impl.Dependency) impl.Setting {
	t.Helper()
	setting, err := c.Define(key, scope, deps)
	if err != nil {
		t.Fatalf("Define(%q, %q, %v) failed: %v", key, scope, deps, err)
	}
	return setting
}

func setPending(t *testing.T, c *impl.SettingScopeCommitter, key string, value int) impl.Setting {
	t.Helper()
	setting, err := c.SetPending(key, value)
	if err != nil {
		t.Fatalf("SetPending(%q, %d) failed: %v", key, value, err)
	}
	return setting
}

func TestDefineValidation(t *testing.T) {
	c := newCommitter()
	if _, err := c.Define("  ", impl.ScopeGlobal, nil); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := c.Define("key", "session", nil); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("bad scope error = %v, want ErrInvalidScope", err)
	}
	setting := defineSetting(t, c, "key", impl.ScopeGlobal, []impl.Dependency{{Key: "other", Min: 2}})
	if setting.Scope != impl.ScopeGlobal || setting.HasPending || setting.AppliedValue != 0 {
		t.Fatalf("defined setting = %+v, want global with zero applied value", setting)
	}
	if len(setting.Deps) != 1 || setting.Deps[0].Key != "other" || setting.Deps[0].Min != 2 {
		t.Fatalf("defined deps = %+v, want one dependency on other", setting.Deps)
	}
	if _, err := c.Define("key", impl.ScopeProfile, nil); !errors.Is(err, impl.ErrSettingExists) {
		t.Fatalf("duplicate key error = %v, want ErrSettingExists", err)
	}
	if got, ok := c.SettingState("key"); !ok || got.Scope != impl.ScopeGlobal {
		t.Fatalf("SettingState(key) = %+v, %v; want global", got, ok)
	}
	if _, ok := c.SettingState("missing"); ok {
		t.Fatalf("SettingState(missing) found")
	}
}

func TestSetPendingAndClearPending(t *testing.T) {
	c := newCommitter()
	if _, err := c.SetPending("missing", 3); !errors.Is(err, impl.ErrSettingNotFound) {
		t.Fatalf("SetPending unknown error = %v, want ErrSettingNotFound", err)
	}
	if _, err := c.ClearPending("missing"); !errors.Is(err, impl.ErrSettingNotFound) {
		t.Fatalf("ClearPending unknown error = %v, want ErrSettingNotFound", err)
	}
	defineSetting(t, c, "fov", impl.ScopeProfile, nil)
	setting := setPending(t, c, "fov", 5)
	if !setting.HasPending || setting.PendingValue != 5 {
		t.Fatalf("setting after SetPending = %+v, want pending 5", setting)
	}
	cleared, err := c.ClearPending("fov")
	if err != nil {
		t.Fatalf("ClearPending(fov) failed: %v", err)
	}
	if cleared.HasPending || cleared.PendingValue != 0 {
		t.Fatalf("cleared setting = %+v, want no pending value", cleared)
	}
}

func TestCommitAppliesAllPendingInScope(t *testing.T) {
	c := newCommitter()
	for _, key := range []string{"gamma", "alpha", "beta"} {
		defineSetting(t, c, key, impl.ScopeGlobal, nil)
	}
	setPending(t, c, "gamma", 3)
	setPending(t, c, "alpha", 1)
	setPending(t, c, "beta", 2)
	report, err := c.Commit(impl.ScopeGlobal)
	if err != nil {
		t.Fatalf("Commit(global) failed: %v", err)
	}
	if report.NoOp || report.RolledBack {
		t.Fatalf("report = %+v, want a real application", report)
	}
	if len(report.Applied) != 3 || report.Applied[0] != "alpha" || report.Applied[1] != "beta" || report.Applied[2] != "gamma" {
		t.Fatalf("applied order = %v, want [alpha beta gamma]", report.Applied)
	}
	for _, item := range []struct {
		key   string
		value int
	}{{"alpha", 1}, {"beta", 2}, {"gamma", 3}} {
		value, ok := c.Applied(item.key)
		if !ok || value != item.value {
			t.Fatalf("Applied(%q) = %d, %v; want %d", item.key, value, ok, item.value)
		}
		if _, ok := c.Pending(item.key); ok {
			t.Fatalf("Pending(%q) still set after commit", item.key)
		}
	}
}

func TestCommitLeavesOtherScopesUntouched(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "render-scale", impl.ScopeGlobal, nil)
	defineSetting(t, c, "mouse-sensitivity", impl.ScopeProfile, nil)
	setPending(t, c, "render-scale", 2)
	setPending(t, c, "mouse-sensitivity", 9)
	if _, err := c.Commit(impl.ScopeGlobal); err != nil {
		t.Fatalf("Commit(global) failed: %v", err)
	}
	if value, _ := c.Applied("render-scale"); value != 2 {
		t.Fatalf("render-scale = %d, want 2", value)
	}
	if value, _ := c.Applied("mouse-sensitivity"); value != 0 {
		t.Fatalf("mouse-sensitivity applied = %d, want 0", value)
	}
	if value, ok := c.Pending("mouse-sensitivity"); !ok || value != 9 {
		t.Fatalf("mouse-sensitivity pending = %d, %v; want 9", value, ok)
	}
}

func TestEqualValueCommitIsNoOp(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "fov", impl.ScopeProfile, nil)
	setPending(t, c, "fov", 0)
	report, err := c.Commit(impl.ScopeProfile)
	if err != nil {
		t.Fatalf("Commit(profile) failed: %v", err)
	}
	if !report.NoOp || report.RolledBack {
		t.Fatalf("report = %+v, want no-op", report)
	}
	if len(report.Applied) != 0 {
		t.Fatalf("applied = %v, want empty", report.Applied)
	}
	if value, _ := c.Applied("fov"); value != 0 {
		t.Fatalf("applied value = %d, want 0", value)
	}
	if _, ok := c.Pending("fov"); ok {
		t.Fatalf("pending value still set after no-op commit")
	}
}

func TestDependencyOrderAppliesProducerFirst(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "shadow-quality", impl.ScopeGlobal, nil)
	defineSetting(t, c, "shadow-distance", impl.ScopeGlobal, []impl.Dependency{{Key: "shadow-quality", Min: 1}})
	setPending(t, c, "shadow-distance", 5)
	setPending(t, c, "shadow-quality", 2)
	report, err := c.Commit(impl.ScopeGlobal)
	if err != nil {
		t.Fatalf("Commit(global) failed: %v", err)
	}
	if len(report.Applied) != 2 || report.Applied[0] != "shadow-quality" || report.Applied[1] != "shadow-distance" {
		t.Fatalf("applied order = %v, want [shadow-quality shadow-distance]", report.Applied)
	}
	if value, _ := c.Applied("shadow-distance"); value != 5 {
		t.Fatalf("shadow-distance = %d, want 5", value)
	}
	if value, _ := c.Applied("shadow-quality"); value != 2 {
		t.Fatalf("shadow-quality = %d, want 2", value)
	}
}

func TestDependencyConditionFailureRollsBackScope(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "base-value", impl.ScopeProfile, nil)
	defineSetting(t, c, "derived-value", impl.ScopeProfile, []impl.Dependency{{Key: "base-value", Min: 5}})
	setPending(t, c, "base-value", 2)
	setPending(t, c, "derived-value", 1)
	report, err := c.Commit(impl.ScopeProfile)
	if !errors.Is(err, impl.ErrDependencyCondition) {
		t.Fatalf("Commit(profile) error = %v, want ErrDependencyCondition", err)
	}
	if !report.RolledBack || len(report.Applied) != 0 {
		t.Fatalf("report = %+v, want rolled back with no applied keys", report)
	}
	if value, _ := c.Applied("base-value"); value != 0 {
		t.Fatalf("base-value after rollback = %d, want 0", value)
	}
	if value, ok := c.Pending("base-value"); !ok || value != 2 {
		t.Fatalf("base-value pending after rollback = %d, %v; want 2", value, ok)
	}
}

func TestDependencyMissingRollsBackScope(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "quality", impl.ScopeMatch, []impl.Dependency{{Key: "absent-key", Min: 1}})
	setPending(t, c, "quality", 4)
	report, err := c.Commit(impl.ScopeMatch)
	if !errors.Is(err, impl.ErrDependencyNotFound) {
		t.Fatalf("Commit(match) error = %v, want ErrDependencyNotFound", err)
	}
	if !report.RolledBack {
		t.Fatalf("report = %+v, want rolled back", report)
	}
	if value, _ := c.Applied("quality"); value != 0 {
		t.Fatalf("quality after rollback = %d, want 0", value)
	}
}

func TestRollbackOnlyCurrentScope(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "global-key", impl.ScopeGlobal, nil)
	defineSetting(t, c, "profile-key", impl.ScopeProfile, nil)
	setPending(t, c, "global-key", 1)
	setPending(t, c, "profile-key", 2)
	report, err := c.Rollback(impl.ScopeGlobal)
	if err != nil {
		t.Fatalf("Rollback(global) failed: %v", err)
	}
	if !report.RolledBack || len(report.Applied) != 1 || report.Applied[0] != "global-key" {
		t.Fatalf("rollback report = %+v, want global-key discarded", report)
	}
	if _, ok := c.Pending("global-key"); ok {
		t.Fatalf("global-key pending still set")
	}
	if value, ok := c.Pending("profile-key"); !ok || value != 2 {
		t.Fatalf("profile-key pending = %d, %v; want 2", value, ok)
	}
	if _, err := c.Rollback(impl.ScopeGlobal); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("second rollback error = %v, want ErrNoPending", err)
	}
	if _, err := c.Commit("unknown"); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("invalid commit scope error = %v, want ErrInvalidScope", err)
	}
	if _, err := c.Commit(impl.ScopeMatch); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("empty commit error = %v, want ErrNoPending", err)
	}
	if _, err := c.Rollback("unknown"); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("invalid rollback scope error = %v, want ErrInvalidScope", err)
	}
}

func TestCrossScopeDependencyUsesAppliedValue(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "render-scale", impl.ScopeGlobal, nil)
	setPending(t, c, "render-scale", 3)
	if _, err := c.Commit(impl.ScopeGlobal); err != nil {
		t.Fatalf("Commit(global) failed: %v", err)
	}
	defineSetting(t, c, "shadow-distance", impl.ScopeProfile, []impl.Dependency{{Key: "render-scale", Min: 3}})
	setPending(t, c, "shadow-distance", 8)
	report, err := c.Commit(impl.ScopeProfile)
	if err != nil {
		t.Fatalf("Commit(profile) failed: %v", err)
	}
	if len(report.Applied) != 1 || report.Applied[0] != "shadow-distance" {
		t.Fatalf("applied = %v, want [shadow-distance]", report.Applied)
	}
	if value, _ := c.Applied("shadow-distance"); value != 8 {
		t.Fatalf("shadow-distance = %d, want 8", value)
	}
}

func TestCommitFailureKeepsOtherScopeValues(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "global-key", impl.ScopeGlobal, nil)
	setPending(t, c, "global-key", 4)
	if _, err := c.Commit(impl.ScopeGlobal); err != nil {
		t.Fatalf("Commit(global) failed: %v", err)
	}
	defineSetting(t, c, "profile-base", impl.ScopeProfile, nil)
	defineSetting(t, c, "profile-top", impl.ScopeProfile, []impl.Dependency{{Key: "profile-base", Min: 10}})
	setPending(t, c, "profile-base", 1)
	setPending(t, c, "profile-top", 2)
	if _, err := c.Commit(impl.ScopeProfile); !errors.Is(err, impl.ErrDependencyCondition) {
		t.Fatalf("Commit(profile) error = %v, want ErrDependencyCondition", err)
	}
	if value, _ := c.Applied("global-key"); value != 4 {
		t.Fatalf("global-key = %d, want 4", value)
	}
	if value, _ := c.Applied("profile-base"); value != 0 {
		t.Fatalf("profile-base = %d, want 0 after rollback", value)
	}
}

func TestAppliedPendingAndExplain(t *testing.T) {
	c := newCommitter()
	if _, ok := c.Applied("missing"); ok {
		t.Fatalf("Applied(missing) found")
	}
	if _, ok := c.Pending("missing"); ok {
		t.Fatalf("Pending(missing) found")
	}
	if _, err := c.Explain("missing"); !errors.Is(err, impl.ErrSettingNotFound) {
		t.Fatalf("Explain(missing) error = %v, want ErrSettingNotFound", err)
	}
	defineSetting(t, c, "fov", impl.ScopeMatch, nil)
	setPending(t, c, "fov", 7)
	explain, err := c.Explain("fov")
	if err != nil {
		t.Fatalf("Explain(fov) failed: %v", err)
	}
	if explain.Scope != impl.ScopeMatch || !explain.HasPending || explain.PendingValue != 7 || explain.AppliedValue != 0 {
		t.Fatalf("explain = %+v, want pending 7 in match", explain)
	}
	if value, ok := c.Applied("fov"); !ok || value != 0 {
		t.Fatalf("Applied(fov) = %d, %v; want 0", value, ok)
	}
	if value, ok := c.Pending("fov"); !ok || value != 7 {
		t.Fatalf("Pending(fov) = %d, %v; want 7", value, ok)
	}
}

func TestScopeKeysSorted(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "charlie", impl.ScopeGlobal, nil)
	defineSetting(t, c, "alpha", impl.ScopeGlobal, nil)
	defineSetting(t, c, "bravo", impl.ScopeGlobal, nil)
	defineSetting(t, c, "profile-key", impl.ScopeProfile, nil)
	keys := c.ScopeKeys(impl.ScopeGlobal)
	if len(keys) != 3 || keys[0] != "alpha" || keys[1] != "bravo" || keys[2] != "charlie" {
		t.Fatalf("global keys = %v, want [alpha bravo charlie]", keys)
	}
	profile := c.ScopeKeys(impl.ScopeProfile)
	if len(profile) != 1 || profile[0] != "profile-key" {
		t.Fatalf("profile keys = %v, want [profile-key]", profile)
	}
	if got := c.ScopeKeys("unknown"); len(got) != 0 {
		t.Fatalf("unknown scope keys = %v, want empty", got)
	}
}

func TestConcurrentCommitAppliesOnce(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "fov", impl.ScopeProfile, nil)
	setPending(t, c, "fov", 9)
	const workers = 8
	var wg sync.WaitGroup
	reports := make([]impl.CommitReport, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			reports[idx], errs[idx] = c.Commit(impl.ScopeProfile)
		}(i)
	}
	wg.Wait()
	successes := 0
	for i := 0; i < workers; i++ {
		if errs[i] == nil {
			successes++
			if len(reports[i].Applied) != 1 || reports[i].Applied[0] != "fov" {
				t.Fatalf("winner report = %+v, want [fov]", reports[i])
			}
			continue
		}
		if !errors.Is(errs[i], impl.ErrNoPending) {
			t.Fatalf("loser %d error = %v, want ErrNoPending", i, errs[i])
		}
	}
	if successes != 1 {
		t.Fatalf("successes = %d, want exactly 1", successes)
	}
	if value, _ := c.Applied("fov"); value != 9 {
		t.Fatalf("applied value = %d, want 9", value)
	}
}

func TestSnapshotRestoreKeepsValues(t *testing.T) {
	c := newCommitter()
	defineSetting(t, c, "render-scale", impl.ScopeGlobal, nil)
	defineSetting(t, c, "shadow-distance", impl.ScopeProfile, []impl.Dependency{{Key: "render-scale", Min: 1}})
	setPending(t, c, "render-scale", 2)
	if _, err := c.Commit(impl.ScopeGlobal); err != nil {
		t.Fatalf("Commit(global) failed: %v", err)
	}
	setPending(t, c, "shadow-distance", 6)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCommitter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if value, _ := restored.Applied("render-scale"); value != 2 {
		t.Fatalf("restored render-scale = %d, want 2", value)
	}
	if value, ok := restored.Pending("shadow-distance"); !ok || value != 6 {
		t.Fatalf("restored shadow-distance pending = %d, %v; want 6", value, ok)
	}
	explain, err := restored.Explain("shadow-distance")
	if err != nil {
		t.Fatalf("Explain(shadow-distance) failed: %v", err)
	}
	if len(explain.BlockedBy) != 0 {
		t.Fatalf("restored blocked by = %q, want empty", explain.BlockedBy)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if value, _ := restored.Applied("render-scale"); value != 2 {
		t.Fatalf("render-scale after bad restore = %d, want 2", value)
	}
}
