package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Hard limits of the component identity normalizer.
const (
	MaxSources    = 8
	MaxEntries    = 128
	MaxQualifiers = 8
)

// Errors returned by the component identity normalizer.
var (
	ErrInvalidSource  = errors.New("invalid source policy")
	ErrUnknownSource  = errors.New("unknown source")
	ErrSourceLimit    = errors.New("source limit reached")
	ErrInvalidEntry   = errors.New("invalid component entry")
	ErrEntryConflict  = errors.New("entry id conflict")
	ErrEntryNotFound  = errors.New("component entry not found")
	ErrEntryLimit     = errors.New("component entry limit reached")
	ErrQualifierLimit = errors.New("qualifier limit reached")
	ErrBadSnapshot    = errors.New("malformed component snapshot")
)

// ComponentID is the four segment identity of one component.
type ComponentID struct {
	Ecosystem string
	Namespace string
	Name      string
	Version   string
}

// SourcePolicy registers one SBOM source and its trust rank.
type SourcePolicy struct {
	Name  string
	Trust int
}

// ComponentEntry is one component entry submitted by a source.
type ComponentEntry struct {
	EntryID    string
	Source     string
	ID         ComponentID
	Qualifiers map[string]string
	Digest     string
}

// Candidate is one isolated digest candidate of a conflicted identity.
type Candidate struct {
	Digest     string
	Sources    []string
	Qualifiers map[string]string
}

// ClusterState is the normalized state of one component identity.
type ClusterState struct {
	ID         ComponentID
	Key        string
	Sources    []string
	Qualifiers map[string]string
	Digest     string
	Conflicted bool
	Candidates []Candidate
}

// NormalizerStats accumulates module wide counters.
type NormalizerStats struct {
	Entries          int
	Clusters         int
	Conflicted       int
	Candidates       int
	WithdrawnEntries int
}

// ComponentIdentityNormalizer merges multi source component entries by their
// four segment identity and isolates conflicting digests as candidates.
type ComponentIdentityNormalizer struct {
	mu sync.Mutex
}

// NewComponentIdentityNormalizer registers the source policies and their
// trust ranks.
func NewComponentIdentityNormalizer(policies []SourcePolicy) (*ComponentIdentityNormalizer, error) {
	return nil, errNotImplemented
}

// Policies returns the registered source policies.
func (n *ComponentIdentityNormalizer) Policies() []SourcePolicy {
	return nil
}

// Submit adds one component entry and returns its entry id.
func (n *ComponentIdentityNormalizer) Submit(entry ComponentEntry) (string, error) {
	return "", errNotImplemented
}

// WithdrawSource removes every entry of one source and recomputes clusters.
func (n *ComponentIdentityNormalizer) WithdrawSource(source string) (int, error) {
	return 0, errNotImplemented
}

// WithdrawEntry removes one component entry by id.
func (n *ComponentIdentityNormalizer) WithdrawEntry(entryID string) error {
	return errNotImplemented
}

// Normalize returns all merged and conflicted clusters ordered by identity
// key.
func (n *ComponentIdentityNormalizer) Normalize() []ClusterState {
	return nil
}

// Cluster returns the normalized state of one component identity.
func (n *ComponentIdentityNormalizer) Cluster(id ComponentID) (ClusterState, bool) {
	return ClusterState{}, false
}

// CandidatesFor returns the isolated candidates of one identity ordered by
// digest.
func (n *ComponentIdentityNormalizer) CandidatesFor(id ComponentID) []Candidate {
	return nil
}

// Conflicts lists only the conflicted identities.
func (n *ComponentIdentityNormalizer) Conflicts() []ClusterState {
	return nil
}

// Stats returns a copy of the module counters.
func (n *ComponentIdentityNormalizer) Stats() NormalizerStats {
	return NormalizerStats{}
}

// Snapshot exports sources, entries, clusters and candidates.
func (n *ComponentIdentityNormalizer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the normalizer state atomically from a snapshot.
func (n *ComponentIdentityNormalizer) Restore(data []byte) error {
	return errNotImplemented
}
