package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Error codes returned by the outbound target classifier module.
var (
	ErrInvalidTarget   = errors.New("invalid target")
	ErrRequestExists   = errors.New("outbound request already registered")
	ErrRequestNotFound = errors.New("outbound request not found")
	ErrRequestClosed   = errors.New("outbound request already closed")
	ErrTargetBlocked   = errors.New("target blocked by classification")
	ErrHopLimit        = errors.New("redirect hop limit reached")
	ErrBadSnapshot     = errors.New("malformed classifier snapshot")
)

// Target classes.
const (
	ClassPublic    = "public"
	ClassPrivate   = "private"
	ClassLinkLocal = "link_local"
	ClassMetadata  = "metadata"
)

// Credential modes.
const (
	CredentialNone     = "none"
	CredentialSent     = "sent"
	CredentialStripped = "stripped"
	CredentialBlocked  = "blocked"
)

// Request states.
const (
	RequestOpen   = "open"
	RequestClosed = "closed"
)

// Denial reasons.
const (
	ReasonClassPrivate   = "class_private"
	ReasonClassLinkLocal = "class_link_local"
	ReasonClassMetadata  = "class_metadata"
	ReasonHopLimit       = "hop_limit"
)

// ClassifierConfig carries the hard limits of the module.
type ClassifierConfig struct {
	MaxHops int
}

// TargetSnapshot is the frozen classification of one outbound target.
type TargetSnapshot struct {
	Scheme    string
	Host      string
	Port      int
	Authority string
	Class     string
	Family    string
}

// HopDecision is the verdict of one hop of an outbound request.
type HopDecision struct {
	RequestID  string
	Hop        int
	Target     TargetSnapshot
	Allowed    bool
	Credential string
	Reason     string
}

// RequestState is the exported view of one outbound request.
type RequestState struct {
	RequestID      string
	State          string
	Hops           int
	PolicyVersion  int
	WithCredential bool
}

// SsrfTargetClassifier owns outbound target snapshots and hop verdicts.
type SsrfTargetClassifier struct {
	cfg ClassifierConfig
	mu  sync.Mutex
}

// NewSsrfTargetClassifier builds an empty module with the given limits.
func NewSsrfTargetClassifier(cfg ClassifierConfig) *SsrfTargetClassifier {
	return &SsrfTargetClassifier{cfg: cfg}
}

// Config returns the limits the module was built with.
func (c *SsrfTargetClassifier) Config() ClassifierConfig {
	return c.cfg
}

// SetPolicyVersion moves the policy version used by new requests.
func (c *SsrfTargetClassifier) SetPolicyVersion(version int) {}

// PolicyVersion returns the current policy version.
func (c *SsrfTargetClassifier) PolicyVersion() int {
	return 0
}

// Classify parses one raw target URL and freezes its classification.
func (c *SsrfTargetClassifier) Classify(rawURL string) (TargetSnapshot, error) {
	return TargetSnapshot{}, errNotImplemented
}

// RegisterRequest registers one outbound request and decides its first hop.
func (c *SsrfTargetClassifier) RegisterRequest(requestID, rawURL string, withCredential bool) (HopDecision, error) {
	return HopDecision{}, errNotImplemented
}

// Redirect classifies the next hop of one outbound request.
func (c *SsrfTargetClassifier) Redirect(requestID, rawURL string) (HopDecision, error) {
	return HopDecision{}, errNotImplemented
}

// Hops returns the recorded decisions of one request in hop order.
func (c *SsrfTargetClassifier) Hops(requestID string) []HopDecision {
	return nil
}

// LastDecision returns the last recorded decision of one request.
func (c *SsrfTargetClassifier) LastDecision(requestID string) (HopDecision, bool) {
	return HopDecision{}, false
}

// Target returns the frozen target of the latest decision of one request.
func (c *SsrfTargetClassifier) Target(requestID string) (TargetSnapshot, bool) {
	return TargetSnapshot{}, false
}

// RequestStateOf returns the exported state of one outbound request.
func (c *SsrfTargetClassifier) RequestStateOf(requestID string) (RequestState, bool) {
	return RequestState{}, false
}

// Snapshot exports policy version, frozen targets and decision chains.
func (c *SsrfTargetClassifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (c *SsrfTargetClassifier) Restore(data []byte) error {
	return errNotImplemented
}
