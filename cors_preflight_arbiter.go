package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

const snapshotVersion = 1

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

type cacheEntry struct {
	key           string
	requestOrigin string
	ruleOrigin    string
	decision      PreflightDecision
	usedTick      int64
	expiresAt     int64
	seq           uint64
}

type normalizedRequest struct {
	origin     string
	method     string
	headers    []string
	credential bool
}

type snapshotPayload struct {
	Version int             `json:"version"`
	Tick    int64           `json:"tick"`
	NextSeq uint64          `json:"next_seq"`
	Rules   []OriginRule    `json:"rules"`
	Cache   []snapshotEntry `json:"cache"`
}

type snapshotEntry struct {
	Key           string            `json:"key"`
	RequestOrigin string            `json:"request_origin"`
	RuleOrigin    string            `json:"rule_origin"`
	Decision      PreflightDecision `json:"decision"`
	UsedTick      int64             `json:"used_tick"`
	ExpiresAt     int64             `json:"expires_at"`
	Seq           uint64            `json:"seq"`
}

// CorsPreflightArbiter owns origin rules and the preflight decision cache.
type CorsPreflightArbiter struct {
	cfg ArbiterConfig
	mu  sync.Mutex

	tick    int64
	nextSeq uint64
	origins map[string]OriginRule
	cache   map[string]*cacheEntry
}

// NewCorsPreflightArbiter builds an empty module with the given limits.
func NewCorsPreflightArbiter(cfg ArbiterConfig) *CorsPreflightArbiter {
	return &CorsPreflightArbiter{
		cfg:     cfg,
		origins: make(map[string]OriginRule),
		cache:   make(map[string]*cacheEntry),
	}
}

// Config returns the limits the module was built with.
func (a *CorsPreflightArbiter) Config() ArbiterConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Advance moves the module clock forward and returns the new value.
func (a *CorsPreflightArbiter) Advance(seconds int64) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if seconds > 0 {
		a.tick += seconds
	}
	return a.tick
}

// RegisterOrigin adds one exact origin or the single wildcard origin.
func (a *CorsPreflightArbiter) RegisterOrigin(origin string, wildcard bool) error {
	trimmed := strings.TrimSpace(origin)
	if wildcard {
		if trimmed != "*" {
			return ErrInvalidOrigin
		}
	} else if trimmed == "" || trimmed == "*" {
		return ErrInvalidOrigin
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()

	if _, exists := a.origins[trimmed]; exists {
		return ErrOriginExists
	}
	if len(a.origins) >= a.cfg.MaxOrigins {
		return ErrOriginLimit
	}

	a.origins[trimmed] = OriginRule{Origin: trimmed, Wildcard: wildcard}
	if wildcard {
		a.clearCacheLocked(func(e *cacheEntry) bool {
			return e.ruleOrigin == "*" || e.requestOrigin == "*"
		})
	} else {
		a.clearCacheLocked(func(e *cacheEntry) bool {
			return e.ruleOrigin == trimmed || e.requestOrigin == trimmed
		})
	}
	return nil
}

// DeclareMaxAge sets the declared cache lifetime of one origin.
func (a *CorsPreflightArbiter) DeclareMaxAge(origin string, seconds int64) error {
	key := strings.TrimSpace(origin)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()
	rule, ok := a.origins[key]
	if !ok {
		return ErrOriginNotFound
	}
	if seconds <= 0 {
		return ErrMaxAgeRange
	}
	rule.MaxAge = seconds
	a.origins[key] = rule
	a.clearCacheForRuleLocked(key)
	return nil
}

// SetCredentialAllowed declares whether one origin accepts credentials.
func (a *CorsPreflightArbiter) SetCredentialAllowed(origin string, allowed bool) error {
	key := strings.TrimSpace(origin)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()
	rule, ok := a.origins[key]
	if !ok {
		return ErrOriginNotFound
	}
	rule.CredentialAllowed = allowed
	a.origins[key] = rule
	a.clearCacheForRuleLocked(key)
	return nil
}

// AllowMethods replaces the allowed method set of one origin.
func (a *CorsPreflightArbiter) AllowMethods(origin string, methods []string) error {
	key := strings.TrimSpace(origin)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()
	rule, ok := a.origins[key]
	if !ok {
		return ErrOriginNotFound
	}

	normalized := make([]string, 0, len(methods))
	seen := make(map[string]struct{}, len(methods))
	for _, method := range methods {
		name := strings.ToUpper(strings.TrimSpace(method))
		if name == "" {
			return ErrInvalidMethod
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		normalized = append(normalized, name)
	}
	if len(normalized) > a.cfg.MaxMethodsPerOrigin {
		return ErrMethodBudget
	}
	rule.Methods = cloneStrings(normalized)
	a.origins[key] = rule
	a.clearCacheForRuleLocked(key)
	return nil
}

// AllowHeaders replaces the allowed request header set of one origin.
func (a *CorsPreflightArbiter) AllowHeaders(origin string, names []string) error {
	key := strings.TrimSpace(origin)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()
	rule, ok := a.origins[key]
	if !ok {
		return ErrOriginNotFound
	}

	normalized := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, header := range names {
		name := strings.ToLower(strings.TrimSpace(header))
		if name == "" {
			return ErrInvalidHeader
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		normalized = append(normalized, name)
	}
	if len(normalized) > a.cfg.MaxHeadersPerOrigin {
		return ErrHeaderBudget
	}
	rule.HeaderNames = cloneStrings(normalized)
	a.origins[key] = rule
	a.clearCacheForRuleLocked(key)
	return nil
}

// Evaluate computes or reuses the preflight decision for one request.
func (a *CorsPreflightArbiter) Evaluate(req PreflightRequest) (PreflightDecision, error) {
	norm, err := normalizePreflightRequest(req)
	if err != nil {
		return PreflightDecision{}, err
	}
	cacheKey := buildCacheKey(norm.origin, norm.method, norm.headers, norm.credential)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()

	now := a.tick

	if entry, ok := a.cache[cacheKey]; ok && now < entry.expiresAt {
		entry.usedTick = now
		decision := cloneDecision(entry.decision)
		decision.Cached = true
		return decision, nil
	}

	decision, ruleOrigin := a.decideLocked(norm, cacheKey)
	if decision.Verdict == VerdictAllow || decision.Verdict == VerdictAllowWithoutCredentials {
		a.storeLocked(norm, ruleOrigin, decision, now)
	}
	return cloneDecision(decision), nil
}

// Lookup returns a cached decision without evaluating one.
func (a *CorsPreflightArbiter) Lookup(req PreflightRequest) (PreflightDecision, bool) {
	norm, err := normalizePreflightRequest(req)
	if err != nil {
		return PreflightDecision{}, false
	}
	cacheKey := buildCacheKey(norm.origin, norm.method, norm.headers, norm.credential)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()

	entry, ok := a.cache[cacheKey]
	if !ok || a.tick >= entry.expiresAt {
		return PreflightDecision{}, false
	}
	entry.usedTick = a.tick
	decision := cloneDecision(entry.decision)
	decision.Cached = true
	return decision, true
}

// AdmitsSimple answers an origin and credential question for a non-preflight
// simple request without reading or writing the cache.
func (a *CorsPreflightArbiter) AdmitsSimple(origin string, credentialMode bool) (PreflightDecision, error) {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" {
		return PreflightDecision{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()

	rule, ruleOrigin, ok := a.findRuleLocked(trimmed)
	if !ok {
		return PreflightDecision{
			Verdict:    VerdictDeny,
			ReasonCode: ReasonOriginNotRegistered,
		}, nil
	}

	decision := PreflightDecision{MatchedRule: "origin:" + ruleOrigin}
	if rule.Wildcard && credentialMode {
		decision.Verdict = VerdictDeny
		decision.ReasonCode = ReasonWildcardCredentials
		return decision, nil
	}
	if !rule.Wildcard && credentialMode && !rule.CredentialAllowed {
		decision.Verdict = VerdictAllowWithoutCredentials
		decision.ReasonCode = ReasonCredentialsStripped
		return decision, nil
	}
	decision.Verdict = VerdictAllow
	decision.ReasonCode = ReasonOK
	return decision, nil
}

// PurgeExpired removes cached decisions whose lifetime has elapsed.
func (a *CorsPreflightArbiter) PurgeExpired() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()
	return a.purgeExpiredLocked(a.tick)
}

// CacheEntries returns the number of live cache entries.
func (a *CorsPreflightArbiter) CacheEntries() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()
	return a.liveEntriesLocked(a.tick)
}

// OriginPolicy returns a copy of one origin rule.
func (a *CorsPreflightArbiter) OriginPolicy(origin string) (OriginRule, bool) {
	key := strings.TrimSpace(origin)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()
	rule, ok := a.origins[key]
	if !ok {
		return OriginRule{}, false
	}
	return cloneRule(rule), true
}

// Snapshot exports origin rules, cache entries and the module clock.
func (a *CorsPreflightArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.initLocked()

	payload := snapshotPayload{
		Version: snapshotVersion,
		Tick:    a.tick,
		NextSeq: a.nextSeq,
		Rules:   make([]OriginRule, 0, len(a.origins)),
		Cache:   make([]snapshotEntry, 0, len(a.cache)),
	}
	for _, rule := range a.origins {
		payload.Rules = append(payload.Rules, cloneRule(rule))
	}
	sort.Slice(payload.Rules, func(i, j int) bool {
		return payload.Rules[i].Origin < payload.Rules[j].Origin
	})
	for _, entry := range a.cache {
		if a.tick >= entry.expiresAt {
			continue
		}
		payload.Cache = append(payload.Cache, snapshotEntry{
			Key:           entry.key,
			RequestOrigin: entry.requestOrigin,
			RuleOrigin:    entry.ruleOrigin,
			Decision:      cloneDecision(entry.decision),
			UsedTick:      entry.usedTick,
			ExpiresAt:     entry.expiresAt,
			Seq:           entry.seq,
		})
	}
	sort.Slice(payload.Cache, func(i, j int) bool {
		return payload.Cache[i].Key < payload.Cache[j].Key
	})
	return json.Marshal(payload)
}

// Restore replaces the module state from a snapshot as a whole.
func (a *CorsPreflightArbiter) Restore(data []byte) error {
	var payload snapshotPayload
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion || payload.Tick < 0 {
		return ErrBadSnapshot
	}

	restoredOrigins := make(map[string]OriginRule, len(payload.Rules))
	for _, rule := range payload.Rules {
		if !validRule(rule, a.cfg) {
			return ErrBadSnapshot
		}
		if _, exists := restoredOrigins[rule.Origin]; exists {
			return ErrBadSnapshot
		}
		restoredOrigins[rule.Origin] = cloneRule(rule)
	}
	if len(restoredOrigins) > a.cfg.MaxOrigins {
		return ErrBadSnapshot
	}

	restoredCache := make(map[string]*cacheEntry, len(payload.Cache))
	var maxSeq uint64
	for _, entry := range payload.Cache {
		if entry.Key == "" || entry.RequestOrigin == "" || entry.RuleOrigin == "" {
			return ErrBadSnapshot
		}
		if entry.Decision.CacheKey != entry.Key {
			return ErrBadSnapshot
		}
		if entry.Decision.Verdict != VerdictAllow && entry.Decision.Verdict != VerdictAllowWithoutCredentials {
			return ErrBadSnapshot
		}
		if _, ok := restoredOrigins[entry.RuleOrigin]; !ok {
			return ErrBadSnapshot
		}
		if entry.Seq == 0 {
			return ErrBadSnapshot
		}
		if _, exists := restoredCache[entry.Key]; exists {
			return ErrBadSnapshot
		}
		if entry.Seq > maxSeq {
			maxSeq = entry.Seq
		}
		restoredCache[entry.Key] = &cacheEntry{
			key:           entry.Key,
			requestOrigin: entry.RequestOrigin,
			ruleOrigin:    entry.RuleOrigin,
			decision:      cloneDecision(entry.Decision),
			usedTick:      entry.UsedTick,
			expiresAt:     entry.ExpiresAt,
			seq:           entry.Seq,
		}
	}
	if len(restoredCache) > a.cfg.MaxCacheEntries {
		return ErrBadSnapshot
	}
	if payload.NextSeq < maxSeq {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.tick = payload.Tick
	a.nextSeq = payload.NextSeq
	a.origins = restoredOrigins
	a.cache = restoredCache
	return nil
}

func (a *CorsPreflightArbiter) initLocked() {
	if a.origins == nil {
		a.origins = make(map[string]OriginRule)
	}
	if a.cache == nil {
		a.cache = make(map[string]*cacheEntry)
	}
}

func (a *CorsPreflightArbiter) findRuleLocked(origin string) (OriginRule, string, bool) {
	if rule, ok := a.origins[origin]; ok && !rule.Wildcard {
		return cloneRule(rule), origin, true
	}
	if rule, ok := a.origins["*"]; ok && rule.Wildcard {
		return cloneRule(rule), "*", true
	}
	return OriginRule{}, "", false
}

func (a *CorsPreflightArbiter) decideLocked(norm normalizedRequest, cacheKey string) (PreflightDecision, string) {
	effectiveHeaders := cloneStrings(norm.headers)
	decision := PreflightDecision{
		CacheKey:         cacheKey,
		EffectiveHeaders: effectiveHeaders,
	}

	rule, ruleOrigin, ok := a.findRuleLocked(norm.origin)
	if !ok {
		decision.Verdict = VerdictDeny
		decision.ReasonCode = ReasonOriginNotRegistered
		return decision, ""
	}
	decision.MatchedRule = "origin:" + ruleOrigin

	if rule.Wildcard && norm.credential {
		decision.Verdict = VerdictDeny
		decision.ReasonCode = ReasonWildcardCredentials
		return decision, ruleOrigin
	}
	if !containsString(rule.Methods, norm.method) {
		decision.Verdict = VerdictDeny
		decision.ReasonCode = ReasonMethodNotAllowed
		return decision, ruleOrigin
	}
	if disallowed := disallowedHeaders(rule.HeaderNames, norm.headers); len(disallowed) > 0 {
		decision.Verdict = VerdictDeny
		decision.ReasonCode = ReasonHeaderNotAllowed
		decision.DisallowedHeaders = disallowed
		return decision, ruleOrigin
	}

	decision.MaxAge = a.effectiveMaxAge(rule)
	if !rule.Wildcard && norm.credential && !rule.CredentialAllowed {
		decision.Verdict = VerdictAllowWithoutCredentials
		decision.ReasonCode = ReasonCredentialsStripped
		return decision, ruleOrigin
	}
	decision.Verdict = VerdictAllow
	decision.ReasonCode = ReasonOK
	return decision, ruleOrigin
}

func (a *CorsPreflightArbiter) effectiveMaxAge(rule OriginRule) int64 {
	effective := rule.MaxAge
	if effective > a.cfg.MaxAgeCap {
		effective = a.cfg.MaxAgeCap
	}
	if effective < 0 {
		effective = 0
	}
	return effective
}

func (a *CorsPreflightArbiter) storeLocked(norm normalizedRequest, ruleOrigin string, decision PreflightDecision, now int64) {
	maxEntries := a.cfg.MaxCacheEntries
	if maxEntries <= 0 || decision.MaxAge <= 0 {
		return
	}

	delete(a.cache, decision.CacheKey)
	if a.liveEntriesLocked(now) >= maxEntries {
		a.evictLRULocked(now)
	}

	a.nextSeq++
	decision.Cached = false
	a.cache[decision.CacheKey] = &cacheEntry{
		key:           decision.CacheKey,
		requestOrigin: norm.origin,
		ruleOrigin:    ruleOrigin,
		decision:      cloneDecision(decision),
		usedTick:      now,
		expiresAt:     addTicks(now, decision.MaxAge),
		seq:           a.nextSeq,
	}
}

func (a *CorsPreflightArbiter) evictLRULocked(now int64) {
	var victim *cacheEntry
	for _, entry := range a.cache {
		if now >= entry.expiresAt {
			continue
		}
		if victim == nil || entry.usedTick < victim.usedTick ||
			(entry.usedTick == victim.usedTick && entry.seq < victim.seq) {
			victim = entry
		}
	}
	if victim != nil {
		delete(a.cache, victim.key)
	}
}

func (a *CorsPreflightArbiter) liveEntriesLocked(now int64) int {
	live := 0
	for _, entry := range a.cache {
		if now < entry.expiresAt {
			live++
		}
	}
	return live
}

func (a *CorsPreflightArbiter) purgeExpiredLocked(now int64) int {
	removed := 0
	for key, entry := range a.cache {
		if now >= entry.expiresAt {
			delete(a.cache, key)
			removed++
		}
	}
	return removed
}

func (a *CorsPreflightArbiter) clearCacheForRuleLocked(ruleOrigin string) {
	a.clearCacheLocked(func(entry *cacheEntry) bool {
		return entry.ruleOrigin == ruleOrigin
	})
}

func (a *CorsPreflightArbiter) clearCacheLocked(match func(*cacheEntry) bool) {
	for key, entry := range a.cache {
		if match(entry) {
			delete(a.cache, key)
		}
	}
}

func normalizePreflightRequest(req PreflightRequest) (normalizedRequest, error) {
	origin := strings.TrimSpace(req.Origin)
	if origin == "" {
		return normalizedRequest{}, ErrInvalidRequest
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		return normalizedRequest{}, ErrInvalidRequest
	}

	headers := make([]string, 0, len(req.HeaderNames))
	seen := make(map[string]struct{}, len(req.HeaderNames))
	for _, header := range req.HeaderNames {
		name := strings.ToLower(strings.TrimSpace(header))
		if name == "" {
			return normalizedRequest{}, ErrInvalidRequest
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		headers = append(headers, name)
	}
	sort.Strings(headers)

	return normalizedRequest{
		origin:     origin,
		method:     method,
		headers:    headers,
		credential: req.CredentialMode,
	}, nil
}

func buildCacheKey(origin, method string, headers []string, credential bool) string {
	var builder strings.Builder
	writePart := func(value string) {
		builder.WriteString(strconv.Itoa(len(value)))
		builder.WriteByte(':')
		builder.WriteString(value)
	}
	writePart(origin)
	builder.WriteByte('|')
	writePart(method)
	builder.WriteByte('|')
	builder.WriteString(strconv.Itoa(len(headers)))
	builder.WriteByte('|')
	for _, header := range headers {
		writePart(header)
	}
	builder.WriteByte('|')
	if credential {
		builder.WriteByte('1')
	} else {
		builder.WriteByte('0')
	}
	return builder.String()
}

func disallowedHeaders(allowed []string, requested []string) []string {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		allowedSet[name] = struct{}{}
	}
	disallowed := make([]string, 0, len(requested))
	for _, name := range requested {
		if _, ok := allowedSet[name]; !ok {
			disallowed = append(disallowed, name)
		}
	}
	sort.Strings(disallowed)
	return disallowed
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func addTicks(base, delta int64) int64 {
	if delta <= 0 {
		return base
	}
	const maxInt64 = int64(^uint64(0) >> 1)
	if base > maxInt64-delta {
		return maxInt64
	}
	return base + delta
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneDecision(decision PreflightDecision) PreflightDecision {
	decision.EffectiveHeaders = cloneStrings(decision.EffectiveHeaders)
	decision.DisallowedHeaders = cloneStrings(decision.DisallowedHeaders)
	return decision
}

func cloneRule(rule OriginRule) OriginRule {
	rule.Methods = cloneStrings(rule.Methods)
	rule.HeaderNames = cloneStrings(rule.HeaderNames)
	return rule
}

func validRule(rule OriginRule, cfg ArbiterConfig) bool {
	if rule.Origin == "" || strings.TrimSpace(rule.Origin) != rule.Origin {
		return false
	}
	if rule.Wildcard {
		if rule.Origin != "*" {
			return false
		}
	} else if rule.Origin == "*" {
		return false
	}
	if rule.MaxAge < 0 {
		return false
	}
	if len(rule.Methods) > cfg.MaxMethodsPerOrigin {
		return false
	}
	if len(rule.HeaderNames) > cfg.MaxHeadersPerOrigin {
		return false
	}

	seenMethods := make(map[string]struct{}, len(rule.Methods))
	for _, method := range rule.Methods {
		if method == "" || strings.ToUpper(strings.TrimSpace(method)) != method {
			return false
		}
		if _, exists := seenMethods[method]; exists {
			return false
		}
		seenMethods[method] = struct{}{}
	}
	seenHeaders := make(map[string]struct{}, len(rule.HeaderNames))
	for _, header := range rule.HeaderNames {
		if header == "" || strings.ToLower(strings.TrimSpace(header)) != header {
			return false
		}
		if _, exists := seenHeaders[header]; exists {
			return false
		}
		seenHeaders[header] = struct{}{}
	}
	return true
}
