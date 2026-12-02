package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"os"
	"sort"
	"strings"
	"time"

	"eth-defi-indexer/internal/config"
	"eth-defi-indexer/internal/store"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
)

type Indexer struct {
	cfg     *config.Config
	store   *store.Store
	client  *ethclient.Client
	decoder *Decoder
	logger  *log.Logger
}

func NewIndexer(cfg *config.Config, st *store.Store, client *ethclient.Client, logger *log.Logger) *Indexer {
	if logger == nil {
		logger = log.New(os.Stdout, "indexer ", log.LstdFlags|log.Lmicroseconds)
	}
	return &Indexer{
		cfg:     cfg,
		store:   st,
		client:  client,
		decoder: NewDecoder(cfg),
		logger:  logger,
	}
}

func (i *Indexer) ValidateChain(ctx context.Context) error {
	callCtx, cancel := i.rpcContext(ctx)
	chainID, err := i.client.ChainID(callCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("read chain id: %w", err)
	}
	if chainID.Int64() != i.cfg.Chain.ChainID {
		return fmt.Errorf("rpc chain id %d does not match configured chain id %d", chainID.Int64(), i.cfg.Chain.ChainID)
	}
	return nil
}

func (i *Indexer) Run(ctx context.Context) error {
	if err := i.ValidateChain(ctx); err != nil {
		return err
	}
	pollInterval := time.Duration(i.cfg.Chain.PollIntervalSeconds) * time.Second
	for {
		synced, err := i.SyncOnce(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			i.logger.Printf("sync error: %v", err)
		} else if synced {
			// A batch was written; immediately check whether another batch is already available.
			continue
		}
		if !sleepContext(ctx, pollInterval) {
			return ctx.Err()
		}
	}
}

func (i *Indexer) SyncOnce(ctx context.Context) (bool, error) {
	head, err := i.blockNumber(ctx)
	if err != nil {
		return false, err
	}
	if head <= i.cfg.Chain.Confirmations {
		return false, nil
	}
	target := head - i.cfg.Chain.Confirmations
	last, found, err := i.store.LastIndexedBlock(ctx)
	if err != nil {
		return false, err
	}
	if !found {
		if i.cfg.Chain.StartBlock > 0 {
			last = i.cfg.Chain.StartBlock - 1
		} else if target > i.cfg.Chain.InitialLookbackBlocks {
			last = target - i.cfg.Chain.InitialLookbackBlocks
		} else {
			last = 0
		}
	}
	if last >= target {
		return false, nil
	}
	from := last + 1
	if from == 0 {
		from = 1
	}
	to := target
	if batch := i.cfg.Chain.BatchSize; batch > 0 && from+batch-1 < to {
		to = from + batch - 1
	}
	if err := i.IndexRange(ctx, from, to); err != nil {
		return false, err
	}
	return true, nil
}

func (i *Indexer) IndexRange(ctx context.Context, from, to uint64) error {
	if from == 0 || from > to {
		return fmt.Errorf("invalid block range %d-%d", from, to)
	}

	headers, err := i.headersByNumberBatch(ctx, from, to)
	if err != nil {
		i.logger.Printf("batch header fetch failed for %d-%d, falling back to sequential requests: %v", from, to, err)
		headers, err = i.headersByNumberSequential(ctx, from, to)
		if err != nil {
			return err
		}
	}
	blocks := make([]store.Block, 0, to-from+1)
	hashes := make(map[uint64]common.Hash, to-from+1)
	for number := from; number <= to; number++ {
		header := headers[number]
		if header == nil || header.Number == nil || !header.Number.IsUint64() || header.Number.Uint64() != number {
			return fmt.Errorf("missing or mismatched header for block %d", number)
		}
		if number > from && header.ParentHash != hashes[number-1] {
			return fmt.Errorf("noncontiguous headers at block %d; will retry", number)
		}
		hashes[number] = header.Hash()
		blocks = append(blocks, store.Block{
			Number:     number,
			Hash:       strings.ToLower(hashes[number].Hex()),
			ParentHash: strings.ToLower(header.ParentHash.Hex()),
			Timestamp:  header.Time,
		})
	}

	if from > 1 {
		parentNumber := from - 1
		storedHash, ok, err := i.store.GetBlockHash(ctx, parentNumber)
		if err != nil {
			return err
		}
		if ok && !strings.EqualFold(storedHash, headers[from].ParentHash.Hex()) {
			i.logger.Printf("reorg detected before block %d; rolling back stored block %d", from, parentNumber)
			return i.store.DeleteFromBlock(ctx, parentNumber)
		}
	}

	logs, err := i.filterLogsAdaptive(ctx, from, to)
	if err != nil {
		return fmt.Errorf("filter logs %d-%d: %w", from, to, err)
	}
	sort.Slice(logs, func(a, b int) bool {
		if logs[a].BlockNumber != logs[b].BlockNumber {
			return logs[a].BlockNumber < logs[b].BlockNumber
		}
		if logs[a].TxIndex != logs[b].TxIndex {
			return logs[a].TxIndex < logs[b].TxIndex
		}
		return logs[a].Index < logs[b].Index
	})

	rawLogs := make([]store.RawLog, 0, len(logs))
	events := make([]store.Event, 0, len(logs))
	decodeErrors := 0
	for _, lg := range logs {
		header := headers[lg.BlockNumber]
		if header == nil || lg.Removed || lg.BlockHash != hashes[lg.BlockNumber] {
			return fmt.Errorf("log does not match the verified header at block %d; will retry", lg.BlockNumber)
		}
		event, recognized, err := i.decoder.Decode(lg, header.Time)
		if err != nil {
			if target := i.decoder.targets[config.NormalizeAddress(lg.Address.Hex())]; target.project.TracksCoverage() {
				return fmt.Errorf("decode tracked project %s: %w", target.project.ID, err)
			}
			decodeErrors++
			i.logger.Printf("decode error tx=%s logIndex=%d: %v", lg.TxHash.Hex(), lg.Index, err)
			rawLogs = append(rawLogs, rawLogFromType(lg))
			continue
		}
		if recognized || i.decoder.targets[config.NormalizeAddress(lg.Address.Hex())].contract.Kind != config.KindOpenSea {
			rawLogs = append(rawLogs, rawLogFromType(lg))
		}
		if recognized {
			events = append(events, event)
		}
	}

	var tracked []string
	for _, project := range i.cfg.Projects {
		if project.TracksCoverage() {
			tracked = append(tracked, project.ID)
		}
	}
	if err := i.store.SaveIndexedRange(ctx, blocks, rawLogs, events, to, tracked); err != nil {
		return err
	}
	i.logger.Printf("indexed blocks %d-%d: rawLogs=%d events=%d decodeErrors=%d", from, to, len(rawLogs), len(events), decodeErrors)
	return nil
}

func (i *Indexer) rpcContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, time.Duration(i.cfg.Chain.RequestTimeoutSeconds)*time.Second)
}

func (i *Indexer) blockNumber(ctx context.Context) (uint64, error) {
	var result uint64
	err := i.withRPCRetry(ctx, func(callCtx context.Context) error {
		head, err := i.client.BlockNumber(callCtx)
		if err != nil {
			return err
		}
		result = head
		return nil
	})
	return result, err
}

func (i *Indexer) headerByNumber(ctx context.Context, number uint64) (*types.Header, error) {
	var result *types.Header
	err := i.withRPCRetry(ctx, func(callCtx context.Context) error {
		header, err := i.client.HeaderByNumber(callCtx, new(big.Int).SetUint64(number))
		if err != nil {
			return err
		}
		result = header
		return nil
	})
	return result, err
}

func (i *Indexer) headersByNumberBatch(ctx context.Context, from, to uint64) (map[uint64]*types.Header, error) {
	count := int(to - from + 1)
	headers := make([]*types.Header, count)
	reqs := make([]rpc.BatchElem, count)
	for index := 0; index < count; index++ {
		number := from + uint64(index)
		reqs[index] = rpc.BatchElem{
			Method: "eth_getBlockByNumber",
			Args:   []any{hexutil.EncodeUint64(number), false},
			Result: &headers[index],
		}
	}
	callCtx, cancel := i.rpcContext(ctx)
	err := i.client.Client().BatchCallContext(callCtx, reqs)
	cancel()
	if err != nil {
		return nil, err
	}
	result := make(map[uint64]*types.Header, count)
	for index, req := range reqs {
		number := from + uint64(index)
		if req.Error != nil {
			return nil, fmt.Errorf("batch header %d: %w", number, req.Error)
		}
		if headers[index] == nil {
			return nil, fmt.Errorf("batch header %d not found", number)
		}
		result[number] = headers[index]
	}
	return result, nil
}

func (i *Indexer) headersByNumberSequential(ctx context.Context, from, to uint64) (map[uint64]*types.Header, error) {
	headers := make(map[uint64]*types.Header, to-from+1)
	for number := from; number <= to; number++ {
		header, err := i.headerByNumber(ctx, number)
		if err != nil {
			return nil, fmt.Errorf("fetch header %d: %w", number, err)
		}
		if header == nil {
			return nil, fmt.Errorf("header %d not found", number)
		}
		headers[number] = header
		if number < to {
			if !sleepContext(ctx, time.Duration(i.cfg.Chain.RequestDelayMilliseconds)*time.Millisecond) {
				return nil, ctx.Err()
			}
		}
	}
	return headers, nil
}

func (i *Indexer) filterLogsAdaptive(ctx context.Context, from, to uint64) ([]types.Log, error) {
	addresses, topics := logTargets(i.cfg.Projects)
	return i.logsFor(ctx, from, to, addresses, topics)
}

func (i *Indexer) logsFor(ctx context.Context, from, to uint64, addresses []common.Address, topics []common.Hash) ([]types.Log, error) {
	if len(addresses) == 0 {
		return nil, fmt.Errorf("no contract addresses configured")
	}
	query := ethereum.FilterQuery{
		FromBlock: new(big.Int).SetUint64(from),
		ToBlock:   new(big.Int).SetUint64(to),
		Addresses: addresses,
		Topics:    [][]common.Hash{topics},
	}

	var result []types.Log
	err := i.withRPCRetry(ctx, func(callCtx context.Context) error {
		logs, err := i.client.FilterLogs(callCtx, query)
		if err != nil {
			return err
		}
		result = logs
		return nil
	})
	if err == nil {
		return result, nil
	}
	if from < to && isRangeOrLimitError(err) {
		mid := from + (to-from)/2
		left, leftErr := i.logsFor(ctx, from, mid, addresses, topics)
		if leftErr != nil {
			return nil, leftErr
		}
		right, rightErr := i.logsFor(ctx, mid+1, to, addresses, topics)
		if rightErr != nil {
			return nil, rightErr
		}
		return append(left, right...), nil
	}
	return nil, err
}

func (i *Indexer) withRPCRetry(ctx context.Context, fn func(context.Context) error) error {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		callCtx, cancel := i.rpcContext(ctx)
		err := fn(callCtx)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if isRangeOrLimitError(err) {
			break
		}
		backoff := time.Duration(250*(attempt+1)) * time.Millisecond
		if !sleepContext(ctx, backoff) {
			return ctx.Err()
		}
	}
	return lastErr
}

func isRangeOrLimitError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	needles := []string{"too many", "limit", "range", "block range", "exceed", "response size", "log response"}
	for _, needle := range needles {
		if strings.Contains(message, needle) {
			return true
		}
	}
	return false
}

func rawLogFromType(lg types.Log) store.RawLog {
	topics := make([]string, 0, len(lg.Topics))
	for _, topic := range lg.Topics {
		topics = append(topics, strings.ToLower(topic.Hex()))
	}
	topicsJSON, _ := json.Marshal(topics)
	topic0 := ""
	if len(lg.Topics) > 0 {
		topic0 = strings.ToLower(lg.Topics[0].Hex())
	}
	return store.RawLog{
		BlockNumber: lg.BlockNumber,
		BlockHash:   strings.ToLower(lg.BlockHash.Hex()),
		TxHash:      strings.ToLower(lg.TxHash.Hex()),
		TxIndex:     lg.TxIndex,
		LogIndex:    lg.Index,
		Address:     strings.ToLower(lg.Address.Hex()),
		Topic0:      topic0,
		TopicsJSON:  string(topicsJSON),
		Data:        hexutil.Encode(lg.Data),
		Removed:     lg.Removed,
	}
}

func sleepContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
