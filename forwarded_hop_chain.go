package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned by the forwarding hop chain module.
var (
	ErrInvalidChain  = errors.New("invalid forwarding chain")
	ErrInvalidLimits = errors.New("invalid chain limits")
	ErrInvalidKey    = errors.New("invalid hop key")
	ErrKeyLimit      = errors.New("hop key limit reached")
	ErrKeyGeneration = errors.New("stale hop key generation")
	ErrUnknownKey    = errors.New("unknown hop key")
	ErrBadSnapshot   = errors.New("malformed chain snapshot")
)

// Rejection reason codes carried by ChainOutcome and HopVerdict.
const (
	ReasonSignatureMismatch  = "signature_mismatch"
	ReasonUnknownKey         = "unknown_key"
	ReasonGenerationMismatch = "generation_mismatch"
	ReasonMissingField       = "missing_field"
	ReasonDuplicateBy        = "duplicate_by"
	ReasonHopBudget          = "hop_budget_exceeded"
	ReasonDiscarded          = "discarded"
	ReasonClientAddrMissing  = "client_addr_missing"
)

// ChainLimits carries the hard limits of the module.
type ChainLimits struct {
	MaxHops int
	MaxKeys int
}

// HopKey is one registered signing key of a forwarding node.
type HopKey struct {
	Node       string
	Generation int
	Secret     string
}

// HopRecord is one parsed forwarding record of the chain.
type HopRecord struct {
	For   string
	By    string
	Proto string
	Gen   int
	Sig   string
}

// HopVerdict is the decision taken for one chain position.
type HopVerdict struct {
	Index   int
	Node    string
	Trusted bool
	Reason  string
}

// ChainOutcome is the bounded result of one parse.
type ChainOutcome struct {
	Records       int
	TrustedHops   int
	BoundaryIndex int
	ClientAddr    string
	Rejected      bool
	Reason        string
	Verdicts      []HopVerdict
	Generations   []int
}

// ChainStats accumulates module wide counters.
type ChainStats struct {
	ChainsParsed   int
	ChainsRejected int
	RecordsDropped int
}

const (
	snapshotFormat  = "gsb/batch57-go-safety-net-03/forwarded-hop-chain"
	snapshotVersion = 1
)

// hopKeyID uniquely identifies one registered signing key by node and
// generation.
type hopKeyID struct {
	node       string
	generation int
}

// chainSnapshot is the versioned, portable state emitted by Snapshot.
type chainSnapshot struct {
	Format         string         `json:"format"`
	Version        int            `json:"version"`
	Keys           []HopKey       `json:"keys"`
	MaxGenerations map[string]int `json:"max_generations"`
	Stats          ChainStats     `json:"stats"`
	LastOutcome    *ChainOutcome  `json:"last_outcome"`
	ClientAddr     string         `json:"client_addr"`
	AddrUsable     bool           `json:"addr_usable"`
}

// ForwardedHopChain parses inbound forwarding records, verifies them hop by
// hop from the direct peer and bounds the trusted client address.
type ForwardedHopChain struct {
	limits ChainLimits

	mu sync.Mutex

	keys   map[hopKeyID]string
	maxGen map[string]int
	stats  ChainStats

	last    ChainOutcome
	hasLast bool
	addr    string
	addrOK  bool
}

// NewForwardedHopChain builds an empty module with the given limits.
func NewForwardedHopChain(limits ChainLimits) *ForwardedHopChain {
	return &ForwardedHopChain{
		limits: limits,
		keys:   make(map[hopKeyID]string),
		maxGen: make(map[string]int),
	}
}

// Limits returns the limits the module was built with.
func (c *ForwardedHopChain) Limits() ChainLimits {
	return c.limits
}

// RegisterKey registers one signing key generation for a forwarding node.
func (c *ForwardedHopChain) RegisterKey(key HopKey) error {
	node := strings.TrimSpace(key.Node)
	if node == "" || key.Generation <= 0 || strings.TrimSpace(key.Secret) == "" {
		return ErrInvalidKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	id := hopKeyID{node: node, generation: key.Generation}
	if secret, ok := c.keys[id]; ok {
		if secret == key.Secret {
			return nil
		}
		return ErrInvalidKey
	}

	if highest, ok := c.maxGen[node]; ok && key.Generation < highest {
		return ErrKeyGeneration
	}
	if len(c.keys) >= c.limits.MaxKeys {
		return ErrKeyLimit
	}

	c.keys[id] = key.Secret
	if key.Generation > c.maxGen[node] {
		c.maxGen[node] = key.Generation
	}
	return nil
}

// RetireKey retires one signing key generation of a forwarding node.
func (c *ForwardedHopChain) RetireKey(node string, generation int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	id := hopKeyID{node: strings.TrimSpace(node), generation: generation}
	if _, ok := c.keys[id]; !ok {
		return ErrUnknownKey
	}
	delete(c.keys, id)
	return nil
}

// SignHop signs one record with a registered key and returns lower case hex.
func (c *ForwardedHopChain) SignHop(key HopKey, rec HopRecord) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	id := hopKeyID{node: strings.TrimSpace(key.Node), generation: key.Generation}
	secret, ok := c.keys[id]
	if !ok {
		return "", ErrUnknownKey
	}
	return signRecord(secret, rec), nil
}

// canonicalMessage is the deterministic byte representation covered by a hop
// signature. The signature field itself is never part of the message.
func canonicalMessage(rec HopRecord) string {
	var builder strings.Builder
	builder.Grow(64)
	builder.WriteString("for=")
	builder.WriteString(rec.For)
	builder.WriteString(";by=")
	builder.WriteString(rec.By)
	builder.WriteString(";proto=")
	builder.WriteString(rec.Proto)
	builder.WriteString(";gen=")
	builder.WriteString(strconv.Itoa(rec.Gen))
	return builder.String()
}

// signRecord computes the lower case hex HMAC-SHA256 signature of a record.
func signRecord(secret string, rec HopRecord) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(canonicalMessage(rec)))
	return hex.EncodeToString(mac.Sum(nil))
}

// signatureValid reports whether the provided hex signature matches the
// record under the registered secret, in constant time.
func signatureValid(secret string, rec HopRecord, provided string) bool {
	expected := signRecord(secret, rec)
	return hmac.Equal([]byte(expected), []byte(strings.ToLower(strings.TrimSpace(provided))))
}

// splitSegments concatenates every header value in declared order and splits
// the resulting record stream on commas.
func splitSegments(headers []string) []string {
	segments := make([]string, 0, len(headers))
	for _, header := range headers {
		for _, segment := range strings.Split(header, ",") {
			segments = append(segments, strings.TrimSpace(segment))
		}
	}
	return segments
}

// parseSegment decodes one semicolon separated record. Unknown parameters are
// ignored; every required field must be present and valid.
func parseSegment(segment string) (HopRecord, bool) {
	rec := HopRecord{}
	present := make(map[string]bool, 5)

	for _, field := range strings.Split(segment, ";") {
		name, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		switch name {
		case "for":
			rec.For = value
			present["for"] = true
		case "by":
			rec.By = value
			present["by"] = true
		case "proto":
			rec.Proto = value
			present["proto"] = true
		case "gen":
			if generation, err := strconv.Atoi(value); err == nil {
				rec.Gen = generation
			}
			present["gen"] = true
		case "sig":
			rec.Sig = value
			present["sig"] = true
		}
	}

	for _, required := range []string{"for", "by", "proto", "gen", "sig"} {
		if !present[required] {
			return rec, false
		}
	}
	if rec.For == "" || rec.By == "" {
		return rec, false
	}
	if rec.Proto != "http" && rec.Proto != "https" {
		return rec, false
	}
	if rec.Gen <= 0 {
		return rec, false
	}
	if rec.Sig == "" {
		return rec, false
	}
	return rec, true
}

// normalizeClientAddr strips an optional port and canonicalizes the IP literal
// to compressed lower-case IPv6 or plain IPv4. IPv4-mapped IPv6 literals are
// normalized to their IPv4 form.
func normalizeClientAddr(raw string) (string, bool) {
	host := strings.TrimSpace(raw)
	if stripped, _, err := net.SplitHostPort(host); err == nil {
		host = strings.TrimSpace(stripped)
	} else {
		host = strings.TrimSpace(host)
		host = strings.TrimPrefix(host, "[")
		host = strings.TrimSuffix(host, "]")
	}

	ip := net.ParseIP(host)
	if ip == nil {
		return "", false
	}
	if ipv4 := ip.To4(); ipv4 != nil {
		return ipv4.String(), true
	}
	return ip.String(), true
}

// storeLocked replaces the last bounded result. The caller holds c.mu.
func (c *ForwardedHopChain) storeLocked(outcome ChainOutcome, clientAddr string, addrUsable bool) {
	c.last = outcome
	c.hasLast = true
	c.addr = clientAddr
	c.addrOK = addrUsable
}

// ParseChain parses all forwarding headers in declared order and bounds the
// trusted suffix of the resulting record chain.
func (c *ForwardedHopChain) ParseChain(headers []string) (ChainOutcome, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(headers) == 0 {
		return ChainOutcome{}, ErrInvalidChain
	}

	segments := splitSegments(headers)
	hasRecord := false
	for _, segment := range segments {
		if segment != "" {
			hasRecord = true
			break
		}
	}
	if !hasRecord {
		return ChainOutcome{}, ErrInvalidChain
	}

	c.stats.ChainsParsed++

	total := len(segments)
	outcome := ChainOutcome{
		Records:     total,
		Verdicts:    make([]HopVerdict, total),
		Generations: make([]int, total),
	}

	records := make([]HopRecord, total)
	valid := make([]bool, total)
	for i, segment := range segments {
		rec, ok := parseSegment(segment)
		records[i] = rec
		valid[i] = ok
		outcome.Generations[i] = rec.Gen
		outcome.Verdicts[i].Index = i
		outcome.Verdicts[i].Node = rec.By
	}

	// The hop budget is a chain-wide hard rejection: verification never runs.
	if total > c.limits.MaxHops {
		c.stats.ChainsRejected++
		c.stats.RecordsDropped += total
		for i := range outcome.Verdicts {
			outcome.Verdicts[i].Trusted = false
			outcome.Verdicts[i].Reason = ReasonHopBudget
		}
		outcome.Rejected = true
		outcome.Reason = ReasonHopBudget
		outcome.BoundaryIndex = -1
		outcome.TrustedHops = 0
		outcome.ClientAddr = ""
		c.storeLocked(outcome, "", false)
		return outcome, nil
	}

	boundary := -1
	stopReason := ""
	trustedHops := 0

	// Verification strictly walks from the rightmost (direct peer) record
	// towards the left. The first failing record becomes the boundary.
	for i := total - 1; i >= 0; i-- {
		if !valid[i] {
			outcome.Verdicts[i].Trusted = false
			outcome.Verdicts[i].Reason = ReasonMissingField
			boundary = i
			stopReason = ReasonMissingField
			break
		}

		rec := records[i]

		// The right neighbor is the already verified hop immediately closer
		// to the direct peer. Equal "by" values signal a merged/reordered
		// middle device, so the chain stops at this record.
		if i+1 < total && records[i+1].By == rec.By {
			outcome.Verdicts[i].Trusted = false
			outcome.Verdicts[i].Reason = ReasonDuplicateBy
			boundary = i
			stopReason = ReasonDuplicateBy
			break
		}

		secret, registered := c.keys[hopKeyID{node: rec.By, generation: rec.Gen}]
		if !registered {
			outcome.Verdicts[i].Trusted = false
			outcome.Verdicts[i].Reason = ReasonUnknownKey
			boundary = i
			stopReason = ReasonUnknownKey
			break
		}

		if !signatureValid(secret, rec, rec.Sig) {
			outcome.Verdicts[i].Trusted = false
			outcome.Verdicts[i].Reason = ReasonSignatureMismatch
			boundary = i
			stopReason = ReasonSignatureMismatch
			break
		}

		outcome.Verdicts[i].Trusted = true
		outcome.Verdicts[i].Reason = ""
		trustedHops++
	}

	if boundary >= 0 {
		for i := 0; i < boundary; i++ {
			outcome.Verdicts[i].Trusted = false
			outcome.Verdicts[i].Reason = ReasonDiscarded
		}
		// The boundary record itself plus every record to its left are all
		// outside the trusted suffix.
		c.stats.RecordsDropped += total - trustedHops
	}

	outcome.TrustedHops = trustedHops
	outcome.BoundaryIndex = boundary
	outcome.Reason = stopReason

	clientAddr := ""
	addrUsable := false
	if trustedHops > 0 {
		// The deepest verified record is the leftmost record of the suffix.
		deepest := total - trustedHops
		if normalized, ok := normalizeClientAddr(records[deepest].For); ok {
			clientAddr = normalized
			addrUsable = true
		} else if stopReason == "" {
			outcome.Reason = ReasonClientAddrMissing
		}
	}
	outcome.ClientAddr = clientAddr

	c.storeLocked(outcome, clientAddr, addrUsable)
	return outcome, nil
}

// ClientAddr returns the client address of the last bounded result when the
// result is usable for access decisions.
func (c *ForwardedHopChain) ClientAddr() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.addr, c.addrOK
}

// TrustedHops returns the trusted hop count of the last parse.
func (c *ForwardedHopChain) TrustedHops() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last.TrustedHops
}

// Boundary returns the first discarded position and the stop reason of the
// last parse.
func (c *ForwardedHopChain) Boundary() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last.BoundaryIndex, c.last.Reason
}

// Verdicts returns the per position decisions of the last parse.
func (c *ForwardedHopChain) Verdicts() []HopVerdict {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]HopVerdict(nil), c.last.Verdicts...)
}

// Stats returns a copy of the module counters.
func (c *ForwardedHopChain) Stats() ChainStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Snapshot exports keys, generations, the last outcome and counters.
func (c *ForwardedHopChain) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := chainSnapshot{
		Format:         snapshotFormat,
		Version:        snapshotVersion,
		Keys:           make([]HopKey, 0, len(c.keys)),
		MaxGenerations: make(map[string]int, len(c.maxGen)),
		Stats:          c.stats,
		ClientAddr:     c.addr,
		AddrUsable:     c.addrOK,
	}

	for id, secret := range c.keys {
		snapshot.Keys = append(snapshot.Keys, HopKey{
			Node:       id.node,
			Generation: id.generation,
			Secret:     secret,
		})
	}
	sort.Slice(snapshot.Keys, func(i, j int) bool {
		if snapshot.Keys[i].Node != snapshot.Keys[j].Node {
			return snapshot.Keys[i].Node < snapshot.Keys[j].Node
		}
		return snapshot.Keys[i].Generation < snapshot.Keys[j].Generation
	})

	for node, generation := range c.maxGen {
		snapshot.MaxGenerations[node] = generation
	}

	if c.hasLast {
		outcome := c.last
		outcome.Verdicts = append([]HopVerdict(nil), c.last.Verdicts...)
		outcome.Generations = append([]int(nil), c.last.Generations...)
		snapshot.LastOutcome = &outcome
	}

	return json.Marshal(snapshot)
}

// Restore replaces the module state atomically from a snapshot. A malformed
// payload returns ErrBadSnapshot and leaves the current state untouched.
func (c *ForwardedHopChain) Restore(data []byte) error {
	var snapshot chainSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	keys := make(map[hopKeyID]string, len(snapshot.Keys))
	for _, key := range snapshot.Keys {
		node := strings.TrimSpace(key.Node)
		if node == "" || key.Generation <= 0 || strings.TrimSpace(key.Secret) == "" {
			return ErrBadSnapshot
		}
		id := hopKeyID{node: node, generation: key.Generation}
		if _, exists := keys[id]; exists {
			return ErrBadSnapshot
		}
		keys[id] = key.Secret
	}

	maxGenerations := make(map[string]int, len(snapshot.MaxGenerations))
	for node, generation := range snapshot.MaxGenerations {
		trimmedNode := strings.TrimSpace(node)
		if trimmedNode == "" || generation <= 0 {
			return ErrBadSnapshot
		}
		maxGenerations[trimmedNode] = generation
	}
	for id := range keys {
		if id.generation > maxGenerations[id.node] {
			maxGenerations[id.node] = id.generation
		}
	}

	var last ChainOutcome
	hasLast := snapshot.LastOutcome != nil
	if hasLast {
		last = *snapshot.LastOutcome
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys = keys
	c.maxGen = maxGenerations
	c.stats = snapshot.Stats
	c.last = last
	c.hasLast = hasLast
	c.addr = snapshot.ClientAddr
	c.addrOK = snapshot.AddrUsable
	return nil
}
