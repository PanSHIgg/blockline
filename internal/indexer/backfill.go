package indexer

import (
	"context"
	"fmt"

	"eth-defi-indexer/internal/config"
	"eth-defi-indexer/internal/store"
	"github.com/ethereum/go-ethereum/common"
)

// BackfillProject adds logs only to an existing contiguous range. It never moves the main checkpoint.
func (i *Indexer) BackfillProject(ctx context.Context, projectID string, count uint64) error {
	if count == 0 || count > 2000 {
		return fmt.Errorf("backfill block count must be between 1 and 2000")
	}
	var selected []config.ProjectConfig
	for _, project := range i.cfg.Projects {
		if project.ID == projectID && project.TracksCoverage() {
			selected = append(selected, project)
		}
	}
	addresses, topics := logTargets(selected)
	if len(topics) == 0 || len(addresses) == 0 {
		return fmt.Errorf("no project backfill configured for %q", projectID)
	}

	last, found, err := i.store.LastIndexedBlock(ctx)
	if err != nil {
		return err
	}
	if !found || last == 0 {
		return fmt.Errorf("index some blocks before backfilling a project")
	}
	blocks, err := i.store.StoredBlocks(ctx, last-min(last, count-1), last)
	if err != nil {
		return err
	}
	if len(blocks) == 0 || blocks[len(blocks)-1].Number != last {
		return fmt.Errorf("could not determine indexed range")
	}
	for j := 1; j < len(blocks); j++ {
		if blocks[j-1].Number+1 != blocks[j].Number || blocks[j-1].Hash != blocks[j].ParentHash {
			return fmt.Errorf("indexed range has a gap before block %d", blocks[j].Number)
		}
	}
	from := blocks[0].Number
	logs, err := i.logsFor(ctx, from, last, addresses, topics)
	if err != nil {
		return fmt.Errorf("backfill %s: %w", projectID, err)
	}
	raw := make([]store.RawLog, 0, len(logs))
	events := make([]store.Event, 0, len(logs))
	for _, lg := range logs {
		if lg.BlockNumber < from || lg.BlockNumber > last {
			return fmt.Errorf("log outside requested backfill range")
		}
		block := blocks[lg.BlockNumber-from]
		if lg.Removed || lg.BlockHash != common.HexToHash(block.Hash) {
			return fmt.Errorf("backfill log does not match saved block %d", block.Number)
		}
		event, recognized, err := i.decoder.Decode(lg, block.Timestamp)
		if err != nil {
			return err
		}
		if recognized && event.ProjectID == projectID {
			raw = append(raw, rawLogFromType(lg))
			events = append(events, event)
		}
	}
	if err := i.store.SaveProjectRange(ctx, projectID, from, blocks, raw, events); err != nil {
		return err
	}
	i.logger.Printf("backfilled %s blocks %d-%d: events=%d", projectID, from, last, len(events))
	return nil
}
