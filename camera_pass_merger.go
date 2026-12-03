package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// Configuration, declaration and ordering errors.
var (
	ErrBadConfig      = errors.New("invalid merger config")
	ErrInvalidPass    = errors.New("invalid pass declaration")
	ErrPassExists     = errors.New("pass already declared for camera")
	ErrPassNotFound   = errors.New("pass not found")
	ErrPassBudget     = errors.New("pass count over budget")
	ErrCycle          = errors.New("pass graph contains a cycle")
	ErrBadCameraOrder = errors.New("invalid camera order")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

// MergeConfig carries the hard limits of one merger.
type MergeConfig struct {
	MaxPasses int
}

// PassNode is one merged pass with every camera that declared it.
type PassNode struct {
	ID        string
	Key       string
	Cameras   []string
	Reads     []string
	Writes    []string
	Disabled  bool
	DeclOrder int
}

// PassOrder is the published order of one frame.
type PassOrder struct {
	Frame int
	Nodes []string
}

type passDecl struct {
	camera   string
	key      string
	reads    []string
	writes   []string
	seq      int
	disabled bool
}

type declSnapshot struct {
	Camera   string   `json:"camera"`
	Key      string   `json:"key"`
	Reads    []string `json:"reads"`
	Writes   []string `json:"writes"`
	Seq      int      `json:"seq"`
	Disabled bool     `json:"disabled"`
}

type mergerSnapshot struct {
	Config      MergeConfig
	Decls       []declSnapshot
	CameraOrder []string
	LastOrder   PassOrder
	HasOrder    bool
}

// CameraPassMerger merges same-key passes from multiple cameras and sequences
// the resulting pass graph by resource dependencies.
type CameraPassMerger struct {
	cfg         MergeConfig
	decls       []passDecl
	cameraOrder []string
	merged      []PassNode
	lastOrder   PassOrder
	hasOrder    bool
	frame       int
}

// NewCameraPassMerger builds an empty merger with the given limits.
func NewCameraPassMerger(cfg MergeConfig) *CameraPassMerger {
	return &CameraPassMerger{cfg: cfg}
}

// Config returns the limits the merger was built with.
func (m *CameraPassMerger) Config() MergeConfig {
	return m.cfg
}

// SetBudget changes the maximum number of merged passes per frame.
func (m *CameraPassMerger) SetBudget(n int) error {
	return errNotImplemented
}

// SetCameraOrder fixes the stable camera precedence used for tie breaks.
func (m *CameraPassMerger) SetCameraOrder(cameras []string) error {
	return errNotImplemented
}

// DeclarePass adds one camera pass with its read and write resources.
func (m *CameraPassMerger) DeclarePass(camera, key string, reads, writes []string) (PassNode, error) {
	return PassNode{}, errNotImplemented
}

// DisablePass disables one camera's declaration of a pass.
func (m *CameraPassMerger) DisablePass(camera, key string) error {
	return errNotImplemented
}

// Merge deduplicates passes with identical keys and identical resource sets.
func (m *CameraPassMerger) Merge() (int, error) {
	return 0, errNotImplemented
}

// Sequence returns the topological pass order of the current declarations.
func (m *CameraPassMerger) Sequence() ([]string, error) {
	return nil, errNotImplemented
}

// Publish sequences the current graph and makes it the frame order.
func (m *CameraPassMerger) Publish() (PassOrder, error) {
	return PassOrder{}, errNotImplemented
}

// Order returns the most recently published frame order.
func (m *CameraPassMerger) Order() (PassOrder, bool) {
	return PassOrder{}, false
}

// Nodes returns the merged pass nodes of the current declarations.
func (m *CameraPassMerger) Nodes() []PassNode {
	return nil
}

// Frame returns the number of published frames.
func (m *CameraPassMerger) Frame() int {
	return 0
}

// Snapshot exports declarations, camera order and the last published order.
func (m *CameraPassMerger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (m *CameraPassMerger) Restore(data []byte) error {
	return errNotImplemented
}
