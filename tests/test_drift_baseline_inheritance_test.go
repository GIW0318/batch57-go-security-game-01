package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-safety-other-03"
)

func setupDrift(t *testing.T) *impl.DriftBaselineInheritance {
	t.Helper()
	d := impl.NewDriftBaselineInheritance(impl.DriftConfig{})
	if err := d.RegisterControl("tls_min", []string{"1.0", "1.1", "1.2", "1.3"}); err != nil {
		t.Fatalf("RegisterControl tls_min: %v", err)
	}
	if err := d.RegisterControl("mfa_required", []string{"false", "true"}); err != nil {
		t.Fatalf("RegisterControl mfa_required: %v", err)
	}
	if err := d.RegisterAsset("web-01", "prod", "edge"); err != nil {
		t.Fatalf("RegisterAsset web-01: %v", err)
	}
	return d
}

func TestConfigDefaults(t *testing.T) {
	d := impl.NewDriftBaselineInheritance(impl.DriftConfig{})
	cfg := d.Config()
	if cfg.MaxAssets != 100 || cfg.MaxControls != 64 || cfg.MaxExceptions != 256 {
		t.Fatalf("defaults = %+v, want 100/64/256", cfg)
	}
}

func TestRegisterControlValidation(t *testing.T) {
	d := impl.NewDriftBaselineInheritance(impl.DriftConfig{})
	if err := d.RegisterControl("", []string{"a", "b"}); !errors.Is(err, impl.ErrInvalidControl) {
		t.Fatalf("blank key = %v, want ErrInvalidControl", err)
	}
	if err := d.RegisterControl("k1", []string{"only"}); !errors.Is(err, impl.ErrInvalidControl) {
		t.Fatalf("single-value ladder = %v, want ErrInvalidControl", err)
	}
	if err := d.RegisterControl("k2", []string{"a", "a"}); !errors.Is(err, impl.ErrInvalidControl) {
		t.Fatalf("duplicate ladder value = %v, want ErrInvalidControl", err)
	}
	if err := d.RegisterControl("k3", []string{"a", "b"}); err != nil {
		t.Fatalf("RegisterControl k3: %v", err)
	}
	if err := d.RegisterControl("k3", []string{"a", "b"}); !errors.Is(err, impl.ErrControlExists) {
		t.Fatalf("duplicate control = %v, want ErrControlExists", err)
	}
}

func TestSetLayerValueValidation(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "unknown", "1.2"); !errors.Is(err, impl.ErrControlNotFound) {
		t.Fatalf("unknown control = %v, want ErrControlNotFound", err)
	}
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.5"); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("value outside ladder = %v, want ErrInvalidValue", err)
	}
	if err := d.SetLayerValue("region", "prod", "tls_min", "1.2"); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("unknown layer = %v, want ErrInvalidLayer", err)
	}
	if err := d.SetLayerValue(impl.LayerEnvironment, "", "tls_min", "1.2"); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("blank environment scope = %v, want ErrInvalidScope", err)
	}
	if err := d.SetLayerValue(impl.LayerOrg, "prod", "tls_min", "1.2"); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("org layer with foreign scope = %v, want ErrInvalidScope", err)
	}
}

func TestRegisterAssetValidation(t *testing.T) {
	d := impl.NewDriftBaselineInheritance(impl.DriftConfig{MaxAssets: 1})
	if err := d.RegisterAsset("", "prod", "edge"); !errors.Is(err, impl.ErrInvalidAsset) {
		t.Fatalf("blank asset = %v, want ErrInvalidAsset", err)
	}
	if err := d.RegisterAsset("a", "prod", "edge"); err != nil {
		t.Fatalf("RegisterAsset a: %v", err)
	}
	if err := d.RegisterAsset("a", "prod", "edge"); !errors.Is(err, impl.ErrAssetExists) {
		t.Fatalf("duplicate asset = %v, want ErrAssetExists", err)
	}
	if err := d.RegisterAsset("b", "prod", "edge"); !errors.Is(err, impl.ErrAssetLimit) {
		t.Fatalf("second asset = %v, want ErrAssetLimit", err)
	}
}

func TestComposeNarrowsTwoLayers(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if err := d.SetLayerValue(impl.LayerEnvironment, "prod", "tls_min", "1.1"); err != nil {
		t.Fatalf("env tls_min: %v", err)
	}
	baseline, err := d.Compose("web-01")
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if got := baseline.Values["tls_min"]; got != "1.2" {
		t.Fatalf("composed tls_min = %q, want the stricter 1.2", got)
	}
	if got := baseline.Strictness["tls_min"]; got != 2 {
		t.Fatalf("strictness = %d, want 2", got)
	}
}

func TestComposeUsesOnlyPresentLayers(t *testing.T) {
	d := setupDrift(t)
	if err := d.RegisterControl("session_cap", []string{"30", "15"}); err != nil {
		t.Fatalf("RegisterControl session_cap: %v", err)
	}
	if err := d.SetLayerValue(impl.LayerAssetClass, "edge", "tls_min", "1.3"); err != nil {
		t.Fatalf("class tls_min: %v", err)
	}
	if err := d.SetLayerValue(impl.LayerOrg, "org", "mfa_required", "true"); err != nil {
		t.Fatalf("org mfa_required: %v", err)
	}
	baseline, err := d.Compose("web-01")
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	want := map[string]string{"tls_min": "1.3", "mfa_required": "true"}
	if !reflect.DeepEqual(baseline.Values, want) {
		t.Fatalf("composed values = %v, want %v", baseline.Values, want)
	}
	if _, ok := baseline.Values["session_cap"]; ok {
		t.Fatalf("unset control leaked into composed baseline")
	}
}

func TestComposeDeterministic(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.1"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if err := d.SetLayerValue(impl.LayerEnvironment, "prod", "tls_min", "1.3"); err != nil {
		t.Fatalf("env tls_min: %v", err)
	}
	first, err := d.Compose("web-01")
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	second, err := d.Compose("web-01")
	if err != nil {
		t.Fatalf("Compose again: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("compose is not deterministic: %+v vs %+v", first, second)
	}
	if first.Values["tls_min"] != "1.3" {
		t.Fatalf("tls_min = %q, want 1.3", first.Values["tls_min"])
	}
}

func TestEvaluateDriftItems(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if err := d.SetLayerValue(impl.LayerOrg, "org", "mfa_required", "true"); err != nil {
		t.Fatalf("org mfa_required: %v", err)
	}
	report, err := d.EvaluateDrift("web-01", map[string]string{
		"tls_min":      "1.1",
		"mfa_required": "false",
		"other":        "ignored",
	})
	if err != nil {
		t.Fatalf("EvaluateDrift: %v", err)
	}
	if !report.Evaluated || report.Stale {
		t.Fatalf("report flags evaluated=%v stale=%v", report.Evaluated, report.Stale)
	}
	if len(report.Items) != 2 {
		t.Fatalf("item count = %d, want 2", len(report.Items))
	}
	if report.Items[0].Control != "mfa_required" || report.Items[1].Control != "tls_min" {
		t.Fatalf("items not sorted by control: %v", report.Items)
	}
	for _, item := range report.Items {
		if item.State != impl.DriftActive {
			t.Fatalf("item %s state = %q, want active", item.Control, item.State)
		}
	}
	if got := report.Items[1].Baseline; got != "1.2" {
		t.Fatalf("baseline = %q, want 1.2", got)
	}
}

func TestEvaluateNoDrift(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	report, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.2"})
	if err != nil {
		t.Fatalf("EvaluateDrift: %v", err)
	}
	if len(report.Items) != 0 {
		t.Fatalf("item count = %d, want 0", len(report.Items))
	}
	if !report.Evaluated || report.Stale {
		t.Fatalf("report flags evaluated=%v stale=%v", report.Evaluated, report.Stale)
	}
}

func TestGrantExceptionSingleItem(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if err := d.SetLayerValue(impl.LayerOrg, "org", "mfa_required", "true"); err != nil {
		t.Fatalf("org mfa_required: %v", err)
	}
	report, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.1", "mfa_required": "false"})
	if err != nil {
		t.Fatalf("EvaluateDrift: %v", err)
	}
	target := "web-01|tls_min"
	exc, err := d.GrantException(target, 50)
	if err != nil {
		t.Fatalf("GrantException: %v", err)
	}
	if exc.DriftID != target || exc.State != impl.ExceptionActive {
		t.Fatalf("exception = %+v, want active on %s", exc, target)
	}
	stored, ok := d.Report("web-01")
	if !ok {
		t.Fatalf("report missing after grant")
	}
	states := make(map[string]string, len(stored.Items))
	for _, item := range stored.Items {
		states[item.Control] = item.State
	}
	if states["tls_min"] != impl.DriftExcepted {
		t.Fatalf("tls_min state = %q, want excepted", states["tls_min"])
	}
	if states["mfa_required"] != impl.DriftActive {
		t.Fatalf("mfa_required state = %q, want active", states["mfa_required"])
	}
	if report.Items[1].Control != "tls_min" {
		t.Fatalf("unexpected item ordering: %v", report.Items)
	}
}

func TestExceptionExpiry(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if _, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.1"}); err != nil {
		t.Fatalf("EvaluateDrift: %v", err)
	}
	if err := d.SetTick(5); err != nil {
		t.Fatalf("SetTick 5: %v", err)
	}
	exc, err := d.GrantException("web-01|tls_min", 10)
	if err != nil {
		t.Fatalf("GrantException: %v", err)
	}
	if err := d.SetTick(10); err != nil {
		t.Fatalf("SetTick 10: %v", err)
	}
	status, ok := d.ExceptionStatus(exc.ID)
	if !ok || status.State != impl.ExceptionExpired {
		t.Fatalf("exception status = %+v ok=%v, want expired", status, ok)
	}
	report, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.1"})
	if err != nil {
		t.Fatalf("EvaluateDrift after expiry: %v", err)
	}
	if len(report.Items) != 1 || report.Items[0].State != impl.DriftActive {
		t.Fatalf("drift after expiry = %+v, want one active item", report.Items)
	}
}

func TestRotateInvalidatesReport(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if _, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.1"}); err != nil {
		t.Fatalf("EvaluateDrift: %v", err)
	}
	result, err := d.RotateBaseline("edge", map[string]string{"tls_min": "1.3"})
	if err != nil {
		t.Fatalf("RotateBaseline: %v", err)
	}
	if result.OldRevision != 0 || result.NewRevision != 1 {
		t.Fatalf("revision = %d->%d, want 0->1", result.OldRevision, result.NewRevision)
	}
	if len(result.AffectedAssets) != 1 || result.AffectedAssets[0] != "web-01" {
		t.Fatalf("affected assets = %v, want [web-01]", result.AffectedAssets)
	}
	report, ok := d.Report("web-01")
	if !ok || !report.Stale {
		t.Fatalf("report after rotation = %+v ok=%v, want stale", report, ok)
	}
	baseline, err := d.Compose("web-01")
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if baseline.ClassRevision != 1 || baseline.Values["tls_min"] != "1.3" {
		t.Fatalf("composed after rotation = %+v", baseline)
	}
}

func TestRotateInvalidatesException(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if _, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.1"}); err != nil {
		t.Fatalf("EvaluateDrift: %v", err)
	}
	exc, err := d.GrantException("web-01|tls_min", 100)
	if err != nil {
		t.Fatalf("GrantException: %v", err)
	}
	result, err := d.RotateBaseline("edge", map[string]string{"tls_min": "1.3"})
	if err != nil {
		t.Fatalf("RotateBaseline: %v", err)
	}
	if len(result.InvalidatedExceptions) != 1 || result.InvalidatedExceptions[0] != exc.ID {
		t.Fatalf("invalidated exceptions = %v, want [%s]", result.InvalidatedExceptions, exc.ID)
	}
	status, ok := d.ExceptionStatus(exc.ID)
	if !ok || status.State != impl.ExceptionInvalidated {
		t.Fatalf("exception state = %+v ok=%v, want invalidated", status, ok)
	}
	report, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.1"})
	if err != nil {
		t.Fatalf("EvaluateDrift after rotation: %v", err)
	}
	if len(report.Items) != 1 || report.Items[0].State != impl.DriftActive {
		t.Fatalf("drift after rotation = %+v, want one active item", report.Items)
	}
}

func TestRevokeException(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if _, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.1"}); err != nil {
		t.Fatalf("EvaluateDrift: %v", err)
	}
	exc, err := d.GrantException("web-01|tls_min", 100)
	if err != nil {
		t.Fatalf("GrantException: %v", err)
	}
	revoked, err := d.RevokeException(exc.ID)
	if err != nil {
		t.Fatalf("RevokeException: %v", err)
	}
	if revoked.State != impl.ExceptionRevoked {
		t.Fatalf("state = %q, want revoked", revoked.State)
	}
	again, err := d.RevokeException(exc.ID)
	if err != nil {
		t.Fatalf("second RevokeException: %v", err)
	}
	if again.State != impl.ExceptionRevoked {
		t.Fatalf("second revoke state = %q, want revoked", again.State)
	}
	report, ok := d.Report("web-01")
	if !ok || len(report.Items) != 1 || report.Items[0].State != impl.DriftActive {
		t.Fatalf("drift after revoke = %+v, want active", report)
	}
}

func TestSnapshotRestore(t *testing.T) {
	d := setupDrift(t)
	if err := d.SetLayerValue(impl.LayerOrg, "org", "tls_min", "1.2"); err != nil {
		t.Fatalf("org tls_min: %v", err)
	}
	if _, err := d.EvaluateDrift("web-01", map[string]string{"tls_min": "1.1"}); err != nil {
		t.Fatalf("EvaluateDrift: %v", err)
	}
	exc, err := d.GrantException("web-01|tls_min", 100)
	if err != nil {
		t.Fatalf("GrantException: %v", err)
	}
	if _, err := d.RotateBaseline("edge", map[string]string{"tls_min": "1.3"}); err != nil {
		t.Fatalf("RotateBaseline: %v", err)
	}
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := impl.NewDriftBaselineInheritance(impl.DriftConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	baseline, err := restored.Compose("web-01")
	if err != nil {
		t.Fatalf("Compose after restore: %v", err)
	}
	if baseline.ClassRevision != 1 || baseline.Values["tls_min"] != "1.3" {
		t.Fatalf("restored baseline = %+v", baseline)
	}
	report, ok := restored.Report("web-01")
	if !ok || !report.Stale {
		t.Fatalf("restored report = %+v ok=%v, want stale report", report, ok)
	}
	status, ok := restored.ExceptionStatus(exc.ID)
	if !ok || status.State != impl.ExceptionInvalidated {
		t.Fatalf("restored exception = %+v ok=%v, want invalidated", status, ok)
	}
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Report("web-01"); !ok {
		t.Fatalf("state changed after rejected restore")
	}
}
