package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidAction     = errors.New("invalid fingerprint action")
	ErrInvalidEntry      = errors.New("invalid directory entry")
	ErrEntryExists       = errors.New("fingerprint entry already registered")
	ErrEntryLimit        = errors.New("fingerprint entry limit reached")
	ErrEmptyRevision     = errors.New("revision has no entries")
	ErrRevisionLimit     = errors.New("revision limit reached")
	ErrNoActiveRevision  = errors.New("no active fingerprint revision")
	ErrInvalidConnection = errors.New("invalid connection identifier")
	ErrConnectionExists  = errors.New("connection identifier already used")
	ErrUnknownConnection = errors.New("connection not found")
	ErrConnectionClosed  = errors.New("connection already closed")
	ErrInvalidHello      = errors.New("invalid client hello fields")
	ErrBadSnapshot       = errors.New("malformed fingerprint snapshot")
)

// Verdict actions.
const (
	ActionAllow     = "allow"
	ActionChallenge = "challenge"
	ActionReject    = "reject"
)

// Revision states.
const (
	RevisionDraft   = "draft"
	RevisionActive  = "active"
	RevisionRetired = "retired"
)

// Connection states.
const (
	ConnectionOpenState   = "open"
	ConnectionClosedState = "closed"
)

// GateConfig carries the hard limits of the directory.
type GateConfig struct {
	MaxEntries   int
	MaxRevisions int
}

// HelloField is one ordered-independent field of a client hello.
type HelloField struct {
	Name  string
	Value string
}

// DirectoryEntry is one fingerprint rule of a revision.
type DirectoryEntry struct {
	Name        string
	Fingerprint string
	Action      string
	RevisionID  string
}

// Revision is one draft, active or retired directory revision.
type Revision struct {
	ID         string
	Number     int
	State      string
	EntryCount int
	Digest     string
	PrevID     string
}

// ConnectionVerdict is the single adjudication pinned to one connection.
type ConnectionVerdict struct {
	ConnectionID   string
	Fingerprint    string
	Action         string
	MatchedEntry   string
	RevisionID     string
	RevisionNumber int
	State          string
	RequestCount   int
}

// HelloFingerprintGate adjudicates client hellos against a pinned directory
// revision.
type HelloFingerprintGate struct {
	cfg GateConfig
	mu  sync.Mutex
}

// NewHelloFingerprintGate builds an empty gate with a first draft revision.
func NewHelloFingerprintGate(cfg GateConfig) *HelloFingerprintGate {
	return &HelloFingerprintGate{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *HelloFingerprintGate) Config() GateConfig {
	return g.cfg
}

// ComputeFingerprint derives the stable fingerprint of one hello.
func (g *HelloFingerprintGate) ComputeFingerprint(fields []HelloField) (string, error) {
	return "", errNotImplemented
}

// RegisterEntry adds one rule to the current draft revision.
func (g *HelloFingerprintGate) RegisterEntry(name string, fields []HelloField, action string) (DirectoryEntry, error) {
	return DirectoryEntry{}, errNotImplemented
}

// PublishRevision promotes the draft to active and opens the next draft.
func (g *HelloFingerprintGate) PublishRevision() (Revision, error) {
	return Revision{}, errNotImplemented
}

// SetDefaultAction sets the action applied to fingerprints outside the directory.
func (g *HelloFingerprintGate) SetDefaultAction(action string) error {
	return errNotImplemented
}

// DefaultAction returns the action applied to fingerprints outside the directory.
func (g *HelloFingerprintGate) DefaultAction() string {
	return ""
}

// OpenConnection adjudicates one hello once and pins the revision for it.
func (g *HelloFingerprintGate) OpenConnection(connID string, fields []HelloField) (ConnectionVerdict, error) {
	return ConnectionVerdict{}, errNotImplemented
}

// EvaluateRequest returns the pinned verdict without re-adjudicating.
func (g *HelloFingerprintGate) EvaluateRequest(connID string, fields []HelloField) (ConnectionVerdict, error) {
	return ConnectionVerdict{}, errNotImplemented
}

// CloseConnection closes one connection and keeps its final verdict.
func (g *HelloFingerprintGate) CloseConnection(connID string) (ConnectionVerdict, error) {
	return ConnectionVerdict{}, errNotImplemented
}

// VerdictOf returns the pinned verdict of one connection.
func (g *HelloFingerprintGate) VerdictOf(connID string) (ConnectionVerdict, bool) {
	return ConnectionVerdict{}, false
}

// EntriesOf lists the rules of one revision.
func (g *HelloFingerprintGate) EntriesOf(revisionID string) []DirectoryEntry {
	return nil
}

// Revisions lists all revisions in creation order.
func (g *HelloFingerprintGate) Revisions() []Revision {
	return nil
}

// ActiveRevision returns the currently effective revision.
func (g *HelloFingerprintGate) ActiveRevision() (Revision, bool) {
	return Revision{}, false
}

// Snapshot exports revisions, rules, pinned verdicts and the default action.
func (g *HelloFingerprintGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates and loads a snapshot atomically.
func (g *HelloFingerprintGate) Restore(data []byte) error {
	return errNotImplemented
}
