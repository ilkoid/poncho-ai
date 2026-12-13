package cards

import (
	"context"
	"fmt"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

const defaultPageSize = 100 // WB Content API max per page

// Downloader is a reusable cards downloader.
// Depends on CardsSource (WB API) and CardsWriter (persistence) — both are interfaces.
//
// Usage:
//
//	dl := cards.NewDownloader(source, writer, opts)
//	result, err := dl.Run(ctx)
type Downloader struct {
	source CardsSource
	writer CardsWriter
	opts   DownloadOptions
}

// NewDownloader creates a cards downloader from a CardsSource and CardsWriter.
func NewDownloader(source CardsSource, writer CardsWriter, opts DownloadOptions) *Downloader {
	if opts.PageSize <= 0 {
		opts.PageSize = defaultPageSize
	}
	return &Downloader{
		source: source,
		writer: writer,
		opts:   opts,
	}
}

// Run downloads product cards using cursor-based pagination.
//
// Pagination loop:
//  1. Always start from page 1 with PageSize, ascending sort, withPhoto: -1 (all cards)
//  2. Loop: source.GetCardsPage() → trim by Limit → writer.SaveCards()
//  3. Break when len(cards)==0 || cursor==nil || cursor.Total < pageSize
//
// Continue-on-error: individual page failures are logged but don't abort; such a
// run is marked Partial. After a complete successful pass (no limit, no partial
// errors, non-empty catalog), optional prune removes cards not refreshed in this
// run (opts.PruneMissing) — upsert alone never deletes rows that left the catalog.
//
// Context cancellation is checked before each page request.
func (d *Downloader) Run(ctx context.Context) (*DownloadResult, error) {
	start := time.Now()
	runStartedAt := time.Now().UTC()
	result := &DownloadResult{}

	// Start from page 1 — always full download (upsert + prune, see above)
	settings := wb.CardsSettings{
		Sort:   &wb.CardsSort{Ascending: true},
		Filter: &wb.CardsFilter{WithPhoto: -1},
		Cursor: wb.CardsCursor{Limit: d.opts.PageSize},
	}

	var totalCards int

	for {
		// Check cancellation
		select {
		case <-ctx.Done():
			result.Duration = time.Since(start)
			return result, fmt.Errorf("context cancelled: %w", ctx.Err())
		default:
		}

		result.Requests++
		pageNum := result.Requests
		tStart := time.Now()

		// Fetch page from API
		cards, cursor, err := d.source.GetCardsPage(ctx, settings)
		if err != nil {
			if len(cards) == 0 {
				result.Duration = time.Since(start)
				return result, fmt.Errorf("failed to fetch page %d: %w", pageNum, err)
			}
			// Cards were returned alongside the error: the snapshot is incomplete,
			// so prune must be skipped.
			result.Partial = true
			d.progress("page %d: partial fetch error: %v", pageNum, err)
		}

		elapsed := time.Since(tStart).Round(time.Millisecond)

		if len(cards) == 0 {
			break
		}

		// Apply user limit: trim page if needed
		cardsToSave := cards
		if d.opts.Limit > 0 && totalCards+len(cards) > d.opts.Limit {
			trim := d.opts.Limit - totalCards
			cardsToSave = cards[:trim]
		}

		// Save to database (unless dry-run)
		if !d.opts.DryRun {
			n, err := d.writer.SaveCards(ctx, cardsToSave)
			if err != nil {
				result.Duration = time.Since(start)
				return result, fmt.Errorf("save cards page %d: %w", pageNum, err)
			}
			totalCards += n
			d.progress("%d cards saved (%s)", n, elapsed)
		} else {
			totalCards += len(cardsToSave)
			d.progress("%d cards skipped — dry-run (%s)", len(cardsToSave), elapsed)
		}

		// Check for user limit
		if d.opts.Limit > 0 && totalCards >= d.opts.Limit {
			break
		}

		// Check for pagination end
		if cursor == nil || cursor.Total < d.opts.PageSize {
			break
		}

		// Update cursor for next page
		lastCard := cardsToSave[len(cardsToSave)-1]
		settings.Cursor = wb.CardsCursor{
			Limit:     d.opts.PageSize,
			UpdatedAt: lastCard.UpdatedAt,
			NmID:      lastCard.NmID,
		}
	}

	result.TotalCards = totalCards
	result.Pages = result.Requests

	// Prune stale rows only after a complete successful pass: a full catalog was
	// read (no limit), no page failed partially, and the catalog was non-empty
	// (an empty response is treated as an anomaly, never as "delete everything").
	//
	// Deliberate deviation from "ONE DELETE before the loop" (dev_v2_downloader.md
	// §5): cards are upserted page by page, so a delete before the loop would wipe
	// the previous snapshot and risk data loss on a mid-run failure. Deleting rows
	// after a confirmed complete pass is the safe snapshot-replacement order.
	if d.opts.PruneMissing && !d.opts.DryRun && d.opts.Limit == 0 && !result.Partial && totalCards > 0 {
		if d.opts.PruneCountOnly {
			n, err := d.writer.CountStaleCards(ctx, runStartedAt)
			if err != nil {
				result.Duration = time.Since(start)
				return result, fmt.Errorf("count stale cards: %w", err)
			}
			result.StaleCandidates = n
			d.progress("stale candidates: %d (count-only, nothing deleted)", n)
		} else {
			n, err := d.writer.PruneCards(ctx, runStartedAt)
			if err != nil {
				result.Duration = time.Since(start)
				return result, fmt.Errorf("prune stale cards: %w", err)
			}
			result.Pruned = n
			d.progress("%d stale cards pruned", n)
		}
	}

	result.Duration = time.Since(start)

	return result, nil
}

// progress calls the OnProgress callback if set.
// Does nothing when opts.OnProgress is nil (silent mode for Tools).
func (d *Downloader) progress(format string, args ...any) {
	if d.opts.OnProgress != nil {
		d.opts.OnProgress(fmt.Sprintf(format, args...))
	}
}
