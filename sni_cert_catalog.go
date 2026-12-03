package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidEntryID    = errors.New("invalid entry id")
	ErrInvalidTenant     = errors.New("invalid tenant")
	ErrInvalidServerName = errors.New("invalid server name")
	ErrEntryExists       = errors.New("entry already exists")
	ErrDuplicatePattern  = errors.New("duplicate server name in tenant")
	ErrEntryLimit        = errors.New("entry limit reached")
	ErrEntryNotFound     = errors.New("entry not found")
	ErrNotReady          = errors.New("entry not ready")
	ErrEntryState        = errors.New("entry state conflict")
	ErrRetainedLimit     = errors.New("retained entry limit reached")
	ErrNoCertificate     = errors.New("no certificate for server name")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// Entry states.
const (
	CertStaged     = "staged"
	CertReady      = "ready"
	CertEnabled    = "enabled"
	CertSuperseded = "superseded"
	CertRemoved    = "removed"
)

// Match kinds.
const (
	MatchExact    = "exact"
	MatchWildcard = "wildcard"
	MatchDefault  = "default"
)

// CatalogConfig carries the hard limits of the catalog.
type CatalogConfig struct {
	MaxEntries  int
	MaxRetained int
}

// CertEntry is one certificate entry of one tenant.
type CertEntry struct {
	EntryID     string
	Tenant      string
	Pattern     string
	State       string
	Generation  int64
	RetainUntil int64
}

// MatchResult is the selected entry of one server name lookup.
type MatchResult struct {
	EntryID    string
	Tenant     string
	ServerName string
	Kind       string
	Generation int64
}

// PinnedMatch is a lookup result pinned to the catalog generation it saw.
type PinnedMatch struct {
	EntryID           string
	Tenant            string
	ServerName        string
	Kind              string
	Generation        int64
	CatalogGeneration int64
}

// SniCertCatalog owns per tenant certificate entries and their selection order.
type SniCertCatalog struct {
	cfg        CatalogConfig
	mu         sync.Mutex
	entries    map[string]*CertEntry
	defaults   map[string]string
	generation int64
}

// NewSniCertCatalog builds an empty catalog with the given limits.
func NewSniCertCatalog(cfg CatalogConfig) *SniCertCatalog {
	return &SniCertCatalog{
		cfg:      cfg,
		entries:  make(map[string]*CertEntry),
		defaults: make(map[string]string),
	}
}

// Config returns the limits the catalog was built with.
func (c *SniCertCatalog) Config() CatalogConfig {
	return c.cfg
}

func normalizeServerName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.TrimRight(name, ".")
	if name == "" {
		return "", ErrInvalidServerName
	}
	if strings.Contains(name, "*") {
		if !strings.HasPrefix(name, "*.") {
			return "", ErrInvalidServerName
		}
		suffix := name[len("*."):]
		if suffix == "" || strings.Contains(suffix, "*") {
			return "", ErrInvalidServerName
		}
	}
	return name, nil
}

func normalizeQueryName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	return strings.TrimRight(name, ".")
}

func isWildcardPattern(pattern string) bool {
	return strings.HasPrefix(pattern, "*.")
}

func wildcardSuffix(pattern string) string {
	return pattern[len("*."):]
}

// wildcardCovers reports whether name is exactly one label deeper than suffix.
func wildcardCovers(suffix, name string) bool {
	if !strings.HasSuffix(name, "."+suffix) {
		return false
	}
	label := name[:len(name)-len(suffix)-1]
	return label != "" && !strings.Contains(label, ".")
}

func validState(state string) bool {
	switch state {
	case CertStaged, CertReady, CertEnabled, CertSuperseded, CertRemoved:
		return true
	}
	return false
}

// Register adds one staged certificate entry.
func (c *SniCertCatalog) Register(entryID, tenant, serverName string) (CertEntry, error) {
	id := strings.TrimSpace(entryID)
	if id == "" {
		return CertEntry{}, ErrInvalidEntryID
	}
	tn := strings.TrimSpace(tenant)
	if tn == "" {
		return CertEntry{}, ErrInvalidTenant
	}
	pattern, err := normalizeServerName(serverName)
	if err != nil {
		return CertEntry{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.entries[id]; ok {
		return CertEntry{}, ErrEntryExists
	}
	active := 0
	for _, e := range c.entries {
		if e.State == CertRemoved {
			continue
		}
		active++
		if e.Tenant == tn && e.Pattern == pattern && e.State != CertSuperseded {
			return CertEntry{}, ErrDuplicatePattern
		}
	}
	if c.cfg.MaxEntries > 0 && active >= c.cfg.MaxEntries {
		return CertEntry{}, ErrEntryLimit
	}

	c.generation++
	entry := &CertEntry{
		EntryID:    id,
		Tenant:     tn,
		Pattern:    pattern,
		State:      CertStaged,
		Generation: c.generation,
	}
	c.entries[id] = entry
	return *entry, nil
}

// MarkReady moves one staged entry into the ready state.
func (c *SniCertCatalog) MarkReady(entryID string) (CertEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[strings.TrimSpace(entryID)]
	if !ok {
		return CertEntry{}, ErrEntryNotFound
	}
	switch entry.State {
	case CertReady:
		return *entry, nil
	case CertStaged:
		c.generation++
		entry.State = CertReady
		entry.Generation = c.generation
		return *entry, nil
	default:
		return CertEntry{}, ErrEntryState
	}
}

// Enable moves one ready entry into the serving state.
func (c *SniCertCatalog) Enable(entryID string) (CertEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[strings.TrimSpace(entryID)]
	if !ok {
		return CertEntry{}, ErrEntryNotFound
	}
	switch entry.State {
	case CertEnabled:
		return *entry, nil
	case CertStaged:
		return CertEntry{}, ErrNotReady
	case CertReady:
		c.generation++
		entry.State = CertEnabled
		entry.Generation = c.generation
		return *entry, nil
	default:
		return CertEntry{}, ErrEntryState
	}
}

// Supersede retires one enabled entry and keeps it queryable until retainUntil.
func (c *SniCertCatalog) Supersede(entryID string, retainUntil int64) (CertEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[strings.TrimSpace(entryID)]
	if !ok {
		return CertEntry{}, ErrEntryNotFound
	}
	if entry.State == CertSuperseded {
		return *entry, nil
	}
	if entry.State != CertEnabled {
		return CertEntry{}, ErrEntryState
	}
	if c.cfg.MaxRetained > 0 {
		retained := 0
		for _, e := range c.entries {
			if e.State == CertSuperseded {
				retained++
			}
		}
		if retained >= c.cfg.MaxRetained {
			return CertEntry{}, ErrRetainedLimit
		}
	}
	c.generation++
	entry.State = CertSuperseded
	entry.RetainUntil = retainUntil
	entry.Generation = c.generation
	return *entry, nil
}

// Remove takes one entry out of the catalog.
func (c *SniCertCatalog) Remove(entryID string) (CertEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[strings.TrimSpace(entryID)]
	if !ok {
		return CertEntry{}, ErrEntryNotFound
	}
	if entry.State == CertRemoved {
		return *entry, nil
	}
	c.generation++
	entry.State = CertRemoved
	entry.Generation = c.generation
	return *entry, nil
}

// SetDefault binds the default entry of one tenant.
func (c *SniCertCatalog) SetDefault(tenant, entryID string) error {
	tn := strings.TrimSpace(tenant)
	if tn == "" {
		return ErrInvalidTenant
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[strings.TrimSpace(entryID)]
	if !ok || entry.Tenant != tn {
		return ErrEntryNotFound
	}
	if entry.State != CertEnabled {
		return ErrEntryState
	}
	c.generation++
	c.defaults[tn] = entry.EntryID
	return nil
}

// matchLocked selects the entry for one server name inside one tenant.
// Callers must hold c.mu.
func (c *SniCertCatalog) matchLocked(tenant, serverName string) (MatchResult, error) {
	tn := strings.TrimSpace(tenant)
	name := normalizeQueryName(serverName)

	defaultMatch := func() (MatchResult, error) {
		if id, ok := c.defaults[tn]; ok {
			if entry, ok := c.entries[id]; ok && entry.State == CertEnabled {
				return MatchResult{
					EntryID:    entry.EntryID,
					Tenant:     tn,
					ServerName: name,
					Kind:       MatchDefault,
					Generation: entry.Generation,
				}, nil
			}
		}
		return MatchResult{}, ErrNoCertificate
	}

	if name == "" {
		return defaultMatch()
	}

	var bestWildcard *CertEntry
	bestSuffix := ""
	for _, entry := range c.entries {
		if entry.Tenant != tn || entry.State != CertEnabled {
			continue
		}
		if entry.Pattern == name {
			return MatchResult{
				EntryID:    entry.EntryID,
				Tenant:     tn,
				ServerName: name,
				Kind:       MatchExact,
				Generation: entry.Generation,
			}, nil
		}
		if !isWildcardPattern(entry.Pattern) {
			continue
		}
		suffix := wildcardSuffix(entry.Pattern)
		if !wildcardCovers(suffix, name) {
			continue
		}
		if bestWildcard == nil ||
			len(suffix) > len(bestSuffix) ||
			(len(suffix) == len(bestSuffix) && entry.EntryID < bestWildcard.EntryID) {
			bestWildcard = entry
			bestSuffix = suffix
		}
	}
	if bestWildcard != nil {
		return MatchResult{
			EntryID:    bestWildcard.EntryID,
			Tenant:     tn,
			ServerName: name,
			Kind:       MatchWildcard,
			Generation: bestWildcard.Generation,
		}, nil
	}
	return defaultMatch()
}

// Match selects the certificate entry of one server name inside a tenant.
func (c *SniCertCatalog) Match(tenant, serverName string) (MatchResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.matchLocked(tenant, serverName)
}

// Acquire pins the selection of one server name to the current catalog generation.
func (c *SniCertCatalog) Acquire(tenant, serverName string) (PinnedMatch, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	match, err := c.matchLocked(tenant, serverName)
	if err != nil {
		return PinnedMatch{}, err
	}
	return PinnedMatch{
		EntryID:           match.EntryID,
		Tenant:            match.Tenant,
		ServerName:        match.ServerName,
		Kind:              match.Kind,
		Generation:        match.Generation,
		CatalogGeneration: c.generation,
	}, nil
}

// Entries lists the entries of one tenant ordered by server name.
func (c *SniCertCatalog) Entries(tenant string) []CertEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	tn := strings.TrimSpace(tenant)
	var listed []CertEntry
	for _, entry := range c.entries {
		if entry.Tenant != tn || entry.State == CertRemoved {
			continue
		}
		listed = append(listed, *entry)
	}
	sort.Slice(listed, func(i, j int) bool {
		if listed[i].Pattern != listed[j].Pattern {
			return listed[i].Pattern < listed[j].Pattern
		}
		return listed[i].EntryID < listed[j].EntryID
	})
	return listed
}

// SweepRetained removes superseded entries whose retention has ended.
func (c *SniCertCatalog) SweepRetained(tick int64) []CertEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	var swept []CertEntry
	for _, entry := range c.entries {
		if entry.State != CertSuperseded || entry.RetainUntil > tick {
			continue
		}
		entry.State = CertRemoved
		c.generation++
		entry.Generation = c.generation
		swept = append(swept, *entry)
	}
	sort.Slice(swept, func(i, j int) bool {
		return swept[i].EntryID < swept[j].EntryID
	})
	return swept
}

type catalogSnapshot struct {
	Entries    []CertEntry       `json:"entries"`
	Defaults   map[string]string `json:"defaults"`
	Generation int64             `json:"generation"`
}

// Snapshot exports entries, defaults and the catalog generation.
func (c *SniCertCatalog) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := catalogSnapshot{
		Defaults:   make(map[string]string, len(c.defaults)),
		Generation: c.generation,
	}
	for _, entry := range c.entries {
		snap.Entries = append(snap.Entries, *entry)
	}
	sort.Slice(snap.Entries, func(i, j int) bool {
		return snap.Entries[i].EntryID < snap.Entries[j].EntryID
	})
	for tenant, id := range c.defaults {
		snap.Defaults[tenant] = id
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (c *SniCertCatalog) Restore(data []byte) error {
	var snap catalogSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	entries := make(map[string]*CertEntry, len(snap.Entries))
	for i := range snap.Entries {
		entry := snap.Entries[i]
		if entry.EntryID == "" || entry.Tenant == "" || entry.Pattern == "" {
			return ErrBadSnapshot
		}
		if !validState(entry.State) {
			return ErrBadSnapshot
		}
		if _, ok := entries[entry.EntryID]; ok {
			return ErrBadSnapshot
		}
		copied := entry
		entries[entry.EntryID] = &copied
	}
	defaults := make(map[string]string, len(snap.Defaults))
	for tenant, id := range snap.Defaults {
		entry, ok := entries[id]
		if !ok || entry.Tenant != tenant {
			return ErrBadSnapshot
		}
		defaults[tenant] = id
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = entries
	c.defaults = defaults
	c.generation = snap.Generation
	return nil
}
