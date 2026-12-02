package gas

import (
	"context"
	"errors"
	"math"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/core/types"
)

type fakeRPC struct {
	calls int
	fail  bool
}

func (rpc *fakeRPC) ChainID(context.Context) (*big.Int, error) { return big.NewInt(1), nil }

func (rpc *fakeRPC) HeaderByNumber(_ context.Context, block *big.Int) (*types.Header, error) {
	return &types.Header{Number: block, Time: uint64(time.Now().Unix())}, nil
}

func (rpc *fakeRPC) CallContract(context.Context, ethereum.CallMsg, *big.Int) ([]byte, error) {
	return nil, errors.New("price feed is unavailable")
}

func (rpc *fakeRPC) FeeHistory(_ context.Context, count uint64, newest *big.Int, _ []float64) (*ethereum.FeeHistory, error) {
	rpc.calls++
	if rpc.fail {
		return nil, errors.New("RPC unavailable")
	}
	end := uint64(6_000)
	if newest != nil {
		end = newest.Uint64()
	}
	history := &ethereum.FeeHistory{OldestBlock: new(big.Int).SetUint64(end - count + 1)}
	for range count {
		history.GasUsedRatio = append(history.GasUsedRatio, 0.6)
		history.BaseFee = append(history.BaseFee, big.NewInt(2e9))
		history.Reward = append(history.Reward, []*big.Int{big.NewInt(1e8), big.NewInt(3e8), big.NewInt(1e9)})
	}
	history.BaseFee = append(history.BaseFee, big.NewInt(25e8))
	return history, nil
}

func TestSnapshotAndStaleFallback(t *testing.T) {
	ctx := context.Background()
	rpc := &fakeRPC{}
	tracker := New(rpc)
	report, err := tracker.Read(ctx)
	if err != nil || report.Stale || report.Block != 6000 || report.BaseFeeGwei != 2.5 || report.ETHUSD != nil {
		t.Fatalf("unexpected gas snapshot: %+v, %v", report.Snapshot.Block, err)
	}
	if len(report.Quotes) != 3 || math.Abs(report.Quotes[1].PriceGwei-2.8) > 1e-9 {
		t.Fatalf("expected median tip plus next block base fee: %+v", report.Quotes)
	}
	next := uint64(4201)
	for _, point := range report.Points {
		if point.Block != next || point.BaseFeeGwei != 2 || point.StandardGwei == nil ||
			math.Abs(*point.StandardGwei-2.3) > 1e-9 {
			t.Fatalf("history has a gap or includes the forecast as a historical sample: %+v", point)
		}
		next += uint64(point.Samples)
	}
	if next != 6001 {
		t.Fatal("history does not reach the reference block")
	}
	if _, err := tracker.Read(ctx); err != nil || rpc.calls != 2 {
		t.Fatalf("cache hit contacted RPC: %d calls, %v", rpc.calls, err)
	}
	tracker.until = time.Time{}
	rpc.fail = true
	stale, err := tracker.Read(ctx)
	if err != nil || !stale.Stale || stale.FetchedAt != report.FetchedAt {
		t.Fatalf("expected last good snapshot marked stale, got stale=%v err=%v", stale.Stale, err)
	}
}
