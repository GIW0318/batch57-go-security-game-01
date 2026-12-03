package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-30"
)

func newWarden(t *testing.T, lag uint64, maxBuffered, maxMasked int) *impl.SpectatorLagWarden {
	t.Helper()
	return impl.NewSpectatorLagWarden(impl.SpectatorConfig{
		MaxBufferedFrames: maxBuffered,
		LagTicks:          lag,
		MaxMaskedEvents:   maxMasked,
	})
}

func ingestFrame(t *testing.T, w *impl.SpectatorLagWarden, frameNo uint64, events ...string) impl.IngestReport {
	t.Helper()
	report, err := w.IngestFrame(impl.Frame{FrameNo: frameNo, EventIDs: events})
	if err != nil {
		t.Fatalf("IngestFrame(%d) failed: %v", frameNo, err)
	}
	return report
}

func playFrame(t *testing.T, w *impl.SpectatorLagWarden, frameNo uint64) impl.PlayReport {
	t.Helper()
	report, err := w.PlayFrame(frameNo)
	if err != nil {
		t.Fatalf("PlayFrame(%d) failed: %v", frameNo, err)
	}
	return report
}

func maskEvent(t *testing.T, w *impl.SpectatorLagWarden, eventID string, frameNo uint64) impl.MaskReport {
	t.Helper()
	report, err := w.MaskEvent(impl.SensitiveEvent{EventID: eventID, FrameNo: frameNo, Kind: "kill"})
	if err != nil {
		t.Fatalf("MaskEvent(%q, %d) failed: %v", eventID, frameNo, err)
	}
	return report
}

func wardenState(t *testing.T, w *impl.SpectatorLagWarden) impl.WardenState {
	t.Helper()
	return w.StateOf()
}

func containsEvent(events []string, eventID string) bool {
	for _, event := range events {
		if event == eventID {
			return true
		}
	}
	return false
}

func TestIngestFrameValidatesOrderAndBuffer(t *testing.T) {
	w := newWarden(t, 1, 2, 4)
	first := ingestFrame(t, w, 1, "a")
	if first.FrameNo != 1 || first.Buffered != 1 {
		t.Fatalf("first ingest = %+v, want frame 1 buffered 1", first)
	}
	if _, err := w.IngestFrame(impl.Frame{FrameNo: 1, EventIDs: []string{"a"}}); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := w.IngestFrame(impl.Frame{FrameNo: 0}); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("old frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := w.IngestFrame(impl.Frame{FrameNo: 2, EventIDs: []string{" "}}); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("blank event error = %v, want ErrInvalidFrame", err)
	}
	if _, err := w.IngestFrame(impl.Frame{FrameNo: 2, EventIDs: []string{"b", "b"}}); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("duplicate event error = %v, want ErrInvalidFrame", err)
	}
	second := ingestFrame(t, w, 2, "b")
	if second.Buffered != 2 {
		t.Fatalf("second ingest = %+v, want buffered 2", second)
	}
	if _, err := w.IngestFrame(impl.Frame{FrameNo: 3}); !errors.Is(err, impl.ErrBufferFull) {
		t.Fatalf("over buffer error = %v, want ErrBufferFull", err)
	}
	if state := wardenState(t, w); state.LastIngested != 2 {
		t.Fatalf("last ingested = %d, want 2", state.LastIngested)
	}
}

func TestPlayFrameRequiresLagWindow(t *testing.T) {
	w := newWarden(t, 2, 8, 4)
	ingestFrame(t, w, 1, "n1")
	ingestFrame(t, w, 2, "n2")
	if _, err := w.PlayFrame(1); !errors.Is(err, impl.ErrLagWindowPending) {
		t.Fatalf("early play error = %v, want ErrLagWindowPending", err)
	}
	if state := wardenState(t, w); state.LastPlayed != 0 {
		t.Fatalf("last played after early play = %d, want 0", state.LastPlayed)
	}
	ingestFrame(t, w, 3)
	report := playFrame(t, w, 1)
	if report.FrameNo != 1 || len(report.Events) != 1 || report.Events[0] != "n1" {
		t.Fatalf("play report = %+v, want frame 1 with n1", report)
	}
	if state := wardenState(t, w); state.LastPlayed != 1 || state.State != impl.StatePlaying {
		t.Fatalf("state after play = %+v, want playing at frame 1", state)
	}
}

func TestPlayFrameIsSequential(t *testing.T) {
	w := newWarden(t, 0, 8, 4)
	ingestFrame(t, w, 1)
	ingestFrame(t, w, 2)
	ingestFrame(t, w, 4)
	if _, err := w.PlayFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("skip ahead error = %v, want ErrFrameOrder", err)
	}
	playFrame(t, w, 1)
	if _, err := w.PlayFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("replay error = %v, want ErrFrameOrder", err)
	}
	playFrame(t, w, 2)
	if _, err := w.PlayFrame(3); !errors.Is(err, impl.ErrFrameNotReady) {
		t.Fatalf("missing frame error = %v, want ErrFrameNotReady", err)
	}
	if _, err := w.PlayFrame(4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("gap play error = %v, want ErrFrameOrder", err)
	}
}

func TestMaskEventHidesUntilReleased(t *testing.T) {
	w := newWarden(t, 3, 8, 4)
	for frameNo := uint64(1); frameNo <= 6; frameNo++ {
		ingestFrame(t, w, frameNo, fmt.Sprintf("n%d", frameNo))
	}
	mask := maskEvent(t, w, "s2", 2)
	if mask.ReleaseFrame != 5 {
		t.Fatalf("mask release frame = %d, want 5", mask.ReleaseFrame)
	}
	playFrame(t, w, 1)
	playFrame(t, w, 2)
	visible, err := w.VisibleEvents(2)
	if err != nil {
		t.Fatalf("VisibleEvents(2) failed: %v", err)
	}
	if len(visible) != 1 || visible[0] != "n2" {
		t.Fatalf("visible before release = %v, want only n2", visible)
	}
	released, err := w.ReleaseMasked(3)
	if err != nil {
		t.Fatalf("ReleaseMasked(3) failed: %v", err)
	}
	if len(released) != 0 {
		t.Fatalf("released before window = %+v, want none", released)
	}
	released, err = w.ReleaseMasked(6)
	if err != nil {
		t.Fatalf("ReleaseMasked(6) failed: %v", err)
	}
	if len(released) != 1 || released[0].EventID != "s2" {
		t.Fatalf("released after window = %+v, want s2", released)
	}
	visible, err = w.VisibleEvents(2)
	if err != nil {
		t.Fatalf("VisibleEvents(2) after release failed: %v", err)
	}
	if len(visible) != 2 || !containsEvent(visible, "n2") || !containsEvent(visible, "s2") {
		t.Fatalf("visible after release = %v, want n2 and s2 visible", visible)
	}
}

func TestReleaseMaskedReleasesOnce(t *testing.T) {
	w := newWarden(t, 1, 8, 4)
	ingestFrame(t, w, 1)
	maskEvent(t, w, "s1", 1)
	released, err := w.ReleaseMasked(3)
	if err != nil {
		t.Fatalf("ReleaseMasked failed: %v", err)
	}
	if len(released) != 1 {
		t.Fatalf("released = %+v, want one event", released)
	}
	again, err := w.ReleaseMasked(3)
	if err != nil {
		t.Fatalf("second ReleaseMasked failed: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second release = %+v, want none", again)
	}
	state := wardenState(t, w)
	if state.ReleasedCount != 1 || state.PendingMasked != 0 {
		t.Fatalf("state after release = %+v, want one released and none pending", state)
	}
}

func TestReleaseMaskedOrder(t *testing.T) {
	w := newWarden(t, 1, 8, 8)
	ingestFrame(t, w, 1)
	ingestFrame(t, w, 2)
	maskEvent(t, w, "e1", 1)
	maskEvent(t, w, "e2", 2)
	maskEvent(t, w, "e3", 1)
	if _, err := w.MaskEvent(impl.SensitiveEvent{EventID: "e1", FrameNo: 1}); !errors.Is(err, impl.ErrEventExists) {
		t.Fatalf("duplicate mask error = %v, want ErrEventExists", err)
	}
	released, err := w.ReleaseMasked(10)
	if err != nil {
		t.Fatalf("ReleaseMasked failed: %v", err)
	}
	if len(released) != 3 {
		t.Fatalf("released = %+v, want three events", released)
	}
	want := []string{"e1", "e3", "e2"}
	for i, id := range want {
		if released[i].EventID != id {
			t.Fatalf("release order = %v, want %v", []string{released[0].EventID, released[1].EventID, released[2].EventID}, want)
		}
	}
}

func TestCatchUpPlaysInOrder(t *testing.T) {
	w := newWarden(t, 1, 8, 4)
	for frameNo := uint64(1); frameNo <= 5; frameNo++ {
		ingestFrame(t, w, frameNo)
	}
	report, err := w.CatchUp(4)
	if err != nil {
		t.Fatalf("CatchUp(4) failed: %v", err)
	}
	if report.FromFrame != 1 || report.ToFrame != 4 || report.Played != 4 {
		t.Fatalf("catch-up report = %+v, want frames 1 to 4 with four played", report)
	}
	if state := wardenState(t, w); state.LastPlayed != 4 || state.State != impl.StatePlaying {
		t.Fatalf("state after catch-up = %+v, want playing at frame 4", state)
	}
}

func TestCatchUpRejectsMissingAndIsAtomic(t *testing.T) {
	w := newWarden(t, 1, 8, 4)
	ingestFrame(t, w, 1)
	ingestFrame(t, w, 2)
	ingestFrame(t, w, 4)
	if _, err := w.CatchUp(4); !errors.Is(err, impl.ErrFrameNotReady) {
		t.Fatalf("catch-up over gap error = %v, want ErrFrameNotReady", err)
	}
	if state := wardenState(t, w); state.LastPlayed != 0 {
		t.Fatalf("last played after rejected catch-up = %d, want 0", state.LastPlayed)
	}
	report, err := w.CatchUp(2)
	if err != nil {
		t.Fatalf("CatchUp(2) failed: %v", err)
	}
	if report.Played != 2 {
		t.Fatalf("catch-up played = %d, want 2", report.Played)
	}
}

func TestCatchUpKeepsMaskedPending(t *testing.T) {
	w := newWarden(t, 1, 8, 4)
	for frameNo := uint64(1); frameNo <= 4; frameNo++ {
		ingestFrame(t, w, frameNo, fmt.Sprintf("n%d", frameNo))
	}
	maskEvent(t, w, "s2", 2)
	report, err := w.CatchUp(3)
	if err != nil {
		t.Fatalf("CatchUp(3) failed: %v", err)
	}
	if report.Played != 3 || report.SkippedMasked != 1 {
		t.Fatalf("catch-up report = %+v, want three played and one masked skipped", report)
	}
	if pending := w.PendingMasked(); len(pending) != 1 || pending[0].EventID != "s2" {
		t.Fatalf("pending masked = %+v, want s2 still pending", pending)
	}
	visible, err := w.VisibleEvents(2)
	if err != nil {
		t.Fatalf("VisibleEvents(2) failed: %v", err)
	}
	if len(visible) != 1 || visible[0] != "n2" {
		t.Fatalf("visible during catch-up = %v, want ordinary event n2 kept", visible)
	}
	released, err := w.ReleaseMasked(4)
	if err != nil {
		t.Fatalf("ReleaseMasked(4) failed: %v", err)
	}
	if len(released) != 1 || released[0].EventID != "s2" {
		t.Fatalf("released after catch-up = %+v, want s2 once", released)
	}
}

func TestBreakAndResumeFromLastPlayed(t *testing.T) {
	w := newWarden(t, 0, 8, 4)
	for frameNo := uint64(1); frameNo <= 4; frameNo++ {
		ingestFrame(t, w, frameNo)
	}
	playFrame(t, w, 1)
	playFrame(t, w, 2)
	state := w.Break()
	if state.State != impl.StateBuffering {
		t.Fatalf("break state = %+v, want buffering", state)
	}
	resume, err := w.ResumeFrom(1)
	if !errors.Is(err, impl.ErrWouldReplay) {
		t.Fatalf("rewind resume error = %v, want ErrWouldReplay", err)
	}
	if !resume.Rejected || resume.ResumeAt != 3 || resume.LastPlayed != 2 {
		t.Fatalf("rejected resume = %+v, want resume at 3 from last played 2", resume)
	}
	if state := wardenState(t, w); state.LastPlayed != 2 || state.State != impl.StateBuffering {
		t.Fatalf("state after rejected resume = %+v, want buffering at frame 2", state)
	}
	accepted, err := w.ResumeFrom(2)
	if err != nil {
		t.Fatalf("ResumeFrom(2) failed: %v", err)
	}
	if accepted.Rejected || accepted.ResumeAt != 3 {
		t.Fatalf("accepted resume = %+v, want resume at 3", accepted)
	}
	if state := wardenState(t, w); state.State != impl.StatePlaying {
		t.Fatalf("state after resume = %+v, want playing", state)
	}
	if _, err := w.ResumeFrom(4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("ahead resume error = %v, want ErrFrameOrder", err)
	}
}

func TestStateOfReportsWatermarks(t *testing.T) {
	w := newWarden(t, 1, 8, 4)
	ingestFrame(t, w, 1, "n1")
	ingestFrame(t, w, 2, "n2")
	state := wardenState(t, w)
	if state.State != impl.StateBuffering || state.LastIngested != 2 || state.LastPlayed != 0 || state.BufferedFrames != 2 {
		t.Fatalf("initial state = %+v, want buffering with two buffered frames", state)
	}
	playFrame(t, w, 1)
	state = wardenState(t, w)
	if state.State != impl.StatePlaying || state.LastPlayed != 1 || state.BufferedFrames != 1 {
		t.Fatalf("state after play = %+v, want playing with one buffered frame", state)
	}
	if _, err := w.VisibleEvents(2); !errors.Is(err, impl.ErrFrameNotReady) {
		t.Fatalf("visible unplayed error = %v, want ErrFrameNotReady", err)
	}
	visible, err := w.VisibleEvents(1)
	if err != nil {
		t.Fatalf("VisibleEvents(1) failed: %v", err)
	}
	if len(visible) != 1 || visible[0] != "n1" {
		t.Fatalf("visible frame 1 = %v, want n1", visible)
	}
}

func TestConcurrentReleaseIsSingleWinner(t *testing.T) {
	w := newWarden(t, 1, 8, 16)
	ingestFrame(t, w, 1)
	for i := 0; i < 10; i++ {
		maskEvent(t, w, fmt.Sprintf("e-%02d", i), 1)
	}
	type outcome struct {
		events []impl.SensitiveEvent
		err    error
	}
	const workers = 10
	results := make(chan outcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			events, err := w.ReleaseMasked(3)
			results <- outcome{events: events, err: err}
		}()
	}
	wg.Wait()
	close(results)
	seen := make(map[string]bool)
	for item := range results {
		if item.err != nil {
			t.Fatalf("concurrent ReleaseMasked failed: %v", item.err)
		}
		for _, event := range item.events {
			if seen[event.EventID] {
				t.Fatalf("event %q released twice", event.EventID)
			}
			seen[event.EventID] = true
		}
	}
	if len(seen) != 10 {
		t.Fatalf("released events = %d, want 10", len(seen))
	}
	if state := wardenState(t, w); state.ReleasedCount != 10 || state.PendingMasked != 0 {
		t.Fatalf("state after concurrent release = %+v, want all released", state)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	w := newWarden(t, 1, 8, 4)
	ingestFrame(t, w, 1, "n1")
	ingestFrame(t, w, 2, "n2")
	ingestFrame(t, w, 3, "n3")
	maskEvent(t, w, "s1", 1)
	maskEvent(t, w, "s3", 3)
	playFrame(t, w, 1)
	if _, err := w.ReleaseMasked(3); err != nil {
		t.Fatalf("ReleaseMasked(3) failed: %v", err)
	}
	playFrame(t, w, 2)

	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWarden(t, 1, 8, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := wardenState(t, restored)
	if state.State != impl.StatePlaying || state.LastIngested != 3 || state.LastPlayed != 2 || state.BufferedFrames != 1 {
		t.Fatalf("restored state = %+v, want playing at frame 2 with one buffered frame", state)
	}
	if state.ReleasedCount != 1 || state.PendingMasked != 1 {
		t.Fatalf("restored counters = %+v, want one released and one pending", state)
	}
	visible, err := restored.VisibleEvents(1)
	if err != nil {
		t.Fatalf("restored VisibleEvents(1) failed: %v", err)
	}
	if len(visible) != 2 || !containsEvent(visible, "n1") || !containsEvent(visible, "s1") {
		t.Fatalf("restored visible frame 1 = %v, want n1 and s1", visible)
	}
	if pending := restored.PendingMasked(); len(pending) != 1 || pending[0].EventID != "s3" {
		t.Fatalf("restored pending masked = %+v, want s3", pending)
	}
	ingestFrame(t, restored, 4)
	ingestFrame(t, restored, 5)
	playFrame(t, restored, 3)
	released, err := restored.ReleaseMasked(5)
	if err != nil {
		t.Fatalf("ReleaseMasked after restore failed: %v", err)
	}
	if len(released) != 1 || released[0].EventID != "s3" {
		t.Fatalf("released after restore = %+v, want s3", released)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	w := newWarden(t, 1, 8, 4)
	ingestFrame(t, w, 1)
	if err := w.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version error = %v, want ErrBadSnapshot", err)
	}
	state := wardenState(t, w)
	if state.LastIngested != 1 || state.BufferedFrames != 1 {
		t.Fatalf("state after bad restore = %+v, want unchanged", state)
	}
}

func TestVisibleEventsRequirePlayedFrame(t *testing.T) {
	w := newWarden(t, 0, 8, 4)
	ingestFrame(t, w, 1, "b", "a", "c")
	if _, err := w.VisibleEvents(1); !errors.Is(err, impl.ErrFrameNotReady) {
		t.Fatalf("visible before play error = %v, want ErrFrameNotReady", err)
	}
	report := playFrame(t, w, 1)
	if len(report.Events) != 3 || report.Events[0] != "a" || report.Events[1] != "b" || report.Events[2] != "c" {
		t.Fatalf("played events = %v, want a b c", report.Events)
	}
	visible, err := w.VisibleEvents(1)
	if err != nil {
		t.Fatalf("VisibleEvents(1) failed: %v", err)
	}
	if len(visible) != 3 || visible[0] != "a" || visible[2] != "c" {
		t.Fatalf("visible events = %v, want sorted a b c", visible)
	}
	if _, err := w.VisibleEvents(2); !errors.Is(err, impl.ErrFrameNotReady) {
		t.Fatalf("visible future frame error = %v, want ErrFrameNotReady", err)
	}
}
