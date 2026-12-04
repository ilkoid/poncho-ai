package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ============================================================================
// MPSTATS (рыночная аналитика WB, RAW). Источник: mpstats.io REST
// (cmd/data-downloaders/download-mpstats-wb-subject-v2). Семантика — аудит
// kb/45: fbs=1 = весь WB; доля рынка = наш гросс из public.sales / total
// предмета (mpstats_subject_daily.revenue за окно), НЕ от топ-500.
// ============================================================================

const mpstatsSubjectsTableSQL = `
CREATE TABLE IF NOT EXISTS mpstats_subjects (
    mpstats_subject_id        BIGINT PRIMARY KEY,
    name                      TEXT NOT NULL,   -- как у MPStats: «Категория / Предмет» или «Предмет»
    base_name                 TEXT NOT NULL,   -- последнее звено « / » (ключ матчинга)
    category                  TEXT NOT NULL DEFAULT '',
    first_date                TEXT,
    commision_fbo             NUMERIC(6,2),    -- опечатка API (в items — commission_*); может прийти строкой
    commision_fbs             NUMERIC(6,2),
    purchase                  NUMERIC(8,2),
    purchase_after_return     NUMERIC(8,2),
    items                     BIGINT,
    items_new                 BIGINT,
    items_with_sells          BIGINT,
    brands                    BIGINT,
    sellers                   BIGINT,
    sales                     BIGINT,
    sales_estimated           BIGINT,
    revenue                   NUMERIC(20,2),
    revenue_estimated         NUMERIC(20,2),
    median_price_final        NUMERIC(12,2),
    avg_price_final           NUMERIC(12,2),
    turnover_in_days          NUMERIC(10,2),
    lost_profit               NUMERIC(20,2),
    raw                       JSONB NOT NULL,
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT now()
);
`

const mpstatsSubjectMatchTableSQL = `
-- Матчинг нашей вселеной предметов (public.cards.subject_name) ↔ MPStats.
-- ЕДИНСТВЕННЫЙ путь «наш nm → предмет» (не по факту nm в items: наш SKU может
-- лежать в чужой нише → двойной счёт доли). unmatched/ambiguous хранятся явно.
CREATE TABLE IF NOT EXISTS mpstats_subject_match (
    subject_name          TEXT PRIMARY KEY,
    mpstats_subject_id    BIGINT,              -- NULL = unmatched / ambiguous
    mpstats_subject_name  TEXT NOT NULL DEFAULT '',
    match_type            TEXT NOT NULL,       -- auto | override | unmatched | ambiguous
    detail                TEXT NOT NULL DEFAULT '',
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
`

const mpstatsSubjectDailyTableSQL = `
-- Дневные агрегаты предмета (/subject/by_date, groupBy=day). upsert по
-- (subject_id, period_date) идемпотентен — самолечение дыр перепрогонами.
-- ПОТОКИ (можно суммировать по окну): sales, revenue, revenue_estimated*.
-- СНАПШОТ-на-день (НЕ суммировать): balance*, avg_price*, items*, brands*,
-- sellers*, comments, rating (аудит kb/45).
CREATE TABLE IF NOT EXISTS mpstats_subject_daily (
    subject_id                 BIGINT NOT NULL,
    period_date                DATE   NOT NULL,
    sales                      BIGINT,
    revenue                    NUMERIC(20,2),
    revenue_estimated          NUMERIC(20,2),
    revenue_estimated_before_spp NUMERIC(20,2),
    balance                    BIGINT,
    balance_price              NUMERIC(20,2),
    avg_price                  NUMERIC(12,2),
    avg_sale_price             NUMERIC(12,2),
    items                      BIGINT,
    items_with_sells           BIGINT,
    brands                     BIGINT,
    brands_with_sells          BIGINT,
    sellers                    BIGINT,
    sellers_with_sells         BIGINT,
    comments                   NUMERIC(10,4),  -- дробное среднее (33.34), НЕ счётчик
    rating                     NUMERIC(4,2),
    raw                        JSONB NOT NULL,
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_id, period_date)
);
`

const mpstatsSubjectDailyIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_mpstats_subject_daily_date
    ON mpstats_subject_daily (period_date);
`

const mpstatsSubjectItemsTableSQL = `
-- Топ-товары предмета (/subject/items, sortModel revenue desc, окно 28д).
-- nm_id = поле API «id» (nmId, матчится с public.cards); itemid = imt_id.
CREATE TABLE IF NOT EXISTS mpstats_subject_items (
    subject_id                 BIGINT NOT NULL,
    snapshot_date              DATE   NOT NULL,
    nm_id                      BIGINT NOT NULL,
    itemid                     BIGINT,
    period_start               DATE,
    period_end                 DATE,
    name                       TEXT,
    brand                      TEXT,
    seller                     TEXT,
    supplier_id                BIGINT,
    country                    TEXT,
    sku_first_date             TEXT,
    final_price                NUMERIC(12,2),
    final_price_average        NUMERIC(12,2),
    final_price_min            NUMERIC(12,2),
    final_price_max            NUMERIC(12,2),
    final_price_median         NUMERIC(12,2),
    basic_sale                 NUMERIC(6,2),
    basic_price                NUMERIC(12,2),
    promo_sale                 NUMERIC(6,2),
    client_sale                NUMERIC(6,2),
    client_price               NUMERIC(12,2),
    start_price                NUMERIC(12,2),
    wallet_price               NUMERIC(12,2),
    balance                    BIGINT,
    is_balance_capped          BOOLEAN,        -- true = оценка остатка обрезана сверху
    balance_fbs                BIGINT,         -- семантика не задокументирована (kb/45)
    days_in_stock              INTEGER,
    days_in_site               INTEGER,
    days_with_sales            INTEGER,
    sales                      BIGINT,
    revenue                    NUMERIC(20,2),
    revenue_estimated          NUMERIC(20,2),
    revenue_estimated_before_spp NUMERIC(20,2),
    spp_avg                    NUMERIC(6,2),
    lost_profit                NUMERIC(20,2),
    lost_profit_percent        NUMERIC(8,2),
    comments                   BIGINT,
    comments_for_period        BIGINT,
    rating                     NUMERIC(4,2),
    comments_valuation         NUMERIC(4,2),
    turnover_days              NUMERIC(8,2),
    turnover_once              NUMERIC(8,2),
    search_visibility          NUMERIC(12,2),
    search_position_avg        NUMERIC(8,2),
    search_words_count         BIGINT,
    category_position          BIGINT,
    category_position_avg      NUMERIC(8,2),
    commission_fbo             NUMERIC(6,2),
    commission_fbs             NUMERIC(6,2),
    is_fbs                     BOOLEAN,
    raw                        JSONB NOT NULL,
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_id, snapshot_date, nm_id)
);

COMMENT ON TABLE mpstats_subject_items IS
    'Топ-товары предмета MPStats (RAW): строки = 28д-агрегаты «на snapshot_date»; окна соседних снапшотов перекрываются — sum() по snapshot_date запрещён (ранжирование, не поток)';
`

const mpstatsSubjectItemsNmIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_mpstats_subject_items_nm
    ON mpstats_subject_items (nm_id, snapshot_date DESC);
`

// initMpStatsSchema создаёт mpstats-таблицы. Каждый DDL — отдельный Exec
// (паттерн fsa_schema.go; pgx не парсит multi-statement с выражениями).
func initMpStatsSchema(ctx context.Context, pool *pgxpool.Pool) error {
	for _, stmt := range []struct {
		name string
		sql  string
	}{
		{"mpstats_subjects", mpstatsSubjectsTableSQL},
		{"mpstats_subject_match", mpstatsSubjectMatchTableSQL},
		{"mpstats_subject_daily", mpstatsSubjectDailyTableSQL},
		{"idx_mpstats_subject_daily_date", mpstatsSubjectDailyIndexSQL},
		{"mpstats_subject_items", mpstatsSubjectItemsTableSQL},
		{"idx_mpstats_subject_items_nm", mpstatsSubjectItemsNmIndexSQL},
	} {
		if _, err := pool.Exec(ctx, stmt.sql); err != nil {
			return fmt.Errorf("%s: %w", stmt.name, err)
		}
	}
	return nil
}
