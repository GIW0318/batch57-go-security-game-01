package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-08"
)

func newGuard() *impl.RootSwitchGuard {
	return impl.NewRootSwitchGuard(impl.GuardConfig{MaxHandles: 8, MaxPathDepth: 6})
}

func openHandle(t *testing.T, g *impl.RootSwitchGuard, handleID, path, kind string) impl.Handle {
	t.Helper()
	handle, err := g.OpenHandle(handleID, path, kind)
	if err != nil {
		t.Fatalf("OpenHandle(%q, %q, %q) failed: %v", handleID, path, kind, err)
	}
	return handle
}

func requestSwitch(t *testing.T, g *impl.RootSwitchGuard, requestID, newRoot, workDir string) impl.Request {
	t.Helper()
	request, err := g.RequestSwitch(requestID, newRoot, workDir)
	if err != nil {
		t.Fatalf("RequestSwitch(%q, %q, %q) failed: %v", requestID, newRoot, workDir, err)
	}
	return request
}

func TestOpenHandleValidation(t *testing.T) {
	g := newGuard()
	if _, err := g.OpenHandle("  ", "/srv/app", impl.HandleDir); !errors.Is(err, impl.ErrInvalidHandle) {
		t.Fatalf("blank handle error = %v, want ErrInvalidHandle", err)
	}
	if _, err := g.OpenHandle("h-1", "/srv/app", "socket"); !errors.Is(err, impl.ErrInvalidHandle) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidHandle", err)
	}
	if _, err := g.OpenHandle("h-1", "srv/app", impl.HandleDir); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("relative path error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.OpenHandle("h-1", "/srv/../etc", impl.HandleDir); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("parent segment error = %v, want ErrInvalidPath", err)
	}
	handle := openHandle(t, g, "h-1", "//srv//app//", impl.HandleDir)
	if handle.Path != "/srv/app" || handle.State != impl.HandleOpen {
		t.Fatalf("handle = %+v, want normalized open path", handle)
	}
	if _, err := g.OpenHandle("h-1", "/srv/app", impl.HandleDir); !errors.Is(err, impl.ErrHandleExists) {
		t.Fatalf("duplicate handle error = %v, want ErrHandleExists", err)
	}
	deep := impl.NewRootSwitchGuard(impl.GuardConfig{MaxHandles: 1, MaxPathDepth: 2})
	if _, err := deep.OpenHandle("h-1", "/a/b/c", impl.HandleDir); !errors.Is(err, impl.ErrPathDepth) {
		t.Fatalf("deep path error = %v, want ErrPathDepth", err)
	}
	openHandle(t, deep, "h-1", "/a/b", impl.HandleDir)
	if _, err := deep.OpenHandle("h-2", "/a/c", impl.HandleFile); !errors.Is(err, impl.ErrHandleLimit) {
		t.Fatalf("handle over limit error = %v, want ErrHandleLimit", err)
	}
}

func TestCloseHandleRules(t *testing.T) {
	g := newGuard()
	if _, err := g.CloseHandle("h-x"); !errors.Is(err, impl.ErrHandleNotFound) {
		t.Fatalf("close unknown handle error = %v, want ErrHandleNotFound", err)
	}
	openHandle(t, g, "h-1", "/srv/app/data", impl.HandleDir)
	closed, err := g.CloseHandle("h-1")
	if err != nil {
		t.Fatalf("CloseHandle(h-1) failed: %v", err)
	}
	if closed.State != impl.HandleClosed {
		t.Fatalf("closed handle = %+v, want closed", closed)
	}
	if _, err := g.CloseHandle("h-1"); !errors.Is(err, impl.ErrHandleState) {
		t.Fatalf("second close error = %v, want ErrHandleState", err)
	}
}

func TestRequestSwitchValidation(t *testing.T) {
	g := newGuard()
	if _, err := g.RequestSwitch("  ", "/srv/app", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RequestSwitch("r-1", "", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank root error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RequestSwitch("r-1", "srv/app", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("relative root error = %v, want ErrInvalidRequest", err)
	}
	request := requestSwitch(t, g, "r-1", "/srv//app/", "")
	if request.NewRoot != "/srv/app" || request.State != impl.RequestRequested {
		t.Fatalf("request = %+v, want normalized root and requested state", request)
	}
	if _, err := g.RequestSwitch("r-1", "/srv/app", ""); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate request error = %v, want ErrRequestExists", err)
	}
	if _, err := g.RequestSwitch("r-2", "/srv/app", ""); !errors.Is(err, impl.ErrRequestBusy) {
		t.Fatalf("busy request error = %v, want ErrRequestBusy", err)
	}
	if _, err := g.AbortSwitch("r-1"); err != nil {
		t.Fatalf("AbortSwitch(r-1) failed: %v", err)
	}
	if _, err := g.RequestSwitch("r-2", "/srv/app", ""); err != nil {
		t.Fatalf("request after abort failed: %v", err)
	}
}

func TestCheckOwnershipClassifiesHandles(t *testing.T) {
	g := newGuard()
	openHandle(t, g, "h-1", "/srv/app/data", impl.HandleDir)
	openHandle(t, g, "h-2", "/srv/app/file.txt", impl.HandleFile)
	openHandle(t, g, "h-3", "/tmp/cache", impl.HandleDir)
	requestSwitch(t, g, "r-1", "/srv/app", "")
	report, err := g.CheckOwnership("r-1")
	if err != nil {
		t.Fatalf("CheckOwnership failed: %v", err)
	}
	if len(report.Inside) != 2 || report.Inside[0] != "h-1" || report.Inside[1] != "h-2" {
		t.Fatalf("inside handles = %+v, want h-1 and h-2", report.Inside)
	}
	if len(report.Outside) != 1 || report.Outside[0] != "h-3" {
		t.Fatalf("outside handles = %+v, want h-3", report.Outside)
	}
	if report.Clean {
		t.Fatalf("report = %+v, want dirty", report)
	}
	request, ok := g.RequestOf("r-1")
	if !ok || request.State != impl.RequestBlocked || len(request.Blockers) != 1 || request.Blockers[0] != "h-3" {
		t.Fatalf("request after check = %+v, %v; want blocked by h-3", request, ok)
	}
	if _, err := g.CheckOwnership("r-x"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("check unknown request error = %v, want ErrRequestNotFound", err)
	}
}

func TestCommitBlockedByExternalHandle(t *testing.T) {
	g := newGuard()
	openHandle(t, g, "h-1", "/srv/app/data", impl.HandleDir)
	openHandle(t, g, "h-2", "/tmp/cache", impl.HandleDir)
	requestSwitch(t, g, "r-1", "/srv/app", "/srv/app/data")
	result, err := g.CommitSwitch("r-1")
	if !errors.Is(err, impl.ErrExternalHandles) {
		t.Fatalf("blocked commit error = %v, want ErrExternalHandles", err)
	}
	if result.Switched {
		t.Fatalf("blocked commit result = %+v, want not switched", result)
	}
	if len(result.Blockers) != 1 || result.Blockers[0] != "h-2" {
		t.Fatalf("blockers = %+v, want h-2", result.Blockers)
	}
	if got := g.Root(); got != "/" {
		t.Fatalf("root after blocked commit = %q, want /", got)
	}
	request, _ := g.RequestOf("r-1")
	if request.State == impl.RequestCommitted {
		t.Fatalf("request after blocked commit = %+v, want not committed", request)
	}
}

func TestCloseExternalHandlesThenCommit(t *testing.T) {
	g := newGuard()
	openHandle(t, g, "h-1", "/srv/app/data", impl.HandleDir)
	openHandle(t, g, "h-2", "/tmp/cache", impl.HandleFile)
	requestSwitch(t, g, "r-1", "/srv/app", "")
	closed, err := g.CloseExternalHandles("r-1")
	if err != nil {
		t.Fatalf("CloseExternalHandles failed: %v", err)
	}
	if closed != 1 {
		t.Fatalf("closed handles = %d, want 1", closed)
	}
	report, err := g.CheckOwnership("r-1")
	if err != nil {
		t.Fatalf("CheckOwnership after close failed: %v", err)
	}
	if !report.Clean || len(report.Outside) != 0 {
		t.Fatalf("report after close = %+v, want clean", report)
	}
	result, err := g.CommitSwitch("r-1")
	if err != nil {
		t.Fatalf("CommitSwitch failed: %v", err)
	}
	if !result.Switched || result.OldRoot != "/" || result.NewRoot != "/srv/app" {
		t.Fatalf("switch result = %+v, want / -> /srv/app", result)
	}
	if result.WorkDir != "/srv/app" || result.ClosedHandles != 1 {
		t.Fatalf("switch result = %+v, want workdir /srv/app and one closed handle", result)
	}
	if got := g.Root(); got != "/srv/app" {
		t.Fatalf("root after commit = %q, want /srv/app", got)
	}
	if handle, ok := g.HandleOf("h-1"); !ok || handle.State != impl.HandleOpen {
		t.Fatalf("inside handle after commit = %+v, %v; want open", handle, ok)
	}
}

func TestCommitCorrectsWorkDir(t *testing.T) {
	g := newGuard()
	requestSwitch(t, g, "r-1", "/srv/app", "")
	if _, err := g.CommitSwitch("r-1"); err != nil {
		t.Fatalf("CommitSwitch without workdir failed: %v", err)
	}
	if got := g.WorkDir(); got != "/srv/app" {
		t.Fatalf("workdir after empty workdir commit = %q, want /srv/app", got)
	}
	other := newGuard()
	requestSwitch(t, other, "r-1", "/data/root", "/data/root/logs")
	if _, err := other.CommitSwitch("r-1"); err != nil {
		t.Fatalf("CommitSwitch with workdir failed: %v", err)
	}
	if got := other.WorkDir(); got != "/data/root/logs" {
		t.Fatalf("workdir after explicit commit = %q, want /data/root/logs", got)
	}
}

func TestCommitRejectsWorkDirOutside(t *testing.T) {
	g := newGuard()
	requestSwitch(t, g, "r-1", "/srv/app", "/var/tmp")
	result, err := g.CommitSwitch("r-1")
	if !errors.Is(err, impl.ErrWorkDirOutside) {
		t.Fatalf("workdir outside error = %v, want ErrWorkDirOutside", err)
	}
	if result.Switched {
		t.Fatalf("result = %+v, want not switched", result)
	}
	if got := g.Root(); got != "/" {
		t.Fatalf("root after rejected workdir = %q, want /", got)
	}
	if got := g.WorkDir(); got != "/" {
		t.Fatalf("workdir after rejected commit = %q, want /", got)
	}
	request, _ := g.RequestOf("r-1")
	if request.State == impl.RequestCommitted {
		t.Fatalf("request after rejected workdir = %+v, want not committed", request)
	}
	if _, err := g.AbortSwitch("r-1"); err != nil {
		t.Fatalf("AbortSwitch after rejection failed: %v", err)
	}
}

func TestCommitFailureKeepsRoot(t *testing.T) {
	g := newGuard()
	openHandle(t, g, "h-1", "/tmp/cache", impl.HandleDir)
	requestSwitch(t, g, "r-1", "/srv/app", "")
	for i := 0; i < 3; i++ {
		if _, err := g.CommitSwitch("r-1"); !errors.Is(err, impl.ErrExternalHandles) {
			t.Fatalf("commit attempt %d error = %v, want ErrExternalHandles", i, err)
		}
	}
	if got := g.Root(); got != "/" {
		t.Fatalf("root after repeated failures = %q, want /", got)
	}
	request, _ := g.RequestOf("r-1")
	if request.State != impl.RequestBlocked {
		t.Fatalf("request state = %q, want blocked", request.State)
	}
}

func TestAbortSwitchRules(t *testing.T) {
	g := newGuard()
	if _, err := g.AbortSwitch("r-x"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("abort unknown request error = %v, want ErrRequestNotFound", err)
	}
	requestSwitch(t, g, "r-1", "/srv/app", "")
	aborted, err := g.AbortSwitch("r-1")
	if err != nil {
		t.Fatalf("AbortSwitch failed: %v", err)
	}
	if aborted.State != impl.RequestAborted {
		t.Fatalf("aborted request = %+v, want aborted", aborted)
	}
	if _, err := g.CommitSwitch("r-1"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("commit after abort error = %v, want ErrRequestState", err)
	}
	if _, err := g.AbortSwitch("r-1"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("second abort error = %v, want ErrRequestState", err)
	}
	if _, err := g.CheckOwnership("r-1"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("check after abort error = %v, want ErrRequestState", err)
	}
}

func TestReCommitFails(t *testing.T) {
	g := newGuard()
	requestSwitch(t, g, "r-1", "/srv/app", "")
	if _, err := g.CommitSwitch("r-1"); err != nil {
		t.Fatalf("first CommitSwitch failed: %v", err)
	}
	if _, err := g.CommitSwitch("r-1"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("second CommitSwitch error = %v, want ErrRequestState", err)
	}
	request, _ := g.RequestOf("r-1")
	if request.State != impl.RequestCommitted {
		t.Fatalf("request after second commit = %+v, want committed", request)
	}
}

func TestConcurrentCommitSingleWinner(t *testing.T) {
	g := newGuard()
	openHandle(t, g, "h-1", "/srv/app/data", impl.HandleDir)
	requestSwitch(t, g, "r-1", "/srv/app", "")
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.CommitSwitch("r-1")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrRequestState):
		default:
			t.Fatalf("unexpected concurrent commit error: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("commit winners = %d, want exactly 1", wins)
	}
	if got := g.Root(); got != "/srv/app" {
		t.Fatalf("root after concurrent commit = %q, want /srv/app", got)
	}
}

func TestHandleStatesAfterSwitch(t *testing.T) {
	g := newGuard()
	openHandle(t, g, "h-1", "/srv/app/data", impl.HandleDir)
	openHandle(t, g, "h-2", "/tmp/cache", impl.HandleFile)
	requestSwitch(t, g, "r-1", "/srv/app", "")
	if _, err := g.CloseExternalHandles("r-1"); err != nil {
		t.Fatalf("CloseExternalHandles failed: %v", err)
	}
	if _, err := g.CommitSwitch("r-1"); err != nil {
		t.Fatalf("CommitSwitch failed: %v", err)
	}
	inside, ok := g.HandleOf("h-1")
	if !ok || inside.State != impl.HandleOpen || inside.Kind != impl.HandleDir {
		t.Fatalf("inside handle = %+v, %v; want open dir", inside, ok)
	}
	outside, ok := g.HandleOf("h-2")
	if !ok || outside.State != impl.HandleClosed {
		t.Fatalf("outside handle = %+v, %v; want closed", outside, ok)
	}
	if _, ok := g.HandleOf("h-x"); ok {
		t.Fatalf("HandleOf(h-x) reported a handle")
	}
}

func TestLookups(t *testing.T) {
	g := newGuard()
	if got := g.Root(); got != "/" {
		t.Fatalf("initial root = %q, want /", got)
	}
	if got := g.WorkDir(); got != "/" {
		t.Fatalf("initial workdir = %q, want /", got)
	}
	if _, ok := g.RequestOf("r-x"); ok {
		t.Fatalf("RequestOf(r-x) reported a request")
	}
	if _, ok := g.HandleOf("h-x"); ok {
		t.Fatalf("HandleOf(h-x) reported a handle")
	}
	requestSwitch(t, g, "r-1", "/srv/app", "/srv/app/logs")
	request, ok := g.RequestOf("r-1")
	if !ok || request.NewRoot != "/srv/app" || request.WorkDir != "/srv/app/logs" {
		t.Fatalf("RequestOf(r-1) = %+v, %v; want normalized root and workdir", request, ok)
	}
}

func TestSnapshotRestore(t *testing.T) {
	g := newGuard()
	openHandle(t, g, "h-1", "/srv/app/data", impl.HandleDir)
	openHandle(t, g, "h-2", "/tmp/cache", impl.HandleDir)
	requestSwitch(t, g, "r-1", "/srv/app", "/srv/app/data")
	if _, err := g.CloseExternalHandles("r-1"); err != nil {
		t.Fatalf("CloseExternalHandles failed: %v", err)
	}
	if _, err := g.CommitSwitch("r-1"); err != nil {
		t.Fatalf("CommitSwitch failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewRootSwitchGuard(impl.GuardConfig{MaxHandles: 1, MaxPathDepth: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Root(); got != "/srv/app" {
		t.Fatalf("restored root = %q, want /srv/app", got)
	}
	if got := restored.WorkDir(); got != "/srv/app/data" {
		t.Fatalf("restored workdir = %q, want /srv/app/data", got)
	}
	handle, ok := restored.HandleOf("h-1")
	if !ok || handle.State != impl.HandleOpen {
		t.Fatalf("restored inside handle = %+v, %v; want open", handle, ok)
	}
	request, ok := restored.RequestOf("r-1")
	if !ok || request.State != impl.RequestCommitted {
		t.Fatalf("restored request = %+v, %v; want committed", request, ok)
	}
	if err := restored.Restore([]byte("not json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Root(); got != "/srv/app" {
		t.Fatalf("root after bad restore = %q, want /srv/app kept", got)
	}
}
