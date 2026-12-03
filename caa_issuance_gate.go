package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidDomain  = errors.New("invalid domain name")
	ErrInvalidIssuer  = errors.New("invalid issuer identity")
	ErrInvalidRecord  = errors.New("invalid authorization record")
	ErrRecordLimit    = errors.New("zone record limit reached")
	ErrDepthExceeded  = errors.New("domain depth exceeded")
	ErrVersionUnknown = errors.New("record version unknown")
	ErrBadSnapshot    = errors.New("malformed record snapshot")
)

// Record tags understood by the gate.
const (
	TagIssue     = "issue"
	TagIssueWild = "issuewild"
	TagIodef     = "iodef"
)

// Verdict reason codes.
const (
	ReasonAuthorized      = "authorized"
	ReasonNoRecord        = "no_record"
	ReasonIssuerNotListed = "issuer_not_listed"
	ReasonDenyRecord      = "deny_record"
	ReasonUnknownCritical = "unknown_critical"
)

// CaaRecord is one authorization record published for a zone.
type CaaRecord struct {
	Zone         string
	Tag          string
	Value        string
	IssuerDomain string
	Parameters   []string
	Critical     bool
}

// CaaGateConfig carries the hard limits of the gate.
type CaaGateConfig struct {
	MaxRecordsPerZone int
	MaxDepth          int
	MaxVersions       int
}

// IssuanceVerdict is the single conclusion of one evaluation.
type IssuanceVerdict struct {
	Domain       string
	Issuer       string
	Wildcard     bool
	Authorized   bool
	Reason       string
	TerminatedAt string
	Level        int
	MatchedTag   string
	Version      uint64
	CheckedZones []string
}

// RecordVersion is the receipt of one published zone record set.
type RecordVersion struct {
	Version uint64
	Zone    string
	Count   int
}

type zoneRecordSet map[string][]CaaRecord

// CaaIssuanceGate evaluates authorization records for one issuance request and
// returns exactly one conclusion.
type CaaIssuanceGate struct {
	cfg CaaGateConfig
	mu  sync.RWMutex

	currentVersion uint64
	current        zoneRecordSet
	versions       map[uint64]zoneRecordSet
}

type snapshotVersion struct {
	Version uint64         `json:"version"`
	Zones   []snapshotZone `json:"zones"`
}

type snapshotZone struct {
	Domain  string      `json:"domain"`
	Records []CaaRecord `json:"records"`
}

type snapshotDocument struct {
	Config         CaaGateConfig     `json:"config"`
	CurrentVersion uint64            `json:"current_version"`
	Versions       []snapshotVersion `json:"versions"`
}

// NewCaaIssuanceGate builds an empty gate with the given limits.
func NewCaaIssuanceGate(cfg CaaGateConfig) *CaaIssuanceGate {
	return &CaaIssuanceGate{
		cfg:      cfg,
		current:  make(zoneRecordSet),
		versions: make(map[uint64]zoneRecordSet),
	}
}

// Config returns the limits the gate was built with.
func (g *CaaIssuanceGate) Config() CaaGateConfig {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// ParseRecord turns one textual authorization record into a typed record.
func (g *CaaIssuanceGate) ParseRecord(text string) (CaaRecord, error) {
	head, rest, hasSemicolon := splitRecordText(text)
	head = strings.TrimSpace(head)
	if head == "" {
		return CaaRecord{}, ErrInvalidRecord
	}

	tagToken, value, ok := splitTagValue(head)
	if !ok {
		return CaaRecord{}, ErrInvalidRecord
	}

	critical := false
	if strings.HasPrefix(tagToken, "!") {
		critical = true
		tagToken = strings.TrimSpace(strings.TrimPrefix(tagToken, "!"))
		if tagToken == "" {
			return CaaRecord{}, ErrInvalidRecord
		}
	}

	tag, err := canonicalRecordTag(tagToken)
	if err != nil {
		return CaaRecord{}, ErrInvalidRecord
	}

	rec := CaaRecord{Tag: tag, Value: value, Critical: critical}
	if hasSemicolon {
		rec.Parameters = parseParameters(rest)
	}

	switch tag {
	case TagIssue, TagIssueWild:
		if value == "" || value == ";" {
			rec.Value = value
			rec.IssuerDomain = ""
			return rec, nil
		}
		issuer, _, err := normalizeDomain(value, ErrInvalidRecord)
		if err != nil {
			return CaaRecord{}, ErrInvalidRecord
		}
		rec.Value = issuer
		rec.IssuerDomain = issuer
	case TagIodef:
		if value == "" {
			return CaaRecord{}, ErrInvalidRecord
		}
		rec.IssuerDomain = ""
	default:
		rec.IssuerDomain = ""
	}

	return rec, nil
}

// PublishRecords replaces the record set of one zone and returns the new
// version receipt.
func (g *CaaIssuanceGate) PublishRecords(zone string, records []CaaRecord) (RecordVersion, error) {
	normalizedZone, _, err := normalizeDomain(zone, ErrInvalidDomain)
	if err != nil {
		return RecordVersion{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if len(records) > 0 && (g.cfg.MaxRecordsPerZone <= 0 || len(records) > g.cfg.MaxRecordsPerZone) {
		return RecordVersion{}, ErrRecordLimit
	}

	prepared := make([]CaaRecord, 0, len(records))
	for _, rec := range records {
		next, err := prepareRecord(normalizedZone, rec)
		if err != nil {
			return RecordVersion{}, err
		}
		prepared = append(prepared, next)
	}

	g.commitLocked(normalizedZone, prepared)
	return RecordVersion{Version: g.currentVersion, Zone: normalizedZone, Count: len(prepared)}, nil
}

// ClearZone drops every record of one zone and returns the new version
// receipt.
func (g *CaaIssuanceGate) ClearZone(zone string) (RecordVersion, error) {
	normalizedZone, _, err := normalizeDomain(zone, ErrInvalidDomain)
	if err != nil {
		return RecordVersion{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.commitLocked(normalizedZone, nil)
	return RecordVersion{Version: g.currentVersion, Zone: normalizedZone, Count: 0}, nil
}

// Evaluate judges one issuance request against the current record version.
func (g *CaaIssuanceGate) Evaluate(domain, issuer string, wildcard bool) (IssuanceVerdict, error) {
	normalizedDomain, labels, err := normalizeDomain(domain, ErrInvalidDomain)
	if err != nil {
		return IssuanceVerdict{}, err
	}
	normalizedIssuer, _, err := normalizeDomain(issuer, ErrInvalidIssuer)
	if err != nil {
		return IssuanceVerdict{}, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	if len(labels) > g.cfg.MaxDepth {
		return IssuanceVerdict{}, ErrDepthExceeded
	}
	return evaluateSnapshot(g.current, normalizedDomain, labels, normalizedIssuer, wildcard, g.currentVersion), nil
}

// EvaluateAt judges one issuance request against one pinned record version.
func (g *CaaIssuanceGate) EvaluateAt(domain, issuer string, wildcard bool, version uint64) (IssuanceVerdict, error) {
	normalizedDomain, labels, err := normalizeDomain(domain, ErrInvalidDomain)
	if err != nil {
		return IssuanceVerdict{}, err
	}
	normalizedIssuer, _, err := normalizeDomain(issuer, ErrInvalidIssuer)
	if err != nil {
		return IssuanceVerdict{}, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	if len(labels) > g.cfg.MaxDepth {
		return IssuanceVerdict{}, ErrDepthExceeded
	}

	var records zoneRecordSet
	if version == 0 {
		records = make(zoneRecordSet)
	} else {
		var ok bool
		records, ok = g.versions[version]
		if !ok {
			return IssuanceVerdict{}, ErrVersionUnknown
		}
	}

	return evaluateSnapshot(records, normalizedDomain, labels, normalizedIssuer, wildcard, version), nil
}

// Version returns the current record version.
func (g *CaaIssuanceGate) Version() uint64 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.currentVersion
}

// RecordsFor returns the record set published for one zone.
func (g *CaaIssuanceGate) RecordsFor(zone string) ([]CaaRecord, bool) {
	normalizedZone, _, err := normalizeDomain(zone, ErrInvalidDomain)
	if err != nil {
		return nil, false
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	records, ok := g.current[normalizedZone]
	if !ok {
		return nil, false
	}
	return cloneRecords(records), true
}

// Zones lists every zone that currently keeps at least one record.
func (g *CaaIssuanceGate) Zones() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	zones := make([]string, 0, len(g.current))
	for zone := range g.current {
		zones = append(zones, zone)
	}
	sort.Strings(zones)
	return zones
}

// Snapshot exports the configuration, the current version and every retained
// version.
func (g *CaaIssuanceGate) Snapshot() ([]byte, error) {
	g.mu.RLock()
	doc := snapshotDocument{
		Config:         g.cfg,
		CurrentVersion: g.currentVersion,
		Versions:       make([]snapshotVersion, 0, len(g.versions)),
	}

	versionNumbers := make([]uint64, 0, len(g.versions))
	for version := range g.versions {
		versionNumbers = append(versionNumbers, version)
	}
	sort.Slice(versionNumbers, func(i, j int) bool { return versionNumbers[i] < versionNumbers[j] })
	for _, version := range versionNumbers {
		doc.Versions = append(doc.Versions, snapshotVersion{
			Version: version,
			Zones:   snapshotZones(g.versions[version]),
		})
	}
	g.mu.RUnlock()

	return json.Marshal(doc)
}

// Restore replaces the whole record history from one snapshot.
func (g *CaaIssuanceGate) Restore(data []byte) error {
	cfg, currentVersion, current, versions, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.cfg = cfg
	g.currentVersion = currentVersion
	g.current = current
	g.versions = versions
	return nil
}

func (g *CaaIssuanceGate) commitLocked(zone string, records []CaaRecord) {
	next := make(zoneRecordSet, len(g.current)+1)
	for name, existing := range g.current {
		next[name] = existing
	}
	if len(records) == 0 {
		delete(next, zone)
	} else {
		next[zone] = records
	}

	g.currentVersion++
	g.current = next
	g.versions[g.currentVersion] = next

	limit := g.versionLimit()
	for len(g.versions) > limit {
		var oldest uint64
		first := true
		for version := range g.versions {
			if first || version < oldest {
				oldest = version
				first = false
			}
		}
		delete(g.versions, oldest)
	}
}

func (g *CaaIssuanceGate) versionLimit() int {
	if g.cfg.MaxVersions < 1 {
		return 1
	}
	return g.cfg.MaxVersions
}

func evaluateSnapshot(records zoneRecordSet, domain string, labels []string, issuer string, wildcard bool, version uint64) IssuanceVerdict {
	verdict := IssuanceVerdict{
		Domain:     domain,
		Issuer:     issuer,
		Wildcard:   wildcard,
		Authorized: false,
		Reason:     ReasonNoRecord,
		Level:      -1,
		Version:    version,
	}
	if records == nil {
		records = make(zoneRecordSet)
	}

	requestedTag := TagIssue
	if wildcard {
		requestedTag = TagIssueWild
	}

	for level := 0; level < len(labels); level++ {
		zone := strings.Join(labels[level:], ".")
		verdict.CheckedZones = append(verdict.CheckedZones, zone)

		zoneRecords := records[zone]
		if len(zoneRecords) == 0 {
			continue
		}

		var criticalTag string
		for _, rec := range zoneRecords {
			if !isKnownTag(rec.Tag) && rec.Critical {
				criticalTag = rec.Tag
				break
			}
		}
		if criticalTag != "" {
			verdict.Reason = ReasonUnknownCritical
			verdict.TerminatedAt = zone
			verdict.Level = level
			verdict.MatchedTag = criticalTag
			return verdict
		}

		var applicable []CaaRecord
		for _, rec := range zoneRecords {
			if rec.Tag == requestedTag {
				applicable = append(applicable, rec)
			}
		}
		if len(applicable) == 0 {
			continue
		}

		verdict.TerminatedAt = zone
		verdict.Level = level
		verdict.MatchedTag = requestedTag

		denied := false
		listed := false
		for _, rec := range applicable {
			if rec.IssuerDomain == "" {
				denied = true
			} else if rec.IssuerDomain == issuer {
				listed = true
			}
		}
		if denied {
			verdict.Reason = ReasonDenyRecord
			return verdict
		}
		if listed {
			verdict.Authorized = true
			verdict.Reason = ReasonAuthorized
			return verdict
		}

		verdict.Reason = ReasonIssuerNotListed
		return verdict
	}

	return verdict
}

func prepareRecord(zone string, rec CaaRecord) (CaaRecord, error) {
	tag, err := canonicalRecordTag(rec.Tag)
	if err != nil {
		return CaaRecord{}, ErrInvalidRecord
	}

	out := CaaRecord{
		Zone:       zone,
		Tag:        tag,
		Critical:   rec.Critical,
		Parameters: normalizeParameters(rec.Parameters),
	}
	value := strings.TrimSpace(rec.Value)
	issuerField := strings.TrimSpace(rec.IssuerDomain)

	switch tag {
	case TagIssue, TagIssueWild:
		base, inlineParameters, hasSemicolon := splitInlineParameters(value)
		out.Parameters = append(out.Parameters, inlineParameters...)

		if issuerField != "" {
			if hasSemicolon && base == "" {
				return CaaRecord{}, ErrInvalidRecord
			}
			issuer, _, err := normalizeDomain(issuerField, ErrInvalidRecord)
			if err != nil {
				return CaaRecord{}, ErrInvalidRecord
			}
			if base != "" {
				fromValue, _, err := normalizeDomain(base, ErrInvalidRecord)
				if err != nil || fromValue != issuer {
					return CaaRecord{}, ErrInvalidRecord
				}
			}
			out.Value = issuer
			out.IssuerDomain = issuer
			return out, nil
		}

		if base == "" {
			if hasSemicolon {
				out.Value = ";"
			} else {
				out.Value = ""
			}
			out.IssuerDomain = ""
			return out, nil
		}
		issuer, _, err := normalizeDomain(base, ErrInvalidRecord)
		if err != nil {
			return CaaRecord{}, ErrInvalidRecord
		}
		out.Value = issuer
		out.IssuerDomain = issuer
		return out, nil
	case TagIodef:
		if value == "" || issuerField != "" {
			return CaaRecord{}, ErrInvalidRecord
		}
		out.Value = value
		out.IssuerDomain = ""
		return out, nil
	default:
		if issuerField != "" {
			return CaaRecord{}, ErrInvalidRecord
		}
		out.Value = value
		out.IssuerDomain = ""
		return out, nil
	}
}

func decodeSnapshot(data []byte) (CaaGateConfig, uint64, zoneRecordSet, map[uint64]zoneRecordSet, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return CaaGateConfig{}, 0, nil, nil, errors.New("invalid snapshot document")
	}
	for _, key := range []string{"config", "current_version", "versions"} {
		value, ok := raw[key]
		if !ok || strings.TrimSpace(string(value)) == "null" {
			return CaaGateConfig{}, 0, nil, nil, errors.New("missing snapshot field")
		}
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return CaaGateConfig{}, 0, nil, nil, err
	}
	if doc.Config.MaxRecordsPerZone < 0 || doc.Config.MaxDepth < 0 || doc.Config.MaxVersions < 0 {
		return CaaGateConfig{}, 0, nil, nil, errors.New("invalid gate config")
	}

	limit := doc.Config.MaxVersions
	if limit < 1 {
		limit = 1
	}
	if len(doc.Versions) > limit {
		return CaaGateConfig{}, 0, nil, nil, errors.New("too many retained versions")
	}

	versions := make(map[uint64]zoneRecordSet, len(doc.Versions))
	for _, version := range doc.Versions {
		if version.Version == 0 {
			return CaaGateConfig{}, 0, nil, nil, errors.New("version zero is implicit")
		}
		if _, exists := versions[version.Version]; exists {
			return CaaGateConfig{}, 0, nil, nil, errors.New("duplicate version")
		}
		records, err := decodeSnapshotZones(version.Zones, doc.Config.MaxRecordsPerZone)
		if err != nil {
			return CaaGateConfig{}, 0, nil, nil, err
		}
		versions[version.Version] = records
	}

	if doc.CurrentVersion == 0 {
		if len(versions) != 0 {
			return CaaGateConfig{}, 0, nil, nil, errors.New("versions before current zero")
		}
		return doc.Config, 0, make(zoneRecordSet), versions, nil
	}

	current, ok := versions[doc.CurrentVersion]
	if !ok {
		return CaaGateConfig{}, 0, nil, nil, errors.New("current version absent")
	}
	expectedVersions := limit
	if doc.CurrentVersion < uint64(limit) {
		expectedVersions = int(doc.CurrentVersion)
	}
	if len(versions) != expectedVersions {
		return CaaGateConfig{}, 0, nil, nil, errors.New("incomplete version history")
	}

	numbers := make([]uint64, 0, len(versions))
	for version := range versions {
		if version > doc.CurrentVersion {
			return CaaGateConfig{}, 0, nil, nil, errors.New("version after current")
		}
		numbers = append(numbers, version)
	}
	sort.Slice(numbers, func(i, j int) bool { return numbers[i] < numbers[j] })
	first := doc.CurrentVersion - uint64(len(numbers)-1)
	for i, version := range numbers {
		if version != first+uint64(i) {
			return CaaGateConfig{}, 0, nil, nil, errors.New("non-contiguous version history")
		}
	}

	return doc.Config, doc.CurrentVersion, current, versions, nil
}

func decodeSnapshotZones(zones []snapshotZone, recordLimit int) (zoneRecordSet, error) {
	recordsByZone := make(zoneRecordSet, len(zones))
	for _, zone := range zones {
		normalized, _, err := normalizeDomain(zone.Domain, ErrInvalidDomain)
		if err != nil || normalized != zone.Domain {
			return nil, errors.New("invalid snapshot zone")
		}
		if _, exists := recordsByZone[normalized]; exists {
			return nil, errors.New("duplicate snapshot zone")
		}
		if len(zone.Records) == 0 {
			return nil, errors.New("empty snapshot zone")
		}
		if len(zone.Records) > recordLimit {
			return nil, errors.New("snapshot zone record limit")
		}

		records := make([]CaaRecord, 0, len(zone.Records))
		for _, rec := range zone.Records {
			validated, err := validateStoredRecord(zone.Domain, rec)
			if err != nil {
				return nil, err
			}
			records = append(records, validated)
		}
		recordsByZone[normalized] = records
	}
	return recordsByZone, nil
}

func validateStoredRecord(zone string, rec CaaRecord) (CaaRecord, error) {
	if rec.Zone != zone {
		return CaaRecord{}, errors.New("record zone mismatch")
	}
	tag, err := canonicalRecordTag(rec.Tag)
	if err != nil || tag != rec.Tag {
		return CaaRecord{}, errors.New("invalid record tag")
	}
	if rec.Value != strings.TrimSpace(rec.Value) || rec.IssuerDomain != strings.TrimSpace(rec.IssuerDomain) {
		return CaaRecord{}, errors.New("untidy record field")
	}

	var parameters []string
	if len(rec.Parameters) > 0 {
		parameters = make([]string, 0, len(rec.Parameters))
		for _, parameter := range rec.Parameters {
			if parameter == "" || parameter != strings.TrimSpace(parameter) {
				return CaaRecord{}, errors.New("invalid record parameter")
			}
			parameters = append(parameters, parameter)
		}
	}

	out := CaaRecord{
		Zone:       zone,
		Tag:        tag,
		Value:      rec.Value,
		Critical:   rec.Critical,
		Parameters: parameters,
	}

	switch tag {
	case TagIssue, TagIssueWild:
		if rec.IssuerDomain == "" {
			if rec.Value != "" && rec.Value != ";" {
				return CaaRecord{}, errors.New("issuer-less record has a value")
			}
			return out, nil
		}
		issuer, _, err := normalizeDomain(rec.IssuerDomain, ErrInvalidRecord)
		if err != nil || issuer != rec.IssuerDomain {
			return CaaRecord{}, errors.New("non-canonical issuer")
		}
		if rec.Value != issuer {
			return CaaRecord{}, errors.New("issuer field mismatch")
		}
		out.IssuerDomain = issuer
		return out, nil
	case TagIodef:
		if rec.IssuerDomain != "" || rec.Value == "" {
			return CaaRecord{}, errors.New("invalid iodef record")
		}
		return out, nil
	default:
		if rec.IssuerDomain != "" {
			return CaaRecord{}, errors.New("issuer on unknown record")
		}
		return out, nil
	}
}

func snapshotZones(records zoneRecordSet) []snapshotZone {
	zones := make([]snapshotZone, 0, len(records))
	names := make([]string, 0, len(records))
	for zone := range records {
		names = append(names, zone)
	}
	sort.Strings(names)
	for _, zone := range names {
		zones = append(zones, snapshotZone{
			Domain:  zone,
			Records: cloneRecords(records[zone]),
		})
	}
	return zones
}

func cloneRecords(records []CaaRecord) []CaaRecord {
	cloned := make([]CaaRecord, len(records))
	for i, rec := range records {
		cloned[i] = rec
		if rec.Parameters != nil {
			cloned[i].Parameters = append([]string(nil), rec.Parameters...)
		}
	}
	return cloned
}

func normalizeDomain(raw string, invalid error) (string, []string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", nil, invalid
	}
	name = strings.ToLower(name)
	if strings.HasSuffix(name, ".") {
		name = name[:len(name)-1]
	}
	if name == "" || strings.HasPrefix(name, ".") {
		return "", nil, invalid
	}

	labels := strings.Split(name, ".")
	for _, label := range labels {
		if label == "" || !validDomainLabel(label) || strings.ContainsRune(label, '*') {
			return "", nil, invalid
		}
	}
	return name, labels, nil
}

func validDomainLabel(label string) bool {
	if len(label) > 63 {
		return false
	}
	for _, r := range label {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return false
	}
	return true
}

func canonicalRecordTag(tag string) (string, error) {
	tag = strings.TrimSpace(tag)
	if tag == "" || strings.IndexFunc(tag, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }) >= 0 {
		return "", ErrInvalidRecord
	}
	switch strings.ToLower(tag) {
	case TagIssue:
		return TagIssue, nil
	case TagIssueWild:
		return TagIssueWild, nil
	case TagIodef:
		return TagIodef, nil
	default:
		return tag, nil
	}
}

func isKnownTag(tag string) bool {
	return tag == TagIssue || tag == TagIssueWild || tag == TagIodef
}

func splitRecordText(text string) (head, rest string, hasSemicolon bool) {
	if index := strings.IndexByte(text, ';'); index >= 0 {
		return text[:index], text[index+1:], true
	}
	return text, "", false
}

func splitTagValue(head string) (tag, value string, ok bool) {
	head = strings.TrimSpace(head)
	if head == "" {
		return "", "", false
	}
	if index := strings.IndexAny(head, " \t\r\n"); index >= 0 {
		return head[:index], strings.TrimSpace(head[index:]), true
	}
	return head, "", true
}

func splitInlineParameters(value string) (base string, parameters []string, hasSemicolon bool) {
	if index := strings.IndexByte(value, ';'); index >= 0 {
		return strings.TrimSpace(value[:index]), parseParameters(value[index+1:]), true
	}
	return strings.TrimSpace(value), nil, false
}

func parseParameters(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	raw := strings.Split(text, ";")
	parameters := make([]string, 0, len(raw))
	for _, parameter := range raw {
		parameter = strings.TrimSpace(parameter)
		if parameter != "" {
			parameters = append(parameters, parameter)
		}
	}
	return parameters
}

func normalizeParameters(parameters []string) []string {
	if len(parameters) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(parameters))
	for _, parameter := range parameters {
		parameter = strings.TrimSpace(parameter)
		if parameter != "" {
			normalized = append(normalized, parameter)
		}
	}
	return normalized
}
