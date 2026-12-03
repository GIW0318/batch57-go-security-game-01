package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Error codes returned by the outbound target classifier module.
var (
	ErrInvalidTarget   = errors.New("invalid target")
	ErrRequestExists   = errors.New("outbound request already registered")
	ErrRequestNotFound = errors.New("outbound request not found")
	ErrRequestClosed   = errors.New("outbound request already closed")
	ErrTargetBlocked   = errors.New("target blocked by classification")
	ErrHopLimit        = errors.New("redirect hop limit reached")
	ErrBadSnapshot     = errors.New("malformed classifier snapshot")
)

// Target classes.
const (
	ClassPublic    = "public"
	ClassPrivate   = "private"
	ClassLinkLocal = "link_local"
	ClassMetadata  = "metadata"
)

// Credential modes.
const (
	CredentialNone     = "none"
	CredentialSent     = "sent"
	CredentialStripped = "stripped"
	CredentialBlocked  = "blocked"
)

// Request states.
const (
	RequestOpen   = "open"
	RequestClosed = "closed"
)

// Denial reasons.
const (
	ReasonClassPrivate   = "class_private"
	ReasonClassLinkLocal = "class_link_local"
	ReasonClassMetadata  = "class_metadata"
	ReasonHopLimit       = "hop_limit"
)

// Address families recorded on a target snapshot.
const (
	familyIPv4 = "ipv4"
	familyIPv6 = "ipv6"
	familyName = "name"
)

// Supported URL schemes, matched case-insensitively.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// snapshotFormat identifies the JSON schema written by Snapshot.
const snapshotFormat = "ssrf-target-classifier-snapshot-v1"

// ClassifierConfig carries the hard limits of the module.
type ClassifierConfig struct {
	MaxHops int
}

// TargetSnapshot is the frozen classification of one outbound target.
type TargetSnapshot struct {
	Scheme    string
	Host      string
	Port      int
	Authority string
	Class     string
	Family    string
}

// HopDecision is the verdict of one hop of an outbound request.
type HopDecision struct {
	RequestID  string
	Hop        int
	Target     TargetSnapshot
	Allowed    bool
	Credential string
	Reason     string
}

// RequestState is the exported view of one outbound request.
type RequestState struct {
	RequestID      string
	State          string
	Hops           int
	PolicyVersion  int
	WithCredential bool
}

// requestRecord is the locked mutable state of one registered request.
type requestRecord struct {
	requestID      string
	state          string
	policyVersion  int
	withCredential bool
	hops           []HopDecision
	targets        map[string]TargetSnapshot
}

// snapshotFile is the JSON envelope persisted by Snapshot.
type snapshotFile struct {
	Format        string            `json:"format"`
	PolicyVersion int               `json:"policy_version"`
	Requests      []snapshotRequest `json:"requests"`
}

// snapshotRequest is one request entry inside a snapshot.
type snapshotRequest struct {
	RequestID      string        `json:"request_id"`
	State          string        `json:"state"`
	PolicyVersion  int           `json:"policy_version"`
	WithCredential bool          `json:"with_credential"`
	Hops           []HopDecision `json:"hops"`
}

// SsrfTargetClassifier owns outbound target snapshots and hop verdicts.
type SsrfTargetClassifier struct {
	cfg           ClassifierConfig
	mu            sync.Mutex
	policyVersion int
	requests      map[string]*requestRecord
}

// NewSsrfTargetClassifier builds an empty module with the given limits.
func NewSsrfTargetClassifier(cfg ClassifierConfig) *SsrfTargetClassifier {
	return &SsrfTargetClassifier{
		cfg:      cfg,
		requests: make(map[string]*requestRecord),
	}
}

// Config returns the limits the module was built with.
func (c *SsrfTargetClassifier) Config() ClassifierConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// SetPolicyVersion moves the policy version used by requests registered later.
func (c *SsrfTargetClassifier) SetPolicyVersion(version int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.policyVersion = version
}

// PolicyVersion returns the current policy version.
func (c *SsrfTargetClassifier) PolicyVersion() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.policyVersion
}

// Classify parses one raw target URL and returns its static classification.
// It never resolves hostnames or performs network I/O; the result depends
// only on the target address itself.
func (c *SsrfTargetClassifier) Classify(rawURL string) (TargetSnapshot, error) {
	return classifyTarget(rawURL)
}

// RegisterRequest freezes the first-hop snapshot and produces the first
// decision immediately. A blocked first hop is recorded and closes the
// request, while the blocked verdict is returned together with
// ErrTargetBlocked.
func (c *SsrfTargetClassifier) RegisterRequest(requestID, rawURL string, withCredential bool) (HopDecision, error) {
	if isBlank(requestID) || isBlank(rawURL) {
		return HopDecision{}, ErrInvalidTarget
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.requests == nil {
		c.requests = make(map[string]*requestRecord)
	}
	if _, exists := c.requests[requestID]; exists {
		return HopDecision{}, ErrRequestExists
	}

	snapshot, err := classifyTarget(rawURL)
	if err != nil {
		return HopDecision{}, err
	}

	request := &requestRecord{
		requestID:      requestID,
		state:          RequestOpen,
		policyVersion:  c.policyVersion,
		withCredential: withCredential,
		targets:        make(map[string]TargetSnapshot),
	}
	request.targets[targetKey(snapshot)] = snapshot

	allowed, credential, reason := resolveVerdict(request, 0, snapshot)
	decision := HopDecision{
		RequestID:  requestID,
		Hop:        0,
		Target:     snapshot,
		Allowed:    allowed,
		Credential: credential,
		Reason:     reason,
	}
	request.hops = append(request.hops, decision)
	if !allowed {
		request.state = RequestClosed
	}
	c.requests[requestID] = request

	if !allowed {
		return decision, ErrTargetBlocked
	}
	return decision, nil
}

// Redirect judges the next hop of one outbound request. A request that is
// already closed (blocked or over the hop budget) is rejected with
// ErrRequestClosed.
func (c *SsrfTargetClassifier) Redirect(requestID, rawURL string) (HopDecision, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	request, ok := c.requests[requestID]
	if !ok {
		return HopDecision{}, ErrRequestNotFound
	}
	if request.state == RequestClosed {
		return HopDecision{}, ErrRequestClosed
	}

	snapshot, err := classifyTarget(rawURL)
	if err != nil {
		return HopDecision{}, err
	}

	nextHop := len(request.hops)
	key := targetKey(snapshot)
	frozen, seen := request.targets[key]
	if !seen {
		request.targets[key] = snapshot
		frozen = snapshot
	}

	// MaxHops counts redirects after the registered first hop, so the next
	// hop index may not exceed the configured budget.
	if nextHop > c.cfg.MaxHops {
		decision := HopDecision{
			RequestID:  requestID,
			Hop:        nextHop,
			Target:     frozen,
			Allowed:    false,
			Credential: credentialForRedirect(request.withCredential),
			Reason:     ReasonHopLimit,
		}
		request.hops = append(request.hops, decision)
		request.state = RequestClosed
		return decision, ErrHopLimit
	}

	allowed, credential, reason := resolveVerdict(request, nextHop, frozen)
	decision := HopDecision{
		RequestID:  requestID,
		Hop:        nextHop,
		Target:     frozen,
		Allowed:    allowed,
		Credential: credential,
		Reason:     reason,
	}
	request.hops = append(request.hops, decision)
	if !allowed {
		request.state = RequestClosed
		return decision, ErrTargetBlocked
	}
	return decision, nil
}

// Hops returns the recorded decisions of one request in ascending hop order.
// The returned slice is a copy; the recorded chain cannot be mutated through
// it. Unknown requests return nil.
func (c *SsrfTargetClassifier) Hops(requestID string) []HopDecision {
	c.mu.Lock()
	defer c.mu.Unlock()
	request, ok := c.requests[requestID]
	if !ok {
		return nil
	}
	hops := make([]HopDecision, len(request.hops))
	copy(hops, request.hops)
	return hops
}

// LastDecision returns the last recorded decision of one request.
func (c *SsrfTargetClassifier) LastDecision(requestID string) (HopDecision, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	request, ok := c.requests[requestID]
	if !ok || len(request.hops) == 0 {
		return HopDecision{}, false
	}
	return request.hops[len(request.hops)-1], true
}

// Target returns the target frozen by the last decision of one request.
func (c *SsrfTargetClassifier) Target(requestID string) (TargetSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	request, ok := c.requests[requestID]
	if !ok || len(request.hops) == 0 {
		return TargetSnapshot{}, false
	}
	return request.hops[len(request.hops)-1].Target, true
}

// RequestStateOf returns the exported state of one outbound request.
func (c *SsrfTargetClassifier) RequestStateOf(requestID string) (RequestState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	request, ok := c.requests[requestID]
	if !ok {
		return RequestState{}, false
	}
	return RequestState{
		RequestID:      request.requestID,
		State:          request.state,
		Hops:           len(request.hops),
		PolicyVersion:  request.policyVersion,
		WithCredential: request.withCredential,
	}, true
}

// Snapshot exports the policy version, request states and decision chains.
// Requests are serialized sorted by request id.
func (c *SsrfTargetClassifier) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ids := make([]string, 0, len(c.requests))
	for id := range c.requests {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	file := snapshotFile{
		Format:        snapshotFormat,
		PolicyVersion: c.policyVersion,
		Requests:      make([]snapshotRequest, 0, len(ids)),
	}
	for _, id := range ids {
		request := c.requests[id]
		hops := make([]HopDecision, len(request.hops))
		copy(hops, request.hops)
		file.Requests = append(file.Requests, snapshotRequest{
			RequestID:      request.requestID,
			State:          request.state,
			PolicyVersion:  request.policyVersion,
			WithCredential: request.withCredential,
			Hops:           hops,
		})
	}

	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot. A malformed or incompatible payload returns
// ErrBadSnapshot and leaves the classifier's current state untouched.
func (c *SsrfTargetClassifier) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var file snapshotFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&file); err != nil {
		return ErrBadSnapshot
	}

	requests := make(map[string]*requestRecord, len(file.Requests))
	for _, item := range file.Requests {
		request := &requestRecord{
			requestID:      item.RequestID,
			state:          item.State,
			policyVersion:  item.PolicyVersion,
			withCredential: item.WithCredential,
			hops:           append([]HopDecision(nil), item.Hops...),
			targets:        make(map[string]TargetSnapshot),
		}
		for _, hop := range request.hops {
			key := targetKey(hop.Target)
			if _, exists := request.targets[key]; !exists {
				request.targets[key] = hop.Target
			}
		}
		requests[request.requestID] = request
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.policyVersion = file.PolicyVersion
	c.requests = requests
	return nil
}

// validateSnapshot checks the envelope and chain consistency before any
// live classifier state is replaced.
func validateSnapshot(file *snapshotFile) error {
	if file.Format != snapshotFormat {
		return errors.New("unexpected snapshot format")
	}
	seen := make(map[string]struct{}, len(file.Requests))
	for _, item := range file.Requests {
		if isBlank(item.RequestID) {
			return errors.New("snapshot request is missing an id")
		}
		if _, duplicate := seen[item.RequestID]; duplicate {
			return errors.New("duplicate snapshot request id")
		}
		seen[item.RequestID] = struct{}{}

		if item.State != RequestOpen && item.State != RequestClosed {
			return errors.New("unknown request state")
		}
		if len(item.Hops) == 0 {
			return errors.New("snapshot request has no decisions")
		}
		for index, hop := range item.Hops {
			if hop.Hop != index {
				return errors.New("hop sequence is not contiguous")
			}
			if hop.RequestID != item.RequestID {
				return errors.New("hop belongs to a different request")
			}
			if hop.Target.Scheme == "" || hop.Target.Host == "" || hop.Target.Class == "" {
				return errors.New("hop is missing a frozen target")
			}
		}
	}
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// targetKey identifies a normalized (scheme, host, port) target.
func targetKey(target TargetSnapshot) string {
	return target.Scheme + "\x00" + target.Host + "\x00" + strconv.Itoa(target.Port)
}

// resolveVerdict applies the fixed classification and credential policy to
// one hop. Class denials are terminal and use the blocked credential mode.
func resolveVerdict(request *requestRecord, hop int, target TargetSnapshot) (bool, string, string) {
	if reason, blocked := blockedReason(target.Class); blocked {
		return false, CredentialBlocked, reason
	}
	if hop == 0 {
		if request.withCredential {
			return true, CredentialSent, ""
		}
		return true, CredentialNone, ""
	}
	return true, credentialForRedirect(request.withCredential), ""
}

func blockedReason(class string) (string, bool) {
	switch class {
	case ClassPrivate:
		return ReasonClassPrivate, true
	case ClassLinkLocal:
		return ReasonClassLinkLocal, true
	case ClassMetadata:
		return ReasonClassMetadata, true
	default:
		return "", false
	}
}

// credentialForRedirect implements the permanent strip rule: every hop after
// the registered first hop never carries credentials. A request that never
// declared credentials stays in the none mode.
func credentialForRedirect(withCredential bool) string {
	if withCredential {
		return CredentialStripped
	}
	return CredentialNone
}

// classifyTarget performs static URL parsing and classification. It never
// resolves hostnames or touches the network.
func classifyTarget(rawURL string) (TargetSnapshot, error) {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return TargetSnapshot{}, ErrInvalidTarget
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return TargetSnapshot{}, ErrInvalidTarget
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != schemeHTTP && scheme != schemeHTTPS {
		return TargetSnapshot{}, ErrInvalidTarget
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return TargetSnapshot{}, ErrInvalidTarget
	}

	port, err := effectivePort(scheme, parsed.Port())
	if err != nil {
		return TargetSnapshot{}, err
	}

	normalizedHost, family, class := normalizeHost(host)
	authority := buildAuthority(normalizedHost, family, port)

	return TargetSnapshot{
		Scheme:    scheme,
		Host:      normalizedHost,
		Port:      port,
		Authority: authority,
		Class:     class,
		Family:    family,
	}, nil
}

func effectivePort(scheme, portText string) (int, error) {
	if portText == "" {
		if scheme == schemeHTTPS {
			return 443, nil
		}
		return 80, nil
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > 65535 {
		return 0, ErrInvalidTarget
	}
	return port, nil
}

func buildAuthority(host, family string, port int) string {
	portText := strconv.Itoa(port)
	if family == familyIPv6 {
		return "[" + host + "]:" + portText
	}
	return host + ":" + portText
}

// normalizeHost canonicalizes the lower-cased URL host and derives its
// address family and static class.
func normalizeHost(host string) (string, string, string) {
	if isPureDecimal(host) {
		if value, err := strconv.ParseUint(host, 10, 32); err == nil {
			octets := [4]byte{
				byte(value >> 24),
				byte(value >> 16),
				byte(value >> 8),
				byte(value),
			}
			normalized := net.IPv4(octets[0], octets[1], octets[2], octets[3]).String()
			return normalized, familyIPv4, classifyIPv4(octets[0], octets[1], octets[2], octets[3])
		}
		// A decimal run that does not fit 32 bits is treated as a name.
		return host, familyName, classifyName(host)
	}

	if ip := net.ParseIP(host); ip != nil {
		if ipv4 := ip.To4(); ipv4 != nil {
			return ipv4.String(), familyIPv4, classifyIPv4(ipv4[0], ipv4[1], ipv4[2], ipv4[3])
		}
		ipv6 := ip.To16()
		return ip.String(), familyIPv6, classifyIPv6(ipv6)
	}

	return host, familyName, classifyName(host)
}

func isPureDecimal(host string) bool {
	if host == "" {
		return false
	}
	for index := 0; index < len(host); index++ {
		if host[index] < '0' || host[index] > '9' {
			return false
		}
	}
	return true
}

// classifyName applies the static name rules. Hostnames are never resolved.
func classifyName(host string) string {
	if host == "localhost" || host == "localhost." {
		return ClassPrivate
	}
	return ClassPublic
}

// classifyIPv4 applies the documented static ranges. Metadata exact match is
// checked before the link-local range so the cloud metadata endpoint wins.
func classifyIPv4(a, b, c, d byte) string {
	if a == 169 && b == 254 && c == 169 && d == 254 {
		return ClassMetadata
	}
	if a == 169 && b == 254 {
		return ClassLinkLocal
	}
	switch a {
	case 0, 10, 127:
		return ClassPrivate
	case 172:
		if b >= 16 && b <= 31 {
			return ClassPrivate
		}
	case 192:
		if b == 168 {
			return ClassPrivate
		}
	}
	return ClassPublic
}

var metadataIPv6 = net.ParseIP("fd00:ec2::254")

// classifyIPv6 applies the documented IPv6 ranges. Metadata is checked first
// because fd00:ec2::254 also lies inside fc00::/7.
func classifyIPv6(ip net.IP) string {
	if len(ip) == 16 && ip.Equal(metadataIPv6) {
		return ClassMetadata
	}
	if len(ip) == 16 && ip[0] == 0xfe && (ip[1]&0xc0) == 0x80 {
		return ClassLinkLocal
	}
	if ip.Equal(net.ParseIP("::1")) {
		return ClassPrivate
	}
	if len(ip) == 16 && (ip[0]&0xfe) == 0xfc {
		return ClassPrivate
	}
	return ClassPublic
}
