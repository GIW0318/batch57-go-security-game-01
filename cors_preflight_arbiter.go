package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidOrigin  = errors.New("invalid origin")
	ErrOriginExists   = errors.New("origin already registered")
	ErrOriginNotFound = errors.New("origin not registered")
	ErrOriginLimit    = errors.New("origin limit reached")
	ErrMaxAgeRange    = errors.New("max age out of range")
	ErrInvalidMethod  = errors.New("invalid method")
	ErrMethodBudget   = errors.New("method budget reached")
	ErrInvalidHeader  = errors.New("invalid header name")
	ErrHeaderBudget   = errors.New("header budget reached")
	ErrInvalidRequest = errors.New("invalid preflight request")
	ErrBadSnapshot    = errors.New("malformed preflight snapshot")
)

// Preflight verdicts.
const (
	VerdictAllow                   = "allow"
	VerdictAllowWithoutCredentials = "allow_without_credentials"
	VerdictDeny                    = "deny"
)

// Decision reason codes.
const (
	ReasonOK                  = "ok"
	ReasonCacheHit            = "cache_hit"
	ReasonOriginNotRegistered = "origin_not_registered"
	ReasonMethodNotAllowed    = "method_not_allowed"
	ReasonHeaderNotAllowed    = "header_not_allowed"
	ReasonWildcardCredentials = "wildcard_with_credentials"
	ReasonCredentialsStripped = "credentials_stripped"
)

// ArbiterConfig fixes the limits of the preflight module.
type ArbiterConfig struct {
	MaxOrigins          int
	MaxMethodsPerOrigin int
	MaxHeadersPerOrigin int
	MaxCacheEntries     int
	MaxAgeCap           int64
}

// OriginRule is the registered preflight policy of one origin.
type OriginRule struct {
	Origin            string
	Wildcard          bool
	MaxAge            int64
	CredentialAllowed bool
	Methods           []string
	HeaderNames       []string
}

// PreflightRequest is one cross-origin preflight question.
type PreflightRequest struct {
	Origin         string
	Method         string
	HeaderNames    []string
	CredentialMode bool
}

// PreflightDecision is the answer of one preflight evaluation.
type PreflightDecision struct {
	Verdict           string
	ReasonCode        string
	MatchedRule       string
	EffectiveHeaders  []string
	DisallowedHeaders []string
	MaxAge            int64
	CacheKey          string
	Cached            bool
}

// CorsPreflightArbiter owns origin rules and the preflight decision cache.
type CorsPreflightArbiter struct {
	cfg ArbiterConfig
	mu  sync.Mutex
}

// NewCorsPreflightArbiter builds an empty module with the given limits.
func NewCorsPreflightArbiter(cfg ArbiterConfig) *CorsPreflightArbiter {
	return &CorsPreflightArbiter{cfg: cfg}
}

// Config returns the limits the module was built with.
func (a *CorsPreflightArbiter) Config() ArbiterConfig {
	return ArbiterConfig{}
}

// Advance moves the module clock forward and returns the new value.
func (a *CorsPreflightArbiter) Advance(seconds int64) int64 {
	return 0
}

// RegisterOrigin adds one exact origin or the single wildcard origin.
func (a *CorsPreflightArbiter) RegisterOrigin(origin string, wildcard bool) error {
	return errNotImplemented
}

// DeclareMaxAge sets the declared cache lifetime of one origin.
func (a *CorsPreflightArbiter) DeclareMaxAge(origin string, seconds int64) error {
	return errNotImplemented
}

// SetCredentialAllowed declares whether one origin accepts credentials.
func (a *CorsPreflightArbiter) SetCredentialAllowed(origin string, allowed bool) error {
	return errNotImplemented
}

// AllowMethods replaces the allowed method set of one origin.
func (a *CorsPreflightArbiter) AllowMethods(origin string, methods []string) error {
	return errNotImplemented
}

// AllowHeaders replaces the allowed request header set of one origin.
func (a *CorsPreflightArbiter) AllowHeaders(origin string, names []string) error {
	return errNotImplemented
}

// Evaluate computes or reuses the preflight decision for one request.
func (a *CorsPreflightArbiter) Evaluate(req PreflightRequest) (PreflightDecision, error) {
	return PreflightDecision{}, errNotImplemented
}

// Lookup returns a cached decision without evaluating one.
func (a *CorsPreflightArbiter) Lookup(req PreflightRequest) (PreflightDecision, bool) {
	return PreflightDecision{}, false
}

// AdmitsSimple answers an origin and credential question for a non-preflight
// simple request without reading or writing the cache.
func (a *CorsPreflightArbiter) AdmitsSimple(origin string, credentialMode bool) (PreflightDecision, error) {
	return PreflightDecision{}, errNotImplemented
}

// PurgeExpired removes cached decisions whose lifetime has elapsed.
func (a *CorsPreflightArbiter) PurgeExpired() int {
	return 0
}

// CacheEntries returns the number of live cache entries.
func (a *CorsPreflightArbiter) CacheEntries() int {
	return 0
}

// OriginPolicy returns a copy of one origin rule.
func (a *CorsPreflightArbiter) OriginPolicy(origin string) (OriginRule, bool) {
	return OriginRule{}, false
}

// Snapshot exports origin rules, cache entries and the module clock.
func (a *CorsPreflightArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot as a whole.
func (a *CorsPreflightArbiter) Restore(data []byte) error {
	return errNotImplemented
}
