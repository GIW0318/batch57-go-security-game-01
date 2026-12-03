package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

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
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// RegisterCamera adds one camera with a depth and a projection.
func (p *CameraStackProjector) RegisterCamera(cameraID string, depth int, proj Projection) (Camera, error) {
	cameraID = strings.TrimSpace(cameraID)

	p.mu.Lock()
	defer p.mu.Unlock()

	if cameraID == "" || depth < 0 || depth > p.cfg.MaxDepth || !validProjection(proj) {
		return Camera{}, ErrInvalidCamera
	}
	if _, ok := p.cameras[cameraID]; ok {
		return Camera{}, ErrCameraExists
	}
	if len(p.cameras) >= p.cfg.MaxCameras {
		return Camera{}, ErrCameraLimit
	}

	viewport := NormalizedRect{W: 1, H: 1}
	pixels, skipped := pixelViewport(viewport, p.cfg)
	rec := &cameraRecord{
		ID:            cameraID,
		Depth:         depth,
		RegisterOrder: p.next,
		Viewport:      viewport,
		Projection:    proj,
		FrameViewport: viewport,
		FrameProj:     proj,
		Pixels:        pixels,
		Skipped:       skipped,
	}
	p.cameras[cameraID] = rec
	p.order = append(p.order, cameraID)
	p.next++
	return cameraFromRecord(rec), nil
}

// AttachOverlay attaches one overlay camera to a base camera.
func (p *CameraStackProjector) AttachOverlay(overlayID, baseID string) (Camera, error) {
	overlayID = strings.TrimSpace(overlayID)
	baseID = strings.TrimSpace(baseID)

	p.mu.Lock()
	defer p.mu.Unlock()

	overlay, ok := p.cameras[overlayID]
	if !ok {
		return Camera{}, ErrCameraNotFound
	}
	base, ok := p.cameras[baseID]
	if !ok {
		return Camera{}, ErrCameraNotFound
	}
	if overlayID == baseID || overlay.Overlay || base.Overlay {
		return Camera{}, ErrInvalidOverlay
	}
	if p.hasOverlaysLocked(overlayID) {
		return Camera{}, ErrInvalidOverlay
	}
	if overlay.Active && !base.Active {
		return Camera{}, ErrInvalidOverlay
	}

	overlay.Overlay = true
	overlay.BaseID = base.ID
	overlay.Clear = false
	overlay.FrameClear = false
	return cameraFromRecord(overlay), nil
}

// SetViewport stores the pending normalized viewport of one camera.
func (p *CameraStackProjector) SetViewport(cameraID string, rect NormalizedRect) (Camera, error) {
	cameraID = strings.TrimSpace(cameraID)

	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.cameras[cameraID]
	if !ok {
		return Camera{}, ErrCameraNotFound
	}
	if !validViewport(rect) {
		return Camera{}, ErrViewportRange
	}
	rec.Viewport = rect
	return cameraFromRecord(rec), nil
}

// SetProjection stores the pending projection of one camera.
func (p *CameraStackProjector) SetProjection(cameraID string, proj Projection) (Camera, error) {
	cameraID = strings.TrimSpace(cameraID)

	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.cameras[cameraID]
	if !ok {
		return Camera{}, ErrCameraNotFound
	}
	if !validProjection(proj) {
		return Camera{}, ErrInvalidCamera
	}
	rec.Projection = proj
	return cameraFromRecord(rec), nil
}

// SetClear stores the pending clear flag of one base camera.
func (p *CameraStackProjector) SetClear(cameraID string, clear bool) (Camera, error) {
	cameraID = strings.TrimSpace(cameraID)

	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.cameras[cameraID]
	if !ok {
		return Camera{}, ErrCameraNotFound
	}
	if rec.Overlay {
		return Camera{}, ErrOverlayClear
	}
	rec.Clear = clear
	return cameraFromRecord(rec), nil
}

// Activate activates one camera; overlays require an active base.
func (p *CameraStackProjector) Activate(cameraID string) (Camera, error) {
	cameraID = strings.TrimSpace(cameraID)

	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.cameras[cameraID]
	if !ok {
		return Camera{}, ErrCameraNotFound
	}
	if rec.Active {
		return cameraFromRecord(rec), nil
	}

	if rec.Overlay {
		base, ok := p.cameras[rec.BaseID]
		if !ok {
			return Camera{}, ErrCameraNotFound
		}
		if !base.Active {
			return Camera{}, ErrOverlayBase
		}
	}
	if p.activeCountLocked() >= p.cfg.MaxActive {
		return Camera{}, ErrActiveLimit
	}

	rec.Active = true
	return cameraFromRecord(rec), nil
}

// Deactivate deactivates one camera and every overlay of a base camera.
func (p *CameraStackProjector) Deactivate(cameraID string) (Camera, error) {
	cameraID = strings.TrimSpace(cameraID)

	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.cameras[cameraID]
	if !ok {
		return Camera{}, ErrCameraNotFound
	}
	rec.Active = false
	if !rec.Overlay {
		for _, child := range p.cameras {
			if child.Overlay && child.BaseID == rec.ID {
				child.Active = false
			}
		}
	}
	return cameraFromRecord(rec), nil
}

// BeginFrame freezes every pending parameter and advances the frame number.
func (p *CameraStackProjector) BeginFrame() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.frame++
	for _, rec := range p.cameras {
		rec.FrameViewport = rec.Viewport
		rec.FrameProj = rec.Projection
		rec.FrameClear = rec.Clear
		rec.Pixels, rec.Skipped = pixelViewport(rec.FrameViewport, p.cfg)
	}
	return p.frame
}

// PublishStack returns the ordered layers of the current frame.
func (p *CameraStackProjector) PublishStack() (CameraStack, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	stack := CameraStack{Frame: p.frame}
	bases := p.orderedBasesLocked()
	for _, base := range bases {
		if !base.Active || base.Skipped {
			continue
		}
		stack.Layers = append(stack.Layers, layerFromRecord(base))
		for _, id := range p.order {
			overlay := p.cameras[id]
			if overlay.Overlay && overlay.BaseID == base.ID && overlay.Active && !overlay.Skipped {
				stack.Layers = append(stack.Layers, layerFromRecord(overlay))
			}
		}
	}
	return stack, nil
}

// ClearOrder lists the base cameras that clear, in publish order.
func (p *CameraStackProjector) ClearOrder() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	var order []string
	for _, base := range p.orderedBasesLocked() {
		if base.Active && !base.Skipped && base.FrameClear {
			order = append(order, base.ID)
		}
	}
	return order
}

// CameraStateOf returns the effective state of one camera.
func (p *CameraStackProjector) CameraStateOf(cameraID string) (Camera, bool) {
	cameraID = strings.TrimSpace(cameraID)

	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.cameras[cameraID]
	if !ok {
		return Camera{}, false
	}
	return cameraFromRecord(rec), true
}

// Snapshot exports the whole stack.
func (p *CameraStackProjector) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	cameras := make([]snapshotCamera, 0, len(p.order))
	for _, id := range p.order {
		cameras = append(cameras, snapshotCameraFromRecord(p.cameras[id]))
	}
	payload := snapshotPayload{
		Version: snapshotVersion,
		Config:  p.cfg,
		Frame:   p.frame,
		Next:    p.next,
		Order:   append([]string(nil), p.order...),
		Cameras: cameras,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (p *CameraStackProjector) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var payload snapshotPayload
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureJSONEnd(decoder); err != nil {
		return ErrBadSnapshot
	}
	cfg, frame, next, order, cameras, err := validateSnapshot(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	p.cfg = cfg
	p.frame = frame
	p.next = next
	p.order = order
	p.cameras = cameras
	return nil
}

const snapshotVersion = 1

type snapshotPayload struct {
	Version int              `json:"version"`
	Config  StackConfig      `json:"config"`
	Frame   int              `json:"frame"`
	Next    int              `json:"next"`
	Order   []string         `json:"order"`
	Cameras []snapshotCamera `json:"cameras"`
}

type snapshotCamera struct {
	ID              string         `json:"id"`
	Depth           int            `json:"depth"`
	BaseID          string         `json:"base_id,omitempty"`
	Overlay         bool           `json:"overlay,omitempty"`
	Active          bool           `json:"active,omitempty"`
	RegisterOrder   int            `json:"register_order"`
	Viewport        NormalizedRect `json:"viewport"`
	Projection      Projection     `json:"projection"`
	Clear           bool           `json:"clear,omitempty"`
	FrameViewport   NormalizedRect `json:"frame_viewport"`
	FrameProjection Projection     `json:"frame_projection"`
	FrameClear      bool           `json:"frame_clear,omitempty"`
	Pixels          PixelRect      `json:"pixels"`
	Skipped         bool           `json:"skipped,omitempty"`
}

func snapshotCameraFromRecord(rec *cameraRecord) snapshotCamera {
	return snapshotCamera{
		ID:              rec.ID,
		Depth:           rec.Depth,
		BaseID:          rec.BaseID,
		Overlay:         rec.Overlay,
		Active:          rec.Active,
		RegisterOrder:   rec.RegisterOrder,
		Viewport:        rec.Viewport,
		Projection:      rec.Projection,
		Clear:           rec.Clear,
		FrameViewport:   rec.FrameViewport,
		FrameProjection: rec.FrameProj,
		FrameClear:      rec.FrameClear,
		Pixels:          rec.Pixels,
		Skipped:         rec.Skipped,
	}
}

func validateSnapshot(payload snapshotPayload) (StackConfig, int, int, []string, map[string]*cameraRecord, error) {
	if payload.Version != snapshotVersion || payload.Frame < 0 || payload.Next < 0 {
		return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
	}
	if len(payload.Cameras) != len(payload.Order) || payload.Next != len(payload.Order) {
		return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
	}

	cameras := make(map[string]*cameraRecord, len(payload.Cameras))
	for _, sc := range payload.Cameras {
		if sc.ID == "" || strings.TrimSpace(sc.ID) != sc.ID {
			return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
		}
		if _, exists := cameras[sc.ID]; exists {
			return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
		}
		if sc.RegisterOrder < 0 || sc.RegisterOrder >= len(payload.Order) {
			return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
		}
		if sc.Depth < 0 || sc.Depth > payload.Config.MaxDepth || !validProjection(sc.Projection) || !validProjection(sc.FrameProjection) || !validViewport(sc.Viewport) || !validViewport(sc.FrameViewport) {
			return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
		}
		pixels, skipped := pixelViewport(sc.FrameViewport, payload.Config)
		if pixels != sc.Pixels || skipped != sc.Skipped {
			return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
		}
		cameras[sc.ID] = &cameraRecord{
			ID:            sc.ID,
			Depth:         sc.Depth,
			BaseID:        sc.BaseID,
			Overlay:       sc.Overlay,
			Active:        sc.Active,
			RegisterOrder: sc.RegisterOrder,
			Viewport:      sc.Viewport,
			Projection:    sc.Projection,
			Clear:         sc.Clear,
			FrameViewport: sc.FrameViewport,
			FrameProj:     sc.FrameProjection,
			FrameClear:    sc.FrameClear,
			Pixels:        sc.Pixels,
			Skipped:       sc.Skipped,
		}
	}

	order := make([]string, len(payload.Order))
	for i, id := range payload.Order {
		if strings.TrimSpace(id) != id || id == "" {
			return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
		}
		rec, ok := cameras[id]
		if !ok || rec.RegisterOrder != i {
			return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
		}
		order[i] = id
	}

	active := 0
	for _, rec := range cameras {
		if rec.Overlay {
			if rec.BaseID == "" {
				return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
			}
			base, ok := cameras[rec.BaseID]
			if !ok || base.Overlay || rec.BaseID == rec.ID || (rec.Active && !base.Active) {
				return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
			}
			if rec.Clear || rec.FrameClear {
				return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
			}
		} else if rec.BaseID != "" {
			return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
		}
		if rec.Active {
			active++
		}
	}
	if payload.Config.MaxActive >= 0 && active > payload.Config.MaxActive {
		return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
	}
	if payload.Config.MaxCameras >= 0 && len(cameras) > payload.Config.MaxCameras {
		return StackConfig{}, 0, 0, nil, nil, ErrBadSnapshot
	}

	return payload.Config, payload.Frame, payload.Next, order, cameras, nil
}

func ensureJSONEnd(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err == nil {
		return ErrBadSnapshot
	} else if !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func (p *CameraStackProjector) orderedBasesLocked() []*cameraRecord {
	bases := make([]*cameraRecord, 0, len(p.order))
	for _, id := range p.order {
		rec, ok := p.cameras[id]
		if ok && !rec.Overlay {
			bases = append(bases, rec)
		}
	}
	sort.Slice(bases, func(i, j int) bool {
		if bases[i].Depth != bases[j].Depth {
			return bases[i].Depth < bases[j].Depth
		}
		return bases[i].RegisterOrder < bases[j].RegisterOrder
	})
	return bases
}

func (p *CameraStackProjector) hasOverlaysLocked(baseID string) bool {
	for _, rec := range p.cameras {
		if rec.Overlay && rec.BaseID == baseID {
			return true
		}
	}
	return false
}

func (p *CameraStackProjector) activeCountLocked() int {
	count := 0
	for _, rec := range p.cameras {
		if rec.Active {
			count++
		}
	}
	return count
}

func cameraFromRecord(rec *cameraRecord) Camera {
	return Camera{
		ID:            rec.ID,
		Depth:         rec.Depth,
		BaseID:        rec.BaseID,
		Overlay:       rec.Overlay,
		Active:        rec.Active,
		Viewport:      rec.FrameViewport,
		Pixels:        rec.Pixels,
		Projection:    rec.FrameProj,
		Clear:         rec.FrameClear,
		Skipped:       rec.Skipped,
		RegisterOrder: rec.RegisterOrder,
	}
}

func layerFromRecord(rec *cameraRecord) StackLayer {
	return StackLayer{
		CameraID:   rec.ID,
		Depth:      rec.Depth,
		BaseID:     rec.BaseID,
		Overlay:    rec.Overlay,
		Pixels:     rec.Pixels,
		Projection: rec.FrameProj,
		Clear:      rec.FrameClear,
	}
}

func validProjection(proj Projection) bool {
	if math.IsNaN(proj.FovY) || math.IsNaN(proj.Near) || math.IsNaN(proj.Far) ||
		math.IsInf(proj.FovY, 0) || math.IsInf(proj.Near, 0) || math.IsInf(proj.Far, 0) {
		return false
	}
	return proj.FovY > 0 && proj.Near > 0 && proj.Far > proj.Near
}

func validViewport(rect NormalizedRect) bool {
	if math.IsNaN(rect.X) || math.IsNaN(rect.Y) || math.IsNaN(rect.W) || math.IsNaN(rect.H) ||
		math.IsInf(rect.X, 0) || math.IsInf(rect.Y, 0) || math.IsInf(rect.W, 0) || math.IsInf(rect.H, 0) {
		return false
	}
	if rect.X < 0 || rect.Y < 0 || rect.W <= 0 || rect.H <= 0 {
		return false
	}
	return rect.X+rect.W <= 1 && rect.Y+rect.H <= 1
}

func pixelViewport(rect NormalizedRect, cfg StackConfig) (PixelRect, bool) {
	if cfg.TargetWidth <= 0 || cfg.TargetHeight <= 0 {
		return PixelRect{}, true
	}

	x := int(math.Round(rect.X * float64(cfg.TargetWidth)))
	y := int(math.Round(rect.Y * float64(cfg.TargetHeight)))
	w := int(math.Round(rect.W * float64(cfg.TargetWidth)))
	h := int(math.Round(rect.H * float64(cfg.TargetHeight)))

	if x < 0 {
		x = 0
	} else if x > cfg.TargetWidth {
		x = cfg.TargetWidth
	}
	if y < 0 {
		y = 0
	} else if y > cfg.TargetHeight {
		y = cfg.TargetHeight
	}
	if w < 0 {
		w = 0
	} else if x+w > cfg.TargetWidth {
		w = cfg.TargetWidth - x
	}
	if h < 0 {
		h = 0
	} else if y+h > cfg.TargetHeight {
		h = cfg.TargetHeight - y
	}
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}

	pixels := PixelRect{X: x, Y: y, W: w, H: h}
	return pixels, w == 0 || h == 0
}
