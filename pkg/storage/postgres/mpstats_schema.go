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

const mpstatsSubjectSellersTableSQL = `
-- Топ-200 продавцов предмета (/subject/sellers, sortModel revenue desc, окно
-- 28д, кап ручки: total зажат на 200, пагинация игнорируется — 1 запрос).
-- seller_id = supplier_id WB (наш — 799, АО Плэйтудэй СНГ; матч строго по ID,
-- имя/ИНН — только отображение: dup name до 7, dup inn до 13, inn бывает '').
CREATE TABLE IF NOT EXISTS mpstats_subject_sellers (
    subject_id                 BIGINT NOT NULL,
    snapshot_date              DATE   NOT NULL,
    seller_id                  BIGINT NOT NULL,
    position                   INTEGER,        -- ранг по revenue за окно среди ТОП-200
    name                       TEXT,
    inn                        TEXT,           -- '' = нет данных; НЕ уникален (до 13 кабинетов)
    items                      BIGINT,         -- скоуп ниши, снапшот
    items_with_sells           BIGINT,
    items_with_sells_percent   NUMERIC(8,2),
    brands                     BIGINT,         -- скоуп ниши, снапшот
    brands_with_sells          BIGINT,
    brands_with_sells_percent  NUMERIC(8,2),
    sales                      BIGINT,         -- агрегаты окна 28д
    sales_estimated            BIGINT,
    revenue                    NUMERIC(20,2),
    revenue_estimated          NUMERIC(20,2),
    revenue_estimated_before_spp NUMERIC(20,2),
    sales_per_items_average          NUMERIC(10,4),
    sales_per_items_with_sells_average NUMERIC(10,4),
    revenue_per_items_average        NUMERIC(14,2),
    revenue_per_items_with_sells_average NUMERIC(14,2),
    balance                    BIGINT,         -- снапшот остатков В НИШЕ
    balance_price              NUMERIC(20,2),
    avg_price                  NUMERIC(12,2),  -- база (окно/снапшот) не проверена (kb/46)
    rating                     NUMERIC(4,2),   -- 0 = нет данных; агрегат по нише
    comments                   NUMERIC(10,4),  -- дробное среднее, НЕ счётчик
    raw                        JSONB NOT NULL, -- graph_* продавца (4×28 точек) — только здесь
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_id, snapshot_date, seller_id)
);

COMMENT ON TABLE mpstats_subject_sellers IS
    'Рейтинг продавцов предмета MPStats (RAW, /subject/sellers): строки = 28д-агрегаты «на snapshot_date» в пределах предмета (path); sum() по snapshot_date и суммирование одного продавца по нескольким предметам ЗАПРЕЩЕНЫ (окна перекрываются, товар может считаться в нескольких нишах); ВСЕ метрики строки — скоуп ниши (balance/balance_price/items*/brands* — снапшот В НИШЕ, не глобальный: у 799 в один день 5314 vs 31436 в разных предметах; rating/comments — агрегаты по товарам ниши). position — ранг по revenue за окно среди ТОП-200 (кап ручки); отсутствие строки = вне топ-200, фактический ранг не хранится и не выдумывается. «Доля рынка продавца» = seller.revenue / mpstats_subject_daily.revenue ТОГО ЖЕ окна (сумма по period_date); делить на сумму топ-200 запрещено; контроль покрытия — sum(revenue топ-200) / daily.revenue. Численность продавцов предмета — mpstats_subject_daily.sellers. summary ручки (тоталы ниши) не хранится — дубль by_date (аудит kb/46)';
`

const mpstatsSubjectKeywordsTableSQL = `
-- Поисковые запросы предмета (/subject/keywords). Храним топ-N по count
-- (top_keywords, default 1000) среди ≤5000 выданных ручкой; words-блок
-- (производная морфологическая кластеризация, ~75% объёма ответа) не храним.
CREATE TABLE IF NOT EXISTS mpstats_subject_keywords (
    subject_id        BIGINT NOT NULL,
    snapshot_date     DATE   NOT NULL,
    keyword           TEXT   NOT NULL,
    query_cluster     TEXT,            -- группировка MPStats, не наша
    count             BIGINT,          -- частотность: внутренний индекс MPStats
    wb_count          BIGINT,          -- частотность «на WB» — ДРУГАЯ шкала
    items_count       INTEGER,         -- единственное поле окна вызова (зависит от d1)
    opencard          BIGINT,
    addtocard         BIGINT,
    opentocart        BIGINT,
    itemwithorder     BIGINT,
    conversion        INTEGER,         -- 0..100, самостоятельная метрика
    subjectwithorder  INTEGER,         -- неаддитивен (MAX-агрегация в words[])
    period_start      DATE,            -- параметр вызова d1, НЕ окно метрик
    period_end        DATE,            -- параметр вызова d2 (= snapshot_date)
    raw               JSONB NOT NULL,  -- объект queries[i]
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_id, snapshot_date, keyword)
);

COMMENT ON TABLE mpstats_subject_keywords IS
    'Поисковые запросы предмета MPStats (RAW, /subject/keywords, снапшоты на snapshot_date=d2 вызова): count — частотность запроса по внутреннему индексу MPStats (методика не документирована); wb_count — частотность запроса на стороне WB («частотность на WB», mcp-tools.md:78; единица/методика WB не документированы); шкалы несопоставимы напрямую (wb_count>count у ~84% строк, медиана отношения ×5,4, p90 ×27), нули независимы (count=0 у 693/5000, wb_count=0 у 759/5000); воронка коварьирует с wb_count, с count — нет. Все метрики, кроме items_count, — внутреннее окно MPStats на snapshot_date (=d2 вызова); period_start/period_end — параметры вызова (d1/d2): на count/wb_count/воронку/conversion НЕ влияют, от d1 (окна вызова) зависит только items_count (товары, показывавшиеся по запросу за окно вызова: 1965@28д vs 765@7д). conversion — самостоятельная метрика 0..100; round(itemwithorder/addtocard×100) — приближение (0 нарушений на свежих снапшотах, 11/5000 в снапшоте месячной давности) — при аналитике использовать сохранённое значение, формулой не заменять. subjectwithorder неаддитивен (в words[] агрегируется MAX''ом) — sum() по строкам бессмыслен; эмпирически ≤ itemwithorder всегда; гипотеза «число различных предметов с заказами по запросу» не подтверждена документацией. sum() любых колонок по snapshot_date ЗАПРЕЩЁН (снапшоты, не поток); динамика = серия снапшотов по дням. Выдача ручки: кап 5000 queries, total не возвращается, порядок не частотный (блоки кластеров повторяются); храним топ-N по count (конфиг top_keywords, default 1000 ≈ 87–89% Σcount ниши; 2000 ≈ 95–96%) среди ≤5000 выданных — полный состав ниши ниже порога НЕ гарантируется. query_cluster — группировка MPStats, не наша (аудит kb/47)';
`

const mpstatsSubjectKeywordsKwIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_mpstats_subject_keywords_kw
    ON mpstats_subject_keywords (keyword);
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
		{"mpstats_subject_sellers", mpstatsSubjectSellersTableSQL},
		{"mpstats_subject_keywords", mpstatsSubjectKeywordsTableSQL},
		{"idx_mpstats_subject_keywords_kw", mpstatsSubjectKeywordsKwIndexSQL},
	} {
		if _, err := pool.Exec(ctx, stmt.sql); err != nil {
			return fmt.Errorf("%s: %w", stmt.name, err)
		}
	}
	return grantMpStatsReadonly(ctx, pool)
}

// grantMpStatsReadonly выдаёт read-only доступ к mpstats-таблицам, открытым
// MCP-каналу сразу (планы P2/P3: sellers и keywords — GRANT SELECT mcp_ro).
// Роли — те же, что для analytical (env ANALYTICAL_RO_ROLES, default mcp_ro;
// пустое значение = гранты off; отсутствующие в pg_roles пропускаются).
// USAGE на public уже есть у роли PUBLIC — хватает GRANT SELECT.
func grantMpStatsReadonly(ctx context.Context, pool *pgxpool.Pool) error {
	for _, role := range analyticalRORoles() {
		var exists bool
		if err := pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, role).
			Scan(&exists); err != nil {
			return fmt.Errorf("check role %s: %w", role, err)
		}
		if !exists {
			continue
		}
		for _, table := range []string{"mpstats_subject_sellers", "mpstats_subject_keywords"} {
			if _, err := pool.Exec(ctx,
				fmt.Sprintf(`GRANT SELECT ON TABLE public.%s TO %s`, table, quoteIdent(role))); err != nil {
				return fmt.Errorf("grant %s to %s: %w", table, role, err)
			}
		}
	}
	return nil
}
