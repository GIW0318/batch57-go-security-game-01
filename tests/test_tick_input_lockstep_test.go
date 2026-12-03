package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-01"
)

func newLockstep() *impl.TickInputLockstep {
	return impl.NewTickInputLockstep(impl.LockstepConfig{
		MaxPlayers:    4,
		MaxTicks:      64,
		MaxLateInputs: 4,
	})
}

func playerInput(frame uint64, playerID string, seq uint64, digest string) impl.PlayerInput {
	return impl.PlayerInput{Frame: frame, PlayerID: playerID, Seq: seq, Digest: digest}
}

func mustOpen(t *testing.T, l *impl.TickInputLockstep, frame uint64) impl.TickSlot {
	t.Helper()
	slot, err := l.OpenTick(frame)
	if err != nil {
		t.Fatalf("OpenTick(%d) failed: %v", frame, err)
	}
	return slot
}

func mustSubmit(t *testing.T, l *impl.TickInputLockstep, input impl.PlayerInput) impl.InputReceipt {
	t.Helper()
	receipt, err := l.SubmitInput(input)
	if err != nil {
		t.Fatalf("SubmitInput(%+v) failed: %v", input, err)
	}
	return receipt
}

func mustSeal(t *testing.T, l *impl.TickInputLockstep, frame uint64) impl.TickSlot {
	t.Helper()
	slot, err := l.SealTick(frame)
	if err != nil {
		t.Fatalf("SealTick(%d) failed: %v", frame, err)
	}
	return slot
}

func mustApply(t *testing.T, l *impl.TickInputLockstep, frame uint64) impl.TickResult {
	t.Helper()
	result, err := l.ApplySealed(frame)
	if err != nil {
		t.Fatalf("ApplySealed(%d) failed: %v", frame, err)
	}
	return result
}

func mustSlot(t *testing.T, l *impl.TickInputLockstep, frame uint64) impl.TickSlot {
	t.Helper()
	slot, ok := l.SlotOf(frame)
	if !ok {
		t.Fatalf("SlotOf(%d) not found", frame)
	}
	return slot
}

func TestOpenTickOrderAndDuplicates(t *testing.T) {
	l := newLockstep()
	if _, err := l.OpenTick(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("first frame 2 error = %v, want ErrFrameOrder", err)
	}
	slot := mustOpen(t, l, 1)
	if slot.Status != impl.SlotReceiving {
		t.Fatalf("opened slot status = %q, want receiving", slot.Status)
	}
	if _, err := l.OpenTick(1); !errors.Is(err, impl.ErrTickExists) {
		t.Fatalf("duplicate open error = %v, want ErrTickExists", err)
	}
	if _, err := l.OpenTick(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("skipped frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := l.OpenTick(2); err != nil {
		t.Fatalf("OpenTick(2) failed: %v", err)
	}
}

func TestSubmitInputValidation(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	if _, err := l.SubmitInput(playerInput(1, " ", 1, "d1")); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank player error = %v, want ErrInvalidInput", err)
	}
	if _, err := l.SubmitInput(playerInput(1, "p1", 1, "")); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank digest error = %v, want ErrInvalidInput", err)
	}
	if _, err := l.SubmitInput(playerInput(9, "p1", 1, "d1")); !errors.Is(err, impl.ErrTickNotFound) {
		t.Fatalf("unknown frame error = %v, want ErrTickNotFound", err)
	}
	receipt := mustSubmit(t, l, playerInput(1, "p1", 1, "d1"))
	if !receipt.Accepted || receipt.Late || receipt.Code != impl.CodeAccepted {
		t.Fatalf("accepted receipt = %+v, want accepted/accepted code", receipt)
	}
	if slot := mustSlot(t, l, 1); slot.AcceptedCount != 1 {
		t.Fatalf("accepted count = %d, want 1", slot.AcceptedCount)
	}
}

func TestDuplicateInputKeepsFirst(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	mustSubmit(t, l, playerInput(1, "p1", 1, "d-first"))
	second := mustSubmit(t, l, playerInput(1, "p1", 1, "d-second"))
	if second.Accepted || second.Code != impl.CodeDuplicate {
		t.Fatalf("duplicate receipt = %+v, want duplicate/not accepted", second)
	}
	if slot := mustSlot(t, l, 1); slot.AcceptedCount != 1 {
		t.Fatalf("accepted count after duplicate = %d, want 1", slot.AcceptedCount)
	}
	if late := l.PendingLate(1); len(late) != 0 {
		t.Fatalf("late buffer after duplicate = %+v, want empty", late)
	}
}

func TestSealEmptyTick(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	sealed := mustSeal(t, l, 1)
	if sealed.Status != impl.SlotSealed || sealed.AcceptedCount != 0 {
		t.Fatalf("sealed empty slot = %+v, want sealed with no inputs", sealed)
	}
	again := mustSeal(t, l, 1)
	if again.Status != impl.SlotSealed {
		t.Fatalf("second seal status = %q, want sealed", again.Status)
	}
	result := mustApply(t, l, 1)
	if result.Frame != 1 || result.AppliedCount != 1 || result.StateDigest == "" {
		t.Fatalf("empty tick result = %+v, want applied frame 1 with digest", result)
	}
}

func TestSealedTickBuffersLateInputs(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	mustSubmit(t, l, playerInput(1, "p1", 1, "d1"))
	mustSeal(t, l, 1)
	late := mustSubmit(t, l, playerInput(1, "p2", 1, "d2"))
	if late.Accepted || !late.Late || late.Code != impl.CodeLateBuffered {
		t.Fatalf("late receipt = %+v, want late_buffered/not accepted", late)
	}
	if slot := mustSlot(t, l, 1); slot.AcceptedCount != 1 || slot.LateCount != 1 {
		t.Fatalf("slot after late input = %+v, want accepted 1 late 1", slot)
	}
	mustApply(t, l, 1)
	afterApply := mustSubmit(t, l, playerInput(1, "p3", 1, "d3"))
	if !afterApply.Late || afterApply.Code != impl.CodeLateBuffered {
		t.Fatalf("post-apply late receipt = %+v, want late_buffered", afterApply)
	}
	if pending := l.PendingLate(1); len(pending) != 2 {
		t.Fatalf("late buffer = %+v, want two entries", pending)
	}
}

func TestApplyRequiresSealedAndOrder(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	mustSeal(t, l, 1)
	mustOpen(t, l, 2)
	mustSeal(t, l, 2)
	if _, err := l.ApplySealed(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("out of order apply error = %v, want ErrFrameOrder", err)
	}
	mustApply(t, l, 1)
	mustApply(t, l, 2)
	mustOpen(t, l, 3)
	if _, err := l.ApplySealed(3); !errors.Is(err, impl.ErrTickState) {
		t.Fatalf("apply receiving tick error = %v, want ErrTickState", err)
	}
}

func TestApplyDigestIsDeterministic(t *testing.T) {
	first := newLockstep()
	mustOpen(t, first, 1)
	mustSubmit(t, first, playerInput(1, "p2", 1, "d2"))
	mustSubmit(t, first, playerInput(1, "p1", 1, "d1"))
	mustSeal(t, first, 1)
	firstResult := mustApply(t, first, 1)

	second := newLockstep()
	mustOpen(t, second, 1)
	mustSubmit(t, second, playerInput(1, "p1", 1, "d1"))
	mustSubmit(t, second, playerInput(1, "p2", 1, "d2"))
	mustSeal(t, second, 1)
	secondResult := mustApply(t, second, 1)

	if firstResult.StateDigest == "" || firstResult.StateDigest != secondResult.StateDigest {
		t.Fatalf("digests = %q / %q, want equal non-empty", firstResult.StateDigest, secondResult.StateDigest)
	}
	if firstResult.StateDigest != first.Digest() {
		t.Fatalf("module digest = %q, want result digest %q", first.Digest(), firstResult.StateDigest)
	}
}

func TestReapplyKeepsDigest(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	mustSubmit(t, l, playerInput(1, "p1", 1, "d1"))
	mustSeal(t, l, 1)
	mustApply(t, l, 1)
	before := l.Digest()
	if _, err := l.ApplySealed(1); !errors.Is(err, impl.ErrTickApplied) {
		t.Fatalf("re-apply error = %v, want ErrTickApplied", err)
	}
	if after := l.Digest(); after != before {
		t.Fatalf("digest after re-apply = %q, want %q", after, before)
	}
	if frames := l.AppliedFrames(); len(frames) != 1 || frames[0] != 1 {
		t.Fatalf("applied frames = %v, want [1]", frames)
	}
}

func TestConcurrentSubmitSingleAccept(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	const workers = 24
	var wg sync.WaitGroup
	receipts := make(chan impl.InputReceipt, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			receipt, err := l.SubmitInput(playerInput(1, "p1", 1, "same-digest"))
			receipts <- receipt
			errs <- err
		}()
	}
	wg.Wait()
	close(receipts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitInput failed: %v", err)
		}
	}
	accepted := 0
	for receipt := range receipts {
		if receipt.Accepted {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted submissions = %d, want exactly 1", accepted)
	}
	if slot := mustSlot(t, l, 1); slot.AcceptedCount != 1 {
		t.Fatalf("accepted count after race = %d, want 1", slot.AcceptedCount)
	}
}

func TestPlayerLimitPerTick(t *testing.T) {
	l := impl.NewTickInputLockstep(impl.LockstepConfig{MaxPlayers: 2, MaxTicks: 8, MaxLateInputs: 2})
	mustOpen(t, l, 1)
	mustSubmit(t, l, playerInput(1, "p1", 1, "d1"))
	mustSubmit(t, l, playerInput(1, "p2", 1, "d2"))
	if _, err := l.SubmitInput(playerInput(1, "p3", 1, "d3")); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("third player error = %v, want ErrPlayerLimit", err)
	}
	if slot := mustSlot(t, l, 1); slot.AcceptedCount != 2 {
		t.Fatalf("accepted count at player limit = %d, want 2", slot.AcceptedCount)
	}
}

func TestLateBufferSortedAndCapped(t *testing.T) {
	l := impl.NewTickInputLockstep(impl.LockstepConfig{MaxPlayers: 8, MaxTicks: 8, MaxLateInputs: 2})
	mustOpen(t, l, 1)
	mustSeal(t, l, 1)
	if receipt := mustSubmit(t, l, playerInput(1, "p1", 5, "d5")); receipt.Code != impl.CodeLateBuffered {
		t.Fatalf("first late receipt = %+v, want late_buffered", receipt)
	}
	if receipt := mustSubmit(t, l, playerInput(1, "p2", 3, "d3")); receipt.Code != impl.CodeLateBuffered {
		t.Fatalf("second late receipt = %+v, want late_buffered", receipt)
	}
	dropped := mustSubmit(t, l, playerInput(1, "p3", 4, "d4"))
	if dropped.Code != impl.CodeLateDropped || !dropped.Late {
		t.Fatalf("over cap receipt = %+v, want late_dropped", dropped)
	}
	pending := l.PendingLate(1)
	if len(pending) != 2 {
		t.Fatalf("late buffer = %+v, want two entries", pending)
	}
	if pending[0].Seq != 3 || pending[1].Seq != 5 {
		t.Fatalf("late order = %d,%d, want 3,5", pending[0].Seq, pending[1].Seq)
	}
}

func TestCheckpointDivergenceFreezes(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	mustSubmit(t, l, playerInput(1, "p1", 1, "accepted-digest"))
	mustSeal(t, l, 1)
	mustApply(t, l, 1)
	if receipt := mustSubmit(t, l, playerInput(1, "p1", 2, "other-digest")); !receipt.Late {
		t.Fatalf("late receipt = %+v, want late", receipt)
	}
	if got := l.DivergenceReport(); len(got) != 0 {
		t.Fatalf("divergences before checkpoint = %+v, want none", got)
	}
	cp, err := l.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	if !cp.Frozen || len(cp.Divergences) != 1 {
		t.Fatalf("checkpoint = frozen %v divergences %+v, want frozen with one divergence", cp.Frozen, cp.Divergences)
	}
	report := l.DivergenceReport()
	if len(report) != 1 || report[0].Frame != 1 || report[0].PlayerID != "p1" {
		t.Fatalf("divergence report = %+v, want frame 1 player p1", report)
	}
	if report[0].AcceptedDigest != "accepted-digest" || report[0].LateDigest != "other-digest" {
		t.Fatalf("divergence digests = %+v, want accepted and late digests", report[0])
	}
	mustOpen(t, l, 2)
	mustSeal(t, l, 2)
	if _, err := l.ApplySealed(2); !errors.Is(err, impl.ErrDiverged) {
		t.Fatalf("apply after divergence error = %v, want ErrDiverged", err)
	}
	again, err := l.Checkpoint()
	if err != nil {
		t.Fatalf("second Checkpoint failed: %v", err)
	}
	if len(again.Divergences) != 1 {
		t.Fatalf("second checkpoint divergences = %+v, want one", again.Divergences)
	}
}

func TestCheckpointRestoreKeepsProgress(t *testing.T) {
	source := newLockstep()
	mustOpen(t, source, 1)
	mustSubmit(t, source, playerInput(1, "p1", 1, "d1"))
	mustSeal(t, source, 1)
	mustApply(t, source, 1)
	mustOpen(t, source, 2)
	mustSubmit(t, source, playerInput(2, "p2", 1, "d2"))
	cp, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}

	restored := newLockstep()
	if err := restored.Restore(cp); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.ApplySealed(1); !errors.Is(err, impl.ErrTickApplied) {
		t.Fatalf("re-apply after restore error = %v, want ErrTickApplied", err)
	}
	mustSeal(t, restored, 2)
	mustApply(t, restored, 2)
	mustOpen(t, restored, 3)

	fresh := newLockstep()
	mustOpen(t, fresh, 1)
	mustSubmit(t, fresh, playerInput(1, "p1", 1, "d1"))
	mustSeal(t, fresh, 1)
	mustApply(t, fresh, 1)
	mustOpen(t, fresh, 2)
	mustSubmit(t, fresh, playerInput(2, "p2", 1, "d2"))
	mustSeal(t, fresh, 2)
	mustApply(t, fresh, 2)
	if restored.Digest() != fresh.Digest() {
		t.Fatalf("restored digest = %q, want %q", restored.Digest(), fresh.Digest())
	}
	if frames := restored.AppliedFrames(); len(frames) != 2 || frames[1] != 2 {
		t.Fatalf("restored applied frames = %v, want [1 2]", frames)
	}
}

func TestRestoreRejectsBadCheckpoint(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	mustSubmit(t, l, playerInput(1, "p1", 1, "d1"))
	mustSeal(t, l, 1)
	mustApply(t, l, 1)
	before := l.Digest()
	if err := l.Restore(impl.Checkpoint{}); !errors.Is(err, impl.ErrBadCheckpoint) {
		t.Fatalf("zero checkpoint error = %v, want ErrBadCheckpoint", err)
	}
	inconsistent := impl.Checkpoint{Version: 1, AppliedFrame: 3, AppliedCount: 2, OpenedFrame: 3, StateDigest: "x"}
	if err := l.Restore(inconsistent); !errors.Is(err, impl.ErrBadCheckpoint) {
		t.Fatalf("inconsistent checkpoint error = %v, want ErrBadCheckpoint", err)
	}
	if after := l.Digest(); after != before {
		t.Fatalf("digest after bad restore = %q, want %q", after, before)
	}
	if slot := mustSlot(t, l, 1); slot.Status != impl.SlotApplied {
		t.Fatalf("slot after bad restore = %q, want applied", slot.Status)
	}
}

func TestDigestIgnoresLateInputs(t *testing.T) {
	l := newLockstep()
	mustOpen(t, l, 1)
	mustSubmit(t, l, playerInput(1, "p1", 1, "d1"))
	mustSeal(t, l, 1)
	result := mustApply(t, l, 1)
	mustSubmit(t, l, playerInput(1, "p1", 2, "changed"))
	mustSubmit(t, l, playerInput(1, "p2", 1, "extra"))
	if got := l.Digest(); got != result.StateDigest {
		t.Fatalf("digest after late inputs = %q, want %q", got, result.StateDigest)
	}
	if slot := mustSlot(t, l, 1); slot.AcceptedCount != 1 {
		t.Fatalf("accepted count after late inputs = %d, want 1", slot.AcceptedCount)
	}
	if frames := l.AppliedFrames(); len(frames) != 1 {
		t.Fatalf("applied frames = %v, want one frame", frames)
	}
}
