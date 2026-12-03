package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidChain    = errors.New("invalid language chain")
	ErrChainTooLong    = errors.New("language chain too long")
	ErrChainCycle      = errors.New("language chain cycle")
	ErrUnknownLanguage = errors.New("language not in chain")
	ErrInvalidPack     = errors.New("invalid language pack")
	ErrPackState       = errors.New("language pack state conflict")
	ErrInvalidKey      = errors.New("invalid locale key")
	ErrBadSnapshot     = errors.New("malformed locale snapshot")
)

// Pack states.
const (
	PackMissing  = "missing"
	PackPartial  = "partial"
	PackComplete = "complete"
	PackInvalid  = "invalid"
)

// Lookup step outcomes.
const (
	OutcomeHit            = "hit"
	OutcomeKeyAbsent      = "key_absent"
	OutcomePlaceholderGap = "placeholder_mismatch"
	OutcomePackUnusable   = "pack_unavailable"
)

// LocaleConfig carries the hard limits of the module.
type LocaleConfig struct {
	MaxChain int
	Marker   string
}

// PackStatus is the visible state of one language pack.
type PackStatus struct {
	Language string
	State    string
	Entries  int
}

// ResolvedText is the result of one key lookup through the fallback chain.
type ResolvedText struct {
	Key          string
	Language     string
	Text         string
	Found        bool
	Missing      bool
	Placeholders []string
}

// PlaceholderReport compares one entry placeholder set with the reference language.
type PlaceholderReport struct {
	Key          string
	Reference    string
	Placeholders []string
	ReferenceSet []string
	Consistent   bool
	Reason       string
}

// LookupStep is one visited language in the fallback chain.
type LookupStep struct {
	Language  string
	PackState string
	Outcome   string
}

// LocaleFallbackChain owns language packs, the ordered fallback chain and
// the visible missing-key marker.
type LocaleFallbackChain struct {
	cfg   LocaleConfig
	mu    sync.RWMutex
	chain []string
	packs map[string]*localePack
	miss  map[string]struct{}
}

type localePack struct {
	state   string
	entries map[string]string
}

// NewLocaleFallbackChain builds an empty module with the given limits.
func NewLocaleFallbackChain(cfg LocaleConfig) *LocaleFallbackChain {
	return &LocaleFallbackChain{
		cfg:   normalizeConfig(cfg),
		packs: make(map[string]*localePack),
		miss:  make(map[string]struct{}),
	}
}

// Config returns the limits and marker the module was built with.
func (c *LocaleFallbackChain) Config() LocaleConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg
}

// SetChain replaces the ordered fallback chain.
func (c *LocaleFallbackChain) SetChain(languages []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	chain, err := validateChain(languages, c.cfg.MaxChain)
	if err != nil {
		return err
	}

	nextPacks := make(map[string]*localePack)
	for _, language := range chain {
		if pack, ok := c.packs[language]; ok {
			nextPacks[language] = pack
		}
	}
	c.chain = chain
	c.packs = nextPacks
	c.miss = make(map[string]struct{})
	return nil
}

// Chain returns the current fallback chain in order.
func (c *LocaleFallbackChain) Chain() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return cloneStrings(c.chain)
}

// LoadPack stages one language pack and marks it partially loaded.
func (c *LocaleFallbackChain) LoadPack(language string, entries map[string]string) (PackStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.inChain(language) {
		return PackStatus{}, ErrUnknownLanguage
	}

	pack := &localePack{
		state:   PackPartial,
		entries: cloneEntries(entries),
	}
	c.packs[language] = pack
	return statusOf(language, pack), nil
}

// SealPack promotes a partially loaded pack to complete.
func (c *LocaleFallbackChain) SealPack(language string) (PackStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.inChain(language) {
		return PackStatus{}, ErrUnknownLanguage
	}
	pack, ok := c.packs[language]
	if !ok || pack.state != PackPartial {
		return c.packStateLocked(language), ErrPackState
	}
	pack.state = PackComplete
	return statusOf(language, pack), nil
}

// InvalidatePack removes one pack from lookup while keeping its chain position.
func (c *LocaleFallbackChain) InvalidatePack(language string) (PackStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.inChain(language) {
		return PackStatus{}, ErrUnknownLanguage
	}
	pack, ok := c.packs[language]
	if !ok {
		pack = &localePack{entries: make(map[string]string)}
		c.packs[language] = pack
	}
	pack.state = PackInvalid
	return statusOf(language, pack), nil
}

// PackState returns the visible state of one language pack.
func (c *LocaleFallbackChain) PackState(language string) (PackStatus, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	pack, ok := c.packs[language]
	if ok {
		return statusOf(language, pack), true
	}
	if c.inChain(language) {
		return PackStatus{Language: language, State: PackMissing}, true
	}
	return PackStatus{}, false
}

// Lookup resolves one key through the chain and returns a visible result.
func (c *LocaleFallbackChain) Lookup(key string) (ResolvedText, error) {
	if key == "" {
		return ResolvedText{}, ErrInvalidKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	resolved, _ := c.resolveLocked(key, true, false)
	return resolved, nil
}

// Explain lists the chain steps visited for one key without recording a miss.
func (c *LocaleFallbackChain) Explain(key string) ([]LookupStep, error) {
	if key == "" {
		return nil, ErrInvalidKey
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	_, steps := c.resolveLocked(key, false, true)
	return steps, nil
}

// ValidatePlaceholders compares one key entry with the reference language.
func (c *LocaleFallbackChain) ValidatePlaceholders(key string) (PlaceholderReport, error) {
	if key == "" {
		return PlaceholderReport{}, ErrInvalidKey
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	reference := ""
	if len(c.chain) > 0 {
		reference = c.chain[len(c.chain)-1]
	}
	report := PlaceholderReport{
		Key:        key,
		Reference:  reference,
		Consistent: true,
	}

	var referenceText string
	referenceHasEntry := false
	if reference != "" {
		if pack, ok := c.packs[reference]; ok && (pack.state == PackPartial || pack.state == PackComplete) {
			referenceText, referenceHasEntry = pack.entries[key]
		}
	}
	if referenceHasEntry {
		report.ReferenceSet = placeholderNames(referenceText)
	}

	var candidateText string
	candidateFound := false
	for _, language := range c.chain {
		pack, ok := c.packs[language]
		if !ok || (pack.state != PackPartial && pack.state != PackComplete) {
			continue
		}
		if text, exists := pack.entries[key]; exists {
			candidateText = text
			candidateFound = true
			break
		}
	}
	if candidateFound {
		report.Placeholders = placeholderNames(candidateText)
	}
	if referenceHasEntry && !samePlaceholderSet(report.Placeholders, report.ReferenceSet) {
		report.Consistent = false
		report.Reason = OutcomePlaceholderGap
	}
	return report, nil
}

// Missing reports the visible marker for a key that currently resolves nowhere.
func (c *LocaleFallbackChain) Missing(key string) (string, bool) {
	if key == "" {
		return "", false
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	resolved, _ := c.resolveLocked(key, false, false)
	if resolved.Missing {
		return c.cfg.Marker, true
	}
	return "", false
}

// MissingCount returns the number of distinct keys that failed lookup.
func (c *LocaleFallbackChain) MissingCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.miss)
}

// MissingKeys returns the distinct failed keys in stable order.
func (c *LocaleFallbackChain) MissingKeys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	keys := make([]string, 0, len(c.miss))
	for key := range c.miss {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Snapshot exports chain, packs and recorded misses.
func (c *LocaleFallbackChain) Snapshot() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	chain := cloneStrings(c.chain)
	packs := make([]snapshotPack, 0, len(c.packs))
	missing := make([]string, 0, len(c.miss))
	doc := snapshotDocument{
		Version: snapshotVersion,
		Config: &snapshotConfig{
			MaxChain: c.cfg.MaxChain,
			Marker:   c.cfg.Marker,
		},
		Chain:   &chain,
		Packs:   &packs,
		Missing: &missing,
	}
	for _, language := range c.chain {
		state := PackMissing
		entries := make(map[string]string)
		if pack, ok := c.packs[language]; ok {
			state = pack.state
			entries = cloneEntries(pack.entries)
		}
		*doc.Packs = append(*doc.Packs, snapshotPack{
			Language: language,
			State:    state,
			Entries:  &entries,
		})
	}
	for key := range c.miss {
		*doc.Missing = append(*doc.Missing, key)
	}
	sort.Strings(*doc.Missing)
	return json.Marshal(doc)
}

// Restore loads a snapshot atomically.
func (c *LocaleFallbackChain) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	doc, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	cfg := c.cfg
	if doc.Config != nil {
		cfg = normalizeConfig(LocaleConfig{
			MaxChain: doc.Config.MaxChain,
			Marker:   doc.Config.Marker,
		})
		if cfg.MaxChain != doc.Config.MaxChain || cfg.Marker != doc.Config.Marker {
			return ErrBadSnapshot
		}
	}

	chain := cloneStrings(*doc.Chain)
	if err := validateRestoredChain(chain, cfg.MaxChain); err != nil {
		return ErrBadSnapshot
	}

	packs := make(map[string]*localePack, len(*doc.Packs))
	for _, item := range *doc.Packs {
		if !containsString(chain, item.Language) {
			return ErrBadSnapshot
		}
		if _, duplicate := packs[item.Language]; duplicate {
			return ErrBadSnapshot
		}
		if item.State != PackMissing &&
			item.State != PackPartial &&
			item.State != PackComplete &&
			item.State != PackInvalid {
			return ErrBadSnapshot
		}
		if item.Entries == nil {
			return ErrBadSnapshot
		}
		packs[item.Language] = &localePack{
			state:   item.State,
			entries: cloneEntries(*item.Entries),
		}
	}

	miss := make(map[string]struct{}, len(*doc.Missing))
	for _, key := range *doc.Missing {
		if key == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := miss[key]; duplicate {
			return ErrBadSnapshot
		}
		miss[key] = struct{}{}
	}

	c.cfg = cfg
	c.chain = chain
	c.packs = packs
	c.miss = miss
	return nil
}

const snapshotVersion = 1

type snapshotDocument struct {
	Version int             `json:"version"`
	Config  *snapshotConfig `json:"config,omitempty"`
	Chain   *[]string       `json:"chain"`
	Packs   *[]snapshotPack `json:"packs"`
	Missing *[]string       `json:"missing"`
}

type snapshotConfig struct {
	MaxChain int    `json:"max_chain"`
	Marker   string `json:"marker"`
}

type snapshotPack struct {
	Language string             `json:"language"`
	State    string             `json:"state"`
	Entries  *map[string]string `json:"entries"`
}

func decodeSnapshot(data []byte) (snapshotDocument, error) {
	var doc snapshotDocument
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return snapshotDocument{}, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return snapshotDocument{}, ErrBadSnapshot
	}
	if doc.Version != snapshotVersion || doc.Chain == nil || doc.Packs == nil || doc.Missing == nil {
		return snapshotDocument{}, ErrBadSnapshot
	}
	return doc, nil
}

func normalizeConfig(cfg LocaleConfig) LocaleConfig {
	if cfg.MaxChain <= 0 || cfg.MaxChain > 3 {
		cfg.MaxChain = 3
	}
	if strings.TrimSpace(cfg.Marker) == "" {
		cfg.Marker = "[missing]"
	}
	return cfg
}

func validateChain(languages []string, maxChain int) ([]string, error) {
	if len(languages) == 0 {
		return nil, ErrInvalidChain
	}
	if len(languages) > maxChain {
		return nil, ErrChainTooLong
	}

	chain := make([]string, len(languages))
	seen := make(map[string]struct{}, len(languages))
	for i, language := range languages {
		if strings.TrimSpace(language) == "" {
			return nil, ErrInvalidChain
		}
		if _, duplicate := seen[language]; duplicate {
			return nil, ErrChainCycle
		}
		seen[language] = struct{}{}
		chain[i] = language
	}
	return chain, nil
}

func validateRestoredChain(chain []string, maxChain int) error {
	if len(chain) == 0 {
		return nil
	}
	if len(chain) > maxChain {
		return ErrChainTooLong
	}
	seen := make(map[string]struct{}, len(chain))
	for _, language := range chain {
		if strings.TrimSpace(language) == "" {
			return ErrInvalidChain
		}
		if _, duplicate := seen[language]; duplicate {
			return ErrChainCycle
		}
		seen[language] = struct{}{}
	}
	return nil
}

func (c *LocaleFallbackChain) resolveLocked(key string, recordMiss, collectSteps bool) (ResolvedText, []LookupStep) {
	var steps []LookupStep
	if collectSteps {
		steps = make([]LookupStep, 0, len(c.chain))
	}

	for _, language := range c.chain {
		pack, loaded := c.packs[language]
		state := PackMissing
		if loaded {
			state = pack.state
		}

		if !loaded || (state != PackPartial && state != PackComplete) {
			if collectSteps {
				steps = append(steps, LookupStep{
					Language:  language,
					PackState: state,
					Outcome:   OutcomePackUnusable,
				})
			}
			continue
		}

		text, present := pack.entries[key]
		if !present {
			if collectSteps {
				steps = append(steps, LookupStep{
					Language:  language,
					PackState: state,
					Outcome:   OutcomeKeyAbsent,
				})
			}
			continue
		}

		placeholders := placeholderNames(text)
		consistent, _ := c.placeholdersConsistentLocked(key, placeholders)
		if !consistent {
			if collectSteps {
				steps = append(steps, LookupStep{
					Language:  language,
					PackState: state,
					Outcome:   OutcomePlaceholderGap,
				})
			}
			continue
		}

		if collectSteps {
			steps = append(steps, LookupStep{
				Language:  language,
				PackState: state,
				Outcome:   OutcomeHit,
			})
		}
		return ResolvedText{
			Key:          key,
			Language:     language,
			Text:         text,
			Found:        true,
			Missing:      false,
			Placeholders: placeholders,
		}, steps
	}

	if recordMiss {
		c.miss[key] = struct{}{}
	}
	return ResolvedText{
		Key:     key,
		Text:    c.cfg.Marker,
		Found:   false,
		Missing: true,
	}, steps
}

func (c *LocaleFallbackChain) placeholdersConsistentLocked(key string, candidate []string) (bool, []string) {
	if len(c.chain) == 0 {
		return true, nil
	}
	referencePack, ok := c.packs[c.chain[len(c.chain)-1]]
	if !ok {
		return true, nil
	}
	referenceText, ok := referencePack.entries[key]
	if !ok {
		return true, nil
	}
	if referencePack.state != PackPartial && referencePack.state != PackComplete {
		return true, nil
	}
	reference := placeholderNames(referenceText)
	return samePlaceholderSet(candidate, reference), reference
}

func placeholderNames(text string) []string {
	var names []string
	seen := make(map[string]struct{})
	for i := 0; i < len(text); i++ {
		if text[i] != '{' {
			continue
		}
		closeOffset := strings.IndexByte(text[i+1:], '}')
		if closeOffset < 0 {
			break
		}
		closeIndex := i + 1 + closeOffset
		name := text[i+1 : closeIndex]
		if name != "" && !strings.ContainsRune(name, '{') {
			if _, duplicate := seen[name]; !duplicate {
				seen[name] = struct{}{}
				names = append(names, name)
			}
		}
		i = closeIndex
	}
	return names
}

func samePlaceholderSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]struct{}, len(a))
	for _, name := range a {
		seen[name] = struct{}{}
	}
	if len(seen) != len(a) || len(seen) != len(b) {
		return false
	}
	for _, name := range b {
		if _, ok := seen[name]; !ok {
			return false
		}
	}
	return true
}

func statusOf(language string, pack *localePack) PackStatus {
	return PackStatus{
		Language: language,
		State:    pack.state,
		Entries:  len(pack.entries),
	}
}

func (c *LocaleFallbackChain) inChain(language string) bool {
	return containsString(c.chain, language)
}

func (c *LocaleFallbackChain) packStateLocked(language string) PackStatus {
	if pack, ok := c.packs[language]; ok {
		return statusOf(language, pack)
	}
	return PackStatus{Language: language, State: PackMissing}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func cloneStrings(values []string) []string {
	out := make([]string, len(values))
	copy(out, values)
	return out
}

func cloneEntries(entries map[string]string) map[string]string {
	out := make(map[string]string, len(entries))
	for key, value := range entries {
		out[key] = value
	}
	return out
}
