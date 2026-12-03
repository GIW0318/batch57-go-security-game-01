package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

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
	cfg        JitConfig
	mu         sync.Mutex
	round      int64
	seq        int64
	claims     map[string]map[string]*DomainClaim
	accounts   map[string]*JitAccount
	tombstones map[string]*SubjectTombstone
}

// NewJitProvisioningGate builds an empty gate with the given limits.
func NewJitProvisioningGate(cfg JitConfig) *JitProvisioningGate {
	return &JitProvisioningGate{
		cfg:        cfg,
		claims:     make(map[string]map[string]*DomainClaim),
		accounts:   make(map[string]*JitAccount),
		tombstones: make(map[string]*SubjectTombstone),
	}
}

// Config returns the limits the gate was built with.
func (g *JitProvisioningGate) Config() JitConfig {
	return g.cfg
}

// SetRound moves the logical round recorded on tombstones.
func (g *JitProvisioningGate) SetRound(round int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.round = round
}

func normalizeDomain(domain string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" || strings.ContainsAny(d, " \t\r\n@") || !strings.Contains(d, ".") {
		return "", ErrInvalidClaim
	}
	return d, nil
}

func normalizeIdentity(tenantID, issuer, subject string) (string, string, string, error) {
	t := strings.TrimSpace(tenantID)
	i := strings.TrimSpace(issuer)
	s := strings.TrimSpace(subject)
	if t == "" || i == "" || s == "" {
		return "", "", "", ErrInvalidSubject
	}
	return t, i, s, nil
}

func splitEmail(email string) (string, string, error) {
	e := strings.TrimSpace(email)
	if strings.Count(e, "@") != 1 {
		return "", "", ErrInvalidEmail
	}
	parts := strings.SplitN(e, "@", 2)
	if parts[0] == "" {
		return "", "", ErrInvalidEmail
	}
	domain, err := normalizeDomain(parts[1])
	if err != nil {
		return "", "", ErrInvalidEmail
	}
	return e, domain, nil
}

func subjectKey(tenantID, issuer, subject string) string {
	return tenantID + "\x00" + issuer + "\x00" + subject
}

// ClaimDomain records one domain declaration for a tenant.
func (g *JitProvisioningGate) ClaimDomain(tenantID, domain string) (DomainClaim, error) {
	tenant := strings.TrimSpace(tenantID)
	d, err := normalizeDomain(domain)
	if tenant == "" || err != nil {
		return DomainClaim{}, ErrInvalidClaim
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	tenantClaims := g.claims[tenant]
	if tenantClaims == nil {
		tenantClaims = make(map[string]*DomainClaim)
		g.claims[tenant] = tenantClaims
	}
	if _, exists := tenantClaims[d]; exists {
		return DomainClaim{}, ErrDomainClaimExists
	}
	if g.cfg.MaxDomainClaims > 0 && len(tenantClaims) >= g.cfg.MaxDomainClaims {
		return DomainClaim{}, ErrDomainClaimLimit
	}
	claim := &DomainClaim{TenantID: tenant, Domain: d}
	tenantClaims[d] = claim
	return *claim, nil
}

// VerifyDomain marks one tenant domain declaration as verified.
func (g *JitProvisioningGate) VerifyDomain(tenantID, domain string) (DomainClaim, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	claim, ok := g.findClaim(tenantID, domain)
	if !ok {
		return DomainClaim{}, ErrDomainNotFound
	}
	claim.Verified = true
	return *claim, nil
}

// RevokeDomain drops the verified state of one domain declaration.
func (g *JitProvisioningGate) RevokeDomain(tenantID, domain string) (DomainClaim, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	claim, ok := g.findClaim(tenantID, domain)
	if !ok {
		return DomainClaim{}, ErrDomainNotFound
	}
	claim.Verified = false
	return *claim, nil
}

func (g *JitProvisioningGate) findClaim(tenantID, domain string) (*DomainClaim, bool) {
	d, err := normalizeDomain(domain)
	if err != nil {
		return nil, false
	}
	claim, ok := g.claims[strings.TrimSpace(tenantID)][d]
	return claim, ok
}

// DomainClaimOf returns one tenant domain declaration.
func (g *JitProvisioningGate) DomainClaimOf(tenantID, domain string) (DomainClaim, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	claim, ok := g.findClaim(tenantID, domain)
	if !ok {
		return DomainClaim{}, false
	}
	return *claim, true
}

// Login resolves a federated subject and provisions an account on first use.
func (g *JitProvisioningGate) Login(tenantID, issuer, subject, email string, emailVerified bool) (LoginResult, error) {
	tenant, iss, sub, err := normalizeIdentity(tenantID, issuer, subject)
	if err != nil {
		return LoginResult{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	key := subjectKey(tenant, iss, sub)
	if _, closed := g.tombstones[key]; closed {
		return LoginResult{}, ErrSubjectTombstoned
	}
	if account, ok := g.accounts[key]; ok {
		return LoginResult{Account: *account}, nil
	}
	normalizedEmail, domain, err := splitEmail(email)
	if err != nil {
		return LoginResult{}, err
	}
	if !emailVerified {
		return LoginResult{}, ErrEmailUnverified
	}
	claim, ok := g.claims[tenant][domain]
	if !ok || !claim.Verified {
		return LoginResult{}, ErrDomainNotVerified
	}
	for otherTenant, tenantClaims := range g.claims {
		if otherTenant == tenant {
			continue
		}
		if other, exists := tenantClaims[domain]; exists && other.Verified {
			return LoginResult{}, ErrAmbiguousDomain
		}
	}
	if g.cfg.MaxAccountsPerTenant > 0 && g.countLocked(tenant) >= g.cfg.MaxAccountsPerTenant {
		return LoginResult{}, ErrAccountLimit
	}
	g.seq++
	account := &JitAccount{
		AccountID:      fmt.Sprintf("acct-%d", g.seq),
		TenantID:       tenant,
		Issuer:         iss,
		Subject:        sub,
		Email:          normalizedEmail,
		Domain:         domain,
		Source:         SourceJIT,
		ProfileVersion: 1,
		State:          AccountActive,
	}
	g.accounts[key] = account
	return LoginResult{Account: *account, Created: true}, nil
}

func (g *JitProvisioningGate) countLocked(tenantID string) int {
	count := 0
	for _, account := range g.accounts {
		if account.TenantID == tenantID && account.Source == SourceJIT {
			count++
		}
	}
	return count
}

// UpdateProfile applies one newer source profile version.
func (g *JitProvisioningGate) UpdateProfile(tenantID, issuer, subject, displayName string, sourceVersion int) (JitAccount, bool, error) {
	tenant, iss, sub, err := normalizeIdentity(tenantID, issuer, subject)
	if err != nil {
		return JitAccount{}, false, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	account, ok := g.accounts[subjectKey(tenant, iss, sub)]
	if !ok {
		return JitAccount{}, false, ErrAccountNotFound
	}
	if account.State == AccountClosed {
		return JitAccount{}, false, ErrAccountClosed
	}
	if sourceVersion <= account.ProfileVersion {
		return *account, false, nil
	}
	account.DisplayName = displayName
	account.ProfileVersion = sourceVersion
	return *account, true, nil
}

// CloseAccount closes one account and leaves a tombstone behind.
func (g *JitProvisioningGate) CloseAccount(tenantID, issuer, subject string) (SubjectTombstone, error) {
	tenant, iss, sub, err := normalizeIdentity(tenantID, issuer, subject)
	if err != nil {
		return SubjectTombstone{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	key := subjectKey(tenant, iss, sub)
	if tombstone, ok := g.tombstones[key]; ok {
		return *tombstone, nil
	}
	account, ok := g.accounts[key]
	if !ok {
		return SubjectTombstone{}, ErrAccountNotFound
	}
	account.State = AccountClosed
	tombstone := &SubjectTombstone{
		TenantID:      tenant,
		Issuer:        iss,
		Subject:       sub,
		ClosedAtRound: g.round,
	}
	g.tombstones[key] = tombstone
	return *tombstone, nil
}

// TombstoneOf returns the tombstone of one closed external subject.
func (g *JitProvisioningGate) TombstoneOf(tenantID, issuer, subject string) (SubjectTombstone, bool) {
	tenant, iss, sub, err := normalizeIdentity(tenantID, issuer, subject)
	if err != nil {
		return SubjectTombstone{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	tombstone, ok := g.tombstones[subjectKey(tenant, iss, sub)]
	if !ok {
		return SubjectTombstone{}, false
	}
	return *tombstone, true
}

// AccountOf returns one account record.
func (g *JitProvisioningGate) AccountOf(tenantID, issuer, subject string) (JitAccount, bool) {
	tenant, iss, sub, err := normalizeIdentity(tenantID, issuer, subject)
	if err != nil {
		return JitAccount{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	account, ok := g.accounts[subjectKey(tenant, iss, sub)]
	if !ok {
		return JitAccount{}, false
	}
	return *account, true
}

// CountAutoProvisioned reports how many accounts a tenant received by first login.
func (g *JitProvisioningGate) CountAutoProvisioned(tenantID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.countLocked(strings.TrimSpace(tenantID))
}

type gateSnapshot struct {
	Round      int64              `json:"round"`
	Seq        int64              `json:"seq"`
	Claims     []DomainClaim      `json:"claims"`
	Accounts   []JitAccount       `json:"accounts"`
	Tombstones []SubjectTombstone `json:"tombstones"`
}

// Snapshot exports claims, accounts and tombstones.
func (g *JitProvisioningGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := gateSnapshot{
		Round:      g.round,
		Seq:        g.seq,
		Claims:     make([]DomainClaim, 0),
		Accounts:   make([]JitAccount, 0, len(g.accounts)),
		Tombstones: make([]SubjectTombstone, 0, len(g.tombstones)),
	}
	for _, tenantClaims := range g.claims {
		for _, claim := range tenantClaims {
			snap.Claims = append(snap.Claims, *claim)
		}
	}
	for _, account := range g.accounts {
		snap.Accounts = append(snap.Accounts, *account)
	}
	for _, tombstone := range g.tombstones {
		snap.Tombstones = append(snap.Tombstones, *tombstone)
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically and rejects malformed payloads.
func (g *JitProvisioningGate) Restore(data []byte) error {
	var snap gateSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	claims := make(map[string]map[string]*DomainClaim)
	for _, claim := range snap.Claims {
		tenantClaims := claims[claim.TenantID]
		if tenantClaims == nil {
			tenantClaims = make(map[string]*DomainClaim)
			claims[claim.TenantID] = tenantClaims
		}
		c := claim
		tenantClaims[claim.Domain] = &c
	}
	accounts := make(map[string]*JitAccount, len(snap.Accounts))
	for _, account := range snap.Accounts {
		a := account
		accounts[subjectKey(account.TenantID, account.Issuer, account.Subject)] = &a
	}
	tombstones := make(map[string]*SubjectTombstone, len(snap.Tombstones))
	for _, tombstone := range snap.Tombstones {
		t := tombstone
		tombstones[subjectKey(tombstone.TenantID, tombstone.Issuer, tombstone.Subject)] = &t
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.round = snap.Round
	g.seq = snap.Seq
	g.claims = claims
	g.accounts = accounts
	g.tombstones = tombstones
	return nil
}
