# WB Cards Downloader v2

Downloads product cards from WB Content API (`/content/v2/get/cards/list`).

Full snapshot of all product cards — cursor-based pagination, upsert on each run.
After a complete successful pass, optional prune deletes cards that dropped out of
the active catalog (basket/deleted), so the table stays equal to `cards/list`.
Light domain (~32k records, 3-5 min download).

## Features

- **Dual-backend:** SQLite + PostgreSQL
- **Safe mock mode:** `--mock` uses DiscardWriter — zero database interaction
- **Adaptive rate limiting:** 100 req/min WB Content API with automatic 429 recovery
- **Cursor-based pagination:** WB Content API native cursor

## Usage

```bash
# Mock mode — no API calls, no DB writes
go run . --mock

# Mock + test SQLite database
go run . --mock --db /tmp/test-cards.db

# Mock + test PostgreSQL database
go run . --mock --backend postgres --pg-database wb_data_test

# Dry-run — real API, no writes
go run . --dry-run --db /tmp/test-cards.db

# Production (user only!)
go run . --config config.yaml
```

## Configuration

See `config.yaml` for full config with comments.

Key config types:
- `cards` — rate limiting, adaptive tuning, API key env var
- `storage` — `config.V2StorageConfig` (backend, db_path, pg_database)
- `filter` — `config.FunnelFilterConfig` (exclude_lengths, allowed_years)

## Database Schema

Table: `cards` (parent)
- Primary key: `nm_id` (WB article ID)
- Indexes: `vendor_code`, `brand`, `subject_id`

Child tables (CASCADE delete):
- `card_photos` — product images (UNIQUE: nm_id, big)
- `card_characteristics` — product attributes (UNIQUE: nm_id, char_id)
- `card_sizes` — size/SKU variants (UNIQUE: nm_id, chrt_id)
- `card_tags` — seller tags (UNIQUE: nm_id, tag_id)

## Rate Limiting

- **WB Content API:** 100 req/min, burst 5
- **Pagination:** cursor-based (WB API native), page size 100
- **Full snapshot:** no date range, upsert on each run

## Prune (stale cards)

Without prune, `cards` accumulates rows that left the active catalog (moved to
basket or deleted): "the card is in the DB, but the API returns nothing". Prune
restores the invariant **`cards` = active catalog**:

- cutoff = run start time (UTC); rows with `downloaded_at < cutoff` are deleted,
  child tables go via `ON DELETE CASCADE`;
- runs only after a **complete successful pass**: not `--dry-run`, `--limit == 0`,
  no partial page errors, and the run saved at least one card (empty response is
  treated as an anomaly and never prunes).

Config (`cards` block): `prune_missing` (enable) and `prune_count_only` (count
candidates without deleting — safe first run, log line
`prune: N stale candidates (count-only, nothing deleted)`).

Known limitation: the WB cursor carries no total-catalog counter (`cursor.total`
is the page size), so an unexpectedly short/empty page mid-run is
indistinguishable from the end of the catalog — the un-fetched tail can then be
pruned (a card created after its page was passed is the same story). The next
full run restores it.

## Safety

⚠️ **Mock mode is safe by design:**
- `--mock` = MockCardsSource + DiscardWriter → **zero DB interaction**
- All test commands must use `--db /tmp/...` or `--pg-database wb_data_test`
