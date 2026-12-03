package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-dev-06"
)

func newRing() *impl.ReplayInputRing {
	return impl.NewReplayInputRing(impl.RingConfig{
		RingLimit:       8,
		MaxReorderTicks: 5,
		MaxPlayers:      4,
		MaxPayloadBytes: 16,
	})
}

func newRingWith(cfg impl.RingConfig) *impl.ReplayInputRing {
	return impl.NewReplayInputRing(cfg)
}

func pushInput(t *testing.T, r *impl.ReplayInputRing, player string, tick int64, seq int, payload string) impl.PushResult {
	t.Helper()
	result, err := r.PushInput(impl.ReplayInput{PlayerID: player, Tick: tick, Seq: seq, Payload: payload})
	if err != nil {
		t.Fatalf("PushInput(%s, %d, %d) failed: %v", player, tick, seq, err)
	}
	return result
}

func advanceRing(t *testing.T, r *impl.ReplayInputRing, player string, upto int64) impl.WatermarkUpdate {
	t.Helper()
	update, err := r.Advance(player, upto)
	if err != nil {
		t.Fatalf("Advance(%s, %d) failed: %v", player, upto, err)
	}
	return update
}

func requireWatermark(t *testing.T, r *impl.ReplayInputRing, player string) int64 {
	t.Helper()
	watermark, ok := r.WatermarkOf(player)
	if !ok {
		t.Fatalf("WatermarkOf(%q) not found", player)
	}
	return watermark
}

func TestPushInputValidation(t *testing.T) {
	r := newRing()
	if _, err := r.PushInput(impl.ReplayInput{PlayerID: "", Tick: 1, Seq: 1, Payload: "a"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank player error = %v, want ErrInvalidInput", err)
	}
	if _, err := r.PushInput(impl.ReplayInput{PlayerID: "p1", Tick: 0, Seq: 1, Payload: "a"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero tick error = %v, want ErrInvalidInput", err)
	}
	if _, err := r.PushInput(impl.ReplayInput{PlayerID: "p1", Tick: 1, Seq: 0, Payload: "a"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidInput", err)
	}
	if _, err := r.PushInput(impl.ReplayInput{PlayerID: "p1", Tick: 1, Seq: 1, Payload: "0123456789abcdefg"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("oversized payload error = %v, want ErrInvalidInput", err)
	}
}

func TestPushInputBuffers(t *testing.T) {
	r := newRing()
	result := pushInput(t, r, "p1", 1, 1, "a")
	if result.Status != impl.InputBuffered {
		t.Fatalf("push status = %q, want buffered", result.Status)
	}
	if result.Watermark != 0 {
		t.Fatalf("push watermark = %d, want 0", result.Watermark)
	}
	if watermark := requireWatermark(t, r, "p1"); watermark != 0 {
		t.Fatalf("player watermark = %d, want 0", watermark)
	}
	buffered := r.BufferedInputs("p1")
	if len(buffered) != 1 || buffered[0].Tick != 1 || buffered[0].Seq != 1 {
		t.Fatalf("buffered inputs = %+v, want one at tick 1 seq 1", buffered)
	}
	if stats := r.Stats(); stats.Buffered != 1 || stats.Applied != 0 || stats.Players != 1 {
		t.Fatalf("stats = %+v, want 1 buffered and 1 player", stats)
	}
}

func TestDuplicateAppliedPushIsIdempotent(t *testing.T) {
	r := newRing()
	pushInput(t, r, "p1", 1, 1, "a")
	update := advanceRing(t, r, "p1", 1)
	if update.Watermark != 1 || len(update.Applied) != 1 {
		t.Fatalf("advance = %+v, want watermark 1 with one applied input", update)
	}

	duplicate := pushInput(t, r, "p1", 1, 1, "a")
	if duplicate.Status != impl.InputApplied {
		t.Fatalf("duplicate status = %q, want applied", duplicate.Status)
	}
	if duplicate.Input.Payload != "a" {
		t.Fatalf("duplicate payload = %q, want a", duplicate.Input.Payload)
	}
	if applied := r.AppliedInputs("p1"); len(applied) != 1 {
		t.Fatalf("applied inputs = %d, want 1", len(applied))
	}
	if stats := r.Stats(); stats.Applied != 1 || stats.Buffered != 0 {
		t.Fatalf("stats = %+v, want 1 applied and 0 buffered", stats)
	}
	if watermark := requireWatermark(t, r, "p1"); watermark != 1 {
		t.Fatalf("watermark after duplicate = %d, want 1", watermark)
	}
}

func TestDuplicateBufferedPushIsIdempotent(t *testing.T) {
	r := newRing()
	first := pushInput(t, r, "p1", 2, 1, "a")
	if first.Status != impl.InputBuffered {
		t.Fatalf("first status = %q, want buffered", first.Status)
	}
	second := pushInput(t, r, "p1", 2, 1, "a")
	if second.Status != impl.InputBuffered {
		t.Fatalf("second status = %q, want buffered", second.Status)
	}
	if buffered := r.BufferedInputs("p1"); len(buffered) != 1 {
		t.Fatalf("buffered inputs = %d, want 1", len(buffered))
	}
	if stats := r.Stats(); stats.Buffered != 1 {
		t.Fatalf("stats buffered = %d, want 1", stats.Buffered)
	}
}

func TestAdvanceAppliesContiguousTicks(t *testing.T) {
	r := newRing()
	pushInput(t, r, "p1", 1, 1, "a")
	pushInput(t, r, "p1", 2, 1, "b")
	pushInput(t, r, "p1", 3, 1, "c")

	update := advanceRing(t, r, "p1", 3)
	if update.Watermark != 3 {
		t.Fatalf("advanced watermark = %d, want 3", update.Watermark)
	}
	if update.Buffered != 0 {
		t.Fatalf("advanced buffered = %d, want 0", update.Buffered)
	}
	if len(update.Applied) != 3 {
		t.Fatalf("applied inputs = %d, want 3", len(update.Applied))
	}
	for index, input := range update.Applied {
		if input.Tick != int64(index+1) {
			t.Fatalf("applied order = %+v, want ascending ticks", update.Applied)
		}
	}
	if buffered := r.BufferedInputs("p1"); len(buffered) != 0 {
		t.Fatalf("buffered after advance = %d, want 0", len(buffered))
	}
}

func TestReorderInsideWindowAppliesInTickOrder(t *testing.T) {
	r := newRing()
	pushInput(t, r, "p1", 1, 1, "a")
	pushInput(t, r, "p1", 2, 1, "b")
	pushInput(t, r, "p1", 3, 1, "c")
	advanceRing(t, r, "p1", 3)

	pushInput(t, r, "p1", 5, 1, "late-five")
	pushInput(t, r, "p1", 4, 1, "late-four")

	update := advanceRing(t, r, "p1", 5)
	if update.Watermark != 5 {
		t.Fatalf("watermark = %d, want 5", update.Watermark)
	}
	if len(update.Applied) != 2 {
		t.Fatalf("applied inputs = %d, want 2", len(update.Applied))
	}
	if update.Applied[0].Tick != 4 || update.Applied[1].Tick != 5 {
		t.Fatalf("applied order = %+v, want tick 4 then 5", update.Applied)
	}
}

func TestAdvanceStopsAtFirstMissingTick(t *testing.T) {
	r := newRing()
	pushInput(t, r, "p1", 1, 1, "a")
	pushInput(t, r, "p1", 3, 1, "c")

	update := advanceRing(t, r, "p1", 3)
	if update.Watermark != 1 {
		t.Fatalf("watermark = %d, want 1", update.Watermark)
	}
	if len(update.Applied) != 1 || update.Applied[0].Tick != 1 {
		t.Fatalf("applied = %+v, want tick 1 only", update.Applied)
	}
	buffered := r.BufferedInputs("p1")
	if len(buffered) != 1 || buffered[0].Tick != 3 {
		t.Fatalf("buffered = %+v, want tick 3 kept", buffered)
	}
	if watermark := requireWatermark(t, r, "p1"); watermark != 1 {
		t.Fatalf("watermark query = %d, want 1", watermark)
	}
}

func TestLateInputRecordsGap(t *testing.T) {
	r := newRing()
	pushInput(t, r, "p1", 1, 1, "a")
	advanceRing(t, r, "p1", 1)

	result, err := r.PushInput(impl.ReplayInput{PlayerID: "p1", Tick: 1, Seq: 2, Payload: "b"})
	if !errors.Is(err, impl.ErrInputTooLate) {
		t.Fatalf("late input error = %v, want ErrInputTooLate", err)
	}
	if result.Status != impl.InputLate {
		t.Fatalf("late status = %q, want late", result.Status)
	}
	gaps := r.Gaps("p1")
	if len(gaps) != 1 || gaps[0].Tick != 1 || gaps[0].Reason != impl.GapLate {
		t.Fatalf("gaps = %+v, want one late gap at tick 1", gaps)
	}
	if watermark := requireWatermark(t, r, "p1"); watermark != 1 {
		t.Fatalf("watermark after late input = %d, want 1", watermark)
	}
}

func TestBeyondWindowRejected(t *testing.T) {
	r := newRingWith(impl.RingConfig{
		RingLimit:       8,
		MaxReorderTicks: 3,
		MaxPlayers:      4,
		MaxPayloadBytes: 16,
	})
	pushInput(t, r, "p1", 1, 1, "a")
	advanceRing(t, r, "p1", 1)

	result, err := r.PushInput(impl.ReplayInput{PlayerID: "p1", Tick: 5, Seq: 1, Payload: "far"})
	if !errors.Is(err, impl.ErrInputBeyondWindow) {
		t.Fatalf("beyond-window error = %v, want ErrInputBeyondWindow", err)
	}
	if result.Status != impl.InputBeyondWindow {
		t.Fatalf("beyond-window status = %q, want beyond_window", result.Status)
	}
	if buffered := r.BufferedInputs("p1"); len(buffered) != 0 {
		t.Fatalf("buffered = %d, want 0", len(buffered))
	}
	gaps := r.Gaps("p1")
	if len(gaps) != 1 || gaps[0].Reason != impl.GapBeyondWindow {
		t.Fatalf("gaps = %+v, want one beyond_window gap", gaps)
	}
	if watermark := requireWatermark(t, r, "p1"); watermark != 1 {
		t.Fatalf("watermark after rejection = %d, want 1", watermark)
	}
}

func TestRingLimitRejectsWithoutOverwrite(t *testing.T) {
	r := newRingWith(impl.RingConfig{
		RingLimit:       2,
		MaxReorderTicks: 5,
		MaxPlayers:      4,
		MaxPayloadBytes: 16,
	})
	pushInput(t, r, "p1", 2, 1, "b")
	pushInput(t, r, "p1", 3, 1, "c")

	result, err := r.PushInput(impl.ReplayInput{PlayerID: "p1", Tick: 4, Seq: 1, Payload: "d"})
	if !errors.Is(err, impl.ErrRingFull) {
		t.Fatalf("ring full error = %v, want ErrRingFull", err)
	}
	if result.Status != impl.InputRingFull {
		t.Fatalf("ring full status = %q, want ring_full", result.Status)
	}
	buffered := r.BufferedInputs("p1")
	if len(buffered) != 2 || buffered[0].Tick != 2 || buffered[1].Tick != 3 {
		t.Fatalf("buffered = %+v, want ticks 2 and 3 untouched", buffered)
	}
	gaps := r.Gaps("p1")
	if len(gaps) != 1 || gaps[0].Reason != impl.GapRingFull {
		t.Fatalf("gaps = %+v, want one ring_full gap", gaps)
	}
}

func TestPlayerLimit(t *testing.T) {
	r := newRingWith(impl.RingConfig{
		RingLimit:       8,
		MaxReorderTicks: 5,
		MaxPlayers:      2,
		MaxPayloadBytes: 16,
	})
	pushInput(t, r, "p1", 1, 1, "a")
	pushInput(t, r, "p2", 1, 1, "b")
	if _, err := r.PushInput(impl.ReplayInput{PlayerID: "p3", Tick: 1, Seq: 1, Payload: "c"}); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("third player error = %v, want ErrPlayerLimit", err)
	}
	if stats := r.Stats(); stats.Players != 2 {
		t.Fatalf("player count = %d, want 2", stats.Players)
	}
}

func TestAdvanceValidation(t *testing.T) {
	r := newRing()
	if _, err := r.Advance("ghost", 1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("unknown player error = %v, want ErrInvalidInput", err)
	}
	pushInput(t, r, "p1", 1, 1, "a")
	pushInput(t, r, "p1", 2, 1, "b")
	if _, err := r.Advance("p1", 0); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero target error = %v, want ErrInvalidInput", err)
	}
	advanceRing(t, r, "p1", 2)
	if _, err := r.Advance("p1", 1); !errors.Is(err, impl.ErrWatermarkRegression) {
		t.Fatalf("backwards advance error = %v, want ErrWatermarkRegression", err)
	}
}

func TestAdvanceOrdersSequencesInsideTick(t *testing.T) {
	r := newRing()
	pushInput(t, r, "p1", 1, 2, "b")
	pushInput(t, r, "p1", 1, 1, "a")
	pushInput(t, r, "p1", 1, 3, "c")

	update := advanceRing(t, r, "p1", 1)
	if len(update.Applied) != 3 {
		t.Fatalf("applied inputs = %d, want 3", len(update.Applied))
	}
	for index, input := range update.Applied {
		if input.Seq != index+1 {
			t.Fatalf("applied sequence order = %+v, want 1,2,3", update.Applied)
		}
	}
	applied, ok := r.LookupApplied("p1", 1, 1)
	if !ok || applied.Payload != "a" {
		t.Fatalf("LookupApplied = %+v, want payload a", applied)
	}
	stats, ok := r.PlayerStats("p1")
	if !ok {
		t.Fatalf("PlayerStats(p1) not found")
	}
	if stats.Watermark != 1 || stats.Applied != 3 || stats.Buffered != 0 {
		t.Fatalf("player stats = %+v, want watermark 1 and 3 applied", stats)
	}
}

func TestSnapshotRestoreKeepsWatermarkAndRing(t *testing.T) {
	r := newRing()
	pushInput(t, r, "p1", 1, 1, "a")
	pushInput(t, r, "p1", 2, 1, "b")
	advanceRing(t, r, "p1", 2)
	pushInput(t, r, "p1", 3, 1, "c")

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Snapshot returned no bytes")
	}

	restored := newRing()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if watermark := requireWatermark(t, restored, "p1"); watermark != 2 {
		t.Fatalf("restored watermark = %d, want 2", watermark)
	}
	if applied := restored.AppliedInputs("p1"); len(applied) != 2 {
		t.Fatalf("restored applied = %d, want 2", len(applied))
	}
	buffered := restored.BufferedInputs("p1")
	if len(buffered) != 1 || buffered[0].Tick != 3 {
		t.Fatalf("restored buffered = %+v, want tick 3", buffered)
	}
	duplicate := pushInput(t, restored, "p1", 3, 1, "c")
	if duplicate.Status != impl.InputBuffered {
		t.Fatalf("buffered duplicate status = %q, want buffered", duplicate.Status)
	}
	update := advanceRing(t, restored, "p1", 3)
	if update.Watermark != 3 || len(update.Applied) != 1 {
		t.Fatalf("restored advance = %+v, want tick 3 applied", update)
	}
	if stats := restored.Stats(); stats.Applied != 3 {
		t.Fatalf("restored applied count = %d, want 3", stats.Applied)
	}
}

func TestPlayersKeepIndependentWatermarks(t *testing.T) {
	r := newRing()
	pushInput(t, r, "p1", 1, 1, "a")
	pushInput(t, r, "p2", 2, 1, "b")

	update := advanceRing(t, r, "p1", 2)
	if update.Watermark != 1 {
		t.Fatalf("p1 watermark = %d, want 1", update.Watermark)
	}
	if watermark := requireWatermark(t, r, "p2"); watermark != 0 {
		t.Fatalf("p2 watermark = %d, want 0", watermark)
	}
	if buffered := r.BufferedInputs("p2"); len(buffered) != 1 {
		t.Fatalf("p2 buffered = %d, want 1", len(buffered))
	}
	if stats := r.Stats(); stats.Players != 2 || stats.Buffered != 1 || stats.Applied != 1 {
		t.Fatalf("stats = %+v, want 2 players, 1 buffered, 1 applied", stats)
	}
}
