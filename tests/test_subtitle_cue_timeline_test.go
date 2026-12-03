package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-08"
)

func newTimeline() *impl.SubtitleCueTimeline {
	return impl.NewSubtitleCueTimeline(impl.TimelineConfig{
		TicksPerChar:  2,
		MinDwellTicks: 2,
		MaxTracks:     3,
	})
}

func addCue(t *testing.T, tl *impl.SubtitleCueTimeline, cueID string, track int, start, end uint64, priority int, text string) impl.Cue {
	t.Helper()
	cue, err := tl.AddCue(cueID, track, start, end, priority, text)
	if err != nil {
		t.Fatalf("AddCue(%q, %d, %d, %d, %d, %q) failed: %v", cueID, track, start, end, priority, text, err)
	}
	return cue
}

func resolveTimeline(t *testing.T, tl *impl.SubtitleCueTimeline) []impl.ResolvedCue {
	t.Helper()
	cues, err := tl.Resolve()
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	return cues
}

func TestAddCueValidation(t *testing.T) {
	tl := newTimeline()
	if _, err := tl.AddCue("  ", 0, 0, 10, 0, "a"); !errors.Is(err, impl.ErrInvalidCue) {
		t.Fatalf("blank cue error = %v, want ErrInvalidCue", err)
	}
	if _, err := tl.AddCue("c-1", -1, 0, 10, 0, "a"); !errors.Is(err, impl.ErrInvalidTrack) {
		t.Fatalf("negative track error = %v, want ErrInvalidTrack", err)
	}
	if _, err := tl.AddCue("c-1", 3, 0, 10, 0, "a"); !errors.Is(err, impl.ErrInvalidTrack) {
		t.Fatalf("track over limit error = %v, want ErrInvalidTrack", err)
	}
	if _, err := tl.AddCue("c-1", 0, 20, 10, 0, "a"); !errors.Is(err, impl.ErrInvalidCue) {
		t.Fatalf("inverted span error = %v, want ErrInvalidCue", err)
	}
	cue := addCue(t, tl, "c-1", 0, 5, 5, 3, "a")
	if cue.State != impl.CueDraft || cue.Priority != 3 || cue.Text != "a" {
		t.Fatalf("draft cue = %+v, want draft with priority 3", cue)
	}
	if _, err := tl.AddCue("c-1", 0, 0, 10, 0, "b"); !errors.Is(err, impl.ErrCueExists) {
		t.Fatalf("duplicate cue error = %v, want ErrCueExists", err)
	}
}

func TestCueOfAndConfig(t *testing.T) {
	tl := newTimeline()
	if got := tl.Config(); got.MaxTracks != 3 || got.TicksPerChar != 2 || got.MinDwellTicks != 2 {
		t.Fatalf("config = %+v, want the construction limits", got)
	}
	if got := tl.Limits(); got.MaxPerTrack != 1 {
		t.Fatalf("default limits = %+v, want one per track", got)
	}
	if _, ok := tl.CueOf("c-x"); ok {
		t.Fatalf("CueOf(c-x) reported a cue")
	}
	addCue(t, tl, "c-1", 1, 10, 20, 0, "hello")
	cue, ok := tl.CueOf("c-1")
	if !ok || cue.Track != 1 || cue.StartTick != 10 || cue.EndTick != 20 {
		t.Fatalf("CueOf(c-1) = %+v, %v; want track 1 span 10..20", cue, ok)
	}
}

func TestSetOffsetRules(t *testing.T) {
	tl := newTimeline()
	if err := tl.SetOffset(-1); !errors.Is(err, impl.ErrInvalidOffset) {
		t.Fatalf("negative offset error = %v, want ErrInvalidOffset", err)
	}
	addCue(t, tl, "c-1", 0, 10, 20, 0, "ab")
	if err := tl.SetOffset(5); err != nil {
		t.Fatalf("SetOffset(5) failed: %v", err)
	}
	cues := resolveTimeline(t, tl)
	if len(cues) != 1 || cues[0].StartTick != 15 || cues[0].EndTick != 25 {
		t.Fatalf("resolved cues = %+v, want one span 15..25", cues)
	}
}

func TestMinDwellExtension(t *testing.T) {
	tl := newTimeline()
	addCue(t, tl, "c-1", 0, 10, 12, 0, "abcd")
	addCue(t, tl, "c-2", 1, 10, 11, 0, "a")
	cues := resolveTimeline(t, tl)
	if len(cues) != 2 {
		t.Fatalf("resolved cues = %+v, want two spans", cues)
	}
	byID := map[string]impl.ResolvedCue{}
	for _, cue := range cues {
		byID[cue.ID] = cue
	}
	if got := byID["c-1"]; got.StartTick != 10 || got.EndTick != 18 {
		t.Fatalf("long text span = %+v, want extended to 18", got)
	}
	if got := byID["c-2"]; got.StartTick != 10 || got.EndTick != 12 {
		t.Fatalf("short text span = %+v, want extended to the minimum dwell", got)
	}
}

func TestTrackLimitPushesCue(t *testing.T) {
	tl := newTimeline()
	if err := tl.SetLimits(impl.Limits{MaxPerTrack: 2}); err != nil {
		t.Fatalf("SetLimits failed: %v", err)
	}
	addCue(t, tl, "c-a", 0, 10, 20, 1, "aa")
	addCue(t, tl, "c-b", 0, 12, 22, 1, "aa")
	addCue(t, tl, "c-c", 0, 14, 24, 1, "aa")
	cues := resolveTimeline(t, tl)
	if len(cues) != 3 {
		t.Fatalf("resolved cues = %+v, want three spans", cues)
	}
	byID := map[string]impl.ResolvedCue{}
	for _, cue := range cues {
		byID[cue.ID] = cue
	}
	if got := byID["c-a"]; got.StartTick != 10 || got.EndTick != 20 {
		t.Fatalf("first span = %+v, want 10..20", got)
	}
	if got := byID["c-b"]; got.StartTick != 12 || got.EndTick != 22 {
		t.Fatalf("second span = %+v, want 12..22", got)
	}
	if got := byID["c-c"]; got.StartTick != 20 || got.EndTick != 30 {
		t.Fatalf("third span = %+v, want pushed to 20..30", got)
	}
}

func TestPriorityTruncatesLowerCue(t *testing.T) {
	tl := newTimeline()
	if err := tl.SetLimits(impl.Limits{MaxPerTrack: 2}); err != nil {
		t.Fatalf("SetLimits failed: %v", err)
	}
	addCue(t, tl, "c-low", 0, 10, 20, 1, "a")
	addCue(t, tl, "c-high", 0, 12, 18, 9, "a")
	cues := resolveTimeline(t, tl)
	if len(cues) != 2 {
		t.Fatalf("resolved cues = %+v, want two spans", cues)
	}
	byID := map[string]impl.ResolvedCue{}
	for _, cue := range cues {
		byID[cue.ID] = cue
	}
	if got := byID["c-low"]; got.StartTick != 10 || got.EndTick != 12 {
		t.Fatalf("low priority span = %+v, want truncated at 12", got)
	}
	if got := byID["c-high"]; got.StartTick != 12 || got.EndTick != 18 {
		t.Fatalf("high priority span = %+v, want 12..18", got)
	}
}

func TestTruncatedCueDroppedWhenBelowDwell(t *testing.T) {
	tl := newTimeline()
	if err := tl.SetLimits(impl.Limits{MaxPerTrack: 2}); err != nil {
		t.Fatalf("SetLimits failed: %v", err)
	}
	addCue(t, tl, "c-long", 0, 10, 20, 1, "aaaa")
	addCue(t, tl, "c-high", 0, 12, 18, 9, "a")
	cues := resolveTimeline(t, tl)
	if len(cues) != 1 || cues[0].ID != "c-high" {
		t.Fatalf("resolved cues = %+v, want only the high priority span", cues)
	}
	decision, ok := tl.Explain("c-long")
	if !ok || decision.State != impl.CueDropped {
		t.Fatalf("dropped decision = %+v, %v; want dropped", decision, ok)
	}
	if decision.Reason != impl.ReasonMinDwell {
		t.Fatalf("drop reason = %q, want %q", decision.Reason, impl.ReasonMinDwell)
	}
}

func TestMergeAdjacentSameText(t *testing.T) {
	tl := newTimeline()
	addCue(t, tl, "c-1", 0, 10, 20, 0, "hello")
	addCue(t, tl, "c-2", 0, 20, 30, 0, "hello")
	addCue(t, tl, "c-3", 1, 10, 15, 0, "x")
	addCue(t, tl, "c-4", 1, 20, 25, 0, "x")
	cues := resolveTimeline(t, tl)
	if len(cues) != 3 {
		t.Fatalf("resolved cues = %+v, want the merged span plus two separated spans", cues)
	}
	merged, ok := tl.Explain("c-2")
	if !ok || merged.State != impl.CueMerged || merged.MergedInto != "c-1" {
		t.Fatalf("merged decision = %+v, %v; want merged into c-1", merged, ok)
	}
	if got, ok := tl.CueOf("c-2"); !ok || got.State != impl.CueMerged {
		t.Fatalf("merged cue = %+v, %v; want merged state", got, ok)
	}
	if cues[0].ID != "c-1" || cues[0].StartTick != 10 || cues[0].EndTick != 30 {
		t.Fatalf("first span = %+v, want the merged 10..30 span", cues[0])
	}
}

func TestBreakpointSplit(t *testing.T) {
	tl := newTimeline()
	if err := tl.SetBreakpoints([]uint64{20, 20}); err != nil {
		t.Fatalf("SetBreakpoints failed: %v", err)
	}
	addCue(t, tl, "c-1", 0, 10, 25, 0, "a")
	cues := resolveTimeline(t, tl)
	if len(cues) != 2 {
		t.Fatalf("resolved cues = %+v, want two pieces at the breakpoint", cues)
	}
	if cues[0].ID != "c-1" || cues[0].StartTick != 10 || cues[0].EndTick != 20 {
		t.Fatalf("first piece = %+v, want c-1 10..20", cues[0])
	}
	if cues[1].ID != "c-1#2" || cues[1].StartTick != 20 || cues[1].EndTick != 25 {
		t.Fatalf("second piece = %+v, want c-1#2 20..25", cues[1])
	}
}

func TestAtTickRequiresPublish(t *testing.T) {
	tl := newTimeline()
	addCue(t, tl, "c-1", 0, 10, 20, 0, "a")
	if _, err := tl.AtTick(15); !errors.Is(err, impl.ErrNotPublished) {
		t.Fatalf("query before publish error = %v, want ErrNotPublished", err)
	}
	if _, err := tl.Publish(); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	visible, err := tl.AtTick(15)
	if err != nil {
		t.Fatalf("AtTick(15) failed: %v", err)
	}
	if len(visible) != 1 || visible[0].ID != "c-1" {
		t.Fatalf("visible cues at 15 = %+v, want c-1", visible)
	}
	for _, tick := range []uint64{9, 20, 100} {
		got, err := tl.AtTick(tick)
		if err != nil {
			t.Fatalf("AtTick(%d) failed: %v", tick, err)
		}
		if len(got) != 0 {
			t.Fatalf("visible cues at %d = %+v, want none", tick, got)
		}
	}
}

func TestPublishIsIdempotentAndFreezes(t *testing.T) {
	tl := newTimeline()
	addCue(t, tl, "c-1", 0, 10, 20, 0, "a")
	first, err := tl.Publish()
	if err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	second, err := tl.Publish()
	if err != nil {
		t.Fatalf("second Publish failed: %v", err)
	}
	if len(first) != len(second) || len(first) != 1 {
		t.Fatalf("published spans = %d then %d, want one stable span", len(first), len(second))
	}
	if _, err := tl.AddCue("c-2", 0, 30, 40, 0, "b"); !errors.Is(err, impl.ErrPublished) {
		t.Fatalf("add after publish error = %v, want ErrPublished", err)
	}
	if err := tl.SetOffset(3); !errors.Is(err, impl.ErrPublished) {
		t.Fatalf("offset after publish error = %v, want ErrPublished", err)
	}
	if err := tl.SetBreakpoints([]uint64{5}); !errors.Is(err, impl.ErrPublished) {
		t.Fatalf("breakpoints after publish error = %v, want ErrPublished", err)
	}
	if err := tl.SetLimits(impl.Limits{MaxPerTrack: 3}); !errors.Is(err, impl.ErrPublished) {
		t.Fatalf("limits after publish error = %v, want ErrPublished", err)
	}
	if err := tl.SetLimits(impl.Limits{MaxPerTrack: 0}); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("invalid limits error = %v, want ErrInvalidLimits", err)
	}
}

func TestAtTickOrdering(t *testing.T) {
	tl := newTimeline()
	if err := tl.SetLimits(impl.Limits{MaxPerTrack: 2}); err != nil {
		t.Fatalf("SetLimits failed: %v", err)
	}
	addCue(t, tl, "c-1", 0, 10, 20, 0, "a")
	addCue(t, tl, "c-3", 0, 12, 18, 0, "b")
	addCue(t, tl, "c-2", 1, 11, 19, 0, "c")
	if _, err := tl.Publish(); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	visible, err := tl.AtTick(15)
	if err != nil {
		t.Fatalf("AtTick(15) failed: %v", err)
	}
	if len(visible) != 3 {
		t.Fatalf("visible cues = %+v, want three", visible)
	}
	if visible[0].ID != "c-1" || visible[1].ID != "c-3" || visible[2].ID != "c-2" {
		t.Fatalf("visible order = %v, want c-1, c-3, c-2", []string{visible[0].ID, visible[1].ID, visible[2].ID})
	}
}

func TestResolveIsDeterministic(t *testing.T) {
	tl := newTimeline()
	addCue(t, tl, "c-b", 1, 12, 22, 0, "abc")
	addCue(t, tl, "c-a", 0, 10, 20, 0, "abcd")
	addCue(t, tl, "c-c", 0, 25, 35, 0, "ab")
	first := resolveTimeline(t, tl)
	second := resolveTimeline(t, tl)
	if len(first) != 3 || len(second) != 3 {
		t.Fatalf("resolved counts = %d and %d, want 3", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("resolve is not deterministic at %d: %+v vs %+v", i, first[i], second[i])
		}
	}
	if first[0].ID != "c-a" || first[1].ID != "c-b" || first[2].ID != "c-c" {
		t.Fatalf("resolve order = %v, want c-a, c-b, c-c by start tick", []string{first[0].ID, first[1].ID, first[2].ID})
	}
	for _, cue := range first {
		if cue.ID == "" || cue.EndTick <= cue.StartTick {
			t.Fatalf("invalid resolved span: %+v", cue)
		}
	}
}

func TestConcurrentAddCue(t *testing.T) {
	tl := newTimeline()
	if err := tl.SetLimits(impl.Limits{MaxPerTrack: 10}); err != nil {
		t.Fatalf("SetLimits failed: %v", err)
	}
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := tl.AddCue(
				cueIDFor(index),
				0,
				uint64(index)*10,
				uint64(index)*10+5,
				0,
				"a",
			)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AddCue failed: %v", err)
		}
	}
	for i := 0; i < workers; i++ {
		if _, ok := tl.CueOf(cueIDFor(i)); !ok {
			t.Fatalf("cue %q was lost", cueIDFor(i))
		}
	}
	cues := resolveTimeline(t, tl)
	if len(cues) != workers {
		t.Fatalf("resolved cues = %d, want %d", len(cues), workers)
	}
}

func cueIDFor(index int) string {
	return "c-" + string(rune('a'+index))
}

func TestSnapshotRestore(t *testing.T) {
	tl := newTimeline()
	addCue(t, tl, "c-1", 0, 10, 20, 0, "hello")
	addCue(t, tl, "c-2", 1, 30, 40, 0, "world")
	if err := tl.SetLimits(impl.Limits{MaxPerTrack: 2}); err != nil {
		t.Fatalf("SetLimits failed: %v", err)
	}
	if _, err := tl.Publish(); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	data, err := tl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSubtitleCueTimeline(impl.TimelineConfig{TicksPerChar: 1, MinDwellTicks: 1, MaxTracks: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got.MaxTracks != 3 || got.TicksPerChar != 2 {
		t.Fatalf("restored config = %+v, want the snapshot limits", got)
	}
	if got := restored.Limits(); got.MaxPerTrack != 2 {
		t.Fatalf("restored limits = %+v, want two per track", got)
	}
	visible, err := restored.AtTick(15)
	if err != nil {
		t.Fatalf("AtTick after restore failed: %v", err)
	}
	if len(visible) != 1 || visible[0].ID != "c-1" {
		t.Fatalf("visible cues after restore = %+v, want c-1", visible)
	}
	decision, ok := restored.Explain("c-1")
	if !ok || decision.State != impl.CueScheduled {
		t.Fatalf("restored decision = %+v, %v; want scheduled", decision, ok)
	}
	if err := restored.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if visible, err := restored.AtTick(15); err != nil || len(visible) != 1 {
		t.Fatalf("timeline after bad restore = %+v, %v; want the published span kept", visible, err)
	}
}
