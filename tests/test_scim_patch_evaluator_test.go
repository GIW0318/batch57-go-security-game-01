package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-safety-auth-13"
)

const (
	workEmail = `emails[type eq "work"].value`
	homeEmail = `emails[type eq "home"].value`
)

func evaluatorConfig() impl.EvaluatorConfig {
	return impl.EvaluatorConfig{
		MaxOperations: 8,
		MaxPathDepth:  2,
		MaxPreviews:   8,
		MaxResources:  8,
	}
}

func createResource(t *testing.T, e *impl.ScimPatchEvaluator, resourceID, displayName string) impl.Resource {
	t.Helper()
	resource, err := e.CreateResource(resourceID, displayName)
	if err != nil {
		t.Fatalf("CreateResource(%q, %q) failed: %v", resourceID, displayName, err)
	}
	return resource
}

func submitPatch(t *testing.T, e *impl.ScimPatchEvaluator, request impl.PatchRequest) impl.PatchResult {
	t.Helper()
	result, err := e.SubmitPatch(request)
	if err != nil {
		t.Fatalf("SubmitPatch(%q, v%d) failed: %v", request.ResourceID, request.BaseVersion, err)
	}
	return result
}

func requireResource(t *testing.T, e *impl.ScimPatchEvaluator, resourceID string) impl.Resource {
	t.Helper()
	resource, ok := e.ResourceOf(resourceID)
	if !ok {
		t.Fatalf("ResourceOf(%q) not found", resourceID)
	}
	return resource
}

func TestCreateResourceValidation(t *testing.T) {
	e := impl.NewScimPatchEvaluator(impl.EvaluatorConfig{
		MaxOperations: 8,
		MaxPathDepth:  2,
		MaxPreviews:   4,
		MaxResources:  1,
	})
	if _, err := e.CreateResource(" ", "Alice"); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank resource id error = %v, want ErrInvalidResource", err)
	}
	if _, err := e.CreateResource("u1", " "); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank display name error = %v, want ErrInvalidResource", err)
	}
	resource := createResource(t, e, "u1", "Alice")
	if resource.Version != 1 || !resource.Active || resource.DisplayName != "Alice" {
		t.Fatalf("created resource = %+v, want version 1 active Alice", resource)
	}
	if _, err := e.CreateResource("u1", "Other"); !errors.Is(err, impl.ErrResourceExists) {
		t.Fatalf("duplicate resource error = %v, want ErrResourceExists", err)
	}
	if _, err := e.CreateResource("u2", "Bob"); !errors.Is(err, impl.ErrResourceLimit) {
		t.Fatalf("resource over limit error = %v, want ErrResourceLimit", err)
	}
}

func TestVersionOfAndResourceOf(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	version, ok := e.VersionOf("u1")
	if !ok || version != 1 {
		t.Fatalf("VersionOf(u1) = %d, %v; want 1", version, ok)
	}
	if version, ok := e.VersionOf("u-missing"); ok || version != 0 {
		t.Fatalf("VersionOf(unknown) = %d, %v; want 0, false", version, ok)
	}
	resource := requireResource(t, e, "u1")
	if resource.ID != "u1" || resource.Active != true {
		t.Fatalf("resource = %+v, want active u1", resource)
	}
	if _, ok := e.ResourceOf("u-missing"); ok {
		t.Fatalf("unknown resource resolved")
	}
}

func TestSetImmutableAttributesValidation(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	if err := e.SetImmutableAttributes([]string{"externalId"}); err != nil {
		t.Fatalf("SetImmutableAttributes failed: %v", err)
	}
	immutable := e.ImmutableAttributes()
	if len(immutable) != 1 || immutable[0] != "externalId" {
		t.Fatalf("immutable = %v, want [externalId]", immutable)
	}
	if err := e.SetImmutableAttributes([]string{"unknownAttr"}); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("unknown immutable path error = %v, want ErrUnknownPath", err)
	}
	if err := e.SetImmutableAttributes([]string{workEmail}); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("array immutable path error = %v, want ErrUnknownPath", err)
	}
	if err := e.SetImmutableAttributes([]string{"nickName", "displayName"}); err != nil {
		t.Fatalf("replace immutable set failed: %v", err)
	}
	immutable = e.ImmutableAttributes()
	if len(immutable) != 2 || immutable[0] != "displayName" || immutable[1] != "nickName" {
		t.Fatalf("immutable = %v, want [displayName nickName]", immutable)
	}
}

func TestPreviewDoesNotChangeVersion(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	preview, err := e.PreviewPatch(impl.PatchRequest{
		ResourceID:  "u1",
		BaseVersion: 1,
		Operations:  []impl.PatchOperation{{Op: "replace", Path: "displayName", Value: "Alicia"}},
	})
	if err != nil {
		t.Fatalf("PreviewPatch failed: %v", err)
	}
	if preview.PreviewID == "" || preview.Version != 1 {
		t.Fatalf("preview = %+v, want non-empty id at version 1", preview)
	}
	if preview.Resource.DisplayName != "Alicia" {
		t.Fatalf("preview display name = %q, want Alicia", preview.Resource.DisplayName)
	}
	if len(preview.Outcomes) != 1 || preview.Outcomes[0].Outcome != impl.OutcomeApplied {
		t.Fatalf("preview outcomes = %+v, want one applied", preview.Outcomes)
	}
	resource := requireResource(t, e, "u1")
	if resource.DisplayName != "Alice" || resource.Version != 1 {
		t.Fatalf("resource after preview = %+v, want unchanged Alice at version 1", resource)
	}
}

func TestPreviewVersionConflict(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	if _, err := e.PreviewPatch(impl.PatchRequest{
		ResourceID:  "u1",
		BaseVersion: 2,
		Operations:  []impl.PatchOperation{{Op: "replace", Path: "displayName", Value: "Alicia"}},
	}); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("stale preview error = %v, want ErrVersionConflict", err)
	}
}

func TestSubmitPatchAppliesAndAdvancesVersionOnce(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	result := submitPatch(t, e, impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-1",
		Operations: []impl.PatchOperation{
			{Op: "replace", Path: "displayName", Value: "Bob"},
			{Op: "add", Path: workEmail, Value: "bob@example.test"},
			{Op: "replace", Path: "nickName", Value: "Bobby"},
		},
	})
	if result.Version != 2 || result.Applied != 3 || result.NoOps != 0 || result.Replayed {
		t.Fatalf("patch result = %+v, want version 2 with 3 applied", result)
	}
	resource := requireResource(t, e, "u1")
	if resource.Version != 2 || resource.DisplayName != "Bob" || resource.NickName != "Bobby" {
		t.Fatalf("resource = %+v, want Bob / Bobby at version 2", resource)
	}
	if len(resource.Emails) != 1 || resource.Emails[0].Type != "work" || resource.Emails[0].Value != "bob@example.test" {
		t.Fatalf("emails = %+v, want one work email", resource.Emails)
	}
	events := e.Audit()
	if len(events) == 0 {
		t.Fatalf("audit trail is empty")
	}
	found := false
	for _, event := range events {
		if event.ResourceID == "u1" && event.Action != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit trail has no u1 action: %+v", events)
	}
}

func TestSubmitPatchAtomicRejectsUnknownPath(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	if _, err := e.SubmitPatch(impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-atomic",
		Operations: []impl.PatchOperation{
			{Op: "replace", Path: "displayName", Value: "Broken"},
			{Op: "replace", Path: "department", Value: "sales"},
		},
	}); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("unknown path error = %v, want ErrUnknownPath", err)
	}
	resource := requireResource(t, e, "u1")
	if resource.DisplayName != "Alice" || resource.Version != 1 {
		t.Fatalf("resource after rejected patch = %+v, want unchanged Alice", resource)
	}
}

func TestImmutableSingleOperationRejected(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	if err := e.SetImmutableAttributes([]string{"externalId"}); err != nil {
		t.Fatalf("SetImmutableAttributes failed: %v", err)
	}
	if _, err := e.SubmitPatch(impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-immutable",
		Operations:     []impl.PatchOperation{{Op: "replace", Path: "externalId", Value: "E-2"}},
	}); !errors.Is(err, impl.ErrImmutableAttribute) {
		t.Fatalf("immutable update error = %v, want ErrImmutableAttribute", err)
	}
	resource := requireResource(t, e, "u1")
	if resource.ExternalID != "" || resource.Version != 1 {
		t.Fatalf("resource after immutable rejection = %+v, want empty externalId at version 1", resource)
	}
}

func TestPatchOperationLimit(t *testing.T) {
	e := impl.NewScimPatchEvaluator(impl.EvaluatorConfig{
		MaxOperations: 2,
		MaxPathDepth:  2,
		MaxPreviews:   4,
		MaxResources:  4,
	})
	createResource(t, e, "u1", "Alice")
	if _, err := e.SubmitPatch(impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-many",
		Operations: []impl.PatchOperation{
			{Op: "replace", Path: "displayName", Value: "A"},
			{Op: "replace", Path: "nickName", Value: "B"},
			{Op: "replace", Path: "displayName", Value: "C"},
		},
	}); !errors.Is(err, impl.ErrOperationLimit) {
		t.Fatalf("oversized operation set error = %v, want ErrOperationLimit", err)
	}
	if _, err := e.SubmitPatch(impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-empty",
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty operation set error = %v, want ErrInvalidRequest", err)
	}
	resource := requireResource(t, e, "u1")
	if resource.DisplayName != "Alice" || resource.Version != 1 {
		t.Fatalf("resource after rejected patches = %+v, want unchanged", resource)
	}
}

func TestPatchPathTooDeep(t *testing.T) {
	e := impl.NewScimPatchEvaluator(impl.EvaluatorConfig{
		MaxOperations: 8,
		MaxPathDepth:  2,
		MaxPreviews:   4,
		MaxResources:  4,
	})
	createResource(t, e, "u1", "Alice")
	if _, err := e.SubmitPatch(impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-deep",
		Operations:     []impl.PatchOperation{{Op: "replace", Path: `emails[type eq "work"].value.extra`, Value: "x"}},
	}); !errors.Is(err, impl.ErrPathTooDeep) {
		t.Fatalf("deep path error = %v, want ErrPathTooDeep", err)
	}
}

func TestIdempotencyReplayReturnsFirstResult(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	request := impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-replay",
		Operations:     []impl.PatchOperation{{Op: "replace", Path: "displayName", Value: "Bob"}},
	}
	first := submitPatch(t, e, request)
	if first.Version != 2 || first.Replayed {
		t.Fatalf("first result = %+v, want version 2 not replayed", first)
	}
	second := submitPatch(t, e, request)
	if !second.Replayed || second.Version != 2 || second.Applied != first.Applied {
		t.Fatalf("replayed result = %+v, want first result at version 2", second)
	}
	if version, _ := e.VersionOf("u1"); version != 2 {
		t.Fatalf("version after replay = %d, want 2", version)
	}
	stored, ok := e.ResultByIdempotencyKey("key-replay")
	if !ok || stored.Version != 2 {
		t.Fatalf("stored result = %+v, %v; want version 2", stored, ok)
	}
	if _, ok := e.ResultByIdempotencyKey("key-unknown"); ok {
		t.Fatalf("unknown idempotency key resolved")
	}
}

func TestIdempotencyKeyConflict(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	submitPatch(t, e, impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-conflict",
		Operations:     []impl.PatchOperation{{Op: "replace", Path: "displayName", Value: "Bob"}},
	})
	if _, err := e.SubmitPatch(impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-conflict",
		Operations:     []impl.PatchOperation{{Op: "replace", Path: "displayName", Value: "Carol"}},
	}); !errors.Is(err, impl.ErrIdempotencyConflict) {
		t.Fatalf("key reuse error = %v, want ErrIdempotencyConflict", err)
	}
	resource := requireResource(t, e, "u1")
	if resource.DisplayName != "Bob" || resource.Version != 2 {
		t.Fatalf("resource after conflict = %+v, want Bob at version 2", resource)
	}
}

func TestDiscardPreview(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	preview, err := e.PreviewPatch(impl.PatchRequest{
		ResourceID:  "u1",
		BaseVersion: 1,
		Operations:  []impl.PatchOperation{{Op: "replace", Path: "displayName", Value: "Alicia"}},
	})
	if err != nil {
		t.Fatalf("PreviewPatch failed: %v", err)
	}
	if err := e.DiscardPreview(preview.PreviewID); err != nil {
		t.Fatalf("DiscardPreview failed: %v", err)
	}
	if err := e.DiscardPreview(preview.PreviewID); !errors.Is(err, impl.ErrPreviewNotFound) {
		t.Fatalf("second DiscardPreview error = %v, want ErrPreviewNotFound", err)
	}
	if err := e.DiscardPreview("pv-missing"); !errors.Is(err, impl.ErrPreviewNotFound) {
		t.Fatalf("unknown preview error = %v, want ErrPreviewNotFound", err)
	}
	if version, _ := e.VersionOf("u1"); version != 1 {
		t.Fatalf("version after discarding preview = %d, want 1", version)
	}
}

func TestEmailFilterOperations(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	submitPatch(t, e, impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "mail-1",
		Operations:     []impl.PatchOperation{{Op: "add", Path: workEmail, Value: "a@example.test"}},
	})
	submitPatch(t, e, impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    2,
		IdempotencyKey: "mail-2",
		Operations:     []impl.PatchOperation{{Op: "add", Path: homeEmail, Value: "b@example.test"}},
	})
	submitPatch(t, e, impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    3,
		IdempotencyKey: "mail-3",
		Operations:     []impl.PatchOperation{{Op: "replace", Path: workEmail, Value: "c@example.test"}},
	})
	submitPatch(t, e, impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    4,
		IdempotencyKey: "mail-4",
		Operations:     []impl.PatchOperation{{Op: "remove", Path: workEmail}},
	})
	resource := requireResource(t, e, "u1")
	if resource.Version != 5 || len(resource.Emails) != 1 || resource.Emails[0].Type != "home" {
		t.Fatalf("resource after email patches = %+v, want only home email at version 5", resource)
	}
	if _, err := e.SubmitPatch(impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    5,
		IdempotencyKey: "mail-5",
		Operations:     []impl.PatchOperation{{Op: "replace", Path: workEmail, Value: "d@example.test"}},
	}); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("replace missing member error = %v, want ErrPathNotFound", err)
	}
	if version, _ := e.VersionOf("u1"); version != 5 {
		t.Fatalf("version after failed replace = %d, want 5", version)
	}
}

func TestSnapshotRestoreKeepsVersionsAndKeys(t *testing.T) {
	e := impl.NewScimPatchEvaluator(evaluatorConfig())
	createResource(t, e, "u1", "Alice")
	if err := e.SetImmutableAttributes([]string{"externalId"}); err != nil {
		t.Fatalf("SetImmutableAttributes failed: %v", err)
	}
	request := impl.PatchRequest{
		ResourceID:     "u1",
		BaseVersion:    1,
		IdempotencyKey: "key-snap",
		Operations:     []impl.PatchOperation{{Op: "replace", Path: "displayName", Value: "Bob"}},
	}
	submitPatch(t, e, request)
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewScimPatchEvaluator(evaluatorConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if version, ok := restored.VersionOf("u1"); !ok || version != 2 {
		t.Fatalf("restored version = %d, %v; want 2", version, ok)
	}
	if resource := requireResource(t, restored, "u1"); resource.DisplayName != "Bob" {
		t.Fatalf("restored resource = %+v, want Bob", resource)
	}
	immutable := restored.ImmutableAttributes()
	if len(immutable) != 1 || immutable[0] != "externalId" {
		t.Fatalf("restored immutable = %v, want [externalId]", immutable)
	}
	replayed := submitPatch(t, restored, request)
	if !replayed.Replayed || replayed.Version != 2 {
		t.Fatalf("replayed after restore = %+v, want replayed at version 2", replayed)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if version, _ := restored.VersionOf("u1"); version != 2 {
		t.Fatalf("version after bad restore = %d, want 2", version)
	}
}
