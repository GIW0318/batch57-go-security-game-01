package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidSession = errors.New("invalid session id")
	ErrInvalidCaller  = errors.New("invalid caller id")
	ErrInvalidOrigin  = errors.New("invalid origin")
	ErrInvalidSalt    = errors.New("invalid salt")
	ErrInvalidPoller  = errors.New("invalid poller id")
	ErrInvalidChange  = errors.New("invalid change id")
	ErrBeaconExists   = errors.New("beacon already exists")
	ErrBeaconLimit    = errors.New("beacon limit reached")
	ErrBeaconNotFound = errors.New("beacon not found")
	ErrBeaconInvalid  = errors.New("beacon is invalidated")
	ErrCallerMismatch = errors.New("caller mismatch")
	ErrOriginMismatch = errors.New("origin mismatch")
	ErrPollerLimit    = errors.New("poller limit reached")
	ErrBadSnapshot    = errors.New("malformed beacon snapshot")
)

// Beacon states.
const (
	BeaconDerived     = "derived"
	BeaconRotated     = "rotated"
	BeaconInvalidated = "invalidated"
)

// Poll statuses.
const (
	PollUnchanged = "unchanged"
	PollChanged   = "changed"
	PollInvalid   = "invalid"
)

// BeaconConfig carries the hard limits of the module.
type BeaconConfig struct {
	MaxBeacons          int
	MaxPollersPerBeacon int
}

// BeaconRecord is one session beacon and its rotation bookkeeping.
type BeaconRecord struct {
	SessionID  string `json:"session_id"`
	CallerID   string `json:"caller_id"`
	Origin     string `json:"origin"`
	Generation uint64 `json:"generation"`
	State      string `json:"state"`
	Pollers    int    `json:"pollers"`
	LastChange string `json:"last_change"`
}

// BeaconValue is one derived session state string.
type BeaconValue struct {
	SessionID  string
	CallerID   string
	Origin     string
	Generation uint64
	Digest     string
}

// PollResult tells one poller what happened since its known generation.
type PollResult struct {
	SessionID  string
	Status     string
	Generation uint64
}

// SessionStateBeacon owns per-session beacons, salts and poller registrations.
type SessionStateBeacon struct {
	mu      sync.Mutex
	cfg     BeaconConfig
	beacons map[string]struct{}
}

// NewSessionStateBeacon builds an empty module with the given limits.
func NewSessionStateBeacon(cfg BeaconConfig) *SessionStateBeacon {
	return &SessionStateBeacon{cfg: cfg, beacons: make(map[string]struct{})}
}

// Config returns the limits the module was built with.
func (w *SessionStateBeacon) Config() BeaconConfig {
	return w.cfg
}

// OpenBeacon derives a new beacon at generation 1.
func (w *SessionStateBeacon) OpenBeacon(sessionID, callerID, origin, salt string) (BeaconRecord, error) {
	return BeaconRecord{}, errNotImplemented
}

// Advance moves one beacon forward for a new change identifier.
func (w *SessionStateBeacon) Advance(sessionID, changeID string) (BeaconRecord, error) {
	return BeaconRecord{}, errNotImplemented
}

// RevokeBeacon invalidates one beacon after a logout; repeated calls are idempotent.
func (w *SessionStateBeacon) RevokeBeacon(sessionID string) (BeaconRecord, error) {
	return BeaconRecord{}, errNotImplemented
}

// Derive returns the state string for the current generation.
func (w *SessionStateBeacon) Derive(sessionID, callerID, origin string) (BeaconValue, error) {
	return BeaconValue{}, errNotImplemented
}

// Poll compares one poller's known generation with the current one.
func (w *SessionStateBeacon) Poll(sessionID, pollerID, origin string, knownGeneration uint64) (PollResult, error) {
	return PollResult{}, errNotImplemented
}

// GenerationOf returns the current generation of one beacon.
func (w *SessionStateBeacon) GenerationOf(sessionID string) (uint64, bool) {
	return 0, false
}

// BeaconOf returns one beacon record.
func (w *SessionStateBeacon) BeaconOf(sessionID string) (BeaconRecord, bool) {
	return BeaconRecord{}, false
}

// SweepInvalid removes invalidated beacons and returns their ids ordered.
func (w *SessionStateBeacon) SweepInvalid() []string {
	return nil
}

// Snapshot exports beacons, salts, applied changes and poller registrations.
func (w *SessionStateBeacon) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (w *SessionStateBeacon) Restore(data []byte) error {
	return errNotImplemented
}
