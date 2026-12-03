package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidMethod        = errors.New("invalid auth method")
	ErrMethodExists         = errors.New("auth method already enrolled")
	ErrMethodNotFound       = errors.New("auth method not found")
	ErrMethodLimit          = errors.New("auth method limit reached")
	ErrMethodRetired        = errors.New("auth method already retired")
	ErrLastMethod           = errors.New("last usable auth method cannot be retired")
	ErrRetirementNotFound   = errors.New("retirement schedule not found")
	ErrRetirementNotDue     = errors.New("retirement effective time not reached")
	ErrRetirementRolledBack = errors.New("retirement rolled back")
	ErrRetirementLimit      = errors.New("retirement schedule limit reached")
	ErrRetirementState      = errors.New("retirement state conflict")
	ErrInvalidReplacement   = errors.New("invalid replacement method")
	ErrReplacementExists    = errors.New("replacement already registered")
	ErrReplacementLate      = errors.New("replacement effective after retirement")
	ErrReplacementLimit     = errors.New("replacement limit reached")
	ErrReplacementNotFound  = errors.New("replacement not found")
	ErrReplacementNotDue    = errors.New("replacement effective time not reached")
	ErrInvalidLead          = errors.New("invalid retirement lead")
	ErrBadSnapshot          = errors.New("malformed retirement snapshot")
)

// Auth method states.
const (
	MethodActive  = "active"
	MethodPending = "pending_retirement"
	MethodRetired = "retired"
)

// Retirement schedule states.
const (
	RetirementPending    = "pending"
	RetirementCommitted  = "committed"
	RetirementCancelled  = "cancelled"
	RetirementRolledBack = "rolled_back"
)

// Replacement states.
const (
	ReplacementPending = "pending"
	ReplacementActive  = "active"
)

// RetirementConfig carries the planning window and the hard limits.
type RetirementConfig struct {
	MaxRetirementLead            time.Duration
	MaxMethodsPerAccount         int
	MaxReplacementsPerRetirement int
	MaxRetirementsPerAccount     int
}

// AuthMethod is one enrolled authentication method of an account.
type AuthMethod struct {
	AccountID  string
	MethodID   string
	Ref        string
	Kind       string
	State      string
	Generation int
}

// Retirement is one scheduled retirement of a single authentication method.
type Retirement struct {
	ID           string
	AccountID    string
	MethodID     string
	MethodRef    string
	State        string
	EffectiveAt  time.Time
	CreatedAt    time.Time
	CommittedAt  time.Time
	RolledBackAt time.Time
	CancelledAt  time.Time
}

// Replacement is one pending or active replacement method for a retirement.
type Replacement struct {
	ID          string
	AccountID   string
	MethodID    string
	Kind        string
	State       string
	EffectiveAt time.Time
	ActivatedAt time.Time
}

type methodRecord struct {
	AuthMethod
}

type retirementRecord struct {
	retirement Retirement
}

type replacementRecord struct {
	replacement  Replacement
	retirementID string
	ref          string
}

type accountState struct {
	id           string
	methods      []*methodRecord
	retirements  []*retirementRecord
	replacements []*replacementRecord
}

// AuthMethodRetirementGuard owns account authentication methods, retirement
// schedules and pending replacement methods.
type AuthMethodRetirementGuard struct {
	cfg RetirementConfig
	now time.Time
	mu  sync.RWMutex

	accounts           map[string]*accountState
	nextMethodRef      int
	nextRetirementID   int
	nextReplacementRef int
}

// NewAuthMethodRetirementGuard builds an empty guard with the given limits.
func NewAuthMethodRetirementGuard(cfg RetirementConfig) *AuthMethodRetirementGuard {
	return &AuthMethodRetirementGuard{
		cfg:                cfg,
		accounts:           make(map[string]*accountState),
		nextMethodRef:      1,
		nextRetirementID:   1,
		nextReplacementRef: 1,
	}
}

// Config returns the limits the guard was built with.
func (g *AuthMethodRetirementGuard) Config() RetirementConfig {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// SetNow moves the guard clock used for retirement planning.
func (g *AuthMethodRetirementGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// EnrollMethod adds one authentication method to an account.
func (g *AuthMethodRetirementGuard) EnrollMethod(accountID, methodID, kind string) (AuthMethod, error) {
	if strings.TrimSpace(accountID) == "" || strings.TrimSpace(methodID) == "" || strings.TrimSpace(kind) == "" {
		return AuthMethod{}, ErrInvalidMethod
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	ac := g.accounts[accountID]
	if ac != nil {
		for _, record := range ac.methods {
			if record.AuthMethod.MethodID == methodID && record.AuthMethod.State != MethodRetired {
				return AuthMethod{}, ErrMethodExists
			}
		}
		for _, record := range ac.replacements {
			if record.replacement.ID == methodID {
				return AuthMethod{}, ErrMethodExists
			}
		}
	}

	count := 0
	if ac != nil {
		count = nonRetiredMethodCount(ac)
	}
	if count >= g.cfg.MaxMethodsPerAccount {
		return AuthMethod{}, ErrMethodLimit
	}

	if ac == nil {
		ac = &accountState{id: accountID}
		g.accounts[accountID] = ac
	}

	generation := 1
	for _, record := range ac.methods {
		if record.AuthMethod.MethodID == methodID && record.AuthMethod.Generation >= generation {
			generation = record.AuthMethod.Generation + 1
		}
	}

	method := AuthMethod{
		AccountID:  accountID,
		MethodID:   methodID,
		Ref:        fmt.Sprintf("mref-%d", g.nextMethodRef),
		Kind:       kind,
		State:      MethodActive,
		Generation: generation,
	}
	g.nextMethodRef++
	ac.methods = append(ac.methods, &methodRecord{AuthMethod: method})
	return method, nil
}

// BeginRetirement schedules the retirement of one method at the given lead.
func (g *AuthMethodRetirementGuard) BeginRetirement(accountID, methodID string, lead time.Duration) (Retirement, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if lead <= 0 || lead > g.cfg.MaxRetirementLead {
		return Retirement{}, ErrInvalidLead
	}

	ac := g.accounts[accountID]
	method := latestMethod(ac, methodID)
	if method == nil {
		return Retirement{}, ErrMethodNotFound
	}
	if method.State == MethodRetired {
		return Retirement{}, ErrMethodRetired
	}
	if method.State == MethodPending {
		if pending := pendingRetirementForRef(ac, method.Ref); pending != nil {
			return pending.retirement, nil
		}
		return Retirement{}, ErrRetirementState
	}

	if len(ac.retirements) >= g.cfg.MaxRetirementsPerAccount {
		return Retirement{}, ErrRetirementLimit
	}

	effectiveAt := g.now.Add(lead)
	if !hasUsableMethodAt(ac, effectiveAt, method.Ref) {
		return Retirement{}, ErrLastMethod
	}

	retirement := Retirement{
		ID:          fmt.Sprintf("ret-%d", g.nextRetirementID),
		AccountID:   accountID,
		MethodID:    method.MethodID,
		MethodRef:   method.Ref,
		State:       RetirementPending,
		EffectiveAt: effectiveAt,
		CreatedAt:   g.now,
	}
	g.nextRetirementID++

	method.State = MethodPending
	ac.retirements = append(ac.retirements, &retirementRecord{retirement: retirement})
	return retirement, nil
}

// RegisterReplacement registers a pending replacement for a scheduled retirement.
func (g *AuthMethodRetirementGuard) RegisterReplacement(accountID, methodID, replacementID, kind string, effectiveAt time.Time) (Replacement, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ac := g.accounts[accountID]
	method := latestMethod(ac, methodID)
	if method == nil {
		return Replacement{}, ErrRetirementNotFound
	}
	if method.State == MethodRetired {
		return Replacement{}, ErrRetirementNotFound
	}
	retirement := pendingRetirementForRef(ac, method.Ref)
	if retirement == nil {
		return Replacement{}, ErrRetirementNotFound
	}

	if strings.TrimSpace(replacementID) == "" || strings.TrimSpace(kind) == "" {
		return Replacement{}, ErrInvalidReplacement
	}
	if effectiveAt.After(retirement.retirement.EffectiveAt) {
		return Replacement{}, ErrReplacementLate
	}

	for _, record := range ac.methods {
		if record.AuthMethod.MethodID == replacementID {
			return Replacement{}, ErrReplacementExists
		}
	}
	for _, record := range ac.replacements {
		if record.replacement.ID == replacementID {
			return Replacement{}, ErrReplacementExists
		}
	}

	count := 0
	for _, record := range ac.replacements {
		if record.retirementID == retirement.retirement.ID {
			count++
		}
	}
	if count >= g.cfg.MaxReplacementsPerRetirement {
		return Replacement{}, ErrReplacementLimit
	}

	replacement := Replacement{
		ID:          replacementID,
		AccountID:   accountID,
		MethodID:    methodID,
		Kind:        kind,
		State:       ReplacementPending,
		EffectiveAt: effectiveAt,
	}
	record := &replacementRecord{
		replacement:  replacement,
		retirementID: retirement.retirement.ID,
		ref:          fmt.Sprintf("rref-%d", g.nextReplacementRef),
	}
	g.nextReplacementRef++
	ac.replacements = append(ac.replacements, record)
	return replacement, nil
}

// ActivateReplacement promotes one replacement once its effective time passed.
func (g *AuthMethodRetirementGuard) ActivateReplacement(accountID, replacementID string) (Replacement, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ac := g.accounts[accountID]
	record := replacementByID(ac, replacementID)
	if record == nil {
		return Replacement{}, ErrReplacementNotFound
	}
	if g.now.Before(record.replacement.EffectiveAt) {
		return Replacement{}, ErrReplacementNotDue
	}
	if record.replacement.State == ReplacementActive {
		return record.replacement, nil
	}
	record.replacement.State = ReplacementActive
	record.replacement.ActivatedAt = g.now
	return record.replacement, nil
}

// CancelRetirement cancels a pending retirement and restores the method.
func (g *AuthMethodRetirementGuard) CancelRetirement(accountID, methodID string) (Retirement, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ac := g.accounts[accountID]
	method := latestMethod(ac, methodID)
	if method == nil {
		return Retirement{}, ErrRetirementNotFound
	}
	if method.State == MethodRetired {
		return Retirement{}, ErrMethodRetired
	}
	if method.State != MethodPending {
		return Retirement{}, ErrRetirementNotFound
	}

	retirement := pendingRetirementForRef(ac, method.Ref)
	if retirement == nil {
		return Retirement{}, ErrRetirementNotFound
	}

	retirement.retirement.State = RetirementCancelled
	retirement.retirement.CancelledAt = g.now
	method.State = MethodActive
	return retirement.retirement, nil
}

// VerifyRetirement re-checks the account at the effective time and either
// commits the retirement or rolls it back.
func (g *AuthMethodRetirementGuard) VerifyRetirement(accountID, methodID string) (Retirement, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ac := g.accounts[accountID]
	method := latestMethod(ac, methodID)
	if method == nil {
		return Retirement{}, ErrMethodNotFound
	}

	if method.State == MethodRetired {
		if retirement := latestRetirementForRef(ac, method.Ref); retirement != nil && retirement.retirement.State == RetirementCommitted {
			return retirement.retirement, nil
		}
		return Retirement{}, ErrRetirementState
	}

	retirement := pendingRetirementForRef(ac, method.Ref)
	if retirement == nil {
		// A rolled-back schedule is idempotent too: repeated verification sees
		// the same rollback result rather than pretending no schedule existed.
		if latest := latestRetirementForRef(ac, method.Ref); latest != nil && latest.retirement.State == RetirementRolledBack && method.State == MethodActive {
			return latest.retirement, ErrRetirementRolledBack
		}
		return Retirement{}, ErrRetirementNotFound
	}
	if g.now.Before(retirement.retirement.EffectiveAt) {
		return Retirement{}, ErrRetirementNotDue
	}

	if hasUsableMethodAt(ac, retirement.retirement.EffectiveAt, method.Ref) {
		method.State = MethodRetired
		retirement.retirement.State = RetirementCommitted
		retirement.retirement.CommittedAt = g.now
		return retirement.retirement, nil
	}

	method.State = MethodActive
	retirement.retirement.State = RetirementRolledBack
	retirement.retirement.RolledBackAt = g.now
	return retirement.retirement, ErrRetirementRolledBack
}

// ActiveMethods lists the authentication methods usable at the guard clock.
func (g *AuthMethodRetirementGuard) ActiveMethods(accountID string) []AuthMethod {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return methodsAt(g.accounts[accountID], g.now, "")
}

// MethodsAt lists the authentication methods usable at one instant.
func (g *AuthMethodRetirementGuard) MethodsAt(accountID string, at time.Time) []AuthMethod {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return methodsAt(g.accounts[accountID], at, "")
}

// RetirementOf returns the newest retirement schedule of one method.
func (g *AuthMethodRetirementGuard) RetirementOf(accountID, methodID string) (Retirement, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ac := g.accounts[accountID]
	if ac == nil {
		return Retirement{}, false
	}

	var latest *retirementRecord
	for _, record := range ac.retirements {
		if record.retirement.MethodID == methodID {
			latest = record
		}
	}
	if latest != nil {
		return latest.retirement, true
	}
	for _, record := range ac.retirements {
		if record.retirement.MethodRef == methodID {
			latest = record
		}
	}
	if latest != nil {
		return latest.retirement, true
	}
	return Retirement{}, false
}

// Retirements lists the retirement schedules of an account in creation order.
func (g *AuthMethodRetirementGuard) Retirements(accountID string) []Retirement {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ac := g.accounts[accountID]
	if ac == nil {
		return nil
	}
	out := make([]Retirement, 0, len(ac.retirements))
	for _, record := range ac.retirements {
		out = append(out, record.retirement)
	}
	return out
}

// MethodOf returns the newest enrolled generation of one method.
func (g *AuthMethodRetirementGuard) MethodOf(accountID, methodID string) (AuthMethod, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ac := g.accounts[accountID]
	if ac == nil {
		return AuthMethod{}, false
	}
	if method := latestMethod(ac, methodID); method != nil {
		return method.AuthMethod, true
	}
	// A method reference is an immutable identity, so old retired generations
	// remain addressable by their old reference for audit queries.
	for index := len(ac.methods) - 1; index >= 0; index-- {
		if ac.methods[index].AuthMethod.Ref == methodID {
			return ac.methods[index].AuthMethod, true
		}
	}
	return AuthMethod{}, false
}

// Replacements lists the registered replacement methods of an account.
func (g *AuthMethodRetirementGuard) Replacements(accountID string) []Replacement {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ac := g.accounts[accountID]
	if ac == nil {
		return nil
	}
	out := make([]Replacement, 0, len(ac.replacements))
	for _, record := range ac.replacements {
		out = append(out, record.replacement)
	}
	return out
}

// Snapshot exports methods, schedules, replacements and counters.
func (g *AuthMethodRetirementGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	accountIDs := make([]string, 0, len(g.accounts))
	for accountID := range g.accounts {
		accountIDs = append(accountIDs, accountID)
	}
	sort.Strings(accountIDs)

	envelope := snapshotEnvelope{
		Magic:              snapshotMagic,
		Version:            snapshotVersion,
		Config:             g.cfg,
		NextMethodRef:      g.nextMethodRef,
		NextRetirementID:   g.nextRetirementID,
		NextReplacementRef: g.nextReplacementRef,
		Accounts:           make([]snapshotAccount, 0, len(accountIDs)),
	}
	for _, accountID := range accountIDs {
		ac := g.accounts[accountID]
		account := snapshotAccount{
			AccountID:    ac.id,
			Methods:      make([]AuthMethod, 0, len(ac.methods)),
			Retirements:  make([]Retirement, 0, len(ac.retirements)),
			Replacements: make([]snapshotReplacement, 0, len(ac.replacements)),
		}
		for _, record := range ac.methods {
			account.Methods = append(account.Methods, record.AuthMethod)
		}
		for _, record := range ac.retirements {
			account.Retirements = append(account.Retirements, record.retirement)
		}
		for _, record := range ac.replacements {
			account.Replacements = append(account.Replacements, snapshotReplacement{
				ID:           record.replacement.ID,
				AccountID:    record.replacement.AccountID,
				MethodID:     record.replacement.MethodID,
				Kind:         record.replacement.Kind,
				State:        record.replacement.State,
				EffectiveAt:  record.replacement.EffectiveAt,
				ActivatedAt:  record.replacement.ActivatedAt,
				RetirementID: record.retirementID,
				Ref:          record.ref,
			})
		}
		envelope.Accounts = append(envelope.Accounts, account)
	}
	return json.Marshal(envelope)
}

// Restore validates and loads a snapshot atomically.
func (g *AuthMethodRetirementGuard) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	accounts, err := accountsFromSnapshot(envelope)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	g.cfg = envelope.Config
	g.accounts = accounts
	g.nextMethodRef = envelope.NextMethodRef
	g.nextRetirementID = envelope.NextRetirementID
	g.nextReplacementRef = envelope.NextReplacementRef
	g.mu.Unlock()
	return nil
}

const (
	snapshotMagic   = "gsb.batch57.auth-method-retirement"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic              string            `json:"magic"`
	Version            int               `json:"version"`
	Config             RetirementConfig  `json:"config"`
	NextMethodRef      int               `json:"next_method_ref"`
	NextRetirementID   int               `json:"next_retirement_id"`
	NextReplacementRef int               `json:"next_replacement_ref"`
	Accounts           []snapshotAccount `json:"accounts"`
}

type snapshotAccount struct {
	AccountID    string                `json:"account_id"`
	Methods      []AuthMethod          `json:"methods"`
	Retirements  []Retirement          `json:"retirements"`
	Replacements []snapshotReplacement `json:"replacements"`
}

type snapshotReplacement struct {
	ID           string    `json:"id"`
	AccountID    string    `json:"account_id"`
	MethodID     string    `json:"method_id"`
	Kind         string    `json:"kind"`
	State        string    `json:"state"`
	EffectiveAt  time.Time `json:"effective_at"`
	ActivatedAt  time.Time `json:"activated_at"`
	RetirementID string    `json:"retirement_id"`
	Ref          string    `json:"ref"`
}

func latestMethod(ac *accountState, methodID string) *methodRecord {
	if ac == nil {
		return nil
	}
	for index := len(ac.methods) - 1; index >= 0; index-- {
		if ac.methods[index].AuthMethod.MethodID == methodID {
			return ac.methods[index]
		}
	}
	// Method references are immutable identities. This keeps old generations
	// addressable by their original reference for audit-oriented lookups.
	for index := len(ac.methods) - 1; index >= 0; index-- {
		if ac.methods[index].AuthMethod.Ref == methodID {
			return ac.methods[index]
		}
	}
	return nil
}

func pendingRetirementForRef(ac *accountState, methodRef string) *retirementRecord {
	if ac == nil {
		return nil
	}
	for index := len(ac.retirements) - 1; index >= 0; index-- {
		record := ac.retirements[index]
		if record.retirement.MethodRef == methodRef && record.retirement.State == RetirementPending {
			return record
		}
	}
	return nil
}

func latestRetirementForRef(ac *accountState, methodRef string) *retirementRecord {
	if ac == nil {
		return nil
	}
	var latest *retirementRecord
	for _, record := range ac.retirements {
		if record.retirement.MethodRef == methodRef {
			latest = record
		}
	}
	return latest
}

func replacementByID(ac *accountState, replacementID string) *replacementRecord {
	if ac == nil {
		return nil
	}
	for _, record := range ac.replacements {
		if record.replacement.ID == replacementID {
			return record
		}
	}
	return nil
}

func nonRetiredMethodCount(ac *accountState) int {
	count := 0
	for _, record := range ac.methods {
		if record.AuthMethod.State != MethodRetired {
			count++
		}
	}
	return count
}

func hasUsableMethodAt(ac *accountState, at time.Time, excludeRef string) bool {
	return len(methodsAt(ac, at, excludeRef)) > 0
}

func methodsAt(ac *accountState, at time.Time, excludeRef string) []AuthMethod {
	if ac == nil {
		return nil
	}

	out := make([]AuthMethod, 0, len(ac.methods)+len(ac.replacements))
	for _, record := range ac.methods {
		method := record.AuthMethod
		if method.Ref == excludeRef {
			continue
		}
		switch method.State {
		case MethodActive:
			out = append(out, method)
		case MethodPending:
			retirement := pendingRetirementForRef(ac, method.Ref)
			if retirement == nil {
				continue
			}
			if at.Before(retirement.retirement.EffectiveAt) {
				out = append(out, method)
			}
		}
	}

	for _, record := range ac.replacements {
		if at.Before(record.replacement.EffectiveAt) {
			continue
		}
		out = append(out, AuthMethod{
			AccountID:  record.replacement.AccountID,
			MethodID:   record.replacement.ID,
			Ref:        record.ref,
			Kind:       record.replacement.Kind,
			State:      MethodActive,
			Generation: 1,
		})
	}

	sort.Slice(out, func(left, right int) bool {
		if out[left].MethodID != out[right].MethodID {
			return out[left].MethodID < out[right].MethodID
		}
		if out[left].Ref != out[right].Ref {
			return out[left].Ref < out[right].Ref
		}
		return out[left].Kind < out[right].Kind
	})
	return out
}

func accountsFromSnapshot(envelope snapshotEnvelope) (map[string]*accountState, error) {
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if envelope.NextMethodRef < 0 || envelope.NextRetirementID < 0 || envelope.NextReplacementRef < 0 {
		return nil, ErrBadSnapshot
	}

	accounts := make(map[string]*accountState, len(envelope.Accounts))
	for _, account := range envelope.Accounts {
		if strings.TrimSpace(account.AccountID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := accounts[account.AccountID]; exists {
			return nil, ErrBadSnapshot
		}
		ac := &accountState{id: account.AccountID}
		methodRefs := make(map[string]*methodRecord)
		methodKeys := make(map[string]bool)
		nonRetiredIDs := make(map[string]bool)
		allMethodIDs := make(map[string]bool)

		for _, method := range account.Methods {
			if method.AccountID != account.AccountID ||
				strings.TrimSpace(method.MethodID) == "" ||
				strings.TrimSpace(method.Kind) == "" ||
				method.Ref == "" ||
				method.Generation <= 0 {
				return nil, ErrBadSnapshot
			}
			switch method.State {
			case MethodActive, MethodPending, MethodRetired:
			default:
				return nil, ErrBadSnapshot
			}
			if _, exists := methodRefs[method.Ref]; exists {
				return nil, ErrBadSnapshot
			}
			key := fmt.Sprintf("%s\x00%d", method.MethodID, method.Generation)
			if methodKeys[key] {
				return nil, ErrBadSnapshot
			}
			if method.State != MethodRetired {
				if nonRetiredIDs[method.MethodID] {
					return nil, ErrBadSnapshot
				}
				nonRetiredIDs[method.MethodID] = true
			}
			methodKeys[key] = true
			allMethodIDs[method.MethodID] = true
			record := &methodRecord{AuthMethod: method}
			ac.methods = append(ac.methods, record)
			methodRefs[method.Ref] = record
		}

		retirementIDs := make(map[string]*retirementRecord)
		pendingByRef := make(map[string]int)
		latestByRef := make(map[string]*retirementRecord)
		for _, retirement := range account.Retirements {
			if retirement.AccountID != account.AccountID ||
				retirement.ID == "" ||
				retirement.MethodID == "" ||
				retirement.MethodRef == "" {
				return nil, ErrBadSnapshot
			}
			switch retirement.State {
			case RetirementPending, RetirementCommitted, RetirementCancelled, RetirementRolledBack:
			default:
				return nil, ErrBadSnapshot
			}
			method := methodRefs[retirement.MethodRef]
			if method == nil || method.AuthMethod.MethodID != retirement.MethodID {
				return nil, ErrBadSnapshot
			}
			if _, exists := retirementIDs[retirement.ID]; exists {
				return nil, ErrBadSnapshot
			}
			record := &retirementRecord{retirement: retirement}
			ac.retirements = append(ac.retirements, record)
			retirementIDs[retirement.ID] = record
			latestByRef[retirement.MethodRef] = record
			if retirement.State == RetirementPending {
				pendingByRef[retirement.MethodRef]++
			}
		}
		for methodRef, method := range methodRefs {
			if pendingByRef[methodRef] > 1 {
				return nil, ErrBadSnapshot
			}
			latest := latestByRef[methodRef]
			switch method.AuthMethod.State {
			case MethodPending:
				if latest == nil || latest.retirement.State != RetirementPending {
					return nil, ErrBadSnapshot
				}
			case MethodRetired:
				if latest == nil || latest.retirement.State != RetirementCommitted {
					return nil, ErrBadSnapshot
				}
			case MethodActive:
				if latest != nil &&
					(latest.retirement.State == RetirementPending || latest.retirement.State == RetirementCommitted) {
					return nil, ErrBadSnapshot
				}
			}
		}

		replacementIDs := make(map[string]bool)
		replacementRefs := make(map[string]bool)
		for _, replacement := range account.Replacements {
			if replacement.AccountID != account.AccountID ||
				strings.TrimSpace(replacement.ID) == "" ||
				strings.TrimSpace(replacement.Kind) == "" ||
				replacement.MethodID == "" ||
				replacement.RetirementID == "" ||
				replacement.Ref == "" {
				return nil, ErrBadSnapshot
			}
			retirement := retirementIDs[replacement.RetirementID]
			if retirement == nil || retirement.retirement.MethodID != replacement.MethodID {
				return nil, ErrBadSnapshot
			}
			if replacementIDs[replacement.ID] || allMethodIDs[replacement.ID] {
				return nil, ErrBadSnapshot
			}
			if replacementRefs[replacement.Ref] || methodRefs[replacement.Ref] != nil {
				return nil, ErrBadSnapshot
			}
			if replacement.EffectiveAt.After(retirement.retirement.EffectiveAt) {
				return nil, ErrBadSnapshot
			}
			switch replacement.State {
			case ReplacementPending:
				if !replacement.ActivatedAt.IsZero() {
					return nil, ErrBadSnapshot
				}
			case ReplacementActive:
				if replacement.ActivatedAt.IsZero() || replacement.ActivatedAt.Before(replacement.EffectiveAt) {
					return nil, ErrBadSnapshot
				}
			default:
				return nil, ErrBadSnapshot
			}
			replacementIDs[replacement.ID] = true
			replacementRefs[replacement.Ref] = true
			ac.replacements = append(ac.replacements, &replacementRecord{
				replacement: Replacement{
					ID:          replacement.ID,
					AccountID:   replacement.AccountID,
					MethodID:    replacement.MethodID,
					Kind:        replacement.Kind,
					State:       replacement.State,
					EffectiveAt: replacement.EffectiveAt,
					ActivatedAt: replacement.ActivatedAt,
				},
				retirementID: replacement.RetirementID,
				ref:          replacement.Ref,
			})
		}

		accounts[account.AccountID] = ac
	}
	return accounts, nil
}
