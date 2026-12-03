package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported by the migration validator.
var (
	ErrInvalidPath         = errors.New("invalid path")
	ErrPathExists          = errors.New("path already registered")
	ErrPathNotFound        = errors.New("path not found")
	ErrPathLimit           = errors.New("path limit reached")
	ErrPathState           = errors.New("path state conflict")
	ErrPathNotVerified     = errors.New("path not verified")
	ErrPathDeprecated      = errors.New("path deprecated")
	ErrConnectionNotFound  = errors.New("connection not found")
	ErrConnectionState     = errors.New("connection state conflict")
	ErrMigrationInProgress = errors.New("migration already in progress")
	ErrNoVerifiedPath      = errors.New("no verified candidate path")
	ErrProbeBudget         = errors.New("probe budget exhausted")
	ErrProbeOutstanding    = errors.New("probe token still outstanding")
	ErrProbeTokenMismatch  = errors.New("probe token mismatch")
	ErrProbeUsed           = errors.New("probe token already used")
	ErrProbeExpired        = errors.New("probe token expired")
	ErrUnverifiedBudget    = errors.New("unverified path byte budget exhausted")
	ErrInvalidBytes        = errors.New("invalid byte count")
	ErrBadSnapshot         = errors.New("malformed migration snapshot")
)

// Path states.
const (
	PathCandidate  = "candidate"
	PathProbing    = "probing"
	PathVerified   = "verified"
	PathActive     = "active"
	PathDeprecated = "deprecated"
)

// Connection states.
const (
	ConnStable    = "stable"
	ConnMigrating = "migrating"
	ConnClosed    = "closed"
)

const snapshotFormatVersion = 1

// PathConfig carries the hard limits of the validator.
type PathConfig struct {
	MaxPathsPerConn   int
	MaxProbesPerConn  int
	ProbeWindow       uint64
	UnverifiedByteCap int
	DeprecationWindow uint64
}

// Path is one candidate route of a connection.
type Path struct {
	ConnID         string
	ID             string
	Addr           string
	State          string
	Bytes          int
	DeprecatedTick uint64
}

// ProbeToken is the one-time proof issued for one candidate path.
type ProbeToken struct {
	ConnID      string
	PathID      string
	Value       string
	IssuedTick  uint64
	ExpiresTick uint64
	Used        bool
}

// Connection is the active path generation of one connection.
type Connection struct {
	ID           string
	State        string
	ActivePathID string
	Generation   uint64
	Probes       int
}

// Migration is the pending generation of one connection.
type Migration struct {
	ConnID     string
	Generation uint64
	FromPathID string
}

// SwitchResult reports one committed path switch.
type SwitchResult struct {
	ConnID       string
	Switched     bool
	OldPathID    string
	ActivePathID string
	Generation   uint64
	Reason       string
}

// PathMigrationValidator owns connections, candidate paths and probe tokens.
type PathMigrationValidator struct {
	cfg PathConfig
	mu  sync.Mutex

	conns     map[string]*Connection
	paths     map[string]map[string]*Path
	tokens    map[string]*ProbeToken
	migration map[string]*Migration
	probeSeq  int
}

// NewPathMigrationValidator builds an empty validator with the given limits.
func NewPathMigrationValidator(cfg PathConfig) *PathMigrationValidator {
	return &PathMigrationValidator{
		cfg:       cfg,
		conns:     make(map[string]*Connection),
		paths:     make(map[string]map[string]*Path),
		tokens:    make(map[string]*ProbeToken),
		migration: make(map[string]*Migration),
	}
}

// Config returns the limits the validator was built with.
func (v *PathMigrationValidator) Config() PathConfig {
	return v.cfg
}

func tokenKey(connID, pathID string) string {
	return connID + "\x00" + pathID
}

// mintTokenValue allocates a unique opaque token value; the caller holds v.mu.
func (v *PathMigrationValidator) mintTokenValue() string {
	v.probeSeq++
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("probe-token-%d", v.probeSeq)
	}
	return fmt.Sprintf("tk-%s-%d", hex.EncodeToString(raw[:]), v.probeSeq)
}

// RegisterPath adds one path to a connection; the first path becomes active.
func (v *PathMigrationValidator) RegisterPath(connID, pathID, addr string) (Path, error) {
	if connID == "" || pathID == "" || addr == "" {
		return Path{}, ErrInvalidPath
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	conn, exists := v.conns[connID]
	if !exists {
		conn = &Connection{
			ID:           connID,
			State:        ConnStable,
			ActivePathID: pathID,
			Generation:   1,
		}
		v.conns[connID] = conn
		v.paths[connID] = make(map[string]*Path)
		path := &Path{
			ConnID: connID,
			ID:     pathID,
			Addr:   addr,
			State:  PathActive,
		}
		v.paths[connID][pathID] = path
		return *path, nil
	}

	if conn.State == ConnClosed {
		return Path{}, ErrConnectionState
	}
	byPath := v.paths[connID]
	if _, duplicated := byPath[pathID]; duplicated {
		return Path{}, ErrPathExists
	}
	if len(byPath) >= v.cfg.MaxPathsPerConn {
		return Path{}, ErrPathLimit
	}

	path := &Path{
		ConnID: connID,
		ID:     pathID,
		Addr:   addr,
		State:  PathCandidate,
	}
	byPath[pathID] = path
	return *path, nil
}

// IssueProbeToken hands one single-use probe token to a candidate path.
func (v *PathMigrationValidator) IssueProbeToken(connID, pathID string, tick uint64) (ProbeToken, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, ok := v.conns[connID]
	if !ok {
		return ProbeToken{}, ErrConnectionNotFound
	}
	if conn.State == ConnClosed {
		return ProbeToken{}, ErrConnectionState
	}
	path, ok := v.paths[connID][pathID]
	if !ok {
		return ProbeToken{}, ErrPathNotFound
	}
	if path.State != PathCandidate && path.State != PathProbing {
		return ProbeToken{}, ErrPathState
	}
	if conn.Probes >= v.cfg.MaxProbesPerConn {
		return ProbeToken{}, ErrProbeBudget
	}

	token := &ProbeToken{
		ConnID:      connID,
		PathID:      pathID,
		Value:       v.mintTokenValue(),
		IssuedTick:  tick,
		ExpiresTick: tick + v.cfg.ProbeWindow,
		Used:        false,
	}
	v.tokens[tokenKey(connID, pathID)] = token
	path.State = PathProbing
	conn.Probes++
	return *token, nil
}

// SubmitProbe consumes one probe token and marks the path verified.
func (v *PathMigrationValidator) SubmitProbe(connID, pathID, token string, tick uint64) (Path, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, ok := v.conns[connID]
	if !ok {
		return Path{}, ErrConnectionNotFound
	}
	if conn.State == ConnClosed {
		return Path{}, ErrConnectionState
	}
	path, ok := v.paths[connID][pathID]
	if !ok {
		return Path{}, ErrPathNotFound
	}

	latest := v.tokens[tokenKey(connID, pathID)]
	if latest == nil || token != latest.Value {
		return Path{}, ErrProbeTokenMismatch
	}
	if latest.Used {
		return Path{}, ErrProbeUsed
	}
	if tick >= latest.ExpiresTick {
		return Path{}, ErrProbeExpired
	}

	latest.Used = true
	path.State = PathVerified
	return *path, nil
}

// BeginMigration opens one migration generation for a stable connection.
func (v *PathMigrationValidator) BeginMigration(connID string) (Migration, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, ok := v.conns[connID]
	if !ok {
		return Migration{}, ErrConnectionNotFound
	}
	if conn.State == ConnClosed {
		return Migration{}, ErrConnectionState
	}
	if conn.State == ConnMigrating {
		return Migration{}, ErrMigrationInProgress
	}

	hasVerifiedPath := false
	for _, candidate := range v.paths[connID] {
		if candidate.State == PathVerified {
			hasVerifiedPath = true
			break
		}
	}
	if !hasVerifiedPath {
		return Migration{}, ErrNoVerifiedPath
	}

	migration := &Migration{
		ConnID:     connID,
		Generation: conn.Generation + 1,
		FromPathID: conn.ActivePathID,
	}
	v.migration[connID] = migration
	conn.State = ConnMigrating
	return *migration, nil
}

// CommitPath switches the active path in one atomic step.
func (v *PathMigrationValidator) CommitPath(connID, pathID string, tick uint64) (SwitchResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, ok := v.conns[connID]
	if !ok {
		return SwitchResult{}, ErrConnectionNotFound
	}
	if conn.State == ConnClosed {
		return SwitchResult{}, ErrConnectionState
	}
	migration := v.migration[connID]
	if conn.State != ConnMigrating || migration == nil {
		return SwitchResult{}, ErrConnectionState
	}
	target, ok := v.paths[connID][pathID]
	if !ok {
		return SwitchResult{}, ErrPathNotFound
	}
	if target.State != PathVerified {
		return SwitchResult{}, ErrPathNotVerified
	}

	oldActiveID := conn.ActivePathID
	if oldActive := v.paths[connID][oldActiveID]; oldActive != nil {
		oldActive.State = PathDeprecated
		oldActive.DeprecatedTick = tick
	}
	target.State = PathActive
	conn.ActivePathID = pathID
	conn.Generation = migration.Generation
	conn.State = ConnStable
	delete(v.migration, connID)

	return SwitchResult{
		ConnID:       connID,
		Switched:     true,
		OldPathID:    oldActiveID,
		ActivePathID: pathID,
		Generation:   conn.Generation,
		Reason:       "committed",
	}, nil
}

// AbortMigration returns a migrating connection to its old active path.
func (v *PathMigrationValidator) AbortMigration(connID string) (Connection, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, ok := v.conns[connID]
	if !ok {
		return Connection{}, ErrConnectionNotFound
	}
	if conn.State == ConnClosed {
		return Connection{}, ErrConnectionState
	}
	if conn.State != ConnMigrating || v.migration[connID] == nil {
		return Connection{}, ErrConnectionState
	}

	delete(v.migration, connID)
	conn.State = ConnStable
	return *conn, nil
}

// AcceptBytes reports how many bytes one path may carry at the given tick.
func (v *PathMigrationValidator) AcceptBytes(connID, pathID string, n int, tick uint64) (int, error) {
	if n < 0 {
		return 0, ErrInvalidBytes
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	conn, ok := v.conns[connID]
	if !ok {
		return 0, ErrConnectionNotFound
	}
	if conn.State == ConnClosed {
		return 0, ErrConnectionState
	}
	path, ok := v.paths[connID][pathID]
	if !ok {
		return 0, ErrPathNotFound
	}

	switch path.State {
	case PathActive:
		path.Bytes += n
		return n, nil
	case PathDeprecated:
		deadline := path.DeprecatedTick + v.cfg.DeprecationWindow
		if tick >= deadline {
			return 0, ErrPathDeprecated
		}
		path.Bytes += n
		return n, nil
	default:
		if path.Bytes+n > v.cfg.UnverifiedByteCap {
			return 0, ErrUnverifiedBudget
		}
		path.Bytes += n
		return n, nil
	}
}

// DeprecatedPaths lists the retired paths of one connection by identifier.
func (v *PathMigrationValidator) DeprecatedPaths(connID string) []Path {
	v.mu.Lock()
	defer v.mu.Unlock()

	byPath, ok := v.paths[connID]
	if !ok {
		return []Path{}
	}
	ids := make([]string, 0)
	for id, path := range byPath {
		if path.State == PathDeprecated {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	result := make([]Path, 0, len(ids))
	for _, id := range ids {
		result = append(result, *byPath[id])
	}
	return result
}

// CloseConnection seals one connection against further probes and switches.
func (v *PathMigrationValidator) CloseConnection(connID string) (Connection, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, ok := v.conns[connID]
	if !ok {
		return Connection{}, ErrConnectionNotFound
	}
	if conn.State == ConnClosed {
		return Connection{}, ErrConnectionState
	}

	conn.State = ConnClosed
	delete(v.migration, connID)
	return *conn, nil
}

// ConnectionOf returns one connection record.
func (v *PathMigrationValidator) ConnectionOf(connID string) (Connection, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	conn, ok := v.conns[connID]
	if !ok {
		return Connection{}, false
	}
	return *conn, true
}

// PathOf returns one path record.
func (v *PathMigrationValidator) PathOf(connID, pathID string) (Path, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	path, ok := v.paths[connID][pathID]
	if !ok {
		return Path{}, false
	}
	return *path, true
}

type snapshotDoc struct {
	Format      int          `json:"format"`
	ProbeSeq    int          `json:"probe_seq"`
	Connections []Connection `json:"connections"`
	Paths       []Path       `json:"paths"`
	Tokens      []ProbeToken `json:"tokens"`
	Migrations  []Migration  `json:"migrations"`
}

// Snapshot exports connections, paths, tokens and migrations as JSON.
func (v *PathMigrationValidator) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	doc := snapshotDoc{
		Format:   snapshotFormatVersion,
		ProbeSeq: v.probeSeq,
	}

	connIDs := make([]string, 0, len(v.conns))
	for connID := range v.conns {
		connIDs = append(connIDs, connID)
	}
	sort.Strings(connIDs)
	for _, connID := range connIDs {
		doc.Connections = append(doc.Connections, *v.conns[connID])
	}

	allPaths := make([]Path, 0)
	for _, byPath := range v.paths {
		for _, path := range byPath {
			allPaths = append(allPaths, *path)
		}
	}
	sort.Slice(allPaths, func(i, j int) bool {
		if allPaths[i].ConnID != allPaths[j].ConnID {
			return allPaths[i].ConnID < allPaths[j].ConnID
		}
		return allPaths[i].ID < allPaths[j].ID
	})
	doc.Paths = allPaths

	tokenKeys := make([]string, 0, len(v.tokens))
	for key := range v.tokens {
		tokenKeys = append(tokenKeys, key)
	}
	sort.Strings(tokenKeys)
	for _, key := range tokenKeys {
		doc.Tokens = append(doc.Tokens, *v.tokens[key])
	}

	migrationIDs := make([]string, 0, len(v.migration))
	for connID := range v.migration {
		migrationIDs = append(migrationIDs, connID)
	}
	sort.Strings(migrationIDs)
	for _, connID := range migrationIDs {
		doc.Migrations = append(doc.Migrations, *v.migration[connID])
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore loads a snapshot after validating its path and connection relations.
func (v *PathMigrationValidator) Restore(data []byte) error {
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&doc); err != nil {
		return err
	}

	conns := make(map[string]*Connection, len(doc.Connections))
	for i := range doc.Connections {
		conn := doc.Connections[i]
		conns[conn.ID] = &conn
	}

	paths := make(map[string]map[string]*Path, len(conns))
	for connID := range conns {
		paths[connID] = make(map[string]*Path)
	}
	for i := range doc.Paths {
		path := doc.Paths[i]
		byPath, ok := paths[path.ConnID]
		if !ok {
			return ErrBadSnapshot
		}
		byPath[path.ID] = &path
	}

	tokens := make(map[string]*ProbeToken, len(doc.Tokens))
	for i := range doc.Tokens {
		token := doc.Tokens[i]
		tokens[tokenKey(token.ConnID, token.PathID)] = &token
	}

	migrations := make(map[string]*Migration, len(doc.Migrations))
	for i := range doc.Migrations {
		migration := doc.Migrations[i]
		migrations[migration.ConnID] = &migration
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.conns = conns
	v.paths = paths
	v.tokens = tokens
	v.migration = migrations
	v.probeSeq = doc.ProbeSeq
	return nil
}

func validateSnapshot(doc *snapshotDoc) error {
	if doc.Format != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	conns := make(map[string]*Connection, len(doc.Connections))
	for i := range doc.Connections {
		conn := &doc.Connections[i]
		if conn.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := conns[conn.ID]; exists {
			return ErrBadSnapshot
		}
		switch conn.State {
		case ConnStable, ConnMigrating, ConnClosed:
		default:
			return ErrBadSnapshot
		}
		if conn.Generation < 1 {
			return ErrBadSnapshot
		}
		conns[conn.ID] = conn
	}

	paths := make(map[string]map[string]*Path, len(conns))
	for connID := range conns {
		paths[connID] = make(map[string]*Path)
	}
	activeCount := make(map[string]int)
	for i := range doc.Paths {
		path := &doc.Paths[i]
		if path.ConnID == "" || path.ID == "" {
			return ErrBadSnapshot
		}
		byPath, ok := paths[path.ConnID]
		if !ok {
			return ErrBadSnapshot
		}
		if _, exists := byPath[path.ID]; exists {
			return ErrBadSnapshot
		}
		switch path.State {
		case PathCandidate, PathProbing, PathVerified, PathActive, PathDeprecated:
		default:
			return ErrBadSnapshot
		}
		byPath[path.ID] = path
		if path.State == PathActive {
			activeCount[path.ConnID]++
		}
	}

	for connID, conn := range conns {
		if conn.ActivePathID == "" {
			return ErrBadSnapshot
		}
		active, ok := paths[connID][conn.ActivePathID]
		if !ok {
			return ErrBadSnapshot
		}
		if active.State != PathActive || activeCount[connID] != 1 {
			return ErrBadSnapshot
		}
	}

	migrations := make(map[string]*Migration, len(doc.Migrations))
	for i := range doc.Migrations {
		migration := &doc.Migrations[i]
		if migration.ConnID == "" {
			return ErrBadSnapshot
		}
		conn, ok := conns[migration.ConnID]
		if !ok {
			return ErrBadSnapshot
		}
		if _, exists := migrations[migration.ConnID]; exists {
			return ErrBadSnapshot
		}
		if conn.State != ConnMigrating {
			return ErrBadSnapshot
		}
		if migration.Generation != conn.Generation+1 {
			return ErrBadSnapshot
		}
		if migration.FromPathID != conn.ActivePathID {
			return ErrBadSnapshot
		}
		if _, ok := paths[migration.ConnID][migration.FromPathID]; !ok {
			return ErrBadSnapshot
		}
		migrations[migration.ConnID] = migration
	}
	for connID, conn := range conns {
		_, hasMigration := migrations[connID]
		if conn.State == ConnMigrating && !hasMigration {
			return ErrBadSnapshot
		}
		if conn.State != ConnMigrating && hasMigration {
			return ErrBadSnapshot
		}
	}

	for i := range doc.Tokens {
		token := &doc.Tokens[i]
		byPath, ok := paths[token.ConnID]
		if !ok {
			return ErrBadSnapshot
		}
		if _, ok := byPath[token.PathID]; !ok {
			return ErrBadSnapshot
		}
		if token.Value == "" || token.ExpiresTick < token.IssuedTick {
			return ErrBadSnapshot
		}
	}

	return nil
}
