package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidClaim      = errors.New("invalid domain claim")
	ErrDomainClaimExists = errors.New("domain already claimed")
	ErrDomainClaimLimit  = errors.New("domain claim limit reached")
	ErrDomainNotFound    = errors.New("domain claim not found")
	ErrInvalidSubject    = errors.New("invalid external subject")
	ErrInvalidEmail      = errors.New("invalid email assertion")
	ErrSubjectTombstoned = errors.New("external subject tombstoned")
	ErrEmailUnverified   = errors.New("email assertion not verified")
	ErrDomainNotVerified = errors.New("email domain not verified for tenant")
	ErrAmbiguousDomain   = errors.New("email domain claimed by several tenants")
	ErrAccountLimit      = errors.New("auto provisioned account limit reached")
	ErrAccountNotFound   = errors.New("account not found")
	ErrAccountClosed     = errors.New("account closed")
	ErrBadSnapshot       = errors.New("malformed provisioning snapshot")
)

// Account states.
const (
	AccountActive = "active"
	AccountClosed = "closed"
)

// SourceJIT marks an account that was created on first federated login.
const SourceJIT = "jit"

// JitConfig carries the hard limits of the gate.
type JitConfig struct {
	MaxAccountsPerTenant int
	MaxDomainClaims      int
}

// DomainClaim is one tenant declaration over an email domain.
type DomainClaim struct {
	TenantID string `json:"tenant_id"`
	Domain   string `json:"domain"`
	Verified bool   `json:"verified"`
}

// JitAccount is one account created on first federated login.
type JitAccount struct {
	AccountID      string `json:"account_id"`
	TenantID       string `json:"tenant_id"`
	Issuer         string `json:"issuer"`
	Subject        string `json:"subject"`
	Email          string `json:"email"`
	Domain         string `json:"domain"`
	DisplayName    string `json:"display_name"`
	Source         string `json:"source"`
	ProfileVersion int    `json:"profile_version"`
	State          string `json:"state"`
}

// SubjectTombstone blocks recreation of a closed external subject.
type SubjectTombstone struct {
	TenantID      string `json:"tenant_id"`
	Issuer        string `json:"issuer"`
	Subject       string `json:"subject"`
	ClosedAtRound int64  `json:"closed_at_round"`
}

// LoginResult reports the account resolved for one federated login.
type LoginResult struct {
	Account JitAccount `json:"account"`
	Created bool       `json:"created"`
}

// JitProvisioningGate owns domain claims, accounts and tombstones.
type JitProvisioningGate struct {
	cfg JitConfig
	mu  sync.Mutex
}

// NewJitProvisioningGate builds an empty gate with the given limits.
func NewJitProvisioningGate(cfg JitConfig) *JitProvisioningGate {
	return &JitProvisioningGate{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *JitProvisioningGate) Config() JitConfig {
	return JitConfig{}
}

// SetRound moves the logical round recorded on tombstones.
func (g *JitProvisioningGate) SetRound(round int64) {}

// ClaimDomain records one domain declaration for a tenant.
func (g *JitProvisioningGate) ClaimDomain(tenantID, domain string) (DomainClaim, error) {
	return DomainClaim{}, errNotImplemented
}

// VerifyDomain marks one tenant domain declaration as verified.
func (g *JitProvisioningGate) VerifyDomain(tenantID, domain string) (DomainClaim, error) {
	return DomainClaim{}, errNotImplemented
}

// RevokeDomain drops the verified state of one domain declaration.
func (g *JitProvisioningGate) RevokeDomain(tenantID, domain string) (DomainClaim, error) {
	return DomainClaim{}, errNotImplemented
}

// DomainClaimOf returns one tenant domain declaration.
func (g *JitProvisioningGate) DomainClaimOf(tenantID, domain string) (DomainClaim, bool) {
	return DomainClaim{}, false
}

// Login resolves a federated subject and provisions an account on first use.
func (g *JitProvisioningGate) Login(tenantID, issuer, subject, email string, emailVerified bool) (LoginResult, error) {
	return LoginResult{}, errNotImplemented
}

// UpdateProfile applies one newer source profile version.
func (g *JitProvisioningGate) UpdateProfile(tenantID, issuer, subject, displayName string, sourceVersion int) (JitAccount, bool, error) {
	return JitAccount{}, false, errNotImplemented
}

// CloseAccount closes one account and leaves a tombstone behind.
func (g *JitProvisioningGate) CloseAccount(tenantID, issuer, subject string) (SubjectTombstone, error) {
	return SubjectTombstone{}, errNotImplemented
}

// TombstoneOf returns the tombstone of one closed external subject.
func (g *JitProvisioningGate) TombstoneOf(tenantID, issuer, subject string) (SubjectTombstone, bool) {
	return SubjectTombstone{}, false
}

// AccountOf returns one account record.
func (g *JitProvisioningGate) AccountOf(tenantID, issuer, subject string) (JitAccount, bool) {
	return JitAccount{}, false
}

// CountAutoProvisioned reports how many accounts a tenant received by first login.
func (g *JitProvisioningGate) CountAutoProvisioned(tenantID string) int {
	return 0
}

// Snapshot exports claims, accounts and tombstones.
func (g *JitProvisioningGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically and rejects malformed payloads.
func (g *JitProvisioningGate) Restore(data []byte) error {
	return errNotImplemented
}
