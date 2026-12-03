package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

var (
	ErrInvalidSet        = errors.New("invalid key set id")
	ErrInvalidKid        = errors.New("invalid key id")
	ErrKeySetMissing     = errors.New("key set not loaded")
	ErrUnknownKid        = errors.New("unknown key id")
	ErrKeyRetired        = errors.New("key retired")
	ErrKeyMismatch       = errors.New("key use or algorithm mismatch")
	ErrNoIssuanceKey     = errors.New("no current issuance key")
	ErrKeyInGrace        = errors.New("key only available in grace")
	ErrNegativeCacheFull = errors.New("negative cache limit reached")
	ErrUnknownBudget     = errors.New("unknown key budget exhausted")
	ErrRefreshFailed     = errors.New("key set refresh failed")
	ErrGraceRange        = errors.New("grace rounds outside allowed range")
	ErrBadKeySet         = errors.New("malformed key set")
	ErrBadSnapshot       = errors.New("malformed key cache snapshot")
)

// Key lifecycle states inside one cached key set.
const (
	KeyCurrent = "current"
	KeyGrace   = "grace"
	KeyRetired = "retired"
)

const snapshotFormatVersion = 1

const (
	defaultMaxNegative       = 64
	defaultMaxUnknownPerLoad = 32
	defaultGraceRounds       = 8
	defaultNegativeTTLRounds = 10
)

// JwksConfig carries the hard limits of the cache.
type JwksConfig struct {
	MaxKeys           int
	MaxNegative       int
	MaxUnknownPerLoad int
	GraceRounds       int
	NegativeTTLRounds int
}

// KeyEntry is one verification key inside a cached key set.
type KeyEntry struct {
	Kid        string `json:"kid"`
	Use        string `json:"use"`
	Alg        string `json:"alg"`
	SetID      string `json:"set_id"`
	State      string `json:"state"`
	GraceUntil int64  `json:"grace_until"`
}

// KeySetSnapshot is the cached form of one key set.
type KeySetSnapshot struct {
	SetID   string     `json:"set_id"`
	Version int        `json:"version"`
	Keys    []KeyEntry `json:"keys"`
}

// NegativeEntry records one unknown key id and its expiry round.
type NegativeEntry struct {
	SetID     string `json:"set_id"`
	Kid       string `json:"kid"`
	ExpiresAt int64  `json:"expires_at"`
}

// RefreshResult reports one completed refresh.
type RefreshResult struct {
	SetID     string `json:"set_id"`
	Version   int    `json:"version"`
	Keys      int    `json:"keys"`
	Refreshed bool   `json:"refreshed"`
}

// KeyLoader fetches one key set from the signing party.
type KeyLoader func(setID string) (KeySetSnapshot, error)

// inFlightLoad is the single-flight coordinator for one key set load. Every
// waiter blocks on done and then re-reads the committed cache, so all callers
// share the single loader invocation.
type inFlightLoad struct {
	done chan struct{}
	err  error
}

// setCache holds the guarded state of one key set. All fields are accessed
// only while the guard mutex is held.
type setCache struct {
	setID       string
	version     int
	keys        map[string]KeyEntry
	order       []string
	negatives   map[string]NegativeEntry
	unknownUsed int
	flight      *inFlightLoad
}

// JwksCacheGuard caches verification key sets and resolves key ids.
type JwksCacheGuard struct {
	cfg    JwksConfig
	loader KeyLoader

	mu    sync.Mutex
	round int64
	sets  map[string]*setCache
}

// NewJwksCacheGuard builds an empty cache backed by loader.
func NewJwksCacheGuard(cfg JwksConfig, loader KeyLoader) *JwksCacheGuard {
	return &JwksCacheGuard{
		cfg:    cfg,
		loader: loader,
		sets:   make(map[string]*setCache),
	}
}

// Config returns the limits the cache was built with.
func (g *JwksCacheGuard) Config() JwksConfig {
	return g.cfg
}

// SetRound moves the logical round used for grace and negative expiry.
func (g *JwksCacheGuard) SetRound(round int64) {
	g.mu.Lock()
	g.round = round
	g.mu.Unlock()
}

func nonBlank(id string) bool {
	return strings.TrimSpace(id) != ""
}

func (g *JwksCacheGuard) maxNegative() int {
	if g.cfg.MaxNegative > 0 {
		return g.cfg.MaxNegative
	}
	return defaultMaxNegative
}

func (g *JwksCacheGuard) maxUnknownPerLoad() int {
	if g.cfg.MaxUnknownPerLoad > 0 {
		return g.cfg.MaxUnknownPerLoad
	}
	return defaultMaxUnknownPerLoad
}

func (g *JwksCacheGuard) graceRoundsLimit() int {
	if g.cfg.GraceRounds > 0 {
		return g.cfg.GraceRounds
	}
	return defaultGraceRounds
}

func (g *JwksCacheGuard) negativeTTL() int64 {
	if g.cfg.NegativeTTLRounds > 0 {
		return int64(g.cfg.NegativeTTLRounds)
	}
	return int64(defaultNegativeTTLRounds)
}

// ensureSetLocked returns the per-set state, creating it on first use.
// Caller holds g.mu.
func (g *JwksCacheGuard) ensureSetLocked(setID string) *setCache {
	st := g.sets[setID]
	if st == nil {
		st = &setCache{
			setID:     setID,
			keys:      make(map[string]KeyEntry),
			negatives: make(map[string]NegativeEntry),
		}
		g.sets[setID] = st
	}
	return st
}

// sweepNegativesLocked removes negative entries whose expiry round has been
// reached. The expiry boundary is inclusive: an entry expires at ExpiresAt.
// Caller holds g.mu.
func (g *JwksCacheGuard) sweepNegativesLocked(st *setCache) int {
	removed := 0
	for kid, entry := range st.negatives {
		if g.round >= entry.ExpiresAt {
			delete(st.negatives, kid)
			removed++
		}
	}
	return removed
}

// advanceGraceLocked lazily moves an expired grace key to the retired state
// and persists the transition. Caller holds g.mu.
func (g *JwksCacheGuard) advanceGraceLocked(st *setCache, kid string) KeyEntry {
	entry := st.keys[kid]
	if entry.State == KeyGrace && g.round >= entry.GraceUntil {
		entry.State = KeyRetired
		st.keys[kid] = entry
	}
	return entry
}

// commitSnapshotLocked installs a successfully loaded snapshot. The guard
// owns the monotonic version counter. Fresh records are authoritative for
// use/alg and lifecycle state: an old grace/retired state never overlays a
// newly published record. Caller holds g.mu.
func (g *JwksCacheGuard) commitSnapshotLocked(st *setCache, snap KeySetSnapshot) {
	st.version++

	keys := make(map[string]KeyEntry, len(snap.Keys))
	order := make([]string, 0, len(snap.Keys))
	for _, raw := range snap.Keys {
		entry := KeyEntry{
			Kid:   raw.Kid,
			Use:   raw.Use,
			Alg:   raw.Alg,
			SetID: st.setID,
			State: KeyCurrent,
		}
		if _, exists := keys[entry.Kid]; !exists {
			order = append(order, entry.Kid)
		}
		keys[entry.Kid] = entry
	}
	st.keys = keys
	st.order = order

	// A kid now published by the signing party is no longer negatively cached.
	for kid := range keys {
		delete(st.negatives, kid)
	}
}

// viewSnapshotLocked returns an ordered copy of the committed snapshot.
// Caller holds g.mu.
func (g *JwksCacheGuard) viewSnapshotLocked(st *setCache) KeySetSnapshot {
	snap := KeySetSnapshot{
		SetID:   st.setID,
		Version: st.version,
		Keys:    make([]KeyEntry, 0, len(st.order)),
	}
	for _, kid := range st.order {
		snap.Keys = append(snap.Keys, st.keys[kid])
	}
	return snap
}

// fetchFromLoader invokes the source loader once and normalizes/validates the
// returned set. All loader failures are reported as ErrRefreshFailed.
func (g *JwksCacheGuard) fetchFromLoader(setID string) (KeySetSnapshot, error) {
	if g.loader == nil {
		return KeySetSnapshot{}, fmt.Errorf("%w: no key loader configured", ErrRefreshFailed)
	}
	snap, err := g.loader(setID)
	if err != nil {
		return KeySetSnapshot{}, fmt.Errorf("%w: %v", ErrRefreshFailed, err)
	}
	if strings.TrimSpace(snap.SetID) == "" {
		snap.SetID = setID
	} else if snap.SetID != setID {
		return KeySetSnapshot{}, fmt.Errorf("%w: loader returned set %q for request %q", ErrBadKeySet, snap.SetID, setID)
	}
	for i := range snap.Keys {
		if !nonBlank(snap.Keys[i].Kid) {
			return KeySetSnapshot{}, fmt.Errorf("%w: key with empty kid in set %q", ErrBadKeySet, setID)
		}
	}
	return snap, nil
}

// loadSet runs one per-set load with single-flight coordination. Concurrent
// callers for the same set wait on the in-flight load and share its committed
// result; the loader is never invoked twice for overlapping loads.
func (g *JwksCacheGuard) loadSet(setID string) (KeySetSnapshot, error) {
	g.mu.Lock()
	st := g.ensureSetLocked(setID)
	if flight := st.flight; flight != nil {
		g.mu.Unlock()
		<-flight.done
		if flight.err != nil {
			return KeySetSnapshot{}, flight.err
		}
		g.mu.Lock()
		snap := g.viewSnapshotLocked(st)
		g.mu.Unlock()
		return snap, nil
	}
	flight := &inFlightLoad{done: make(chan struct{})}
	st.flight = flight
	g.mu.Unlock()

	snap, loadErr := g.fetchFromLoader(setID)

	g.mu.Lock()
	st.flight = nil
	if loadErr != nil {
		flight.err = loadErr
		close(flight.done)
		g.mu.Unlock()
		return KeySetSnapshot{}, loadErr
	}
	g.commitSnapshotLocked(st, snap)
	out := g.viewSnapshotLocked(st)
	close(flight.done)
	g.mu.Unlock()
	return out, nil
}

// admitUnknownLocked enforces the per-cycle unknown-kid budget and the
// negative-cache cap for one newly admitted unknown id. Expired negative
// entries are reclaimed first so they never hold slots forever.
// Caller holds g.mu.
func (g *JwksCacheGuard) admitUnknownLocked(st *setCache) error {
	if st.unknownUsed >= g.maxUnknownPerLoad() {
		return ErrUnknownBudget
	}
	g.sweepNegativesLocked(st)
	if len(st.negatives) >= g.maxNegative() {
		return ErrNegativeCacheFull
	}
	st.unknownUsed++
	return nil
}

// putNegativeLocked records an unknown kid with its expiry round.
// Caller holds g.mu.
func (g *JwksCacheGuard) putNegativeLocked(st *setCache, kid string) {
	st.negatives[kid] = NegativeEntry{
		SetID:     st.setID,
		Kid:       kid,
		ExpiresAt: g.round + g.negativeTTL(),
	}
}

// resolveCachedLocked answers strictly from committed cache state. The boolean
// result is true when a definitive decision exists (a known key with lifecycle
// or match result, or a live negative entry). A missing kid with no live
// negative entry returns false so the caller may trigger a load.
// Caller holds g.mu.
func (g *JwksCacheGuard) resolveCachedLocked(st *setCache, kid, use, alg string) (KeyEntry, error, bool) {
	if entry, ok := st.keys[kid]; ok {
		entry = g.advanceGraceLocked(st, kid)
		if entry.State == KeyRetired {
			return KeyEntry{}, ErrKeyRetired, true
		}
		if entry.Use != use || entry.Alg != alg {
			return KeyEntry{}, ErrKeyMismatch, true
		}
		return entry, nil, true
	}
	if negative, ok := st.negatives[kid]; ok {
		if g.round < negative.ExpiresAt {
			return KeyEntry{}, ErrUnknownKid, true
		}
		// Expired negative entries no longer block future resolution.
		delete(st.negatives, kid)
	}
	return KeyEntry{}, nil, false
}

// LoadKeySet loads one key set explicitly and returns the merged snapshot.
// A successful explicit load starts a fresh unknown-kid budget cycle.
func (g *JwksCacheGuard) LoadKeySet(setID string) (KeySetSnapshot, error) {
	if !nonBlank(setID) {
		return KeySetSnapshot{}, ErrInvalidSet
	}
	snap, err := g.loadSet(setID)
	if err != nil {
		return KeySetSnapshot{}, err
	}

	g.mu.Lock()
	st := g.sets[setID]
	st.unknownUsed = 0
	snap = g.viewSnapshotLocked(st)
	g.mu.Unlock()
	return snap, nil
}

// ForceRefresh refreshes one key set even when it is already loaded.
func (g *JwksCacheGuard) ForceRefresh(setID string) (RefreshResult, error) {
	if !nonBlank(setID) {
		return RefreshResult{}, ErrInvalidSet
	}
	if _, err := g.loadSet(setID); err != nil {
		return RefreshResult{}, err
	}

	g.mu.Lock()
	st := g.sets[setID]
	result := RefreshResult{
		SetID:     setID,
		Version:   st.version,
		Keys:      len(st.keys),
		Refreshed: true,
	}
	g.mu.Unlock()
	return result, nil
}

// VerifyKey resolves one key id for signature verification. A hit in the
// current snapshot is answered immediately; a miss triggers a single-flight
// refresh for the set and shares that result with every concurrent waiter.
func (g *JwksCacheGuard) VerifyKey(setID, kid, use, alg string) (KeyEntry, error) {
	if !nonBlank(setID) {
		return KeyEntry{}, ErrInvalidSet
	}
	if !nonBlank(kid) {
		return KeyEntry{}, ErrInvalidKid
	}

	for {
		g.mu.Lock()
		st := g.sets[setID]
		if st == nil {
			g.mu.Unlock()
			return KeyEntry{}, ErrKeySetMissing
		}

		if entry, err, handled := g.resolveCachedLocked(st, kid, use, alg); handled {
			g.mu.Unlock()
			return entry, err
		}

		// A load for this set is already running: wait and share its result.
		if flight := st.flight; flight != nil {
			g.mu.Unlock()
			<-flight.done
			if flight.err != nil {
				return KeyEntry{}, flight.err
			}
			continue
		}

		// This caller becomes the single leader for the set load. Enforce the
		// dual limits before touching the source so over-limit ids never
		// amplify upstream traffic.
		if err := g.admitUnknownLocked(st); err != nil {
			g.mu.Unlock()
			return KeyEntry{}, err
		}
		flight := &inFlightLoad{done: make(chan struct{})}
		st.flight = flight
		g.mu.Unlock()

		snap, loadErr := g.fetchFromLoader(setID)

		g.mu.Lock()
		st.flight = nil
		if loadErr != nil {
			// Keep the old snapshot and version untouched; the unknown id is
			// unavailable and must never be substituted from the old set.
			flight.err = loadErr
			close(flight.done)
			g.mu.Unlock()
			return KeyEntry{}, loadErr
		}

		g.commitSnapshotLocked(st, snap)

		if entry, err, handled := g.resolveCachedLocked(st, kid, use, alg); handled {
			close(flight.done)
			g.mu.Unlock()
			return entry, err
		}

		g.putNegativeLocked(st, kid)
		close(flight.done)
		g.mu.Unlock()
		return KeyEntry{}, ErrUnknownKid
	}
}

// IssuanceKey returns the only current key usable for signing. Grace keys stay
// verifiable but are never issuance candidates; a matching grace-only set
// reports ErrKeyInGrace.
func (g *JwksCacheGuard) IssuanceKey(setID, use, alg string) (KeyEntry, error) {
	if !nonBlank(setID) {
		return KeyEntry{}, ErrInvalidSet
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	st := g.sets[setID]
	if st == nil {
		return KeyEntry{}, ErrKeySetMissing
	}

	sawGrace := false
	for _, kid := range st.order {
		entry := g.advanceGraceLocked(st, kid)
		if entry.Use != use || entry.Alg != alg {
			continue
		}
		switch entry.State {
		case KeyCurrent:
			return entry, nil
		case KeyGrace:
			sawGrace = true
		case KeyRetired:
			// Retired keys can never issue.
		}
	}

	if sawGrace {
		return KeyEntry{}, ErrKeyInGrace
	}
	return KeyEntry{}, ErrNoIssuanceKey
}

// MarkRotationGrace keeps one current key verifiable until its grace deadline
// but excludes it from issuance. The rounds argument is the grace duration in
// logical rounds, bounded by the configured GraceRounds limit.
func (g *JwksCacheGuard) MarkRotationGrace(setID, kid string, rounds int) (KeyEntry, error) {
	if !nonBlank(setID) {
		return KeyEntry{}, ErrInvalidSet
	}
	if !nonBlank(kid) {
		return KeyEntry{}, ErrInvalidKid
	}
	if rounds <= 0 || rounds > g.graceRoundsLimit() {
		return KeyEntry{}, ErrGraceRange
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	st := g.sets[setID]
	if st == nil {
		return KeyEntry{}, ErrUnknownKid
	}
	entry, ok := st.keys[kid]
	if !ok {
		return KeyEntry{}, ErrUnknownKid
	}

	entry = g.advanceGraceLocked(st, kid)
	if entry.State == KeyRetired {
		return KeyEntry{}, ErrKeyRetired
	}

	entry.State = KeyGrace
	entry.GraceUntil = g.round + int64(rounds)
	st.keys[kid] = entry
	return entry, nil
}

// RetireKey removes one key from verification for good. Retirement is
// terminal: repeating it returns the same retired record and a retired key
// can never be revived.
func (g *JwksCacheGuard) RetireKey(setID, kid string) (KeyEntry, error) {
	if !nonBlank(setID) {
		return KeyEntry{}, ErrInvalidSet
	}
	if !nonBlank(kid) {
		return KeyEntry{}, ErrInvalidKid
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	st := g.sets[setID]
	if st == nil {
		return KeyEntry{}, ErrUnknownKid
	}
	entry, ok := st.keys[kid]
	if !ok {
		return KeyEntry{}, ErrUnknownKid
	}
	if entry.State == KeyRetired {
		return entry, nil
	}

	entry.State = KeyRetired
	st.keys[kid] = entry
	return entry, nil
}

// NegativeCacheSize reports how many unknown key ids are cached for a set.
func (g *JwksCacheGuard) NegativeCacheSize(setID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sets[setID]
	if st == nil {
		return 0
	}
	return len(st.negatives)
}

// UnknownState reports one live (non-expired) negative cache entry.
func (g *JwksCacheGuard) UnknownState(setID, kid string) (NegativeEntry, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sets[setID]
	if st == nil {
		return NegativeEntry{}, false
	}
	entry, ok := st.negatives[kid]
	if !ok || g.round >= entry.ExpiresAt {
		return NegativeEntry{}, false
	}
	return entry, true
}

// KeyState returns one key record regardless of its lifecycle state.
func (g *JwksCacheGuard) KeyState(setID, kid string) (KeyEntry, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sets[setID]
	if st == nil {
		return KeyEntry{}, false
	}
	entry, ok := st.keys[kid]
	if !ok {
		return KeyEntry{}, false
	}
	entry = g.advanceGraceLocked(st, kid)
	return entry, true
}

// CurrentVersion reports the cached version of one key set.
func (g *JwksCacheGuard) CurrentVersion(setID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sets[setID]
	if st == nil {
		return 0
	}
	return st.version
}

// SweepExpired drops expired negative cache entries and reports the count.
func (g *JwksCacheGuard) SweepExpired(setID string) int {
	if !nonBlank(setID) {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sets[setID]
	if st == nil {
		return 0
	}
	return g.sweepNegativesLocked(st)
}

// snapshotEnvelope is the atomic persistence format for the whole cache.
type snapshotEnvelope struct {
	Format int                       `json:"format"`
	Round  int64                     `json:"round"`
	Sets   map[string]setSnapshotDTO `json:"sets"`
}

type setSnapshotDTO struct {
	Version     int             `json:"version"`
	UnknownUsed int             `json:"unknown_used"`
	Keys        []KeyEntry      `json:"keys"`
	Negatives   []NegativeEntry `json:"negatives"`
}

// Snapshot exports every key set's version, key lifecycle states and grace
// deadlines plus its negative cache entries.
func (g *JwksCacheGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	envelope := snapshotEnvelope{
		Format: snapshotFormatVersion,
		Round:  g.round,
		Sets:   make(map[string]setSnapshotDTO, len(g.sets)),
	}
	for setID, st := range g.sets {
		dto := setSnapshotDTO{
			Version:     st.version,
			UnknownUsed: st.unknownUsed,
			Keys:        make([]KeyEntry, 0, len(st.order)),
			Negatives:   make([]NegativeEntry, 0, len(st.negatives)),
		}
		for _, kid := range st.order {
			dto.Keys = append(dto.Keys, st.keys[kid])
		}
		for _, entry := range st.negatives {
			dto.Negatives = append(dto.Negatives, entry)
		}
		envelope.Sets[setID] = dto
	}
	g.mu.Unlock()

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole cache atomically from a snapshot. All payload
// validation and state construction finish before the live cache is touched,
// so a corrupt payload returns ErrBadSnapshot and leaves the current cache
// unchanged.
func (g *JwksCacheGuard) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if envelope.Sets == nil {
		envelope.Sets = make(map[string]setSnapshotDTO)
	}

	replacement := make(map[string]*setCache, len(envelope.Sets))
	for setID, dto := range envelope.Sets {
		if !nonBlank(setID) {
			return fmt.Errorf("%w: empty set id", ErrBadSnapshot)
		}
		st := &setCache{
			setID:       setID,
			version:     dto.Version,
			unknownUsed: dto.UnknownUsed,
			keys:        make(map[string]KeyEntry, len(dto.Keys)),
			order:       make([]string, 0, len(dto.Keys)),
			negatives:   make(map[string]NegativeEntry, len(dto.Negatives)),
		}

		seen := make(map[string]struct{}, len(dto.Keys))
		for _, raw := range dto.Keys {
			if !nonBlank(raw.Kid) {
				return fmt.Errorf("%w: key with empty kid in set %q", ErrBadSnapshot, setID)
			}
			if _, duplicate := seen[raw.Kid]; duplicate {
				return fmt.Errorf("%w: duplicate kid %q in set %q", ErrBadSnapshot, raw.Kid, setID)
			}
			seen[raw.Kid] = struct{}{}

			entry := raw
			entry.SetID = setID
			switch entry.State {
			case KeyCurrent, KeyGrace, KeyRetired:
			default:
				entry.State = KeyCurrent
			}
			st.keys[entry.Kid] = entry
			st.order = append(st.order, entry.Kid)
		}

		for _, raw := range dto.Negatives {
			if !nonBlank(raw.Kid) {
				return fmt.Errorf("%w: negative entry with empty kid in set %q", ErrBadSnapshot, setID)
			}
			entry := raw
			entry.SetID = setID
			st.negatives[entry.Kid] = entry
		}

		replacement[setID] = st
	}

	g.mu.Lock()
	g.round = envelope.Round
	g.sets = replacement
	g.mu.Unlock()
	return nil
}
