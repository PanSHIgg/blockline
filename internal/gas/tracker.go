package gas

import (
	"bytes"
	"context"
	"errors"
	"math"
	"math/big"
	"sort"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

const blockCount = 1800 // About six hours on Ethereum mainnet.
const chunkSize = 900
const groupSize = 15
const cacheFor = time.Minute
const retryAfter = 30 * time.Second

var ErrUnavailable = errors.New("mainnet gas data unavailable")

type client interface {
	ChainID(context.Context) (*big.Int, error)
	FeeHistory(context.Context, uint64, *big.Int, []float64) (*ethereum.FeeHistory, error)
	HeaderByNumber(context.Context, *big.Int) (*types.Header, error)
	CallContract(context.Context, ethereum.CallMsg, *big.Int) ([]byte, error)
}

type Point struct {
	Block        uint64   `json:"block"`
	BaseFeeGwei  float64  `json:"baseFeeGwei"`
	StandardGwei *float64 `json:"standardGwei,omitempty"`
	Samples      int      `json:"samples"`
}

type Quote struct {
	ID        string  `json:"id"`
	TipGwei   float64 `json:"tipGwei"`
	PriceGwei float64 `json:"priceGwei"`
}

type Snapshot struct {
	Block       uint64   `json:"block"`
	BlockTime   uint64   `json:"blockTime"`
	FetchedAt   int64    `json:"fetchedAt"`
	BaseFeeGwei float64  `json:"baseFeeGwei"` // Predicted by the protocol for the next block.
	GasUsed     float64  `json:"gasUsedRatio"`
	Quotes      []Quote  `json:"quotes"`
	Points      []Point  `json:"points"`
	ETHUSD      *float64 `json:"ethUsd,omitempty"`
	PriceTime   uint64   `json:"priceTime,omitempty"`
}

type Result struct {
	Snapshot
	Stale bool `json:"stale"`
}

type Tracker struct {
	client client
	mu     sync.Mutex
	last   *Snapshot
	until  time.Time
	stale  bool
	ready  chan struct{}
}

func New(rpc client) *Tracker { return &Tracker{client: rpc} }

func (t *Tracker) Read(ctx context.Context) (Result, error) {
	for {
		t.mu.Lock()
		if time.Now().Before(t.until) {
			last, stale := t.last, t.stale
			t.mu.Unlock()
			if last != nil {
				return Result{Snapshot: *last, Stale: stale}, nil
			}
			return Result{}, ErrUnavailable
		}
		if ready := t.ready; ready != nil {
			t.mu.Unlock()
			select {
			case <-ready:
				continue
			case <-ctx.Done():
				return Result{}, ctx.Err()
			}
		}
		t.ready = make(chan struct{})
		previous := t.last
		t.mu.Unlock()

		timeout, cancel := context.WithTimeout(ctx, 12*time.Second)
		next, err := t.fetch(timeout, previous)
		cancel()

		t.mu.Lock()
		if err == nil {
			t.last, t.stale, t.until = next, false, time.Now().Add(cacheFor)
		} else if ctx.Err() == nil {
			t.stale, t.until = true, time.Now().Add(retryAfter)
		}
		close(t.ready)
		t.ready = nil
		t.mu.Unlock()
		if err != nil && ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
	}
}

func (t *Tracker) fetch(ctx context.Context, previous *Snapshot) (*Snapshot, error) {
	if previous == nil {
		id, err := t.client.ChainID(ctx)
		if err != nil || id == nil || id.Cmp(big.NewInt(1)) != 0 {
			return nil, ErrUnavailable
		}
	}

	percentiles := []float64{10, 50, 90}
	recent, err := t.client.FeeHistory(ctx, chunkSize, nil, percentiles)
	if err != nil || !validHistory(recent) || len(recent.Reward) != len(recent.GasUsedRatio) {
		return nil, ErrUnavailable
	}
	count := len(recent.GasUsedRatio)
	oldest := recent.OldestBlock.Uint64()
	block := oldest + uint64(count-1)
	header, err := t.client.HeaderByNumber(ctx, new(big.Int).SetUint64(block))
	if err != nil || header == nil || header.Number == nil || header.Number.Uint64() != block || header.Time == 0 ||
		time.Since(time.Unix(int64(header.Time), 0)) > 3*time.Minute {
		return nil, ErrUnavailable
	}

	points := make([]Point, 0, blockCount/groupSize)
	if oldest > 0 && count < blockCount {
		// Request a second contiguous chunk because providers often cap eth_feeHistory at 1024 blocks.
		historyCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		older, err := t.client.FeeHistory(historyCtx, min(chunkSize, blockCount-uint64(count)), new(big.Int).SetUint64(oldest-1), percentiles)
		cancel()
		if err == nil && validHistory(older) && older.OldestBlock.Uint64()+uint64(len(older.GasUsedRatio)) == oldest {
			points = append(points, summarize(older)...)
		}
	}
	points = append(points, summarize(recent)...)

	base := gwei(recent.BaseFee[count])
	tips, ok := medianTips(recent.Reward)
	if !ok {
		return nil, ErrUnavailable
	}
	quotes := make([]Quote, 0, len(tips))
	for i, id := range []string{"low", "normal", "fast"} {
		quotes = append(quotes, Quote{ID: id, TipGwei: tips[i], PriceGwei: base + tips[i]})
	}

	result := &Snapshot{
		Block: block, BlockTime: header.Time, FetchedAt: time.Now().Unix(), BaseFeeGwei: base,
		GasUsed: recent.GasUsedRatio[count-1], Quotes: quotes, Points: points,
	}
	if previous != nil && previous.ETHUSD != nil &&
		time.Since(time.Unix(previous.FetchedAt, 0)) < 2*time.Minute &&
		previous.PriceTime > uint64(time.Now().Add(-2*time.Hour).Unix()) {
		result.ETHUSD, result.PriceTime = previous.ETHUSD, previous.PriceTime
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	price, priceTime := t.ethUSD(callCtx, block)
	cancel()
	if price != nil {
		result.ETHUSD, result.PriceTime = price, priceTime
	}
	return result, nil
}

func validHistory(history *ethereum.FeeHistory) bool {
	if history == nil || history.OldestBlock == nil || !history.OldestBlock.IsUint64() ||
		len(history.GasUsedRatio) == 0 || len(history.BaseFee) != len(history.GasUsedRatio)+1 {
		return false
	}
	for _, fee := range history.BaseFee {
		if fee == nil || fee.Sign() < 0 || fee.BitLen() > 256 {
			return false
		}
	}
	for _, ratio := range history.GasUsedRatio {
		if math.IsNaN(ratio) || ratio < 0 || ratio > 1 {
			return false
		}
	}
	return true
}

func summarize(history *ethereum.FeeHistory) []Point {
	count := len(history.GasUsedRatio)
	first := history.OldestBlock.Uint64()
	points := make([]Point, 0, (count+groupSize-1)/groupSize)
	for i := 0; i < count; {
		// Align buckets at fixed block-number boundaries across repeated requests.
		start := first + uint64(i)
		size := min(groupSize-int(start%groupSize), count-i)
		total, tips := 0.0, 0.0
		hasTips := len(history.Reward) == count
		for j := i; j < i+size; j++ {
			total += gwei(history.BaseFee[j])
			if hasTips {
				hasTips = validTips(history.Reward[j])
				if hasTips {
					tips += gwei(history.Reward[j][1])
				}
			}
		}
		point := Point{Block: start, BaseFeeGwei: total / float64(size), Samples: size}
		if hasTips {
			standard := (total + tips) / float64(size)
			point.StandardGwei = &standard
		}
		points = append(points, point)
		i += size
	}
	return points
}

func validTips(row []*big.Int) bool {
	return len(row) == 3 && row[0] != nil && row[1] != nil && row[2] != nil &&
		row[0].Sign() >= 0 && row[0].Cmp(row[1]) <= 0 && row[1].Cmp(row[2]) <= 0 && row[2].BitLen() <= 256
}

func medianTips(rows [][]*big.Int) ([3]float64, bool) {
	var tips [3]float64
	var samples [3][]float64
	for _, row := range rows[max(0, len(rows)-20):] {
		if !validTips(row) {
			continue
		}
		for i, tip := range row {
			samples[i] = append(samples[i], gwei(tip))
		}
	}
	for i, values := range samples {
		if len(values) == 0 {
			return tips, false
		}
		sort.Float64s(values)
		tips[i] = (values[(len(values)-1)/2] + values[len(values)/2]) / 2
	}
	return tips, true
}

func (t *Tracker) ethUSD(ctx context.Context, block uint64) (*float64, uint64) {
	// Mainnet Chainlink ETH/USD Standard proxy: latestRoundData(), fixed 8 decimals.
	feed := common.HexToAddress("0x5f4eC3Df9cbd43714FE2740f5E3616155c5b8419")
	data, err := t.client.CallContract(ctx, ethereum.CallMsg{To: &feed, Data: []byte{0xfe, 0xaf, 0x96, 0x8c}},
		new(big.Int).SetUint64(block))
	if err != nil || len(data) != 160 || data[32]&0x80 != 0 || bytes.Compare(data[128:], data[:32]) < 0 {
		return nil, 0
	}
	answer, updated := new(big.Int).SetBytes(data[32:64]), new(big.Int).SetBytes(data[96:128])
	now := time.Now()
	if answer.Sign() <= 0 || !answer.IsInt64() || !updated.IsInt64() ||
		updated.Int64() < now.Add(-2*time.Hour).Unix() || updated.Int64() > now.Add(time.Minute).Unix() {
		return nil, 0
	}
	price := float64(answer.Int64()) / 1e8
	return &price, updated.Uint64()
}

func gwei(wei *big.Int) float64 {
	value, _ := wei.Float64()
	return value / 1e9
}
