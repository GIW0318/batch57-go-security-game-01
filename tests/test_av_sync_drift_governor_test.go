package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-01"
)

var avConfig = impl.AvSyncConfig{
	SampleRate:         48000,
	TickRate:           600,
	FrameDurationTicks: 10,
	DeadbandSamples:    900,
	MaxStepSamples:     400,
	ResyncThreshold:    4800,
}

func newGovernor(t *testing.T) *impl.AvSyncDriftGovernor {
	t.Helper()
	g := impl.NewAvSyncDriftGovernor(avConfig)
	if err := g.SetAnchor(0, 0, 0); err != nil {
		t.Fatalf("SetAnchor(0, 0, 0) failed: %v", err)
	}
	return g
}

func advanceTicks(t *testing.T, g *impl.AvSyncDriftGovernor, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := g.AdvanceTick(); err != nil {
			t.Fatalf("AdvanceTick #%d failed: %v", i, err)
		}
	}
}

func mustObserve(t *testing.T, g *impl.AvSyncDriftGovernor) impl.Observation {
	t.Helper()
	obs, err := g.Observe()
	if err != nil {
		t.Fatalf("Observe failed: %v", err)
	}
	return obs
}

func mustDrift(t *testing.T, g *impl.AvSyncDriftGovernor) int64 {
	t.Helper()
	d, err := g.Drift()
	if err != nil {
		t.Fatalf("Drift failed: %v", err)
	}
	return d
}

func mustCorrect(t *testing.T, g *impl.AvSyncDriftGovernor) impl.Correction {
	t.Helper()
	c, err := g.Correct()
	if err != nil {
		t.Fatalf("Correct failed: %v", err)
	}
	return c
}

func TestConfigValidationAndEcho(t *testing.T) {
	bad := impl.NewAvSyncDriftGovernor(impl.AvSyncConfig{})
	if err := bad.SetAnchor(0, 0, 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("SetAnchor with empty config error = %v, want ErrInvalidConfig", err)
	}
	mixedUnit := impl.AvSyncConfig{
		SampleRate:         44100,
		TickRate:           600,
		FrameDurationTicks: 10,
		DeadbandSamples:    900,
		MaxStepSamples:     400,
		ResyncThreshold:    4800,
	}
	badRate := impl.NewAvSyncDriftGovernor(mixedUnit)
	if err := badRate.SetAnchor(0, 0, 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("SetAnchor with non-divisible rate error = %v, want ErrInvalidConfig", err)
	}
	g := impl.NewAvSyncDriftGovernor(avConfig)
	if got := g.Config(); got != avConfig {
		t.Fatalf("Config() = %+v, want %+v", got, avConfig)
	}
}

func TestAnchorValidationAndUnanchoredCalls(t *testing.T) {
	g := impl.NewAvSyncDriftGovernor(avConfig)
	if _, err := g.Observe(); !errors.Is(err, impl.ErrNotAnchored) {
		t.Fatalf("Observe before anchor error = %v, want ErrNotAnchored", err)
	}
	if _, err := g.Drift(); !errors.Is(err, impl.ErrNotAnchored) {
		t.Fatalf("Drift before anchor error = %v, want ErrNotAnchored", err)
	}
	if _, err := g.Correct(); !errors.Is(err, impl.ErrNotAnchored) {
		t.Fatalf("Correct before anchor error = %v, want ErrNotAnchored", err)
	}
	if err := g.SetAnchor(-1, 0, 0); !errors.Is(err, impl.ErrInvalidAnchor) {
		t.Fatalf("negative sample error = %v, want ErrInvalidAnchor", err)
	}
	if err := g.SetAnchor(0, -1, 0); !errors.Is(err, impl.ErrInvalidAnchor) {
		t.Fatalf("negative frame error = %v, want ErrInvalidAnchor", err)
	}
	if err := g.SetAnchor(0, 0, -1); !errors.Is(err, impl.ErrInvalidAnchor) {
		t.Fatalf("negative tick error = %v, want ErrInvalidAnchor", err)
	}
	if err := g.SetAnchor(5000, 40, 200); err != nil {
		t.Fatalf("SetAnchor(5000, 40, 200) failed: %v", err)
	}
	anchor, ok := g.Anchor()
	if !ok || anchor.StartSample != 5000 || anchor.StartFrame != 40 || anchor.StartTick != 200 || anchor.SampleRate != avConfig.SampleRate {
		t.Fatalf("Anchor() = %+v, %v; want {5000 40 200 %d}", anchor, ok, avConfig.SampleRate)
	}
	if g.Tick() != 200 || g.FrameIndex() != 40 || g.AudioSamples() != 5000 {
		t.Fatalf("tick/frame/audio = %d/%d/%d, want 200/40/5000", g.Tick(), g.FrameIndex(), g.AudioSamples())
	}
}

func TestTickAdvanceAndFrameBoundaries(t *testing.T) {
	g := newGovernor(t)
	advanceTicks(t, g, 9)
	if g.Tick() != 9 || g.FrameIndex() != 0 {
		t.Fatalf("tick 9: tick/frame = %d/%d, want 9/0", g.Tick(), g.FrameIndex())
	}
	advanceTicks(t, g, 1)
	if g.Tick() != 10 || g.FrameIndex() != 1 {
		t.Fatalf("tick 10: tick/frame = %d/%d, want 10/1", g.Tick(), g.FrameIndex())
	}
	advanceTicks(t, g, 15)
	if g.Tick() != 25 || g.FrameIndex() != 2 {
		t.Fatalf("tick 25: tick/frame = %d/%d, want 25/2", g.Tick(), g.FrameIndex())
	}
	if g.AudioSamples() != 2000 {
		t.Fatalf("audio samples = %d, want 2000", g.AudioSamples())
	}
	obs := mustObserve(t, g)
	if obs.Tick != 25 || obs.Frame != 2 || obs.AudioSinceAnchor != 2000 || obs.VideoSinceAnchor != 1600 || obs.Drift != -400 {
		t.Fatalf("observation = %+v, want 25/2 audio=2000 video=1600 drift=-400", obs)
	}
}

func TestDeadbandProducesZeroCorrection(t *testing.T) {
	g := newGovernor(t)
	advanceTicks(t, g, 25)
	obs := mustObserve(t, g)
	if !obs.InDeadband || obs.Drift != -400 {
		t.Fatalf("observation = %+v, want in deadband with drift -400", obs)
	}
	c := mustCorrect(t, g)
	if c.Direction != 0 || c.StepSamples != 0 || c.Remainder != 0 || c.Resynced || c.SignFlipped {
		t.Fatalf("correction = %+v, want zero step inside deadband", c)
	}
	if got := mustDrift(t, g); got != -400 {
		t.Fatalf("drift after zero correction = %d, want -400", got)
	}
}

func TestCorrectionStepIsCapped(t *testing.T) {
	g := newGovernor(t)
	if err := g.SetAudioSampleRate(47400); err != nil {
		t.Fatalf("SetAudioSampleRate(47400) failed: %v", err)
	}
	advanceTicks(t, g, 1000)
	obs := mustObserve(t, g)
	if obs.AudioSinceAnchor != 79000 || obs.VideoSinceAnchor != 80000 || obs.Drift != 1000 {
		t.Fatalf("observation = %+v, want audio=79000 video=80000 drift=1000", obs)
	}
	if obs.InDeadband {
		t.Fatalf("observation %+v should be outside the deadband", obs)
	}
	c := mustCorrect(t, g)
	if c.Direction != 1 || c.StepSamples != 400 || c.Remainder != 600 || c.Resynced {
		t.Fatalf("correction = %+v, want direction 1 step 400 remainder 600", c)
	}
	if got := mustDrift(t, g); got != 600 {
		t.Fatalf("drift after capped correction = %d, want 600", got)
	}
}

func TestResyncAboveThresholdReanchors(t *testing.T) {
	g := newGovernor(t)
	if err := g.SetAudioSampleRate(24000); err != nil {
		t.Fatalf("SetAudioSampleRate(24000) failed: %v", err)
	}
	advanceTicks(t, g, 200)
	obs := mustObserve(t, g)
	if obs.Drift != 8000 {
		t.Fatalf("drift = %d, want 8000", obs.Drift)
	}
	c := mustCorrect(t, g)
	if !c.Resynced || c.StepSamples != 0 || c.Direction != 0 || c.Remainder != 0 {
		t.Fatalf("correction = %+v, want resync with cleared step", c)
	}
	if got := mustDrift(t, g); got != 0 {
		t.Fatalf("drift after resync = %d, want 0", got)
	}
	anchor, ok := g.Anchor()
	if !ok || anchor.StartSample != 8000 || anchor.StartFrame != 20 || anchor.StartTick != 200 {
		t.Fatalf("anchor after resync = %+v, %v; want {8000 20 200}", anchor, ok)
	}
	explain, err := g.Explain()
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if explain.Resyncs != 1 || explain.Shift != 0 || explain.State != impl.StateLocked {
		t.Fatalf("explanation after resync = %+v, want 1 resync, zero shift, locked", explain)
	}
}

func TestCorrectionNeverTouchesAudioSamples(t *testing.T) {
	g := newGovernor(t)
	if err := g.SetAudioSampleRate(47400); err != nil {
		t.Fatalf("SetAudioSampleRate(47400) failed: %v", err)
	}
	advanceTicks(t, g, 1000)
	audioBefore := g.AudioSamples()
	frameBefore := g.FrameIndex()
	c := mustCorrect(t, g)
	if c.StepSamples != 400 {
		t.Fatalf("step = %d, want 400", c.StepSamples)
	}
	if got := g.AudioSamples(); got != audioBefore || got != 79000 {
		t.Fatalf("audio samples changed from %d to %d, want 79000 untouched", audioBefore, got)
	}
	if got := g.FrameIndex(); got != frameBefore {
		t.Fatalf("frame index changed from %d to %d, want untouched", frameBefore, got)
	}
	obs := mustObserve(t, g)
	if obs.AudioSinceAnchor != 79000 || obs.Drift != 600 {
		t.Fatalf("observation after correction = %+v, want audio=79000 drift=600", obs)
	}
}

func TestDirectionFlipIsReported(t *testing.T) {
	g := newGovernor(t)
	if err := g.SetAudioSampleRate(47400); err != nil {
		t.Fatalf("SetAudioSampleRate(47400) failed: %v", err)
	}
	advanceTicks(t, g, 1000)
	first := mustCorrect(t, g)
	if first.Direction != 1 || first.StepSamples != 400 || first.SignFlipped {
		t.Fatalf("first correction = %+v, want direction 1 step 400 without flip", first)
	}
	if err := g.SetAudioSampleRate(49200); err != nil {
		t.Fatalf("SetAudioSampleRate(49200) failed: %v", err)
	}
	advanceTicks(t, g, 1000)
	if got := mustDrift(t, g); got != -1400 {
		t.Fatalf("drift before flip = %d, want -1400", got)
	}
	second := mustCorrect(t, g)
	if second.Direction != -1 || second.StepSamples != 400 || !second.SignFlipped || second.Remainder != 1000 {
		t.Fatalf("second correction = %+v, want direction -1 step 400 remainder 1000 with flip", second)
	}
	if got := mustDrift(t, g); got != -1000 {
		t.Fatalf("drift after flip correction = %d, want -1000", got)
	}
}

func TestManualResyncClearsShiftAndBudget(t *testing.T) {
	g := newGovernor(t)
	if err := g.SetAudioSampleRate(45600); err != nil {
		t.Fatalf("SetAudioSampleRate(45600) failed: %v", err)
	}
	advanceTicks(t, g, 1000)
	c := mustCorrect(t, g)
	if c.StepSamples != 400 {
		t.Fatalf("step = %d, want 400", c.StepSamples)
	}
	rec, err := g.Resync("manual")
	if err != nil {
		t.Fatalf("Resync failed: %v", err)
	}
	if rec.Reason != "manual" || rec.DriftBefore != 4000 || rec.Tick != 1000 || rec.Frame != 100 || rec.AudioSamples != 76000 {
		t.Fatalf("resync record = %+v, want reason manual drift 4000 at tick 1000 frame 100", rec)
	}
	if got := mustDrift(t, g); got != 0 {
		t.Fatalf("drift after manual resync = %d, want 0", got)
	}
	explain, err := g.Explain()
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if explain.Shift != 0 || explain.Resyncs != 1 {
		t.Fatalf("explanation = %+v, want zero shift and one resync", explain)
	}
	anchor, ok := g.Anchor()
	if !ok || anchor.StartSample != 76000 || anchor.StartFrame != 100 || anchor.StartTick != 1000 {
		t.Fatalf("anchor after manual resync = %+v, %v", anchor, ok)
	}
}

func TestSampleRateValidation(t *testing.T) {
	g := newGovernor(t)
	if err := g.SetAudioSampleRate(0); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("rate 0 error = %v, want ErrInvalidRate", err)
	}
	if err := g.SetAudioSampleRate(-80); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("negative rate error = %v, want ErrInvalidRate", err)
	}
	if err := g.SetAudioSampleRate(44100); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("non-divisible rate error = %v, want ErrInvalidRate", err)
	}
	if err := g.SetAudioSampleRate(300); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("sub-tick rate error = %v, want ErrInvalidRate", err)
	}
	if err := g.SetAudioSampleRate(24000); err != nil {
		t.Fatalf("SetAudioSampleRate(24000) failed: %v", err)
	}
	advanceTicks(t, g, 10)
	if g.AudioSamples() != 400 {
		t.Fatalf("audio samples after rate change = %d, want 400", g.AudioSamples())
	}
	if g.FrameIndex() != 1 {
		t.Fatalf("frame index after rate change = %d, want 1", g.FrameIndex())
	}
}

func TestSnapshotAndRestoreRoundTrip(t *testing.T) {
	g := newGovernor(t)
	if err := g.SetAudioSampleRate(45600); err != nil {
		t.Fatalf("SetAudioSampleRate(45600) failed: %v", err)
	}
	advanceTicks(t, g, 1000)
	c := mustCorrect(t, g)
	if c.StepSamples != 400 || c.Remainder != 3600 {
		t.Fatalf("correction before snapshot = %+v, want step 400 remainder 3600", c)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	advanceTicks(t, g, 500)
	if got := mustDrift(t, g); got != 5600 {
		t.Fatalf("drift after extra ticks = %d, want 5600", got)
	}
	if err := g.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if g.Tick() != 1000 || g.AudioSamples() != 76000 {
		t.Fatalf("tick/audio after restore = %d/%d, want 1000/76000", g.Tick(), g.AudioSamples())
	}
	if got := mustDrift(t, g); got != 3600 {
		t.Fatalf("drift after restore = %d, want 3600", got)
	}
	again := mustCorrect(t, g)
	if again.Direction != 1 || again.StepSamples != 400 || again.Remainder != 3200 {
		t.Fatalf("correction after restore = %+v, want direction 1 step 400 remainder 3200", again)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	g := newGovernor(t)
	advanceTicks(t, g, 30)
	driftBefore := mustDrift(t, g)
	tickBefore := g.Tick()
	if err := g.Restore([]byte("definitely not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore malformed error = %v, want ErrBadSnapshot", err)
	}
	if g.Tick() != tickBefore || mustDrift(t, g) != driftBefore {
		t.Fatalf("state changed after rejected restore: tick %d drift %d", g.Tick(), mustDrift(t, g))
	}
}

func TestReplayIsDeterministic(t *testing.T) {
	run := func() (impl.Explanation, impl.Correction) {
		g := impl.NewAvSyncDriftGovernor(avConfig)
		if err := g.SetAnchor(0, 0, 0); err != nil {
			t.Fatalf("SetAnchor failed: %v", err)
		}
		if err := g.SetAudioSampleRate(45600); err != nil {
			t.Fatalf("SetAudioSampleRate failed: %v", err)
		}
		for i := 0; i < 1000; i++ {
			if _, err := g.AdvanceTick(); err != nil {
				t.Fatalf("AdvanceTick failed: %v", err)
			}
		}
		c, err := g.Correct()
		if err != nil {
			t.Fatalf("Correct failed: %v", err)
		}
		e, err := g.Explain()
		if err != nil {
			t.Fatalf("Explain failed: %v", err)
		}
		return e, c
	}
	explainOne, correctionOne := run()
	explainTwo, correctionTwo := run()
	if explainOne != explainTwo {
		t.Fatalf("explanation differs between replays:\n%+v\n%+v", explainOne, explainTwo)
	}
	if correctionOne != correctionTwo {
		t.Fatalf("correction differs between replays: %+v vs %+v", correctionOne, correctionTwo)
	}
}

func TestConcurrentTickAdvance(t *testing.T) {
	g := newGovernor(t)
	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = g.AdvanceTick()
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent AdvanceTick #%d failed: %v", i, err)
		}
	}
	if g.Tick() != workers {
		t.Fatalf("tick after %d concurrent advances = %d, want %d", workers, g.Tick(), workers)
	}
}

func TestExplainReportsBudgetAndState(t *testing.T) {
	g := impl.NewAvSyncDriftGovernor(avConfig)
	if _, err := g.Explain(); !errors.Is(err, impl.ErrNotAnchored) {
		t.Fatalf("Explain before anchor error = %v, want ErrNotAnchored", err)
	}
	if err := g.SetAnchor(0, 0, 0); err != nil {
		t.Fatalf("SetAnchor failed: %v", err)
	}
	advanceTicks(t, g, 25)
	locked, err := g.Explain()
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if locked.State != impl.StateLocked || locked.Deadband != 900 || locked.MaxStep != 400 || locked.Drift != -400 {
		t.Fatalf("locked explanation = %+v, want locked with budgets 900/400 and drift -400", locked)
	}
	if locked.Tick != 25 || locked.Frame != 2 || locked.Audio != 2000 || locked.Video != 1600 {
		t.Fatalf("locked positions = %+v, want tick 25 frame 2 audio 2000 video 1600", locked)
	}
	if err := g.SetAudioSampleRate(45600); err != nil {
		t.Fatalf("SetAudioSampleRate failed: %v", err)
	}
	advanceTicks(t, g, 1000)
	diverged, err := g.Explain()
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if diverged.State != impl.StateDiverged || diverged.Drift != 3600 {
		t.Fatalf("diverged explanation = %+v, want diverged with drift 3600", diverged)
	}
}
