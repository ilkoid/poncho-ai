package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Ozon-ветка MPStats (этапы O1–O3, 09.12): таблицы в отдельной Ozon-БД
// (ozon_data_test / ozon_data_prod), схема слоя raw — канон poncho-oz
// docs/db-layers.md: «слой = PG-схема, домен = префикс таблицы». Префикс
// ozon_ (домен Ozon) + mpstats (источник) + сущность.
//
// ensureOzonSchemas создаёт схемы слоёв идемпотентно (как ensureSchemas в
// poncho-oz/pkg/storage/postgres/layers.go): разметка слоёв видна с первого
// дня. Каждый DDL — отдельный Exec (pgx в extended protocol выполняет только
// первый statement многооператорной строки).
const (
	ozonSchemaRaw       = "raw"
	ozonSchemaAnalytics = "analytics"
	ozonSchemaRecs      = "recs"
	ozonSchemaCfg       = "cfg"
	ozonSchemaOps       = "ops"
)

var ozonLayerSchemas = []string{ozonSchemaRaw, ozonSchemaAnalytics, ozonSchemaRecs, ozonSchemaCfg, ozonSchemaOps}

func ensureOzonSchemas(ctx context.Context, pool *pgxpool.Pool) error {
	for _, s := range ozonLayerSchemas {
		if _, err := pool.Exec(ctx, fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", s)); err != nil {
			return fmt.Errorf("create schema %s: %w", s, err)
		}
	}
	return nil
}

// ozonMpStatsNichesTableSQL — справочник ниш Ozon (POST /niche/list).
// Снимок «последний срез» на snapshot_date; raw — исходный JSON строки.
const ozonMpStatsNichesTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_niches (
    niche_id                         BIGINT PRIMARY KEY,
    category                         TEXT NOT NULL DEFAULT '',
    first_date                       TEXT,
    items                            BIGINT,
    items_new                        BIGINT,
    items_with_count                 BIGINT,
    items_with_count_percent         NUMERIC(8,2),
    items_with_sells                 BIGINT,
    items_with_sells_percent         NUMERIC(8,2),
    items_with_sells_percent_count   NUMERIC(8,2),
    brands                           BIGINT,
    brands_with_sells                BIGINT,
    brands_with_sells_percent        NUMERIC(8,2),
    sellers                          BIGINT,
    sellers_with_sells               BIGINT,
    sellers_with_sells_percent       NUMERIC(8,2),
    sales                            BIGINT,
    sales_estimated                  BIGINT,
    revenue                          NUMERIC(20,2),
    revenue_estimated                NUMERIC(20,2),
    min_price_final                  NUMERIC(14,2),
    max_price_final                  NUMERIC(14,2),
    avg_price_final                  NUMERIC(14,2),
    median_price_final               NUMERIC(14,2),
    min_price_final_with_sells       NUMERIC(14,2),
    max_price_final_with_sells       NUMERIC(14,2),
    avg_price_final_with_sells       NUMERIC(14,2),
    median_price_final_with_sells    NUMERIC(14,2),
    avg_rating                       NUMERIC(5,2),
    avg_rating_with_sells            NUMERIC(5,2),
    count_sum                        BIGINT,
    turnover_in_days                 NUMERIC(12,2),
    revenue_potential                NUMERIC(20,2),
    lost_profit                      NUMERIC(20,2),
    lost_profit_percent              NUMERIC(8,2),
    frozen_stocks                    BIGINT,
    frozen_stocks_cost               NUMERIC(20,2),
    frozen_stocks_percent            NUMERIC(8,2),
    seasonality_level                BIGINT,
    favorite                         BOOLEAN NOT NULL DEFAULT FALSE,
    snapshot_date                    DATE NOT NULL,
    raw                              JSONB NOT NULL,
    updated_at                       TIMESTAMPTZ NOT NULL DEFAULT now()
);
`

const ozonMpStatsNichesIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_niches_snapshot ON raw.ozon_mpstats_niches (snapshot_date);
`

// ozonMpStatsNicheSubjectsTableSQL — мост ниша Ozon → WB-предмет
// (GET /niche/{id} → wb_subjects). subject_id — общий ключ с
// public.cards.subject_id в WB-базе; кросс-БД join не делаем.
const ozonMpStatsNicheSubjectsTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_niche_subjects (
    niche_id        BIGINT NOT NULL,
    subject_id      BIGINT NOT NULL,
    subject_group   TEXT NOT NULL DEFAULT '',
    subject_name    TEXT NOT NULL DEFAULT '',
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (niche_id, subject_id)
);
`

// ozonMpStatsNicheDailyTableSQL — агрегаты ниши за период (POST /niche/by_date).
// period_date — НАЧАЛО периода (для group_by=week — понедельник; live:
// 11-09, 11-16, …, 12-07), НЕ конец. Первый/последний периоды окна частичные —
// sum() по строкам ≠ ровно сумма за окно; точное окно — group_by=day или
// клиппинг периодов. upsert по (niche_id, period_date) идемпотентен. ПОТОКИ
// (можно суммировать по окну): sales, revenue, revenue_estimated,
// sales_estimated. СНАПШОТ-НА-ПЕРИОД (НЕ суммировать): balance*, avg_price,
// items*, brands*, sellers*, comments, rating, avg_sale_price.
const ozonMpStatsNicheDailyTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_niche_daily (
    niche_id            BIGINT NOT NULL,
    period_date         DATE   NOT NULL,
    balance             BIGINT,
    balance_price       NUMERIC(20,2),
    avg_price           NUMERIC(14,2),
    items               BIGINT,
    items_with_sells    BIGINT,
    brands              BIGINT,
    brands_with_sells   BIGINT,
    sellers             BIGINT,
    sellers_with_sells  BIGINT,
    sales               BIGINT,
    sales_estimated     BIGINT,
    revenue             NUMERIC(20,2),
    revenue_estimated   NUMERIC(20,2),
    comments            NUMERIC(14,2),
    rating              NUMERIC(5,2),
    avg_sale_price      NUMERIC(14,2),
    raw                 JSONB NOT NULL,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (niche_id, period_date)
);
`

const ozonMpStatsNicheDailyIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_niche_daily_date ON raw.ozon_mpstats_niche_daily (period_date);
`

// ozonMpStatsNicheItemsTableSQL — топ-товаров ниши (POST /niche/items) на
// snapshot_date. Окна соседних снапшотов перекрываются — sum() по
// snapshot_date запрещён. Графовые массивы (graph, price_graph, ...) и
// url/thumb целиком в raw.
const ozonMpStatsNicheItemsTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_niche_items (
    niche_id               BIGINT NOT NULL,
    snapshot_date          DATE   NOT NULL,
    nm_id                  BIGINT NOT NULL,
    name                   TEXT NOT NULL DEFAULT '',
    brand                  TEXT NOT NULL DEFAULT '',
    seller                 TEXT NOT NULL DEFAULT '',
    seller_id              BIGINT,
    category               TEXT NOT NULL DEFAULT '',
    category_position      BIGINT,
    categories_count       BIGINT,
    final_price            NUMERIC(14,2),
    final_price_average    NUMERIC(14,2),
    final_price_min        NUMERIC(14,2),
    final_price_max        NUMERIC(14,2),
    final_price_median     NUMERIC(14,2),
    start_price            NUMERIC(14,2),
    ozon_card_price        NUMERIC(14,2),
    balance                BIGINT,
    balance_fbs            BIGINT,
    days_in_stock          BIGINT,
    days_in_site           BIGINT,
    sales                  BIGINT,
    sales_estimated        BIGINT,
    sales_per_day_average  NUMERIC(14,2),
    sales_per_comments     NUMERIC(14,2),
    revenue                NUMERIC(20,2),
    revenue_estimated      NUMERIC(20,2),
    days_with_sales        BIGINT,
    average_if_in_stock    NUMERIC(14,2),
    revenue_potential      NUMERIC(20,2),
    revenue_average        NUMERIC(20,2),
    lost_profit            NUMERIC(20,2),
    lost_profit_percent    NUMERIC(8,2),
    percent_from_revenue   NUMERIC(8,2),
    model_id               BIGINT,
    model_revenue          NUMERIC(20,2),
    model_revenue_percent  NUMERIC(8,2),
    comments               BIGINT,
    comments_for_period    BIGINT,
    rating                 NUMERIC(5,2),
    is_fbs                 BIGINT,
    sku_first_date         TEXT,
    picscount              BIGINT,
    hasvideo               BIGINT,
    turnover_days          NUMERIC(14,2),
    turnover_once          NUMERIC(14,2),
    frozen_stocks          BIGINT,
    frozen_stocks_cost     NUMERIC(20,2),
    frozen_stocks_percent  NUMERIC(8,2),
    warehouses_count       BIGINT,
    name_length            BIGINT,
    raw                    JSONB NOT NULL,
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (niche_id, snapshot_date, nm_id)
);
`

const ozonMpStatsNicheItemsNmIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_niche_items_nm ON raw.ozon_mpstats_niche_items (nm_id);
`

// ozonMpStatsNicheSellersTableSQL — топ-200 продавцов ниши (POST
// /niche/sellers) на snapshot_date. seller_id=0 валиден («Озон»). Графовые
// массивы (graph, graph_sales_estimated, graph_revenue,
// graph_revenue_estimated) — только в raw. COMMENT фиксирует инварианты
// (окно 28д, запрет sum() по snapshot_date, недельная доля — прокси).
const ozonMpStatsNicheSellersTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_niche_sellers (
    niche_id                            BIGINT NOT NULL,
    snapshot_date                       DATE   NOT NULL,
    seller_id                           BIGINT NOT NULL,
    position                            INTEGER,
    name                                TEXT NOT NULL DEFAULT '',
    ogrn                                TEXT NOT NULL DEFAULT '',
    items                               BIGINT,
    items_with_sells                    BIGINT,
    items_with_sells_percent            NUMERIC(8,2),
    brands                              BIGINT,
    brands_with_sells                   BIGINT,
    brands_with_sells_percent           NUMERIC(8,2),
    sales                               BIGINT,
    sales_estimated                     BIGINT,
    revenue                             NUMERIC(20,2),
    revenue_estimated                   NUMERIC(20,2),
    sales_per_items_average             NUMERIC(14,2),
    sales_per_items_with_sells_average  NUMERIC(14,2),
    revenue_per_items_average           NUMERIC(14,2),
    revenue_per_items_with_sells_average NUMERIC(14,2),
    balance                             BIGINT,
    balance_price                       NUMERIC(20,2),
    avg_price                           NUMERIC(14,2),
    rating                              NUMERIC(10,2),
    comments                            NUMERIC(14,2),
    raw                                 JSONB NOT NULL,
    updated_at                          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (niche_id, snapshot_date, seller_id)
);

COMMENT ON TABLE raw.ozon_mpstats_niche_sellers IS
    'Топ-200 продавцов ниши Ozon MPStats (RAW, /niche/sellers): строки = 28д-агрегаты «на snapshot_date» в пределах ниши (path); sum() по snapshot_date и суммирование одного продавца по нескольким нишам ЗАПРЕЩЕНЫ (окна перекрываются). window_days зафиксирован: смена window_days и повторный прогон на ту же snapshot_date перезапишут строки метриками ДРУГОГО окна (PK окно не содержит; журнал сохранит оба window_d1/d2) — менять только с новой датой снапшота или миграцией. seller_id=0 ВАЛИДЕН — собственный продавец Ozon «Озон» (live position=17, revenue=105 969 244; id=0 встречается и в niche_items: 4 и 21 строка у ниш 7530/7545), НЕ отбрасывать. ВСЕ метрики строки — скоуп НИШИ: items*/brands*/balance* — снапшот на d2 (по контракту ручки/WB-прецеденту; одной пробой не проверяется — гипотеза), sales*/revenue* — потоки за окно [snapshot_date−27, snapshot_date] (window_days=28 фиксирован конфигом; точные даты прогона — raw.ozon_mpstats_runs.window_d1/window_d2). position — ранг по revenue за окно среди ТОП-200; кап ручки: live при endRow=500 вернула ровно 200 строк, полей total/пагинации в конверте НЕТ — отсутствие строки ≠ доля 0, фактический ранг вне топа не хранится и не выдумывается. ДОЛЯ ПРОДАВЦА ТОЧНО ИЗ O1-ДАННЫХ НЕ СЧИТАЕТСЯ: by_date пишется с group_by=week (period_date — начало недели), и сумма недель, начинающихся в окне (period_date BETWEEN snapshot_date-27 AND snapshot_date), покрывает 11-16…12-13 — ДРУГОЕ 28-дневное окно (сдвиг 5 дней), а не окно числителя 11-11…12-08; на недельных данных это ГРУБЫЙ ПРОКСИ, точный знаменатель требует дневной гранулярности by_date (отдельное решение O1.1) — до тех пор долю не публиковать как точную. Делить на summary/топ-200 запрещено: summary ≡ сумме выдачи топ-200 до единицы (пробы 09.12: 1 089 895 / 267 912 / 8 011 917 298 / 1 476 721 137 по 4 метрикам) — агрегат топа, НЕ вся ниша. Полноту выдачи проверить нельзя (total нет) — контроль численности только через niche_daily.sellers. graph*/graph_sales_estimated/graph_revenue/graph_revenue_estimated (4 массива дневной динамики, сумма = sales*/revenue* с ratio 1.0) — ТОЛЬКО в raw. ogrn: 13 цифр (ЮЛ) / 15 (ИП), пустая строка = нет данных (live 16/200), НЕ уникален; seller_id — id продавца Ozon, НЕ supplier_id WB (кросс-маркет матча продавцов нет; связка рынков только niche_subjects). rating (live 0..5; в примере спеки 485.27) и comments (дробное среднее, НЕ счётчик) спекой не описаны — семантика трактуется по WB-прецеденту, гипотеза';
`

const ozonMpStatsNicheSellersSellerIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_niche_sellers_seller
    ON raw.ozon_mpstats_niche_sellers (seller_id);
`

// ozonMpStatsNicheKeywordsTableSQL — поисковые запросы ниши (POST
// /niche/keywords) на snapshot_date: храним топ-N по count (top_keywords,
// дефолт 1000) среди ≤5000 выданных ручкой; words[] (производная морфология,
// 78% объёма ответа) не декодируется и не хранится. COMMENT фиксирует
// инварианты: окна метрик, запрет sum(), канонический efficiency, потеря
// морфологии, snapshot replace той же даты, дрейф live↔спека.
const ozonMpStatsNicheKeywordsTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_niche_keywords (
    niche_id      BIGINT NOT NULL,
    snapshot_date DATE   NOT NULL,
    word          TEXT   NOT NULL,
    count         BIGINT,
    wb_count      BIGINT,
    items_count   INTEGER,
    efficiency    NUMERIC(14,2),
    period_start  DATE   NOT NULL,
    period_end    DATE   NOT NULL,
    raw           JSONB  NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (niche_id, snapshot_date, word)
);

COMMENT ON TABLE raw.ozon_mpstats_niche_keywords IS
    'Поисковые запросы ниши Ozon MPStats (RAW, /niche/keywords, снапшот на snapshot_date=d2 вызова): зерно (niche_id, snapshot_date, word). Ручка отдаёт ДО 5000 queries (live-наблюдение: ровно 5000 на больших нишах; в спеке кап/пагинация не описаны, total не возвращается), порядок count desc; храним только топ-top_keywords (дефолт 1000) — ОТСУТСТВИЕ фразы ≠ 0: она ниже среза top_keywords либо отсечена капом 5000, полный состав ниши не гарантируется. Снапшот ТОЙ ЖЕ даты заменяется целиком атомарно (DELETE+INSERT в одной транзакции): набор строк = ровно текущий ответ, строки, выпавшие из топа, НЕ накапливаются; снапшоты ДРУГИХ дат append-only и не удаляются; пустой (или целиком пустой по word) ответ снапшот НЕ затирает. sum() по snapshot_date и суммирование одной фразы по нескольким нишам ЗАПРЕЩЕНЫ (снапшоты, шкалы и метрики привязаны к нише). count — частотность запроса в нише (методика провайдера не документирована), wb_count — частотность «на WB», ДРУГАЯ шкала; count и wb_count — внутреннее окно MPStats на snapshot_date (d2), d1 на них НЕ влияет (по отчёту разведки: 4249/4260 общих слов сохранили count при 28д→7д); wb_count=0 валиден (~10%: 501/5000) и хранится как 0, не NULL. items_count — товаров ниши, показывавшихся по фразе ЗА ОКНО ВЫЗОВА [period_start, period_end]; зависит от ниши и от d1 (по отчёту разведки: 28д→7д изменил items_count у 4865/5000, медиана отношения 0.72). efficiency = count/items_count — метрика ТОГО ЖЕ окна вызова; хранится КАНОНИЧЕСКОЕ значение из ответа, НЕ пересчитывать round() локально: API округляет не HALF_UP (53/5000 расходятся с round(count/items_count,2) на 0.01: шуба count=53305/items=8 → API 6663.12, HALF_UP 6663.13; с НЕокруглённым count/items_count расхождение ≤0.005 у 5000/5000); NUMERIC(14,2) хранит ответ без потерь; при аналитике деление гардить (items_count=0 в пробе не встречался). period_start/period_end — параметры вызова d1/d2, т.е. окно числителя items_count/efficiency; окно count/wb_count — внутреннее окно MPStats на d2. window_days зафиксирован 28: смена окна переопределяет items_count/efficiency и состав топа, а replace перезапишет снапшот той же даты — менять только с новой датой снапшота или миграцией. words[] (леммы и формы, 78% декодированного объёма ответа) НЕ хранится — потеря морфологии осознанна и из БД не восстанавливается. Покрытие среза: топ-1000 = 75.31% Σcount ВОЗВРАЩЁННЫХ 5000 (НЕ всей ниши!), топ-2000 = 85.91% (проба 09.12, ниша 7530); ниже WB (87–89%), т.к. ниша шире предмета — не выдавать за покрытие ниши. Дрейф live↔спека: в примере /niche/keywords (analytics-oz.yaml) есть query_cluster и нет efficiency; live отдаёт efficiency 5000/5000 и не отдаёт query_cluster (efficiency документирован только у /niche/summary/keywords); источник истины — live.';
`

const ozonMpStatsNicheKeywordsWordIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_niche_keywords_word
    ON raw.ozon_mpstats_niche_keywords (word);
`

// ozonMpStatsRunsTableSQL — журнал прогонов (машинно-проверяемая полнота среза).
const ozonMpStatsRunsTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_runs (
    id               BIGSERIAL PRIMARY KEY,
    started_at       TIMESTAMPTZ NOT NULL,
    finished_at      TIMESTAMPTZ NOT NULL,
    snapshot_date    DATE,
    window_d1        DATE,
    window_d2        DATE,
    phase_set        TEXT NOT NULL DEFAULT '',
    phases_disabled  TEXT[] NOT NULL DEFAULT '{}',
    niches_loaded    BIGINT NOT NULL DEFAULT 0,
    niches_fresh     BOOLEAN NOT NULL DEFAULT FALSE,
    niches_total     BIGINT NOT NULL DEFAULT 0,
    focused_niches   BIGINT NOT NULL DEFAULT 0,
    bridge_rows      BIGINT NOT NULL DEFAULT 0,
    daily_rows       BIGINT NOT NULL DEFAULT 0,
    item_rows        BIGINT NOT NULL DEFAULT 0,
    seller_rows      BIGINT NOT NULL DEFAULT 0,
    errors           BIGINT NOT NULL DEFAULT 0,
    status           TEXT NOT NULL DEFAULT 'ok',  -- ok | errors | failed: errors = прогон дошёл, были ошибки ниш; failed = прерван
    error            TEXT NOT NULL DEFAULT ''
);
`

// ozonRunsAddSellerRowsSQL — идемпотентная миграция журнала: CREATE TABLE
// IF NOT EXISTS колонку в уже созданную таблицу не добавит. Один statement —
// отдельный Exec (канон «каждый DDL отдельным Exec»).
const ozonRunsAddSellerRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS seller_rows BIGINT NOT NULL DEFAULT 0;
`

// ozonRunsAddKeywordRowsSQL — идемпотентная миграция журнала (O3). DEFAULT 0
// сохраняет совместимость: старый бинарь (18-колоночный INSERT) продолжает
// работать — свойство отката.
const ozonRunsAddKeywordRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS keyword_rows BIGINT NOT NULL DEFAULT 0;
`

// initMpStatsOzonSchema создаёт Ozon-таблицы. Каждый DDL — отдельный Exec.
func initMpStatsOzonSchema(ctx context.Context, pool *pgxpool.Pool) error {
	if err := ensureOzonSchemas(ctx, pool); err != nil {
		return err
	}
	for _, stmt := range []struct {
		name string
		sql  string
	}{
		{"ozon_mpstats_niches", ozonMpStatsNichesTableSQL},
		{"idx_ozon_mpstats_niches_snapshot", ozonMpStatsNichesIndexSQL},
		{"ozon_mpstats_niche_subjects", ozonMpStatsNicheSubjectsTableSQL},
		{"ozon_mpstats_niche_daily", ozonMpStatsNicheDailyTableSQL},
		{"idx_ozon_mpstats_niche_daily_date", ozonMpStatsNicheDailyIndexSQL},
		{"ozon_mpstats_niche_items", ozonMpStatsNicheItemsTableSQL},
		{"idx_ozon_mpstats_niche_items_nm", ozonMpStatsNicheItemsNmIndexSQL},
		{"ozon_mpstats_niche_sellers", ozonMpStatsNicheSellersTableSQL},
		{"idx_ozon_mpstats_niche_sellers_seller", ozonMpStatsNicheSellersSellerIndexSQL},
		{"ozon_mpstats_niche_keywords", ozonMpStatsNicheKeywordsTableSQL},
		{"idx_ozon_mpstats_niche_keywords_word", ozonMpStatsNicheKeywordsWordIndexSQL},
		{"ozon_mpstats_runs", ozonMpStatsRunsTableSQL},
		{"ozon_mpstats_runs_seller_rows", ozonRunsAddSellerRowsSQL},
		{"ozon_mpstats_runs_keyword_rows", ozonRunsAddKeywordRowsSQL},
	} {
		if _, err := pool.Exec(ctx, stmt.sql); err != nil {
			return fmt.Errorf("%s: %w", stmt.name, err)
		}
	}
	if err := migrateOzonNicheItemsDecimalFields(ctx, pool); err != nil {
		return err
	}
	return grantOzonMpStatsReadonly(ctx, pool)
}

// ozonNicheItemsDecimalCols — поля /niche/items, дробные в API (спека:
// average_if_in_stock 131.97, turnover_days 20.3, turnover_once 1.88).
// Ранний DDL объявлял их BIGINT — у 57–65% строк терялась дробная часть.
var ozonNicheItemsDecimalCols = []string{"average_if_in_stock", "turnover_days", "turnover_once"}

// migrateOzonNicheItemsDecimalFields приводит колонки к NUMERIC(14,2), если в
// уже созданной БД они остались BIGINT (создание таблицы IF NOT EXISTS тип
// существующей колонки не меняет). Идемпотентно: повторный запуск видит
// data_type=numeric и ничего не делает. Каждый ALTER — отдельным Exec (канон:
// pgx в extended protocol исполняет только первый statement строки).
func migrateOzonNicheItemsDecimalFields(ctx context.Context, pool *pgxpool.Pool) error {
	const table = "ozon_mpstats_niche_items"
	for _, col := range ozonNicheItemsDecimalCols {
		var dataType string
		err := pool.QueryRow(ctx, `
SELECT data_type FROM information_schema.columns
WHERE table_schema = $1 AND table_name = $2 AND column_name = $3`,
			ozonSchemaRaw, table, col).Scan(&dataType)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // таблицы/колонки нет — CREATE TABLE выше создал её с новым типом
		}
		if err != nil {
			return fmt.Errorf("inspect %s.%s: %w", table, col, err)
		}
		if dataType != "bigint" {
			continue
		}
		if _, err := pool.Exec(ctx, fmt.Sprintf(
			`ALTER TABLE raw.%s ALTER COLUMN %s TYPE NUMERIC(14,2)`, table, col)); err != nil {
			return fmt.Errorf("migrate %s.%s to NUMERIC(14,2): %w", table, col, err)
		}
	}
	return nil
}

// grantOzonMpStatsReadonly выдаёт SELECT на Ozon-таблицы read-only ролям из
// env ANALYTICAL_RO_ROLES (default mcp_ro; пустое = гранты off; отсутствующие
// в pg_roles пропускаются). USAGE на схему raw выдаём явно — в Ozon-БД
// PUBLIC-дефолта на новые схемы не гарантируем.
func grantOzonMpStatsReadonly(ctx context.Context, pool *pgxpool.Pool) error {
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
		if _, err := pool.Exec(ctx,
			fmt.Sprintf(`GRANT USAGE ON SCHEMA raw TO %s`, quoteIdent(role))); err != nil {
			return fmt.Errorf("grant usage on raw to %s: %w", role, err)
		}
		for _, table := range []string{
			"ozon_mpstats_niches",
			"ozon_mpstats_niche_subjects",
			"ozon_mpstats_niche_daily",
			"ozon_mpstats_niche_items",
			"ozon_mpstats_niche_sellers",
			"ozon_mpstats_niche_keywords",
			"ozon_mpstats_runs",
		} {
			if _, err := pool.Exec(ctx,
				fmt.Sprintf(`GRANT SELECT ON TABLE raw.%s TO %s`, table, quoteIdent(role))); err != nil {
				return fmt.Errorf("grant %s to %s: %w", table, role, err)
			}
		}
	}
	return nil
}
