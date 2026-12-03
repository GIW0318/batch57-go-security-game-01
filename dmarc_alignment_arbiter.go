package task

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

type messageState struct {
	id         string
	fromDomain string
	signatures []SignatureRecord
}

// DmarcAlignmentArbiter owns messages, signatures, domains and policy records.
type DmarcAlignmentArbiter struct {
	cfg        AlignmentConfig
	mu         sync.Mutex
	orgDomains map[string]string
	policies   map[string]PolicyRecord
	messages   map[string]*messageState
	order      []string
	verdicts   map[string]Verdict
}

// NewDmarcAlignmentArbiter builds an empty arbiter with the given limits.
func NewDmarcAlignmentArbiter(cfg AlignmentConfig) *DmarcAlignmentArbiter {
	return &DmarcAlignmentArbiter{
		cfg:        cfg,
		orgDomains: make(map[string]string),
		policies:   make(map[string]PolicyRecord),
		messages:   make(map[string]*messageState),
		verdicts:   make(map[string]Verdict),
	}
}

// Config returns the limits the arbiter was built with.
func (a *DmarcAlignmentArbiter) Config() AlignmentConfig {
	return a.cfg
}

func normalizeDomain(domain string) string {
	return strings.ToLower(strings.TrimSpace(domain))
}

func validDisposition(disposition string) bool {
	switch disposition {
	case DispositionNone, DispositionQuarantine, DispositionReject:
		return true
	}
	return false
}

func validAlignment(mode string) bool {
	return mode == AlignmentStrict || mode == AlignmentRelaxed
}

func validatePolicy(policy PolicyRecord) error {
	if !validDisposition(policy.Disposition) || !validAlignment(policy.Alignment) {
		return ErrInvalidPolicy
	}
	if policy.SamplePercent < 0 || policy.SamplePercent > 100 {
		return ErrInvalidPolicy
	}
	if policy.HasSubdomainDisposition && policy.SubdomainDisposition != "" &&
		!validDisposition(policy.SubdomainDisposition) {
		return ErrInvalidPolicy
	}
	return nil
}

// RegisterOrgDomain maps one domain to its organizational domain.
func (a *DmarcAlignmentArbiter) RegisterOrgDomain(orgDomain, domain string) error {
	orgDomain = normalizeDomain(orgDomain)
	domain = normalizeDomain(domain)
	if orgDomain == "" || domain == "" {
		return ErrInvalidDomain
	}
	if orgDomain == domain {
		return ErrInvalidOrgDomain
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.orgDomains[domain]; !ok && len(a.orgDomains) >= a.cfg.MaxOrgDomains {
		return ErrOrgLimit
	}
	a.orgDomains[domain] = orgDomain
	return nil
}

// OrgDomainOf reports the registered organizational domain of one domain.
func (a *DmarcAlignmentArbiter) OrgDomainOf(domain string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	org, ok := a.orgDomains[normalizeDomain(domain)]
	return org, ok
}

// orgOf resolves the organizational domain, falling back to the domain itself.
func (a *DmarcAlignmentArbiter) orgOf(domain string) string {
	if org, ok := a.orgDomains[domain]; ok {
		return org
	}
	return domain
}

// SetPolicy stores one policy record.
func (a *DmarcAlignmentArbiter) SetPolicy(domain string, policy PolicyRecord) (PolicyRecord, error) {
	domain = normalizeDomain(domain)
	if domain == "" {
		return PolicyRecord{}, ErrInvalidDomain
	}
	if err := validatePolicy(policy); err != nil {
		return PolicyRecord{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.policies[domain]; !ok && len(a.policies) >= a.cfg.MaxPolicies {
		return PolicyRecord{}, ErrPolicyLimit
	}
	policy.Domain = domain
	a.policies[domain] = policy
	return policy, nil
}

// PolicyOf returns one stored policy record.
func (a *DmarcAlignmentArbiter) PolicyOf(domain string) (PolicyRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	policy, ok := a.policies[normalizeDomain(domain)]
	return policy, ok
}

// BeginMessage registers one message with its claimed from domain.
func (a *DmarcAlignmentArbiter) BeginMessage(messageID, fromDomain string) (MessageIdentity, error) {
	messageID = strings.TrimSpace(messageID)
	fromDomain = normalizeDomain(fromDomain)
	if messageID == "" {
		return MessageIdentity{}, ErrInvalidMessage
	}
	if fromDomain == "" {
		return MessageIdentity{}, ErrInvalidDomain
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.messages[messageID]; ok {
		return MessageIdentity{}, ErrMessageExists
	}
	if len(a.messages) >= a.cfg.MaxMessages {
		return MessageIdentity{}, ErrMessageLimit
	}
	msg := &messageState{id: messageID, fromDomain: fromDomain}
	a.messages[messageID] = msg
	a.order = append(a.order, messageID)
	return MessageIdentity{ID: msg.id, FromDomain: msg.fromDomain}, nil
}

// AddSignature attaches one signing domain to a message.
func (a *DmarcAlignmentArbiter) AddSignature(messageID, signingDomain string) (SignatureRecord, error) {
	signingDomain = normalizeDomain(signingDomain)
	if signingDomain == "" {
		return SignatureRecord{}, ErrInvalidSignature
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	msg, ok := a.messages[strings.TrimSpace(messageID)]
	if !ok {
		return SignatureRecord{}, ErrMessageNotFound
	}
	record := SignatureRecord{
		Index:         len(msg.signatures),
		SigningDomain: signingDomain,
		Participating: len(msg.signatures) < a.cfg.MaxSignatures,
	}
	msg.signatures = append(msg.signatures, record)
	return record, nil
}

// sampledIn reports whether one message falls inside the sampling percentage.
// The digest is derived only from the message identifier and the from domain,
// so repeated evaluations of the same input always agree.
func sampledIn(percent int, messageID, fromDomain string) bool {
	if percent >= 100 {
		return true
	}
	if percent <= 0 {
		return false
	}
	sum := sha256.Sum256([]byte(messageID + "\x00" + fromDomain))
	return int(sum[0])%100 < percent
}

// selectPolicy picks the policy governing one from domain.
func (a *DmarcAlignmentArbiter) selectPolicy(fromDomain string) (PolicyRecord, string, string) {
	if policy, ok := a.policies[fromDomain]; ok {
		return policy, PolicySourceExact, fromDomain
	}
	org, registered := a.orgDomains[fromDomain]
	if !registered {
		return PolicyRecord{}, PolicySourceNone, ""
	}
	policy, ok := a.policies[org]
	if !ok {
		return PolicyRecord{}, PolicySourceNone, ""
	}
	if policy.HasSubdomainDisposition {
		selected := policy
		selected.Disposition = policy.SubdomainDisposition
		if selected.Disposition == "" {
			selected.Disposition = DispositionNone
		}
		return selected, PolicySourceSubdomain, org
	}
	return policy, PolicySourceParent, org
}

// Evaluate aligns every participating signature and selects a policy.
func (a *DmarcAlignmentArbiter) Evaluate(messageID string) (Verdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	msg, ok := a.messages[strings.TrimSpace(messageID)]
	if !ok {
		return Verdict{}, ErrMessageNotFound
	}
	policy, source, appliedDomain := a.selectPolicy(msg.fromDomain)
	alignment := policy.Alignment
	if source == PolicySourceNone {
		alignment = AlignmentRelaxed
	}
	fromOrg := a.orgOf(msg.fromDomain)
	verdict := Verdict{
		MessageID:           msg.id,
		FromDomain:          msg.fromDomain,
		OrgDomain:           fromOrg,
		Alignment:           alignment,
		Disposition:         DispositionNone,
		AppliedPolicyDomain: appliedDomain,
		PolicySource:        source,
	}
	for _, sig := range msg.signatures {
		sigVerdict := SignatureVerdict{
			SigningDomain: sig.SigningDomain,
			Participating: sig.Participating,
		}
		switch {
		case !sig.Participating:
			sigVerdict.Reason = AlignReasonSkipped
		case alignment == AlignmentStrict && sig.SigningDomain == msg.fromDomain:
			sigVerdict.Aligned = true
			sigVerdict.Reason = AlignReasonStrict
		case alignment == AlignmentRelaxed && a.orgOf(sig.SigningDomain) == fromOrg:
			sigVerdict.Aligned = true
			sigVerdict.Reason = AlignReasonRelaxed
		default:
			sigVerdict.Reason = AlignReasonMismatch
		}
		if sigVerdict.Aligned && !verdict.Aligned {
			verdict.Aligned = true
			verdict.AlignedDomain = sig.SigningDomain
		}
		verdict.Signatures = append(verdict.Signatures, sigVerdict)
	}
	if !verdict.Aligned && source != PolicySourceNone {
		verdict.Sampled = sampledIn(policy.SamplePercent, msg.id, msg.fromDomain)
		if verdict.Sampled {
			verdict.Disposition = policy.Disposition
		}
	}
	a.verdicts[msg.id] = verdict
	return verdict, nil
}

// VerdictOf returns the last verdict of one message.
func (a *DmarcAlignmentArbiter) VerdictOf(messageID string) (Verdict, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	verdict, ok := a.verdicts[strings.TrimSpace(messageID)]
	return verdict, ok
}

// MessageOf returns one message identity.
func (a *DmarcAlignmentArbiter) MessageOf(messageID string) (MessageIdentity, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	msg, ok := a.messages[strings.TrimSpace(messageID)]
	if !ok {
		return MessageIdentity{}, false
	}
	identity := MessageIdentity{ID: msg.id, FromDomain: msg.fromDomain}
	identity.Signatures = append(identity.Signatures, msg.signatures...)
	return identity, true
}

const snapshotVersion = 1

type orgMapping struct {
	OrgDomain string `json:"org_domain"`
	Domain    string `json:"domain"`
}

type snapshotFile struct {
	Version    int               `json:"version"`
	Policies   []PolicyRecord    `json:"policies"`
	OrgDomains []orgMapping      `json:"org_domains"`
	Messages   []MessageIdentity `json:"messages"`
	Verdicts   []Verdict         `json:"verdicts"`
}

// Snapshot exports policies, domain mappings and messages.
func (a *DmarcAlignmentArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := snapshotFile{
		Version:    snapshotVersion,
		Policies:   make([]PolicyRecord, 0, len(a.policies)),
		OrgDomains: make([]orgMapping, 0, len(a.orgDomains)),
		Messages:   make([]MessageIdentity, 0, len(a.order)),
		Verdicts:   []Verdict{},
	}
	domains := make([]string, 0, len(a.policies))
	for domain := range a.policies {
		domains = append(domains, domain)
	}
	sort.Strings(domains)
	for _, domain := range domains {
		snap.Policies = append(snap.Policies, a.policies[domain])
	}
	subs := make([]string, 0, len(a.orgDomains))
	for domain := range a.orgDomains {
		subs = append(subs, domain)
	}
	sort.Strings(subs)
	for _, domain := range subs {
		snap.OrgDomains = append(snap.OrgDomains, orgMapping{OrgDomain: a.orgDomains[domain], Domain: domain})
	}
	for _, id := range a.order {
		msg := a.messages[id]
		identity := MessageIdentity{ID: msg.id, FromDomain: msg.fromDomain}
		identity.Signatures = append(identity.Signatures, msg.signatures...)
		snap.Messages = append(snap.Messages, identity)
		if verdict, ok := a.verdicts[id]; ok {
			snap.Verdicts = append(snap.Verdicts, verdict)
		}
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (a *DmarcAlignmentArbiter) Restore(data []byte) error {
	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if len(snap.Policies) > a.cfg.MaxPolicies ||
		len(snap.OrgDomains) > a.cfg.MaxOrgDomains ||
		len(snap.Messages) > a.cfg.MaxMessages {
		return ErrBadSnapshot
	}
	policies := make(map[string]PolicyRecord, len(snap.Policies))
	for _, policy := range snap.Policies {
		domain := normalizeDomain(policy.Domain)
		if domain == "" {
			return ErrBadSnapshot
		}
		if err := validatePolicy(policy); err != nil {
			return ErrBadSnapshot
		}
		if _, dup := policies[domain]; dup {
			return ErrBadSnapshot
		}
		policy.Domain = domain
		policies[domain] = policy
	}
	orgDomains := make(map[string]string, len(snap.OrgDomains))
	for _, mapping := range snap.OrgDomains {
		org := normalizeDomain(mapping.OrgDomain)
		domain := normalizeDomain(mapping.Domain)
		if org == "" || domain == "" || org == domain {
			return ErrBadSnapshot
		}
		orgDomains[domain] = org
	}
	messages := make(map[string]*messageState, len(snap.Messages))
	order := make([]string, 0, len(snap.Messages))
	verdicts := make(map[string]Verdict, len(snap.Verdicts))
	for _, identity := range snap.Messages {
		id := strings.TrimSpace(identity.ID)
		fromDomain := normalizeDomain(identity.FromDomain)
		if id == "" || fromDomain == "" {
			return ErrBadSnapshot
		}
		if _, dup := messages[id]; dup {
			return ErrBadSnapshot
		}
		msg := &messageState{id: id, fromDomain: fromDomain}
		for index, sig := range identity.Signatures {
			signingDomain := normalizeDomain(sig.SigningDomain)
			if signingDomain == "" {
				return ErrBadSnapshot
			}
			msg.signatures = append(msg.signatures, SignatureRecord{
				Index:         index,
				SigningDomain: signingDomain,
				Participating: sig.Participating && index < a.cfg.MaxSignatures,
			})
		}
		messages[id] = msg
		order = append(order, id)
	}
	for _, verdict := range snap.Verdicts {
		if _, ok := messages[verdict.MessageID]; !ok {
			return ErrBadSnapshot
		}
		verdicts[verdict.MessageID] = verdict
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.orgDomains = orgDomains
	a.policies = policies
	a.messages = messages
	a.order = order
	a.verdicts = verdicts
	return nil
}
