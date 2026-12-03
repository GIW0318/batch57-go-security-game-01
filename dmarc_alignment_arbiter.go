package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidMessage   = errors.New("invalid message identifier")
	ErrMessageExists    = errors.New("message already registered")
	ErrMessageNotFound  = errors.New("message not found")
	ErrMessageLimit     = errors.New("message limit reached")
	ErrInvalidDomain    = errors.New("invalid domain")
	ErrInvalidOrgDomain = errors.New("invalid organizational domain")
	ErrOrgLimit         = errors.New("organizational domain limit reached")
	ErrInvalidPolicy    = errors.New("invalid policy record")
	ErrPolicyLimit      = errors.New("policy limit reached")
	ErrInvalidSignature = errors.New("invalid signing domain")
	ErrBadSnapshot      = errors.New("malformed alignment snapshot")
)

// Disposition values used by a policy record.
const (
	DispositionNone       = "none"
	DispositionQuarantine = "quarantine"
	DispositionReject     = "reject"
)

// Alignment modes used by a policy record.
const (
	AlignmentStrict  = "strict"
	AlignmentRelaxed = "relaxed"
)

// Where the applied policy came from.
const (
	PolicySourceNone      = "none"
	PolicySourceExact     = "exact"
	PolicySourceParent    = "parent"
	PolicySourceSubdomain = "subdomain"
)

// Alignment reasons recorded per signature.
const (
	AlignReasonStrict   = "strict_equal"
	AlignReasonRelaxed  = "relaxed_same_org"
	AlignReasonMismatch = "domain_mismatch"
	AlignReasonSkipped  = "not_compared"
)

// AlignmentConfig carries the hard limits of the arbiter.
type AlignmentConfig struct {
	MaxMessages   int
	MaxSignatures int
	MaxPolicies   int
	MaxOrgDomains int
}

// PolicyRecord is one published policy with an optional subdomain policy.
type PolicyRecord struct {
	Domain                  string
	Disposition             string
	Alignment               string
	SubdomainDisposition    string
	HasSubdomainDisposition bool
	SamplePercent           int
}

// SignatureRecord is one signature attached to a message.
type SignatureRecord struct {
	Index         int
	SigningDomain string
	Participating bool
}

// MessageIdentity is one message and the signatures attached so far.
type MessageIdentity struct {
	ID         string
	FromDomain string
	Signatures []SignatureRecord
}

// SignatureVerdict is the alignment outcome of one signature.
type SignatureVerdict struct {
	SigningDomain string
	Participating bool
	Aligned       bool
	Reason        string
}

// Verdict is the final alignment and disposition of one message.
type Verdict struct {
	MessageID           string
	FromDomain          string
	OrgDomain           string
	Alignment           string
	Aligned             bool
	AlignedDomain       string
	Signatures          []SignatureVerdict
	Disposition         string
	AppliedPolicyDomain string
	PolicySource        string
	Sampled             bool
}

// DmarcAlignmentArbiter owns messages, signatures, domains and policy records.
type DmarcAlignmentArbiter struct {
	cfg AlignmentConfig
	mu  sync.Mutex
}

// NewDmarcAlignmentArbiter builds an empty arbiter with the given limits.
func NewDmarcAlignmentArbiter(cfg AlignmentConfig) *DmarcAlignmentArbiter {
	return &DmarcAlignmentArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *DmarcAlignmentArbiter) Config() AlignmentConfig {
	return a.cfg
}

// RegisterOrgDomain maps one domain to its organizational domain.
func (a *DmarcAlignmentArbiter) RegisterOrgDomain(orgDomain, domain string) error {
	return errNotImplemented
}

// OrgDomainOf reports the registered organizational domain of one domain.
func (a *DmarcAlignmentArbiter) OrgDomainOf(domain string) (string, bool) {
	return "", false
}

// SetPolicy stores one policy record.
func (a *DmarcAlignmentArbiter) SetPolicy(domain string, policy PolicyRecord) (PolicyRecord, error) {
	return PolicyRecord{}, errNotImplemented
}

// PolicyOf returns one stored policy record.
func (a *DmarcAlignmentArbiter) PolicyOf(domain string) (PolicyRecord, bool) {
	return PolicyRecord{}, false
}

// BeginMessage registers one message with its claimed from domain.
func (a *DmarcAlignmentArbiter) BeginMessage(messageID, fromDomain string) (MessageIdentity, error) {
	return MessageIdentity{}, errNotImplemented
}

// AddSignature attaches one signing domain to a message.
func (a *DmarcAlignmentArbiter) AddSignature(messageID, signingDomain string) (SignatureRecord, error) {
	return SignatureRecord{}, errNotImplemented
}

// Evaluate aligns every participating signature and selects a policy.
func (a *DmarcAlignmentArbiter) Evaluate(messageID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// VerdictOf returns the last verdict of one message.
func (a *DmarcAlignmentArbiter) VerdictOf(messageID string) (Verdict, bool) {
	return Verdict{}, false
}

// MessageOf returns one message identity.
func (a *DmarcAlignmentArbiter) MessageOf(messageID string) (MessageIdentity, bool) {
	return MessageIdentity{}, false
}

// Snapshot exports policies, domain mappings and messages.
func (a *DmarcAlignmentArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (a *DmarcAlignmentArbiter) Restore(data []byte) error {
	return errNotImplemented
}
