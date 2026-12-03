package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-07"
)

var codeNow = time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)

func newCodeSet() *impl.RecoveryCodeSet {
	set := impl.NewRecoveryCodeSet(impl.RecoveryConfig{
		CodesPerSet:      6,
		CodeChars:        10,
		MaxRegenerations: 2,
		MaxSetsPerUser:   4,
	})
	set.SetNow(codeNow)
	return set
}

func issueSet(t *testing.T, set *impl.RecoveryCodeSet, userID string) impl.IssuedSet {
	t.Helper()
	issued, err := set.GenerateSet(userID)
	if err != nil {
		t.Fatalf("GenerateSet(%q) failed: %v", userID, err)
	}
	return issued
}

func requireRemaining(t *testing.T, set *impl.RecoveryCodeSet, userID string) int {
	t.Helper()
	count, err := set.Remaining(userID)
	if err != nil {
		t.Fatalf("Remaining(%q) failed: %v", userID, err)
	}
	return count
}

func TestGenerateSetValidationAndConfig(t *testing.T) {
	set := newCodeSet()
	cfg := set.Config()
	if cfg.CodesPerSet != 6 || cfg.CodeChars != 10 || cfg.MaxRegenerations != 2 || cfg.MaxSetsPerUser != 4 {
		t.Fatalf("Config() = %+v, want the constructed limits", cfg)
	}
	if _, err := set.GenerateSet("  "); !errors.Is(err, impl.ErrInvalidUser) {
		t.Fatalf("blank user error = %v, want ErrInvalidUser", err)
	}
	issued := issueSet(t, set, "u1")
	if len(issued.Codes) != 6 {
		t.Fatalf("generated codes = %d, want 6", len(issued.Codes))
	}
	seen := make(map[string]bool, len(issued.Codes))
	for _, code := range issued.Codes {
		if len(code) != 10 {
			t.Fatalf("code %q length = %d, want 10", code, len(code))
		}
		if seen[code] {
			t.Fatalf("duplicate code %q in one set", code)
		}
		seen[code] = true
	}
	if !issued.Active || issued.Generation != 1 || issued.Total != 6 || issued.Remaining != 6 {
		t.Fatalf("issued set = %+v, want active generation 1 with six unused codes", issued)
	}
	if _, err := set.GenerateSet("u1"); !errors.Is(err, impl.ErrSetActive) {
		t.Fatalf("second generation error = %v, want ErrSetActive", err)
	}
}

func TestCurrentSetAndRemaining(t *testing.T) {
	set := newCodeSet()
	issueSet(t, set, "u1")
	current, ok := set.CurrentSet("u1")
	if !ok || current.Generation != 1 || !current.Active || current.Remaining != 6 {
		t.Fatalf("CurrentSet(u1) = %+v, %v; want active generation 1", current, ok)
	}
	if _, ok := set.CurrentSet("ghost"); ok {
		t.Fatalf("CurrentSet(ghost) must not be found")
	}
	if got := requireRemaining(t, set, "u1"); got != 6 {
		t.Fatalf("Remaining(u1) = %d, want 6", got)
	}
	if _, err := set.Remaining("ghost"); !errors.Is(err, impl.ErrNoActiveSet) {
		t.Fatalf("Remaining(ghost) error = %v, want ErrNoActiveSet", err)
	}
}

func TestRedeemAccepted(t *testing.T) {
	set := newCodeSet()
	issued := issueSet(t, set, "u1")
	result, err := set.Redeem("u1", issued.Codes[0])
	if err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	if result.Outcome != impl.RedeemAccepted || result.Remaining != 5 || result.Generation != 1 || result.SetID != issued.SetID {
		t.Fatalf("redeem result = %+v, want accepted with five left", result)
	}
	if got := requireRemaining(t, set, "u1"); got != 5 {
		t.Fatalf("Remaining(u1) = %d, want 5", got)
	}
}

func TestRedeemUnknownAndBlank(t *testing.T) {
	set := newCodeSet()
	issued := issueSet(t, set, "u1")
	if _, err := set.Redeem("u1", "unknown-code"); !errors.Is(err, impl.ErrCodeUnknown) {
		t.Fatalf("unknown code error = %v, want ErrCodeUnknown", err)
	}
	if _, err := set.Redeem("u1", "   "); !errors.Is(err, impl.ErrInvalidCode) {
		t.Fatalf("blank code error = %v, want ErrInvalidCode", err)
	}
	if _, err := set.Redeem("ghost", issued.Codes[1]); !errors.Is(err, impl.ErrCodeUnknown) {
		t.Fatalf("code of another user error = %v, want ErrCodeUnknown", err)
	}
}

func TestRedeemTwiceIsIdempotentForCount(t *testing.T) {
	set := newCodeSet()
	issued := issueSet(t, set, "u1")
	if _, err := set.Redeem("u1", issued.Codes[0]); err != nil {
		t.Fatalf("first Redeem failed: %v", err)
	}
	if _, err := set.Redeem("u1", issued.Codes[0]); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("second Redeem error = %v, want ErrCodeUsed", err)
	}
	if got := requireRemaining(t, set, "u1"); got != 5 {
		t.Fatalf("Remaining after duplicate = %d, want 5", got)
	}
	if _, err := set.Redeem("u1", issued.Codes[1]); err != nil {
		t.Fatalf("Redeem of another code failed: %v", err)
	}
	if got := requireRemaining(t, set, "u1"); got != 4 {
		t.Fatalf("Remaining after second code = %d, want 4", got)
	}
}

func TestConcurrentDistinctCodesAllSucceed(t *testing.T) {
	set := newCodeSet()
	issued := issueSet(t, set, "u1")
	const workers = 5
	var group sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		code := issued.Codes[i]
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := set.Redeem("u1", code); err != nil {
				failures <- err
			}
		}()
	}
	group.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent redeem failed: %v", err)
	}
	if got := requireRemaining(t, set, "u1"); got != 1 {
		t.Fatalf("Remaining after five redemptions = %d, want 1", got)
	}
}

func TestRetireActiveSet(t *testing.T) {
	set := newCodeSet()
	issueSet(t, set, "u1")
	summary, err := set.Retire("u1")
	if err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if summary.Active || !summary.RetiredAt.Equal(codeNow) {
		t.Fatalf("retired summary = %+v, want inactive with retirement stamp", summary)
	}
	if _, ok := set.CurrentSet("u1"); ok {
		t.Fatalf("CurrentSet(u1) must be absent after retirement")
	}
	if _, err := set.Remaining("u1"); !errors.Is(err, impl.ErrNoActiveSet) {
		t.Fatalf("Remaining after retirement error = %v, want ErrNoActiveSet", err)
	}
	if _, err := set.Retire("u1"); !errors.Is(err, impl.ErrNoActiveSet) {
		t.Fatalf("second retirement error = %v, want ErrNoActiveSet", err)
	}
}

func TestRegenerateRetiresOldSet(t *testing.T) {
	set := newCodeSet()
	first := issueSet(t, set, "u1")
	second, err := set.Regenerate("u1")
	if err != nil {
		t.Fatalf("Regenerate failed: %v", err)
	}
	if second.Generation != 2 || !second.Active || len(second.Codes) != 6 || second.Remaining != 6 {
		t.Fatalf("regenerated set = %+v, want active generation 2 with six unused codes", second)
	}
	if first.SetID == second.SetID {
		t.Fatalf("regenerated set reused the previous identifier")
	}
	current, ok := set.CurrentSet("u1")
	if !ok || current.Generation != 2 {
		t.Fatalf("CurrentSet(u1) = %+v, %v; want generation 2", current, ok)
	}
	history := set.History("u1")
	if len(history) != 2 || history[0].Generation != 2 || !history[0].Active ||
		history[1].Generation != 1 || history[1].Active {
		t.Fatalf("History(u1) = %+v, want generation 2 active and generation 1 retired", history)
	}
	if got := requireRemaining(t, set, "u1"); got != 6 {
		t.Fatalf("Remaining after regeneration = %d, want 6", got)
	}
}

func TestRegenerateLimitKeepsCurrentSet(t *testing.T) {
	set := impl.NewRecoveryCodeSet(impl.RecoveryConfig{
		CodesPerSet:      4,
		CodeChars:        8,
		MaxRegenerations: 1,
		MaxSetsPerUser:   5,
	})
	set.SetNow(codeNow)
	issueSet(t, set, "u1")
	if _, err := set.Regenerate("u1"); err != nil {
		t.Fatalf("first Regenerate failed: %v", err)
	}
	if _, err := set.Regenerate("u1"); !errors.Is(err, impl.ErrRegenerateLimit) {
		t.Fatalf("second Regenerate error = %v, want ErrRegenerateLimit", err)
	}
	current, ok := set.CurrentSet("u1")
	if !ok || !current.Active || current.Generation != 2 {
		t.Fatalf("CurrentSet(u1) = %+v, %v; want active generation 2", current, ok)
	}
	if got := requireRemaining(t, set, "u1"); got != 4 {
		t.Fatalf("Remaining after limit = %d, want 4", got)
	}
}

func TestSetLimitKeepsCurrentSet(t *testing.T) {
	set := impl.NewRecoveryCodeSet(impl.RecoveryConfig{
		CodesPerSet:      4,
		CodeChars:        8,
		MaxRegenerations: 5,
		MaxSetsPerUser:   2,
	})
	set.SetNow(codeNow)
	issueSet(t, set, "u1")
	if _, err := set.Regenerate("u1"); err != nil {
		t.Fatalf("first Regenerate failed: %v", err)
	}
	if _, err := set.Regenerate("u1"); !errors.Is(err, impl.ErrSetLimit) {
		t.Fatalf("second Regenerate error = %v, want ErrSetLimit", err)
	}
	current, ok := set.CurrentSet("u1")
	if !ok || !current.Active || current.Generation != 2 {
		t.Fatalf("CurrentSet(u1) = %+v, %v; want active generation 2", current, ok)
	}
}

func TestHistoryNewestFirst(t *testing.T) {
	set := impl.NewRecoveryCodeSet(impl.RecoveryConfig{
		CodesPerSet:      4,
		CodeChars:        8,
		MaxRegenerations: 5,
		MaxSetsPerUser:   5,
	})
	set.SetNow(codeNow)
	issueSet(t, set, "u1")
	if _, err := set.Regenerate("u1"); err != nil {
		t.Fatalf("first Regenerate failed: %v", err)
	}
	if _, err := set.Regenerate("u1"); err != nil {
		t.Fatalf("second Regenerate failed: %v", err)
	}
	history := set.History("u1")
	if len(history) != 3 {
		t.Fatalf("History length = %d, want 3", len(history))
	}
	wantGenerations := []int{3, 2, 1}
	wantActive := []bool{true, false, false}
	for i := range history {
		if history[i].Generation != wantGenerations[i] || history[i].Active != wantActive[i] {
			t.Fatalf("history[%d] = %+v, want generation %d active %v", i, history[i], wantGenerations[i], wantActive[i])
		}
	}
}

func TestSnapshotRestoreKeepsCodes(t *testing.T) {
	set := newCodeSet()
	issued := issueSet(t, set, "u1")
	for i := 0; i < 2; i++ {
		if _, err := set.Redeem("u1", issued.Codes[i]); err != nil {
			t.Fatalf("Redeem(%q) failed: %v", issued.Codes[i], err)
		}
	}
	data, err := set.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot() = %d bytes, %v; want data", len(data), err)
	}
	restored := newCodeSet()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if got := requireRemaining(t, restored, "u1"); got != 4 {
		t.Fatalf("remaining after restore = %d, want 4", got)
	}
	result, err := restored.Redeem("u1", issued.Codes[2])
	if err != nil || result.Outcome != impl.RedeemAccepted {
		t.Fatalf("Redeem after restore = %+v, %v; want accepted", result, err)
	}
	if got := requireRemaining(t, restored, "u1"); got != 3 {
		t.Fatalf("remaining after restored redemption = %d, want 3", got)
	}
	if _, err := restored.Redeem("u1", issued.Codes[0]); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("used code after restore error = %v, want ErrCodeUsed", err)
	}
}

func TestRestoreCorruptKeepsState(t *testing.T) {
	set := newCodeSet()
	issued := issueSet(t, set, "u1")
	if _, err := set.Redeem("u1", issued.Codes[0]); err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	if err := set.Restore([]byte("broken-payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if got := requireRemaining(t, set, "u1"); got != 5 {
		t.Fatalf("remaining after corrupt restore = %d, want 5", got)
	}
	if _, err := set.Redeem("u1", issued.Codes[0]); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("used code after corrupt restore error = %v, want ErrCodeUsed", err)
	}
}

func TestRedeemIsScopedToOneUser(t *testing.T) {
	set := newCodeSet()
	first := issueSet(t, set, "u1")
	issueSet(t, set, "u2")
	if _, err := set.Redeem("u2", first.Codes[0]); !errors.Is(err, impl.ErrCodeUnknown) {
		t.Fatalf("cross user redemption error = %v, want ErrCodeUnknown", err)
	}
	if got := requireRemaining(t, set, "u2"); got != 6 {
		t.Fatalf("remaining of u2 = %d, want 6", got)
	}
	if _, err := set.Redeem("u1", first.Codes[0]); err != nil {
		t.Fatalf("owner redemption after cross user attempt failed: %v", err)
	}
}

func TestRedeemTrimsWhitespace(t *testing.T) {
	set := newCodeSet()
	issued := issueSet(t, set, "u1")
	result, err := set.Redeem("u1", "  "+issued.Codes[3]+"\t")
	if err != nil {
		t.Fatalf("Redeem with surrounding spaces failed: %v", err)
	}
	if result.Outcome != impl.RedeemAccepted {
		t.Fatalf("redeem outcome = %q, want accepted", result.Outcome)
	}
}
