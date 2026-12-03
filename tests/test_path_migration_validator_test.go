package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-08"
)

func newValidator() *impl.PathMigrationValidator {
	return impl.NewPathMigrationValidator(impl.PathConfig{
		MaxPathsPerConn:   4,
		MaxProbesPerConn:  4,
		ProbeWindow:       5,
		UnverifiedByteCap: 100,
		DeprecationWindow: 10,
	})
}

func registerPath(t *testing.T, v *impl.PathMigrationValidator, connID, pathID, addr string) impl.Path {
	t.Helper()
	path, err := v.RegisterPath(connID, pathID, addr)
	if err != nil {
		t.Fatalf("RegisterPath(%q, %q, %q) failed: %v", connID, pathID, addr, err)
	}
	return path
}

func issueToken(t *testing.T, v *impl.PathMigrationValidator, connID, pathID string, tick uint64) impl.ProbeToken {
	t.Helper()
	token, err := v.IssueProbeToken(connID, pathID, tick)
	if err != nil {
		t.Fatalf("IssueProbeToken(%q, %q) failed: %v", connID, pathID, err)
	}
	return token
}

func verifyPath(t *testing.T, v *impl.PathMigrationValidator, connID, pathID string, tick uint64) impl.Path {
	t.Helper()
	token := issueToken(t, v, connID, pathID, tick)
	path, err := v.SubmitProbe(connID, pathID, token.Value, tick)
	if err != nil {
		t.Fatalf("SubmitProbe(%q, %q) failed: %v", connID, pathID, err)
	}
	return path
}

func TestRegisterPathValidation(t *testing.T) {
	v := newValidator()
	if _, err := v.RegisterPath("", "p-1", "/addr"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank connection error = %v, want ErrInvalidPath", err)
	}
	first := registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	if first.State != impl.PathActive {
		t.Fatalf("first path = %+v, want active", first)
	}
	conn, ok := v.ConnectionOf("c-1")
	if !ok || conn.State != impl.ConnStable || conn.ActivePathID != "p-0" || conn.Generation != 1 {
		t.Fatalf("connection = %+v, %v; want stable with p-0 at generation 1", conn, ok)
	}
	second := registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	if second.State != impl.PathCandidate {
		t.Fatalf("second path = %+v, want candidate", second)
	}
	if _, err := v.RegisterPath("c-1", "p-0", "10.0.0.2:9000"); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate path error = %v, want ErrPathExists", err)
	}
	registerPath(t, v, "c-1", "p-2", "10.0.0.1:9002")
	registerPath(t, v, "c-1", "p-3", "10.0.0.1:9003")
	if _, err := v.RegisterPath("c-1", "p-4", "10.0.0.1:9004"); !errors.Is(err, impl.ErrPathLimit) {
		t.Fatalf("path over limit error = %v, want ErrPathLimit", err)
	}
}

func TestIssueProbeTokenRules(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	if _, err := v.IssueProbeToken("c-1", "p-0", 10); !errors.Is(err, impl.ErrPathState) {
		t.Fatalf("probe on active path error = %v, want ErrPathState", err)
	}
	token := issueToken(t, v, "c-1", "p-1", 10)
	if token.Value == "" || token.ConnID != "c-1" || token.PathID != "p-1" {
		t.Fatalf("token = %+v, want bound to c-1/p-1", token)
	}
	path, ok := v.PathOf("c-1", "p-1")
	if !ok || path.State != impl.PathProbing {
		t.Fatalf("path after token = %+v, %v; want probing", path, ok)
	}
	conn, _ := v.ConnectionOf("c-1")
	if conn.Probes != 1 {
		t.Fatalf("connection probes = %d, want 1", conn.Probes)
	}
	if _, err := v.IssueProbeToken("c-1", "p-9", 10); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("probe on unknown path error = %v, want ErrPathNotFound", err)
	}
	capped := impl.NewPathMigrationValidator(impl.PathConfig{
		MaxPathsPerConn: 2, MaxProbesPerConn: 2, ProbeWindow: 5,
		UnverifiedByteCap: 10, DeprecationWindow: 5,
	})
	registerPath(t, capped, "c-1", "p-0", "a")
	registerPath(t, capped, "c-1", "p-1", "b")
	issueToken(t, capped, "c-1", "p-1", 1)
	issueToken(t, capped, "c-1", "p-1", 2)
	if _, err := capped.IssueProbeToken("c-1", "p-1", 3); !errors.Is(err, impl.ErrProbeBudget) {
		t.Fatalf("probe over budget error = %v, want ErrProbeBudget", err)
	}
}

func TestSubmitProbeMarksVerified(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	token := issueToken(t, v, "c-1", "p-1", 20)
	path, err := v.SubmitProbe("c-1", "p-1", token.Value, 22)
	if err != nil {
		t.Fatalf("SubmitProbe failed: %v", err)
	}
	if path.State != impl.PathVerified {
		t.Fatalf("path after probe = %+v, want verified", path)
	}
	migration, err := v.BeginMigration("c-1")
	if err != nil {
		t.Fatalf("BeginMigration after verification failed: %v", err)
	}
	if migration.Generation != 2 || migration.FromPathID != "p-0" {
		t.Fatalf("migration = %+v, want generation 2 from p-0", migration)
	}
}

func TestSubmitProbeRejectsWrongReusedExpired(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	token := issueToken(t, v, "c-1", "p-1", 30)
	if _, err := v.SubmitProbe("c-1", "p-1", "forged", 30); !errors.Is(err, impl.ErrProbeTokenMismatch) {
		t.Fatalf("forged token error = %v, want ErrProbeTokenMismatch", err)
	}
	if _, err := v.SubmitProbe("c-1", "p-1", token.Value, 35); !errors.Is(err, impl.ErrProbeExpired) {
		t.Fatalf("late token error = %v, want ErrProbeExpired", err)
	}
	registerPath(t, v, "c-1", "p-2", "10.0.0.1:9002")
	fresh := issueToken(t, v, "c-1", "p-2", 40)
	if _, err := v.SubmitProbe("c-1", "p-2", fresh.Value, 41); err != nil {
		t.Fatalf("first valid probe failed: %v", err)
	}
	if _, err := v.SubmitProbe("c-1", "p-2", fresh.Value, 42); !errors.Is(err, impl.ErrProbeUsed) {
		t.Fatalf("reused token error = %v, want ErrProbeUsed", err)
	}
}

func TestBeginMigrationRules(t *testing.T) {
	v := newValidator()
	if _, err := v.BeginMigration("c-x"); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("unknown connection error = %v, want ErrConnectionNotFound", err)
	}
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	if _, err := v.BeginMigration("c-1"); !errors.Is(err, impl.ErrNoVerifiedPath) {
		t.Fatalf("migration without verified path error = %v, want ErrNoVerifiedPath", err)
	}
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	verifyPath(t, v, "c-1", "p-1", 10)
	first, err := v.BeginMigration("c-1")
	if err != nil {
		t.Fatalf("first BeginMigration failed: %v", err)
	}
	if first.Generation != 2 {
		t.Fatalf("migration generation = %d, want 2", first.Generation)
	}
	if _, err := v.BeginMigration("c-1"); !errors.Is(err, impl.ErrMigrationInProgress) {
		t.Fatalf("second BeginMigration error = %v, want ErrMigrationInProgress", err)
	}
}

func TestCommitRequiresVerifiedAndMigrating(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	registerPath(t, v, "c-1", "p-2", "10.0.0.1:9002")
	if _, err := v.CommitPath("c-1", "p-1", 10); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("commit without migration error = %v, want ErrConnectionState", err)
	}
	verifyPath(t, v, "c-1", "p-1", 10)
	if _, err := v.BeginMigration("c-1"); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	if _, err := v.CommitPath("c-1", "p-2", 11); !errors.Is(err, impl.ErrPathNotVerified) {
		t.Fatalf("commit unverified path error = %v, want ErrPathNotVerified", err)
	}
	if _, err := v.CommitPath("c-1", "p-9", 11); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("commit unknown path error = %v, want ErrPathNotFound", err)
	}
	if _, err := v.CommitPath("c-1", "p-1", 12); err != nil {
		t.Fatalf("CommitPath failed: %v", err)
	}
	if _, err := v.CommitPath("c-1", "p-1", 13); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("second commit error = %v, want ErrConnectionState", err)
	}
	if _, err := v.CommitPath("c-x", "p-1", 13); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("commit on unknown connection error = %v, want ErrConnectionNotFound", err)
	}
}

func TestCommitSwitchesAndDeprecates(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	verifyPath(t, v, "c-1", "p-1", 10)
	if _, err := v.BeginMigration("c-1"); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	result, err := v.CommitPath("c-1", "p-1", 100)
	if err != nil {
		t.Fatalf("CommitPath failed: %v", err)
	}
	if !result.Switched || result.OldPathID != "p-0" || result.ActivePathID != "p-1" || result.Generation != 2 {
		t.Fatalf("switch result = %+v, want p-0 -> p-1 at generation 2", result)
	}
	conn, _ := v.ConnectionOf("c-1")
	if conn.State != impl.ConnStable || conn.ActivePathID != "p-1" || conn.Generation != 2 {
		t.Fatalf("connection after switch = %+v, want stable on p-1 at generation 2", conn)
	}
	oldPath, ok := v.PathOf("c-1", "p-0")
	if !ok || oldPath.State != impl.PathDeprecated || oldPath.DeprecatedTick != 100 {
		t.Fatalf("old path = %+v, %v; want deprecated at tick 100", oldPath, ok)
	}
	deprecated := v.DeprecatedPaths("c-1")
	if len(deprecated) != 1 || deprecated[0].ID != "p-0" {
		t.Fatalf("deprecated paths = %+v, want [p-0]", deprecated)
	}
	if got := v.DeprecatedPaths("c-x"); len(got) != 0 {
		t.Fatalf("deprecated paths of unknown connection = %+v, want empty", got)
	}
}

func TestAbortMigration(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	verifyPath(t, v, "c-1", "p-1", 10)
	if _, err := v.BeginMigration("c-1"); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	conn, err := v.AbortMigration("c-1")
	if err != nil {
		t.Fatalf("AbortMigration failed: %v", err)
	}
	if conn.State != impl.ConnStable || conn.ActivePathID != "p-0" || conn.Generation != 1 {
		t.Fatalf("connection after abort = %+v, want stable on p-0 at generation 1", conn)
	}
	if _, err := v.CommitPath("c-1", "p-1", 11); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("commit after abort error = %v, want ErrConnectionState", err)
	}
	if _, err := v.AbortMigration("c-1"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("second abort error = %v, want ErrConnectionState", err)
	}
}

func TestAcceptBytesActive(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	accepted, err := v.AcceptBytes("c-1", "p-0", 500, 10)
	if err != nil {
		t.Fatalf("AcceptBytes on active path failed: %v", err)
	}
	if accepted != 500 {
		t.Fatalf("accepted bytes on active path = %d, want 500", accepted)
	}
	if _, err := v.AcceptBytes("c-1", "p-0", -1, 10); !errors.Is(err, impl.ErrInvalidBytes) {
		t.Fatalf("negative bytes error = %v, want ErrInvalidBytes", err)
	}
	if _, err := v.AcceptBytes("c-1", "p-9", 1, 10); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("bytes on unknown path error = %v, want ErrPathNotFound", err)
	}
}

func TestAcceptBytesUnverifiedCap(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	accepted, err := v.AcceptBytes("c-1", "p-1", 60, 10)
	if err != nil || accepted != 60 {
		t.Fatalf("AcceptBytes within cap = %d, %v; want 60 accepted", accepted, err)
	}
	accepted, err = v.AcceptBytes("c-1", "p-1", 50, 11)
	if !errors.Is(err, impl.ErrUnverifiedBudget) {
		t.Fatalf("AcceptBytes over cap error = %v, want ErrUnverifiedBudget", err)
	}
	if accepted != 0 {
		t.Fatalf("accepted bytes over cap = %d, want 0", accepted)
	}
	path, ok := v.PathOf("c-1", "p-1")
	if !ok || path.Bytes != 60 {
		t.Fatalf("path bytes after rejected batch = %+v, %v; want 60 kept", path, ok)
	}
	conn, _ := v.ConnectionOf("c-1")
	if conn.ActivePathID != "p-0" {
		t.Fatalf("active path after rejected batch = %q, want p-0", conn.ActivePathID)
	}
}

func TestAcceptBytesDeprecatedWindow(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	verifyPath(t, v, "c-1", "p-1", 10)
	if _, err := v.BeginMigration("c-1"); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	if _, err := v.CommitPath("c-1", "p-1", 100); err != nil {
		t.Fatalf("CommitPath failed: %v", err)
	}
	if accepted, err := v.AcceptBytes("c-1", "p-0", 20, 105); err != nil || accepted != 20 {
		t.Fatalf("late bytes inside window = %d, %v; want 20 accepted", accepted, err)
	}
	if accepted, err := v.AcceptBytes("c-1", "p-0", 20, 110); !errors.Is(err, impl.ErrPathDeprecated) || accepted != 0 {
		t.Fatalf("late bytes after window = %d, %v; want 0 and ErrPathDeprecated", accepted, err)
	}
}

func TestConcurrentBeginMigrationSingleWinner(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	verifyPath(t, v, "c-1", "p-1", 10)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.BeginMigration("c-1")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrMigrationInProgress):
		default:
			t.Fatalf("unexpected concurrent error: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("migration winners = %d, want exactly 1", wins)
	}
	conn, _ := v.ConnectionOf("c-1")
	if conn.State != impl.ConnMigrating {
		t.Fatalf("connection state = %q, want migrating", conn.State)
	}
}

func TestCloseConnection(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	conn, err := v.CloseConnection("c-1")
	if err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if conn.State != impl.ConnClosed {
		t.Fatalf("closed connection = %+v, want closed", conn)
	}
	if _, err := v.CloseConnection("c-1"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("second close error = %v, want ErrConnectionState", err)
	}
	if _, err := v.RegisterPath("c-1", "p-2", "10.0.0.1:9002"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("register on closed connection error = %v, want ErrConnectionState", err)
	}
	if _, err := v.IssueProbeToken("c-1", "p-1", 10); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("probe on closed connection error = %v, want ErrConnectionState", err)
	}
	if _, err := v.BeginMigration("c-1"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("migration on closed connection error = %v, want ErrConnectionState", err)
	}
	if _, err := v.AcceptBytes("c-1", "p-0", 1, 10); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("bytes on closed connection error = %v, want ErrConnectionState", err)
	}
}

func TestLookups(t *testing.T) {
	v := newValidator()
	if _, ok := v.ConnectionOf("c-x"); ok {
		t.Fatalf("ConnectionOf(c-x) reported a connection")
	}
	if _, ok := v.PathOf("c-x", "p-0"); ok {
		t.Fatalf("PathOf(c-x, p-0) reported a path")
	}
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	if _, ok := v.PathOf("c-1", "p-9"); ok {
		t.Fatalf("PathOf(c-1, p-9) reported a path")
	}
	path, ok := v.PathOf("c-1", "p-0")
	if !ok || path.Addr != "10.0.0.1:9000" {
		t.Fatalf("PathOf(c-1, p-0) = %+v, %v; want the registered address", path, ok)
	}
	conn, ok := v.ConnectionOf("c-1")
	if !ok || conn.ID != "c-1" || conn.Generation != 1 {
		t.Fatalf("ConnectionOf(c-1) = %+v, %v; want generation 1", conn, ok)
	}
}

func TestSnapshotRestore(t *testing.T) {
	v := newValidator()
	registerPath(t, v, "c-1", "p-0", "10.0.0.1:9000")
	registerPath(t, v, "c-1", "p-1", "10.0.0.1:9001")
	verifyPath(t, v, "c-1", "p-1", 10)
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPathMigrationValidator(impl.PathConfig{
		MaxPathsPerConn: 1, MaxProbesPerConn: 1, ProbeWindow: 1,
		UnverifiedByteCap: 1, DeprecationWindow: 1,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	conn, ok := restored.ConnectionOf("c-1")
	if !ok || conn.ActivePathID != "p-0" || conn.Generation != 1 || conn.State != impl.ConnStable {
		t.Fatalf("restored connection = %+v, %v; want stable on p-0 at generation 1", conn, ok)
	}
	path, ok := restored.PathOf("c-1", "p-1")
	if !ok || path.State != impl.PathVerified {
		t.Fatalf("restored candidate = %+v, %v; want verified", path, ok)
	}
	if _, err := restored.BeginMigration("c-1"); err != nil {
		t.Fatalf("BeginMigration after restore failed: %v", err)
	}
	result, err := restored.CommitPath("c-1", "p-1", 200)
	if err != nil {
		t.Fatalf("CommitPath after restore failed: %v", err)
	}
	if result.Generation != 2 || result.ActivePathID != "p-1" {
		t.Fatalf("switch after restore = %+v, want p-1 at generation 2", result)
	}
	if err := restored.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if conn, ok := restored.ConnectionOf("c-1"); !ok || conn.ActivePathID != "p-1" {
		t.Fatalf("connection after bad restore = %+v, %v; want p-1 kept", conn, ok)
	}
}
