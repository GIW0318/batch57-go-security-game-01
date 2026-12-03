package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-safety-sys-14"
)

const (
	digestA = "0123456789abcdef0123456789abcdef"
	digestB = "fedcba9876543210fedcba9876543210"
)

func newSanitizer(maxExecutables, maxEnvEntries, maxAuditEntries int) *impl.SecureExecSanitizer {
	return impl.NewSecureExecSanitizer(impl.SanitizerConfig{
		MaxExecutables:  maxExecutables,
		MaxEnvEntries:   maxEnvEntries,
		MaxAuditEntries: maxAuditEntries,
	})
}

func plainExecutable(path, digest, owner string) impl.Executable {
	return impl.Executable{Path: path, Digest: digest, Owner: owner}
}

func privilegedExecutable(path, digest, owner string) impl.Executable {
	return impl.Executable{Path: path, Digest: digest, Owner: owner, SetUID: true}
}

func registerExecutable(t *testing.T, s *impl.SecureExecSanitizer, exe impl.Executable) impl.Executable {
	t.Helper()
	registered, err := s.RegisterExecutable(exe)
	if err != nil {
		t.Fatalf("RegisterExecutable(%+v) failed: %v", exe, err)
	}
	return registered
}

func env(name, value string) impl.EnvVar {
	return impl.EnvVar{Name: name, Value: value}
}

func TestRegisterExecutableValidation(t *testing.T) {
	s := newSanitizer(2, 8, 8)
	if got := s.Config(); got.MaxExecutables != 2 || got.MaxEnvEntries != 8 || got.MaxAuditEntries != 8 {
		t.Fatalf("Config() = %+v, want limits 2/8/8", got)
	}
	if _, err := s.RegisterExecutable(plainExecutable("", digestA, "root")); !errors.Is(err, impl.ErrInvalidExecutable) {
		t.Fatalf("blank path error = %v, want ErrInvalidExecutable", err)
	}
	if _, err := s.RegisterExecutable(plainExecutable("bin/tool", digestA, "root")); !errors.Is(err, impl.ErrInvalidExecutable) {
		t.Fatalf("relative path error = %v, want ErrInvalidExecutable", err)
	}
	if _, err := s.RegisterExecutable(plainExecutable("/usr/bin/tool", "", "root")); !errors.Is(err, impl.ErrInvalidExecutable) {
		t.Fatalf("blank digest error = %v, want ErrInvalidExecutable", err)
	}
	if _, err := s.RegisterExecutable(plainExecutable("/usr/bin/tool", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", "root")); !errors.Is(err, impl.ErrInvalidExecutable) {
		t.Fatalf("non-hex digest error = %v, want ErrInvalidExecutable", err)
	}
	if _, err := s.RegisterExecutable(plainExecutable("/usr/bin/tool", digestA, "")); !errors.Is(err, impl.ErrInvalidExecutable) {
		t.Fatalf("blank owner error = %v, want ErrInvalidExecutable", err)
	}
	registered := registerExecutable(t, s, privilegedExecutable("/usr/local/bin/priv", digestA, "root"))
	if !registered.SetUID || registered.Digest != digestA || registered.Owner != "root" {
		t.Fatalf("registered executable = %+v, want setuid root", registered)
	}
	if _, err := s.RegisterExecutable(privilegedExecutable("/usr/local/bin/priv", digestB, "root")); !errors.Is(err, impl.ErrExecutableExists) {
		t.Fatalf("duplicate executable error = %v, want ErrExecutableExists", err)
	}
	registerExecutable(t, s, plainExecutable("/usr/bin/tool", digestB, "svc"))
	if _, err := s.RegisterExecutable(plainExecutable("/usr/bin/extra", digestB, "svc")); !errors.Is(err, impl.ErrExecutableLimit) {
		t.Fatalf("executable over limit error = %v, want ErrExecutableLimit", err)
	}
}

func TestClassifyEnv(t *testing.T) {
	s := newSanitizer(2, 8, 8)
	cases := []struct {
		name string
		want string
	}{
		{"LANG", impl.EnvAllowed},
		{"LC_ALL", impl.EnvAllowed},
		{"TZ", impl.EnvAllowed},
		{"LD_PRELOAD", impl.EnvDangerous},
		{"PYTHONPATH", impl.EnvDangerous},
		{"BASH_ENV", impl.EnvDangerous},
		{"FOO_BAR", impl.EnvUnknown},
		{"HOME", impl.EnvUnknown},
	}
	for _, tc := range cases {
		if got := s.ClassifyEnv(tc.name); got != tc.want {
			t.Fatalf("ClassifyEnv(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSanitizeEnvRebuildsFromAllowlist(t *testing.T) {
	s := newSanitizer(2, 8, 8)
	input := []impl.EnvVar{
		env("LANG", "C.UTF-8"),
		env("LD_PRELOAD", "/tmp/inject.so"),
		env("TZ", "UTC"),
		env("PYTHONPATH", "/tmp/modules"),
		env("FOO", "1"),
		env("GCONV_PATH", "/tmp/gconv"),
	}
	out, err := s.SanitizeEnv(input)
	if err != nil {
		t.Fatalf("SanitizeEnv failed: %v", err)
	}
	if out.SafeMode {
		t.Fatalf("SanitizeEnv SafeMode = true, want false for an explicit call")
	}
	wantKept := []impl.EnvVar{env("LANG", "C.UTF-8"), env("TZ", "UTC")}
	if !reflect.DeepEqual(out.Kept, wantKept) {
		t.Fatalf("kept = %+v, want %+v", out.Kept, wantKept)
	}
	wantRemoved := []string{"FOO", "GCONV_PATH", "LD_PRELOAD", "PYTHONPATH"}
	if !reflect.DeepEqual(out.Removed, wantRemoved) {
		t.Fatalf("removed = %v, want %v", out.Removed, wantRemoved)
	}
}

func TestPrepareUnprivilegedDoesNotLatch(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	registerExecutable(t, s, plainExecutable("/usr/bin/tool", digestA, "svc"))
	decision := s.Prepare(impl.LaunchRequest{
		Path:   "/usr/bin/tool",
		Digest: digestA,
		Owner:  "svc",
		Env:    []impl.EnvVar{env("LANG", "C"), env("FOO", "1")},
	})
	if !decision.Allowed || decision.SafeMode || decision.Reason != "" {
		t.Fatalf("decision = %+v, want allowed outside safe mode", decision)
	}
	if len(decision.Sanitized.Kept) != 2 || len(decision.Sanitized.Removed) != 0 {
		t.Fatalf("sanitized env = %+v, want untouched environment", decision.Sanitized)
	}
	if s.SafeModeLatched() {
		t.Fatalf("SafeModeLatched() = true after an unprivileged launch")
	}
}

func TestPreparePrivilegedLatchesSafeMode(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	registerExecutable(t, s, privilegedExecutable("/usr/local/bin/priv", digestA, "root"))
	decision := s.Prepare(impl.LaunchRequest{
		Path:   "/usr/local/bin/priv",
		Digest: digestA,
		Owner:  "root",
		Env: []impl.EnvVar{
			env("LANG", "C"),
			env("LD_PRELOAD", "/tmp/inject.so"),
			env("FOO", "1"),
		},
	})
	if !decision.Allowed || !decision.SafeMode {
		t.Fatalf("decision = %+v, want allowed in safe mode", decision)
	}
	if !s.SafeModeLatched() {
		t.Fatalf("SafeModeLatched() = false after a privileged launch")
	}
	if len(decision.Sanitized.Kept) != 1 || decision.Sanitized.Kept[0].Name != "LANG" {
		t.Fatalf("kept = %+v, want only LANG", decision.Sanitized.Kept)
	}
	wantRemoved := []string{"FOO", "LD_PRELOAD"}
	if !reflect.DeepEqual(decision.Sanitized.Removed, wantRemoved) {
		t.Fatalf("removed = %v, want %v", decision.Sanitized.Removed, wantRemoved)
	}
	if decision.Sanitized.Digest != digestA {
		t.Fatalf("sanitized digest = %q, want %q", decision.Sanitized.Digest, digestA)
	}
}

func TestSafeModeStaysLatchedForLaterLaunches(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	registerExecutable(t, s, privilegedExecutable("/usr/local/bin/priv", digestA, "root"))
	registerExecutable(t, s, plainExecutable("/usr/bin/tool", digestB, "svc"))
	first := s.Prepare(impl.LaunchRequest{Path: "/usr/local/bin/priv", Digest: digestA, Owner: "root"})
	if !first.Allowed || !first.SafeMode {
		t.Fatalf("privileged decision = %+v, want allowed in safe mode", first)
	}
	second := s.Prepare(impl.LaunchRequest{
		Path:   "/usr/bin/tool",
		Digest: digestB,
		Owner:  "svc",
		Env:    []impl.EnvVar{env("LANG", "C"), env("FOO", "1")},
	})
	if !second.Allowed || !second.SafeMode {
		t.Fatalf("later decision = %+v, want allowed with safe mode kept", second)
	}
	if len(second.Sanitized.Kept) != 1 || second.Sanitized.Kept[0].Name != "LANG" {
		t.Fatalf("later kept env = %+v, want only LANG", second.Sanitized.Kept)
	}
	if !s.SafeModeLatched() {
		t.Fatalf("SafeModeLatched() dropped after a later launch")
	}
}

func TestScriptEntryDeniedInSafeMode(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	registerExecutable(t, s, privilegedExecutable("/usr/local/bin/priv", digestA, "root"))
	decision := s.Prepare(impl.LaunchRequest{
		Path:        "/usr/local/bin/priv",
		Digest:      digestA,
		Owner:       "root",
		Interpreter: "/bin/sh",
	})
	if decision.Allowed {
		t.Fatalf("script decision = %+v, want denied", decision)
	}
	if decision.Reason != impl.DenyScriptEntry {
		t.Fatalf("denial reason = %q, want %q", decision.Reason, impl.DenyScriptEntry)
	}
	if !decision.SafeMode || !s.SafeModeLatched() {
		t.Fatalf("safe mode not latched on script denial: %+v", decision)
	}
}

func TestUntrustedSearchPathDenied(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	registerExecutable(t, s, privilegedExecutable("/usr/local/bin/priv", digestA, "root"))
	denied := s.Prepare(impl.LaunchRequest{
		Path:       "/usr/local/bin/priv",
		Digest:     digestA,
		Owner:      "root",
		SearchPath: "/tmp/tools:/usr/sbin",
	})
	if denied.Allowed || denied.Reason != impl.DenySearchPath {
		t.Fatalf("untrusted path decision = %+v, want %q denial", denied, impl.DenySearchPath)
	}
	allowed := s.Prepare(impl.LaunchRequest{
		Path:       "/usr/local/bin/priv",
		Digest:     digestA,
		Owner:      "root",
		SearchPath: "/usr/local/sbin:/usr/sbin:/sbin",
	})
	if !allowed.Allowed || allowed.Reason != "" {
		t.Fatalf("trusted path decision = %+v, want allowed", allowed)
	}
}

func TestDigestMismatchDenied(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	registerExecutable(t, s, privilegedExecutable("/usr/local/bin/priv", digestA, "root"))
	decision := s.Prepare(impl.LaunchRequest{
		Path:   "/usr/local/bin/priv",
		Digest: digestB,
		Owner:  "root",
	})
	if decision.Allowed || decision.Reason != impl.DenyDigest {
		t.Fatalf("digest decision = %+v, want %q denial", decision, impl.DenyDigest)
	}
	if !s.SafeModeLatched() {
		t.Fatalf("safe mode not latched after reaching a privileged target")
	}
}

func TestUnregisteredExecutableDenied(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	decision := s.Prepare(impl.LaunchRequest{
		Path:   "/opt/unknown",
		Digest: digestA,
		Owner:  "root",
	})
	if decision.Allowed || decision.Reason != impl.DenyUnregistered {
		t.Fatalf("unregistered decision = %+v, want %q denial", decision, impl.DenyUnregistered)
	}
	if s.SafeModeLatched() {
		t.Fatalf("safe mode latched for an unknown path")
	}
	if got := len(s.AuditTrail()); got != 1 {
		t.Fatalf("audit entries = %d, want 1", got)
	}
}

func TestAuditTrailRecordsDecisions(t *testing.T) {
	s := newSanitizer(4, 8, 10)
	registerExecutable(t, s, plainExecutable("/usr/bin/tool", digestB, "svc"))
	registerExecutable(t, s, privilegedExecutable("/usr/local/bin/priv", digestA, "root"))
	allowed := s.Prepare(impl.LaunchRequest{Path: "/usr/bin/tool", Digest: digestB, Owner: "svc"})
	if !allowed.Allowed {
		t.Fatalf("plain decision = %+v, want allowed", allowed)
	}
	s.Prepare(impl.LaunchRequest{Path: "/opt/unknown", Digest: digestA, Owner: "root"})
	privileged := s.Prepare(impl.LaunchRequest{
		Path:   "/usr/local/bin/priv",
		Digest: digestA,
		Owner:  "root",
		Env:    []impl.EnvVar{env("LD_PRELOAD", "/tmp/x.so")},
	})
	if !privileged.Allowed {
		t.Fatalf("privileged decision = %+v, want allowed", privileged)
	}
	audit := s.AuditTrail()
	if len(audit) != 3 {
		t.Fatalf("audit entries = %d, want 3", len(audit))
	}
	for i, entry := range audit {
		if entry.Sequence != uint64(i+1) {
			t.Fatalf("audit[%d].Sequence = %d, want %d", i, entry.Sequence, i+1)
		}
	}
	if audit[1].Allowed || audit[1].Reason != impl.DenyUnregistered {
		t.Fatalf("audit[1] = %+v, want unregistered denial", audit[1])
	}
	if !audit[2].Allowed || !audit[2].SafeMode || audit[2].Removed != 1 {
		t.Fatalf("audit[2] = %+v, want allowed safe mode with one removal", audit[2])
	}
}

func TestAuditTrailKeepsNewestEntries(t *testing.T) {
	s := newSanitizer(4, 8, 2)
	registerExecutable(t, s, plainExecutable("/usr/bin/tool", digestB, "svc"))
	for i := 0; i < 3; i++ {
		s.Prepare(impl.LaunchRequest{Path: "/usr/bin/tool", Digest: digestB, Owner: "svc"})
	}
	audit := s.AuditTrail()
	if len(audit) != 2 {
		t.Fatalf("audit entries = %d, want 2", len(audit))
	}
	if audit[0].Sequence != 2 || audit[1].Sequence != 3 {
		t.Fatalf("kept sequences = %d, %d; want 2, 3", audit[0].Sequence, audit[1].Sequence)
	}
}

func TestSanitizeEnvIsDeterministic(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	forward := []impl.EnvVar{
		env("LANG", "C"),
		env("FOO", "1"),
		env("LD_LIBRARY_PATH", "/tmp/lib"),
		env("TZ", "UTC"),
	}
	backward := []impl.EnvVar{forward[3], forward[2], forward[1], forward[0]}
	first, err := s.SanitizeEnv(forward)
	if err != nil {
		t.Fatalf("first SanitizeEnv failed: %v", err)
	}
	second, err := s.SanitizeEnv(backward)
	if err != nil {
		t.Fatalf("second SanitizeEnv failed: %v", err)
	}
	if !reflect.DeepEqual(first.Kept, second.Kept) {
		t.Fatalf("kept differs by input order: %+v vs %+v", first.Kept, second.Kept)
	}
	if !reflect.DeepEqual(first.Removed, second.Removed) {
		t.Fatalf("removed differs by input order: %v vs %v", first.Removed, second.Removed)
	}
}

func TestSnapshotRestoreKeepsRegistryAndLatch(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	registerExecutable(t, s, privilegedExecutable("/usr/local/bin/priv", digestA, "root"))
	decision := s.Prepare(impl.LaunchRequest{
		Path:   "/usr/local/bin/priv",
		Digest: digestA,
		Owner:  "root",
		Env:    []impl.EnvVar{env("LD_PRELOAD", "/tmp/x.so")},
	})
	if !decision.Allowed {
		t.Fatalf("privileged decision = %+v, want allowed", decision)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSanitizer(4, 8, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.SafeModeLatched() {
		t.Fatalf("restored sanitizer lost the safe mode latch")
	}
	exe, ok := restored.Executable("/usr/local/bin/priv")
	if !ok || exe.Digest != digestA || !exe.SetUID {
		t.Fatalf("restored executable = %+v, %v", exe, ok)
	}
	if got := len(restored.AuditTrail()); got != 1 {
		t.Fatalf("restored audit entries = %d, want 1", got)
	}
	again := restored.Prepare(impl.LaunchRequest{Path: "/usr/local/bin/priv", Digest: digestA, Owner: "root"})
	if !again.Allowed || !again.SafeMode {
		t.Fatalf("launch after restore = %+v, want allowed in safe mode", again)
	}
}

func TestBadSnapshotLeavesStateUntouched(t *testing.T) {
	s := newSanitizer(4, 8, 8)
	registerExecutable(t, s, plainExecutable("/usr/bin/tool", digestB, "svc"))
	s.Prepare(impl.LaunchRequest{Path: "/usr/bin/tool", Digest: digestB, Owner: "svc"})
	if err := s.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := s.Executable("/usr/bin/tool"); !ok {
		t.Fatalf("registry lost after bad restore")
	}
	if got := len(s.AuditTrail()); got != 1 {
		t.Fatalf("audit entries after bad restore = %d, want 1", got)
	}
	if s.SafeModeLatched() {
		t.Fatalf("safe mode latched by a bad restore")
	}
}
