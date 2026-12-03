package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ScimPatchEvaluator evaluates directory resource patch requests.
type ScimPatchEvaluator struct {
	cfg EvaluatorConfig
	seq int
	mu  sync.Mutex
}

// NewScimPatchEvaluator builds an empty evaluator with the given limits.
func NewScimPatchEvaluator(cfg EvaluatorConfig) *ScimPatchEvaluator {
	return &ScimPatchEvaluator{cfg: cfg}
}

// Config returns the limits the evaluator was built with.
func (e *ScimPatchEvaluator) Config() EvaluatorConfig {
	return e.cfg
}

// CreateResource registers one active directory resource at version 1.
func (e *ScimPatchEvaluator) CreateResource(resourceID, displayName string) (Resource, error) {
	return Resource{}, errNotImplemented
}

// ResourceOf returns one resource copy.
func (e *ScimPatchEvaluator) ResourceOf(resourceID string) (Resource, bool) {
	return Resource{}, false
}

// SetImmutableAttributes replaces the set of immutable scalar attributes.
func (e *ScimPatchEvaluator) SetImmutableAttributes(paths []string) error {
	return errNotImplemented
}

// ImmutableAttributes lists the immutable attributes in ascending order.
func (e *ScimPatchEvaluator) ImmutableAttributes() []string {
	return nil
}

// VersionOf returns the current version of one resource.
func (e *ScimPatchEvaluator) VersionOf(resourceID string) (int, bool) {
	return 0, false
}

// PreviewPatch evaluates one request on a copy without writing the resource.
func (e *ScimPatchEvaluator) PreviewPatch(request PatchRequest) (PatchPreview, error) {
	return PatchPreview{}, errNotImplemented
}

// SubmitPatch commits one request atomically under its version precondition.
func (e *ScimPatchEvaluator) SubmitPatch(request PatchRequest) (PatchResult, error) {
	return PatchResult{}, errNotImplemented
}

// DiscardPreview drops one stored preview.
func (e *ScimPatchEvaluator) DiscardPreview(previewID string) error {
	return errNotImplemented
}

// ResultByIdempotencyKey returns the first committed result of one key.
func (e *ScimPatchEvaluator) ResultByIdempotencyKey(key string) (PatchResult, bool) {
	return PatchResult{}, false
}

// Audit returns the audit trail in sequence order.
func (e *ScimPatchEvaluator) Audit() []EvaluatorAuditEvent {
	return nil
}

// Snapshot exports resources, immutable attributes, previews and results.
func (e *ScimPatchEvaluator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (e *ScimPatchEvaluator) Restore(data []byte) error {
	return errNotImplemented
}
