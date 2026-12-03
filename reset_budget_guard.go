package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidConfig      = errors.New("invalid reset guard config")
	ErrInvalidConn        = errors.New("invalid connection")
	ErrConnExists         = errors.New("connection already registered")
	ErrConnLimit          = errors.New("connection limit reached")
	ErrConnNotFound       = errors.New("connection not found")
	ErrConnClosed         = errors.New("connection already closed")
	ErrInvalidStream      = errors.New("invalid stream")
	ErrStreamExists       = errors.New("stream already opened")
	ErrStreamNotFound     = errors.New("stream not found")
	ErrStreamState        = errors.New("stream state conflict")
	ErrConcurrencyLimited = errors.New("concurrency budget exhausted")
	ErrBadSnapshot        = errors.New("malformed reset guard snapshot")
)

// Connection states.
const (
	ConnOpen   = "open"
	ConnClosed = "closed"
)

// Penalty levels.
const (
	LevelNormal     = "normal"
	LevelWarning    = "warning"
	LevelRestricted = "restricted"
)

// Stream states.
const (
	StreamOpen      = "open"
	StreamCompleted = "completed"
	StreamReset     = "reset"
)

// ResetConfig carries the settlement window, the reset budget and the
// per-level concurrency ceilings.
type ResetConfig struct {
	MaxConns              int
	ResetBudget           int
	WindowSize            int
	NormalConcurrency     int
	WarningConcurrency    int
	RestrictedConcurrency int
	LiftStreak            int
	MinProgressBytes      int
}

// ConnState is one connection and its settlement counters.
type ConnState struct {
	ID                     string
	State                  string
	Level                  string
	OpenStreams            int
	TotalStreams           int
	TotalCompleted         int
	TotalResets            int
	ImmediateResets        int
	ConsecutiveCompletions int
}

// StreamRecord is one stream and how it was settled.
type StreamRecord struct {
	ID             string `json:"id"`
	ConnID         string `json:"conn_id"`
	State          string `json:"state"`
	ImmediateReset bool   `json:"immediate_reset"`
	ProgressBytes  int    `json:"progress_bytes"`
}

// PenaltyState is the current concurrency allowance of one connection.
type PenaltyState struct {
	ConnID                 string
	Level                  string
	ConcurrencyCap         int
	OpenStreams            int
	Remaining              int
	ConsecutiveCompletions int
	LiftStreak             int
}

// AdmitDecision is the answer to "may this connection open another stream".
type AdmitDecision struct {
	ConnID         string
	Allowed        bool
	Level          string
	ConcurrencyCap int
	OpenStreams    int
	Remaining      int
}

// connState is the internal connection record; it also carries the fixed
// settlement window of the most recent settled streams (true marks an
// immediate reset).
type connState struct {
	ConnState
	window []bool
}

// ResetBudgetGuard counts immediate stream resets per connection and lowers
// the concurrency allowance while the connection is penalised.
type ResetBudgetGuard struct {
	cfg     ResetConfig
	conns   map[string]*connState
	streams map[string]*StreamRecord
	mu      sync.Mutex
}

// NewResetBudgetGuard builds the guard with the given limits.
func NewResetBudgetGuard(cfg ResetConfig) (*ResetBudgetGuard, error) {
	if cfg.MaxConns < 1 || cfg.ResetBudget < 1 || cfg.WindowSize < 1 ||
		cfg.NormalConcurrency < 1 || cfg.WarningConcurrency < 1 || cfg.RestrictedConcurrency < 1 ||
		cfg.LiftStreak < 1 || cfg.MinProgressBytes < 1 {
		return nil, ErrInvalidConfig
	}
	if cfg.ResetBudget >= cfg.WindowSize {
		return nil, ErrInvalidConfig
	}
	if cfg.NormalConcurrency <= cfg.WarningConcurrency ||
		cfg.WarningConcurrency <= cfg.RestrictedConcurrency {
		return nil, ErrInvalidConfig
	}
	return &ResetBudgetGuard{
		cfg:     cfg,
		conns:   make(map[string]*connState),
		streams: make(map[string]*StreamRecord),
	}, nil
}

// Config returns the limits the guard was built with.
func (g *ResetBudgetGuard) Config() ResetConfig {
	return g.cfg
}

// capForLevel returns the concurrency ceiling of one penalty level, clamped
// to at least one.
func (g *ResetBudgetGuard) capForLevel(level string) int {
	cap := g.cfg.NormalConcurrency
	switch level {
	case LevelWarning:
		cap = g.cfg.WarningConcurrency
	case LevelRestricted:
		cap = g.cfg.RestrictedConcurrency
	}
	if cap < 1 {
		cap = 1
	}
	return cap
}

// pushWindow records one settled stream in the fixed-size window.
func (c *connState) pushWindow(size int, immediate bool) {
	c.window = append(c.window, immediate)
	if len(c.window) > size {
		c.window = c.window[len(c.window)-size:]
	}
}

// windowImmediates counts immediate resets inside the settlement window.
func (c *connState) windowImmediates() int {
	count := 0
	for _, immediate := range c.window {
		if immediate {
			count++
		}
	}
	return count
}

func (c *connState) escalate() {
	switch c.Level {
	case LevelNormal:
		c.Level = LevelWarning
	case LevelWarning:
		c.Level = LevelRestricted
	}
}

func (c *connState) lift() {
	switch c.Level {
	case LevelRestricted:
		c.Level = LevelWarning
	case LevelWarning:
		c.Level = LevelNormal
	}
}

// settleReset settles one open stream as a reset. Immediate resets may deepen
// the penalty level; any reset breaks the completion streak.
func (g *ResetBudgetGuard) settleReset(conn *connState, stream *StreamRecord, progressedBytes int) {
	immediate := progressedBytes < g.cfg.MinProgressBytes
	stream.State = StreamReset
	stream.ImmediateReset = immediate
	stream.ProgressBytes = progressedBytes
	conn.OpenStreams--
	conn.TotalResets++
	if immediate {
		conn.ImmediateResets++
	}
	conn.ConsecutiveCompletions = 0
	conn.pushWindow(g.cfg.WindowSize, immediate)
	if immediate && conn.windowImmediates() > g.cfg.ResetBudget {
		conn.escalate()
	}
}

// settleComplete settles one open stream as completed. Completions only
// dilute the window; away from the normal level they build the lift streak.
func (g *ResetBudgetGuard) settleComplete(conn *connState, stream *StreamRecord) {
	stream.State = StreamCompleted
	conn.OpenStreams--
	conn.TotalCompleted++
	conn.pushWindow(g.cfg.WindowSize, false)
	if conn.Level == LevelNormal {
		return
	}
	conn.ConsecutiveCompletions++
	if conn.ConsecutiveCompletions >= g.cfg.LiftStreak {
		conn.lift()
		conn.ConsecutiveCompletions = 0
	}
}

// RegisterConnection adds one connection at the normal level.
func (g *ResetBudgetGuard) RegisterConnection(connID string) (ConnState, error) {
	if strings.TrimSpace(connID) == "" {
		return ConnState{}, ErrInvalidConn
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.conns[connID]; ok {
		return ConnState{}, ErrConnExists
	}
	if len(g.conns) >= g.cfg.MaxConns {
		return ConnState{}, ErrConnLimit
	}
	conn := &connState{ConnState: ConnState{
		ID:    connID,
		State: ConnOpen,
		Level: LevelNormal,
	}}
	g.conns[connID] = conn
	return conn.ConnState, nil
}

// ConnStateOf returns one connection record.
func (g *ResetBudgetGuard) ConnStateOf(connID string) (ConnState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, ok := g.conns[connID]
	if !ok {
		return ConnState{}, false
	}
	return conn.ConnState, true
}

// OpenStream opens one stream if the current allowance still has room.
func (g *ResetBudgetGuard) OpenStream(connID, streamID string) (StreamRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, ok := g.conns[connID]
	if !ok {
		return StreamRecord{}, ErrConnNotFound
	}
	if conn.State == ConnClosed {
		return StreamRecord{}, ErrConnClosed
	}
	if strings.TrimSpace(streamID) == "" {
		return StreamRecord{}, ErrInvalidStream
	}
	if _, ok := g.streams[streamID]; ok {
		return StreamRecord{}, ErrStreamExists
	}
	if conn.OpenStreams >= g.capForLevel(conn.Level) {
		return StreamRecord{}, ErrConcurrencyLimited
	}
	stream := &StreamRecord{ID: streamID, ConnID: connID, State: StreamOpen}
	g.streams[streamID] = stream
	conn.OpenStreams++
	conn.TotalStreams++
	return *stream, nil
}

// CompleteStream settles one open stream as completed.
func (g *ResetBudgetGuard) CompleteStream(streamID string) (StreamRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	stream, ok := g.streams[streamID]
	if !ok {
		return StreamRecord{}, ErrStreamNotFound
	}
	switch stream.State {
	case StreamCompleted:
		return *stream, nil
	case StreamReset:
		return StreamRecord{}, ErrStreamState
	}
	conn := g.conns[stream.ConnID]
	g.settleComplete(conn, stream)
	return *stream, nil
}

// ResetStream settles one open stream as reset, counting it as immediate when
// fewer than the configured progress bytes were transferred.
func (g *ResetBudgetGuard) ResetStream(streamID string, progressedBytes int) (StreamRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	stream, ok := g.streams[streamID]
	if !ok {
		return StreamRecord{}, ErrStreamNotFound
	}
	switch stream.State {
	case StreamReset:
		return *stream, nil
	case StreamCompleted:
		return StreamRecord{}, ErrStreamState
	}
	conn := g.conns[stream.ConnID]
	g.settleReset(conn, stream, progressedBytes)
	return *stream, nil
}

// CloseConnection closes a connection and settles its open streams as
// immediate resets of this connection only.
func (g *ResetBudgetGuard) CloseConnection(connID string) (ConnState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, ok := g.conns[connID]
	if !ok {
		return ConnState{}, ErrConnNotFound
	}
	if conn.State == ConnClosed {
		return conn.ConnState, nil
	}
	pending := make([]string, 0)
	for id, stream := range g.streams {
		if stream.ConnID == connID && stream.State == StreamOpen {
			pending = append(pending, id)
		}
	}
	sort.Strings(pending)
	for _, id := range pending {
		g.settleReset(conn, g.streams[id], 0)
	}
	conn.State = ConnClosed
	return conn.ConnState, nil
}

// LevelOf returns the penalty level and allowance of one connection.
func (g *ResetBudgetGuard) LevelOf(connID string) (PenaltyState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, ok := g.conns[connID]
	if !ok {
		return PenaltyState{}, false
	}
	cap := g.capForLevel(conn.Level)
	remaining := cap - conn.OpenStreams
	if remaining < 0 {
		remaining = 0
	}
	return PenaltyState{
		ConnID:                 connID,
		Level:                  conn.Level,
		ConcurrencyCap:         cap,
		OpenStreams:            conn.OpenStreams,
		Remaining:              remaining,
		ConsecutiveCompletions: conn.ConsecutiveCompletions,
		LiftStreak:             g.cfg.LiftStreak,
	}, true
}

// AdmitStream reports whether another stream may be opened.
func (g *ResetBudgetGuard) AdmitStream(connID string) (AdmitDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, ok := g.conns[connID]
	if !ok {
		return AdmitDecision{}, ErrConnNotFound
	}
	if conn.State == ConnClosed {
		return AdmitDecision{}, ErrConnClosed
	}
	cap := g.capForLevel(conn.Level)
	remaining := cap - conn.OpenStreams
	if remaining < 0 {
		remaining = 0
	}
	return AdmitDecision{
		ConnID:         connID,
		Allowed:        remaining > 0,
		Level:          conn.Level,
		ConcurrencyCap: cap,
		OpenStreams:    conn.OpenStreams,
		Remaining:      remaining,
	}, nil
}

// snapshotConn is the serialisable form of one connection.
type snapshotConn struct {
	ConnState
	Window []bool `json:"window"`
}

// snapshot is the serialisable form of the whole guard.
type snapshot struct {
	Conns   []snapshotConn `json:"conns"`
	Streams []StreamRecord `json:"streams"`
}

// Snapshot exports connections, their settlement windows and streams.
func (g *ResetBudgetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := snapshot{
		Conns:   make([]snapshotConn, 0, len(g.conns)),
		Streams: make([]StreamRecord, 0, len(g.streams)),
	}
	for _, conn := range g.conns {
		window := make([]bool, len(conn.window))
		copy(window, conn.window)
		snap.Conns = append(snap.Conns, snapshotConn{ConnState: conn.ConnState, Window: window})
	}
	for _, stream := range g.streams {
		snap.Streams = append(snap.Streams, *stream)
	}
	sort.Slice(snap.Conns, func(i, j int) bool { return snap.Conns[i].ID < snap.Conns[j].ID })
	sort.Slice(snap.Streams, func(i, j int) bool { return snap.Streams[i].ID < snap.Streams[j].ID })
	return json.Marshal(&snap)
}

func validLevel(level string) bool {
	return level == LevelNormal || level == LevelWarning || level == LevelRestricted
}

func validStreamState(state string) bool {
	return state == StreamOpen || state == StreamCompleted || state == StreamReset
}

// Restore loads a snapshot atomically; a malformed payload leaves the
// current content untouched.
func (g *ResetBudgetGuard) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	conns := make(map[string]*connState, len(snap.Conns))
	for _, sc := range snap.Conns {
		state := sc.ConnState
		if strings.TrimSpace(state.ID) == "" ||
			(state.State != ConnOpen && state.State != ConnClosed) ||
			!validLevel(state.Level) ||
			state.OpenStreams < 0 || state.TotalStreams < 0 ||
			state.TotalCompleted < 0 || state.TotalResets < 0 ||
			state.ImmediateResets < 0 || state.ConsecutiveCompletions < 0 ||
			len(sc.Window) > g.cfg.WindowSize {
			return ErrBadSnapshot
		}
		if _, dup := conns[state.ID]; dup {
			return ErrBadSnapshot
		}
		window := make([]bool, len(sc.Window))
		copy(window, sc.Window)
		conns[state.ID] = &connState{ConnState: state, window: window}
	}
	streams := make(map[string]*StreamRecord, len(snap.Streams))
	openPerConn := make(map[string]int)
	for _, record := range snap.Streams {
		if strings.TrimSpace(record.ID) == "" || !validStreamState(record.State) {
			return ErrBadSnapshot
		}
		if _, dup := streams[record.ID]; dup {
			return ErrBadSnapshot
		}
		conn, ok := conns[record.ConnID]
		if !ok {
			return ErrBadSnapshot
		}
		if record.State == StreamOpen {
			if conn.State == ConnClosed {
				return ErrBadSnapshot
			}
			openPerConn[record.ConnID]++
		}
		copy := record
		streams[record.ID] = &copy
	}
	for id, conn := range conns {
		if conn.OpenStreams != openPerConn[id] {
			return ErrBadSnapshot
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.conns = conns
	g.streams = streams
	return nil
}
