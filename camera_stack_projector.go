package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidCamera  = errors.New("invalid camera")
	ErrCameraExists   = errors.New("camera already exists")
	ErrCameraNotFound = errors.New("camera not found")
	ErrCameraLimit    = errors.New("camera limit reached")
	ErrInvalidOverlay = errors.New("invalid overlay attachment")
	ErrOverlayBase    = errors.New("overlay base camera is not active")
	ErrOverlayClear   = errors.New("overlay camera cannot clear")
	ErrViewportRange  = errors.New("viewport outside frame")
	ErrActiveLimit    = errors.New("active camera limit reached")
	ErrBadSnapshot    = errors.New("malformed camera stack snapshot")
)

// StackConfig carries the frame target and the hard limits of the stack.
type StackConfig struct {
	TargetWidth  int
	TargetHeight int
	MaxCameras   int
	MaxActive    int
	MaxDepth     int
}

// NormalizedRect is one viewport in normalized frame coordinates.
type NormalizedRect struct {
	X float64
	Y float64
	W float64
	H float64
}

// PixelRect is one viewport after pixel rounding against the frame target.
type PixelRect struct {
	X int
	Y int
	W int
	H int
}

// Projection carries the projection parameters of one camera.
type Projection struct {
	FovY float64
	Near float64
	Far  float64
}

// Camera is the observable state of one camera.
type Camera struct {
	ID            string
	Depth         int
	BaseID        string
	Overlay       bool
	Active        bool
	Viewport      NormalizedRect
	Pixels        PixelRect
	Projection    Projection
	Clear         bool
	Skipped       bool
	RegisterOrder int
}

// StackLayer is one camera of the published frame stack.
type StackLayer struct {
	CameraID   string
	Depth      int
	BaseID     string
	Overlay    bool
	Pixels     PixelRect
	Projection Projection
	Clear      bool
}

// CameraStack is the published order of one frame.
type CameraStack struct {
	Frame  int
	Layers []StackLayer
}

type cameraRecord struct {
	ID            string
	Depth         int
	BaseID        string
	Overlay       bool
	Active        bool
	RegisterOrder int
	Viewport      NormalizedRect
	Projection    Projection
	Clear         bool
	FrameViewport NormalizedRect
	FrameProj     Projection
	FrameClear    bool
	Pixels        PixelRect
	Skipped       bool
}

// CameraStackProjector owns registered cameras and the per-frame stack.
type CameraStackProjector struct {
	mu      sync.Mutex
	cfg     StackConfig
	frame   int
	next    int
	order   []string
	cameras map[string]*cameraRecord
}

// NewCameraStackProjector builds an empty projector with the given limits.
func NewCameraStackProjector(cfg StackConfig) *CameraStackProjector {
	return &CameraStackProjector{cfg: cfg, cameras: make(map[string]*cameraRecord)}
}

// Config returns the limits the projector was built with.
func (p *CameraStackProjector) Config() StackConfig {
	return p.cfg
}

// RegisterCamera adds one camera with a depth and a projection.
func (p *CameraStackProjector) RegisterCamera(cameraID string, depth int, proj Projection) (Camera, error) {
	return Camera{}, errNotImplemented
}

// AttachOverlay attaches one overlay camera to a base camera.
func (p *CameraStackProjector) AttachOverlay(overlayID, baseID string) (Camera, error) {
	return Camera{}, errNotImplemented
}

// SetViewport stores the pending normalized viewport of one camera.
func (p *CameraStackProjector) SetViewport(cameraID string, rect NormalizedRect) (Camera, error) {
	return Camera{}, errNotImplemented
}

// SetProjection stores the pending projection of one camera.
func (p *CameraStackProjector) SetProjection(cameraID string, proj Projection) (Camera, error) {
	return Camera{}, errNotImplemented
}

// SetClear stores the pending clear flag of one base camera.
func (p *CameraStackProjector) SetClear(cameraID string, clear bool) (Camera, error) {
	return Camera{}, errNotImplemented
}

// Activate activates one camera; overlays require an active base.
func (p *CameraStackProjector) Activate(cameraID string) (Camera, error) {
	return Camera{}, errNotImplemented
}

// Deactivate deactivates one camera and every overlay of a base camera.
func (p *CameraStackProjector) Deactivate(cameraID string) (Camera, error) {
	return Camera{}, errNotImplemented
}

// BeginFrame freezes every pending parameter and advances the frame number.
func (p *CameraStackProjector) BeginFrame() int {
	return 0
}

// PublishStack returns the ordered layers of the current frame.
func (p *CameraStackProjector) PublishStack() (CameraStack, error) {
	return CameraStack{}, errNotImplemented
}

// ClearOrder lists the base cameras that clear, in publish order.
func (p *CameraStackProjector) ClearOrder() []string {
	return nil
}

// CameraStateOf returns the effective state of one camera.
func (p *CameraStackProjector) CameraStateOf(cameraID string) (Camera, bool) {
	return Camera{}, false
}

// Snapshot exports the whole stack.
func (p *CameraStackProjector) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (p *CameraStackProjector) Restore(data []byte) error {
	return errNotImplemented
}
