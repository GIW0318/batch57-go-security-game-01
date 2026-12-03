package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-12"
)

func seedGuardConfig() impl.GuardConfig {
	return impl.GuardConfig{
		MaxSubtrees:      4,
		MaxNodes:         64,
		MaxOpenPlans:     16,
		MaxPlanSteps:     3,
		MaxDescendants:   16,
		MaxLinksPerInode: 4,
	}
}

func addNode(t *testing.T, g *impl.LinkEscapeGuard, path, inode, kind string) {
	t.Helper()
	if _, err := g.AddNode(path, inode, kind); err != nil {
		t.Fatalf("AddNode(%q, %q, %q) failed: %v", path, inode, kind, err)
	}
}

func seedNodes(t *testing.T, g *impl.LinkEscapeGuard) {
	t.Helper()
	for _, n := range []struct {
		path  string
		inode string
		kind  string
	}{
		{"/sb", "i-root", impl.KindDir},
		{"/sb/a.txt", "i-a", impl.KindFile},
		{"/sb/dir", "i-dir", impl.KindDir},
		{"/sb/dir/in.txt", "i-in", impl.KindFile},
		{"/sb/dir/sub", "i-sub", impl.KindDir},
		{"/sb/dir/sub/deep.txt", "i-deep", impl.KindFile},
		{"/sb2", "i-root2", impl.KindDir},
		{"/sb2/t.txt", "i-t", impl.KindFile},
		{"/sb3", "i-root3", impl.KindDir},
		{"/out", "i-out-root", impl.KindDir},
		{"/out/x.txt", "i-out", impl.KindFile},
	} {
		addNode(t, g, n.path, n.inode, n.kind)
	}
}

func readyGuard(t *testing.T) *impl.LinkEscapeGuard {
	t.Helper()
	g := impl.NewLinkEscapeGuard(seedGuardConfig())
	seedNodes(t, g)
	for _, s := range []struct {
		id   string
		root string
		ro   bool
	}{
		{"sb", "/sb", false},
		{"sb2", "/sb2", false},
		{"sb3", "/sb3", true},
	} {
		if _, err := g.RegisterSubtree(s.id, s.root, s.ro); err != nil {
			t.Fatalf("RegisterSubtree(%q, %q) failed: %v", s.id, s.root, err)
		}
	}
	if _, err := g.AddOutsideInode("i-out"); err != nil {
		t.Fatalf("AddOutsideInode(i-out) failed: %v", err)
	}
	return g
}

func TestRegisterSubtreeValidation(t *testing.T) {
	g := impl.NewLinkEscapeGuard(impl.GuardConfig{
		MaxSubtrees:      2,
		MaxNodes:         32,
		MaxOpenPlans:     4,
		MaxPlanSteps:     3,
		MaxDescendants:   8,
		MaxLinksPerInode: 4,
	})
	seedNodes(t, g)

	if _, err := g.RegisterSubtree("  ", "/sb", false); !errors.Is(err, impl.ErrInvalidSubtree) {
		t.Fatalf("blank subtree id error = %v, want ErrInvalidSubtree", err)
	}
	if _, err := g.RegisterSubtree("sbx", " ", false); !errors.Is(err, impl.ErrInvalidSubtree) {
		t.Fatalf("blank root path error = %v, want ErrInvalidSubtree", err)
	}
	if _, err := g.RegisterSubtree("sbx", "/nope", false); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown root path error = %v, want ErrNodeNotFound", err)
	}
	if _, err := g.RegisterSubtree("sb", "/sb", false); err != nil {
		t.Fatalf("RegisterSubtree(sb) failed: %v", err)
	}
	if _, err := g.RegisterSubtree("sb", "/sb", false); !errors.Is(err, impl.ErrSubtreeExists) {
		t.Fatalf("duplicate subtree error = %v, want ErrSubtreeExists", err)
	}
	if _, err := g.RegisterSubtree("sbx", "/sb/dir", false); !errors.Is(err, impl.ErrSubtreeOverlap) {
		t.Fatalf("nested root error = %v, want ErrSubtreeOverlap", err)
	}
	if _, err := g.RegisterSubtree("sb2", "/sb2", false); err != nil {
		t.Fatalf("RegisterSubtree(sb2) failed: %v", err)
	}
	if _, err := g.RegisterSubtree("sb3", "/sb3", false); !errors.Is(err, impl.ErrSubtreeLimit) {
		t.Fatalf("over limit error = %v, want ErrSubtreeLimit", err)
	}
}

func TestAddNodeValidation(t *testing.T) {
	g := impl.NewLinkEscapeGuard(seedGuardConfig())
	if _, err := g.AddNode(" ", "i-1", impl.KindFile); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("blank path error = %v, want ErrInvalidNode", err)
	}
	if _, err := g.AddNode("/x", " ", impl.KindFile); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("blank inode error = %v, want ErrInvalidNode", err)
	}
	if _, err := g.AddNode("/x", "i-1", "socket"); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("bad kind error = %v, want ErrInvalidNode", err)
	}
	addNode(t, g, "/sb", "i-root", impl.KindDir)
	if _, err := g.AddNode("/sb", "i-other", impl.KindDir); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate path error = %v, want ErrNodeExists", err)
	}
	if _, err := g.AddNode("/sb/missing/child.txt", "i-c", impl.KindFile); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing parent error = %v, want ErrNodeNotFound", err)
	}
	addNode(t, g, "/sb/a.txt", "i-a", impl.KindFile)
	if _, err := g.AddNode("/sb/a.txt/child.txt", "i-c", impl.KindFile); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("non-directory parent error = %v, want ErrNodeNotFound", err)
	}

	capped := impl.NewLinkEscapeGuard(impl.GuardConfig{
		MaxSubtrees:      2,
		MaxNodes:         2,
		MaxOpenPlans:     2,
		MaxPlanSteps:     2,
		MaxDescendants:   4,
		MaxLinksPerInode: 2,
	})
	addNode(t, capped, "/a", "i-a", impl.KindDir)
	addNode(t, capped, "/b", "i-b", impl.KindDir)
	if _, err := capped.AddNode("/c", "i-c", impl.KindDir); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("node over limit error = %v, want ErrNodeLimit", err)
	}
}

func TestOutsideInodeBlocked(t *testing.T) {
	g := readyGuard(t)
	if _, err := g.PreflightHardLink("tx-link", "/out/x.txt", "/sb/x2.txt"); !errors.Is(err, impl.ErrOutsideBoundary) {
		t.Fatalf("outside link error = %v, want ErrOutsideBoundary", err)
	}
	if _, err := g.PreflightRename("tx-move", "/out/x.txt", "/sb/x3.txt"); !errors.Is(err, impl.ErrOutsideBoundary) {
		t.Fatalf("outside rename error = %v, want ErrOutsideBoundary", err)
	}
	if got, ok := g.InodeOf("/sb/x2.txt"); ok {
		t.Fatalf("rejected link left node %+v", got)
	}
}

func TestPreflightRenameValidation(t *testing.T) {
	g := readyGuard(t)
	if _, err := g.PreflightRename("tx-missing", "/sb/none.txt", "/sb/new.txt"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing source error = %v, want ErrNodeNotFound", err)
	}
	if _, err := g.PreflightRename("tx-exists", "/sb/a.txt", "/sb/dir"); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("existing target error = %v, want ErrTargetExists", err)
	}
	if _, err := g.PreflightRename("tx-parent", "/sb/a.txt", "/sb/nope/new.txt"); !errors.Is(err, impl.ErrTargetParent) {
		t.Fatalf("missing target parent error = %v, want ErrTargetParent", err)
	}
	if _, err := g.PreflightRename("tx-cross", "/sb/a.txt", "/sb2/new.txt"); !errors.Is(err, impl.ErrCrossSubtree) {
		t.Fatalf("cross subtree error = %v, want ErrCrossSubtree", err)
	}
	if _, err := g.PreflightRename("tx-self", "/sb/dir", "/sb/dir/sub/moved"); !errors.Is(err, impl.ErrTargetParent) {
		t.Fatalf("move into own descendant error = %v, want ErrTargetParent", err)
	}
	if _, err := g.PreflightRename("tx-deep", "/sb/dir", "/sb/nope/sub/moved"); !errors.Is(err, impl.ErrTargetParent) {
		t.Fatalf("deep missing parent error = %v, want ErrTargetParent", err)
	}
}

func TestPreflightHardLinkValidation(t *testing.T) {
	g := readyGuard(t)
	if _, err := g.PreflightHardLink("tx-exists", "/sb/a.txt", "/sb/dir"); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("existing link target error = %v, want ErrTargetExists", err)
	}
	if _, err := g.PreflightHardLink("tx-parent", "/sb/a.txt", "/sb/a.txt/y"); !errors.Is(err, impl.ErrTargetParent) {
		t.Fatalf("non-directory link parent error = %v, want ErrTargetParent", err)
	}
	if _, err := g.PreflightHardLink("tx-ro", "/sb/a.txt", "/sb3/c.txt"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("read only link parent error = %v, want ErrReadOnly", err)
	}

	capped := impl.NewLinkEscapeGuard(impl.GuardConfig{
		MaxSubtrees:      2,
		MaxNodes:         16,
		MaxOpenPlans:     4,
		MaxPlanSteps:     3,
		MaxDescendants:   8,
		MaxLinksPerInode: 2,
	})
	addNode(t, capped, "/sb", "i-root", impl.KindDir)
	addNode(t, capped, "/sb/a.txt", "i-a", impl.KindFile)
	if _, err := capped.RegisterSubtree("sb", "/sb", false); err != nil {
		t.Fatalf("RegisterSubtree failed: %v", err)
	}
	if _, err := capped.PreflightHardLink("tx-l1", "/sb/a.txt", "/sb/b.txt"); err != nil {
		t.Fatalf("first link preflight failed: %v", err)
	}
	if _, err := capped.CommitLink("tx-l1"); err != nil {
		t.Fatalf("first link commit failed: %v", err)
	}
	if _, err := capped.PreflightHardLink("tx-l2", "/sb/a.txt", "/sb/c.txt"); !errors.Is(err, impl.ErrLinkLimit) {
		t.Fatalf("inode link over limit error = %v, want ErrLinkLimit", err)
	}
}

func TestExpandDescendantsSorted(t *testing.T) {
	g := readyGuard(t)
	got, err := g.ExpandDescendants("/sb/dir")
	if err != nil {
		t.Fatalf("ExpandDescendants(/sb/dir) failed: %v", err)
	}
	want := []string{"/sb/dir/in.txt", "/sb/dir/sub", "/sb/dir/sub/deep.txt"}
	if len(got) != len(want) {
		t.Fatalf("descendants = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("descendants = %v, want %v", got, want)
		}
	}
	if _, err := g.ExpandDescendants("/sb/a.txt"); err != nil {
		t.Fatalf("ExpandDescendants(file) failed: %v", err)
	}
	if _, err := g.ExpandDescendants("/sb/none"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("ExpandDescendants(unknown) error = %v, want ErrNodeNotFound", err)
	}
}

func TestDirectoryRenameWithOutsideDescendantRejected(t *testing.T) {
	g := readyGuard(t)
	addNode(t, g, "/sb/dir/intruder.txt", "i-intruder", impl.KindFile)
	if _, err := g.AddOutsideInode("i-intruder"); err != nil {
		t.Fatalf("AddOutsideInode(intruder) failed: %v", err)
	}
	if _, err := g.PreflightRename("tx-mix", "/sb/dir", "/sb/dir-moved"); !errors.Is(err, impl.ErrDescendantEscape) {
		t.Fatalf("outside descendant error = %v, want ErrDescendantEscape", err)
	}
	if _, ok := g.InodeOf("/sb/dir"); !ok {
		t.Fatalf("source directory disappeared after rejection")
	}
	if _, ok := g.InodeOf("/sb/dir/intruder.txt"); !ok {
		t.Fatalf("descendant disappeared after rejection")
	}
	if _, ok := g.InodeOf("/sb/dir-moved"); ok {
		t.Fatalf("rejected rename created target")
	}
}

func TestCommitRenameMovesWholeTree(t *testing.T) {
	g := readyGuard(t)
	plan, err := g.PreflightRename("tx-1", "/sb/dir", "/sb/dir2")
	if err != nil {
		t.Fatalf("PreflightRename failed: %v", err)
	}
	if len(plan.Descendants) != 3 {
		t.Fatalf("plan descendants = %v, want 3 entries", plan.Descendants)
	}
	result, err := g.CommitRename("tx-1")
	if err != nil {
		t.Fatalf("CommitRename failed: %v", err)
	}
	if result.Inode != "i-dir" || len(result.MovedPaths) != 4 {
		t.Fatalf("rename result = %+v, want i-dir with 4 moved paths", result)
	}
	for _, path := range []string{"/sb/dir2", "/sb/dir2/in.txt", "/sb/dir2/sub", "/sb/dir2/sub/deep.txt"} {
		if _, ok := g.InodeOf(path); !ok {
			t.Fatalf("moved path %q not found", path)
		}
	}
	if _, ok := g.InodeOf("/sb/dir"); ok {
		t.Fatalf("old source path still resolves")
	}
	again, err := g.CommitRename("tx-1")
	if err != nil {
		t.Fatalf("second CommitRename failed: %v", err)
	}
	if again.Inode != result.Inode || len(again.MovedPaths) != len(result.MovedPaths) {
		t.Fatalf("second commit = %+v, want same result %+v", again, result)
	}
}

func TestPlanExpiryBlocksCommit(t *testing.T) {
	g := readyGuard(t)
	g.SetStep(10)
	if _, err := g.PreflightRename("tx-old", "/sb/a.txt", "/sb/b.txt"); err != nil {
		t.Fatalf("PreflightRename failed: %v", err)
	}
	g.SetStep(14)
	if _, err := g.CommitRename("tx-old"); !errors.Is(err, impl.ErrPlanExpired) {
		t.Fatalf("expired commit error = %v, want ErrPlanExpired", err)
	}
	if _, ok := g.InodeOf("/sb/a.txt"); !ok {
		t.Fatalf("source changed after expired commit")
	}
	if _, ok := g.InodeOf("/sb/b.txt"); ok {
		t.Fatalf("expired commit created target")
	}
	g.SetStep(10)
	if _, err := g.PreflightRename("tx-new", "/sb/a.txt", "/sb/b.txt"); err != nil {
		t.Fatalf("second PreflightRename failed: %v", err)
	}
	g.SetStep(13)
	if _, err := g.CommitRename("tx-new"); err != nil {
		t.Fatalf("commit at last valid step failed: %v", err)
	}
}

func TestAbortLeavesTreeUnchanged(t *testing.T) {
	g := readyGuard(t)
	if _, err := g.PreflightRename("tx-a", "/sb/a.txt", "/sb/b.txt"); err != nil {
		t.Fatalf("PreflightRename failed: %v", err)
	}
	if err := g.Abort("tx-a"); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if err := g.Abort("tx-a"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("second Abort error = %v, want ErrPlanState", err)
	}
	if _, err := g.CommitRename("tx-a"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("commit aborted plan error = %v, want ErrPlanState", err)
	}
	if _, err := g.CommitRename("tx-unknown"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("commit unknown plan error = %v, want ErrPlanNotFound", err)
	}
	if _, ok := g.InodeOf("/sb/b.txt"); ok {
		t.Fatalf("aborted plan created target")
	}
}

func TestCommitLinkIdempotentConcurrent(t *testing.T) {
	g := readyGuard(t)
	if _, err := g.PreflightHardLink("tx-l", "/sb/a.txt", "/sb/b.txt"); err != nil {
		t.Fatalf("PreflightHardLink failed: %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.LinkResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.CommitLink("tx-l")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent CommitLink failed: %v", err)
		}
	}
	for result := range results {
		if result.Inode != "i-a" || result.LinkCount != 2 {
			t.Fatalf("concurrent link result = %+v, want i-a link count 2", result)
		}
	}
	record, ok := g.InodeOf("/sb/b.txt")
	if !ok {
		t.Fatalf("linked path not found")
	}
	if record.Inode != "i-a" || record.LinkCount != 2 {
		t.Fatalf("linked inode record = %+v, want i-a link count 2", record)
	}
}

func TestInodeAndSubtreeQueries(t *testing.T) {
	g := readyGuard(t)
	record, ok := g.InodeOf("/sb/dir/in.txt")
	if !ok {
		t.Fatalf("InodeOf(/sb/dir/in.txt) not found")
	}
	if record.Inode != "i-in" || record.LinkCount != 1 || record.Outside {
		t.Fatalf("inode record = %+v, want i-in count 1 inside", record)
	}
	sub, ok := g.SubtreeOf("/sb/dir/in.txt")
	if !ok || sub.ID != "sb" || sub.RootPath != "/sb" || sub.ReadOnly {
		t.Fatalf("subtree of /sb/dir/in.txt = %+v, %v; want sb", sub, ok)
	}
	if out, ok := g.SubtreeOf("/out/x.txt"); ok {
		t.Fatalf("outside path mapped to subtree %+v", out)
	}
	if _, ok := g.InodeOf("/sb/none"); ok {
		t.Fatalf("unknown path resolved")
	}
}

func TestAuditTrailRecordsTransactions(t *testing.T) {
	g := readyGuard(t)
	if _, err := g.PreflightHardLink("tx-good", "/sb/a.txt", "/sb/b.txt"); err != nil {
		t.Fatalf("PreflightHardLink failed: %v", err)
	}
	if _, err := g.CommitLink("tx-good"); err != nil {
		t.Fatalf("CommitLink failed: %v", err)
	}
	if _, err := g.PreflightHardLink("tx-bad", "/out/x.txt", "/sb/x.txt"); !errors.Is(err, impl.ErrOutsideBoundary) {
		t.Fatalf("outside link error = %v, want ErrOutsideBoundary", err)
	}
	events := g.Audit()
	if len(events) == 0 {
		t.Fatalf("audit trail is empty")
	}
	seenGood, seenBad := false, false
	lastSeq := -1
	for _, event := range events {
		if event.Seq <= lastSeq {
			t.Fatalf("audit seq not increasing: %+v", events)
		}
		lastSeq = event.Seq
		if event.Action == "" {
			t.Fatalf("audit event with empty action: %+v", event)
		}
		if event.TxID == "tx-good" {
			seenGood = true
		}
		if event.TxID == "tx-bad" {
			seenBad = true
		}
	}
	if !seenGood || !seenBad {
		t.Fatalf("audit events = %+v, want tx-good and tx-bad", events)
	}
}

func TestSnapshotRestoreKeepsPlansAndLinks(t *testing.T) {
	g := readyGuard(t)
	if _, err := g.PreflightHardLink("tx-l", "/sb/a.txt", "/sb/b.txt"); err != nil {
		t.Fatalf("PreflightHardLink failed: %v", err)
	}
	if _, err := g.CommitLink("tx-l"); err != nil {
		t.Fatalf("CommitLink failed: %v", err)
	}
	g.SetStep(5)
	if _, err := g.PreflightRename("tx-r", "/sb/dir", "/sb/dir2"); err != nil {
		t.Fatalf("PreflightRename failed: %v", err)
	}
	g.SetStep(6)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLinkEscapeGuard(seedGuardConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	record, ok := restored.InodeOf("/sb/b.txt")
	if !ok || record.LinkCount != 2 {
		t.Fatalf("restored link record = %+v, %v; want link count 2", record, ok)
	}
	if _, err := restored.CommitRename("tx-r"); err != nil {
		t.Fatalf("commit restored plan failed: %v", err)
	}
	if _, ok := restored.InodeOf("/sb/dir2/sub/deep.txt"); !ok {
		t.Fatalf("restored plan did not move descendants")
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.InodeOf("/sb/dir2/sub/deep.txt"); !ok {
		t.Fatalf("bad restore changed existing tree")
	}
}

func TestDescendantBudgetRejected(t *testing.T) {
	g := impl.NewLinkEscapeGuard(impl.GuardConfig{
		MaxSubtrees:      2,
		MaxNodes:         32,
		MaxOpenPlans:     4,
		MaxPlanSteps:     3,
		MaxDescendants:   2,
		MaxLinksPerInode: 4,
	})
	addNode(t, g, "/sb", "i-root", impl.KindDir)
	addNode(t, g, "/sb/dir", "i-dir", impl.KindDir)
	addNode(t, g, "/sb/dir/a.txt", "i-a", impl.KindFile)
	addNode(t, g, "/sb/dir/b.txt", "i-b", impl.KindFile)
	addNode(t, g, "/sb/dir/c.txt", "i-c", impl.KindFile)
	if _, err := g.RegisterSubtree("sb", "/sb", false); err != nil {
		t.Fatalf("RegisterSubtree failed: %v", err)
	}
	if _, err := g.PreflightRename("tx-big", "/sb/dir", "/sb/moved"); !errors.Is(err, impl.ErrDescendantBudget) {
		t.Fatalf("descendant budget error = %v, want ErrDescendantBudget", err)
	}
	if _, ok := g.InodeOf("/sb/dir"); !ok {
		t.Fatalf("source changed after budget rejection")
	}
	if _, ok := g.InodeOf("/sb/moved"); ok {
		t.Fatalf("budget rejection created target")
	}
}
