package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-02"
)

func newArbiter(budget, maxPredict int) *impl.RollbackFrameArbiter {
	return impl.NewRollbackFrameArbiter(impl.ArbiterConfig{DepthBudget: budget, MaxPredict: maxPredict})
}

func mustPredict(t *testing.T, a *impl.RollbackFrameArbiter, frame int, input string) impl.FrameRecord {
	t.Helper()
	rec, err := a.Predict(frame, input)
	if err != nil {
		t.Fatalf("Predict(%d, %q) failed: %v", frame, input, err)
	}
	return rec
}

func mustFrame(t *testing.T, a *impl.RollbackFrameArbiter, frame int) impl.FrameRecord {
	t.Helper()
	rec, ok := a.FrameOf(frame)
	if !ok {
		t.Fatalf("FrameOf(%d) not found", frame)
	}
	return rec
}

func equalFrames(got, want []int) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestPredictSequentialFrames(t *testing.T) {
	a := newArbiter(4, 8)
	first := mustPredict(t, a, 1, "move-left")
	second := mustPredict(t, a, 2, "move-right")
	if first.Frame != 1 || first.State != impl.FramePredicted || first.Checksum == "" {
		t.Fatalf("first frame = %+v, want predicted frame 1 with checksum", first)
	}
	if second.Input != "move-right" {
		t.Fatalf("second frame input = %q, want move-right", second.Input)
	}
	if a.LastPredicted() != 2 || a.LastConfirmed() != 0 {
		t.Fatalf("last predicted/confirmed = %d/%d, want 2/0", a.LastPredicted(), a.LastConfirmed())
	}
	if got := mustFrame(t, a, 2); got.Input != "move-right" {
		t.Fatalf("FrameOf(2) = %+v, want stored input", got)
	}
	if a.Config().DepthBudget != 4 || a.Config().MaxPredict != 8 {
		t.Fatalf("Config() = %+v, want budget 4 horizon 8", a.Config())
	}
}

func TestPredictRejectsBadInputAndOrder(t *testing.T) {
	a := newArbiter(4, 8)
	if _, err := a.Predict(1, "   "); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank input error = %v, want ErrInvalidInput", err)
	}
	if _, err := a.Predict(2, "jump"); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("out of order error = %v, want ErrFrameOrder", err)
	}
	mustPredict(t, a, 1, "step")
	if _, err := a.Predict(1, "again"); !errors.Is(err, impl.ErrFrameExists) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameExists", err)
	}
	if _, err := a.Predict(0, "zero"); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("zero frame error = %v, want ErrFrameOrder", err)
	}
}

func TestPredictHorizonLimit(t *testing.T) {
	a := newArbiter(4, 2)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	if _, err := a.Predict(3, "c"); !errors.Is(err, impl.ErrPredictLimit) {
		t.Fatalf("third prediction error = %v, want ErrPredictLimit", err)
	}
	if a.LastPredicted() != 2 {
		t.Fatalf("last predicted = %d, want 2", a.LastPredicted())
	}
}

func TestConfirmMatchingQueuesLaterFrames(t *testing.T) {
	a := newArbiter(4, 8)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	mustPredict(t, a, 3, "c")
	rec2 := mustFrame(t, a, 2)
	res, err := a.Confirm(2, rec2.Checksum)
	if err != nil {
		t.Fatalf("Confirm(2) failed: %v", err)
	}
	if !res.Accepted || res.Diverged {
		t.Fatalf("confirm result = %+v, want accepted without divergence", res)
	}
	if res.Depth != 1 || !res.WithinBudget {
		t.Fatalf("confirm depth/budget = %d/%v, want 1/true", res.Depth, res.WithinBudget)
	}
	if !equalFrames(res.PendingFrames, []int{3}) {
		t.Fatalf("pending = %v, want [3]", res.PendingFrames)
	}
	if a.LastConfirmed() != 2 {
		t.Fatalf("last confirmed = %d, want 2", a.LastConfirmed())
	}
	if got := mustFrame(t, a, 2); got.State != impl.FrameConfirmed {
		t.Fatalf("frame 2 state = %q, want confirmed", got.State)
	}
	if !equalFrames(a.PendingFrames(), []int{3}) {
		t.Fatalf("PendingFrames() = %v, want [3]", a.PendingFrames())
	}
}

func TestConfirmDivergedReplacesChecksum(t *testing.T) {
	a := newArbiter(4, 8)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	mustPredict(t, a, 3, "c")
	res, err := a.Confirm(2, "authority-2")
	if err != nil {
		t.Fatalf("Confirm(2) failed: %v", err)
	}
	if res.Accepted || !res.Diverged {
		t.Fatalf("confirm result = %+v, want diverged", res)
	}
	if got := mustFrame(t, a, 2); got.Checksum != "authority-2" || got.State != impl.FrameConfirmed {
		t.Fatalf("frame 2 after divergence = %+v, want authority checksum and confirmed", got)
	}
	if !equalFrames(res.PendingFrames, []int{3}) {
		t.Fatalf("pending = %v, want [3]", res.PendingFrames)
	}
}

func TestResimulateConsumesQueueInOrder(t *testing.T) {
	a := newArbiter(4, 8)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	mustPredict(t, a, 3, "c")
	rec2 := mustFrame(t, a, 2)
	if _, err := a.Confirm(2, rec2.Checksum); err != nil {
		t.Fatalf("Confirm(2) failed: %v", err)
	}
	if _, err := a.Resimulate(4, "d"); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("out of order resimulate error = %v, want ErrFrameOrder", err)
	}
	rec, err := a.Resimulate(3, "c")
	if err != nil {
		t.Fatalf("Resimulate(3) failed: %v", err)
	}
	if rec.State != impl.FrameReplayed {
		t.Fatalf("resimulated state = %q, want replayed", rec.State)
	}
	if a.ReplayCount() != 1 {
		t.Fatalf("replay count = %d, want 1", a.ReplayCount())
	}
	if len(a.PendingFrames()) != 0 {
		t.Fatalf("pending = %v, want empty", a.PendingFrames())
	}
}

func TestResimulateRejectsChangedInput(t *testing.T) {
	a := newArbiter(4, 8)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	if _, err := a.Confirm(1, mustFrame(t, a, 1).Checksum); err != nil {
		t.Fatalf("Confirm(1) failed: %v", err)
	}
	if _, err := a.Resimulate(2, "different"); !errors.Is(err, impl.ErrInputMismatch) {
		t.Fatalf("changed input error = %v, want ErrInputMismatch", err)
	}
	if a.ReplayCount() != 0 || !equalFrames(a.PendingFrames(), []int{2}) {
		t.Fatalf("replay count/pending = %d/%v, want 0/[2]", a.ReplayCount(), a.PendingFrames())
	}
}

func TestPredictBlockedDuringReplay(t *testing.T) {
	a := newArbiter(4, 8)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	if _, err := a.Confirm(1, mustFrame(t, a, 1).Checksum); err != nil {
		t.Fatalf("Confirm(1) failed: %v", err)
	}
	if _, err := a.Predict(3, "c"); !errors.Is(err, impl.ErrPendingReplay) {
		t.Fatalf("predict during replay error = %v, want ErrPendingReplay", err)
	}
	if a.LastPredicted() != 2 {
		t.Fatalf("last predicted = %d, want 2", a.LastPredicted())
	}
}

func TestConfirmOverBudgetStalls(t *testing.T) {
	a := newArbiter(2, 8)
	for f := 1; f <= 5; f++ {
		mustPredict(t, a, f, string(rune('a'+f-1)))
	}
	res, err := a.Confirm(2, mustFrame(t, a, 2).Checksum)
	if err != nil {
		t.Fatalf("Confirm(2) failed: %v", err)
	}
	if res.Depth != 3 || res.WithinBudget {
		t.Fatalf("confirm depth/budget = %d/%v, want 3/false", res.Depth, res.WithinBudget)
	}
	stall, ok := a.Stall()
	if !ok || stall.Depth != 3 || stall.Budget != 2 {
		t.Fatalf("stall = %+v/%v, want depth 3 budget 2", stall, ok)
	}
	if _, err := a.Resimulate(3, "c"); !errors.Is(err, impl.ErrStalled) {
		t.Fatalf("resimulate while stalled error = %v, want ErrStalled", err)
	}
	if _, err := a.Predict(6, "f"); !errors.Is(err, impl.ErrStalled) {
		t.Fatalf("predict while stalled error = %v, want ErrStalled", err)
	}
	if used, limit := a.DepthBudget(); used != 3 || limit != 2 {
		t.Fatalf("DepthBudget() = %d/%d, want 3/2", used, limit)
	}
}

func TestStallClearsWhenAuthorityCatchesUp(t *testing.T) {
	a := newArbiter(2, 8)
	for f := 1; f <= 5; f++ {
		mustPredict(t, a, f, string(rune('a'+f-1)))
	}
	if _, err := a.Confirm(2, mustFrame(t, a, 2).Checksum); err != nil {
		t.Fatalf("Confirm(2) failed: %v", err)
	}
	res, err := a.Confirm(4, mustFrame(t, a, 4).Checksum)
	if err != nil {
		t.Fatalf("Confirm(4) failed: %v", err)
	}
	if !res.WithinBudget || res.Depth != 1 {
		t.Fatalf("confirm depth/budget = %d/%v, want 1/true", res.Depth, res.WithinBudget)
	}
	if _, ok := a.Stall(); ok {
		t.Fatalf("stall still reported after authority caught up")
	}
	if !equalFrames(a.PendingFrames(), []int{5}) {
		t.Fatalf("pending = %v, want [5]", a.PendingFrames())
	}
	rec, err := a.Resimulate(5, "e")
	if err != nil || rec.State != impl.FrameReplayed {
		t.Fatalf("Resimulate(5) = %+v/%v, want replayed", rec, err)
	}
}

func TestRollbackToConfirmedCheckpoint(t *testing.T) {
	a := newArbiter(4, 8)
	for f := 1; f <= 4; f++ {
		mustPredict(t, a, f, string(rune('a'+f-1)))
	}
	if _, err := a.Confirm(4, mustFrame(t, a, 4).Checksum); err != nil {
		t.Fatalf("Confirm(4) failed: %v", err)
	}
	res, err := a.RollbackTo(2)
	if err != nil {
		t.Fatalf("RollbackTo(2) failed: %v", err)
	}
	if res.Base != 2 || !equalFrames(res.PendingFrames, []int{3, 4}) {
		t.Fatalf("rollback result = %+v, want base 2 pending [3 4]", res)
	}
	if got := mustFrame(t, a, 3); got.State != impl.FrameRollbackRequired {
		t.Fatalf("frame 3 state = %q, want rollback_required", got.State)
	}
	for _, f := range []int{3, 4} {
		if _, err := a.Resimulate(f, string(rune('a'+f-1))); err != nil {
			t.Fatalf("Resimulate(%d) failed: %v", f, err)
		}
	}
	if a.ReplayCount() != 2 {
		t.Fatalf("replay count = %d, want 2", a.ReplayCount())
	}
}

func TestRollbackTargetValidation(t *testing.T) {
	a := newArbiter(4, 8)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	mustPredict(t, a, 3, "c")
	if _, err := a.Confirm(3, mustFrame(t, a, 3).Checksum); err != nil {
		t.Fatalf("Confirm(3) failed: %v", err)
	}
	if _, err := a.RollbackTo(4); !errors.Is(err, impl.ErrRollbackBeyondConfirm) {
		t.Fatalf("rollback beyond confirm error = %v, want ErrRollbackBeyondConfirm", err)
	}
	if _, err := a.RollbackTo(0); !errors.Is(err, impl.ErrRollbackBeyondConfirm) {
		t.Fatalf("rollback to zero error = %v, want ErrRollbackBeyondConfirm", err)
	}

	other := newArbiter(4, 8)
	mustPredict(t, other, 1, "a")
	mustPredict(t, other, 2, "b")
	if _, err := other.Confirm(1, mustFrame(t, other, 1).Checksum); err != nil {
		t.Fatalf("Confirm(1) failed: %v", err)
	}
	if _, err := other.RollbackTo(1); !errors.Is(err, impl.ErrPendingReplay) {
		t.Fatalf("rollback with pending replay error = %v, want ErrPendingReplay", err)
	}
}

func TestConfirmValidation(t *testing.T) {
	a := newArbiter(4, 8)
	if _, err := a.Confirm(7, "checksum"); !errors.Is(err, impl.ErrFrameNotFound) {
		t.Fatalf("unknown frame error = %v, want ErrFrameNotFound", err)
	}
	mustPredict(t, a, 1, "a")
	rec1 := mustFrame(t, a, 1)
	if _, err := a.Confirm(1, rec1.Checksum); err != nil {
		t.Fatalf("Confirm(1) failed: %v", err)
	}
	if _, err := a.Confirm(1, rec1.Checksum); !errors.Is(err, impl.ErrStaleConfirm) {
		t.Fatalf("stale confirm error = %v, want ErrStaleConfirm", err)
	}
	if _, err := a.Confirm(2, "missing"); !errors.Is(err, impl.ErrFrameNotFound) {
		t.Fatalf("confirm unbuilt frame error = %v, want ErrFrameNotFound", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	a := newArbiter(4, 8)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	mustPredict(t, a, 3, "c")
	if _, err := a.Confirm(2, mustFrame(t, a, 2).Checksum); err != nil {
		t.Fatalf("Confirm(2) failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	b := newArbiter(1, 1)
	if err := b.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if b.LastPredicted() != 3 || b.LastConfirmed() != 2 {
		t.Fatalf("restored last predicted/confirmed = %d/%d, want 3/2", b.LastPredicted(), b.LastConfirmed())
	}
	if !equalFrames(b.PendingFrames(), []int{3}) {
		t.Fatalf("restored pending = %v, want [3]", b.PendingFrames())
	}
	if err := b.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if b.LastPredicted() != 3 || !equalFrames(b.PendingFrames(), []int{3}) {
		t.Fatalf("state changed after failed restore: predicted %d pending %v", b.LastPredicted(), b.PendingFrames())
	}
	if _, err := b.Resimulate(3, "c"); err != nil {
		t.Fatalf("Resimulate(3) after restore failed: %v", err)
	}
	if b.ReplayCount() != 1 {
		t.Fatalf("restored replay count = %d, want 1", b.ReplayCount())
	}
}

func TestConcurrentConfirmSingleWinner(t *testing.T) {
	a := newArbiter(4, 8)
	mustPredict(t, a, 1, "a")
	mustPredict(t, a, 2, "b")
	mustPredict(t, a, 3, "c")
	checksum := mustFrame(t, a, 1).Checksum

	const workers = 8
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Confirm(1, checksum)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	okCount := 0
	for err := range results {
		if err != nil {
			if !errors.Is(err, impl.ErrStaleConfirm) {
				t.Fatalf("concurrent confirm error = %v, want ErrStaleConfirm", err)
			}
			continue
		}
		okCount++
	}
	if okCount != 1 {
		t.Fatalf("accepted confirms = %d, want 1", okCount)
	}
	if a.LastConfirmed() != 1 {
		t.Fatalf("last confirmed = %d, want 1", a.LastConfirmed())
	}
	if !equalFrames(a.PendingFrames(), []int{2, 3}) {
		t.Fatalf("pending after concurrent confirm = %v, want [2 3]", a.PendingFrames())
	}
}
