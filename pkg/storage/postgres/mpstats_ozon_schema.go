package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Ozon-ветка MPStats (этапы O1–O4, 09–10.12): таблицы в отдельной Ozon-БД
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

// ============================================================================
// Категорийный контур O4 (этапы C1–C3): справочник категорий, мост
// категория→ниши, недельные бакеты категории и топ-200 продавцов категории.
// ============================================================================

// ozonMpStatsCategoriesTableSQL — справочник категорий Ozon (/category/list).
// Снимок «последний срез» (TTL-upsert): числового id нет, ключ — путь;
// переименование = новая строка, старый путь остаётся «мёртвым» на старом
// snapshot_date. COMMENT фиксирует: плоский список, внутреннее окно метрик,
// несравнимость revenue с by_date/niches.
const ozonMpStatsCategoriesTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_categories (
    category_path     TEXT PRIMARY KEY,          -- единственный ключ: числового id нет
    revenue           NUMERIC(20,2),
    revenue_previous  NUMERIC(20,2),
    sales             BIGINT,
    sales_previous    BIGINT,
    items             BIGINT,
    items_previous    BIGINT,
    items_with_sales  BIGINT,
    brands            BIGINT,
    sellers           BIGINT,
    snapshot_date     DATE NOT NULL,             -- d2 прогона; мёртвые пути = старый snapshot_date
    raw               JSONB NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

COMMENT ON TABLE raw.ozon_mpstats_categories IS
    'Справочник категорий Ozon MPStats (RAW, /category/list, снимок «последний срез» + TTL): 6303 уникальных пути (проба 10.12), плоский список, 10 полей, сортировка revenue desc. НЕ дерево и не полная вселенная категорий: /category/list не гарантирует наличие всех путей моста/фокуса (отсутствие пути в списке ≠ несуществующая категория; Downloader не отбрасывает такие пути). Числового id НЕТ: category_path — единственный ключ; переименование = новая строка, старый путь остаётся «мёртвым» с прежним snapshot_date — выборки словаря/фокуса/счётчиков только по MAX(snapshot_date). Метрики — внутреннее окно MPStats на дату вызова (d1/d2 ручка не принимает; date/currency намеренно не передаём); revenue_previous — предыдущее окно. ВАЖНО: revenue справочника НЕ сходится с /category/by_date и /category/niches (×2.0–2.6 — другое внутреннее окно, проба 10.12) — знаменателем долей брать нельзя: знаменатель — Σrevenue моста raw.ozon_mpstats_niche_categories того же (category_path, snapshot_date). Промо-веток в списке нет.';
`

const ozonMpStatsCategoriesSnapshotIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_categories_snapshot
    ON raw.ozon_mpstats_categories (snapshot_date);
`

// ozonMpStatsNicheCategoriesTableSQL — мост «категория → её ниши»
// (/category/niches), история срезов по snapshot_date. COMMENT фиксирует
// contribution-семантику и запрет sum() по niche_id между категориями.
const ozonMpStatsNicheCategoriesTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_niche_categories (
    category_path                   TEXT   NOT NULL,   -- входной path (нормализованный)
    snapshot_date                   DATE   NOT NULL,   -- = d2
    niche_id                        BIGINT NOT NULL,   -- id ниши Ozon (ответ id)
    rank                            INTEGER,           -- наша сортировка revenue desc (1 = лидер)
    period_start                    DATE,              -- d1 вызова (окно метрик)
    period_end                      DATE,              -- d2 вызова
    name                            TEXT NOT NULL DEFAULT '',
    revenue_percent                 NUMERIC(8,2),      -- вклад ниши в выручку категории, %
    sales                           BIGINT,
    sales_estimated                 BIGINT,
    balance                         BIGINT,
    revenue                         NUMERIC(20,2),
    revenue_estimated               NUMERIC(20,2),
    revenue_potential               NUMERIC(20,2),
    revenue_per_items_average       NUMERIC(14,2),
    revenue_per_items_with_sells_average NUMERIC(14,2),
    lost_profit                     NUMERIC(20,2),
    lost_profit_percent             NUMERIC(8,2),
    items                           BIGINT,
    items_with_sells                BIGINT,
    items_with_sells_percent        NUMERIC(8,2),
    items_with_count                BIGINT,
    items_with_count_percent        NUMERIC(8,2),
    live_items                      BIGINT,
    sellers                         BIGINT,
    sellers_with_sells              BIGINT,
    sellers_with_sells_percent      NUMERIC(8,2),
    brands                          BIGINT,
    brands_with_sells               BIGINT,
    brands_with_sells_percent       NUMERIC(8,2),
    sales_per_items_average         NUMERIC(14,4),
    sales_per_items_with_sells_average NUMERIC(14,4),
    avg_price                       NUMERIC(14,2),
    avg_price_with_sells            NUMERIC(14,2),     -- nullable в API
    min_price                       NUMERIC(14,2),
    min_price_with_sells            NUMERIC(14,2),
    max_price                       NUMERIC(14,2),
    max_price_with_sells            NUMERIC(14,2),
    median_price                    NUMERIC(14,2),
    median_price_with_sells         NUMERIC(14,2),     -- nullable в API
    rating                          NUMERIC(10,2),     -- nullable; в примере спеки 464.8
    rating_with_sells               NUMERIC(10,2),     -- nullable
    comments                        NUMERIC(14,2),     -- nullable; дробное среднее, НЕ счётчик
    turnover_in_days                NUMERIC(12,2),
    raw                             JSONB NOT NULL,
    updated_at                      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (category_path, snapshot_date, niche_id)
);

COMMENT ON TABLE raw.ozon_mpstats_niche_categories IS
    'Мост «категория → её ниши» (RAW, /category/niches, история срезов по snapshot_date=d2): ручка возвращает ПОЛНЫЙ набор ниш категории с долями вклада (contribution), НЕ поддерево и НЕ «предметы категории» — лист 7530 вернул 28 ниш, включая посторонние категории (7545 «Куртки и пуховики мужские», revenue_percent 0.09); «Одежда» — 303 строки, «Одежда/Женская одежда» — 215 (проба 10.12). Σrevenue строк = выручка категории за окно (проба: 10 804 210 345), Σrevenue_percent ≈ 100 (99.99). МЕТРИКИ СТРОКИ ПРИВЯЗАНЫ К ЗАПРОШЕННОМУ category_path: одна и та же ниша в разных категориях имеет разный revenue (7545: 4 786 189 812 в «Одежда» vs 23 587 232 в «Одежда/Женская одежда» vs 10 136 860 в листе 7530; 7530: 9 641 661 778 в родителях vs 10 533 245 184 в своём листе) — sum(revenue/sales) по niche_id МЕЖДУ КАТЕГОРИЯМИ и сравнение строк разных path без нормировки ЗАПРЕЩЕНЫ (двойной счёт; у /niche/sellers — тот же запрет). Храним ВСЕ возвращённые строки, не только наши ниши: фильтрация теряет доли соседей и знаменатель; отсутствие ниши в строке = её вклад 0/ниже среза. Метрики — окно [period_start, period_end]; graph/graph_sales_estimated (30 точек) — только в raw. rank — НАША пересортировка revenue desc (порядок выдачи проверен, но не контракт спеки). Пути нормализованы (пробелы вокруг «/» схлопнуты). Срез той же (category_path, snapshot_date) заменяется целиком атомарно (DELETE+INSERT); пустой ответ срез НЕ затирает. Знаменатель доли продавца категории — Σrevenue этого моста за то же (category_path, snapshot_date), НЕ list.revenue справочника (другое окно) и НЕ накопленная category_daily (non-shrink хранит полные недели — 28-дневную Σ не даёт).';
`

const ozonMpStatsNicheCategoriesNicheIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_niche_categories_niche
    ON raw.ozon_mpstats_niche_categories (niche_id);
`

const ozonMpStatsNicheCategoriesDateIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_niche_categories_date
    ON raw.ozon_mpstats_niche_categories (snapshot_date);
`

// ozonMpStatsCategoryDailyTableSQL — недельные бакеты категории
// (/category/by_date, groupBy=week). coverage_days/window_* фиксируют, сколько
// дней периода и каким окном получено текущее значение; upsert не уменьшает
// покрытие.
const ozonMpStatsCategoryDailyTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_category_daily (
    category_path      TEXT   NOT NULL,
    period_date        DATE   NOT NULL,     -- НАЧАЛО периода (week: понедельник)
    coverage_days      SMALLINT NOT NULL,   -- сколько дней периода попало в окно [window_d1,window_d2]
    window_d1          DATE   NOT NULL,     -- окно вызова, которым получено текущее значение строки
    window_d2          DATE   NOT NULL,
    balance            BIGINT,
    balance_price      NUMERIC(20,2),
    avg_price          NUMERIC(14,2),
    avg_sale_price     NUMERIC(14,2),
    items              BIGINT,
    items_with_sells   BIGINT,
    brands             BIGINT,
    brands_with_sells  BIGINT,
    sellers            BIGINT,
    sellers_with_sells BIGINT,
    sales              BIGINT,
    sales_estimated    BIGINT,
    revenue            NUMERIC(20,2),
    revenue_estimated  NUMERIC(20,2),
    comments           NUMERIC(14,2),
    rating             NUMERIC(10,2),
    raw                JSONB NOT NULL,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (category_path, period_date)
);

COMMENT ON TABLE raw.ozon_mpstats_category_daily IS
    'Недельные бакеты категории Ozon MPStats (RAW, /category/by_date, groupBy=week; 17 полей): единственный честный rollup категории (сумма ниш моста — двойной счёт). Бакеты выровнены по ПОНЕДЕЛЬНИКАМ, порядок desc (новейший первым). ЗНАЧЕНИЯ БАКЕТА КЛИПАЮТСЯ ОКНОМ [d1,d2] (проба 10.12): ведущий бакет помечен понедельником, но содержит только дни внутри окна — d1=2026-11-11 → period 11-09 = 20 343 275 844, d1=2026-11-14 → тот же period = 7 665 520 178 (остальные бакеты ±0.01%). Поэтому храним coverage_days (1..7) + window_d1/window_d2 и делаем upsert БЕЗ УМЕНЬШЕНИЯ ПОКРЫТИЯ (WHERE EXCLUDED.coverage_days >= существующего): неделя сначала живёт хвостовым фрагментом (coverage растёт 1→7), при выходе из окна получает полное значение 7 (полный бакет — средний или ведущий при d1=понедельник; хвостовой всегда частичный) и больше не укорачивается; равное покрытие перезаписывается (коррекции API), меньшее — игнорируется. Фактический диапазон = [GREATEST(period_date, window_d1), LEAST(period_date+6, window_d2)], длина = coverage_days. ВАЖНО: знаменатель 28-дневной доли из этой таблицы НЕ восстанавливается — к моменту, когда неделя становится ведущим бакетом, она уже сохранена полной (7) как средний бакет более раннего прогона, non-shrink оставляет 7; Σ сохранённых строк по окну = 27 + ISODOW(d1) дней (29..34), а не 28. Знаменатель доли — Σrevenue моста того же (category_path, snapshot_date). Σ бакетов СЫРОГО ответа одного вызова = выручка окна [d1,d2] до рубля (54 870 779 870 — проверено). Чистый недельный ряд — coverage_days=7; смешивать строки с разным coverage_days в одну сумму нельзя. Backfill старым окном на непустой таблице молча игнорируется (non-shrink) — только чистая таблица или ручной DELETE. ПОТОКИ: sales, sales_estimated, revenue, revenue_estimated; СНАПШОТ-НА-ПЕРИОД: balance*, avg_price*, items*, brands*, sellers*, comments, rating. У 3 новейших недель sales_estimated=revenue_estimated=0 — оценка не готова, НЕ ноль-метрика; следующий прогон долечивает upsert-ом.';
`

const ozonMpStatsCategoryDailyDateIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_category_daily_date
    ON raw.ozon_mpstats_category_daily (period_date);
`

// ozonCategoryDailyAddCoverageSQL / ozonCategoryDailyAddWindowD1SQL /
// ozonCategoryDailyAddWindowD2SQL — идемпотентная миграция dev-таблицы,
// созданной промежуточной итерацией O4: CREATE TABLE IF NOT EXISTS новые
// колонки не добавит (прецедент migrateOzonNicheItemsDecimalFields). NULL-
// окна допустимы только для таких строк; их удаляет ozonCategoryDailyDropPreO4SQL
// (в чистой таблице DDL создаёт NOT NULL, миграция — no-op).
const ozonCategoryDailyAddCoverageSQL = `
ALTER TABLE raw.ozon_mpstats_category_daily ADD COLUMN IF NOT EXISTS coverage_days SMALLINT NOT NULL DEFAULT 0;
`

const ozonCategoryDailyAddWindowD1SQL = `
ALTER TABLE raw.ozon_mpstats_category_daily ADD COLUMN IF NOT EXISTS window_d1 DATE;
`

const ozonCategoryDailyAddWindowD2SQL = `
ALTER TABLE raw.ozon_mpstats_category_daily ADD COLUMN IF NOT EXISTS window_d2 DATE;
`

// ozonCategoryDailyDropPreO4SQL — до-O4 строки dev-таблицы (window_d1 IS NULL)
// не имеют достоверного окна/покрытия и ломают инвариант
// coverage_days = |[period,period+6] ∩ [window_d1,window_d2]|; рабочий код их не
// порождает (Source всегда передаёт окно). Идемпотентно: в чистой таблице 0.
const ozonCategoryDailyDropPreO4SQL = `
DELETE FROM raw.ozon_mpstats_category_daily WHERE window_d1 IS NULL;
`

// ozonMpStatsCategorySellersTableSQL — топ-200 продавцов категории
// (/category/sellers, тело {}). Снапшот «на snapshot_date»; replace области
// (category_path, snapshot_date).
const ozonMpStatsCategorySellersTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_category_sellers (
    category_path                       TEXT   NOT NULL,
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
    PRIMARY KEY (category_path, snapshot_date, seller_id)
);

COMMENT ON TABLE raw.ozon_mpstats_category_sellers IS
    'Топ-200 продавцов категории Ozon MPStats (RAW, /category/sellers, снапшот на snapshot_date=d2): ручка отдаёт РОВНО 200 строк при любом теле ({} тоже) — кап сервера, total/startRow/endRow в конверте НЕТ; summary (4 граф-серии) — агрегат ТОП-200, НЕ всей категории, не хранится; отсутствие продавца ≠ доля 0 (ранг вне топа невидим, не вычисляется). Строки — 28д-агрегаты «на snapshot_date»; sum() по snapshot_date и суммирование одного продавца по категориям ЗАПРЕЩЕНЫ (окна перекрываются). СКОУП СТРОКИ — КАТЕГОРИЯ (гипотеза по контракту/WB-прецеденту): живая проба на «Одежда/Женская одежда» даёт Σrevenue топ-200 = 20 964 086 697 при знаменателе категории 54 870 779 870 — совместимо, но одной пробой скоуп НЕ доказан; до подтверждения не публиковать «долю в категории» как проверенный факт. Доля = seller.revenue / Σrevenue моста raw.ozon_mpstats_niche_categories того же (category_path, snapshot_date) — это точная выручка категории за то же окно (54 870 779 870 = Σ 5 недельных бакетов by_date до рубля, проба 10.12); category_daily знаменателем НЕ является (non-shrink хранит полные недели, Σ по окну 29..34 дня), делить на summary/топ-200 нельзя. Запись снапшота — replace области (category_path, snapshot_date): DELETE+INSERT в одной транзакции (иначе повторный прогон той же даты при сдвиге топ-200 оставит >200 строк); пустой data — DELETE не выполняется, старый срез остаётся. ogrn: 13 (ЮЛ)/15 (ИП) цифр, пустой = нет данных (15/200), НЕ уникален. rating (в примере спеки 485.27) и comments (дробное среднее, НЕ счётчик) спекой не описаны — гипотеза. graph/graph_revenue/graph_sales_estimated/graph_revenue_estimated — только в raw.';
`

const ozonMpStatsCategorySellersSellerIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_category_sellers_seller
    ON raw.ozon_mpstats_category_sellers (seller_id);
`

// ============================================================================
// O5 (семантика поиска Ozon): ряд частотности слова (D1), слова и позиции
// фокус-SKU (D2) и производное представление позиций по дням (view, вариант B).
// ============================================================================

// ozonMpStatsKeywordFrequencyTableSQL — ряд частотности слова
// (GET /keywords/frequency, D1). Окна вызова у ручки нет — колонок окна нет;
// fetched_at — маркер свежести СЛОВА (TTL), точка ряда недельная.
const ozonMpStatsKeywordFrequencyTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_keyword_frequency (
    keyword     TEXT        NOT NULL,   -- слово как отправлено (lower+trim)
    date        DATE        NOT NULL,   -- точка ряда: понедельник, недельный шаг
    frequency   BIGINT,                 -- частотность на дату; NULL = провайдер не дал (null ≠ 0)
    fetched_at  TIMESTAMPTZ NOT NULL DEFAULT now(), -- маркер свежести СЛОВА (TTL)
    raw         JSONB       NOT NULL,   -- исходный элемент {date, frequency}
    PRIMARY KEY (keyword, date)
);

COMMENT ON TABLE raw.ozon_mpstats_keyword_frequency IS
    'Ряд частотности слова Ozon MPStats (RAW, O5/D1, GET /keywords/frequency, единственный параметр keyword): зерно (keyword, date). Ручка БЕЗ d1/d2 и окна — колонок окна в таблице нет. Ряд — ПОЛНАЯ история слова плоским массивом {date, frequency}, порядок ответа desc (новейшая первой), НЕДЕЛЬНЫЙ шаг (проба 10.12: 148/148 точек — понедельники, 2024-02-12…2026-12-07, span 1029 = 147×7). Свежая точка 2026-12-07 при съёмке 10.12 — отставание 3 дня НОРМАЛЬНО для недельного шага; гард «свежо = вчера» (формулировка WB) для этой ручки неверен — TTL считается по fetched_at, не по MAX(date). 148 точек — кап глубины провайдера, а не доказанное начало истории слова (проба второго слова «ботинки» тоже дала 148, §6.0); не публиковать «вся история»/«глубина истории» как факт. frequency — частотность запроса на дату (шкала провайдера), НЕ показы и НЕ поток; sum(frequency) по ОДНОМУ слову за окно осмыслен (еженедельные точки), суммирование РАЗНЫХ слов запрещено (шкалы слов несопоставимы). Ряд слова перезаписывается upsert-ом (ретроспективные правки провайдера применяются); точки, выпавшие из ответа, НЕ удаляются — накопленная серия может быть длиннее текущего ответа (история не теряется). Пустой ответ не двигает fetched_at (строк нет) → слово остаётся протухшим и будет перекачано; отдельной таблицы свежести нет. TTL: слово качается, если MAX(fetched_at) < now() − keyword_frequency_ttl_days. Запись — все чанки одной транзакцией: частичная запись обновила бы MAX(fetched_at) при усечённом ряде.';
`

const ozonMpStatsKeywordFrequencyDateIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_keyword_frequency_date
    ON raw.ozon_mpstats_keyword_frequency (date);
`

// ozonMpStatsItemKeywordsTableSQL — слова SKU с позициями по дням окна
// (GET /items/{id}/keywords, D2). positions — JSONB: null-элементы сохраняются
// (null = слова не было в выдаче, null ≠ 0); positions_len — длина массива;
// window_* — разметка позиций (дат в ответе ручки нет).
const ozonMpStatsItemKeywordsTableSQL = `
CREATE TABLE IF NOT EXISTS raw.ozon_mpstats_item_keywords (
    nm_id          BIGINT   NOT NULL,   -- id товара Ozon (path-параметр id)
    snapshot_date  DATE     NOT NULL,   -- d2 вызова
    query          TEXT     NOT NULL,   -- поисковый запрос
    rank           INTEGER,             -- наша сортировка count desc (1 = лидер)
    count          BIGINT,              -- внутренний индекс MPStats (НЕ дни/показы)
    total          BIGINT,              -- ответное total; в пробах всегда 0
    avg_position   NUMERIC(10,2),       -- каноническое avg_position ответа
    positions      JSONB    NOT NULL,   -- массив по дням окна: число или null; [] если пусто
    positions_len  SMALLINT NOT NULL,   -- длина массива = d2−d1+1 (28 в пробе)
    window_d1      DATE     NOT NULL,   -- окно вызова; index i ↔ window_d1 + i (index 0 = d1, §6.0)
    window_d2      DATE     NOT NULL,
    words_total    INTEGER,             -- число строк записанного среза SKU (ручка без total/пагинации)
    raw            JSONB    NOT NULL,   -- исходный элемент {query,count,total,avg_position,positions}
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),  -- маркер съёмки (TTL)
    PRIMARY KEY (nm_id, snapshot_date, query)
);

COMMENT ON TABLE raw.ozon_mpstats_item_keywords IS
    'Слова и позиции SKU Ozon MPStats (RAW, O5/D2, GET /items/{id}/keywords): зерно (nm_id, snapshot_date, query). id — товар Ozon (path), d1/d2 передаются ВСЕГДА явно: дефолтное окно ручки — 30/31 день и не совпадает с окном конвейера (28); пустые d1/d2 — ошибка Source до HTTP. Ответ — ГОЛЫЙ массив {query,count,total,avg_position,positions}; конверта и пагинации НЕТ (проба: 330 строк одним вызовом) — в отличие от WB ({startRow,endRow,total,data:{dates,words}}). positions — позиция слова в выдаче по дням окна; null = слова НЕ БЫЛО в выдаче в этот день (sparse, null ≠ 0); длина массива = d2−d1+1 (28/28 во всех 330 строках явной пробы). Индекс i ↔ window_d1 + i: index 0 = d1 ДОКАЗАН 10.12 (§6.0: A[1:] == B[:-1] у 326/326 общих query), view размечает window_d1 + ord − 1. Окно в строке обязательно: дат в ответе нет, без window_* позиции не разметить. avg_position == floor(mean(ненулевых positions)) — 330/330 и 333/333; хранится КАНОНИЧЕСКОЕ значение ответа, НЕ пересчитывать локально. count — внутренний индекс MPStats для ранжирования, НЕ дни/показы/частотность; в ответе НЕ отсортирован — rank = наша сортировка count desc (tie query). total — наблюдаемо 0 во всех 663 строках обеих проб; семантика не описана, это НЕ WB total_found — не интерпретировать. words_total — число строк ЗАПИСАННОГО среза SKU (ответ после отбора пустых/дублей; ручка без total и пагинации) → полноту проверить нельзя; ровно 500/1000/2000 строк — подозрение на обрезку (лог-warning, не доказано); отсутствие слова в срезе ≠ 0. Срез области (nm_id, snapshot_date) заменяется ЦЕЛИКОМ (DELETE+INSERT в одной транзакции); пустой ответ срез НЕ затирает; снапшоты других дат append-only. sum()/avg() по snapshot_date ЗАПРЕЩЕНЫ (окна соседних снапшотов перекрываются; строки — ранжирование на снапшот, не поток); count/avg_position/positions привязаны к окну вызова — смена window_days меняет смысл positions_len. snapshot_date (= d2) и window_d2 дублируют одно значение — осознанный дубль: snapshot_date — зерно истории снапшотов (область replace), window_* — разметка positions. Вес фокуса D2 = revenue строки niche_items окна вызова [d1,d2] (в niche_items окно не хранится): при смене window_days веса разных срезов несопоставимы; вес — эвристика выбора, не хранится. Дневного потока видимости нет: Ozon не отдаёт data.dates; /items/{id}/search_stats — 8 скаляров за период, не ряд (O6).';
`

const ozonMpStatsItemKeywordsQueryIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_item_keywords_query
    ON raw.ozon_mpstats_item_keywords (query);
`

const ozonMpStatsItemKeywordsSnapshotIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_ozon_mpstats_item_keywords_snapshot
    ON raw.ozon_mpstats_item_keywords (snapshot_date);
`

// ozonItemKeywordPositionViewSQL — производное представление позиций по датам
// (утв. вариант B §5/г): разворот positions через WITH ORDINALITY, только
// ненулевые (null = слова не было в выдаче); дата = window_d1 + ord − 1
// (index 0 = d1 подтверждён §6.0, 326/326). Сырьё (JSONB) не мигрирует.
//
// Схема — ozonSchemaAnalytics («analytics»): это существующий аналитический
// слой Ozon-БД (его создаёт ensureOzonSchemas тем же списком озёрных схем
// raw/analytics/recs/cfg/ops), а НЕ «analytical» — такой схемы в Ozon-БД нет
// (блокер аудита B1: view в несуществующей схеме ронял InitSchema).
// Подставляем константу, чтобы имя схемы не разъезжалось с ensureOzonSchemas.
var ozonItemKeywordPositionViewSQL = fmt.Sprintf(`
CREATE OR REPLACE VIEW %[1]s.ozon_item_keyword_position_daily AS
SELECT k.nm_id,
       k.snapshot_date,
       k.query,
       (k.window_d1 + (v.ord - 1)::int) AS date,
       (v.val #>> '{}')::int AS position
FROM raw.ozon_mpstats_item_keywords k,
     LATERAL jsonb_array_elements(k.positions) WITH ORDINALITY AS v(val, ord)
WHERE jsonb_typeof(v.val) <> 'null';

COMMENT ON VIEW %[1]s.ozon_item_keyword_position_daily IS
    'Позиции слов SKU Ozon по дням окна (ANALYTICAL-слой Ozon-БД, схема analytics; производное от raw.ozon_mpstats_item_keywords, вариант B): строка = (nm_id, snapshot_date, query, date, position) для НЕНУЛЕВЫХ позиций (null = слова не было в выдаче, null ≠ 0 — строки на такой день нет). date = window_d1 + ord − 1, где ord — порядковый номер элемента positions (WITH ORDINALITY); index 0 = d1 доказан 10.12 (§6.0: A[1:] == B[:-1] у 326/326 общих query). Инвариант сверки: count(view) = Σ NonNil(positions) по тем же снапшотам. Сырьё остаётся JSONB (состав элементов не контракт, null сохраняется без искажений); позиции разных снапшотов перекрываются окнами — sum()/avg() по snapshot_date запрещены; view отвечает «позиция слова на дату в рамках снапшота», не поток.';
`, ozonSchemaAnalytics)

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

// ozonRunsAddCategoryRowsSQL — идемпотентная миграция журнала (O4): 4 счётчика
// категорийного контура. DEFAULT 0 сохраняет совместимость со старым бинарём
// (его 19-колоночный INSERT продолжает работать — свойство отката, как у O3).
const ozonRunsAddCategoryRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS categories_rows BIGINT NOT NULL DEFAULT 0;
`

const ozonRunsAddNicheCategoryRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS niche_category_rows BIGINT NOT NULL DEFAULT 0;
`

const ozonRunsAddCategoryDailyRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS category_daily_rows BIGINT NOT NULL DEFAULT 0;
`

const ozonRunsAddCategorySellerRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS category_seller_rows BIGINT NOT NULL DEFAULT 0;
`

// ozonRunsAddKeyword*SQL — идемпотентные миграции журнала (O5): 5 счётчиков
// блока D. DEFAULT 0 сохраняет совместимость: старый бинарь (23-колоночный
// INSERT) продолжает работать — свойство отката (прецедент O3/O4).
const ozonRunsAddKeywordWordsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS keyword_words BIGINT NOT NULL DEFAULT 0;
`

const ozonRunsAddKeywordFreqRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS keyword_freq_rows BIGINT NOT NULL DEFAULT 0;
`

const ozonRunsAddItemKeywordSkusSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS item_keyword_skus BIGINT NOT NULL DEFAULT 0;
`

const ozonRunsAddItemKeywordRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS item_keyword_rows BIGINT NOT NULL DEFAULT 0;
`

const ozonRunsAddItemKeywordPositionRowsSQL = `
ALTER TABLE raw.ozon_mpstats_runs ADD COLUMN IF NOT EXISTS item_keyword_position_rows BIGINT NOT NULL DEFAULT 0;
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
		{"ozon_mpstats_categories", ozonMpStatsCategoriesTableSQL},
		{"idx_ozon_mpstats_categories_snapshot", ozonMpStatsCategoriesSnapshotIndexSQL},
		{"ozon_mpstats_niche_categories", ozonMpStatsNicheCategoriesTableSQL},
		{"idx_ozon_mpstats_niche_categories_niche", ozonMpStatsNicheCategoriesNicheIndexSQL},
		{"idx_ozon_mpstats_niche_categories_date", ozonMpStatsNicheCategoriesDateIndexSQL},
		{"ozon_mpstats_category_daily", ozonMpStatsCategoryDailyTableSQL},
		{"idx_ozon_mpstats_category_daily_date", ozonMpStatsCategoryDailyDateIndexSQL},
		{"ozon_mpstats_category_daily_coverage_days", ozonCategoryDailyAddCoverageSQL},
		{"ozon_mpstats_category_daily_window_d1", ozonCategoryDailyAddWindowD1SQL},
		{"ozon_mpstats_category_daily_window_d2", ozonCategoryDailyAddWindowD2SQL},
		{"ozon_mpstats_category_daily_drop_pre_o4", ozonCategoryDailyDropPreO4SQL},
		{"ozon_mpstats_category_sellers", ozonMpStatsCategorySellersTableSQL},
		{"idx_ozon_mpstats_category_sellers_seller", ozonMpStatsCategorySellersSellerIndexSQL},
		{"ozon_mpstats_keyword_frequency", ozonMpStatsKeywordFrequencyTableSQL},
		{"idx_ozon_mpstats_keyword_frequency_date", ozonMpStatsKeywordFrequencyDateIndexSQL},
		{"ozon_mpstats_item_keywords", ozonMpStatsItemKeywordsTableSQL},
		{"idx_ozon_mpstats_item_keywords_query", ozonMpStatsItemKeywordsQueryIndexSQL},
		{"idx_ozon_mpstats_item_keywords_snapshot", ozonMpStatsItemKeywordsSnapshotIndexSQL},
		// ensureOzonSchemas выше уже создал analytics (см. ozonLayerSchemas);
		// имя схемы в DDL view — та же константа ozonSchemaAnalytics.
		{ozonSchemaAnalytics + ".ozon_item_keyword_position_daily", ozonItemKeywordPositionViewSQL},
		{"ozon_mpstats_runs", ozonMpStatsRunsTableSQL},
		{"ozon_mpstats_runs_seller_rows", ozonRunsAddSellerRowsSQL},
		{"ozon_mpstats_runs_keyword_rows", ozonRunsAddKeywordRowsSQL},
		{"ozon_mpstats_runs_categories_rows", ozonRunsAddCategoryRowsSQL},
		{"ozon_mpstats_runs_niche_category_rows", ozonRunsAddNicheCategoryRowsSQL},
		{"ozon_mpstats_runs_category_daily_rows", ozonRunsAddCategoryDailyRowsSQL},
		{"ozon_mpstats_runs_category_seller_rows", ozonRunsAddCategorySellerRowsSQL},
		{"ozon_mpstats_runs_keyword_words", ozonRunsAddKeywordWordsSQL},
		{"ozon_mpstats_runs_keyword_freq_rows", ozonRunsAddKeywordFreqRowsSQL},
		{"ozon_mpstats_runs_item_keyword_skus", ozonRunsAddItemKeywordSkusSQL},
		{"ozon_mpstats_runs_item_keyword_rows", ozonRunsAddItemKeywordRowsSQL},
		{"ozon_mpstats_runs_item_keyword_position_rows", ozonRunsAddItemKeywordPositionRowsSQL},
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

// grantOzonMpStatsReadonly выдаёт SELECT на Ozon-таблицы (raw) и на view
// analytics.ozon_item_keyword_position_daily read-only ролям из env
// ANALYTICAL_RO_ROLES (default mcp_ro; пустое = гранты off; отсутствующие
// в pg_roles пропускаются). USAGE на схемы raw/analytics выдаём явно — в
// Ozon-БД PUBLIC-дефолта на новые схемы не гарантируем (WB-прецедент —
// analytical.certificate_validity, но там схема называется analytical;
// в Ozon-БД аналитический слой — analytics, см. ozonLayerSchemas).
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
			"ozon_mpstats_categories",
			"ozon_mpstats_niche_categories",
			"ozon_mpstats_category_daily",
			"ozon_mpstats_category_sellers",
			"ozon_mpstats_keyword_frequency",
			"ozon_mpstats_item_keywords",
			"ozon_mpstats_runs",
		} {
			if _, err := pool.Exec(ctx,
				fmt.Sprintf(`GRANT SELECT ON TABLE raw.%s TO %s`, table, quoteIdent(role))); err != nil {
				return fmt.Errorf("grant %s to %s: %w", table, role, err)
			}
		}
		// Производное представление позиций (O5, вариант B): чтение как
		// «строка = позиция на дату» — грант на analytics (аналитический слой
		// Ozon-БД), не на сырьё.
		if _, err := pool.Exec(ctx,
			fmt.Sprintf(`GRANT USAGE ON SCHEMA %s TO %s`, ozonSchemaAnalytics, quoteIdent(role))); err != nil {
			return fmt.Errorf("grant usage on %s to %s: %w", ozonSchemaAnalytics, role, err)
		}
		viewName := ozonSchemaAnalytics + ".ozon_item_keyword_position_daily"
		if _, err := pool.Exec(ctx,
			fmt.Sprintf(`GRANT SELECT ON TABLE %s TO %s`, viewName, quoteIdent(role))); err != nil {
			return fmt.Errorf("grant %s to %s: %w", viewName, role, err)
		}
	}
	return nil
}
