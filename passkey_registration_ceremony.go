package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Error codes returned by the passkey registration ceremony module.
var (
	ErrInvalidCeremony   = errors.New("invalid registration ceremony")
	ErrInvalidCredential = errors.New("invalid credential")
	ErrCeremonyNotFound  = errors.New("registration ceremony not found")
	ErrCeremonyExpired   = errors.New("registration ceremony expired")
	ErrCeremonyState     = errors.New("registration ceremony state conflict")
	ErrCredentialExists  = errors.New("credential already registered")
	ErrChallengeUsed     = errors.New("registration challenge already used")
	ErrHandleConflict    = errors.New("user handle conflict")
	ErrPendingLimit      = errors.New("pending ceremony limit reached")
	ErrTenantLimit       = errors.New("tenant credential limit reached")
	ErrBadSnapshot       = errors.New("malformed ceremony snapshot")
)

// Ceremony states.
const (
	CeremonyPending    = "pending"
	CeremonyRegistered = "registered"
	CeremonyCancelled  = "cancelled"
	CeremonyExpired    = "expired"
)

// CeremonyConfig carries the hard limits of the module.
type CeremonyConfig struct {
	MaxPendingPerUser       int
	MaxCredentialsPerTenant int
	CeremonyTTL             int
}

// Ceremony is one registration ceremony from challenge issue to credential write.
type Ceremony struct {
	ID             string
	UserID         string
	TenantID       string
	BrowserContext string
	IssuedTick     int
	ExpiresTick    int
	State          string
	CredentialID   string
}

// Credential is one registered passkey credential.
type Credential struct {
	CredentialID   string
	UserID         string
	TenantID       string
	UserHandle     string
	CeremonyID     string
	RegisteredTick int
}

// PasskeyRegistrationCeremony owns ceremonies, the credential index and handles.
type PasskeyRegistrationCeremony struct {
	cfg CeremonyConfig
	mu  sync.Mutex
}

// NewPasskeyRegistrationCeremony builds an empty module with the given limits.
func NewPasskeyRegistrationCeremony(cfg CeremonyConfig) *PasskeyRegistrationCeremony {
	return &PasskeyRegistrationCeremony{cfg: cfg}
}

// Config returns the limits the module was built with.
func (c *PasskeyRegistrationCeremony) Config() CeremonyConfig {
	return c.cfg
}

// SetTick moves the module clock used for expiry checks.
func (c *PasskeyRegistrationCeremony) SetTick(tick int) {}

// Tick returns the current module tick.
func (c *PasskeyRegistrationCeremony) Tick() int {
	return 0
}

// BeginRegistration issues one challenge bound to user, tenant and browser context.
func (c *PasskeyRegistrationCeremony) BeginRegistration(userID, tenantID, browserContext string) (Ceremony, error) {
	return Ceremony{}, errNotImplemented
}

// SubmitRegistration applies one registration result to a ceremony.
func (c *PasskeyRegistrationCeremony) SubmitRegistration(ceremonyID, credentialID, userHandle string) (Credential, error) {
	return Credential{}, errNotImplemented
}

// CancelCeremony retires one pending ceremony.
func (c *PasskeyRegistrationCeremony) CancelCeremony(ceremonyID string) (Ceremony, error) {
	return Ceremony{}, errNotImplemented
}

// SweepExpired moves every lapsed pending ceremony to the expired state.
func (c *PasskeyRegistrationCeremony) SweepExpired() int {
	return 0
}

// LookupHandle finds the credential that owns one user handle.
func (c *PasskeyRegistrationCeremony) LookupHandle(userHandle string) (Credential, bool) {
	return Credential{}, false
}

// LookupCredential finds one credential by identifier.
func (c *PasskeyRegistrationCeremony) LookupCredential(credentialID string) (Credential, bool) {
	return Credential{}, false
}

// UserCredentials lists the credentials of one user sorted by credential id.
func (c *PasskeyRegistrationCeremony) UserCredentials(userID string) []Credential {
	return nil
}

// CeremonyStateOf returns one ceremony record.
func (c *PasskeyRegistrationCeremony) CeremonyStateOf(ceremonyID string) (Ceremony, bool) {
	return Ceremony{}, false
}

// Exclusions lists every credential id that a new registration must not reuse.
func (c *PasskeyRegistrationCeremony) Exclusions(ceremonyID string) ([]string, error) {
	return nil, errNotImplemented
}

// Snapshot exports ceremonies, the credential index and handle ownership.
func (c *PasskeyRegistrationCeremony) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (c *PasskeyRegistrationCeremony) Restore(data []byte) error {
	return errNotImplemented
}
