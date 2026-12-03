package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-19"
)

func newGuardWith(t *testing.T, cfg impl.ResetConfig) *impl.ResetBudgetGuard {
	t.Helper()
	g, err := impl.NewResetBudgetGuard(cfg)
	if err != nil {
		t.Fatalf("NewResetBudgetGuard() error = %v", err)
	}
	return g
}

func defaultResetConfig() impl.ResetConfig {
	return impl.ResetConfig{
		MaxConns:              4,
		ResetBudget:           1,
		WindowSize:            4,
		NormalConcurrency:     4,
		WarningConcurrency:    2,
		RestrictedConcurrency: 1,
		LiftStreak:            2,
		MinProgressBytes:      256,
	}
}

func newGuard(t *testing.T) *impl.ResetBudgetGuard {
	t.Helper()
	return newGuardWith(t, defaultResetConfig())
}

func registerConn(t *testing.T, g *impl.ResetBudgetGuard, connID string) impl.ConnState {
	t.Helper()
	conn, err := g.RegisterConnection(connID)
	if err != nil {
		t.Fatalf("RegisterConnection(%q) error = %v", connID, err)
	}
	return conn
}

func openStream(t *testing.T, g *impl.ResetBudgetGuard, connID, streamID string) impl.StreamRecord {
	t.Helper()
	stream, err := g.OpenStream(connID, streamID)
	if err != nil {
		t.Fatalf("OpenStream(%q, %q) error = %v", connID, streamID, err)
	}
	return stream
}

func completeStream(t *testing.T, g *impl.ResetBudgetGuard, streamID string) impl.StreamRecord {
	t.Helper()
	stream, err := g.CompleteStream(streamID)
	if err != nil {
		t.Fatalf("CompleteStream(%q) error = %v", streamID, err)
	}
	return stream
}

func resetStream(t *testing.T, g *impl.ResetBudgetGuard, streamID string, progress int) impl.StreamRecord {
	t.Helper()
	stream, err := g.ResetStream(streamID, progress)
	if err != nil {
		t.Fatalf("ResetStream(%q, %d) error = %v", streamID, progress, err)
	}
	return stream
}

func requireLevel(t *testing.T, g *impl.ResetBudgetGuard, connID, want string) impl.PenaltyState {
	t.Helper()
	state, ok := g.LevelOf(connID)
	if !ok {
		t.Fatalf("LevelOf(%q) not found", connID)
	}
	if state.Level != want {
		t.Fatalf("LevelOf(%q).Level = %q, want %q", connID, state.Level, want)
	}
	return state
}

func escalateToWarning(t *testing.T, g *impl.ResetBudgetGuard) {
	t.Helper()
	openStream(t, g, "conn-a", "warm-1")
	resetStream(t, g, "warm-1", 0)
	requireLevel(t, g, "conn-a", impl.LevelNormal)
	openStream(t, g, "conn-a", "warm-2")
	resetStream(t, g, "warm-2", 0)
	requireLevel(t, g, "conn-a", impl.LevelWarning)
}

func TestRegisterConnectionValidation(t *testing.T) {
	g := newGuard(t)
	if _, err := g.RegisterConnection("  "); !errors.Is(err, impl.ErrInvalidConn) {
		t.Fatalf("blank connection error = %v, want ErrInvalidConn", err)
	}
	conn := registerConn(t, g, "conn-a")
	if conn.State != impl.ConnOpen || conn.Level != impl.LevelNormal || conn.OpenStreams != 0 {
		t.Fatalf("new connection = %+v, want open at normal with no streams", conn)
	}
	if _, err := g.RegisterConnection("conn-a"); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnExists", err)
	}
	if got, ok := g.ConnStateOf("conn-a"); !ok || got.State != impl.ConnOpen {
		t.Fatalf("ConnStateOf(conn-a) = %+v, %v; want open", got, ok)
	}
	cfg := defaultResetConfig()
	cfg.MaxConns = 1
	limited := newGuardWith(t, cfg)
	registerConn(t, limited, "only")
	if _, err := limited.RegisterConnection("second"); !errors.Is(err, impl.ErrConnLimit) {
		t.Fatalf("connection over limit error = %v, want ErrConnLimit", err)
	}
}

func TestOpenStreamUnderCap(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	openStream(t, g, "conn-a", "s1")
	openStream(t, g, "conn-a", "s2")
	conn, ok := g.ConnStateOf("conn-a")
	if !ok || conn.OpenStreams != 2 || conn.TotalStreams != 2 {
		t.Fatalf("connection after two opens = %+v, %v; want two open streams", conn, ok)
	}
	decision, err := g.AdmitStream("conn-a")
	if err != nil {
		t.Fatalf("AdmitStream() error = %v", err)
	}
	if !decision.Allowed || decision.Level != impl.LevelNormal || decision.ConcurrencyCap != 4 || decision.Remaining != 2 {
		t.Fatalf("admit decision = %+v, want allowed with two remaining at normal", decision)
	}
}

func TestOpenStreamValidationAndCap(t *testing.T) {
	g := newGuard(t)
	if _, err := g.OpenStream("conn-missing", "s1"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown connection error = %v, want ErrConnNotFound", err)
	}
	registerConn(t, g, "conn-a")
	if _, err := g.OpenStream("conn-a", "  "); !errors.Is(err, impl.ErrInvalidStream) {
		t.Fatalf("blank stream error = %v, want ErrInvalidStream", err)
	}
	for _, id := range []string{"s1", "s2", "s3", "s4"} {
		openStream(t, g, "conn-a", id)
	}
	if _, err := g.OpenStream("conn-a", "s5"); !errors.Is(err, impl.ErrConcurrencyLimited) {
		t.Fatalf("fifth stream error = %v, want ErrConcurrencyLimited", err)
	}
	if _, err := g.OpenStream("conn-a", "s1"); !errors.Is(err, impl.ErrStreamExists) {
		t.Fatalf("duplicate stream error = %v, want ErrStreamExists", err)
	}
	decision, err := g.AdmitStream("conn-a")
	if err != nil {
		t.Fatalf("AdmitStream() error = %v", err)
	}
	if decision.Allowed || decision.Remaining != 0 || decision.OpenStreams != 4 {
		t.Fatalf("admit decision at cap = %+v, want denied with no room", decision)
	}
}

func TestCompleteStreamIdempotent(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	openStream(t, g, "conn-a", "s1")
	first := completeStream(t, g, "s1")
	if first.State != impl.StreamCompleted {
		t.Fatalf("completed stream = %+v, want completed", first)
	}
	second := completeStream(t, g, "s1")
	if second.State != impl.StreamCompleted {
		t.Fatalf("second completion = %+v, want still completed", second)
	}
	conn, ok := g.ConnStateOf("conn-a")
	if !ok || conn.TotalCompleted != 1 || conn.OpenStreams != 0 || conn.TotalStreams != 1 {
		t.Fatalf("connection after completion = %+v, %v; want one completed stream", conn, ok)
	}
	if conn.ConsecutiveCompletions != 0 {
		t.Fatalf("consecutive completions at normal = %d, want 0", conn.ConsecutiveCompletions)
	}
}

func TestProgressedResetStaysNormal(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	for i, id := range []string{"r1", "r2", "r3", "r4"} {
		openStream(t, g, "conn-a", id)
		stream := resetStream(t, g, id, 2048)
		if stream.ImmediateReset {
			t.Fatalf("reset %d marked immediate, want progressed reset", i)
		}
		requireLevel(t, g, "conn-a", impl.LevelNormal)
	}
	conn, ok := g.ConnStateOf("conn-a")
	if !ok || conn.TotalResets != 4 || conn.ImmediateResets != 0 {
		t.Fatalf("connection after progressed resets = %+v, %v; want four resets without immediates", conn, ok)
	}
}

func TestImmediateResetsEscalate(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	want := []string{impl.LevelNormal, impl.LevelWarning, impl.LevelRestricted, impl.LevelRestricted}
	for i, level := range want {
		id := "r-" + string(rune('a'+i))
		openStream(t, g, "conn-a", id)
		resetStream(t, g, id, 0)
		requireLevel(t, g, "conn-a", level)
	}
	conn, ok := g.ConnStateOf("conn-a")
	if !ok || conn.ImmediateResets != 4 || conn.TotalResets != 4 || conn.OpenStreams != 0 {
		t.Fatalf("connection after immediate resets = %+v, %v; want four immediate resets", conn, ok)
	}
}

func TestWindowDilutionPreventsEscalation(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	for _, id := range []string{"r1", "r2"} {
		openStream(t, g, "conn-a", id)
		resetStream(t, g, id, 2048)
	}
	requireLevel(t, g, "conn-a", impl.LevelNormal)
	openStream(t, g, "conn-a", "r3")
	resetStream(t, g, "r3", 0)
	requireLevel(t, g, "conn-a", impl.LevelNormal)
	openStream(t, g, "conn-a", "r4")
	resetStream(t, g, "r4", 0)
	requireLevel(t, g, "conn-a", impl.LevelWarning)
}

func TestWarningLevelCapsConcurrency(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	escalateToWarning(t, g)
	openStream(t, g, "conn-a", "s1")
	openStream(t, g, "conn-a", "s2")
	if _, err := g.OpenStream("conn-a", "s3"); !errors.Is(err, impl.ErrConcurrencyLimited) {
		t.Fatalf("third stream at warning error = %v, want ErrConcurrencyLimited", err)
	}
	decision, err := g.AdmitStream("conn-a")
	if err != nil {
		t.Fatalf("AdmitStream() error = %v", err)
	}
	if decision.Allowed || decision.Level != impl.LevelWarning || decision.ConcurrencyCap != 2 || decision.Remaining != 0 {
		t.Fatalf("admit decision at warning = %+v, want denied with cap 2", decision)
	}
}

func TestRestrictedLevelAndProgressiveLift(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	for i := 0; i < 3; i++ {
		id := "r-" + string(rune('a'+i))
		openStream(t, g, "conn-a", id)
		resetStream(t, g, id, 0)
	}
	state := requireLevel(t, g, "conn-a", impl.LevelRestricted)
	if state.ConcurrencyCap != 1 {
		t.Fatalf("restricted cap = %d, want 1", state.ConcurrencyCap)
	}
	openStream(t, g, "conn-a", "s1")
	if _, err := g.OpenStream("conn-a", "s2"); !errors.Is(err, impl.ErrConcurrencyLimited) {
		t.Fatalf("second stream at restricted error = %v, want ErrConcurrencyLimited", err)
	}
	completeStream(t, g, "s1")
	state = requireLevel(t, g, "conn-a", impl.LevelRestricted)
	if state.ConsecutiveCompletions != 1 {
		t.Fatalf("consecutive completions = %d, want 1", state.ConsecutiveCompletions)
	}
	openStream(t, g, "conn-a", "s2")
	completeStream(t, g, "s2")
	state = requireLevel(t, g, "conn-a", impl.LevelWarning)
	if state.ConcurrencyCap != 2 {
		t.Fatalf("warning cap after lift = %d, want 2", state.ConcurrencyCap)
	}
	openStream(t, g, "conn-a", "s3")
	openStream(t, g, "conn-a", "s4")
	completeStream(t, g, "s3")
	requireLevel(t, g, "conn-a", impl.LevelWarning)
	completeStream(t, g, "s4")
	state = requireLevel(t, g, "conn-a", impl.LevelNormal)
	if state.ConcurrencyCap != 4 || state.ConsecutiveCompletions != 0 {
		t.Fatalf("normal state after full lift = %+v, want cap 4 and zero streak", state)
	}
}

func TestLiftStreakBrokenByReset(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	escalateToWarning(t, g)
	openStream(t, g, "conn-a", "c1")
	completeStream(t, g, "c1")
	state := requireLevel(t, g, "conn-a", impl.LevelWarning)
	if state.ConsecutiveCompletions != 1 {
		t.Fatalf("streak after first completion = %d, want 1", state.ConsecutiveCompletions)
	}
	openStream(t, g, "conn-a", "r3")
	resetStream(t, g, "r3", 1024)
	state = requireLevel(t, g, "conn-a", impl.LevelWarning)
	if state.ConsecutiveCompletions != 0 {
		t.Fatalf("streak after reset = %d, want 0", state.ConsecutiveCompletions)
	}
	openStream(t, g, "conn-a", "c2")
	completeStream(t, g, "c2")
	requireLevel(t, g, "conn-a", impl.LevelWarning)
	openStream(t, g, "conn-a", "c3")
	completeStream(t, g, "c3")
	requireLevel(t, g, "conn-a", impl.LevelNormal)
}

func TestStreamStateRules(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	openStream(t, g, "conn-a", "s1")
	resetStream(t, g, "s1", 1024)
	if _, err := g.CompleteStream("s1"); !errors.Is(err, impl.ErrStreamState) {
		t.Fatalf("complete after reset error = %v, want ErrStreamState", err)
	}
	again := resetStream(t, g, "s1", 0)
	if again.State != impl.StreamReset || again.ImmediateReset {
		t.Fatalf("second reset = %+v, want the first reset conclusion", again)
	}
	openStream(t, g, "conn-a", "s2")
	completeStream(t, g, "s2")
	if _, err := g.ResetStream("s2", 0); !errors.Is(err, impl.ErrStreamState) {
		t.Fatalf("reset after complete error = %v, want ErrStreamState", err)
	}
	if _, err := g.ResetStream("s-missing", 0); !errors.Is(err, impl.ErrStreamNotFound) {
		t.Fatalf("unknown stream error = %v, want ErrStreamNotFound", err)
	}
}

func TestConcurrentCompleteCountsOnce(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	openStream(t, g, "conn-a", "s1")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	records := make(chan impl.StreamRecord, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			record, err := g.CompleteStream("s1")
			records <- record
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	close(records)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent CompleteStream error = %v", err)
		}
	}
	for record := range records {
		if record.State != impl.StreamCompleted {
			t.Fatalf("concurrent completion = %+v, want completed", record)
		}
	}
	conn, ok := g.ConnStateOf("conn-a")
	if !ok || conn.TotalCompleted != 1 || conn.OpenStreams != 0 {
		t.Fatalf("connection after concurrent completions = %+v, %v; want one completion", conn, ok)
	}
}

func TestConcurrentOpenRespectsCap(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := g.OpenStream("conn-a", "st-"+string(rune('a'+index)))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	opened := 0
	limited := 0
	for err := range errs {
		switch {
		case err == nil:
			opened++
		case errors.Is(err, impl.ErrConcurrencyLimited):
			limited++
		default:
			t.Fatalf("concurrent OpenStream error = %v, want nil or ErrConcurrencyLimited", err)
		}
	}
	if opened != 4 || limited != workers-4 {
		t.Fatalf("open results = %d opened and %d limited, want 4 and %d", opened, limited, workers-4)
	}
	conn, ok := g.ConnStateOf("conn-a")
	if !ok || conn.OpenStreams != 4 {
		t.Fatalf("connection after concurrent opens = %+v, %v; want four open streams", conn, ok)
	}
}

func TestCloseConnection(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	registerConn(t, g, "conn-b")
	openStream(t, g, "conn-a", "a1")
	openStream(t, g, "conn-a", "a2")
	openStream(t, g, "conn-b", "b1")
	closed, err := g.CloseConnection("conn-a")
	if err != nil {
		t.Fatalf("CloseConnection(conn-a) error = %v", err)
	}
	if closed.State != impl.ConnClosed || closed.OpenStreams != 0 {
		t.Fatalf("closed connection = %+v, want closed with no open streams", closed)
	}
	again, err := g.CloseConnection("conn-a")
	if err != nil {
		t.Fatalf("second CloseConnection(conn-a) error = %v", err)
	}
	if again.State != impl.ConnClosed {
		t.Fatalf("second close = %+v, want closed", again)
	}
	if _, err := g.OpenStream("conn-a", "a3"); !errors.Is(err, impl.ErrConnClosed) {
		t.Fatalf("open on closed connection error = %v, want ErrConnClosed", err)
	}
	if _, err := g.AdmitStream("conn-a"); !errors.Is(err, impl.ErrConnClosed) {
		t.Fatalf("admit on closed connection error = %v, want ErrConnClosed", err)
	}
	other := requireLevel(t, g, "conn-b", impl.LevelNormal)
	if other.ConcurrencyCap != 4 || other.OpenStreams != 1 {
		t.Fatalf("other connection = %+v, want normal with one open stream", other)
	}
	openStream(t, g, "conn-b", "b2")
}

func TestSnapshotRestoreKeepsLevelAndStreak(t *testing.T) {
	g := newGuard(t)
	registerConn(t, g, "conn-a")
	escalateToWarning(t, g)
	openStream(t, g, "conn-a", "c1")
	completeStream(t, g, "c1")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newGuard(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	state := requireLevel(t, restored, "conn-a", impl.LevelWarning)
	if state.ConcurrencyCap != 2 || state.ConsecutiveCompletions != 1 || state.LiftStreak != 2 {
		t.Fatalf("restored level = %+v, want warning with one completion towards lift", state)
	}
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	state = requireLevel(t, restored, "conn-a", impl.LevelWarning)
	if state.ConsecutiveCompletions != 1 {
		t.Fatalf("streak after bad restore = %d, want 1", state.ConsecutiveCompletions)
	}
	openStream(t, restored, "conn-a", "c2")
	completeStream(t, restored, "c2")
	state = requireLevel(t, restored, "conn-a", impl.LevelNormal)
	if state.ConcurrencyCap != 4 {
		t.Fatalf("cap after lift = %d, want 4", state.ConcurrencyCap)
	}
}
