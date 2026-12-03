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
	ErrInvalidResource     = errors.New("invalid resource")
	ErrResourceExists      = errors.New("resource already exists")
	ErrResourceNotFound    = errors.New("resource not found")
	ErrResourceLimit       = errors.New("resource limit reached")
	ErrVersionConflict     = errors.New("base version conflict")
	ErrOperationLimit      = errors.New("operation count outside range")
	ErrPathTooDeep         = errors.New("path exceeds depth limit")
	ErrUnknownPath         = errors.New("unknown attribute path")
	ErrImmutableAttribute  = errors.New("attribute is immutable")
	ErrInvalidOperation    = errors.New("invalid patch operation")
	ErrInvalidRequest      = errors.New("invalid patch request")
	ErrPathNotFound        = errors.New("filtered array member not found")
	ErrPreviewNotFound     = errors.New("preview not found")
	ErrPreviewLimit        = errors.New("preview limit reached")
	ErrIdempotencyConflict = errors.New("idempotency key reused with different request")
	ErrBadSnapshot         = errors.New("malformed evaluator snapshot")
)

// Operation outcomes.
const (
	OutcomeApplied = "applied"
	OutcomeNoOp    = "noop"
)

const (
	pathDisplayName = "displayName"
	pathExternalID  = "externalId"
	pathNickName    = "nickName"
	pathActive      = "active"
	pathWorkEmail   = `emails[type eq "work"].value`
	pathHomeEmail   = `emails[type eq "home"].value`
)

const (
	auditActionPreview = "preview"
	auditActionSubmit  = "submit"
	auditActionDiscard = "discard"
	auditActionReject  = "reject"
)

// EvaluatorConfig carries the hard limits of the evaluator.
type EvaluatorConfig struct {
	MaxOperations int
	MaxPathDepth  int
	MaxPreviews   int
	MaxResources  int
}

// Email is one directory resource email member.
type Email struct {
	Type  string
	Value string
}

// Resource is one directory resource under patch evaluation.
type Resource struct {
	ID          string
	DisplayName string
	ExternalID  string
	NickName    string
	Emails      []Email
	Active      bool
	Version     int
}

// PatchOperation is one add, replace or remove instruction.
type PatchOperation struct {
	Op    string
	Path  string
	Value string
}

// PatchRequest is one patch submitted against a resource version.
type PatchRequest struct {
	ResourceID     string
	BaseVersion    int
	IdempotencyKey string
	Operations     []PatchOperation
}

// OperationOutcome reports how one operation was classified.
type OperationOutcome struct {
	Index   int
	Path    string
	Outcome string
}

// PatchPreview is the trial result of one patch request.
type PatchPreview struct {
	PreviewID string
	Resource  Resource
	Version   int
	Outcomes  []OperationOutcome
}

// PatchResult is the committed outcome of one patch request.
type PatchResult struct {
	Resource Resource
	Version  int
	Applied  int
	NoOps    int
	Replayed bool
}

// EvaluatorAuditEvent is one audit trail entry.
type EvaluatorAuditEvent struct {
	Seq        int
	Action     string
	ResourceID string
	Detail     string
}

type storedIdempotentResult struct {
	Request PatchRequest
	Result  PatchResult
}

type evaluatorSnapshot struct {
	FormatVersion     int                        `json:"formatVersion"`
	Seq               int                        `json:"seq"`
	NextPreview       int                        `json:"nextPreview"`
	Resources         []Resource                 `json:"resources"`
	Immutable         []string                   `json:"immutableAttributes"`
	Previews          []PatchPreview             `json:"previews"`
	IdempotentResults []snapshotIdempotentResult `json:"idempotentResults"`
	Audit             []EvaluatorAuditEvent      `json:"audit"`
}

type snapshotIdempotentResult struct {
	Key     string       `json:"key"`
	Request PatchRequest `json:"request"`
	Result  PatchResult  `json:"result"`
}

// ScimPatchEvaluator evaluates directory resource patch requests.
type ScimPatchEvaluator struct {
	cfg         EvaluatorConfig
	seq         int
	nextPreview int
	mu          sync.Mutex

	resources    map[string]Resource
	displayNames map[string]struct{}
	immutable    map[string]struct{}
	previews     map[string]PatchPreview
	results      map[string]storedIdempotentResult
	audit        []EvaluatorAuditEvent
}

// NewScimPatchEvaluator builds an empty evaluator with the given limits.
func NewScimPatchEvaluator(cfg EvaluatorConfig) *ScimPatchEvaluator {
	return &ScimPatchEvaluator{
		cfg:          cfg,
		resources:    make(map[string]Resource),
		displayNames: make(map[string]struct{}),
		immutable:    make(map[string]struct{}),
		previews:     make(map[string]PatchPreview),
		results:      make(map[string]storedIdempotentResult),
	}
}

// Config returns the limits the evaluator was built with.
func (e *ScimPatchEvaluator) Config() EvaluatorConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// CreateResource registers one active directory resource at version 1.
func (e *ScimPatchEvaluator) CreateResource(resourceID, displayName string) (Resource, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if strings.TrimSpace(resourceID) == "" || strings.TrimSpace(displayName) == "" {
		return Resource{}, ErrInvalidResource
	}
	if _, ok := e.resources[resourceID]; ok {
		return Resource{}, ErrResourceExists
	}
	if _, ok := e.displayNames[displayName]; ok {
		return Resource{}, ErrResourceExists
	}
	if len(e.resources) >= e.cfg.MaxResources {
		return Resource{}, ErrResourceLimit
	}

	resource := Resource{
		ID:          resourceID,
		DisplayName: displayName,
		Active:      true,
		Version:     1,
	}
	e.resources[resourceID] = cloneResource(resource)
	e.displayNames[displayName] = struct{}{}
	return cloneResource(resource), nil
}

// ResourceOf returns one resource copy.
func (e *ScimPatchEvaluator) ResourceOf(resourceID string) (Resource, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	resource, ok := e.resources[resourceID]
	if !ok {
		return Resource{}, false
	}
	return cloneResource(resource), true
}

// SetImmutableAttributes replaces the set of immutable scalar attributes.
func (e *ScimPatchEvaluator) SetImmutableAttributes(paths []string) error {
	next := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if !isScalarPath(path) {
			return ErrUnknownPath
		}
		next[path] = struct{}{}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.immutable = next
	return nil
}

// ImmutableAttributes lists the immutable attributes in ascending order.
func (e *ScimPatchEvaluator) ImmutableAttributes() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.immutablePathsLocked()
}

// VersionOf returns the current version of one resource.
func (e *ScimPatchEvaluator) VersionOf(resourceID string) (int, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	resource, ok := e.resources[resourceID]
	if !ok {
		return 0, false
	}
	return resource.Version, true
}

// PreviewPatch evaluates one request on a copy without writing the resource.
func (e *ScimPatchEvaluator) PreviewPatch(request PatchRequest) (PatchPreview, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	resource, outcomes, err := e.evaluateLocked(request)
	if err != nil {
		e.rejectLocked(request.ResourceID, err)
		return PatchPreview{}, err
	}
	if len(e.previews) >= e.cfg.MaxPreviews {
		e.rejectLocked(request.ResourceID, ErrPreviewLimit)
		return PatchPreview{}, ErrPreviewLimit
	}

	previewID := e.nextPreviewIDLocked()
	preview := PatchPreview{
		PreviewID: previewID,
		Resource:  cloneResource(resource),
		Version:   resource.Version,
		Outcomes:  cloneOutcomes(outcomes),
	}
	e.previews[previewID] = clonePreview(preview)
	e.appendAuditLocked(auditActionPreview, request.ResourceID, previewID)
	return clonePreview(preview), nil
}

// SubmitPatch commits one request atomically under its version precondition.
func (e *ScimPatchEvaluator) SubmitPatch(request PatchRequest) (PatchResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if strings.TrimSpace(request.IdempotencyKey) == "" {
		e.rejectLocked(request.ResourceID, ErrInvalidRequest)
		return PatchResult{}, ErrInvalidRequest
	}

	if stored, ok := e.results[request.IdempotencyKey]; ok {
		if !requestsEqual(stored.Request, request) {
			e.rejectLocked(request.ResourceID, ErrIdempotencyConflict)
			return PatchResult{}, ErrIdempotencyConflict
		}
		result := cloneResult(stored.Result)
		result.Replayed = true
		e.appendAuditLocked(auditActionSubmit, request.ResourceID, "replayed:"+request.IdempotencyKey)
		return result, nil
	}

	resource, outcomes, err := e.evaluateLocked(request)
	if err != nil {
		e.rejectLocked(request.ResourceID, err)
		return PatchResult{}, err
	}

	result := buildResult(resource, outcomes)
	if result.Applied > 0 {
		result.Version++
		result.Resource.Version = result.Version
	}

	e.resources[request.ResourceID] = cloneResource(result.Resource)
	e.rebuildDisplayNamesLocked()
	e.results[request.IdempotencyKey] = storedIdempotentResult{
		Request: cloneRequest(request),
		Result:  cloneResult(result),
	}
	e.appendAuditLocked(auditActionSubmit, request.ResourceID, request.IdempotencyKey)
	return cloneResult(result), nil
}

// DiscardPreview drops one stored preview.
func (e *ScimPatchEvaluator) DiscardPreview(previewID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.previews[previewID]; !ok {
		e.rejectLocked("", ErrPreviewNotFound)
		return ErrPreviewNotFound
	}
	delete(e.previews, previewID)
	e.appendAuditLocked(auditActionDiscard, "", previewID)
	return nil
}

// ResultByIdempotencyKey returns the first committed result of one key.
func (e *ScimPatchEvaluator) ResultByIdempotencyKey(key string) (PatchResult, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	stored, ok := e.results[key]
	if !ok {
		return PatchResult{}, false
	}
	return cloneResult(stored.Result), true
}

// Audit returns the audit trail in sequence order.
func (e *ScimPatchEvaluator) Audit() []EvaluatorAuditEvent {
	e.mu.Lock()
	defer e.mu.Unlock()

	audit := make([]EvaluatorAuditEvent, len(e.audit))
	copy(audit, e.audit)
	return audit
}

// Snapshot exports resources, immutable attributes, previews, idempotent
// results and the audit trail.
func (e *ScimPatchEvaluator) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	resourceIDs := make([]string, 0, len(e.resources))
	for id := range e.resources {
		resourceIDs = append(resourceIDs, id)
	}
	sort.Strings(resourceIDs)

	resources := make([]Resource, 0, len(resourceIDs))
	for _, id := range resourceIDs {
		resources = append(resources, cloneResource(e.resources[id]))
	}

	previewIDs := make([]string, 0, len(e.previews))
	for id := range e.previews {
		previewIDs = append(previewIDs, id)
	}
	sort.Strings(previewIDs)

	previews := make([]PatchPreview, 0, len(previewIDs))
	for _, id := range previewIDs {
		previews = append(previews, clonePreview(e.previews[id]))
	}

	keys := make([]string, 0, len(e.results))
	for key := range e.results {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	results := make([]snapshotIdempotentResult, 0, len(keys))
	for _, key := range keys {
		stored := e.results[key]
		results = append(results, snapshotIdempotentResult{
			Key:     key,
			Request: cloneRequest(stored.Request),
			Result:  cloneResult(stored.Result),
		})
	}

	snapshot := evaluatorSnapshot{
		FormatVersion:     1,
		Seq:               e.seq,
		NextPreview:       e.nextPreview,
		Resources:         resources,
		Immutable:         e.immutablePathsLocked(),
		Previews:          previews,
		IdempotentResults: results,
		Audit:             append([]EvaluatorAuditEvent(nil), e.audit...),
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (e *ScimPatchEvaluator) Restore(data []byte) error {
	var snapshot evaluatorSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.FormatVersion != 1 {
		return ErrBadSnapshot
	}

	restored, err := e.validateSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.resources = restored.resources
	e.displayNames = restored.displayNames
	e.immutable = restored.immutable
	e.previews = restored.previews
	e.results = restored.results
	e.audit = restored.audit
	e.seq = restored.seq
	e.nextPreview = restored.nextPreview
	return nil
}

type restoredState struct {
	resources    map[string]Resource
	displayNames map[string]struct{}
	immutable    map[string]struct{}
	previews     map[string]PatchPreview
	results      map[string]storedIdempotentResult
	audit        []EvaluatorAuditEvent
	seq          int
	nextPreview  int
}

func (e *ScimPatchEvaluator) validateSnapshot(snapshot evaluatorSnapshot) (restoredState, error) {
	e.mu.Lock()
	cfg := e.cfg
	e.mu.Unlock()

	if len(snapshot.Resources) > cfg.MaxResources ||
		len(snapshot.Previews) > cfg.MaxPreviews ||
		snapshot.NextPreview < 0 {
		return restoredState{}, ErrBadSnapshot
	}

	state := restoredState{
		resources:    make(map[string]Resource, len(snapshot.Resources)),
		displayNames: make(map[string]struct{}, len(snapshot.Resources)),
		immutable:    make(map[string]struct{}, len(snapshot.Immutable)),
		previews:     make(map[string]PatchPreview, len(snapshot.Previews)),
		results:      make(map[string]storedIdempotentResult, len(snapshot.IdempotentResults)),
		audit:        append([]EvaluatorAuditEvent(nil), snapshot.Audit...),
		seq:          snapshot.Seq,
		nextPreview:  snapshot.NextPreview,
	}

	for _, resource := range snapshot.Resources {
		if strings.TrimSpace(resource.ID) == "" ||
			resource.Version < 1 {
			return restoredState{}, ErrBadSnapshot
		}
		if _, ok := state.resources[resource.ID]; ok {
			return restoredState{}, ErrBadSnapshot
		}
		if err := validateEmails(resource.Emails); err != nil {
			return restoredState{}, err
		}
		state.resources[resource.ID] = cloneResource(resource)
		state.displayNames[resource.DisplayName] = struct{}{}
	}

	for _, path := range snapshot.Immutable {
		if !isScalarPath(path) {
			return restoredState{}, ErrBadSnapshot
		}
		if _, ok := state.immutable[path]; ok {
			return restoredState{}, ErrBadSnapshot
		}
		state.immutable[path] = struct{}{}
	}

	for _, preview := range snapshot.Previews {
		if preview.PreviewID == "" || preview.Version < 1 ||
			preview.Version != preview.Resource.Version {
			return restoredState{}, ErrBadSnapshot
		}
		if _, ok := state.previews[preview.PreviewID]; ok {
			return restoredState{}, ErrBadSnapshot
		}
		if strings.TrimSpace(preview.Resource.ID) == "" ||
			!validOutcomes(preview.Outcomes) {
			return restoredState{}, ErrBadSnapshot
		}
		if err := validateEmails(preview.Resource.Emails); err != nil {
			return restoredState{}, err
		}
		state.previews[preview.PreviewID] = clonePreview(preview)
	}

	for _, item := range snapshot.IdempotentResults {
		if strings.TrimSpace(item.Key) == "" ||
			item.Request.IdempotencyKey != item.Key ||
			item.Result.Replayed {
			return restoredState{}, ErrBadSnapshot
		}
		if _, ok := state.results[item.Key]; ok {
			return restoredState{}, ErrBadSnapshot
		}
		if err := validateStoredResult(item); err != nil {
			return restoredState{}, err
		}
		state.results[item.Key] = storedIdempotentResult{
			Request: cloneRequest(item.Request),
			Result:  cloneResult(item.Result),
		}
	}

	if err := validateAudit(snapshot.Audit, snapshot.Seq); err != nil {
		return restoredState{}, err
	}
	return state, nil
}

func validateStoredResult(item snapshotIdempotentResult) error {
	if item.Request.ResourceID == "" ||
		len(item.Request.Operations) == 0 ||
		item.Request.BaseVersion < 1 ||
		item.Result.Version < 1 ||
		item.Result.Resource.Version != item.Result.Version ||
		item.Result.Applied < 0 ||
		item.Result.NoOps < 0 ||
		item.Result.Applied+item.Result.NoOps != len(item.Request.Operations) {
		return ErrBadSnapshot
	}
	if strings.TrimSpace(item.Result.Resource.ID) == "" {
		return ErrBadSnapshot
	}
	return validateEmails(item.Result.Resource.Emails)
}

func validateEmails(emails []Email) error {
	seen := make(map[string]struct{}, len(emails))
	for _, email := range emails {
		if email.Type != "work" && email.Type != "home" {
			return ErrBadSnapshot
		}
		if _, ok := seen[email.Type]; ok {
			return ErrBadSnapshot
		}
		seen[email.Type] = struct{}{}
	}
	return nil
}

func validOutcomes(outcomes []OperationOutcome) bool {
	for index, outcome := range outcomes {
		if outcome.Index != index {
			return false
		}
		if outcome.Path == "" {
			return false
		}
		if outcome.Outcome != OutcomeApplied && outcome.Outcome != OutcomeNoOp {
			return false
		}
	}
	return true
}

func validateAudit(audit []EvaluatorAuditEvent, seq int) error {
	if len(audit) == 0 {
		if seq != 0 {
			return ErrBadSnapshot
		}
		return nil
	}
	for index, event := range audit {
		if event.Seq != index+1 || event.Action == "" {
			return ErrBadSnapshot
		}
	}
	if seq != len(audit) {
		return ErrBadSnapshot
	}
	return nil
}

func (e *ScimPatchEvaluator) evaluateLocked(request PatchRequest) (Resource, []OperationOutcome, error) {
	if len(request.Operations) == 0 {
		return Resource{}, nil, ErrInvalidRequest
	}
	if len(request.Operations) > e.cfg.MaxOperations {
		return Resource{}, nil, ErrOperationLimit
	}

	current, ok := e.resources[request.ResourceID]
	if !ok {
		return Resource{}, nil, ErrResourceNotFound
	}
	if request.BaseVersion != current.Version {
		return Resource{}, nil, ErrVersionConflict
	}

	resource := cloneResource(current)
	outcomes := make([]OperationOutcome, 0, len(request.Operations))
	for index, operation := range request.Operations {
		classification, err := applyOperation(&resource, operation, e.immutable, e.cfg.MaxPathDepth)
		if err != nil {
			return Resource{}, nil, err
		}
		outcomes = append(outcomes, OperationOutcome{
			Index:   index,
			Path:    operation.Path,
			Outcome: classification,
		})
	}
	return resource, outcomes, nil
}

func applyOperation(resource *Resource, operation PatchOperation, immutable map[string]struct{}, maxPathDepth int) (string, error) {
	switch operation.Op {
	case "add", "replace", "remove":
	default:
		return "", ErrInvalidOperation
	}

	kind, _, err := classifyPath(operation.Path, maxPathDepth)
	if err != nil {
		return "", err
	}
	if _, ok := immutable[operation.Path]; ok {
		return "", ErrImmutableAttribute
	}

	switch kind {
	case pathDisplayName:
		return applyStringScalar(&resource.DisplayName, operation)
	case pathExternalID:
		return applyStringScalar(&resource.ExternalID, operation)
	case pathNickName:
		return applyStringScalar(&resource.NickName, operation)
	case pathActive:
		return applyActive(resource, operation)
	case pathWorkEmail:
		return applyFilteredEmail(resource, "work", operation)
	case pathHomeEmail:
		return applyFilteredEmail(resource, "home", operation)
	default:
		return "", ErrUnknownPath
	}
}

func classifyPath(path string, maxPathDepth int) (string, int, error) {
	depth := countPathSegments(path)
	if depth > maxPathDepth {
		return "", depth, ErrPathTooDeep
	}
	switch path {
	case pathDisplayName, pathExternalID, pathNickName, pathActive,
		pathWorkEmail, pathHomeEmail:
		return path, depth, nil
	default:
		return "", depth, ErrUnknownPath
	}
}

func countPathSegments(path string) int {
	if path == "" {
		return 0
	}
	segments := 1
	insideBrackets := 0
	insideQuotes := false
	escaped := false
	for _, r := range path {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case r == '"':
			insideQuotes = !insideQuotes
		case insideQuotes:
		case r == '[':
			insideBrackets++
		case r == ']':
			if insideBrackets > 0 {
				insideBrackets--
			}
		case r == '.' && insideBrackets == 0:
			segments++
		}
	}
	return segments
}

func applyStringScalar(current *string, operation PatchOperation) (string, error) {
	var next string
	switch operation.Op {
	case "add", "replace":
		next = operation.Value
	case "remove":
		next = ""
	}
	if *current == next {
		return OutcomeNoOp, nil
	}
	*current = next
	return OutcomeApplied, nil
}

func applyActive(resource *Resource, operation PatchOperation) (string, error) {
	next := false
	if operation.Op != "remove" {
		switch operation.Value {
		case "true":
			next = true
		case "false":
			next = false
		default:
			return "", ErrInvalidOperation
		}
	}
	if resource.Active == next {
		return OutcomeNoOp, nil
	}
	resource.Active = next
	return OutcomeApplied, nil
}

func applyFilteredEmail(resource *Resource, emailType string, operation PatchOperation) (string, error) {
	index := -1
	for i := range resource.Emails {
		if resource.Emails[i].Type == emailType {
			index = i
			break
		}
	}

	switch operation.Op {
	case "add":
		if index < 0 {
			resource.Emails = append(resource.Emails, Email{Type: emailType, Value: operation.Value})
			return OutcomeApplied, nil
		}
		if resource.Emails[index].Value == operation.Value {
			return OutcomeNoOp, nil
		}
		resource.Emails[index].Value = operation.Value
		return OutcomeApplied, nil
	case "replace":
		if index < 0 {
			return "", ErrPathNotFound
		}
		if resource.Emails[index].Value == operation.Value {
			return OutcomeNoOp, nil
		}
		resource.Emails[index].Value = operation.Value
		return OutcomeApplied, nil
	case "remove":
		if index < 0 {
			return OutcomeNoOp, nil
		}
		resource.Emails = append(resource.Emails[:index], resource.Emails[index+1:]...)
		return OutcomeApplied, nil
	default:
		return "", ErrInvalidOperation
	}
}

func buildResult(resource Resource, outcomes []OperationOutcome) PatchResult {
	result := PatchResult{
		Resource: cloneResource(resource),
		Version:  resource.Version,
	}
	for _, outcome := range outcomes {
		switch outcome.Outcome {
		case OutcomeApplied:
			result.Applied++
		case OutcomeNoOp:
			result.NoOps++
		}
	}
	return result
}

func (e *ScimPatchEvaluator) nextPreviewIDLocked() string {
	for {
		e.nextPreview++
		id := "pv-" + strconv.Itoa(e.nextPreview)
		if _, exists := e.previews[id]; !exists {
			return id
		}
	}
}

func (e *ScimPatchEvaluator) appendAuditLocked(action, resourceID, detail string) {
	e.seq++
	e.audit = append(e.audit, EvaluatorAuditEvent{
		Seq:        e.seq,
		Action:     action,
		ResourceID: resourceID,
		Detail:     detail,
	})
}

func (e *ScimPatchEvaluator) rejectLocked(resourceID string, err error) {
	e.appendAuditLocked(auditActionReject, resourceID, err.Error())
}

func (e *ScimPatchEvaluator) immutablePathsLocked() []string {
	paths := make([]string, 0, len(e.immutable))
	for path := range e.immutable {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func (e *ScimPatchEvaluator) rebuildDisplayNamesLocked() {
	e.displayNames = make(map[string]struct{}, len(e.resources))
	for _, resource := range e.resources {
		e.displayNames[resource.DisplayName] = struct{}{}
	}
}

func isScalarPath(path string) bool {
	switch path {
	case pathDisplayName, pathExternalID, pathNickName, pathActive:
		return true
	default:
		return false
	}
}

func cloneResource(resource Resource) Resource {
	clone := resource
	if resource.Emails != nil {
		clone.Emails = make([]Email, len(resource.Emails))
		copy(clone.Emails, resource.Emails)
	}
	return clone
}

func clonePreview(preview PatchPreview) PatchPreview {
	clone := preview
	clone.Resource = cloneResource(preview.Resource)
	clone.Outcomes = cloneOutcomes(preview.Outcomes)
	return clone
}

func cloneOutcomes(outcomes []OperationOutcome) []OperationOutcome {
	if outcomes == nil {
		return nil
	}
	clone := make([]OperationOutcome, len(outcomes))
	copy(clone, outcomes)
	return clone
}

func cloneResult(result PatchResult) PatchResult {
	clone := result
	clone.Resource = cloneResource(result.Resource)
	return clone
}

func cloneRequest(request PatchRequest) PatchRequest {
	clone := request
	if request.Operations != nil {
		clone.Operations = make([]PatchOperation, len(request.Operations))
		copy(clone.Operations, request.Operations)
	}
	return clone
}

func requestsEqual(left, right PatchRequest) bool {
	if left.ResourceID != right.ResourceID ||
		left.BaseVersion != right.BaseVersion ||
		left.IdempotencyKey != right.IdempotencyKey ||
		len(left.Operations) != len(right.Operations) {
		return false
	}
	for index := range left.Operations {
		if left.Operations[index] != right.Operations[index] {
			return false
		}
	}
	return true
}
