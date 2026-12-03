package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-safety-sys-01"
)

func newSandbox() *impl.SandboxPathResolver {
	return impl.NewSandboxPathResolver(impl.SandboxConfig{
		MaxSymlinkExpansions: 8,
		MaxUpLevels:          8,
		MaxObjects:           32,
		MaxPathSegments:      16,
	})
}

func mustRoot(t *testing.T, s *impl.SandboxPathResolver, rootID string) impl.RootHandle {
	t.Helper()
	root, err := s.AddRoot(rootID)
	if err != nil {
		t.Fatalf("AddRoot(%q) failed: %v", rootID, err)
	}
	return root
}

func mustDir(t *testing.T, s *impl.SandboxPathResolver, rootID, path string) impl.ObjectRef {
	t.Helper()
	ref, err := s.AddDirectory(rootID, path)
	if err != nil {
		t.Fatalf("AddDirectory(%q) failed: %v", path, err)
	}
	return ref
}

func mustFile(t *testing.T, s *impl.SandboxPathResolver, rootID, path string) impl.ObjectRef {
	t.Helper()
	ref, err := s.AddFile(rootID, path)
	if err != nil {
		t.Fatalf("AddFile(%q) failed: %v", path, err)
	}
	return ref
}

func mustSymlink(t *testing.T, s *impl.SandboxPathResolver, rootID, path, target string) impl.ObjectRef {
	t.Helper()
	ref, err := s.AddSymlink(rootID, path, target)
	if err != nil {
		t.Fatalf("AddSymlink(%q -> %q) failed: %v", path, target, err)
	}
	return ref
}

func TestAddRootValidation(t *testing.T) {
	s := newSandbox()
	if _, err := s.AddRoot(" "); !errors.Is(err, impl.ErrInvalidRoot) {
		t.Fatalf("blank root error = %v, want ErrInvalidRoot", err)
	}
	root := mustRoot(t, s, "r1")
	if root.ID != "r1" || root.ObjectCount != 1 {
		t.Fatalf("root = %+v, want r1 with only the root object", root)
	}
	if _, err := s.AddRoot("r1"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("duplicate root error = %v, want ErrRootExists", err)
	}
	if got, ok := s.RootOf("r1"); !ok || got.ObjectCount != 1 {
		t.Fatalf("RootOf(r1) = %+v, %v; want one object", got, ok)
	}
	if _, ok := s.RootOf("missing"); ok {
		t.Fatal("RootOf(missing) = found, want missing")
	}
	if _, err := s.Resolve("missing", "x"); !errors.Is(err, impl.ErrRootNotFound) {
		t.Fatalf("resolve on missing root error = %v, want ErrRootNotFound", err)
	}
}

func TestAddObjectValidation(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	if _, err := s.AddFile("r1", "/"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("file at root path error = %v, want ErrObjectExists", err)
	}
	if _, err := s.AddFile("r1", "relative"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("relative add path error = %v, want ErrInvalidPath", err)
	}
	if _, err := s.AddDirectory("r1", "/a/../b"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("dotdot add path error = %v, want ErrInvalidPath", err)
	}
	if _, err := s.AddFile("r1", "/missing/f"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("missing parent error = %v, want ErrNotFound", err)
	}
	mustDir(t, s, "r1", "/a")
	if _, err := s.AddFile("r1", "/a"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("duplicate object error = %v, want ErrObjectExists", err)
	}
	mustDir(t, s, "r1", "/a/b")
	mustFile(t, s, "r1", "/a/b/f")
	if _, err := s.AddFile("r1", "/a/b/f/x"); !errors.Is(err, impl.ErrNotDirectory) {
		t.Fatalf("add under file error = %v, want ErrNotDirectory", err)
	}

	limited := impl.NewSandboxPathResolver(impl.SandboxConfig{
		MaxSymlinkExpansions: 4, MaxUpLevels: 4, MaxObjects: 2, MaxPathSegments: 8,
	})
	mustRoot(t, limited, "r1")
	mustFile(t, limited, "r1", "/only")
	if _, err := limited.AddFile("r1", "/second"); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("object over limit error = %v, want ErrObjectLimit", err)
	}
}

func TestResolvePlainFile(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustDir(t, s, "r1", "/dir")
	ref := mustFile(t, s, "r1", "/dir/file.txt")

	res, err := s.Resolve("r1", "dir/file.txt")
	if err != nil {
		t.Fatalf("Resolve(dir/file.txt) failed: %v", err)
	}
	if res.CanonicalPath != "/dir/file.txt" || res.Kind != impl.KindFile || res.ObjectID != ref.ObjectID {
		t.Fatalf("resolution = %+v, want /dir/file.txt file %q", res, ref.ObjectID)
	}
	if res.SymlinkExpansions != 0 || res.UpLevels != 0 {
		t.Fatalf("resolution budgets = %d/%d, want 0/0", res.SymlinkExpansions, res.UpLevels)
	}
	opened, err := s.Open(res)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if opened.CanonicalPath != "/dir/file.txt" || opened.ObjectID != ref.ObjectID {
		t.Fatalf("opened object = %+v, want /dir/file.txt %q", opened, ref.ObjectID)
	}
	absolute, err := s.Resolve("r1", "/dir/file.txt")
	if err != nil || absolute.CanonicalPath != res.CanonicalPath {
		t.Fatalf("absolute resolution = %+v, %v; want same canonical path", absolute, err)
	}
}

func TestResolveDirectoryAndDotSegments(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustDir(t, s, "r1", "/a")
	mustDir(t, s, "r1", "/a/b")
	mustDir(t, s, "r1", "/a/b/c")

	res, err := s.Resolve("r1", "a/b/c")
	if err != nil || res.CanonicalPath != "/a/b/c" || res.Kind != impl.KindDirectory {
		t.Fatalf("directory resolution = %+v, %v; want /a/b/c directory", res, err)
	}
	dot, err := s.Resolve("r1", "./a/./b/")
	if err != nil || dot.CanonicalPath != "/a/b" || dot.Kind != impl.KindDirectory {
		t.Fatalf("dot resolution = %+v, %v; want /a/b directory", dot, err)
	}
	root, err := s.Resolve("r1", ".")
	if err != nil || root.CanonicalPath != "/" || root.Kind != impl.KindDirectory {
		t.Fatalf("root resolution = %+v, %v; want / directory", root, err)
	}
}

func TestUpBeyondRootRejected(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustDir(t, s, "r1", "/a")
	if _, err := s.Resolve("r1", "../a"); !errors.Is(err, impl.ErrEscape) {
		t.Fatalf("parent beyond root error = %v, want ErrEscape", err)
	}
	if _, err := s.Resolve("r1", "a/../../a"); !errors.Is(err, impl.ErrEscape) {
		t.Fatalf("second parent beyond root error = %v, want ErrEscape", err)
	}
	if reason, ok := s.Reason("r1", "../a"); !ok || reason.Code != impl.ReasonEscape {
		t.Fatalf("escape reason = %+v, %v; want escape code", reason, ok)
	}
}

func TestUpLevelBudgetExceeded(t *testing.T) {
	s := impl.NewSandboxPathResolver(impl.SandboxConfig{
		MaxSymlinkExpansions: 4, MaxUpLevels: 3, MaxObjects: 32, MaxPathSegments: 16,
	})
	mustRoot(t, s, "r1")
	for _, path := range []string{"/a", "/a/b", "/a/b/c", "/a/b/c/d", "/a/b/c/d/e"} {
		mustDir(t, s, "r1", path)
	}
	within, err := s.Resolve("r1", "a/b/c/d/e/../../..")
	if err != nil {
		t.Fatalf("three up-levels failed: %v", err)
	}
	if within.CanonicalPath != "/a/b" || within.UpLevels != 3 {
		t.Fatalf("within budget = %+v, want /a/b after 3 ups", within)
	}
	if _, err := s.Resolve("r1", "a/b/c/d/e/../../../.."); !errors.Is(err, impl.ErrUpLevelBudget) {
		t.Fatalf("four up-levels error = %v, want ErrUpLevelBudget", err)
	}
}

func TestSymlinkResolvesWithinRoot(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustDir(t, s, "r1", "/dir")
	target := mustFile(t, s, "r1", "/dir/target.txt")
	mustSymlink(t, s, "r1", "/link-rel", "dir/target.txt")
	mustSymlink(t, s, "r1", "/link-abs", "/dir/target.txt")

	relative, err := s.Resolve("r1", "link-rel")
	if err != nil {
		t.Fatalf("relative symlink resolve failed: %v", err)
	}
	if relative.CanonicalPath != "/dir/target.txt" || relative.ObjectID != target.ObjectID {
		t.Fatalf("relative symlink = %+v, want /dir/target.txt %q", relative, target.ObjectID)
	}
	if relative.SymlinkExpansions != 1 {
		t.Fatalf("relative symlink expansions = %d, want 1", relative.SymlinkExpansions)
	}
	absolute, err := s.Resolve("r1", "link-abs")
	if err != nil || absolute.CanonicalPath != "/dir/target.txt" {
		t.Fatalf("absolute symlink = %+v, %v; want /dir/target.txt", absolute, err)
	}
	opened, err := s.Open(relative)
	if err != nil || opened.ObjectID != target.ObjectID {
		t.Fatalf("open through symlink = %+v, %v; want target object", opened, err)
	}
}

func TestSymlinkBudgetExceeded(t *testing.T) {
	s := impl.NewSandboxPathResolver(impl.SandboxConfig{
		MaxSymlinkExpansions: 2, MaxUpLevels: 8, MaxObjects: 16, MaxPathSegments: 16,
	})
	mustRoot(t, s, "r1")
	mustSymlink(t, s, "r1", "/loop", "loop")
	if _, err := s.Resolve("r1", "loop"); !errors.Is(err, impl.ErrSymlinkBudget) {
		t.Fatalf("symlink loop error = %v, want ErrSymlinkBudget", err)
	}
	if _, err := s.Open(impl.Resolution{}); !errors.Is(err, impl.ErrRootNotFound) {
		t.Fatalf("open zero resolution error = %v, want ErrRootNotFound", err)
	}
}

func TestSymlinkEscapeRejected(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustDir(t, s, "r1", "/a")
	mustSymlink(t, s, "r1", "/a/up", "../../etc")
	if _, err := s.Resolve("r1", "a/up"); !errors.Is(err, impl.ErrEscape) {
		t.Fatalf("relative symlink escape error = %v, want ErrEscape", err)
	}
	mustSymlink(t, s, "r1", "/abs", "/../etc")
	if _, err := s.Resolve("r1", "abs"); !errors.Is(err, impl.ErrEscape) {
		t.Fatalf("absolute symlink escape error = %v, want ErrEscape", err)
	}
}

func TestResolveThroughFileRejected(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustFile(t, s, "r1", "/plain")
	if _, err := s.Resolve("r1", "plain/x"); !errors.Is(err, impl.ErrNotDirectory) {
		t.Fatalf("through file error = %v, want ErrNotDirectory", err)
	}
	mustSymlink(t, s, "r1", "/flink", "plain")
	if _, err := s.Resolve("r1", "flink/x"); !errors.Is(err, impl.ErrNotDirectory) {
		t.Fatalf("through file symlink error = %v, want ErrNotDirectory", err)
	}
}

func TestTrailingSlashOnDirectory(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustDir(t, s, "r1", "/dir")
	res, err := s.Resolve("r1", "dir/")
	if err != nil || res.CanonicalPath != "/dir" || res.Kind != impl.KindDirectory {
		t.Fatalf("trailing slash directory = %+v, %v; want /dir directory", res, err)
	}
	root, err := s.Resolve("r1", "/")
	if err != nil || root.CanonicalPath != "/" || root.Kind != impl.KindDirectory {
		t.Fatalf("root slash resolution = %+v, %v; want / directory", root, err)
	}
}

func TestNotFoundAndReasonRecorded(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	if _, err := s.Resolve("r1", "missing"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("missing path error = %v, want ErrNotFound", err)
	}
	reason, ok := s.Reason("r1", "missing")
	if !ok || reason.Code != impl.ReasonNotFound || reason.RootID != "r1" {
		t.Fatalf("missing reason = %+v, %v; want not_found on r1", reason, ok)
	}
	mustFile(t, s, "r1", "/file")
	if _, err := s.Resolve("r1", "file/child"); !errors.Is(err, impl.ErrNotDirectory) {
		t.Fatalf("not-directory error = %v, want ErrNotDirectory", err)
	}
	reason, ok = s.Reason("r1", "file/child")
	if !ok || reason.Code != impl.ReasonNotDirectory {
		t.Fatalf("not-directory reason = %+v, %v; want not_directory", reason, ok)
	}
	if _, err := s.Resolve("r1", "file"); err != nil {
		t.Fatalf("resolve file failed: %v", err)
	}
	if _, ok := s.Reason("r1", "file"); ok {
		t.Fatal("successful resolution kept a reject reason")
	}
}

func TestReplaceDetectedAtOpen(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	original := mustFile(t, s, "r1", "/f")
	res, err := s.Resolve("r1", "f")
	if err != nil {
		t.Fatalf("Resolve(f) failed: %v", err)
	}
	replaced, err := s.ReplaceObject("r1", "/f", "obj-replaced")
	if err != nil {
		t.Fatalf("ReplaceObject failed: %v", err)
	}
	if replaced.ObjectID != "obj-replaced" || replaced.ObjectID == original.ObjectID {
		t.Fatalf("replaced ref = %+v, want new object id", replaced)
	}
	if _, err := s.Open(res); !errors.Is(err, impl.ErrIdentityChanged) {
		t.Fatalf("open stale resolution error = %v, want ErrIdentityChanged", err)
	}
	fresh, err := s.Resolve("r1", "f")
	if err != nil {
		t.Fatalf("Resolve(f) after replace failed: %v", err)
	}
	opened, err := s.Open(fresh)
	if err != nil || opened.ObjectID != "obj-replaced" {
		t.Fatalf("open fresh resolution = %+v, %v; want obj-replaced", opened, err)
	}
	if _, err := s.ReplaceObject("r1", "/missing", "obj-x"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("replace missing error = %v, want ErrNotFound", err)
	}
	if _, err := s.ReplaceObject("r1", "/f", " "); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("replace blank id error = %v, want ErrInvalidObject", err)
	}
}

func TestSnapshotRestoreKeepsObjects(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustDir(t, s, "r1", "/dir")
	file := mustFile(t, s, "r1", "/dir/file")
	mustSymlink(t, s, "r1", "/link", "dir/file")
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSandbox()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if root, ok := restored.RootOf("r1"); !ok || root.ObjectCount != 4 {
		t.Fatalf("restored root = %+v, %v; want 4 objects", root, ok)
	}
	res, err := restored.Resolve("r1", "dir/file")
	if err != nil || res.ObjectID != file.ObjectID {
		t.Fatalf("restored resolution = %+v, %v; want object %q", res, err, file.ObjectID)
	}
	linked, err := restored.Resolve("r1", "link")
	if err != nil || linked.ObjectID != file.ObjectID || linked.SymlinkExpansions != 1 {
		t.Fatalf("restored symlink = %+v, %v; want one expansion to %q", linked, err, file.ObjectID)
	}
	added := mustFile(t, restored, "r1", "/dir/extra")
	if added.ObjectID == "" || added.ObjectID == file.ObjectID {
		t.Fatalf("added after restore = %+v, want fresh object id", added)
	}
	opened, err := restored.Open(res)
	if err != nil || opened.ObjectID != file.ObjectID {
		t.Fatalf("open on restored = %+v, %v; want %q", opened, err, file.ObjectID)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	s := newSandbox()
	mustRoot(t, s, "r1")
	mustFile(t, s, "r1", "/keep")
	if err := s.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if res, err := s.Resolve("r1", "keep"); err != nil || res.CanonicalPath != "/keep" {
		t.Fatalf("state after bad restore = %+v, %v; want /keep", res, err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if root, ok := s.RootOf("r1"); !ok || root.ObjectCount != 2 {
		t.Fatalf("root after nil restore = %+v, %v; want 2 objects", root, ok)
	}
}
