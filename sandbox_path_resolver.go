package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the sandbox resolver.
var (
	ErrInvalidRoot     = errors.New("invalid sandbox root")
	ErrRootExists      = errors.New("sandbox root already registered")
	ErrRootNotFound    = errors.New("sandbox root not found")
	ErrInvalidPath     = errors.New("invalid sandbox path")
	ErrObjectExists    = errors.New("sandbox object already exists")
	ErrNotFound        = errors.New("sandbox object not found")
	ErrNotDirectory    = errors.New("path component is not a directory")
	ErrTypeMismatch    = errors.New("path type mismatch")
	ErrEscape          = errors.New("path escapes the sandbox root")
	ErrSymlinkBudget   = errors.New("symlink expansion budget exhausted")
	ErrUpLevelBudget   = errors.New("parent traversal budget exhausted")
	ErrPathSegments    = errors.New("path segment budget exhausted")
	ErrIdentityChanged = errors.New("object identity changed before open")
	ErrObjectLimit     = errors.New("sandbox object limit reached")
	ErrInvalidObject   = errors.New("invalid sandbox object")
	ErrBadSnapshot     = errors.New("malformed sandbox snapshot")
)

// Object kinds.
const (
	KindFile      = "file"
	KindDirectory = "directory"
	KindSymlink   = "symlink"
)

// Reject reason codes.
const (
	ReasonNotFound       = "not_found"
	ReasonNotDirectory   = "not_directory"
	ReasonTypeMismatch   = "type_mismatch"
	ReasonEscape         = "escape"
	ReasonSymlinkBudget  = "symlink_budget"
	ReasonUpLevelBudget  = "up_level_budget"
	ReasonPathBudget     = "path_budget"
	ReasonInvalidPath    = "invalid_path"
	ReasonIdentityChange = "identity_changed"
)

const snapshotVersion = 1

// SandboxConfig carries the resolution budgets.
type SandboxConfig struct {
	MaxSymlinkExpansions int
	MaxUpLevels          int
	MaxObjects           int
	MaxPathSegments      int
}

// RootHandle is the visible state of one sandbox root.
type RootHandle struct {
	ID          string
	ObjectCount int
}

// ObjectRef identifies one registered object inside a sandbox root.
type ObjectRef struct {
	RootID   string
	Path     string
	ObjectID string
	Kind     string
}

// Resolution is the outcome of one path resolution.
type Resolution struct {
	RootID            string
	Requested         string
	CanonicalPath     string
	ObjectID          string
	Kind              string
	SymlinkExpansions int
	UpLevels          int
}

// OpenedObject is one object opened after the identity re-check.
type OpenedObject struct {
	RootID        string
	CanonicalPath string
	ObjectID      string
	Kind          string
}

// RejectReason is the last rejection recorded for one requested path.
type RejectReason struct {
	RootID    string
	Requested string
	Code      string
	Detail    string
}

type sandboxObject struct {
	ObjectID      string
	Kind          string
	SymlinkTarget string
}

type sandboxRoot struct {
	ID      string
	Objects map[string]sandboxObject
}

type rejectKey struct {
	RootID    string
	Requested string
}

type pathReject struct {
	err     error
	segment int
	token   string
	detail  string
}

type snapshotRoot struct {
	ID      string           `json:"id"`
	Objects []snapshotObject `json:"objects"`
}

type snapshotObject struct {
	Path          string `json:"path"`
	ObjectID      string `json:"object_id"`
	Kind          string `json:"kind"`
	SymlinkTarget string `json:"symlink_target,omitempty"`
}

type snapshotData struct {
	Version      int             `json:"version"`
	Config       *SandboxConfig  `json:"config"`
	NextObjectID *int            `json:"next_object_id"`
	Roots        *[]snapshotRoot `json:"roots"`
	Reasons      []RejectReason  `json:"reasons,omitempty"`
}

// SandboxPathResolver owns sandbox roots, their objects and the bounded path
// resolution with an open-time identity re-check.
type SandboxPathResolver struct {
	cfg          SandboxConfig
	mu           sync.Mutex
	roots        map[string]*sandboxRoot
	reasons      map[rejectKey]RejectReason
	nextObjectID int
}

// NewSandboxPathResolver builds an empty resolver with the given budgets.
func NewSandboxPathResolver(cfg SandboxConfig) *SandboxPathResolver {
	return &SandboxPathResolver{
		cfg:     cfg,
		roots:   make(map[string]*sandboxRoot),
		reasons: make(map[rejectKey]RejectReason),
	}
}

// Config returns the budgets the resolver was built with.
func (s *SandboxPathResolver) Config() SandboxConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// AddRoot registers one sandbox root.
func (s *SandboxPathResolver) AddRoot(rootID string) (RootHandle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureStateLocked()

	if strings.TrimSpace(rootID) == "" {
		return RootHandle{}, ErrInvalidRoot
	}
	if _, exists := s.roots[rootID]; exists {
		return RootHandle{}, ErrRootExists
	}

	root := &sandboxRoot{ID: rootID, Objects: make(map[string]sandboxObject)}
	root.Objects["/"] = sandboxObject{
		ObjectID: s.newObjectIDLocked(),
		Kind:     KindDirectory,
	}
	s.roots[rootID] = root
	return RootHandle{ID: rootID, ObjectCount: root.objectCount()}, nil
}

// RootOf returns one sandbox root record.
func (s *SandboxPathResolver) RootOf(rootID string) (RootHandle, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	root, ok := s.roots[rootID]
	if !ok {
		return RootHandle{}, false
	}
	return RootHandle{ID: root.ID, ObjectCount: root.objectCount()}, true
}

// AddDirectory registers one directory under an existing parent directory.
func (s *SandboxPathResolver) AddDirectory(rootID, path string) (ObjectRef, error) {
	return s.addObject(rootID, path, KindDirectory, "")
}

// AddFile registers one regular file under an existing parent directory.
func (s *SandboxPathResolver) AddFile(rootID, path string) (ObjectRef, error) {
	return s.addObject(rootID, path, KindFile, "")
}

// AddSymlink registers one symbolic link with an absolute or relative target.
func (s *SandboxPathResolver) AddSymlink(rootID, path, target string) (ObjectRef, error) {
	if strings.TrimSpace(target) == "" {
		return ObjectRef{}, ErrInvalidPath
	}
	return s.addObject(rootID, path, KindSymlink, target)
}

// AddHardlink registers one alias path that shares the target object identity.
func (s *SandboxPathResolver) AddHardlink(rootID, path, existingPath string) (ObjectRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureStateLocked()

	root, ok := s.roots[rootID]
	if !ok {
		return ObjectRef{}, ErrRootNotFound
	}
	if err := validateObjectPath(path); err != nil {
		return ObjectRef{}, err
	}
	if _, exists := root.Objects[path]; exists {
		return ObjectRef{}, ErrObjectExists
	}
	if err := s.validateParentLocked(root, path); err != nil {
		return ObjectRef{}, err
	}

	source, err := s.hardlinkSourceLocked(root, rootID, existingPath)
	if err != nil {
		return ObjectRef{}, err
	}
	if len(root.Objects) >= s.cfg.MaxObjects {
		return ObjectRef{}, ErrObjectLimit
	}

	root.Objects[path] = source
	return ObjectRef{RootID: rootID, Path: path, ObjectID: source.ObjectID, Kind: source.Kind}, nil
}

// Resolve walks one relative path segment by segment within its budgets.
func (s *SandboxPathResolver) Resolve(rootID, path string) (Resolution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	root, ok := s.roots[rootID]
	if !ok {
		return Resolution{}, ErrRootNotFound
	}

	res, rejected := s.resolveLocked(root, rootID, path)
	if rejected != nil {
		s.recordReasonLocked(rootID, path, rejected)
		return Resolution{}, rejected.err
	}
	delete(s.reasons, rejectKey{RootID: rootID, Requested: path})
	return res, nil
}

// Open re-checks the object identity recorded by Resolve and opens it.
func (s *SandboxPathResolver) Open(res Resolution) (OpenedObject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	root, ok := s.roots[res.RootID]
	if !ok {
		return OpenedObject{}, ErrRootNotFound
	}
	obj, ok := root.Objects[res.CanonicalPath]
	if !ok {
		s.recordReasonValueLocked(RejectReason{
			RootID:    res.RootID,
			Requested: res.Requested,
			Code:      ReasonNotFound,
			Detail:    fmt.Sprintf("canonical object %q is missing at open", res.CanonicalPath),
		})
		return OpenedObject{}, ErrNotFound
	}
	if obj.ObjectID != res.ObjectID || obj.Kind != res.Kind {
		s.recordReasonValueLocked(RejectReason{
			RootID:    res.RootID,
			Requested: res.Requested,
			Code:      ReasonIdentityChange,
			Detail: fmt.Sprintf("canonical object %q changed before open: resolved %s/%s, found %s/%s",
				res.CanonicalPath, res.ObjectID, res.Kind, obj.ObjectID, obj.Kind),
		})
		return OpenedObject{}, ErrIdentityChanged
	}

	return OpenedObject{
		RootID:        res.RootID,
		CanonicalPath: res.CanonicalPath,
		ObjectID:      obj.ObjectID,
		Kind:          obj.Kind,
	}, nil
}

// ReplaceObject swaps the object identity behind one path.
func (s *SandboxPathResolver) ReplaceObject(rootID, path, objectID string) (ObjectRef, error) {
	if strings.TrimSpace(objectID) == "" {
		return ObjectRef{}, ErrInvalidObject
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	root, ok := s.roots[rootID]
	if !ok {
		return ObjectRef{}, ErrRootNotFound
	}
	res, rejected := s.resolveLocked(root, rootID, path)
	if rejected != nil {
		return ObjectRef{}, rejected.err
	}
	obj, ok := root.Objects[res.CanonicalPath]
	if !ok {
		return ObjectRef{}, ErrNotFound
	}
	obj.ObjectID = objectID
	root.Objects[res.CanonicalPath] = obj
	return ObjectRef{
		RootID:   rootID,
		Path:     res.CanonicalPath,
		ObjectID: obj.ObjectID,
		Kind:     obj.Kind,
	}, nil
}

// Reason returns the last rejection recorded for one requested path.
func (s *SandboxPathResolver) Reason(rootID, path string) (RejectReason, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reason, ok := s.reasons[rejectKey{RootID: rootID, Requested: path}]
	return reason, ok
}

// Snapshot exports roots and their object tables.
func (s *SandboxPathResolver) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	roots := make([]snapshotRoot, 0, len(s.roots))
	for _, root := range s.roots {
		paths := make([]string, 0, len(root.Objects))
		for path := range root.Objects {
			paths = append(paths, path)
		}
		sort.Strings(paths)

		objects := make([]snapshotObject, 0, len(paths))
		for _, path := range paths {
			obj := root.Objects[path]
			objects = append(objects, snapshotObject{
				Path:          path,
				ObjectID:      obj.ObjectID,
				Kind:          obj.Kind,
				SymlinkTarget: obj.SymlinkTarget,
			})
		}
		roots = append(roots, snapshotRoot{ID: root.ID, Objects: objects})
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].ID < roots[j].ID })

	reasons := make([]RejectReason, 0, len(s.reasons))
	for _, reason := range s.reasons {
		reasons = append(reasons, reason)
	}
	sort.Slice(reasons, func(i, j int) bool {
		if reasons[i].RootID != reasons[j].RootID {
			return reasons[i].RootID < reasons[j].RootID
		}
		return reasons[i].Requested < reasons[j].Requested
	})

	cfg := s.cfg
	nextObjectID := s.nextObjectID
	payload := snapshotData{
		Version:      snapshotVersion,
		Config:       &cfg,
		NextObjectID: &nextObjectID,
		Roots:        &roots,
		Reasons:      reasons,
	}
	return json.Marshal(payload)
}

// Restore replaces the whole resolver state from a snapshot.
func (s *SandboxPathResolver) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	payload, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion || payload.Config == nil || payload.NextObjectID == nil || payload.Roots == nil || *payload.NextObjectID < 0 {
		return ErrBadSnapshot
	}

	roots := make(map[string]*sandboxRoot, len(*payload.Roots))
	for _, snapshotRoot := range *payload.Roots {
		if strings.TrimSpace(snapshotRoot.ID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := roots[snapshotRoot.ID]; exists {
			return ErrBadSnapshot
		}
		objects := make(map[string]sandboxObject, len(snapshotRoot.Objects))
		for _, snapshotObject := range snapshotRoot.Objects {
			if err := validateSnapshotObject(snapshotObject); err != nil {
				return ErrBadSnapshot
			}
			if _, exists := objects[snapshotObject.Path]; exists {
				return ErrBadSnapshot
			}
			objects[snapshotObject.Path] = sandboxObject{
				ObjectID:      snapshotObject.ObjectID,
				Kind:          snapshotObject.Kind,
				SymlinkTarget: snapshotObject.SymlinkTarget,
			}
		}
		rootObject, ok := objects["/"]
		if !ok || rootObject.Kind != KindDirectory {
			return ErrBadSnapshot
		}
		for path := range objects {
			if path == "/" {
				continue
			}
			parent, ok := objects[parentOf(path)]
			if !ok || parent.Kind != KindDirectory {
				return ErrBadSnapshot
			}
		}
		roots[snapshotRoot.ID] = &sandboxRoot{ID: snapshotRoot.ID, Objects: objects}
	}

	reasons := make(map[rejectKey]RejectReason, len(payload.Reasons))
	for _, reason := range payload.Reasons {
		if !validReasonCode(reason.Code) || strings.TrimSpace(reason.RootID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := roots[reason.RootID]; !ok {
			return ErrBadSnapshot
		}
		key := rejectKey{RootID: reason.RootID, Requested: reason.Requested}
		if _, exists := reasons[key]; exists {
			return ErrBadSnapshot
		}
		reasons[key] = reason
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = *payload.Config
	s.nextObjectID = *payload.NextObjectID
	s.roots = roots
	s.reasons = reasons
	return nil
}

func (s *SandboxPathResolver) addObject(rootID, path, kind, symlinkTarget string) (ObjectRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureStateLocked()

	root, ok := s.roots[rootID]
	if !ok {
		return ObjectRef{}, ErrRootNotFound
	}
	if err := validateObjectPath(path); err != nil {
		return ObjectRef{}, err
	}
	if _, exists := root.Objects[path]; exists {
		return ObjectRef{}, ErrObjectExists
	}
	if err := s.validateParentLocked(root, path); err != nil {
		return ObjectRef{}, err
	}
	if len(root.Objects) >= s.cfg.MaxObjects {
		return ObjectRef{}, ErrObjectLimit
	}

	obj := sandboxObject{
		ObjectID:      s.newObjectIDLocked(),
		Kind:          kind,
		SymlinkTarget: symlinkTarget,
	}
	root.Objects[path] = obj
	return ObjectRef{RootID: rootID, Path: path, ObjectID: obj.ObjectID, Kind: obj.Kind}, nil
}

func (s *SandboxPathResolver) validateParentLocked(root *sandboxRoot, path string) error {
	if path == "/" {
		return nil
	}
	parent, ok := root.Objects[parentOf(path)]
	if !ok {
		return ErrNotFound
	}
	if parent.Kind != KindDirectory {
		return ErrNotDirectory
	}
	return nil
}

func (s *SandboxPathResolver) hardlinkSourceLocked(root *sandboxRoot, rootID, existingPath string) (sandboxObject, error) {
	if validateObjectPath(existingPath) == nil {
		obj, ok := root.Objects[existingPath]
		if !ok {
			return sandboxObject{}, ErrNotFound
		}
		return obj, nil
	}

	res, rejected := s.resolveLocked(root, rootID, existingPath)
	if rejected != nil {
		return sandboxObject{}, rejected.err
	}
	obj, ok := root.Objects[res.CanonicalPath]
	if !ok {
		return sandboxObject{}, ErrNotFound
	}
	return obj, nil
}

func (s *SandboxPathResolver) resolveLocked(root *sandboxRoot, rootID, requested string) (Resolution, *pathReject) {
	stack := make([]string, 0, 8)
	pending := resolutionTokens(requested)
	segments := 0
	symlinkExpansions := 0
	upLevels := 0

	for {
		token, ok := nextNonEmptyToken(&pending)
		if !ok {
			canonical := canonicalFromStack(stack)
			obj, exists := root.Objects[canonical]
			if !exists {
				return Resolution{}, newPathReject(ErrNotFound, segments, "", "final directory object is missing")
			}
			if obj.Kind != KindDirectory {
				return Resolution{}, newPathReject(ErrTypeMismatch, segments, "", "path does not end in a directory")
			}
			return Resolution{
				RootID:            rootID,
				Requested:         requested,
				CanonicalPath:     canonical,
				ObjectID:          obj.ObjectID,
				Kind:              obj.Kind,
				SymlinkExpansions: symlinkExpansions,
				UpLevels:          upLevels,
			}, nil
		}

		segments++
		if segments > s.cfg.MaxPathSegments {
			return Resolution{}, newPathReject(ErrPathSegments, segments, token,
				fmt.Sprintf("path segment budget %d exhausted", s.cfg.MaxPathSegments))
		}

		switch token {
		case "":
			continue
		case ".":
			continue
		case "..":
			if upLevels+1 > s.cfg.MaxUpLevels {
				return Resolution{}, newPathReject(ErrUpLevelBudget, segments, token,
					fmt.Sprintf("parent traversal budget %d exhausted", s.cfg.MaxUpLevels))
			}
			if len(stack) == 0 {
				return Resolution{}, newPathReject(ErrEscape, segments, token, "parent traversal above the root directory")
			}
			stack = stack[:len(stack)-1]
			upLevels++
			continue
		default:
			parent := canonicalFromStack(stack)
			canonical := childCanonical(parent, token)
			obj, exists := root.Objects[canonical]
			if !exists {
				return Resolution{}, newPathReject(ErrNotFound, segments, token,
					fmt.Sprintf("object %q does not exist", canonical))
			}

			switch obj.Kind {
			case KindDirectory:
				stack = append(stack, token)
			case KindFile:
				trailingSeparator := false
				for len(pending) > 0 {
					remaining := pending[0]
					pending = pending[1:]
					switch remaining {
					case "":
						trailingSeparator = true
						continue
					case ".":
						trailingSeparator = false
						segments++
						if segments > s.cfg.MaxPathSegments {
							return Resolution{}, newPathReject(ErrPathSegments, segments, remaining,
								fmt.Sprintf("path segment budget %d exhausted", s.cfg.MaxPathSegments))
						}
						continue
					default:
						return Resolution{}, newPathReject(ErrNotDirectory, segments, token,
							fmt.Sprintf("file %q is not the final path component", canonical))
					}
				}
				if trailingSeparator {
					return Resolution{}, newPathReject(ErrTypeMismatch, segments, token,
						fmt.Sprintf("file %q cannot satisfy a trailing path separator", canonical))
				}
				return Resolution{
					RootID:            rootID,
					Requested:         requested,
					CanonicalPath:     canonical,
					ObjectID:          obj.ObjectID,
					Kind:              obj.Kind,
					SymlinkExpansions: symlinkExpansions,
					UpLevels:          upLevels,
				}, nil
			case KindSymlink:
				if symlinkExpansions >= s.cfg.MaxSymlinkExpansions {
					return Resolution{}, newPathReject(ErrSymlinkBudget, segments, token,
						fmt.Sprintf("symlink expansion budget %d exhausted", s.cfg.MaxSymlinkExpansions))
				}
				symlinkExpansions++

				target := obj.SymlinkTarget
				var targetParts []string
				if strings.HasPrefix(target, "/") {
					stack = stack[:0]
					targetParts = resolutionTokens(target)
				} else {
					targetParts = resolutionTokens(target)
				}
				expanded := make([]string, 0, len(targetParts)+len(pending))
				expanded = append(expanded, targetParts...)
				expanded = append(expanded, pending...)
				pending = expanded
			default:
				return Resolution{}, newPathReject(ErrNotFound, segments, token,
					fmt.Sprintf("object %q has an unknown type", canonical))
			}
		}
	}
}

func (s *SandboxPathResolver) newObjectIDLocked() string {
	for {
		s.nextObjectID++
		candidate := fmt.Sprintf("obj-%d", s.nextObjectID)
		if !s.objectIDInUseLocked(candidate) {
			return candidate
		}
	}
}

func (s *SandboxPathResolver) objectIDInUseLocked(objectID string) bool {
	for _, root := range s.roots {
		for _, obj := range root.Objects {
			if obj.ObjectID == objectID {
				return true
			}
		}
	}
	return false
}

func (s *SandboxPathResolver) recordReasonLocked(rootID, requested string, rejected *pathReject) {
	code := reasonCode(rejected.err)
	if code == "" {
		return
	}
	s.ensureStateLocked()
	s.reasons[rejectKey{RootID: rootID, Requested: requested}] = RejectReason{
		RootID:    rootID,
		Requested: requested,
		Code:      code,
		Detail:    rejected.detail,
	}
}

func (s *SandboxPathResolver) recordReasonValueLocked(reason RejectReason) {
	s.ensureStateLocked()
	s.reasons[rejectKey{RootID: reason.RootID, Requested: reason.Requested}] = reason
}

func (s *SandboxPathResolver) ensureStateLocked() {
	if s.roots == nil {
		s.roots = make(map[string]*sandboxRoot)
	}
	if s.reasons == nil {
		s.reasons = make(map[rejectKey]RejectReason)
	}
}

func (root *sandboxRoot) objectCount() int {
	return len(root.Objects)
}

func newPathReject(err error, segment int, token, detail string) *pathReject {
	if segment > 0 {
		detail = fmt.Sprintf("segment %d", segment) + detailSuffix(token) + ": " + detail
	}
	return &pathReject{err: err, segment: segment, token: token, detail: detail}
}

func detailSuffix(token string) string {
	if token == "" {
		return ""
	}
	return fmt.Sprintf(" (%q)", token)
}

func reasonCode(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return ReasonNotFound
	case errors.Is(err, ErrNotDirectory):
		return ReasonNotDirectory
	case errors.Is(err, ErrTypeMismatch):
		return ReasonTypeMismatch
	case errors.Is(err, ErrEscape):
		return ReasonEscape
	case errors.Is(err, ErrSymlinkBudget):
		return ReasonSymlinkBudget
	case errors.Is(err, ErrUpLevelBudget):
		return ReasonUpLevelBudget
	case errors.Is(err, ErrPathSegments):
		return ReasonPathBudget
	case errors.Is(err, ErrInvalidPath):
		return ReasonInvalidPath
	case errors.Is(err, ErrIdentityChanged):
		return ReasonIdentityChange
	default:
		return ""
	}
}

func validReasonCode(code string) bool {
	switch code {
	case ReasonNotFound, ReasonNotDirectory, ReasonTypeMismatch, ReasonEscape,
		ReasonSymlinkBudget, ReasonUpLevelBudget, ReasonPathBudget,
		ReasonInvalidPath, ReasonIdentityChange:
		return true
	default:
		return false
	}
}

func validateObjectPath(path string) error {
	if !strings.HasPrefix(path, "/") {
		return ErrInvalidPath
	}
	if path == "/" {
		return nil
	}
	if strings.HasSuffix(path, "/") {
		return ErrInvalidPath
	}
	parts := strings.Split(path[1:], "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return ErrInvalidPath
		}
	}
	return nil
}

func validateSnapshotObject(obj snapshotObject) error {
	if strings.TrimSpace(obj.ObjectID) == "" {
		return ErrBadSnapshot
	}
	if validateObjectPath(obj.Path) != nil {
		return ErrBadSnapshot
	}
	switch obj.Kind {
	case KindFile, KindDirectory:
		if obj.SymlinkTarget != "" {
			return ErrBadSnapshot
		}
	case KindSymlink:
		if strings.TrimSpace(obj.SymlinkTarget) == "" {
			return ErrBadSnapshot
		}
	default:
		return ErrBadSnapshot
	}
	return nil
}

func resolutionTokens(path string) []string {
	if strings.HasPrefix(path, "/") {
		return strings.Split(path[1:], "/")
	}
	return strings.Split(path, "/")
}

func nextNonEmptyToken(pending *[]string) (string, bool) {
	for len(*pending) > 0 {
		token := (*pending)[0]
		*pending = (*pending)[1:]
		if token == "" {
			continue
		}
		return token, true
	}
	return "", false
}

func canonicalFromStack(stack []string) string {
	if len(stack) == 0 {
		return "/"
	}
	return "/" + strings.Join(stack, "/")
}

func childCanonical(parent, name string) string {
	if parent == "/" {
		return "/" + name
	}
	return parent + "/" + name
}

func parentOf(path string) string {
	index := strings.LastIndex(path, "/")
	if index <= 0 {
		return "/"
	}
	return path[:index]
}

func decodeSnapshot(data []byte) (snapshotData, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var payload snapshotData
	if err := decoder.Decode(&payload); err != nil {
		return snapshotData{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return snapshotData{}, ErrBadSnapshot
		}
		return snapshotData{}, err
	}
	return payload, nil
}
