package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-04"
)

func newScopeTree(t *testing.T) *impl.SubreaperScope {
	t.Helper()
	return impl.NewSubreaperScope()
}

func addProcess(t *testing.T, s *impl.SubreaperScope, pid int) impl.ProcessNode {
	t.Helper()
	node, err := s.RegisterProcess(pid)
	if err != nil {
		t.Fatalf("RegisterProcess(%d) failed: %v", pid, err)
	}
	return node
}

func attachChild(t *testing.T, s *impl.SubreaperScope, parentPID, childPID int) impl.ProcessNode {
	t.Helper()
	node, err := s.AttachChild(parentPID, childPID)
	if err != nil {
		t.Fatalf("AttachChild(%d, %d) failed: %v", parentPID, childPID, err)
	}
	return node
}

func markSubreaper(t *testing.T, s *impl.SubreaperScope, pid int) impl.ProcessNode {
	t.Helper()
	node, err := s.MarkSubreaper(pid)
	if err != nil {
		t.Fatalf("MarkSubreaper(%d) failed: %v", pid, err)
	}
	return node
}

func exitProcess(t *testing.T, s *impl.SubreaperScope, pid int) impl.ExitResult {
	t.Helper()
	result, err := s.Exit(pid)
	if err != nil {
		t.Fatalf("Exit(%d) failed: %v", pid, err)
	}
	return result
}

func TestRegisterProcessValidation(t *testing.T) {
	s := newScopeTree(t)
	if _, err := s.RegisterProcess(0); !errors.Is(err, impl.ErrInvalidPID) {
		t.Fatalf("pid 0 error = %v, want ErrInvalidPID", err)
	}
	if _, err := s.RegisterProcess(-3); !errors.Is(err, impl.ErrInvalidPID) {
		t.Fatalf("negative pid error = %v, want ErrInvalidPID", err)
	}
	node := addProcess(t, s, 1)
	if node.State != impl.ProcessRunning || node.ParentPID != 0 || node.Generation != 0 {
		t.Fatalf("registered node = %+v, want running root at generation 0", node)
	}
	if _, err := s.RegisterProcess(1); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate pid error = %v, want ErrProcessExists", err)
	}
	if got, ok := s.TreeNode(1); !ok || got.PID != 1 {
		t.Fatalf("TreeNode(1) = %+v, %v; want found", got, ok)
	}
	if _, ok := s.TreeNode(2); ok {
		t.Fatalf("TreeNode(2) found, want missing")
	}
}

func TestAttachChildValidation(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	if _, err := s.AttachChild(9, 2); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrProcessNotFound", err)
	}
	if _, err := s.AttachChild(1, 1); !errors.Is(err, impl.ErrSelfParent) {
		t.Fatalf("self parent error = %v, want ErrSelfParent", err)
	}
	child := attachChild(t, s, 1, 2)
	if child.ParentPID != 1 || child.State != impl.ProcessRunning || child.Generation != 0 {
		t.Fatalf("attached child = %+v, want running under 1", child)
	}
	if _, err := s.AttachChild(2, 1); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("attaching existing process error = %v, want ErrProcessExists", err)
	}
	if _, err := s.AttachChild(2, 0); !errors.Is(err, impl.ErrInvalidPID) {
		t.Fatalf("invalid child pid error = %v, want ErrInvalidPID", err)
	}
}

func TestAttachChildToExitedParentRejected(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	attachChild(t, s, 1, 2)
	exitProcess(t, s, 1)
	addProcess(t, s, 4)
	if _, err := s.AttachChild(1, 4); !errors.Is(err, impl.ErrProcessExited) {
		t.Fatalf("attach to exited parent error = %v, want ErrProcessExited", err)
	}
}

func TestMarkSubreaperOnRunningProcess(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	node := markSubreaper(t, s, 1)
	if !node.Subreaper {
		t.Fatalf("marked node = %+v, want Subreaper true", node)
	}
	again := markSubreaper(t, s, 1)
	if !again.Subreaper {
		t.Fatalf("second mark = %+v, want Subreaper true", again)
	}
	addProcess(t, s, 2)
	exitProcess(t, s, 2)
	if _, err := s.MarkSubreaper(2); !errors.Is(err, impl.ErrProcessExited) {
		t.Fatalf("mark exited process error = %v, want ErrProcessExited", err)
	}
	if _, err := s.MarkSubreaper(7); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("mark unknown process error = %v, want ErrProcessNotFound", err)
	}
}

func TestExitAdoptsToNearestSubreaper(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	markSubreaper(t, s, 1)
	attachChild(t, s, 1, 2)
	markSubreaper(t, s, 2)
	attachChild(t, s, 2, 3)
	markSubreaper(t, s, 3)
	attachChild(t, s, 3, 4)

	result := exitProcess(t, s, 3)
	if len(result.Adoptions) != 1 {
		t.Fatalf("adoptions = %+v, want exactly one", result.Adoptions)
	}
	record := result.Adoptions[0]
	if record.PID != 4 || record.FromParent != 3 || record.ToParent != 2 || record.Generation != 1 {
		t.Fatalf("adoption record = %+v, want 4 from 3 to 2 generation 1", record)
	}
	child, ok := s.TreeNode(4)
	if !ok || child.ParentPID != 2 || child.AdopterPID != 2 || child.Generation != 1 {
		t.Fatalf("adopted child = %+v, %v; want parent 2 generation 1", child, ok)
	}
	exited, _ := s.TreeNode(3)
	if exited.State != impl.ProcessExited {
		t.Fatalf("exited node state = %q, want exited", exited.State)
	}
}

func TestExitFallsBackToNearestRunningAncestor(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	attachChild(t, s, 1, 2)
	attachChild(t, s, 2, 3)

	result := exitProcess(t, s, 2)
	if len(result.Adoptions) != 1 {
		t.Fatalf("adoptions = %+v, want exactly one", result.Adoptions)
	}
	record := result.Adoptions[0]
	if record.PID != 3 || record.ToParent != 1 || record.Generation != 1 {
		t.Fatalf("fallback adoption = %+v, want 3 adopted by 1", record)
	}
	child, ok := s.TreeNode(3)
	if !ok || child.ParentPID != 1 || child.Generation != 1 {
		t.Fatalf("fallback child = %+v, %v; want parent 1", child, ok)
	}
}

func TestExitIsIdempotent(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	markSubreaper(t, s, 1)
	attachChild(t, s, 1, 2)
	attachChild(t, s, 2, 3)

	first := exitProcess(t, s, 2)
	if len(first.Adoptions) != 1 || first.Repeated {
		t.Fatalf("first exit = %+v, want one adoption and not repeated", first)
	}
	second := exitProcess(t, s, 2)
	if len(second.Adoptions) != 1 || !second.Repeated {
		t.Fatalf("second exit = %+v, want same adoption marked repeated", second)
	}
	if second.Adoptions[0] != first.Adoptions[0] {
		t.Fatalf("second exit adoption = %+v, want %+v", second.Adoptions[0], first.Adoptions[0])
	}
	if got := s.Adoptions(); len(got) != 1 {
		t.Fatalf("Adoptions() = %+v, want exactly one record", got)
	}
}

func TestReapOnlyExitedProcess(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	if _, err := s.Reap(1); !errors.Is(err, impl.ErrProcessState) {
		t.Fatalf("reap running error = %v, want ErrProcessState", err)
	}
	exitProcess(t, s, 1)
	reaped, err := s.Reap(1)
	if err != nil {
		t.Fatalf("Reap(1) failed: %v", err)
	}
	if reaped.State != impl.ProcessReaped {
		t.Fatalf("reaped state = %q, want reaped", reaped.State)
	}
	again, err := s.Reap(1)
	if err != nil {
		t.Fatalf("second Reap(1) failed: %v", err)
	}
	if again.State != impl.ProcessReaped {
		t.Fatalf("second reap state = %q, want reaped", again.State)
	}
	if _, err := s.Reap(9); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("reap unknown error = %v, want ErrProcessNotFound", err)
	}
}

func TestFreezeScopeCapturesDepthLimitedMembers(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	attachChild(t, s, 1, 2)
	attachChild(t, s, 2, 3)
	attachChild(t, s, 3, 4)

	if _, err := s.OpenScope("s-wide", 1, 2); err != nil {
		t.Fatalf("OpenScope(s-wide) failed: %v", err)
	}
	frozen, err := s.FreezeScope("s-wide")
	if err != nil {
		t.Fatalf("FreezeScope(s-wide) failed: %v", err)
	}
	if len(frozen.Members) != 3 || frozen.Members[0] != 1 || frozen.Members[1] != 2 || frozen.Members[2] != 3 {
		t.Fatalf("frozen members = %v, want [1 2 3]", frozen.Members)
	}
	if frozen.State != impl.ScopeFrozen {
		t.Fatalf("frozen state = %q, want frozen", frozen.State)
	}
	again, err := s.FreezeScope("s-wide")
	if err != nil {
		t.Fatalf("second FreezeScope failed: %v", err)
	}
	if len(again.Members) != 3 {
		t.Fatalf("second freeze members = %v, want 3 members", again.Members)
	}

	if _, err := s.OpenScope("s-root", 1, 0); err != nil {
		t.Fatalf("OpenScope(s-root) failed: %v", err)
	}
	rootOnly, err := s.FreezeScope("s-root")
	if err != nil {
		t.Fatalf("FreezeScope(s-root) failed: %v", err)
	}
	if len(rootOnly.Members) != 1 || rootOnly.Members[0] != 1 {
		t.Fatalf("root-only members = %v, want [1]", rootOnly.Members)
	}
}

func TestScopeValidation(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	if _, err := s.OpenScope("  ", 1, 1); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("blank scope error = %v, want ErrInvalidScope", err)
	}
	if _, err := s.OpenScope("s", 1, -1); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("negative depth error = %v, want ErrInvalidScope", err)
	}
	if _, err := s.OpenScope("s", 9, 1); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown root error = %v, want ErrProcessNotFound", err)
	}
	scope, err := s.OpenScope("s", 1, 1)
	if err != nil {
		t.Fatalf("OpenScope(s) failed: %v", err)
	}
	if scope.State != impl.ScopeOpen || scope.RootPID != 1 {
		t.Fatalf("opened scope = %+v, want open rooted at 1", scope)
	}
	if _, err := s.OpenScope("s", 1, 1); !errors.Is(err, impl.ErrScopeExists) {
		t.Fatalf("duplicate scope error = %v, want ErrScopeExists", err)
	}
	if _, err := s.FreezeScope("missing"); !errors.Is(err, impl.ErrScopeNotFound) {
		t.Fatalf("freeze unknown scope error = %v, want ErrScopeNotFound", err)
	}
	if got, ok := s.ScopeState("s"); !ok || got.ID != "s" {
		t.Fatalf("ScopeState(s) = %+v, %v; want found", got, ok)
	}
}

func TestTerminateKillsOnlyScopeMembers(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	attachChild(t, s, 1, 2)
	attachChild(t, s, 2, 3)
	attachChild(t, s, 3, 4)
	if _, err := s.OpenScope("s", 1, 1); err != nil {
		t.Fatalf("OpenScope failed: %v", err)
	}
	report, err := s.Terminate("s")
	if err != nil {
		t.Fatalf("Terminate failed: %v", err)
	}
	if len(report.Killed) != 2 || report.Killed[0] != 1 || report.Killed[1] != 2 {
		t.Fatalf("killed = %v, want [1 2]", report.Killed)
	}
	if !report.Closed {
		t.Fatalf("report = %+v, want closed", report)
	}
	for _, pid := range []int{3, 4} {
		node, ok := s.TreeNode(pid)
		if !ok || node.State != impl.ProcessRunning {
			t.Fatalf("outside process %d = %+v, %v; want running", pid, node, ok)
		}
	}
	for _, pid := range []int{1, 2} {
		node, ok := s.TreeNode(pid)
		if !ok || node.State != impl.ProcessExited {
			t.Fatalf("member %d = %+v, %v; want exited", pid, node, ok)
		}
	}
}

func TestTerminateIsIdempotent(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	attachChild(t, s, 1, 2)
	if _, err := s.OpenScope("s", 1, 5); err != nil {
		t.Fatalf("OpenScope failed: %v", err)
	}
	first, err := s.Terminate("s")
	if err != nil {
		t.Fatalf("first Terminate failed: %v", err)
	}
	if len(first.Killed) != 2 || first.Repeated {
		t.Fatalf("first report = %+v, want two killed and not repeated", first)
	}
	second, err := s.Terminate("s")
	if err != nil {
		t.Fatalf("second Terminate failed: %v", err)
	}
	if len(second.Killed) != 2 || !second.Repeated || !second.Closed {
		t.Fatalf("second report = %+v, want same killed list marked repeated", second)
	}
	if second.Killed[0] != first.Killed[0] || second.Killed[1] != first.Killed[1] {
		t.Fatalf("second killed = %v, want %v", second.Killed, first.Killed)
	}
}

func TestAdoptionsAreRecordedInOrder(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	markSubreaper(t, s, 1)
	attachChild(t, s, 1, 2)
	attachChild(t, s, 1, 3)
	attachChild(t, s, 2, 4)
	attachChild(t, s, 3, 5)

	exitProcess(t, s, 2)
	exitProcess(t, s, 3)
	records := s.Adoptions()
	if len(records) != 2 {
		t.Fatalf("adoptions = %+v, want two records", records)
	}
	if records[0].PID != 4 || records[1].PID != 5 {
		t.Fatalf("adoption order = %v, want 4 then 5", []int{records[0].PID, records[1].PID})
	}
	if records[0].Seq >= records[1].Seq {
		t.Fatalf("adoption sequence = %d then %d, want increasing", records[0].Seq, records[1].Seq)
	}
	for _, record := range records {
		if record.ToParent != 1 || record.Generation != 1 {
			t.Fatalf("record = %+v, want adopted by 1 at generation 1", record)
		}
	}
}

func TestConcurrentExitHasSingleAdoption(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	markSubreaper(t, s, 1)
	attachChild(t, s, 1, 2)
	attachChild(t, s, 2, 3)

	const workers = 12
	var wg sync.WaitGroup
	results := make([]impl.ExitResult, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = s.Exit(2)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if results[i].PID != 2 || len(results[i].Adoptions) != 1 {
			t.Fatalf("worker %d result = %+v, want pid 2 with one adoption", i, results[i])
		}
	}
	if got := s.Adoptions(); len(got) != 1 {
		t.Fatalf("adoptions after concurrency = %+v, want exactly one", got)
	}
	child, ok := s.TreeNode(3)
	if !ok || child.ParentPID != 1 || child.Generation != 1 {
		t.Fatalf("child after concurrency = %+v, %v; want parent 1", child, ok)
	}
}

func TestSnapshotRestoreKeepsTreeAndScopes(t *testing.T) {
	s := newScopeTree(t)
	addProcess(t, s, 1)
	markSubreaper(t, s, 1)
	attachChild(t, s, 1, 2)
	attachChild(t, s, 2, 3)
	if _, err := s.OpenScope("s", 1, 1); err != nil {
		t.Fatalf("OpenScope failed: %v", err)
	}
	if _, err := s.FreezeScope("s"); err != nil {
		t.Fatalf("FreezeScope failed: %v", err)
	}
	exitProcess(t, s, 2)

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSubreaperScope()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	child, ok := restored.TreeNode(3)
	if !ok || child.ParentPID != 1 || child.Generation != 1 {
		t.Fatalf("restored child = %+v, %v; want parent 1 generation 1", child, ok)
	}
	records := restored.Adoptions()
	if len(records) != 1 || records[0].ToParent != 1 {
		t.Fatalf("restored adoptions = %+v, want one record to 1", records)
	}
	scope, ok := restored.ScopeState("s")
	if !ok || len(scope.Members) != 2 || scope.State != impl.ScopeFrozen {
		t.Fatalf("restored scope = %+v, %v; want frozen with [1 2]", scope, ok)
	}
	if err := restored.Restore([]byte("{bad")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if node, ok := restored.TreeNode(3); !ok || node.ParentPID != 1 {
		t.Fatalf("tree after bad restore = %+v, %v; want unchanged", node, ok)
	}
}
