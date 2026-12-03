package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidExecutable  = errors.New("invalid executable registration")
	ErrExecutableExists   = errors.New("executable already registered")
	ErrExecutableNotFound = errors.New("executable not registered")
	ErrExecutableLimit    = errors.New("executable limit reached")
	ErrInvalidEnv         = errors.New("invalid environment entry")
	ErrEnvLimit           = errors.New("environment entry limit reached")
	ErrBadSnapshot        = errors.New("malformed sanitizer snapshot")
)

// Environment classes.
const (
	EnvAllowed   = "allowed"
	EnvDangerous = "dangerous"
	EnvUnknown   = "unknown"
)

// Denial reasons.
const (
	DenyUnregistered = "unregistered_executable"
	DenyDigest       = "digest_mismatch"
	DenyScriptEntry  = "script_entry"
	DenySearchPath   = "untrusted_search_path"
	DenyOwner        = "owner_mismatch"
	DenyEnvLimit     = "environment_limit"
	DenyEnvMalformed = "malformed_environment"
)

const snapshotVersion = 1

// SanitizerConfig carries the hard limits of the sanitizer.
type SanitizerConfig struct {
	MaxExecutables  int
	MaxEnvEntries   int
	MaxAuditEntries int
}

// Executable is one registered executable file and its privilege bits.
type Executable struct {
	Path   string
	Digest string
	Owner  string
	SetUID bool
	SetGID bool
}

// EnvVar is one environment entry as submitted by the caller.
type EnvVar struct {
	Name  string
	Value string
}

// LaunchRequest is one privileged launch attempt and its environment.
type LaunchRequest struct {
	Path        string
	Digest      string
	Owner       string
	Interpreter string
	SearchPath  string
	Env         []EnvVar
}

// SanitizedEnv is the rebuilt environment of one launch.
type SanitizedEnv struct {
	Digest   string
	SafeMode bool
	Kept     []EnvVar
	Removed  []string
}

// LaunchDecision is the result of one launch assessment.
type LaunchDecision struct {
	Allowed   bool
	SafeMode  bool
	Reason    string
	Sanitized SanitizedEnv
	Sequence  uint64
}

// AuditEntry is one launch assessment recorded in the audit trail.
type AuditEntry struct {
	Sequence uint64
	Path     string
	Digest   string
	Owner    string
	Allowed  bool
	Reason   string
	Removed  int
	SafeMode bool
}

// SecureExecSanitizer owns the executable registry, the latched safe mode and
// the audit trail.
type SecureExecSanitizer struct {
	cfg         SanitizerConfig
	mu          sync.Mutex
	executables map[string]Executable
	conclusions map[string]SanitizedEnv
	audit       []AuditEntry
	sequence    uint64
	safeMode    bool
}

// snapshotEnvelope is the persisted, self-validating state of the sanitizer.
type snapshotEnvelope struct {
	Version     int                     `json:"version"`
	Config      SanitizerConfig         `json:"config"`
	Executables []Executable            `json:"executables"`
	SafeMode    bool                    `json:"safe_mode"`
	Audit       []AuditEntry            `json:"audit"`
	Sequence    uint64                  `json:"sequence"`
	Conclusions map[string]SanitizedEnv `json:"conclusions"`
}

var allowedEnvNames = map[string]struct{}{
	"LANG":     {},
	"LC_ALL":   {},
	"LC_CTYPE": {},
	"TZ":       {},
	"TERM":     {},
}

var dangerousEnvNames = map[string]struct{}{
	"LD_PRELOAD":            {},
	"LD_LIBRARY_PATH":       {},
	"LD_AUDIT":              {},
	"DYLD_INSERT_LIBRARIES": {},
	"DYLD_LIBRARY_PATH":     {},
	"PYTHONPATH":            {},
	"PERL5LIB":              {},
	"RUBYLIB":               {},
	"NODE_PATH":             {},
	"BASH_ENV":              {},
	"ENV":                   {},
	"IFS":                   {},
	"GCONV_PATH":            {},
}

var trustedSearchDirs = map[string]struct{}{
	"/usr/local/sbin": {},
	"/usr/sbin":       {},
	"/sbin":           {},
}

// NewSecureExecSanitizer builds an empty sanitizer with the given limits.
func NewSecureExecSanitizer(cfg SanitizerConfig) *SecureExecSanitizer {
	return &SecureExecSanitizer{
		cfg:         cfg,
		executables: make(map[string]Executable),
		conclusions: make(map[string]SanitizedEnv),
	}
}

// Config returns the limits the sanitizer was built with.
func (s *SecureExecSanitizer) Config() SanitizerConfig {
	return s.cfg
}

// isValidDigest reports whether digest is 16..128 ASCII hexadecimal digits.
func isValidDigest(digest string) bool {
	if len(digest) < 16 || len(digest) > 128 {
		return false
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'f':
		case c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

// isValidRegistrationPath reports whether path is absolute and contains no
// parent-directory ("..") segment.
func isValidRegistrationPath(path string) bool {
	if !strings.HasPrefix(path, "/") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}

func validateExecutable(exe Executable) error {
	if !isValidRegistrationPath(exe.Path) || !isValidDigest(exe.Digest) || exe.Owner == "" {
		return ErrInvalidExecutable
	}
	return nil
}

// RegisterExecutable registers one executable file and its privilege bits.
// SetUID and SetGID are stored verbatim.
func (s *SecureExecSanitizer) RegisterExecutable(exe Executable) (Executable, error) {
	if err := validateExecutable(exe); err != nil {
		return Executable{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.executables[exe.Path]; exists {
		return Executable{}, ErrExecutableExists
	}
	if s.cfg.MaxExecutables > 0 && len(s.executables) >= s.cfg.MaxExecutables {
		return Executable{}, ErrExecutableLimit
	}

	s.executables[exe.Path] = exe
	if s.conclusions == nil {
		s.conclusions = make(map[string]SanitizedEnv)
	}
	return exe, nil
}

// Executable returns one registered executable by path.
func (s *SecureExecSanitizer) Executable(path string) (Executable, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	exe, ok := s.executables[path]
	return exe, ok
}

// ClassifyEnv returns the category of one environment variable name after
// uppercase normalization.
func (s *SecureExecSanitizer) ClassifyEnv(name string) string {
	return classifyEnvName(name)
}

func classifyEnvName(name string) string {
	normalized := strings.ToUpper(name)
	if _, ok := allowedEnvNames[normalized]; ok {
		return EnvAllowed
	}
	if _, ok := dangerousEnvNames[normalized]; ok {
		return EnvDangerous
	}
	return EnvUnknown
}

// rebuildAllowlist rebuilds the environment strictly from the allowlist. Every
// entry whose normalized name is allowed survives; every other entry is
// stripped as part of its whole (case-normalized) name group. Results are
// sorted by name and are independent of the input order.
func rebuildAllowlist(env []EnvVar) SanitizedEnv {
	kept := make([]EnvVar, 0, len(env))
	removed := make([]string, 0)

	for _, entry := range env {
		if classifyEnvName(entry.Name) == EnvAllowed {
			kept = append(kept, EnvVar{Name: entry.Name, Value: entry.Value})
		} else {
			removed = append(removed, entry.Name)
		}
	}

	sort.Slice(kept, func(i, j int) bool {
		if kept[i].Name != kept[j].Name {
			return kept[i].Name < kept[j].Name
		}
		return kept[i].Value < kept[j].Value
	})
	sort.Strings(removed)

	return SanitizedEnv{Kept: kept, Removed: removed}
}

// SanitizeEnv always rebuilds the environment from the allowlist. It is a pure
// helper: it never latches safe mode and never touches the audit trail.
func (s *SecureExecSanitizer) SanitizeEnv(env []EnvVar) (SanitizedEnv, error) {
	result := rebuildAllowlist(env)
	result.Digest = ""
	result.SafeMode = false
	return result, nil
}

// trustedSearchPath reports whether every colon-separated component is one of
// the three trusted secure-PATH directories. An empty component is rejected
// because it denotes the current directory.
func trustedSearchPath(searchPath string) bool {
	for _, directory := range strings.Split(searchPath, ":") {
		if _, ok := trustedSearchDirs[directory]; !ok {
			return false
		}
	}
	return true
}

func cloneEnv(env []EnvVar) []EnvVar {
	cloned := make([]EnvVar, len(env))
	copy(cloned, env)
	return cloned
}

func (s *SecureExecSanitizer) appendAuditLocked(entry AuditEntry) {
	s.audit = append(s.audit, entry)
	if s.cfg.MaxAuditEntries > 0 && len(s.audit) > s.cfg.MaxAuditEntries {
		keep := s.cfg.MaxAuditEntries
		trimmed := make([]AuditEntry, keep)
		copy(trimmed, s.audit[len(s.audit)-keep:])
		s.audit = trimmed
	}
}

func (s *SecureExecSanitizer) rememberConclusionLocked(path string, result SanitizedEnv) {
	if s.conclusions == nil {
		s.conclusions = make(map[string]SanitizedEnv)
	}
	s.conclusions[path] = result
}

// Prepare is the single judgment entry point. Every call returns a decision
// and records exactly one audit entry carrying the same sequence number.
func (s *SecureExecSanitizer) Prepare(req LaunchRequest) LaunchDecision {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sequence++
	sequence := s.sequence

	decision := LaunchDecision{Sequence: sequence}
	auditEntry := AuditEntry{
		Sequence: sequence,
		Path:     req.Path,
		Digest:   req.Digest,
		Owner:    req.Owner,
	}

	exe, registered := s.executables[req.Path]
	if !registered {
		// An unknown path never enters safe mode as a result of this request.
		decision.SafeMode = s.safeMode
		decision.Reason = DenyUnregistered
		auditEntry.SafeMode = s.safeMode
		auditEntry.Allowed = false
		auditEntry.Reason = DenyUnregistered
		s.appendAuditLocked(auditEntry)
		return decision
	}

	// Reaching a registered setuid/setgid target latches safe mode at once;
	// the latch can never be cleared for the lifetime of this sanitizer.
	if exe.SetUID || exe.SetGID {
		s.safeMode = true
	}
	mode := s.safeMode
	decision.SafeMode = mode
	auditEntry.SafeMode = mode

	// The reported digest must match the registered digest verbatim so a
	// replaced file can never inherit a previous sanitization conclusion.
	if req.Digest != exe.Digest {
		decision.Reason = DenyDigest
		auditEntry.Reason = DenyDigest
		auditEntry.Allowed = false
		s.appendAuditLocked(auditEntry)
		return decision
	}

	if req.Owner != exe.Owner {
		decision.Reason = DenyOwner
		auditEntry.Reason = DenyOwner
		auditEntry.Allowed = false
		s.appendAuditLocked(auditEntry)
		return decision
	}

	if mode {
		if req.Interpreter != "" {
			decision.Reason = DenyScriptEntry
			auditEntry.Reason = DenyScriptEntry
			auditEntry.Allowed = false
			s.appendAuditLocked(auditEntry)
			return decision
		}

		if req.SearchPath != "" && !trustedSearchPath(req.SearchPath) {
			decision.Reason = DenySearchPath
			auditEntry.Reason = DenySearchPath
			auditEntry.Allowed = false
			s.appendAuditLocked(auditEntry)
			return decision
		}

		sanitized := rebuildAllowlist(req.Env)
		sanitized.Digest = exe.Digest
		sanitized.SafeMode = true

		decision.Allowed = true
		decision.Sanitized = sanitized
		auditEntry.Allowed = true
		auditEntry.Removed = len(sanitized.Removed)

		// The conclusion is bound to the verified digest of this target.
		s.rememberConclusionLocked(req.Path, sanitized)
		s.appendAuditLocked(auditEntry)
		return decision
	}

	// Outside safe mode the environment is passed through untouched.
	sanitized := SanitizedEnv{
		Digest:   exe.Digest,
		SafeMode: false,
		Kept:     cloneEnv(req.Env),
		Removed:  []string{},
	}
	decision.Allowed = true
	decision.Sanitized = sanitized
	auditEntry.Allowed = true

	s.rememberConclusionLocked(req.Path, sanitized)
	s.appendAuditLocked(auditEntry)
	return decision
}

// SafeModeLatched reports whether safe mode has been entered and latched.
func (s *SecureExecSanitizer) SafeModeLatched() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.safeMode
}

// AuditTrail returns the recorded launch assessments in sequence order.
func (s *SecureExecSanitizer) AuditTrail() []AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	trail := make([]AuditEntry, len(s.audit))
	copy(trail, s.audit)
	return trail
}

// Snapshot exports the registry, digest-bound conclusions, the latch, the
// audit trail and the monotonic sequence counter as deterministic JSON.
func (s *SecureExecSanitizer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	executables := make([]Executable, 0, len(s.executables))
	for _, exe := range s.executables {
		executables = append(executables, exe)
	}
	sort.Slice(executables, func(i, j int) bool {
		return executables[i].Path < executables[j].Path
	})

	audit := make([]AuditEntry, len(s.audit))
	copy(audit, s.audit)

	conclusions := make(map[string]SanitizedEnv, len(s.conclusions))
	for path, result := range s.conclusions {
		bound := result
		if result.Kept != nil {
			bound.Kept = append([]EnvVar(nil), result.Kept...)
		}
		if result.Removed != nil {
			bound.Removed = append([]string(nil), result.Removed...)
		}
		conclusions[path] = bound
	}

	data, err := json.Marshal(snapshotEnvelope{
		Version:     snapshotVersion,
		Config:      s.cfg,
		Executables: executables,
		SafeMode:    s.safeMode,
		Audit:       audit,
		Sequence:    s.sequence,
		Conclusions: conclusions,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

func validateSnapshot(envelope *snapshotEnvelope) error {
	if envelope.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version", ErrBadSnapshot)
	}

	registry := make(map[string]Executable, len(envelope.Executables))
	for _, exe := range envelope.Executables {
		if err := validateExecutable(exe); err != nil {
			return fmt.Errorf("%w: invalid registry entry %q", ErrBadSnapshot, exe.Path)
		}
		if _, duplicate := registry[exe.Path]; duplicate {
			return fmt.Errorf("%w: duplicate registry path %q", ErrBadSnapshot, exe.Path)
		}
		registry[exe.Path] = exe
	}
	if envelope.Config.MaxExecutables > 0 && len(envelope.Executables) > envelope.Config.MaxExecutables {
		return fmt.Errorf("%w: registry count exceeds configured limit", ErrBadSnapshot)
	}

	if envelope.Config.MaxAuditEntries > 0 && len(envelope.Audit) > envelope.Config.MaxAuditEntries {
		return fmt.Errorf("%w: audit count exceeds configured limit", ErrBadSnapshot)
	}

	// The retained audit is always a contiguous suffix of the monotonic
	// sequence stream, so count and sequence numbers must agree.
	if len(envelope.Audit) == 0 {
		if envelope.Sequence != 0 {
			return fmt.Errorf("%w: sequence counter without audit records", ErrBadSnapshot)
		}
	} else {
		if envelope.Sequence < uint64(len(envelope.Audit)) {
			return fmt.Errorf("%w: sequence counter smaller than audit count", ErrBadSnapshot)
		}
		firstSequence := envelope.Sequence - uint64(len(envelope.Audit)) + 1
		for index, entry := range envelope.Audit {
			if entry.Sequence != firstSequence+uint64(index) {
				return fmt.Errorf("%w: audit sequence mismatch at index %d", ErrBadSnapshot, index)
			}
		}
	}

	// Every persisted sanitization conclusion must be bound to a digest that
	// exists in the snapshot registry for the same path.
	for path, result := range envelope.Conclusions {
		exe, ok := registry[path]
		if !ok {
			return fmt.Errorf("%w: conclusion for unregistered path %q", ErrBadSnapshot, path)
		}
		if result.Digest != exe.Digest {
			return fmt.Errorf("%w: conclusion digest for %q does not match registry", ErrBadSnapshot, path)
		}
	}

	return nil
}

// Restore loads a snapshot atomically: the payload is decoded and fully
// validated before any live state is replaced, so a bad snapshot leaves the
// sanitizer untouched.
func (s *SecureExecSanitizer) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&envelope); err != nil {
		return err
	}

	executables := make(map[string]Executable, len(envelope.Executables))
	for _, exe := range envelope.Executables {
		executables[exe.Path] = exe
	}

	conclusions := make(map[string]SanitizedEnv, len(envelope.Conclusions))
	for path, result := range envelope.Conclusions {
		conclusions[path] = result
	}

	audit := make([]AuditEntry, len(envelope.Audit))
	copy(audit, envelope.Audit)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.executables = executables
	s.conclusions = conclusions
	s.audit = audit
	s.sequence = envelope.Sequence
	s.safeMode = envelope.SafeMode
	return nil
}
