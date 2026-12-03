package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// AuthMethodRetirementGuard owns account authentication methods, retirement
// schedules and pending replacement methods.
type AuthMethodRetirementGuard struct {
	cfg RetirementConfig
	now time.Time
	mu  sync.Mutex
}

// NewAuthMethodRetirementGuard builds an empty guard with the given limits.
func NewAuthMethodRetirementGuard(cfg RetirementConfig) *AuthMethodRetirementGuard {
	return &AuthMethodRetirementGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *AuthMethodRetirementGuard) Config() RetirementConfig {
	return g.cfg
}

// SetNow moves the guard clock used for retirement planning.
func (g *AuthMethodRetirementGuard) SetNow(now time.Time) {
	g.now = now
}

// EnrollMethod adds one authentication method to an account.
func (g *AuthMethodRetirementGuard) EnrollMethod(accountID, methodID, kind string) (AuthMethod, error) {
	return AuthMethod{}, errNotImplemented
}

// BeginRetirement schedules the retirement of one method at the given lead.
func (g *AuthMethodRetirementGuard) BeginRetirement(accountID, methodID string, lead time.Duration) (Retirement, error) {
	return Retirement{}, errNotImplemented
}

// RegisterReplacement registers a pending replacement for a scheduled retirement.
func (g *AuthMethodRetirementGuard) RegisterReplacement(accountID, methodID, replacementID, kind string, effectiveAt time.Time) (Replacement, error) {
	return Replacement{}, errNotImplemented
}

// ActivateReplacement promotes one replacement once its effective time passed.
func (g *AuthMethodRetirementGuard) ActivateReplacement(accountID, replacementID string) (Replacement, error) {
	return Replacement{}, errNotImplemented
}

// CancelRetirement cancels a pending retirement and restores the method.
func (g *AuthMethodRetirementGuard) CancelRetirement(accountID, methodID string) (Retirement, error) {
	return Retirement{}, errNotImplemented
}

// VerifyRetirement re-checks the account at the effective time and either
// commits the retirement or rolls it back.
func (g *AuthMethodRetirementGuard) VerifyRetirement(accountID, methodID string) (Retirement, error) {
	return Retirement{}, errNotImplemented
}

// ActiveMethods lists the authentication methods usable at the guard clock.
func (g *AuthMethodRetirementGuard) ActiveMethods(accountID string) []AuthMethod {
	return nil
}

// MethodsAt lists the authentication methods usable at one instant.
func (g *AuthMethodRetirementGuard) MethodsAt(accountID string, at time.Time) []AuthMethod {
	return nil
}

// RetirementOf returns the newest retirement schedule of one method.
func (g *AuthMethodRetirementGuard) RetirementOf(accountID, methodID string) (Retirement, bool) {
	return Retirement{}, false
}

// Retirements lists the retirement schedules of an account in creation order.
func (g *AuthMethodRetirementGuard) Retirements(accountID string) []Retirement {
	return nil
}

// MethodOf returns the newest enrolled generation of one method.
func (g *AuthMethodRetirementGuard) MethodOf(accountID, methodID string) (AuthMethod, bool) {
	return AuthMethod{}, false
}

// Replacements lists the registered replacement methods of an account.
func (g *AuthMethodRetirementGuard) Replacements(accountID string) []Replacement {
	return nil
}

// Snapshot exports methods, schedules, replacements and counters.
func (g *AuthMethodRetirementGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates and loads a snapshot atomically.
func (g *AuthMethodRetirementGuard) Restore(data []byte) error {
	return errNotImplemented
}
