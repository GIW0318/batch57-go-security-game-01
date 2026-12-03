package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
	"sync"
)

var (
	ErrInvalidConfig = errors.New("invalid resample config")
	ErrInvalidRatio  = errors.New("invalid resample ratio")
	ErrRatioRange    = errors.New("resample ratio outside configured range")
	ErrStreamClosed  = errors.New("resample stream already closed")
	ErrBadSnapshot   = errors.New("malformed resample snapshot")
)

// ResampleConfig carries the ratio bounds of the stream.
type ResampleConfig struct {
	InitialRatio float64
	MinRatio     float64
	MaxRatio     float64
}

// ResampleStats is a read-only view of the stream state.
type ResampleStats struct {
	Ratio        float64
	PendingRatio float64
	Phase        float64
	BlockIndex   int
	TotalInput   int
	TotalOutput  int
	Closed       bool
}

const (
	snapshotMagic      = "RPH1"
	snapshotVersion    = uint16(1)
	snapshotSize       = 68
	snapshotFlagClosed = byte(1 << 0)
	snapshotFlagPrev   = byte(1 << 1)
)

// ResamplePhaseContinuity resamples one input stream block by block while
// keeping the interpolation phase and the previous input sample across blocks.
type ResamplePhaseContinuity struct {
	cfg ResampleConfig
	mu  sync.Mutex

	ratio       float64
	pending     float64
	phase       float64
	prevSample  float64
	hasPrev     bool
	blockIndex  int
	totalInput  int
	totalOutput int
	closed      bool
}

// NewResamplePhaseContinuity validates the config and builds an empty stream.
func NewResamplePhaseContinuity(cfg ResampleConfig) (*ResamplePhaseContinuity, error) {
	if !isPositiveFinite(cfg.MinRatio) || !isPositiveFinite(cfg.MaxRatio) || cfg.MinRatio > cfg.MaxRatio {
		return nil, ErrInvalidConfig
	}
	if !isPositiveFinite(cfg.InitialRatio) || cfg.InitialRatio < cfg.MinRatio || cfg.InitialRatio > cfg.MaxRatio {
		return nil, ErrInvalidConfig
	}
	return &ResamplePhaseContinuity{
		cfg:   cfg,
		ratio: cfg.InitialRatio,
	}, nil
}

// Config returns the config the stream was built with.
func (r *ResamplePhaseContinuity) Config() ResampleConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetRatio registers a ratio that takes effect at the next block boundary.
func (r *ResamplePhaseContinuity) SetRatio(ratio float64) error {
	if !isPositiveFinite(ratio) {
		return ErrInvalidRatio
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ratio < r.cfg.MinRatio || ratio > r.cfg.MaxRatio {
		return ErrRatioRange
	}
	r.pending = ratio
	return nil
}

// ProcessBlock resamples one logical block of input samples.
func (r *ResamplePhaseContinuity) ProcessBlock(input []float64) ([]float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil, ErrStreamClosed
	}
	if len(input) == 0 {
		return []float64{}, nil
	}

	if r.pending != 0 {
		r.ratio = r.pending
		r.pending = 0
	}
	ratio := r.ratio
	step := 1.0 / ratio
	lastIndex := float64(len(input) - 1)

	// Absorb a few floating-point ULPs when an output grid point lands exactly
	// on the final input sample so boundary counts and carried phase stay exact.
	boundaryEps := 1e-12 * math.Max(1.0, math.Abs(lastIndex))

	// The carried phase is the distance from the previous block's last sample
	// to the next output position. Relative to this block's first sample that
	// start position is phase-1, which may sit between the retained previous
	// sample (local index -1) and input[0] (local index 0).
	start := 0.0
	if r.hasPrev {
		start = r.phase - 1.0
	}

	output := make([]float64, 0)
	previous := r.prevSample
	for k := 0; ; k++ {
		position := start + float64(k)*step
		if position > lastIndex+boundaryEps {
			r.phase = position - lastIndex
			break
		}
		output = append(output, interpolateBlockSample(input, previous, r.hasPrev, position))
	}

	r.prevSample = input[len(input)-1]
	r.hasPrev = true
	r.blockIndex++
	r.totalInput += len(input)
	r.totalOutput += len(output)
	return output, nil
}

// Phase returns the fractional input position carried to the next block.
func (r *ResamplePhaseContinuity) Phase() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.phase
}

// BlockIndex returns how many non-empty blocks have been processed.
func (r *ResamplePhaseContinuity) BlockIndex() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blockIndex
}

// Stats returns a consistent view of the stream state.
func (r *ResamplePhaseContinuity) Stats() ResampleStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ResampleStats{
		Ratio:        r.ratio,
		PendingRatio: r.pending,
		Phase:        r.phase,
		BlockIndex:   r.blockIndex,
		TotalInput:   r.totalInput,
		TotalOutput:  r.totalOutput,
		Closed:       r.closed,
	}
}

// Residual reports how many samples Flush would emit.
func (r *ResamplePhaseContinuity) Residual() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.phase <= 0 {
		return 0
	}
	return 1
}

// Flush settles the residual phase and closes the stream.
func (r *ResamplePhaseContinuity) Flush() ([]float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil, ErrStreamClosed
	}

	tail := []float64{}
	if r.phase > 0 && r.hasPrev {
		tail = []float64{r.prevSample}
	}
	r.closed = true
	r.phase = 0
	return tail, nil
}

// Snapshot exports the phase, ratio and counters.
func (r *ResamplePhaseContinuity) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	buf := make([]byte, snapshotSize)
	copy(buf[0:4], snapshotMagic)
	binary.LittleEndian.PutUint16(buf[4:6], snapshotVersion)

	var flags byte
	if r.closed {
		flags |= snapshotFlagClosed
	}
	if r.hasPrev {
		flags |= snapshotFlagPrev
	}
	buf[6] = flags
	buf[7] = 0

	binary.LittleEndian.PutUint64(buf[8:16], math.Float64bits(r.ratio))
	binary.LittleEndian.PutUint64(buf[16:24], math.Float64bits(r.pending))
	binary.LittleEndian.PutUint64(buf[24:32], math.Float64bits(r.phase))
	binary.LittleEndian.PutUint64(buf[32:40], math.Float64bits(r.prevSample))
	binary.LittleEndian.PutUint64(buf[40:48], uint64(r.blockIndex))
	binary.LittleEndian.PutUint64(buf[48:56], uint64(r.totalInput))
	binary.LittleEndian.PutUint64(buf[56:64], uint64(r.totalOutput))
	binary.LittleEndian.PutUint32(buf[64:68], crc32.ChecksumIEEE(buf[:64]))
	return buf, nil
}

// Restore loads a snapshot atomically.
func (r *ResamplePhaseContinuity) Restore(data []byte) error {
	if len(data) != snapshotSize || string(data[0:4]) != snapshotMagic {
		return ErrBadSnapshot
	}
	if binary.LittleEndian.Uint16(data[4:6]) != snapshotVersion || data[7] != 0 {
		return ErrBadSnapshot
	}
	if crc32.ChecksumIEEE(data[:64]) != binary.LittleEndian.Uint32(data[64:68]) {
		return ErrBadSnapshot
	}

	ratio := math.Float64frombits(binary.LittleEndian.Uint64(data[8:16]))
	pending := math.Float64frombits(binary.LittleEndian.Uint64(data[16:24]))
	phase := math.Float64frombits(binary.LittleEndian.Uint64(data[24:32]))
	previous := math.Float64frombits(binary.LittleEndian.Uint64(data[32:40]))
	blockIndex := int64(binary.LittleEndian.Uint64(data[40:48]))
	totalInput := int64(binary.LittleEndian.Uint64(data[48:56]))
	totalOutput := int64(binary.LittleEndian.Uint64(data[56:64]))
	flags := data[6]

	if flags&^(snapshotFlagClosed|snapshotFlagPrev) != 0 {
		return ErrBadSnapshot
	}
	if !isPositiveFinite(ratio) || (pending != 0 && !isPositiveFinite(pending)) {
		return ErrBadSnapshot
	}
	if !isFinite(phase) || phase < 0 || !isFinite(previous) {
		return ErrBadSnapshot
	}
	if blockIndex < 0 || totalInput < 0 || totalOutput < 0 {
		return ErrBadSnapshot
	}
	hasPrev := flags&snapshotFlagPrev != 0
	closed := flags&snapshotFlagClosed != 0
	if (blockIndex == 0) == hasPrev {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ratio = ratio
	r.pending = pending
	r.phase = phase
	r.prevSample = previous
	r.hasPrev = hasPrev
	r.blockIndex = int(blockIndex)
	r.totalInput = int(totalInput)
	r.totalOutput = int(totalOutput)
	r.closed = closed
	return nil
}

func isPositiveFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

// interpolateBlockSample evaluates the linear interpolation at a block-local
// input position. Positions in (-1, 0) bridge the retained previous sample
// (virtual index -1) and the current block's first sample (index 0).
func interpolateBlockSample(input []float64, previous float64, hasPrevious bool, position float64) float64 {
	n := len(input)
	if position < 0 {
		if !hasPrevious {
			return input[0]
		}
		fraction := position + 1.0
		return previous + fraction*(input[0]-previous)
	}

	index := int(math.Floor(position))
	if index >= n-1 {
		return input[n-1]
	}
	if index < 0 {
		return input[0]
	}
	fraction := position - float64(index)
	if fraction == 0 {
		return input[index]
	}
	return input[index] + fraction*(input[index+1]-input[index])
}
