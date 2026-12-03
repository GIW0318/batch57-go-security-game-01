package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidProcess    = errors.New("invalid process policy")
	ErrProcessExists     = errors.New("process policy already exists")
	ErrProcessNotFound   = errors.New("process policy not found")
	ErrProcessLimit      = errors.New("process limit reached")
	ErrInvalidRegion     = errors.New("invalid memory region")
	ErrRegionExists      = errors.New("memory region already exists")
	ErrRegionLimit       = errors.New("memory region limit reached")
	ErrInvalidTarget     = errors.New("invalid dump target")
	ErrTargetExists      = errors.New("dump target already exists")
	ErrTargetNotFound    = errors.New("dump target not found")
	ErrTargetLimit       = errors.New("dump target limit reached")
	ErrTargetPath        = errors.New("dump target path mismatch")
	ErrTargetReplaced    = errors.New("dump target replaced before write")
	ErrTargetUnverified  = errors.New("dump target not verified")
	ErrDecisionNotFound  = errors.New("dump decision not found")
	ErrDecisionDiscarded = errors.New("dump decision discarded")
	ErrBadSnapshot       = errors.New("malformed dump snapshot")
)

// Memory region classes.
const (
	RegionClassPublic     = "public"
	RegionClassPrivate    = "private"
	RegionClassCredential = "credential"
	RegionClassShared     = "shared"
)

// Discard reasons.
const (
	DiscardPrivileged = "privileged"
	DiscardBudget     = "budget"
)

const snapshotFormat = "gsb/coredump-policy-guard/v1"

// DumpConfig carries the hard limits of the policy guard.
type DumpConfig struct {
	MaxProcesses int
	MaxRegions   int
	MaxTargets   int
	MaxDumpBytes int64
}

// ProcessPolicy is the dump policy of one process.
type ProcessPolicy struct {
	ProcessID  string
	Privileged bool
	AllowDump  bool
}

// Region is one classified memory region of a process.
type Region struct {
	ProcessID string
	RegionID  string
	SizeBytes int64
	Class     string
	Priority  int
}

// DumpTarget is one pre-registered dump destination.
type DumpTarget struct {
	TargetID string
	Path     string
	Version  int
}

// DumpDecision is the sealed trim decision of one process dump.
type DumpDecision struct {
	DecisionID     string
	ProcessID      string
	TargetID       string
	TargetVersion  int
	Discarded      bool
	Reason         string
	KeptRegions    []string
	TrimmedRegions []string
	TotalBytes     int64
	Sealed         bool
}

// DumpResult is the outcome of committing one decision.
type DumpResult struct {
	DecisionID string
	TargetID   string
	Path       string
	Bytes      int64
	Written    bool
	Manifest   []string
}

// CoredumpPolicyGuard decides whether and what a crashing process may dump.
type CoredumpPolicyGuard struct {
	cfg DumpConfig
	mu  sync.Mutex

	processes map[string]ProcessPolicy
	regions   map[string]map[string]Region
	targets   map[string]DumpTarget
	verified  map[string]int
	decisions map[string]DumpDecision
	commits   map[string]DumpResult

	nextDecision uint64
}

type sharedRegionSummary struct {
	size     int64
	priority int
	allowed  bool
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotState struct {
	Config       DumpConfig      `json:"config"`
	Processes    []ProcessPolicy `json:"processes"`
	Regions      []Region        `json:"regions"`
	Targets      []DumpTarget    `json:"targets"`
	Verified     map[string]int  `json:"verified"`
	Decisions    []DumpDecision  `json:"decisions"`
	Commits      []DumpResult    `json:"commits"`
	NextDecision uint64          `json:"nextDecision"`
}

// NewCoredumpPolicyGuard builds an empty guard with the given limits.
func NewCoredumpPolicyGuard(cfg DumpConfig) *CoredumpPolicyGuard {
	return &CoredumpPolicyGuard{
		cfg:       cfg,
		processes: make(map[string]ProcessPolicy),
		regions:   make(map[string]map[string]Region),
		targets:   make(map[string]DumpTarget),
		verified:  make(map[string]int),
		decisions: make(map[string]DumpDecision),
		commits:   make(map[string]DumpResult),
	}
}

// Config returns the limits the guard was built with.
func (g *CoredumpPolicyGuard) Config() DumpConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RegisterProcess records the dump policy of one process.
func (g *CoredumpPolicyGuard) RegisterProcess(processID string, privileged, allowDump bool) (ProcessPolicy, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(processID) == "" {
		return ProcessPolicy{}, ErrInvalidProcess
	}
	if existing, ok := g.processes[processID]; ok {
		if existing.Privileged == privileged && existing.AllowDump == allowDump {
			return existing, nil
		}
		return ProcessPolicy{}, ErrProcessExists
	}
	if len(g.processes) >= g.cfg.MaxProcesses {
		return ProcessPolicy{}, ErrProcessLimit
	}

	policy := ProcessPolicy{ProcessID: processID, Privileged: privileged, AllowDump: allowDump}
	g.processes[processID] = policy
	return policy, nil
}

// RegisterRegion records one classified memory region of a process.
func (g *CoredumpPolicyGuard) RegisterRegion(processID, regionID string, sizeBytes int64, class string, priority int) (Region, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.processes[processID]; !ok {
		return Region{}, ErrProcessNotFound
	}
	if strings.TrimSpace(regionID) == "" || sizeBytes <= 0 || !validRegionClass(class) || priority < 1 || priority > 10 {
		return Region{}, ErrInvalidRegion
	}
	if _, ok := g.regions[processID][regionID]; ok {
		return Region{}, ErrRegionExists
	}
	if g.regionCount() >= g.cfg.MaxRegions {
		return Region{}, ErrRegionLimit
	}

	region := Region{
		ProcessID: processID,
		RegionID:  regionID,
		SizeBytes: sizeBytes,
		Class:     class,
		Priority:  priority,
	}
	if g.regions[processID] == nil {
		g.regions[processID] = make(map[string]Region)
	}
	g.regions[processID][regionID] = region
	return region, nil
}

// RegisterTarget records one dump destination and its path version.
func (g *CoredumpPolicyGuard) RegisterTarget(targetID, path string) (DumpTarget, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(targetID) == "" || strings.TrimSpace(path) == "" {
		return DumpTarget{}, ErrInvalidTarget
	}
	if existing, ok := g.targets[targetID]; ok {
		if existing.Path == path {
			return existing, nil
		}

		existing.Path = path
		existing.Version++
		g.targets[targetID] = existing
		delete(g.verified, targetID)
		return existing, nil
	}
	if len(g.targets) >= g.cfg.MaxTargets {
		return DumpTarget{}, ErrTargetLimit
	}

	target := DumpTarget{TargetID: targetID, Path: path, Version: 1}
	g.targets[targetID] = target
	return target, nil
}

// ValidateTarget verifies that a destination still has its registered path.
func (g *CoredumpPolicyGuard) ValidateTarget(targetID, path string) (DumpTarget, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.targets[targetID]
	if !ok {
		return DumpTarget{}, ErrTargetNotFound
	}
	if path != target.Path {
		return DumpTarget{}, ErrTargetPath
	}
	g.verified[targetID] = target.Version
	return target, nil
}

// EvaluateDump classifies regions and seals the trim decision.
func (g *CoredumpPolicyGuard) EvaluateDump(processID, targetID string) (DumpDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	policy, ok := g.processes[processID]
	if !ok {
		return DumpDecision{}, ErrProcessNotFound
	}
	target, ok := g.targets[targetID]
	if !ok {
		return DumpDecision{}, ErrTargetNotFound
	}
	verifiedVersion, ok := g.verified[targetID]
	if !ok || verifiedVersion != target.Version {
		return DumpDecision{}, ErrTargetUnverified
	}

	decision := g.buildDecision(policy, target)
	g.decisions[decision.DecisionID] = decision
	return cloneDecision(decision), nil
}

// CommitDump writes one sealed decision to its verified target.
func (g *CoredumpPolicyGuard) CommitDump(decisionID string) (DumpResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	decision, ok := g.decisions[decisionID]
	if !ok {
		return DumpResult{}, ErrDecisionNotFound
	}
	if result, ok := g.commits[decisionID]; ok {
		return cloneResult(result), nil
	}
	if decision.Discarded {
		return DumpResult{}, ErrDecisionDiscarded
	}
	if !decision.Sealed {
		return DumpResult{}, ErrDecisionNotFound
	}

	target, ok := g.targets[decision.TargetID]
	if !ok {
		return DumpResult{}, ErrTargetNotFound
	}
	if target.Version != decision.TargetVersion {
		return DumpResult{}, ErrTargetReplaced
	}

	result := DumpResult{
		DecisionID: decision.DecisionID,
		TargetID:   decision.TargetID,
		Path:       target.Path,
		Bytes:      decision.TotalBytes,
		Written:    true,
		Manifest:   cloneStrings(decision.KeptRegions),
	}
	g.commits[decisionID] = result
	return cloneResult(result), nil
}

// DecisionOf returns one sealed decision.
func (g *CoredumpPolicyGuard) DecisionOf(decisionID string) (DumpDecision, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	decision, ok := g.decisions[decisionID]
	if !ok {
		return DumpDecision{}, false
	}
	return cloneDecision(decision), true
}

// TargetOf returns one registered dump target.
func (g *CoredumpPolicyGuard) TargetOf(targetID string) (DumpTarget, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.targets[targetID]
	return target, ok
}

// Snapshot exports processes, regions, targets and decisions.
func (g *CoredumpPolicyGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload, err := json.Marshal(g.snapshotState())
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Checksum: hex.EncodeToString(checksum[:]),
		Payload:  payload,
	}
	return json.Marshal(envelope)
}

// Restore loads a snapshot atomically.
func (g *CoredumpPolicyGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var envelope snapshotEnvelope
	if len(data) == 0 || json.Unmarshal(data, &envelope) != nil ||
		envelope.Format != snapshotFormat || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	checksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(checksum) != sha256.Size {
		return ErrBadSnapshot
	}
	actual := sha256.Sum256(envelope.Payload)
	if !equalBytes(checksum, actual[:]) {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return ErrBadSnapshot
	}
	processes, regions, targets, verified, decisions, commits, err := validateSnapshotState(state)
	if err != nil {
		return ErrBadSnapshot
	}

	g.cfg = state.Config
	g.processes = processes
	g.regions = regions
	g.targets = targets
	g.verified = verified
	g.decisions = decisions
	g.commits = commits
	g.nextDecision = state.NextDecision
	for _, decision := range decisions {
		if suffix, ok := parseDecisionSequence(decision.DecisionID); ok && suffix > g.nextDecision {
			g.nextDecision = suffix
		}
	}
	return nil
}

func (g *CoredumpPolicyGuard) buildDecision(policy ProcessPolicy, target DumpTarget) DumpDecision {
	decision := DumpDecision{
		DecisionID:     g.newDecisionID(),
		ProcessID:      policy.ProcessID,
		TargetID:       target.TargetID,
		TargetVersion:  target.Version,
		KeptRegions:    []string{},
		TrimmedRegions: []string{},
		Sealed:         true,
	}

	localRegions := g.regions[policy.ProcessID]
	if policy.Privileged && !policy.AllowDump {
		decision.Discarded = true
		decision.Reason = DiscardPrivileged
		for regionID := range localRegions {
			decision.TrimmedRegions = append(decision.TrimmedRegions, regionID)
		}
		sort.Strings(decision.TrimmedRegions)
		return decision
	}

	type candidate struct {
		id       string
		size     int64
		priority int
		keep     bool
	}
	candidates := make([]candidate, 0, len(localRegions))
	trimmed := make(map[string]struct{})
	sharedSeen := make(map[string]struct{})

	ids := make([]string, 0, len(localRegions))
	for regionID := range localRegions {
		ids = append(ids, regionID)
	}
	sort.Strings(ids)

	for _, regionID := range ids {
		region := localRegions[regionID]
		switch region.Class {
		case RegionClassCredential:
			trimmed[regionID] = struct{}{}
		case RegionClassShared:
			if _, seen := sharedSeen[regionID]; seen {
				continue
			}
			sharedSeen[regionID] = struct{}{}
			summary := g.summarizeShared(regionID)
			entry := candidate{id: regionID, size: summary.size, priority: summary.priority, keep: summary.allowed}
			candidates = append(candidates, entry)
			if !entry.keep {
				trimmed[regionID] = struct{}{}
			}
		default:
			keep := region.Class == RegionClassPublic || (!policy.Privileged && region.Class == RegionClassPrivate)
			entry := candidate{id: regionID, size: region.SizeBytes, priority: region.Priority, keep: keep}
			candidates = append(candidates, entry)
			if !keep {
				trimmed[regionID] = struct{}{}
			}
		}
	}

	const maxInt64 = int64(^uint64(0) >> 1)
	remainingBytes := func() (int64, bool) {
		var total int64
		for _, entry := range candidates {
			if !entry.keep {
				continue
			}
			if _, isTrimmed := trimmed[entry.id]; isTrimmed {
				continue
			}
			if entry.size > maxInt64-total {
				return maxInt64, true
			}
			total += entry.size
		}
		return total, false
	}

	initialTotal, totalOverflow := remainingBytes()
	budgetApplied := false
	total := initialTotal
	if totalOverflow || total > g.cfg.MaxDumpBytes {
		budgetApplied = true
		trimmable := make([]candidate, 0, len(candidates))
		for _, entry := range candidates {
			if entry.keep {
				trimmable = append(trimmable, entry)
			}
		}
		sort.Slice(trimmable, func(i, j int) bool {
			if trimmable[i].priority != trimmable[j].priority {
				return trimmable[i].priority < trimmable[j].priority
			}
			return trimmable[i].id < trimmable[j].id
		})
		for _, entry := range trimmable {
			if !totalOverflow && total <= g.cfg.MaxDumpBytes {
				break
			}
			trimmed[entry.id] = struct{}{}
			total, totalOverflow = remainingBytes()
		}
	}

	for _, entry := range candidates {
		if _, isTrimmed := trimmed[entry.id]; isTrimmed {
			continue
		}
		decision.KeptRegions = append(decision.KeptRegions, entry.id)
	}
	for regionID := range trimmed {
		decision.TrimmedRegions = append(decision.TrimmedRegions, regionID)
	}
	sort.Strings(decision.KeptRegions)
	sort.Strings(decision.TrimmedRegions)
	decision.TotalBytes = total

	if budgetApplied && (initialTotal > 0 || totalOverflow) && len(decision.KeptRegions) == 0 {
		decision.Discarded = true
		decision.Reason = DiscardBudget
		decision.KeptRegions = []string{}
		decision.TotalBytes = 0
	}
	return decision
}

func (g *CoredumpPolicyGuard) summarizeShared(regionID string) sharedRegionSummary {
	summary := sharedRegionSummary{priority: 11, allowed: true}
	found := false
	for processID, processRegions := range g.regions {
		region, ok := processRegions[regionID]
		if !ok || region.Class != RegionClassShared {
			continue
		}
		policy := g.processes[processID]
		if policy.Privileged {
			summary.allowed = false
		}
		if !found || region.SizeBytes > summary.size {
			summary.size = region.SizeBytes
		}
		if !found || region.Priority < summary.priority {
			summary.priority = region.Priority
		}
		found = true
	}
	return summary
}

func (g *CoredumpPolicyGuard) regionCount() int {
	total := 0
	for _, processRegions := range g.regions {
		total += len(processRegions)
	}
	return total
}

func (g *CoredumpPolicyGuard) newDecisionID() string {
	for {
		g.nextDecision++
		id := fmt.Sprintf("decision-%d", g.nextDecision)
		if _, ok := g.decisions[id]; !ok {
			return id
		}
	}
}

func (g *CoredumpPolicyGuard) snapshotState() snapshotState {
	processes := make([]ProcessPolicy, 0, len(g.processes))
	for _, policy := range g.processes {
		processes = append(processes, policy)
	}
	sort.Slice(processes, func(i, j int) bool { return processes[i].ProcessID < processes[j].ProcessID })

	regions := make([]Region, 0, g.regionCount())
	for _, processRegions := range g.regions {
		for _, region := range processRegions {
			regions = append(regions, region)
		}
	}
	sort.Slice(regions, func(i, j int) bool {
		if regions[i].ProcessID != regions[j].ProcessID {
			return regions[i].ProcessID < regions[j].ProcessID
		}
		return regions[i].RegionID < regions[j].RegionID
	})

	targets := make([]DumpTarget, 0, len(g.targets))
	for _, target := range g.targets {
		targets = append(targets, target)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].TargetID < targets[j].TargetID })

	verified := make(map[string]int, len(g.verified))
	for targetID, version := range g.verified {
		verified[targetID] = version
	}

	decisions := make([]DumpDecision, 0, len(g.decisions))
	for _, decision := range g.decisions {
		decisions = append(decisions, cloneDecision(decision))
	}
	sort.Slice(decisions, func(i, j int) bool { return decisions[i].DecisionID < decisions[j].DecisionID })

	commits := make([]DumpResult, 0, len(g.commits))
	for _, result := range g.commits {
		commits = append(commits, cloneResult(result))
	}
	sort.Slice(commits, func(i, j int) bool { return commits[i].DecisionID < commits[j].DecisionID })

	return snapshotState{
		Config:       g.cfg,
		Processes:    processes,
		Regions:      regions,
		Targets:      targets,
		Verified:     verified,
		Decisions:    decisions,
		Commits:      commits,
		NextDecision: g.nextDecision,
	}
}

func validateSnapshotState(state snapshotState) (map[string]ProcessPolicy, map[string]map[string]Region, map[string]DumpTarget, map[string]int, map[string]DumpDecision, map[string]DumpResult, error) {
	processes := make(map[string]ProcessPolicy, len(state.Processes))
	if exceedsLimit(len(state.Processes), state.Config.MaxProcesses) {
		return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
	}
	for _, policy := range state.Processes {
		if strings.TrimSpace(policy.ProcessID) == "" {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := processes[policy.ProcessID]; ok {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		processes[policy.ProcessID] = policy
	}

	regions := make(map[string]map[string]Region, len(processes))
	if exceedsLimit(len(state.Regions), state.Config.MaxRegions) {
		return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
	}
	for _, region := range state.Regions {
		if _, ok := processes[region.ProcessID]; !ok || strings.TrimSpace(region.RegionID) == "" ||
			region.SizeBytes <= 0 || !validRegionClass(region.Class) || region.Priority < 1 || region.Priority > 10 {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		if regions[region.ProcessID] == nil {
			regions[region.ProcessID] = make(map[string]Region)
		}
		if _, ok := regions[region.ProcessID][region.RegionID]; ok {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		regions[region.ProcessID][region.RegionID] = region
	}

	targets := make(map[string]DumpTarget, len(state.Targets))
	if exceedsLimit(len(state.Targets), state.Config.MaxTargets) {
		return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
	}
	for _, target := range state.Targets {
		if strings.TrimSpace(target.TargetID) == "" || strings.TrimSpace(target.Path) == "" || target.Version < 1 {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := targets[target.TargetID]; ok {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		targets[target.TargetID] = target
	}

	verified := make(map[string]int, len(state.Verified))
	for targetID, version := range state.Verified {
		if _, ok := targets[targetID]; !ok || version < 1 || version > targets[targetID].Version {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		verified[targetID] = version
	}

	decisions := make(map[string]DumpDecision, len(state.Decisions))
	for _, decision := range state.Decisions {
		if !validDecision(decision, processes, targets, regions) {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := decisions[decision.DecisionID]; ok {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		decisions[decision.DecisionID] = cloneDecision(decision)
	}

	commits := make(map[string]DumpResult, len(state.Commits))
	for _, result := range state.Commits {
		decision, ok := decisions[result.DecisionID]
		if !ok || decision.Discarded || !result.Written || result.TargetID != decision.TargetID ||
			result.Bytes != decision.TotalBytes || !sameStrings(result.Manifest, decision.KeptRegions) {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		target, ok := targets[result.TargetID]
		if !ok || (decision.TargetVersion == target.Version && result.Path != target.Path) {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := commits[result.DecisionID]; ok {
			return nil, nil, nil, nil, nil, nil, ErrBadSnapshot
		}
		commits[result.DecisionID] = cloneResult(result)
	}

	return processes, regions, targets, verified, decisions, commits, nil
}

func validDecision(decision DumpDecision, processes map[string]ProcessPolicy, targets map[string]DumpTarget, regions map[string]map[string]Region) bool {
	if strings.TrimSpace(decision.DecisionID) == "" || !decision.Sealed {
		return false
	}
	policy, ok := processes[decision.ProcessID]
	if !ok {
		return false
	}
	target, ok := targets[decision.TargetID]
	if !ok || decision.TargetVersion < 1 || decision.TargetVersion > target.Version {
		return false
	}
	if !sortedUnique(decision.KeptRegions) || !sortedUnique(decision.TrimmedRegions) {
		return false
	}
	for _, regionID := range decision.KeptRegions {
		if _, ok := regions[policy.ProcessID][regionID]; !ok {
			return false
		}
	}
	for _, regionID := range decision.TrimmedRegions {
		if _, ok := regions[policy.ProcessID][regionID]; !ok {
			return false
		}
	}
	kept := make(map[string]struct{}, len(decision.KeptRegions))
	for _, regionID := range decision.KeptRegions {
		kept[regionID] = struct{}{}
	}
	for _, regionID := range decision.TrimmedRegions {
		if _, ok := kept[regionID]; ok {
			return false
		}
	}
	if decision.TotalBytes < 0 {
		return false
	}
	if decision.Discarded {
		if decision.Reason != DiscardPrivileged && decision.Reason != DiscardBudget {
			return false
		}
		return len(decision.KeptRegions) == 0 && decision.TotalBytes == 0
	}
	return true
}

func validRegionClass(class string) bool {
	switch class {
	case RegionClassPublic, RegionClassPrivate, RegionClassCredential, RegionClassShared:
		return true
	default:
		return false
	}
}

func exceedsLimit(count, limit int) bool {
	if count == 0 {
		return false
	}
	return limit <= 0 || count > limit
}

func sortedUnique(ids []string) bool {
	for index, id := range ids {
		if strings.TrimSpace(id) == "" {
			return false
		}
		if index > 0 && ids[index-1] >= id {
			return false
		}
	}
	return true
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func equalBytes(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	var difference byte
	for index := range left {
		difference |= left[index] ^ right[index]
	}
	return difference == 0
}

func cloneDecision(decision DumpDecision) DumpDecision {
	decision.KeptRegions = cloneStrings(decision.KeptRegions)
	decision.TrimmedRegions = cloneStrings(decision.TrimmedRegions)
	return decision
}

func cloneResult(result DumpResult) DumpResult {
	result.Manifest = cloneStrings(result.Manifest)
	return result
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func parseDecisionSequence(decisionID string) (uint64, bool) {
	const prefix = "decision-"
	if !strings.HasPrefix(decisionID, prefix) {
		return 0, false
	}
	value, err := strconv.ParseUint(strings.TrimPrefix(decisionID, prefix), 10, 64)
	if err != nil {
		return 0, false
	}
	return value, true
}
