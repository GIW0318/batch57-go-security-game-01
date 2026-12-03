package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidDomain  = errors.New("invalid domain name")
	ErrInvalidIssuer  = errors.New("invalid issuer identity")
	ErrInvalidRecord  = errors.New("invalid authorization record")
	ErrRecordLimit    = errors.New("zone record limit reached")
	ErrDepthExceeded  = errors.New("domain depth exceeded")
	ErrVersionUnknown = errors.New("record version unknown")
	ErrBadSnapshot    = errors.New("malformed record snapshot")
)

// Record tags understood by the gate.
const (
	TagIssue     = "issue"
	TagIssueWild = "issuewild"
	TagIodef     = "iodef"
)

// Verdict reason codes.
const (
	ReasonAuthorized      = "authorized"
	ReasonNoRecord        = "no_record"
	ReasonIssuerNotListed = "issuer_not_listed"
	ReasonDenyRecord      = "deny_record"
	ReasonUnknownCritical = "unknown_critical"
)

// CaaRecord is one authorization record published for a zone.
type CaaRecord struct {
	Zone         string
	Tag          string
	Value        string
	IssuerDomain string
	Parameters   []string
	Critical     bool
}

// CaaGateConfig carries the hard limits of the gate.
type CaaGateConfig struct {
	MaxRecordsPerZone int
	MaxDepth          int
	MaxVersions       int
}

// IssuanceVerdict is the single conclusion of one evaluation.
type IssuanceVerdict struct {
	Domain       string
	Issuer       string
	Wildcard     bool
	Authorized   bool
	Reason       string
	TerminatedAt string
	Level        int
	MatchedTag   string
	Version      uint64
	CheckedZones []string
}

// RecordVersion is the receipt of one published zone record set.
type RecordVersion struct {
	Version uint64
	Zone    string
	Count   int
}

// CaaIssuanceGate evaluates authorization records for one issuance request and
// returns exactly one conclusion.
type CaaIssuanceGate struct {
	cfg CaaGateConfig
	mu  sync.Mutex
}

// NewCaaIssuanceGate builds an empty gate with the given limits.
func NewCaaIssuanceGate(cfg CaaGateConfig) *CaaIssuanceGate {
	return &CaaIssuanceGate{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *CaaIssuanceGate) Config() CaaGateConfig {
	return g.cfg
}

// ParseRecord turns one textual authorization record into a typed record.
func (g *CaaIssuanceGate) ParseRecord(text string) (CaaRecord, error) {
	return CaaRecord{}, errNotImplemented
}

// PublishRecords replaces the record set of one zone and returns the new
// version receipt.
func (g *CaaIssuanceGate) PublishRecords(zone string, records []CaaRecord) (RecordVersion, error) {
	return RecordVersion{}, errNotImplemented
}

// ClearZone drops every record of one zone and returns the new version
// receipt.
func (g *CaaIssuanceGate) ClearZone(zone string) (RecordVersion, error) {
	return RecordVersion{}, errNotImplemented
}

// Evaluate judges one issuance request against the current record version.
func (g *CaaIssuanceGate) Evaluate(domain, issuer string, wildcard bool) (IssuanceVerdict, error) {
	return IssuanceVerdict{}, errNotImplemented
}

// EvaluateAt judges one issuance request against one pinned record version.
func (g *CaaIssuanceGate) EvaluateAt(domain, issuer string, wildcard bool, version uint64) (IssuanceVerdict, error) {
	return IssuanceVerdict{}, errNotImplemented
}

// Version returns the current record version.
func (g *CaaIssuanceGate) Version() uint64 {
	return 0
}

// RecordsFor returns the record set published for one zone.
func (g *CaaIssuanceGate) RecordsFor(zone string) ([]CaaRecord, bool) {
	return nil, false
}

// Zones lists every zone that currently keeps at least one record.
func (g *CaaIssuanceGate) Zones() []string {
	return nil
}

// Snapshot exports the configuration, the current version and every retained
// version.
func (g *CaaIssuanceGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole record history from one snapshot.
func (g *CaaIssuanceGate) Restore(data []byte) error {
	return errNotImplemented
}
