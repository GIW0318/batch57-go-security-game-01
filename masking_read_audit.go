package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Error codes returned by the masking read audit module.
var (
	ErrInvalidRead         = errors.New("invalid read request")
	ErrInvalidRule         = errors.New("invalid masking rule")
	ErrRuleVersionConflict = errors.New("masking rule version conflict")
	ErrRuleNotFound        = errors.New("masking rule version not found")
	ErrWindowSealed        = errors.New("audit window sealed")
	ErrTickRegression      = errors.New("tick regression")
	ErrBadSnapshot         = errors.New("malformed audit snapshot")
)

// MaskingConfig carries the hard limits of the module.
type MaskingConfig struct {
	WindowTicks      int
	MaxCountPerEntry int
}

// RuleSpec is one masking rule bound to a rule version.
type RuleSpec struct {
	FieldPath string
	Prefix    bool
	Label     string
}

// ReadRequest is one read of an object by a subject.
type ReadRequest struct {
	ReadID  string
	Subject string
	Object  string
	Paths   []string
}

// AuditEntry is one merged bookkeeping record of masked field reads.
type AuditEntry struct {
	EntryID   string
	Subject   string
	Object    string
	Path      string
	Version   int
	Label     string
	Window    int
	Count     int
	Truncated bool
	Sealed    bool
}

const (
	entryIDPrefix  = "aq-"
	entryIDWidth   = 6
	snapshotMagic  = "gsb/batch57-go-safety-other-04/masking-read-audit"
	snapshotFormat = 1
)

// mergeKey identifies the single record that accumulates reads of one
// subject, object and resolved field path inside one accounting window.
type mergeKey struct {
	subject string
	object  string
	path    string
	window  int
}

// snapshotRuleVersion is the persisted form of one installed rule version.
type snapshotRuleVersion struct {
	Version int        `json:"version"`
	Rules   []RuleSpec `json:"rules"`
}

// snapshotData is the byte representation of the whole module state. It is
// only ever produced and consumed by this package.
type snapshotData struct {
	Magic         string                `json:"magic"`
	Format        int                   `json:"format"`
	Config        MaskingConfig         `json:"config"`
	Tick          int                   `json:"tick"`
	ActiveVersion int                   `json:"active_version"`
	Seq           int                   `json:"seq"`
	Rules         []snapshotRuleVersion `json:"rules"`
	Entries       []AuditEntry          `json:"entries"`
	ReadIDs       map[string][]string   `json:"read_ids"`
	SealedWindows []int                 `json:"sealed_windows"`
}

// MaskingReadAudit owns rule versions, read bookkeeping entries and windows.
type MaskingReadAudit struct {
	cfg MaskingConfig
	mu  sync.Mutex

	tick          int
	activeVersion int
	versions      map[int][]RuleSpec

	seq       int
	entries   []*AuditEntry
	byID      map[string]*AuditEntry
	merge     map[mergeKey]*AuditEntry
	readIDs   map[string][]string
	sealedWin map[int]bool
}

// NewMaskingReadAudit builds an empty module with the given limits.
func NewMaskingReadAudit(cfg MaskingConfig) *MaskingReadAudit {
	return &MaskingReadAudit{
		cfg:       cfg,
		versions:  make(map[int][]RuleSpec),
		byID:      make(map[string]*AuditEntry),
		merge:     make(map[mergeKey]*AuditEntry),
		readIDs:   make(map[string][]string),
		sealedWin: make(map[int]bool),
	}
}

// Config returns the limits the module was built with.
func (a *MaskingReadAudit) Config() MaskingConfig {
	return a.cfg
}

// effectiveWindowTicks returns the accounting window length; non-positive
// values are treated as one tick.
func (a *MaskingReadAudit) effectiveWindowTicks() int {
	if a.cfg.WindowTicks < 1 {
		return 1
	}
	return a.cfg.WindowTicks
}

// effectiveMaxCount returns the per-entry accumulation cap; non-positive
// values are treated as one.
func (a *MaskingReadAudit) effectiveMaxCount() int {
	if a.cfg.MaxCountPerEntry < 1 {
		return 1
	}
	return a.cfg.MaxCountPerEntry
}

func (a *MaskingReadAudit) windowOf(tick int) int {
	return tick / a.effectiveWindowTicks()
}

func isBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func containsWhitespace(s string) bool {
	return strings.IndexFunc(s, unicode.IsSpace) >= 0
}

// validateRules checks a candidate rule batch without touching module state.
// An empty batch, blank/whitespace-bearing paths and duplicated paths inside
// the same version are all invalid.
func validateRules(rules []RuleSpec) error {
	if len(rules) == 0 {
		return ErrInvalidRule
	}
	seen := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		path := rule.FieldPath
		if path == "" || isBlank(path) || containsWhitespace(path) {
			return ErrInvalidRule
		}
		if _, duplicate := seen[path]; duplicate {
			return ErrInvalidRule
		}
		seen[path] = struct{}{}
	}
	return nil
}

// ruleMatches reports whether one rule governs the given field path. A
// prefix rule matches its own root and dotted descendants only at a separator
// boundary, so "user.email" never matches "user.email_verified".
func ruleMatches(rule RuleSpec, path string) bool {
	if !rule.Prefix {
		return path == rule.FieldPath
	}
	if path == rule.FieldPath {
		return true
	}
	return strings.HasPrefix(path, rule.FieldPath+".")
}

// resolveRule picks the governing rule for path inside one version. When
// several rules match, the longest field path wins; equal lengths fall back
// to the lexicographically smaller field path.
func resolveRule(rules []RuleSpec, path string) (RuleSpec, bool) {
	var best RuleSpec
	bestPath := ""
	bestLength := -1
	found := false
	for _, rule := range rules {
		if !ruleMatches(rule, path) {
			continue
		}
		pathLength := len(rule.FieldPath)
		if !found || pathLength > bestLength || (pathLength == bestLength && rule.FieldPath < bestPath) {
			best = rule
			bestPath = rule.FieldPath
			bestLength = pathLength
			found = true
		}
	}
	return best, found
}

// entryIDSequence extracts the numeric suffix of a generated entry id.
func entryIDSequence(entryID string) (int, bool) {
	if !strings.HasPrefix(entryID, entryIDPrefix) {
		return 0, false
	}
	digits := entryID[len(entryIDPrefix):]
	if digits == "" {
		return 0, false
	}
	sequence := 0
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
		sequence = sequence*10 + int(r-'0')
	}
	return sequence, true
}

// compareEntryIDs orders generated ids by their monotonic sequence and falls
// back to lexicographic order for ids not produced by this module.
func compareEntryIDs(left, right string) int {
	leftSequence, leftOK := entryIDSequence(left)
	rightSequence, rightOK := entryIDSequence(right)
	if leftOK && rightOK {
		switch {
		case leftSequence < rightSequence:
			return -1
		case leftSequence > rightSequence:
			return 1
		default:
			return 0
		}
	}
	return strings.Compare(left, right)
}

// sortEntries orders records by window ascending and then entry id ascending.
func sortEntries(entries []AuditEntry) []AuditEntry {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Window != entries[j].Window {
			return entries[i].Window < entries[j].Window
		}
		return compareEntryIDs(entries[i].EntryID, entries[j].EntryID) < 0
	})
	return entries
}

// nextEntryID allocates the next unique, monotonic entry identifier.
func (a *MaskingReadAudit) nextEntryID() string {
	a.seq++
	return fmt.Sprintf("%s%0*d", entryIDPrefix, entryIDWidth, a.seq)
}

// InstallRules binds one rule version. Versions only move forward, and a
// rejected batch never mutates the active version or the stored rules.
func (a *MaskingReadAudit) InstallRules(version int, rules []RuleSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if version <= a.activeVersion {
		return ErrRuleVersionConflict
	}
	if err := validateRules(rules); err != nil {
		return err
	}

	installed := make([]RuleSpec, len(rules))
	copy(installed, rules)
	a.versions[version] = installed
	a.activeVersion = version
	return nil
}

// ActiveVersion returns the rule version used by new reads.
func (a *MaskingReadAudit) ActiveVersion() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activeVersion
}

// ResolvePath returns the rule that governs one field path in a version.
func (a *MaskingReadAudit) ResolvePath(version int, path string) (RuleSpec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rules, ok := a.versions[version]
	if !ok {
		return RuleSpec{}, false
	}
	return resolveRule(rules, path)
}

// AdvanceTo moves the module clock forward and opens new windows. A tick that
// does not move forward is rejected; crossing into a new window seals every
// entry of the previous windows.
func (a *MaskingReadAudit) AdvanceTo(tick int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < a.tick {
		return ErrTickRegression
	}
	if tick == a.tick {
		return nil
	}

	previousWindow := a.windowOf(a.tick)
	nextWindow := a.windowOf(tick)
	a.tick = tick

	if nextWindow > previousWindow {
		for _, entry := range a.entries {
			if entry.Window < nextWindow {
				entry.Sealed = true
			}
		}
		for window := previousWindow; window < nextWindow; window++ {
			a.sealedWin[window] = true
		}
	}
	return nil
}

// Tick returns the current module tick.
func (a *MaskingReadAudit) Tick() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tick
}

// SubmitRead records the masked fields of one read request. All validation,
// idempotency handling, merging and accounting happen under the same lock so
// concurrent submissions of one read identifier produce exactly one record.
func (a *MaskingReadAudit) SubmitRead(req ReadRequest) ([]AuditEntry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(req.ReadID) || isBlank(req.Subject) || isBlank(req.Object) || len(req.Paths) == 0 {
		return nil, ErrInvalidRead
	}

	// Duplicate path strings inside one request are counted once while the
	// first-seen order is preserved for the returned records.
	paths := make([]string, 0, len(req.Paths))
	seenPaths := make(map[string]struct{}, len(req.Paths))
	for _, path := range req.Paths {
		if isBlank(path) {
			return nil, ErrInvalidRead
		}
		if _, duplicate := seenPaths[path]; duplicate {
			continue
		}
		seenPaths[path] = struct{}{}
		paths = append(paths, path)
	}

	// Idempotent replay: return the live records first produced for this read
	// identifier. The replay never increments counts or creates records, and
	// it is unaffected by window advancement or sealing.
	if entryIDs, seen := a.readIDs[req.ReadID]; seen {
		results := make([]AuditEntry, 0, len(entryIDs))
		for _, entryID := range entryIDs {
			if entry, ok := a.byID[entryID]; ok {
				results = append(results, *entry)
			}
		}
		return results, nil
	}

	rules, installed := a.versions[a.activeVersion]
	if a.activeVersion == 0 || !installed || len(rules) == 0 {
		return nil, ErrRuleNotFound
	}

	window := a.windowOf(a.tick)
	if a.sealedWin[window] {
		return nil, ErrWindowSealed
	}

	capacity := a.effectiveMaxCount()
	results := make([]AuditEntry, 0, len(paths))
	producedIDs := make([]string, 0, len(paths))
	resolvedCanonical := make(map[string]struct{})

	for _, path := range paths {
		rule, matched := resolveRule(rules, path)
		if !matched {
			continue
		}

		// Distinct request paths resolving to the same canonical rule path
		// contribute at most one accumulation to this read event.
		canonicalPath := rule.FieldPath
		if _, counted := resolvedCanonical[canonicalPath]; counted {
			continue
		}
		resolvedCanonical[canonicalPath] = struct{}{}

		key := mergeKey{
			subject: req.Subject,
			object:  req.Object,
			path:    canonicalPath,
			window:  window,
		}
		entry := a.merge[key]
		if entry == nil {
			entry = &AuditEntry{
				EntryID: a.nextEntryID(),
				Subject: req.Subject,
				Object:  req.Object,
				Path:    canonicalPath,
				Version: a.activeVersion,
				Label:   rule.Label,
				Window:  window,
			}
			a.entries = append(a.entries, entry)
			a.byID[entry.EntryID] = entry
			a.merge[key] = entry
		}

		if entry.Count < capacity {
			entry.Count++
		} else {
			// Already at (or beyond) the cap: stop accumulating and flag the
			// record as truncated. Reaching the cap exactly is not truncation.
			entry.Truncated = true
		}

		results = append(results, *entry)
		producedIDs = append(producedIDs, entry.EntryID)
	}

	a.readIDs[req.ReadID] = producedIDs
	return results, nil
}

// SealCurrent seals the current window and returns its number. Sealed windows
// reject new reads, while their records remain visible to queries and never
// merge or change again.
func (a *MaskingReadAudit) SealCurrent() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	window := a.windowOf(a.tick)
	a.sealedWin[window] = true
	for _, entry := range a.entries {
		if entry.Window == window {
			entry.Sealed = true
		}
	}
	return window, nil
}

// Entries lists the entries of one subject and object, ordered by window
// ascending and then entry identifier ascending.
func (a *MaskingReadAudit) Entries(subject, object string) []AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()

	result := make([]AuditEntry, 0)
	for _, entry := range a.entries {
		if entry.Subject == subject && entry.Object == object {
			result = append(result, *entry)
		}
	}
	return sortEntries(result)
}

// Entry returns one entry by identifier.
func (a *MaskingReadAudit) Entry(entryID string) (AuditEntry, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.byID[entryID]
	if !ok {
		return AuditEntry{}, false
	}
	return *entry, true
}

// EntriesByVersion lists every entry recorded under one rule version, keeping
// the version captured at read time; later rule generations never relabel it.
func (a *MaskingReadAudit) EntriesByVersion(version int) []AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()

	result := make([]AuditEntry, 0)
	for _, entry := range a.entries {
		if entry.Version == version {
			result = append(result, *entry)
		}
	}
	return sortEntries(result)
}

// Snapshot exports rule versions, entries, read identifiers, tick and seal
// state as self-describing JSON bytes.
func (a *MaskingReadAudit) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := snapshotData{
		Magic:         snapshotMagic,
		Format:        snapshotFormat,
		Config:        a.cfg,
		Tick:          a.tick,
		ActiveVersion: a.activeVersion,
		Seq:           a.seq,
		Rules:         make([]snapshotRuleVersion, 0, len(a.versions)),
		Entries:       make([]AuditEntry, 0, len(a.entries)),
		ReadIDs:       make(map[string][]string, len(a.readIDs)),
		SealedWindows: make([]int, 0, len(a.sealedWin)),
	}

	for version, rules := range a.versions {
		snap.Rules = append(snap.Rules, snapshotRuleVersion{
			Version: version,
			Rules:   append([]RuleSpec(nil), rules...),
		})
	}
	sort.Slice(snap.Rules, func(i, j int) bool {
		return snap.Rules[i].Version < snap.Rules[j].Version
	})

	for _, entry := range a.entries {
		snap.Entries = append(snap.Entries, *entry)
	}
	for readID, entryIDs := range a.readIDs {
		snap.ReadIDs[readID] = append([]string(nil), entryIDs...)
	}
	for window := range a.sealedWin {
		snap.SealedWindows = append(snap.SealedWindows, window)
	}
	sort.Ints(snap.SealedWindows)

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot. The payload is fully parsed and validated before
// any live state is replaced; a failure returns ErrBadSnapshot and leaves the
// current module state untouched.
func (a *MaskingReadAudit) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Format != snapshotFormat {
		return ErrBadSnapshot
	}
	if snap.Tick < 0 || snap.Seq < 0 || snap.ActiveVersion < 0 {
		return ErrBadSnapshot
	}

	versions := make(map[int][]RuleSpec, len(snap.Rules))
	highestVersion := 0
	for _, ruleVersion := range snap.Rules {
		if ruleVersion.Version <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := versions[ruleVersion.Version]; exists {
			return ErrBadSnapshot
		}
		if err := validateRules(ruleVersion.Rules); err != nil {
			return ErrBadSnapshot
		}
		versions[ruleVersion.Version] = append([]RuleSpec(nil), ruleVersion.Rules...)
		if ruleVersion.Version > highestVersion {
			highestVersion = ruleVersion.Version
		}
	}
	if snap.ActiveVersion != highestVersion {
		return ErrBadSnapshot
	}

	entries := make([]*AuditEntry, len(snap.Entries))
	byID := make(map[string]*AuditEntry, len(snap.Entries))
	merge := make(map[mergeKey]*AuditEntry, len(snap.Entries))
	maxIDSequence := 0
	for index := range snap.Entries {
		record := snap.Entries[index]
		if record.EntryID == "" {
			return ErrBadSnapshot
		}
		if _, exists := byID[record.EntryID]; exists {
			return ErrBadSnapshot
		}
		if sequence, ok := entryIDSequence(record.EntryID); ok && sequence > maxIDSequence {
			maxIDSequence = sequence
		}

		entry := record
		entries[index] = &entry
		byID[record.EntryID] = entries[index]

		key := mergeKey{
			subject: record.Subject,
			object:  record.Object,
			path:    record.Path,
			window:  record.Window,
		}
		if existing, exists := merge[key]; exists && existing.EntryID != record.EntryID {
			return ErrBadSnapshot
		}
		merge[key] = entries[index]
	}

	readIDs := make(map[string][]string, len(snap.ReadIDs))
	for readID, entryIDs := range snap.ReadIDs {
		if isBlank(readID) {
			return ErrBadSnapshot
		}
		restoredIDs := make([]string, 0, len(entryIDs))
		for _, entryID := range entryIDs {
			if _, exists := byID[entryID]; !exists {
				return ErrBadSnapshot
			}
			restoredIDs = append(restoredIDs, entryID)
		}
		readIDs[readID] = restoredIDs
	}

	sealedWindows := make(map[int]bool, len(snap.SealedWindows))
	for _, window := range snap.SealedWindows {
		if window < 0 {
			return ErrBadSnapshot
		}
		sealedWindows[window] = true
	}

	sequence := snap.Seq
	if sequence < maxIDSequence {
		sequence = maxIDSequence
	}

	// Every check passed: replace the state atomically.
	a.tick = snap.Tick
	a.activeVersion = snap.ActiveVersion
	a.versions = versions
	a.seq = sequence
	a.entries = entries
	a.byID = byID
	a.merge = merge
	a.readIDs = readIDs
	a.sealedWin = sealedWindows
	return nil
}
