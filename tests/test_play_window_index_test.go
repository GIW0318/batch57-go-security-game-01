package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-06"
)

func newWindowIndex() *impl.PlayWindowIndex {
	return impl.NewPlayWindowIndex(impl.WindowConfig{
		MaxSpans:       8,
		BackTicks:      5,
		AheadTicks:     5,
		MaxWindowTicks: 400,
	})
}

func addSpan(t *testing.T, w *impl.PlayWindowIndex, id string, start, end int64, breakPoint bool) impl.Span {
	t.Helper()
	span, err := w.Register(id, start, end, breakPoint)
	if err != nil {
		t.Fatalf("Register(%q, %d, %d) failed: %v", id, start, end, err)
	}
	return span
}

func advanceTo(t *testing.T, w *impl.PlayWindowIndex, tick int64) impl.Window {
	t.Helper()
	win, err := w.Advance(tick)
	if err != nil {
		t.Fatalf("Advance(%d) failed: %v", tick, err)
	}
	return win
}

func TestRegisterValidationAndConfig(t *testing.T) {
	w := newWindowIndex()
	cfg := w.Config()
	if cfg.MaxSpans != 8 || cfg.BackTicks != 5 || cfg.AheadTicks != 5 || cfg.MaxWindowTicks != 400 {
		t.Fatalf("Config() = %+v, want the constructed limits", cfg)
	}
	if _, err := w.Register("  ", 0, 10, false); !errors.Is(err, impl.ErrInvalidSpan) {
		t.Fatalf("blank identifier error = %v, want ErrInvalidSpan", err)
	}
	if _, err := w.Register("s-neg", -1, 10, false); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("negative start error = %v, want ErrInvalidRange", err)
	}
	if _, err := w.Register("s-rev", 10, 5, false); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("reversed range error = %v, want ErrInvalidRange", err)
	}
	span := addSpan(t, w, "s1", 0, 10, false)
	if span.ID != "s1" || span.StartTick != 0 || span.EndTick != 10 || span.SlidOut {
		t.Fatalf("registered span = %+v, want active 0..10", span)
	}
	if _, err := w.Register("s1", 20, 30, false); !errors.Is(err, impl.ErrSpanExists) {
		t.Fatalf("duplicate identifier error = %v, want ErrSpanExists", err)
	}
}

func TestRegisterRejectsOverlap(t *testing.T) {
	w := newWindowIndex()
	addSpan(t, w, "a", 0, 10, false)
	if _, err := w.Register("b", 5, 15, false); !errors.Is(err, impl.ErrSpanOverlap) {
		t.Fatalf("overlapping tail error = %v, want ErrSpanOverlap", err)
	}
	if _, err := w.Register("c", 2, 3, false); !errors.Is(err, impl.ErrSpanOverlap) {
		t.Fatalf("contained span error = %v, want ErrSpanOverlap", err)
	}
	if _, err := w.Register("d", 10, 20, false); err != nil {
		t.Fatalf("adjacent span must be accepted, got %v", err)
	}
}

func TestAdjacentSpansBoundaryLookup(t *testing.T) {
	w := newWindowIndex()
	addSpan(t, w, "first", 0, 10, false)
	addSpan(t, w, "second", 10, 20, false)
	advanceTo(t, w, 10)
	if got, ok := w.Lookup(0); !ok || got.ID != "first" {
		t.Fatalf("Lookup(0) = %+v, %v; want first", got, ok)
	}
	if got, ok := w.Lookup(9); !ok || got.ID != "first" {
		t.Fatalf("Lookup(9) = %+v, %v; want first", got, ok)
	}
	if got, ok := w.Lookup(10); !ok || got.ID != "second" {
		t.Fatalf("Lookup(10) = %+v, %v; want second", got, ok)
	}
	if got, ok := w.Lookup(19); !ok || got.ID != "second" {
		t.Fatalf("Lookup(19) = %+v, %v; want second", got, ok)
	}
	if _, ok := w.Lookup(20); ok {
		t.Fatalf("Lookup(20) must be empty for a half-open span")
	}
}

func TestLookupGapReturnsEmpty(t *testing.T) {
	w := newWindowIndex()
	addSpan(t, w, "left", 0, 10, false)
	addSpan(t, w, "right", 30, 40, false)
	advanceTo(t, w, 35)
	if _, ok := w.Lookup(15); ok {
		t.Fatalf("Lookup(15) inside a gap must be empty")
	}
	if _, ok := w.Lookup(20); ok {
		t.Fatalf("Lookup(20) inside a gap must be empty")
	}
	if got, ok := w.Lookup(35); !ok || got.ID != "right" {
		t.Fatalf("Lookup(35) = %+v, %v; want right", got, ok)
	}
}

func TestAdvanceMonotonic(t *testing.T) {
	w := newWindowIndex()
	win := advanceTo(t, w, 100)
	if win.CurrentTick != 100 || win.Gen != 1 {
		t.Fatalf("first window = %+v, want tick 100 generation 1", win)
	}
	if _, err := w.Advance(99); !errors.Is(err, impl.ErrTickBackwards) {
		t.Fatalf("backward advance error = %v, want ErrTickBackwards", err)
	}
	again := advanceTo(t, w, 100)
	if again.CurrentTick != 100 || again.Gen != 1 {
		t.Fatalf("same tick advance = %+v, want unchanged generation", again)
	}
}

func TestWindowRetentionAndSlideOut(t *testing.T) {
	w := newWindowIndex()
	addSpan(t, w, "old", 10, 20, false)
	addSpan(t, w, "near", 90, 100, false)
	addSpan(t, w, "ahead", 140, 150, false)
	win := advanceTo(t, w, 100)
	if win.CurrentTick != 100 || win.Retained != 1 {
		t.Fatalf("window = %+v, want tick 100 with one retained span", win)
	}
	if _, ok := w.Lookup(15); ok {
		t.Fatalf("slid out span must not be found")
	}
	if _, ok := w.Lookup(95); !ok {
		t.Fatalf("retained span must be found")
	}
	if _, ok := w.Lookup(145); ok {
		t.Fatalf("span outside the retained window must not be found")
	}
	advanceTo(t, w, 145)
	if _, ok := w.Lookup(95); ok {
		t.Fatalf("span behind the window must be slid out")
	}
	if _, ok := w.Lookup(145); !ok {
		t.Fatalf("span at the reached tick must be found")
	}
}

func TestTrimRemovesSlidSpans(t *testing.T) {
	w := newWindowIndex()
	addSpan(t, w, "a", 0, 10, false)
	addSpan(t, w, "b", 20, 30, false)
	advanceTo(t, w, 100)
	if removed := w.Trim(); removed != 2 {
		t.Fatalf("Trim() = %d, want 2", removed)
	}
	if _, ok := w.SpanOf("a"); ok {
		t.Fatalf("trimmed span must not stay registered")
	}
	if _, ok := w.Lookup(5); ok {
		t.Fatalf("trimmed span must not be found")
	}
	if removed := w.Trim(); removed != 0 {
		t.Fatalf("second Trim() = %d, want 0", removed)
	}
	if _, err := w.SetWindowSize(200, 200); err != nil {
		t.Fatalf("SetWindowSize(200, 200) failed: %v", err)
	}
	if _, ok := w.Lookup(5); ok {
		t.Fatalf("trimmed span must not come back after widening the window")
	}
}

func TestSetWindowSizeValidation(t *testing.T) {
	w := newWindowIndex()
	advanceTo(t, w, 100)
	if _, err := w.SetWindowSize(-1, 5); !errors.Is(err, impl.ErrWindowSize) {
		t.Fatalf("negative back range error = %v, want ErrWindowSize", err)
	}
	if _, err := w.SetWindowSize(5, -1); !errors.Is(err, impl.ErrWindowSize) {
		t.Fatalf("negative ahead range error = %v, want ErrWindowSize", err)
	}
	if _, err := w.SetWindowSize(300, 200); !errors.Is(err, impl.ErrWindowSize) {
		t.Fatalf("oversized window error = %v, want ErrWindowSize", err)
	}
	win, err := w.SetWindowSize(10, 20)
	if err != nil {
		t.Fatalf("SetWindowSize(10, 20) failed: %v", err)
	}
	if win.BackTicks != 10 || win.AheadTicks != 20 || win.FirstTick != 90 || win.LastTick != 120 || win.Gen != 2 {
		t.Fatalf("resized window = %+v, want 90..120 generation 2", win)
	}
}

func TestSpanLimit(t *testing.T) {
	w := impl.NewPlayWindowIndex(impl.WindowConfig{MaxSpans: 2, BackTicks: 1, AheadTicks: 1, MaxWindowTicks: 10})
	addSpan(t, w, "a", 0, 1, false)
	addSpan(t, w, "b", 10, 11, false)
	if _, err := w.Register("c", 20, 21, false); !errors.Is(err, impl.ErrSpanLimit) {
		t.Fatalf("span over limit error = %v, want ErrSpanLimit", err)
	}
}

func TestConcurrentRegisterSingleWinner(t *testing.T) {
	w := newWindowIndex()
	const workers = 16
	var group sync.WaitGroup
	success := make(chan struct{}, workers)
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := w.Register("same", 0, 10, false); err != nil {
				failures <- err
				return
			}
			success <- struct{}{}
		}()
	}
	group.Wait()
	close(success)
	close(failures)
	if len(success) != 1 {
		t.Fatalf("successful concurrent registrations = %d, want 1", len(success))
	}
	for err := range failures {
		if !errors.Is(err, impl.ErrSpanExists) {
			t.Fatalf("concurrent register error = %v, want ErrSpanExists", err)
		}
	}
}

func TestConcurrentAdvanceKeepsMonotonicTick(t *testing.T) {
	w := newWindowIndex()
	const workers = 20
	var group sync.WaitGroup
	errs := make(chan error, workers)
	for i := 1; i <= workers; i++ {
		tick := int64(i)
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := w.Advance(tick); err != nil {
				errs <- err
			}
		}()
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, impl.ErrTickBackwards) {
			t.Fatalf("concurrent advance error = %v, want nil or ErrTickBackwards", err)
		}
	}
	if got := w.Window().CurrentTick; got != workers {
		t.Fatalf("final current tick = %d, want %d", got, workers)
	}
}

func TestSpansSortedAndSpanOf(t *testing.T) {
	w := newWindowIndex()
	addSpan(t, w, "late", 200, 210, false)
	addSpan(t, w, "early", 0, 10, false)
	addSpan(t, w, "mid", 100, 110, false)
	list := w.Spans()
	if len(list) != 3 {
		t.Fatalf("Spans() length = %d, want 3", len(list))
	}
	if list[0].ID != "early" || list[1].ID != "mid" || list[2].ID != "late" {
		t.Fatalf("Spans() order = %v, want early mid late", []string{list[0].ID, list[1].ID, list[2].ID})
	}
	got, ok := w.SpanOf("mid")
	if !ok || got.StartTick != 100 || got.EndTick != 110 {
		t.Fatalf("SpanOf(mid) = %+v, %v; want 100..110", got, ok)
	}
	if _, ok := w.SpanOf("missing"); ok {
		t.Fatalf("SpanOf(missing) must not be found")
	}
}

func TestResetRewindsWindowOnly(t *testing.T) {
	w := newWindowIndex()
	addSpan(t, w, "old", 0, 10, false)
	advanceTo(t, w, 100)
	if _, ok := w.SpanOf("old"); !ok {
		t.Fatalf("span must stay registered before reset")
	}
	before := w.Window()
	reset := w.Reset()
	if reset.CurrentTick != 0 {
		t.Fatalf("reset window tick = %d, want 0", reset.CurrentTick)
	}
	if reset.Gen <= before.Gen {
		t.Fatalf("reset generation = %d, want greater than %d", reset.Gen, before.Gen)
	}
	if _, ok := w.Lookup(5); ok {
		t.Fatalf("slid out span must stay out after reset")
	}
	if _, err := w.Register("fresh", 0, 10, false); err != nil {
		t.Fatalf("registering over a trimmed-out span failed: %v", err)
	}
	if got, ok := w.Lookup(5); !ok || got.ID != "fresh" {
		t.Fatalf("Lookup(5) = %+v, %v; want fresh", got, ok)
	}
}

func TestSnapshotRestoreKeepsWindow(t *testing.T) {
	w := newWindowIndex()
	addSpan(t, w, "a", 0, 10, true)
	addSpan(t, w, "b", 20, 30, false)
	addSpan(t, w, "c", 95, 105, false)
	advanceTo(t, w, 100)
	data, err := w.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot() = %d bytes, %v; want data", len(data), err)
	}
	restored := newWindowIndex()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if got := restored.Window().CurrentTick; got != 100 {
		t.Fatalf("restored current tick = %d, want 100", got)
	}
	if _, ok := restored.Lookup(5); ok {
		t.Fatalf("slid out span must not be found after restore")
	}
	if got, ok := restored.Lookup(100); !ok || got.ID != "c" {
		t.Fatalf("Lookup(100) after restore = %+v, %v; want c", got, ok)
	}
	if err := restored.Restore([]byte("broken-payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.SpanOf("b"); !ok {
		t.Fatalf("state must stay unchanged after a corrupt restore")
	}
}

func TestWindowBoundsAndGeneration(t *testing.T) {
	w := newWindowIndex()
	win := advanceTo(t, w, 3)
	if win.FirstTick != 0 || win.LastTick != 8 || win.Gen != 1 || win.Retained != 0 {
		t.Fatalf("window = %+v, want 0..8 generation 1 with no retained span", win)
	}
	win = advanceTo(t, w, 4)
	if win.Gen != 2 {
		t.Fatalf("generation after second advance = %d, want 2", win.Gen)
	}
	win, err := w.SetWindowSize(2, 3)
	if err != nil {
		t.Fatalf("SetWindowSize(2, 3) failed: %v", err)
	}
	if win.FirstTick != 2 || win.LastTick != 7 || win.BackTicks != 2 || win.AheadTicks != 3 || win.Gen != 3 {
		t.Fatalf("resized window = %+v, want 2..7 generation 3", win)
	}
}
