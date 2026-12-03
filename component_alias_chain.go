package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidTenant   = errors.New("invalid tenant")
	ErrInvalidName     = errors.New("invalid component name")
	ErrTenantLimit     = errors.New("tenant limit reached")
	ErrIdentityExists  = errors.New("component identity already declared")
	ErrUnknownIdentity = errors.New("component identity not declared")
	ErrAliasExists     = errors.New("component alias already registered")
	ErrAliasLimit      = errors.New("component alias limit reached")
	ErrCycle           = errors.New("component alias cycle")
	ErrChainTooLong    = errors.New("component alias chain too long")
	ErrBrokenChain     = errors.New("component alias chain broken")
	ErrUnknownName     = errors.New("component name unknown")
	ErrUnknownPending  = errors.New("component name not pending")
	ErrBadSnapshot     = errors.New("malformed alias snapshot")
)

// Resolution reasons.
const (
	ReasonUnknownName = "unknown_name"
	ReasonBrokenChain = "broken_chain"
	ReasonCycle       = "cycle"
	ReasonTooLong     = "chain_too_long"
)

// Audit actions.
const (
	ActionRegisterIdentity = "register_identity"
	ActionRegisterAlias    = "register_alias"
	ActionResolve          = "resolve"
	ActionPending          = "pending"
	ActionAssignPending    = "assign_pending"
)

// AliasConfig carries the hard limits of the alias graph.
type AliasConfig struct {
	MaxAliases  int
	MaxChainLen int
	MaxTenants  int
}

// AliasEdge is one directed rename edge inside one tenant.
type AliasEdge struct {
	Tenant   string
	From     string
	To       string
	Sequence uint64
}

// Identity is one declared current component name.
type Identity struct {
	Tenant   string
	Name     string
	Sequence uint64
}

// ResolveResult is the outcome of resolving one component name.
type ResolveResult struct {
	Tenant  string
	Query   string
	Current string
	Path    []string
	OK      bool
	Reason  string
}

// PendingName is one name awaiting attribution inside one tenant.
type PendingName struct {
	Tenant   string
	Name     string
	FirstSeq uint64
	Attempts int
}

// AuditEntry is one graph change or resolution kept per tenant.
type AuditEntry struct {
	Tenant   string
	Action   string
	From     string
	To       string
	Sequence uint64
}

// tenantState owns the isolated graph, identities, pending buffer and audit
// trail of one tenant.
type tenantState struct {
	identities map[string]Identity
	edges      map[string]AliasEdge
	targets    map[string]struct{}
	pending    map[string]*PendingName
	audit      []AuditEntry
}

func newTenantState() *tenantState {
	return &tenantState{
		identities: make(map[string]Identity),
		edges:      make(map[string]AliasEdge),
		targets:    make(map[string]struct{}),
		pending:    make(map[string]*PendingName),
	}
}

// walkKind classifies the terminal reached by one chain walk.
type walkKind int

const (
	walkResolved walkKind = iota
	walkBroken
	walkUnknown
	walkCycle
	walkTooLong
)

const snapshotFormatVersion = 1

type snapshotDocument struct {
	Format  int              `json:"format"`
	Seq     uint64           `json:"seq"`
	Tenants []snapshotTenant `json:"tenants"`
}

type snapshotTenant struct {
	Tenant     string        `json:"tenant"`
	Identities []Identity    `json:"identities"`
	Edges      []AliasEdge   `json:"edges"`
	Pending    []PendingName `json:"pending"`
}

// ComponentAliasChain owns the per-tenant alias graph, declared identities and
// the pending attribution buffer. Every public operation serializes on mu.
type ComponentAliasChain struct {
	cfg     AliasConfig
	mu      sync.Mutex
	seq     uint64
	tenants map[string]*tenantState
}

// NewComponentAliasChain builds an empty alias graph with the given limits.
func NewComponentAliasChain(cfg AliasConfig) *ComponentAliasChain {
	return &ComponentAliasChain{
		cfg:     cfg,
		tenants: make(map[string]*tenantState),
	}
}

// Config returns the limits the graph was built with.
func (c *ComponentAliasChain) Config() AliasConfig {
	return c.cfg
}

func (c *ComponentAliasChain) nextSequenceLocked() uint64 {
	c.seq++
	return c.seq
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

// tenantForWriteLocked returns the tenant state for a registration, creating
// the tenant and enforcing the global tenant cap.
func (c *ComponentAliasChain) tenantForWriteLocked(tenant string) (*tenantState, error) {
	if state, ok := c.tenants[tenant]; ok {
		return state, nil
	}
	if len(c.tenants) >= c.cfg.MaxTenants {
		return nil, ErrTenantLimit
	}
	state := newTenantState()
	c.tenants[tenant] = state
	return state, nil
}

// tenantForActivityLocked returns the tenant state for a query path, creating
// the per-tenant buffer so an unknown name can be recorded for attribution.
func (c *ComponentAliasChain) tenantForActivityLocked(tenant string) *tenantState {
	if state, ok := c.tenants[tenant]; ok {
		return state
	}
	state := newTenantState()
	c.tenants[tenant] = state
	return state
}

func (c *ComponentAliasChain) appendAuditLocked(state *tenantState, entry AuditEntry) {
	state.audit = append(state.audit, entry)
}

// reachesLocked reports whether following registered outgoing edges from
// start eventually reaches target. The graph is kept acyclic; a visited guard
// makes the walk terminate defensively even if an invariant were violated.
func (c *ComponentAliasChain) reachesLocked(state *tenantState, start, target string) bool {
	visited := make(map[string]struct{})
	current := start
	for {
		if current == target {
			return true
		}
		if _, seen := visited[current]; seen {
			return false
		}
		visited[current] = struct{}{}
		edge, ok := state.edges[current]
		if !ok {
			return false
		}
		current = edge.To
	}
}

// hasCycleLocked reports whether any directed cycle exists in the graph.
func (c *ComponentAliasChain) hasCycleLocked(state *tenantState) bool {
	for start := range state.edges {
		visited := make(map[string]struct{})
		current := start
		for {
			if _, seen := visited[current]; seen {
				return true
			}
			visited[current] = struct{}{}
			edge, ok := state.edges[current]
			if !ok {
				break
			}
			current = edge.To
		}
	}
	return false
}

// walkLocked follows outgoing edges from name and keeps every visited node in
// the returned path. It never guesses a replacement identity.
func (c *ComponentAliasChain) walkLocked(state *tenantState, name string) ([]string, walkKind) {
	path := []string{name}
	visited := map[string]struct{}{name: {}}
	current := name
	edgesUsed := 0

	for {
		edge, hasEdge := state.edges[current]
		if !hasEdge {
			if _, declared := state.identities[current]; declared {
				return path, walkResolved
			}
			if _, appearsAsTarget := state.targets[current]; appearsAsTarget {
				return path, walkBroken
			}
			return path, walkUnknown
		}

		next := edge.To
		edgesUsed++
		if _, repeated := visited[next]; repeated {
			path = append(path, next)
			return path, walkCycle
		}

		path = append(path, next)
		visited[next] = struct{}{}
		current = next

		if edgesUsed > c.cfg.MaxChainLen {
			return path, walkTooLong
		}
	}
}

// insertEdgeLocked adds one edge under the already-validated invariants and
// records the audit entry with the given action. Existing edges are never
// overwritten because callers guarantee the source has no outgoing edge.
func (c *ComponentAliasChain) insertEdgeLocked(state *tenantState, tenant, from, to, action string) (AliasEdge, error) {
	sequence := c.nextSequenceLocked()
	edge := AliasEdge{Tenant: tenant, From: from, To: to, Sequence: sequence}
	state.edges[from] = edge
	state.targets[to] = struct{}{}
	c.appendAuditLocked(state, AuditEntry{
		Tenant:   tenant,
		Action:   action,
		From:     from,
		To:       to,
		Sequence: sequence,
	})
	return edge, nil
}

// RegisterIdentity declares one current component identity.
func (c *ComponentAliasChain) RegisterIdentity(tenant, name string) (Identity, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validIdentifier(tenant) {
		return Identity{}, ErrInvalidTenant
	}
	if !validIdentifier(name) {
		return Identity{}, ErrInvalidName
	}

	state, err := c.tenantForWriteLocked(tenant)
	if err != nil {
		return Identity{}, err
	}
	if _, exists := state.identities[name]; exists {
		return Identity{}, ErrIdentityExists
	}

	sequence := c.nextSequenceLocked()
	identity := Identity{Tenant: tenant, Name: name, Sequence: sequence}
	state.identities[name] = identity
	c.appendAuditLocked(state, AuditEntry{
		Tenant:   tenant,
		Action:   ActionRegisterIdentity,
		To:       name,
		Sequence: sequence,
	})
	return identity, nil
}

// RegisterAlias records one directed rename edge.
func (c *ComponentAliasChain) RegisterAlias(tenant, from, to string) (AliasEdge, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validIdentifier(tenant) {
		return AliasEdge{}, ErrInvalidTenant
	}
	if !validIdentifier(from) || !validIdentifier(to) {
		return AliasEdge{}, ErrInvalidName
	}

	state, err := c.tenantForWriteLocked(tenant)
	if err != nil {
		return AliasEdge{}, err
	}
	if _, exists := state.edges[from]; exists {
		return AliasEdge{}, ErrAliasExists
	}
	if len(state.edges) >= c.cfg.MaxAliases {
		return AliasEdge{}, ErrAliasLimit
	}
	// Cycle check from the prospective target along existing edges: if the
	// walk reaches the prospective source, the new edge closes a cycle. A
	// self-loop has start == target and is rejected as ErrCycle.
	if c.reachesLocked(state, to, from) {
		return AliasEdge{}, ErrCycle
	}

	return c.insertEdgeLocked(state, tenant, from, to, ActionRegisterAlias)
}

// Resolve follows the alias chain of one name to its current identity.
func (c *ComponentAliasChain) Resolve(tenant, name string) (ResolveResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resolveLocked(tenant, name)
}

func (c *ComponentAliasChain) resolveLocked(tenant, name string) (ResolveResult, error) {
	result := ResolveResult{Tenant: tenant, Query: name}
	if !validIdentifier(tenant) {
		return result, ErrInvalidTenant
	}
	if !validIdentifier(name) {
		return result, ErrInvalidName
	}

	state := c.tenantForActivityLocked(tenant)
	path, kind := c.walkLocked(state, name)
	result.Path = path

	switch kind {
	case walkResolved:
		current := path[len(path)-1]
		result.OK = true
		result.Current = current
		c.appendAuditLocked(state, AuditEntry{
			Tenant:   tenant,
			Action:   ActionResolve,
			From:     name,
			To:       current,
			Sequence: c.nextSequenceLocked(),
		})
		return result, nil

	case walkBroken:
		result.Reason = ReasonBrokenChain
		c.appendAuditLocked(state, AuditEntry{
			Tenant:   tenant,
			Action:   ActionResolve,
			From:     name,
			To:       path[len(path)-1],
			Sequence: c.nextSequenceLocked(),
		})
		return result, ErrBrokenChain

	case walkCycle:
		result.Reason = ReasonCycle
		c.appendAuditLocked(state, AuditEntry{
			Tenant:   tenant,
			Action:   ActionResolve,
			From:     name,
			To:       path[len(path)-1],
			Sequence: c.nextSequenceLocked(),
		})
		return result, ErrCycle

	case walkTooLong:
		result.Reason = ReasonTooLong
		c.appendAuditLocked(state, AuditEntry{
			Tenant:   tenant,
			Action:   ActionResolve,
			From:     name,
			To:       path[len(path)-1],
			Sequence: c.nextSequenceLocked(),
		})
		return result, ErrChainTooLong

	default: // walkUnknown: the name never appeared in any edge and is not identity.
		result.Reason = ReasonUnknownName
		pending, exists := state.pending[name]
		if !exists {
			sequence := c.nextSequenceLocked()
			pending = &PendingName{
				Tenant:   tenant,
				Name:     name,
				FirstSeq: sequence,
				Attempts: 1,
			}
			state.pending[name] = pending
			c.appendAuditLocked(state, AuditEntry{
				Tenant:   tenant,
				Action:   ActionPending,
				From:     name,
				Sequence: sequence,
			})
		} else {
			pending.Attempts++
			c.appendAuditLocked(state, AuditEntry{
				Tenant:   tenant,
				Action:   ActionResolve,
				From:     name,
				Sequence: c.nextSequenceLocked(),
			})
		}
		return result, ErrUnknownName
	}
}

// ChainPath returns the walked path of one known name without adding pending.
func (c *ComponentAliasChain) ChainPath(tenant, name string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validIdentifier(tenant) || !validIdentifier(name) {
		return nil
	}
	state := c.tenants[tenant]
	if state == nil {
		return nil
	}
	path, kind := c.walkLocked(state, name)
	if kind == walkUnknown {
		return nil
	}
	return append([]string(nil), path...)
}

// ResolveMany resolves several names in input order.
func (c *ComponentAliasChain) ResolveMany(tenant string, names []string) []ResolveResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	results := make([]ResolveResult, 0, len(names))
	for _, name := range names {
		result, _ := c.resolveLocked(tenant, name)
		results = append(results, result)
	}
	return results
}

// PendingNames lists the names awaiting attribution.
func (c *ComponentAliasChain) PendingNames(tenant string) []PendingName {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.tenants[tenant]
	if state == nil || len(state.pending) == 0 {
		return []PendingName{}
	}
	pending := make([]PendingName, 0, len(state.pending))
	for _, entry := range state.pending {
		pending = append(pending, *entry)
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].Name < pending[j].Name
	})
	return pending
}

// AssignPending binds one pending name to a declared identity.
func (c *ComponentAliasChain) AssignPending(tenant, name, identity string) (AliasEdge, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validIdentifier(tenant) {
		return AliasEdge{}, ErrInvalidTenant
	}
	state := c.tenants[tenant]
	if state == nil {
		return AliasEdge{}, ErrUnknownPending
	}
	if _, isPending := state.pending[name]; !isPending {
		return AliasEdge{}, ErrUnknownPending
	}
	if !validIdentifier(identity) {
		return AliasEdge{}, ErrUnknownIdentity
	}
	if _, declared := state.identities[identity]; !declared {
		return AliasEdge{}, ErrUnknownIdentity
	}
	if _, exists := state.edges[name]; exists {
		return AliasEdge{}, ErrAliasExists
	}
	if len(state.edges) >= c.cfg.MaxAliases {
		return AliasEdge{}, ErrAliasLimit
	}
	if c.reachesLocked(state, identity, name) {
		return AliasEdge{}, ErrCycle
	}

	edge, err := c.insertEdgeLocked(state, tenant, name, identity, ActionAssignPending)
	if err != nil {
		return AliasEdge{}, err
	}
	delete(state.pending, name)
	return edge, nil
}

// AliasCount reports how many alias edges one tenant has.
func (c *ComponentAliasChain) AliasCount(tenant string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.tenants[tenant]
	if state == nil {
		return 0
	}
	return len(state.edges)
}

// AuditTrail returns the audit entries of one tenant in sequence order.
func (c *ComponentAliasChain) AuditTrail(tenant string) []AuditEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.tenants[tenant]
	if state == nil || len(state.audit) == 0 {
		return []AuditEntry{}
	}
	trail := make([]AuditEntry, len(state.audit))
	copy(trail, state.audit)
	return trail
}

// Snapshot exports identities, alias edges and pending names.
func (c *ComponentAliasChain) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	doc := snapshotDocument{Format: snapshotFormatVersion, Seq: c.seq}
	tenantNames := make([]string, 0, len(c.tenants))
	for tenant := range c.tenants {
		tenantNames = append(tenantNames, tenant)
	}
	sort.Strings(tenantNames)

	for _, tenantName := range tenantNames {
		state := c.tenants[tenantName]
		item := snapshotTenant{Tenant: tenantName}

		item.Identities = make([]Identity, 0, len(state.identities))
		for _, identity := range state.identities {
			item.Identities = append(item.Identities, identity)
		}
		sort.Slice(item.Identities, func(i, j int) bool {
			return item.Identities[i].Name < item.Identities[j].Name
		})

		item.Edges = make([]AliasEdge, 0, len(state.edges))
		for _, edge := range state.edges {
			item.Edges = append(item.Edges, edge)
		}
		sort.Slice(item.Edges, func(i, j int) bool {
			return item.Edges[i].Sequence < item.Edges[j].Sequence
		})

		item.Pending = make([]PendingName, 0, len(state.pending))
		for _, entry := range state.pending {
			item.Pending = append(item.Pending, *entry)
		}
		sort.Slice(item.Pending, func(i, j int) bool {
			return item.Pending[i].Name < item.Pending[j].Name
		})

		doc.Tenants = append(doc.Tenants, item)
	}

	return json.Marshal(doc)
}

// Restore loads a snapshot atomically.
func (c *ComponentAliasChain) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil || doc.Format != snapshotFormatVersion {
		return ErrBadSnapshot
	}
	if len(doc.Tenants) > c.cfg.MaxTenants {
		return ErrBadSnapshot
	}

	rebuilt := make(map[string]*tenantState, len(doc.Tenants))
	maxSequence := doc.Seq

	for _, item := range doc.Tenants {
		if !validIdentifier(item.Tenant) {
			return ErrBadSnapshot
		}
		if _, duplicated := rebuilt[item.Tenant]; duplicated {
			return ErrBadSnapshot
		}
		state := newTenantState()

		identityNames := make(map[string]struct{}, len(item.Identities))
		for _, identity := range item.Identities {
			if !validIdentifier(identity.Name) || identity.Tenant != item.Tenant {
				return ErrBadSnapshot
			}
			if _, duplicated := identityNames[identity.Name]; duplicated {
				return ErrBadSnapshot
			}
			identityNames[identity.Name] = struct{}{}
			state.identities[identity.Name] = identity
			if identity.Sequence > maxSequence {
				maxSequence = identity.Sequence
			}
		}

		if len(item.Edges) > c.cfg.MaxAliases {
			return ErrBadSnapshot
		}
		edgeSources := make(map[string]struct{}, len(item.Edges))
		for _, edge := range item.Edges {
			if !validIdentifier(edge.From) || !validIdentifier(edge.To) || edge.Tenant != item.Tenant {
				return ErrBadSnapshot
			}
			if _, duplicated := edgeSources[edge.From]; duplicated {
				return ErrBadSnapshot
			}
			edgeSources[edge.From] = struct{}{}
			state.edges[edge.From] = edge
			state.targets[edge.To] = struct{}{}
			if edge.Sequence > maxSequence {
				maxSequence = edge.Sequence
			}
		}
		if c.hasCycleLocked(state) {
			return ErrBadSnapshot
		}

		pendingNames := make(map[string]struct{}, len(item.Pending))
		for _, entry := range item.Pending {
			if !validIdentifier(entry.Name) || entry.Tenant != item.Tenant || entry.Attempts <= 0 {
				return ErrBadSnapshot
			}
			if _, duplicated := pendingNames[entry.Name]; duplicated {
				return ErrBadSnapshot
			}
			pendingNames[entry.Name] = struct{}{}
			pending := entry
			state.pending[entry.Name] = &pending
			if entry.FirstSeq > maxSequence {
				maxSequence = entry.FirstSeq
			}
		}

		rebuilt[item.Tenant] = state
	}

	c.tenants = rebuilt
	c.seq = maxSequence
	return nil
}
