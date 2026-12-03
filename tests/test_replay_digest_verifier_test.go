package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-03"
)

func newVerifier() *impl.ReplayDigestVerifier {
	return impl.NewReplayDigestVerifier(impl.VerifierConfig{
		MaxReplays:  8,
		MaxSegments: 16,
		MaxFrames:   10000,
		MaxSpan:     500,
	})
}

func openReplay(t *testing.T, v *impl.ReplayDigestVerifier, replayID string, segments, frames int) impl.ReplayState {
	t.Helper()
	state, err := v.OpenReplay(replayID, segments, frames)
	if err != nil {
		t.Fatalf("OpenReplay(%q, %d, %d) failed: %v", replayID, segments, frames, err)
	}
	return state
}

func makeSegment(replayID string, number, startFrame, endFrame int, inputDigest, seedValue string) impl.ReplaySegment {
	segment := impl.ReplaySegment{
		ReplayID:    replayID,
		Number:      number,
		StartFrame:  startFrame,
		EndFrame:    endFrame,
		InputDigest: inputDigest,
		SeedValue:   seedValue,
	}
	segment.Digest = impl.SegmentDigest(segment)
	return segment
}

func appendSegment(t *testing.T, v *impl.ReplayDigestVerifier, replayID string, segment impl.ReplaySegment) impl.SegmentRecord {
	t.Helper()
	record, err := v.AppendSegment(replayID, segment)
	if err != nil {
		t.Fatalf("AppendSegment(%q, %d) failed: %v", replayID, segment.Number, err)
	}
	return record
}

func verifyNext(t *testing.T, v *impl.ReplayDigestVerifier, replayID string) impl.VerifyResult {
	t.Helper()
	result, err := v.VerifyNext(replayID)
	if err != nil {
		t.Fatalf("VerifyNext(%q) failed: %v", replayID, err)
	}
	return result
}

func TestOpenReplayValidation(t *testing.T) {
	v := newVerifier()
	if _, err := v.OpenReplay("  ", 1, 10); !errors.Is(err, impl.ErrInvalidReplay) {
		t.Fatalf("blank replay error = %v, want ErrInvalidReplay", err)
	}
	if _, err := v.OpenReplay("r-1", 0, 10); !errors.Is(err, impl.ErrSegmentBudget) {
		t.Fatalf("zero segments error = %v, want ErrSegmentBudget", err)
	}
	if _, err := v.OpenReplay("r-1", 17, 10); !errors.Is(err, impl.ErrSegmentBudget) {
		t.Fatalf("segment over budget error = %v, want ErrSegmentBudget", err)
	}
	if _, err := v.OpenReplay("r-1", 1, 0); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("zero frames error = %v, want ErrFrameBudget", err)
	}
	if _, err := v.OpenReplay("r-1", 1, 20000); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("frame over budget error = %v, want ErrFrameBudget", err)
	}
	state := openReplay(t, v, "r-1", 2, 20)
	if state.State != impl.StateUnverified || state.ExpectedSegments != 2 || state.TotalFrames != 20 || state.Watermark != 0 {
		t.Fatalf("opened replay = %+v, want an unverified plan for 2 segments and 20 frames", state)
	}
	if _, err := v.OpenReplay("r-1", 2, 20); !errors.Is(err, impl.ErrReplayExists) {
		t.Fatalf("duplicate replay error = %v, want ErrReplayExists", err)
	}
}

func TestOpenReplayLimit(t *testing.T) {
	v := impl.NewReplayDigestVerifier(impl.VerifierConfig{
		MaxReplays:  1,
		MaxSegments: 16,
		MaxFrames:   10000,
		MaxSpan:     500,
	})
	openReplay(t, v, "r-1", 1, 10)
	if _, err := v.OpenReplay("r-2", 1, 10); !errors.Is(err, impl.ErrReplayLimit) {
		t.Fatalf("replay over limit error = %v, want ErrReplayLimit", err)
	}
}

func TestAppendSegmentValidation(t *testing.T) {
	v := newVerifier()
	if _, err := v.AppendSegment("r-missing", makeSegment("r-missing", 1, 1, 10, "in-1", "seed-1")); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("unknown replay append error = %v, want ErrReplayNotFound", err)
	}
	openReplay(t, v, "r-1", 3, 30)
	if _, err := v.AppendSegment("r-1", makeSegment("r-1", 2, 1, 10, "in-1", "seed-1")); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("out of order segment error = %v, want ErrSegmentOrder", err)
	}
	if _, err := v.AppendSegment("r-1", makeSegment("r-1", 1, 5, 10, "in-1", "seed-1")); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("wrong start frame error = %v, want ErrFrameRange", err)
	}
	if _, err := v.AppendSegment("r-1", makeSegment("r-1", 1, 10, 5, "in-1", "seed-1")); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("reversed frame range error = %v, want ErrFrameRange", err)
	}
	if _, err := v.AppendSegment("r-1", impl.ReplaySegment{ReplayID: "r-1", Number: 1, StartFrame: 1, EndFrame: 10, InputDigest: "in-1", SeedValue: "seed-1"}); !errors.Is(err, impl.ErrInvalidSegment) {
		t.Fatalf("blank digest error = %v, want ErrInvalidSegment", err)
	}
	if _, err := v.AppendSegment("r-1", makeSegment("other-replay", 1, 1, 10, "in-1", "seed-1")); !errors.Is(err, impl.ErrSegmentReplay) {
		t.Fatalf("wrong replay id error = %v, want ErrSegmentReplay", err)
	}
	wide := newVerifier()
	openReplay(t, wide, "r-wide", 2, 1000)
	if _, err := wide.AppendSegment("r-wide", makeSegment("r-wide", 1, 1, 600, "in-1", "seed-1")); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("span over budget error = %v, want ErrFrameBudget", err)
	}
	short := newVerifier()
	openReplay(t, short, "r-short", 2, 10)
	if _, err := short.AppendSegment("r-short", makeSegment("r-short", 1, 1, 20, "in-1", "seed-1")); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("frame past total error = %v, want ErrFrameRange", err)
	}
}

func TestAppendSegmentFrameContiguity(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 3, 30)
	appendSegment(t, v, "r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
	if _, err := v.AppendSegment("r-1", makeSegment("r-1", 2, 12, 20, "in-2", "seed-2")); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("gap frame error = %v, want ErrFrameRange", err)
	}
	if _, err := v.AppendSegment("r-1", makeSegment("r-1", 3, 11, 20, "in-3", "seed-3")); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("skipped segment error = %v, want ErrSegmentOrder", err)
	}
	appendSegment(t, v, "r-1", makeSegment("r-1", 2, 11, 20, "in-2", "seed-2"))
	appendSegment(t, v, "r-1", makeSegment("r-1", 3, 21, 30, "in-3", "seed-3"))
	count, err := v.SegmentCount("r-1")
	if err != nil {
		t.Fatalf("SegmentCount failed: %v", err)
	}
	if count != 3 {
		t.Fatalf("segment count = %d, want 3", count)
	}
}

func TestVerifyNextAdvancesWatermark(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 2, 20)
	appendSegment(t, v, "r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
	appendSegment(t, v, "r-1", makeSegment("r-1", 2, 11, 20, "in-2", "seed-2"))
	first := verifyNext(t, v, "r-1")
	if first.State != impl.StateVerifying || first.Watermark != 1 || first.SegmentNumber != 1 || first.Complete {
		t.Fatalf("first verification = %+v, want segment 1 verified and incomplete plan", first)
	}
	second := verifyNext(t, v, "r-1")
	if second.State != impl.StateVerified || second.Watermark != 2 || !second.Complete {
		t.Fatalf("second verification = %+v, want a complete replay", second)
	}
	watermark, err := v.Watermark("r-1")
	if err != nil {
		t.Fatalf("Watermark failed: %v", err)
	}
	if watermark != 2 {
		t.Fatalf("watermark = %d, want 2", watermark)
	}
	summary, err := v.Summary("r-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.State != impl.StateVerified || !summary.Complete || summary.CoveredFrames != 20 {
		t.Fatalf("summary = %+v, want verified with 20 covered frames", summary)
	}
}

func TestVerifyMismatchStopsAndReports(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 2, 20)
	appendSegment(t, v, "r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
	broken := makeSegment("r-1", 2, 11, 20, "in-2", "seed-2")
	broken.Digest = "deadbeef"
	appendSegment(t, v, "r-1", broken)
	verifyNext(t, v, "r-1")
	result, err := v.VerifyNext("r-1")
	if !errors.Is(err, impl.ErrSegmentMismatch) {
		t.Fatalf("mismatch error = %v, want ErrSegmentMismatch", err)
	}
	if result.State != impl.StateMismatch || result.SegmentNumber != 2 || result.Watermark != 1 {
		t.Fatalf("mismatch result = %+v, want segment 2 with watermark 1", result)
	}
	report, err := v.ReportMismatch("r-1")
	if err != nil {
		t.Fatalf("ReportMismatch failed: %v", err)
	}
	if !report.HasMismatch || report.SegmentNumber != 2 || report.ExpectedDigest != "deadbeef" ||
		report.ActualDigest == "" || report.ActualDigest == "deadbeef" || report.StartFrame != 11 || report.EndFrame != 20 {
		t.Fatalf("mismatch report = %+v, want segment 2 with differing digests", report)
	}
	watermark, err := v.Watermark("r-1")
	if err != nil || watermark != 1 {
		t.Fatalf("watermark after mismatch = %d, %v; want 1", watermark, err)
	}
	summary, err := v.Summary("r-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.State != impl.StateMismatch || summary.Complete || summary.MismatchSegment != 2 {
		t.Fatalf("summary = %+v, want mismatch at segment 2", summary)
	}
}

func TestMissingSegmentGivesIncomplete(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 4, 40)
	appendSegment(t, v, "r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
	appendSegment(t, v, "r-1", makeSegment("r-1", 2, 11, 20, "in-2", "seed-2"))
	appendSegment(t, v, "r-1", makeSegment("r-1", 3, 21, 30, "in-3", "seed-3"))
	verifyNext(t, v, "r-1")
	verifyNext(t, v, "r-1")
	result, err := v.VerifyNext("r-1")
	if !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("missing segment error = %v, want ErrSegmentMissing", err)
	}
	if result.State != impl.StateIncomplete || result.Watermark != 3 {
		t.Fatalf("missing segment result = %+v, want incomplete with watermark 3", result)
	}
	watermark, err := v.Watermark("r-1")
	if err != nil || watermark != 3 {
		t.Fatalf("watermark = %d, %v; want 3", watermark, err)
	}
	summary, err := v.Summary("r-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.State != impl.StateIncomplete || summary.Complete || summary.VerifiedSegments != 3 {
		t.Fatalf("summary = %+v, want incomplete with three verified segments", summary)
	}
}

func TestAppendMissingSegmentThenVerify(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 2, 20)
	appendSegment(t, v, "r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
	if _, err := v.VerifyNext("r-1"); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("partial verification error = %v, want ErrSegmentMissing", err)
	}
	appendSegment(t, v, "r-1", makeSegment("r-1", 2, 11, 20, "in-2", "seed-2"))
	result := verifyNext(t, v, "r-1")
	if result.State != impl.StateVerified || !result.Complete || result.Watermark != 2 {
		t.Fatalf("verification after append = %+v, want a complete replay", result)
	}
	summary, err := v.Summary("r-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if !summary.Complete || summary.VerifiedSegments != 2 {
		t.Fatalf("summary = %+v, want complete with two verified segments", summary)
	}
}

func TestSegmentDigestDeterministic(t *testing.T) {
	segment := impl.ReplaySegment{
		ReplayID:    "r-1",
		Number:      1,
		StartFrame:  1,
		EndFrame:    10,
		InputDigest: "input-digest",
		SeedValue:   "seed-a",
	}
	first := impl.SegmentDigest(segment)
	if first == "" {
		t.Fatal("segment digest is empty")
	}
	if second := impl.SegmentDigest(segment); second != first {
		t.Fatalf("segment digests = %q and %q, want stable", first, second)
	}
	otherSeed := segment
	otherSeed.SeedValue = "seed-b"
	if impl.SegmentDigest(otherSeed) == first {
		t.Fatal("changed seed value kept the same digest")
	}
	otherFrame := segment
	otherFrame.StartFrame = 2
	if impl.SegmentDigest(otherFrame) == first {
		t.Fatal("changed frame range kept the same digest")
	}
}

func TestCloseReplayFreezes(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 1, 10)
	appendSegment(t, v, "r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
	closed, err := v.CloseReplay("r-1")
	if err != nil {
		t.Fatalf("CloseReplay failed: %v", err)
	}
	if closed.State != impl.StateClosed {
		t.Fatalf("closed replay = %+v, want closed", closed)
	}
	again, err := v.CloseReplay("r-1")
	if err != nil || again.State != impl.StateClosed {
		t.Fatalf("second CloseReplay = %+v, %v; want closed", again, err)
	}
	if _, err := v.AppendSegment("r-1", makeSegment("r-1", 2, 11, 20, "in-2", "seed-2")); !errors.Is(err, impl.ErrReplayClosed) {
		t.Fatalf("append after close error = %v, want ErrReplayClosed", err)
	}
	if _, err := v.VerifyNext("r-1"); !errors.Is(err, impl.ErrReplayClosed) {
		t.Fatalf("verify after close error = %v, want ErrReplayClosed", err)
	}
	if watermark, err := v.Watermark("r-1"); err != nil || watermark != 0 {
		t.Fatalf("watermark of closed replay = %d, %v; want 0", watermark, err)
	}
	summary, err := v.Summary("r-1")
	if err != nil || summary.State != impl.StateClosed {
		t.Fatalf("summary of closed replay = %+v, %v; want closed", summary, err)
	}
}

func TestConcurrentAppendSingleWinner(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 1, 10)
	const workers = 16
	var wg sync.WaitGroup
	successes := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.AppendSegment("r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
			if err == nil {
				successes <- 1
			} else {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(successes)
	close(errs)
	applied := 0
	for range successes {
		applied++
	}
	if applied != 1 {
		t.Fatalf("concurrent appends succeeded %d times, want 1", applied)
	}
	for err := range errs {
		if !errors.Is(err, impl.ErrSegmentOrder) {
			t.Fatalf("losing append error = %v, want ErrSegmentOrder", err)
		}
	}
	count, err := v.SegmentCount("r-1")
	if err != nil || count != 1 {
		t.Fatalf("segment count = %d, %v; want 1", count, err)
	}
}

func TestConcurrentVerifyMonotonicWatermark(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 4, 40)
	for number := 1; number <= 4; number++ {
		start := (number-1)*10 + 1
		appendSegment(t, v, "r-1", makeSegment("r-1", number, start, start+9, "in", "seed"))
	}
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.VerifyNext("r-1")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent VerifyNext failed: %v", err)
		}
	}
	watermark, err := v.Watermark("r-1")
	if err != nil || watermark != 4 {
		t.Fatalf("final watermark = %d, %v; want 4", watermark, err)
	}
	summary, err := v.Summary("r-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.State != impl.StateVerified || !summary.Complete {
		t.Fatalf("summary = %+v, want a complete replay", summary)
	}
}

func TestSnapshotRestoreProgress(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 3, 30)
	appendSegment(t, v, "r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
	appendSegment(t, v, "r-1", makeSegment("r-1", 2, 11, 20, "in-2", "seed-2"))
	appendSegment(t, v, "r-1", makeSegment("r-1", 3, 21, 30, "in-3", "seed-3"))
	verifyNext(t, v, "r-1")
	verifyNext(t, v, "r-1")
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newVerifier()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	watermark, err := restored.Watermark("r-1")
	if err != nil || watermark != 2 {
		t.Fatalf("restored watermark = %d, %v; want 2", watermark, err)
	}
	count, err := restored.SegmentCount("r-1")
	if err != nil || count != 3 {
		t.Fatalf("restored segment count = %d, %v; want 3", count, err)
	}
	summary, err := restored.Summary("r-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.State != impl.StateVerifying || summary.VerifiedSegments != 2 || summary.CoveredFrames != 20 {
		t.Fatalf("restored summary = %+v, want two verified segments covering 20 frames", summary)
	}
	result := verifyNext(t, restored, "r-1")
	if result.State != impl.StateVerified || !result.Complete {
		t.Fatalf("verification after restore = %+v, want a complete replay", result)
	}
	if err := restored.Restore([]byte("nope")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if watermark, err := restored.Watermark("r-1"); err != nil || watermark != 3 {
		t.Fatalf("watermark after bad restore = %d, %v; want 3", watermark, err)
	}
}

func TestSummaryAndSegmentQueries(t *testing.T) {
	v := newVerifier()
	openReplay(t, v, "r-1", 2, 20)
	appendSegment(t, v, "r-1", makeSegment("r-1", 1, 1, 10, "in-1", "seed-1"))
	count, err := v.SegmentCount("r-1")
	if err != nil || count != 1 {
		t.Fatalf("segment count = %d, %v; want 1", count, err)
	}
	first, ok := v.SegmentAt("r-1", 1)
	if !ok || first.Verified || first.Segment.EndFrame != 10 {
		t.Fatalf("segment 1 = %+v, %v; want an unverified segment ending at 10", first, ok)
	}
	if _, ok := v.SegmentAt("r-1", 2); ok {
		t.Fatal("SegmentAt reported a segment that was never appended")
	}
	if _, ok := v.SegmentAt("r-1", 0); ok {
		t.Fatal("SegmentAt reported segment zero")
	}
	summary, err := v.Summary("r-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.ExpectedSegments != 2 || summary.AppendedSegments != 1 || summary.VerifiedSegments != 0 ||
		summary.TotalFrames != 20 || summary.CoveredFrames != 0 || summary.Complete {
		t.Fatalf("summary before verification = %+v, want one appended and none verified", summary)
	}
	if _, err := v.VerifyNext("r-1"); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("partial verification error = %v, want ErrSegmentMissing", err)
	}
	verified, ok := v.SegmentAt("r-1", 1)
	if !ok || !verified.Verified {
		t.Fatalf("segment 1 after verification = %+v, %v; want verified", verified, ok)
	}
	summary, err = v.Summary("r-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.VerifiedSegments != 1 || summary.CoveredFrames != 10 {
		t.Fatalf("summary after verification = %+v, want one segment covering 10 frames", summary)
	}
}

func TestUnknownReplayOperations(t *testing.T) {
	v := newVerifier()
	segment := makeSegment("r-missing", 1, 1, 10, "in-1", "seed-1")
	if _, err := v.AppendSegment("r-missing", segment); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("append unknown error = %v, want ErrReplayNotFound", err)
	}
	if _, err := v.VerifyNext("r-missing"); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("verify unknown error = %v, want ErrReplayNotFound", err)
	}
	if _, err := v.Watermark("r-missing"); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("watermark unknown error = %v, want ErrReplayNotFound", err)
	}
	if _, err := v.ReportMismatch("r-missing"); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("mismatch unknown error = %v, want ErrReplayNotFound", err)
	}
	if _, err := v.Summary("r-missing"); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("summary unknown error = %v, want ErrReplayNotFound", err)
	}
	if _, err := v.SegmentCount("r-missing"); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("segment count unknown error = %v, want ErrReplayNotFound", err)
	}
	if _, err := v.CloseReplay("r-missing"); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("close unknown error = %v, want ErrReplayNotFound", err)
	}
	if _, ok := v.SegmentAt("r-missing", 1); ok {
		t.Fatal("SegmentAt reported a segment of an unknown replay")
	}
}
