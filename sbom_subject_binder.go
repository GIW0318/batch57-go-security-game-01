package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidArtifact    = errors.New("invalid artifact")
	ErrArtifactExists     = errors.New("artifact already registered")
	ErrArtifactNotFound   = errors.New("artifact not found")
	ErrInvalidSBOM        = errors.New("invalid sbom submission")
	ErrInvalidDigest      = errors.New("invalid subject digest")
	ErrSameDigest         = errors.New("digest unchanged")
	ErrGenerationConflict = errors.New("generation conflict")
	ErrBadSnapshot        = errors.New("malformed binder snapshot")
)

// Binding states.
const (
	BindingActive     = "active"
	BindingPending    = "pending"
	BindingSuperseded = "superseded"
	BindingHistorical = "historical"
)

// Artifact is one registered artifact with its current subject digest.
type Artifact struct {
	ID     string
	Digest string
	Epoch  int
}

// Binding is one SBOM bound to a declared subject digest.
type Binding struct {
	SBOMID     string
	ArtifactID string
	Subjects   []string
	Primary    string
	Generation int
	Epoch      int
	State      string
	Components []string
}

// SbomSubjectBinder owns artifacts and SBOM bindings.
type SbomSubjectBinder struct {
	mu        sync.Mutex
	artifacts map[string]Artifact
	bindings  map[string]Binding
}

// NewSbomSubjectBinder builds an empty binder.
func NewSbomSubjectBinder() *SbomSubjectBinder {
	return &SbomSubjectBinder{
		artifacts: make(map[string]Artifact),
		bindings:  make(map[string]Binding),
	}
}

// RegisterArtifact adds one artifact with its first subject digest.
func (b *SbomSubjectBinder) RegisterArtifact(artifactID, digest string) (Artifact, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	if isBlank(artifactID) || isBlank(digest) {
		return Artifact{}, ErrInvalidArtifact
	}
	if _, ok := b.artifacts[artifactID]; ok {
		return Artifact{}, ErrArtifactExists
	}

	artifact := Artifact{ID: artifactID, Digest: digest, Epoch: 1}
	b.artifacts[artifactID] = artifact
	return artifact, nil
}

// RebuildArtifact replaces the digest and retires all earlier bindings.
func (b *SbomSubjectBinder) RebuildArtifact(artifactID, newDigest string) (Artifact, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	artifact, ok := b.artifacts[artifactID]
	if !ok {
		return Artifact{}, ErrArtifactNotFound
	}
	if isBlank(newDigest) {
		return Artifact{}, ErrInvalidDigest
	}
	if artifact.Digest == newDigest {
		return Artifact{}, ErrSameDigest
	}

	artifact.Digest = newDigest
	artifact.Epoch++
	b.artifacts[artifactID] = artifact

	for sbomID, binding := range b.bindings {
		if binding.ArtifactID != artifactID {
			continue
		}
		binding.State = BindingHistorical
		b.bindings[sbomID] = binding
	}

	return artifact, nil
}

// SubmitSBOM declares one SBOM for an artifact at a generation.
func (b *SbomSubjectBinder) SubmitSBOM(sbomID, artifactID string, subjects []string, generation int, components []string) (Binding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	if isBlank(sbomID) || len(subjects) == 0 || generation < 1 {
		return Binding{}, ErrInvalidSBOM
	}
	for _, subject := range subjects {
		if isBlank(subject) {
			return Binding{}, ErrInvalidSBOM
		}
	}

	artifact, ok := b.artifacts[artifactID]
	if !ok {
		return Binding{}, ErrArtifactNotFound
	}

	primary := subjects[0]
	if existing, ok := b.bindings[sbomID]; ok {
		if existing.ArtifactID == artifactID && existing.Generation == generation && existing.Primary == primary {
			return cloneBinding(existing), nil
		}
		return Binding{}, ErrGenerationConflict
	}

	if existing, ok := b.bindingForGeneration(artifactID, generation); ok {
		if existing.Primary == primary {
			return cloneBinding(existing), nil
		}
		return Binding{}, ErrGenerationConflict
	}

	binding := Binding{
		SBOMID:     sbomID,
		ArtifactID: artifactID,
		Subjects:   cloneStrings(subjects),
		Primary:    primary,
		Generation: generation,
		Epoch:      artifact.Epoch,
		Components: cloneStrings(components),
	}

	if primary != artifact.Digest {
		binding.State = BindingPending
	} else {
		binding.State = BindingActive
		if active, ok := b.activeBinding(artifactID); ok {
			if active.Generation > generation {
				binding.State = BindingSuperseded
			} else {
				active.State = BindingSuperseded
				b.bindings[active.SBOMID] = active
			}
		}
	}

	b.bindings[sbomID] = binding
	return cloneBinding(binding), nil
}

// CurrentBinding returns the binding that participates in judgement.
func (b *SbomSubjectBinder) CurrentBinding(artifactID string) (Binding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	if _, ok := b.artifacts[artifactID]; !ok {
		return Binding{}, false
	}
	binding, ok := b.activeBinding(artifactID)
	if !ok {
		return Binding{}, false
	}
	return cloneBinding(binding), true
}

// CurrentComponents returns the components of the current binding.
func (b *SbomSubjectBinder) CurrentComponents(artifactID string) ([]string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	if _, ok := b.artifacts[artifactID]; !ok {
		return nil, false
	}
	binding, ok := b.activeBinding(artifactID)
	if !ok {
		return nil, false
	}
	return cloneStrings(binding.Components), true
}

// History lists the bindings retired by artifact rebuilds.
func (b *SbomSubjectBinder) History(artifactID string) []Binding {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	var history []Binding
	for _, binding := range b.bindings {
		if binding.ArtifactID == artifactID && binding.State == BindingHistorical {
			history = append(history, cloneBinding(binding))
		}
	}
	sort.Slice(history, func(i, j int) bool {
		if history[i].Generation != history[j].Generation {
			return history[i].Generation > history[j].Generation
		}
		return history[i].SBOMID < history[j].SBOMID
	})
	return history
}

// PendingBindings lists bindings whose primary digest does not match.
func (b *SbomSubjectBinder) PendingBindings() []Binding {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	var pending []Binding
	for _, binding := range b.bindings {
		if binding.State == BindingPending {
			pending = append(pending, cloneBinding(binding))
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].ArtifactID != pending[j].ArtifactID {
			return pending[i].ArtifactID < pending[j].ArtifactID
		}
		return pending[i].SBOMID < pending[j].SBOMID
	})
	return pending
}

// BindingState returns one binding record.
func (b *SbomSubjectBinder) BindingState(sbomID string) (Binding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	binding, ok := b.bindings[sbomID]
	if !ok {
		return Binding{}, false
	}
	return cloneBinding(binding), true
}

// ArtifactState returns one artifact record.
func (b *SbomSubjectBinder) ArtifactState(artifactID string) (Artifact, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	artifact, ok := b.artifacts[artifactID]
	return artifact, ok
}

// Snapshot exports artifacts and bindings.
func (b *SbomSubjectBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	artifacts := make([]Artifact, 0, len(b.artifacts))
	for _, artifact := range b.artifacts {
		artifacts = append(artifacts, artifact)
	}
	sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].ID < artifacts[j].ID })

	bindings := make([]Binding, 0, len(b.bindings))
	for _, binding := range b.bindings {
		bindings = append(bindings, cloneBinding(binding))
	}
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].SBOMID < bindings[j].SBOMID })

	data, err := json.Marshal(binderSnapshot{
		Version:   binderSnapshotVersion,
		Artifacts: artifacts,
		Bindings:  bindings,
	})
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (b *SbomSubjectBinder) Restore(data []byte) error {
	var snapshot binderSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != binderSnapshotVersion || snapshot.Artifacts == nil || snapshot.Bindings == nil {
		return ErrBadSnapshot
	}

	artifacts := make(map[string]Artifact, len(snapshot.Artifacts))
	for _, artifact := range snapshot.Artifacts {
		if isBlank(artifact.ID) || isBlank(artifact.Digest) || artifact.Epoch < 1 {
			return ErrBadSnapshot
		}
		if _, exists := artifacts[artifact.ID]; exists {
			return ErrBadSnapshot
		}
		artifacts[artifact.ID] = artifact
	}

	bindings := make(map[string]Binding, len(snapshot.Bindings))
	for _, binding := range snapshot.Bindings {
		if isBlank(binding.SBOMID) || isBlank(binding.ArtifactID) || binding.Generation < 1 || binding.Epoch < 1 {
			return ErrBadSnapshot
		}
		if len(binding.Subjects) == 0 || isBlank(binding.Primary) || binding.Subjects[0] != binding.Primary {
			return ErrBadSnapshot
		}
		for _, subject := range binding.Subjects {
			if isBlank(subject) {
				return ErrBadSnapshot
			}
		}
		if !validBindingState(binding.State) {
			return ErrBadSnapshot
		}
		artifact, ok := artifacts[binding.ArtifactID]
		if !ok || binding.Epoch > artifact.Epoch {
			return ErrBadSnapshot
		}
		if _, exists := bindings[binding.SBOMID]; exists {
			return ErrBadSnapshot
		}
		bindings[binding.SBOMID] = cloneBinding(binding)
	}

	if !validRestoredStates(artifacts, bindings) {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.artifacts = artifacts
	b.bindings = bindings
	return nil
}

const binderSnapshotVersion = 1

type binderSnapshot struct {
	Version   int        `json:"version"`
	Artifacts []Artifact `json:"artifacts"`
	Bindings  []Binding  `json:"bindings"`
}

func (b *SbomSubjectBinder) init() {
	if b.artifacts == nil {
		b.artifacts = make(map[string]Artifact)
	}
	if b.bindings == nil {
		b.bindings = make(map[string]Binding)
	}
}

func (b *SbomSubjectBinder) bindingForGeneration(artifactID string, generation int) (Binding, bool) {
	for _, binding := range b.bindings {
		if binding.ArtifactID == artifactID && binding.Generation == generation {
			return binding, true
		}
	}
	return Binding{}, false
}

func (b *SbomSubjectBinder) activeBinding(artifactID string) (Binding, bool) {
	for _, binding := range b.bindings {
		if binding.ArtifactID == artifactID && binding.State == BindingActive {
			return binding, true
		}
	}
	return Binding{}, false
}

func validRestoredStates(artifacts map[string]Artifact, bindings map[string]Binding) bool {
	type candidateSet struct {
		active     *Binding
		superseded []Binding
	}
	candidates := make(map[string]candidateSet)

	for _, binding := range bindings {
		artifact := artifacts[binding.ArtifactID]
		switch binding.State {
		case BindingActive:
			if binding.Primary != artifact.Digest || candidates[binding.ArtifactID].active != nil {
				return false
			}
			item := cloneBinding(binding)
			candidates[binding.ArtifactID] = candidateSet{
				active:     &item,
				superseded: candidates[binding.ArtifactID].superseded,
			}
		case BindingPending:
			if binding.Primary == artifact.Digest {
				return false
			}
		case BindingSuperseded:
			if binding.Primary != artifact.Digest {
				return false
			}
			set := candidates[binding.ArtifactID]
			set.superseded = append(set.superseded, cloneBinding(binding))
		case BindingHistorical:
		}
	}

	for artifactID, set := range candidates {
		if set.active == nil {
			if len(set.superseded) != 0 {
				return false
			}
			continue
		}
		if set.active.Epoch != artifacts[artifactID].Epoch {
			return false
		}
		for _, binding := range set.superseded {
			if binding.Generation >= set.active.Generation {
				return false
			}
		}
	}
	return true
}

func validBindingState(state string) bool {
	switch state {
	case BindingActive, BindingPending, BindingSuperseded, BindingHistorical:
		return true
	default:
		return false
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	copy(result, values)
	return result
}

func cloneBinding(binding Binding) Binding {
	binding.Subjects = cloneStrings(binding.Subjects)
	binding.Components = cloneStrings(binding.Components)
	return binding
}
