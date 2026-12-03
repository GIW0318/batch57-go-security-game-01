package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg CatalogConfig
	mu  sync.Mutex
}

// NewSniCertCatalog builds an empty catalog with the given limits.
func NewSniCertCatalog(cfg CatalogConfig) *SniCertCatalog {
	return &SniCertCatalog{cfg: cfg}
}

// Config returns the limits the catalog was built with.
func (c *SniCertCatalog) Config() CatalogConfig {
	return c.cfg
}

// Register adds one staged certificate entry.
func (c *SniCertCatalog) Register(entryID, tenant, serverName string) (CertEntry, error) {
	return CertEntry{}, errNotImplemented
}

// MarkReady moves one staged entry into the ready state.
func (c *SniCertCatalog) MarkReady(entryID string) (CertEntry, error) {
	return CertEntry{}, errNotImplemented
}

// Enable moves one ready entry into the serving state.
func (c *SniCertCatalog) Enable(entryID string) (CertEntry, error) {
	return CertEntry{}, errNotImplemented
}

// Supersede retires one enabled entry and keeps it queryable until retainUntil.
func (c *SniCertCatalog) Supersede(entryID string, retainUntil int64) (CertEntry, error) {
	return CertEntry{}, errNotImplemented
}

// Remove takes one entry out of the catalog.
func (c *SniCertCatalog) Remove(entryID string) (CertEntry, error) {
	return CertEntry{}, errNotImplemented
}

// SetDefault binds the default entry of one tenant.
func (c *SniCertCatalog) SetDefault(tenant, entryID string) error {
	return errNotImplemented
}

// Match selects the certificate entry of one server name inside a tenant.
func (c *SniCertCatalog) Match(tenant, serverName string) (MatchResult, error) {
	return MatchResult{}, errNotImplemented
}

// Acquire pins the selection of one server name to the current catalog generation.
func (c *SniCertCatalog) Acquire(tenant, serverName string) (PinnedMatch, error) {
	return PinnedMatch{}, errNotImplemented
}

// Entries lists the entries of one tenant ordered by server name.
func (c *SniCertCatalog) Entries(tenant string) []CertEntry {
	return nil
}

// SweepRetained removes superseded entries whose retention has ended.
func (c *SniCertCatalog) SweepRetained(tick int64) []CertEntry {
	return nil
}

// Snapshot exports entries, defaults and the catalog generation.
func (c *SniCertCatalog) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (c *SniCertCatalog) Restore(data []byte) error {
	return errNotImplemented
}
