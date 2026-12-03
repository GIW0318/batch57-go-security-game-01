package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-render-07"
)

var defaultProjection = impl.Projection{FovY: 60, Near: 0.1, Far: 100}

func newProjector() *impl.CameraStackProjector {
	return impl.NewCameraStackProjector(impl.StackConfig{
		TargetWidth:  800,
		TargetHeight: 600,
		MaxCameras:   8,
		MaxActive:    4,
		MaxDepth:     9,
	})
}

func mustRegister(t *testing.T, p *impl.CameraStackProjector, id string, depth int) impl.Camera {
	t.Helper()
	cam, err := p.RegisterCamera(id, depth, defaultProjection)
	if err != nil {
		t.Fatalf("RegisterCamera(%q, %d) failed: %v", id, depth, err)
	}
	return cam
}

func mustActivate(t *testing.T, p *impl.CameraStackProjector, id string) impl.Camera {
	t.Helper()
	cam, err := p.Activate(id)
	if err != nil {
		t.Fatalf("Activate(%q) failed: %v", id, err)
	}
	return cam
}

func mustAttach(t *testing.T, p *impl.CameraStackProjector, overlayID, baseID string) impl.Camera {
	t.Helper()
	cam, err := p.AttachOverlay(overlayID, baseID)
	if err != nil {
		t.Fatalf("AttachOverlay(%q, %q) failed: %v", overlayID, baseID, err)
	}
	return cam
}

func mustPublish(t *testing.T, p *impl.CameraStackProjector) impl.CameraStack {
	t.Helper()
	stack, err := p.PublishStack()
	if err != nil {
		t.Fatalf("PublishStack failed: %v", err)
	}
	return stack
}

func layerIDs(stack impl.CameraStack) []string {
	out := make([]string, 0, len(stack.Layers))
	for _, layer := range stack.Layers {
		out = append(out, layer.CameraID)
	}
	return out
}

func TestRegisterCameraValidation(t *testing.T) {
	p := newProjector()
	if _, err := p.RegisterCamera("   ", 0, defaultProjection); !errors.Is(err, impl.ErrInvalidCamera) {
		t.Fatalf("blank camera id error = %v, want ErrInvalidCamera", err)
	}
	if _, err := p.RegisterCamera("c1", -1, defaultProjection); !errors.Is(err, impl.ErrInvalidCamera) {
		t.Fatalf("negative depth error = %v, want ErrInvalidCamera", err)
	}
	if _, err := p.RegisterCamera("c1", 0, impl.Projection{FovY: 0, Near: 0.1, Far: 100}); !errors.Is(err, impl.ErrInvalidCamera) {
		t.Fatalf("zero fov error = %v, want ErrInvalidCamera", err)
	}
	if _, err := p.RegisterCamera("c1", 0, impl.Projection{FovY: 60, Near: 5, Far: 5}); !errors.Is(err, impl.ErrInvalidCamera) {
		t.Fatalf("near equal far error = %v, want ErrInvalidCamera", err)
	}
	mustRegister(t, p, "c1", 0)
	if _, err := p.RegisterCamera("c1", 1, defaultProjection); !errors.Is(err, impl.ErrCameraExists) {
		t.Fatalf("duplicate camera error = %v, want ErrCameraExists", err)
	}
	limited := impl.NewCameraStackProjector(impl.StackConfig{
		TargetWidth: 80, TargetHeight: 60, MaxCameras: 1, MaxActive: 1, MaxDepth: 3,
	})
	mustRegister(t, limited, "only", 0)
	if _, err := limited.RegisterCamera("second", 0, defaultProjection); !errors.Is(err, impl.ErrCameraLimit) {
		t.Fatalf("camera over limit error = %v, want ErrCameraLimit", err)
	}
}

func TestRegisterCameraDefaults(t *testing.T) {
	p := newProjector()
	cam := mustRegister(t, p, "c1", 3)
	if cam.ID != "c1" || cam.Depth != 3 {
		t.Fatalf("camera = %+v, want id c1 depth 3", cam)
	}
	if cam.Overlay || cam.Active || cam.BaseID != "" || cam.Clear || cam.Skipped {
		t.Fatalf("new camera flags = %+v, want plain inactive base", cam)
	}
	if cam.Projection != defaultProjection {
		t.Fatalf("new camera projection = %+v, want %+v", cam.Projection, defaultProjection)
	}
	if cam.Viewport != (impl.NormalizedRect{W: 1, H: 1}) {
		t.Fatalf("new camera viewport = %+v, want full frame", cam.Viewport)
	}
}

func TestAttachOverlayValidation(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "c1", 0)
	mustRegister(t, p, "c2", 1)
	if _, err := p.AttachOverlay("missing", "c1"); !errors.Is(err, impl.ErrCameraNotFound) {
		t.Fatalf("unknown overlay error = %v, want ErrCameraNotFound", err)
	}
	if _, err := p.AttachOverlay("c2", "missing"); !errors.Is(err, impl.ErrCameraNotFound) {
		t.Fatalf("unknown base error = %v, want ErrCameraNotFound", err)
	}
	if _, err := p.AttachOverlay("c1", "c1"); !errors.Is(err, impl.ErrInvalidOverlay) {
		t.Fatalf("self attach error = %v, want ErrInvalidOverlay", err)
	}
	mustRegister(t, p, "o1", 5)
	attached := mustAttach(t, p, "o1", "c1")
	if !attached.Overlay || attached.BaseID != "c1" {
		t.Fatalf("attached overlay = %+v, want overlay of c1", attached)
	}
	if _, err := p.AttachOverlay("o1", "c2"); !errors.Is(err, impl.ErrInvalidOverlay) {
		t.Fatalf("second attach error = %v, want ErrInvalidOverlay", err)
	}
	if _, err := p.AttachOverlay("c2", "o1"); !errors.Is(err, impl.ErrInvalidOverlay) {
		t.Fatalf("overlay as base error = %v, want ErrInvalidOverlay", err)
	}
}

func TestOverlayActivationRequiresActiveBase(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "base", 1)
	mustRegister(t, p, "ov", 2)
	mustAttach(t, p, "ov", "base")
	if _, err := p.Activate("ov"); !errors.Is(err, impl.ErrOverlayBase) {
		t.Fatalf("overlay before base error = %v, want ErrOverlayBase", err)
	}
	mustActivate(t, p, "base")
	got := mustActivate(t, p, "ov")
	if !got.Active || got.BaseID != "base" {
		t.Fatalf("activated overlay = %+v, want active on base", got)
	}
	p.BeginFrame()
	ids := layerIDs(mustPublish(t, p))
	if !reflect.DeepEqual(ids, []string{"base", "ov"}) {
		t.Fatalf("published layers = %v, want [base ov]", ids)
	}
}

func TestSetViewportValidation(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "c1", 0)
	if _, err := p.SetViewport("missing", impl.NormalizedRect{W: 0.5, H: 0.5}); !errors.Is(err, impl.ErrCameraNotFound) {
		t.Fatalf("unknown camera error = %v, want ErrCameraNotFound", err)
	}
	bad := []impl.NormalizedRect{
		{X: -0.1, W: 0.5, H: 0.5},
		{W: 0, H: 0.5},
		{X: 0.8, W: 0.3, H: 0.5},
		{W: 0.5, H: 0},
	}
	for _, rect := range bad {
		if _, err := p.SetViewport("c1", rect); !errors.Is(err, impl.ErrViewportRange) {
			t.Fatalf("viewport %+v error = %v, want ErrViewportRange", rect, err)
		}
	}
	if _, err := p.SetViewport("c1", impl.NormalizedRect{X: 0.25, Y: 0.25, W: 0.5, H: 0.5}); err != nil {
		t.Fatalf("valid viewport rejected: %v", err)
	}
}

func TestViewportPixelRounding(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "c1", 0)
	if _, err := p.SetViewport("c1", impl.NormalizedRect{X: 0.25, Y: 0.5, W: 0.5, H: 0.25}); err != nil {
		t.Fatalf("SetViewport failed: %v", err)
	}
	p.BeginFrame()
	cam, ok := p.CameraStateOf("c1")
	if !ok {
		t.Fatal("CameraStateOf(c1) not found")
	}
	want := impl.PixelRect{X: 200, Y: 300, W: 400, H: 150}
	if cam.Pixels != want {
		t.Fatalf("pixel rect = %+v, want %+v", cam.Pixels, want)
	}
}

func TestProjectionChangeAppliesNextFrame(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "c1", 0)
	p.BeginFrame()
	mustActivate(t, p, "c1")
	next := impl.Projection{FovY: 45, Near: 1, Far: 500}
	if _, err := p.SetProjection("c1", next); err != nil {
		t.Fatalf("SetProjection failed: %v", err)
	}
	cam, _ := p.CameraStateOf("c1")
	if cam.Projection != defaultProjection {
		t.Fatalf("same-frame projection = %+v, want old %+v", cam.Projection, defaultProjection)
	}
	stack := mustPublish(t, p)
	if len(stack.Layers) != 1 || stack.Layers[0].Projection != defaultProjection {
		t.Fatalf("same-frame layer projection = %+v, want old", stack.Layers)
	}
	p.BeginFrame()
	stack = mustPublish(t, p)
	if len(stack.Layers) != 1 || stack.Layers[0].Projection != next {
		t.Fatalf("next-frame layer projection = %+v, want new %+v", stack.Layers, next)
	}
	cam, _ = p.CameraStateOf("c1")
	if cam.Projection != next {
		t.Fatalf("next-frame camera projection = %+v, want %+v", cam.Projection, next)
	}
}

func TestClearChangeAppliesNextFrame(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "c1", 1)
	mustRegister(t, p, "c2", 3)
	p.BeginFrame()
	mustActivate(t, p, "c1")
	mustActivate(t, p, "c2")
	if _, err := p.SetClear("c1", true); err != nil {
		t.Fatalf("SetClear failed: %v", err)
	}
	for _, layer := range mustPublish(t, p).Layers {
		if layer.Clear {
			t.Fatalf("same-frame clear bit set on %q", layer.CameraID)
		}
	}
	if order := p.ClearOrder(); len(order) != 0 {
		t.Fatalf("same-frame clear order = %v, want empty", order)
	}
	p.BeginFrame()
	stack := mustPublish(t, p)
	if len(stack.Layers) != 2 || stack.Layers[0].CameraID != "c1" || !stack.Layers[0].Clear {
		t.Fatalf("next-frame layers = %+v, want c1 clearing first", stack.Layers)
	}
	order := p.ClearOrder()
	if !reflect.DeepEqual(order, []string{"c1"}) {
		t.Fatalf("clear order = %v, want [c1]", order)
	}
}

func TestOverlayRejectsClearBit(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "base", 0)
	mustRegister(t, p, "ov", 1)
	mustAttach(t, p, "ov", "base")
	if _, err := p.SetClear("ov", true); !errors.Is(err, impl.ErrOverlayClear) {
		t.Fatalf("overlay clear error = %v, want ErrOverlayClear", err)
	}
	if _, err := p.SetClear("missing", true); !errors.Is(err, impl.ErrCameraNotFound) {
		t.Fatalf("unknown clear error = %v, want ErrCameraNotFound", err)
	}
	if _, err := p.SetClear("base", true); err != nil {
		t.Fatalf("base clear rejected: %v", err)
	}
}

func TestDeactivateBaseCascadesOverlays(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "base", 0)
	mustRegister(t, p, "o1", 1)
	mustRegister(t, p, "o2", 2)
	mustAttach(t, p, "o1", "base")
	mustAttach(t, p, "o2", "base")
	p.BeginFrame()
	mustActivate(t, p, "base")
	mustActivate(t, p, "o1")
	mustActivate(t, p, "o2")
	if got := len(mustPublish(t, p).Layers); got != 3 {
		t.Fatalf("active layer count = %d, want 3", got)
	}
	if _, err := p.Deactivate("base"); err != nil {
		t.Fatalf("Deactivate(base) failed: %v", err)
	}
	for _, id := range []string{"base", "o1", "o2"} {
		cam, ok := p.CameraStateOf(id)
		if !ok || cam.Active {
			t.Fatalf("camera %q after base deactivate = %+v, %v; want inactive", id, cam, ok)
		}
	}
	if got := len(mustPublish(t, p).Layers); got != 0 {
		t.Fatalf("layers after cascade = %d, want 0", got)
	}
	if _, err := p.Deactivate("o1"); err != nil {
		t.Fatalf("second Deactivate(o1) failed: %v", err)
	}
}

func TestPublishStackOrdersByDepthThenRegistration(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "c2", 2)
	mustRegister(t, p, "c1", 1)
	mustRegister(t, p, "c3", 2)
	p.BeginFrame()
	mustActivate(t, p, "c2")
	mustActivate(t, p, "c1")
	mustActivate(t, p, "c3")
	ids := layerIDs(mustPublish(t, p))
	if !reflect.DeepEqual(ids, []string{"c1", "c2", "c3"}) {
		t.Fatalf("published order = %v, want [c1 c2 c3]", ids)
	}
}

func TestOverlaysFollowTheirBase(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "base", 5)
	mustRegister(t, p, "o2", 0)
	mustRegister(t, p, "o1", 3)
	mustRegister(t, p, "low", 1)
	mustAttach(t, p, "o2", "base")
	mustAttach(t, p, "o1", "base")
	p.BeginFrame()
	for _, id := range []string{"base", "o2", "o1", "low"} {
		mustActivate(t, p, id)
	}
	stack := mustPublish(t, p)
	ids := layerIDs(stack)
	if !reflect.DeepEqual(ids, []string{"low", "base", "o2", "o1"}) {
		t.Fatalf("published order = %v, want [low base o2 o1]", ids)
	}
	if !stack.Layers[2].Overlay || stack.Layers[2].BaseID != "base" {
		t.Fatalf("overlay layer = %+v, want overlay of base", stack.Layers[2])
	}
}

func TestActiveCameraLimit(t *testing.T) {
	p := impl.NewCameraStackProjector(impl.StackConfig{
		TargetWidth: 640, TargetHeight: 480, MaxCameras: 6, MaxActive: 2, MaxDepth: 5,
	})
	mustRegister(t, p, "c1", 0)
	mustRegister(t, p, "c2", 1)
	mustRegister(t, p, "c3", 2)
	p.BeginFrame()
	mustActivate(t, p, "c1")
	mustActivate(t, p, "c2")
	if _, err := p.Activate("c3"); !errors.Is(err, impl.ErrActiveLimit) {
		t.Fatalf("over active limit error = %v, want ErrActiveLimit", err)
	}
	if _, err := p.Deactivate("c1"); err != nil {
		t.Fatalf("Deactivate(c1) failed: %v", err)
	}
	if _, err := p.Activate("c3"); err != nil {
		t.Fatalf("Activate(c3) after release failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsStack(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "base", 2)
	mustRegister(t, p, "ov", 0)
	mustAttach(t, p, "ov", "base")
	p.BeginFrame()
	mustActivate(t, p, "base")
	mustActivate(t, p, "ov")
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newProjector()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	before := mustPublish(t, p)
	after := mustPublish(t, restored)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("restored stack = %+v, want %+v", after, before)
	}
	cam, ok := restored.CameraStateOf("ov")
	if !ok || !cam.Active || cam.BaseID != "base" {
		t.Fatalf("restored overlay = %+v, %v; want active on base", cam, ok)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if again := mustPublish(t, restored); !reflect.DeepEqual(after, again) {
		t.Fatalf("stack after bad restore = %+v, want unchanged %+v", again, after)
	}
}

func TestActivationIdempotentAndUnknown(t *testing.T) {
	p := newProjector()
	mustRegister(t, p, "c1", 0)
	p.BeginFrame()
	if _, err := p.Activate("missing"); !errors.Is(err, impl.ErrCameraNotFound) {
		t.Fatalf("unknown activate error = %v, want ErrCameraNotFound", err)
	}
	first := mustActivate(t, p, "c1")
	second := mustActivate(t, p, "c1")
	if !first.Active || !second.Active {
		t.Fatalf("activation states = %+v, %+v; want both active", first, second)
	}
	if got := len(mustPublish(t, p).Layers); got != 1 {
		t.Fatalf("layer count after double activate = %d, want 1", got)
	}
	if _, err := p.Deactivate("c1"); err != nil {
		t.Fatalf("Deactivate(c1) failed: %v", err)
	}
	if _, err := p.Deactivate("c1"); err != nil {
		t.Fatalf("second Deactivate(c1) failed: %v", err)
	}
	if _, err := p.SetProjection("missing", defaultProjection); !errors.Is(err, impl.ErrCameraNotFound) {
		t.Fatalf("unknown projection error = %v, want ErrCameraNotFound", err)
	}
}
