package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// snapshotVersion is the serialized snapshot format understood by Restore.
const snapshotVersion = 1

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

// identityKey is the normalized four segment component identity.
type identityKey struct {
	Ecosystem string
	Namespace string
	Name      string
	Version   string
}

func normalizeIdentity(id ComponentID) identityKey {
	return identityKey{
		Ecosystem: strings.ToLower(id.Ecosystem),
		Namespace: strings.ToLower(id.Namespace),
		Name:      id.Name,
		Version:   id.Version,
	}
}

func (k identityKey) componentID() ComponentID {
	return ComponentID{Ecosystem: k.Ecosystem, Namespace: k.Namespace, Name: k.Name, Version: k.Version}
}

func (k identityKey) label() string {
	return k.Ecosystem + "|" + k.Namespace + "|" + k.Name + "|" + k.Version
}

func compareIdentityKeys(a, b identityKey) int {
	if result := strings.Compare(a.Ecosystem, b.Ecosystem); result != 0 {
		return result
	}
	if result := strings.Compare(a.Namespace, b.Namespace); result != 0 {
		return result
	}
	if result := strings.Compare(a.Name, b.Name); result != 0 {
		return result
	}
	return strings.Compare(a.Version, b.Version)
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// normalizeDigest trims surrounding whitespace, lowercases and validates the
// hex digest length and alphabet.
func normalizeDigest(raw string) (string, bool) {
	digest := strings.ToLower(strings.TrimSpace(raw))
	if len(digest) < 8 || len(digest) > 128 {
		return "", false
	}
	for index := 0; index < len(digest); index++ {
		character := digest[index]
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return "", false
		}
	}
	return digest, true
}

func qualifierMapsEqual(first, second map[string]string) bool {
	if len(first) != len(second) {
		return false
	}
	for key, value := range first {
		other, exists := second[key]
		if !exists || other != value {
			return false
		}
	}
	return true
}

// storedEntry is the canonicalized record kept by the normalizer.
type storedEntry struct {
	EntryID    string            `json:"entry_id"`
	Source     string            `json:"source"`
	ID         ComponentID       `json:"id"`
	Qualifiers map[string]string `json:"qualifiers"`
	Digest     string            `json:"digest"`
}

// snapshotEnvelope is the serialized normalizer state.
type snapshotEnvelope struct {
	Version          int            `json:"version"`
	Policies         []SourcePolicy `json:"policies"`
	Entries          []storedEntry  `json:"entries"`
	WithdrawnEntries int            `json:"withdrawn_entries"`
}

// sourceContribution is the merged view of one non-contradictory source
// inside one identity key.
type sourceContribution struct {
	source     string
	digest     string
	qualifiers map[string]string
}

type qualifierWinner struct {
	value  string
	source string
	trust  int
}

// ComponentIdentityNormalizer merges multi source component entries by their
// four segment identity and isolates conflicting digests as candidates.
type ComponentIdentityNormalizer struct {
	mu        sync.Mutex
	policies  []SourcePolicy
	trust     map[string]int
	entries   map[string]*storedEntry
	withdrawn int
}

// NewComponentIdentityNormalizer registers the source policies and their
// trust ranks.
func NewComponentIdentityNormalizer(policies []SourcePolicy) (*ComponentIdentityNormalizer, error) {
	if len(policies) > MaxSources {
		return nil, ErrSourceLimit
	}
	registered := make([]SourcePolicy, 0, len(policies))
	trust := make(map[string]int, len(policies))
	seen := make(map[string]struct{}, len(policies))
	for _, policy := range policies {
		if isBlank(policy.Name) || policy.Trust < 0 {
			return nil, ErrInvalidSource
		}
		if _, duplicate := seen[policy.Name]; duplicate {
			return nil, ErrInvalidSource
		}
		seen[policy.Name] = struct{}{}
		registered = append(registered, SourcePolicy{Name: policy.Name, Trust: policy.Trust})
		trust[policy.Name] = policy.Trust
	}
	return &ComponentIdentityNormalizer{
		policies: registered,
		trust:    trust,
		entries:  make(map[string]*storedEntry),
	}, nil
}

// Policies returns a copy of the registered source policies in registration
// order.
func (n *ComponentIdentityNormalizer) Policies() []SourcePolicy {
	n.mu.Lock()
	defer n.mu.Unlock()
	policies := make([]SourcePolicy, len(n.policies))
	copy(policies, n.policies)
	return policies
}

// Submit adds one component entry and returns its entry id.
func (n *ComponentIdentityNormalizer) Submit(entry ComponentEntry) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if isBlank(entry.EntryID) || isBlank(entry.Source) ||
		isBlank(entry.ID.Ecosystem) ||
		isBlank(entry.ID.Name) || isBlank(entry.ID.Version) {
		return "", ErrInvalidEntry
	}
	digest, validDigest := normalizeDigest(entry.Digest)
	if !validDigest {
		return "", ErrInvalidEntry
	}
	for qualifierKey := range entry.Qualifiers {
		if isBlank(qualifierKey) {
			return "", ErrInvalidEntry
		}
	}
	if len(entry.Qualifiers) > MaxQualifiers {
		return "", ErrQualifierLimit
	}
	if _, sourceRegistered := n.trust[entry.Source]; !sourceRegistered {
		return "", ErrUnknownSource
	}

	key := normalizeIdentity(entry.ID)
	if existing, exists := n.entries[entry.EntryID]; exists {
		sameContent := existing.Source == entry.Source &&
			existing.Digest == digest &&
			existing.ID == key.componentID() &&
			qualifierMapsEqual(existing.Qualifiers, entry.Qualifiers)
		if sameContent {
			return entry.EntryID, nil
		}
		return "", ErrEntryConflict
	}
	if len(n.entries) >= MaxEntries {
		return "", ErrEntryLimit
	}

	qualifiers := make(map[string]string, len(entry.Qualifiers))
	for qualifierKey, qualifierValue := range entry.Qualifiers {
		qualifiers[qualifierKey] = qualifierValue
	}
	n.entries[entry.EntryID] = &storedEntry{
		EntryID:    entry.EntryID,
		Source:     entry.Source,
		ID:         key.componentID(),
		Qualifiers: qualifiers,
		Digest:     digest,
	}
	return entry.EntryID, nil
}

// WithdrawSource removes every entry of one source and recomputes clusters.
func (n *ComponentIdentityNormalizer) WithdrawSource(source string) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, registered := n.trust[source]; !registered {
		return 0, ErrUnknownSource
	}
	removed := 0
	for entryID, entry := range n.entries {
		if entry.Source == source {
			delete(n.entries, entryID)
			removed++
		}
	}
	n.withdrawn += removed
	return removed, nil
}

// WithdrawEntry removes one component entry by id.
func (n *ComponentIdentityNormalizer) WithdrawEntry(entryID string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, exists := n.entries[entryID]; !exists {
		return ErrEntryNotFound
	}
	delete(n.entries, entryID)
	n.withdrawn++
	return nil
}

// Normalize returns all merged and conflicted clusters ordered by identity
// key.
func (n *ComponentIdentityNormalizer) Normalize() []ClusterState {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buildClustersLocked()
}

// Cluster returns the normalized state of one component identity.
func (n *ComponentIdentityNormalizer) Cluster(id ComponentID) (ClusterState, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.clusterByIDLocked(id)
}

// CandidatesFor returns the isolated candidates of one identity ordered by
// digest. Non-conflicted and unknown identities return an empty slice.
func (n *ComponentIdentityNormalizer) CandidatesFor(id ComponentID) []Candidate {
	n.mu.Lock()
	defer n.mu.Unlock()
	cluster, found := n.clusterByIDLocked(id)
	if !found || !cluster.Conflicted {
		return []Candidate{}
	}
	return cluster.Candidates
}

// Conflicts lists only the conflicted identities ordered by identity key.
func (n *ComponentIdentityNormalizer) Conflicts() []ClusterState {
	n.mu.Lock()
	defer n.mu.Unlock()
	clusters := n.buildClustersLocked()
	conflicts := make([]ClusterState, 0)
	for _, cluster := range clusters {
		if cluster.Conflicted {
			conflicts = append(conflicts, cluster)
		}
	}
	return conflicts
}

// Stats returns a copy of the module counters.
func (n *ComponentIdentityNormalizer) Stats() NormalizerStats {
	n.mu.Lock()
	defer n.mu.Unlock()
	stats := NormalizerStats{
		Entries:          len(n.entries),
		WithdrawnEntries: n.withdrawn,
	}
	for _, cluster := range n.buildClustersLocked() {
		if cluster.Conflicted {
			stats.Conflicted++
			stats.Candidates += len(cluster.Candidates)
		} else {
			stats.Clusters++
		}
	}
	return stats
}

// Snapshot exports sources, entries, clusters and conflict candidates as a
// deterministic JSON payload. Clusters and candidates are derived from the
// exported entries and policies during Restore.
func (n *ComponentIdentityNormalizer) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	envelope := snapshotEnvelope{
		Version:          snapshotVersion,
		Policies:         append([]SourcePolicy(nil), n.policies...),
		Entries:          make([]storedEntry, 0, len(n.entries)),
		WithdrawnEntries: n.withdrawn,
	}
	for _, entry := range n.entries {
		copyEntry := *entry
		copyEntry.Qualifiers = make(map[string]string, len(entry.Qualifiers))
		for key, value := range entry.Qualifiers {
			copyEntry.Qualifiers[key] = value
		}
		envelope.Entries = append(envelope.Entries, copyEntry)
	}
	sort.Slice(envelope.Entries, func(i, j int) bool {
		return envelope.Entries[i].EntryID < envelope.Entries[j].EntryID
	})
	return json.Marshal(envelope)
}

// Restore replaces the normalizer state atomically from a snapshot. Any
// malformed or inconsistent payload returns ErrBadSnapshot and leaves the
// current state untouched.
func (n *ComponentIdentityNormalizer) Restore(data []byte) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || envelope.WithdrawnEntries < 0 {
		return ErrBadSnapshot
	}

	policies := make([]SourcePolicy, 0, len(envelope.Policies))
	trust := make(map[string]int, len(envelope.Policies))
	seenSources := make(map[string]struct{}, len(envelope.Policies))
	for _, policy := range envelope.Policies {
		if isBlank(policy.Name) || policy.Trust < 0 || len(policies) >= MaxSources {
			return ErrBadSnapshot
		}
		if _, duplicate := seenSources[policy.Name]; duplicate {
			return ErrBadSnapshot
		}
		seenSources[policy.Name] = struct{}{}
		policies = append(policies, SourcePolicy{Name: policy.Name, Trust: policy.Trust})
		trust[policy.Name] = policy.Trust
	}

	if len(envelope.Entries) > MaxEntries {
		return ErrBadSnapshot
	}
	entries := make(map[string]*storedEntry, len(envelope.Entries))
	for _, entry := range envelope.Entries {
		if isBlank(entry.EntryID) || isBlank(entry.Source) ||
			isBlank(entry.ID.Ecosystem) ||
			isBlank(entry.ID.Name) || isBlank(entry.ID.Version) {
			return ErrBadSnapshot
		}
		digest, validDigest := normalizeDigest(entry.Digest)
		if !validDigest {
			return ErrBadSnapshot
		}
		if _, registered := trust[entry.Source]; !registered {
			return ErrBadSnapshot
		}
		if len(entry.Qualifiers) > MaxQualifiers {
			return ErrBadSnapshot
		}
		for qualifierKey := range entry.Qualifiers {
			if isBlank(qualifierKey) {
				return ErrBadSnapshot
			}
		}
		if _, duplicate := entries[entry.EntryID]; duplicate {
			return ErrBadSnapshot
		}
		qualifiers := make(map[string]string, len(entry.Qualifiers))
		for qualifierKey, qualifierValue := range entry.Qualifiers {
			qualifiers[qualifierKey] = qualifierValue
		}
		key := normalizeIdentity(entry.ID)
		entries[entry.EntryID] = &storedEntry{
			EntryID:    entry.EntryID,
			Source:     entry.Source,
			ID:         key.componentID(),
			Qualifiers: qualifiers,
			Digest:     digest,
		}
	}

	n.policies = policies
	n.trust = trust
	n.entries = entries
	n.withdrawn = envelope.WithdrawnEntries
	return nil
}

// clusterByIDLocked recomputes the cluster for one identity. The caller must
// hold n.mu.
func (n *ComponentIdentityNormalizer) clusterByIDLocked(id ComponentID) (ClusterState, bool) {
	key := normalizeIdentity(id)
	entries := make([]*storedEntry, 0)
	for _, entry := range n.entries {
		if normalizeIdentity(entry.ID) == key {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return ClusterState{}, false
	}
	return n.buildClusterLocked(key, entries)
}

// buildClustersLocked groups all stored entries by identity key and returns
// every surviving cluster ordered by identity key. The caller must hold
// n.mu.
func (n *ComponentIdentityNormalizer) buildClustersLocked() []ClusterState {
	groups := make(map[identityKey][]*storedEntry)
	for _, entry := range n.entries {
		key := normalizeIdentity(entry.ID)
		groups[key] = append(groups[key], entry)
	}
	keys := make([]identityKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return compareIdentityKeys(keys[i], keys[j]) < 0
	})

	clusters := make([]ClusterState, 0, len(keys))
	for _, key := range keys {
		if cluster, found := n.buildClusterLocked(key, groups[key]); found {
			clusters = append(clusters, cluster)
		}
	}
	return clusters
}

// buildClusterLocked normalizes one identity group into either one synthesized
// cluster or one conflicted cluster with isolated digest candidates. The
// caller must hold n.mu.
func (n *ComponentIdentityNormalizer) buildClusterLocked(key identityKey, entries []*storedEntry) (ClusterState, bool) {
	bySource := make(map[string][]*storedEntry)
	for _, entry := range entries {
		bySource[entry.Source] = append(bySource[entry.Source], entry)
	}
	for source := range bySource {
		sourceEntries := bySource[source]
		sort.Slice(sourceEntries, func(i, j int) bool {
			return sourceEntries[i].EntryID < sourceEntries[j].EntryID
		})
	}

	contributions := make(map[string]*sourceContribution)
	for source, sourceEntries := range bySource {
		digestSet := make(map[string]struct{})
		for _, entry := range sourceEntries {
			digestSet[entry.Digest] = struct{}{}
		}
		if len(digestSet) != 1 {
			continue
		}
		digest := ""
		for candidate := range digestSet {
			digest = candidate
		}

		qualifiers := make(map[string]string)
		for _, entry := range sourceEntries {
			for qualifierKey, qualifierValue := range entry.Qualifiers {
				if _, exists := qualifiers[qualifierKey]; !exists {
					qualifiers[qualifierKey] = qualifierValue
				}
			}
		}
		contributions[source] = &sourceContribution{
			source:     source,
			digest:     digest,
			qualifiers: qualifiers,
		}
	}
	if len(contributions) == 0 {
		return ClusterState{}, false
	}

	sources := make([]string, 0, len(contributions))
	for source := range contributions {
		sources = append(sources, source)
	}
	sort.Strings(sources)

	state := ClusterState{
		ID:      key.componentID(),
		Key:     key.label(),
		Sources: sources,
	}

	byDigest := make(map[string][]*sourceContribution)
	for _, contribution := range contributions {
		byDigest[contribution.digest] = append(byDigest[contribution.digest], contribution)
	}
	digests := make([]string, 0, len(byDigest))
	for digest := range byDigest {
		digests = append(digests, digest)
	}
	sort.Strings(digests)

	if len(digests) == 1 {
		state.Digest = digests[0]
		state.Conflicted = false
		state.Qualifiers = mergeQualifiers(n.trust, byDigest[digests[0]])
		return state, true
	}

	state.Conflicted = true
	state.Qualifiers = nil
	candidates := make([]Candidate, 0, len(digests))
	for _, digest := range digests {
		group := byDigest[digest]
		candidateSources := make([]string, 0, len(group))
		for _, contribution := range group {
			candidateSources = append(candidateSources, contribution.source)
		}
		sort.Strings(candidateSources)
		candidates = append(candidates, Candidate{
			Digest:     digest,
			Sources:    candidateSources,
			Qualifiers: mergeQualifiers(n.trust, group),
		})
	}
	state.Candidates = candidates
	return state, true
}

// mergeQualifiers merges qualifier maps of one digest group: each key is won
// by the highest trust source, breaking ties by lexicographically smallest
// source name.
func mergeQualifiers(trust map[string]int, group []*sourceContribution) map[string]string {
	winners := make(map[string]qualifierWinner)
	for _, contribution := range group {
		rank := trust[contribution.source]
		for qualifierKey, qualifierValue := range contribution.qualifiers {
			winner, exists := winners[qualifierKey]
			if !exists || rank > winner.trust ||
				(rank == winner.trust && contribution.source < winner.source) {
				winners[qualifierKey] = qualifierWinner{
					value:  qualifierValue,
					source: contribution.source,
					trust:  rank,
				}
			}
		}
	}
	merged := make(map[string]string, len(winners))
	for qualifierKey, winner := range winners {
		merged[qualifierKey] = winner.value
	}
	return merged
}
