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
    'Рейтинг продавцов предмета MPStats (RAW, /subject/sellers): строки = 28д-агрегаты «на snapshot_date» в пределах предмета (path); sum() по snapshot_date и суммирование одного продавца по нескольким предметам ЗАПРЕЩЕНЫ (окна перекрываются, товар может считаться в нескольких нишах); ВСЕ метрики строки — скоуп ниши (balance/balance_price/items*/brands* — снапшот В НИШЕ, не глобальный: у 799 в один день 5314 vs 31436 в разных предметах; rating/comments — агрегаты по товарам ниши). position — ранг по revenue за окно среди ТОП-200 (кап ручки): при ~5К продавцов предмета ранг вне топа невидим — отсутствие строки ≠ доля 0, фактический ранг не хранится и не выдумывается. «Доля рынка продавца» = seller.revenue / mpstats_subject_daily.revenue ТОГО ЖЕ окна (сумма по period_date; инвариант окна — числитель и знаменатель BETWEEN snapshot_date-27 AND snapshot_date, спаренность фаз прогона P4.1); делить на сумму топ-200 запрещено; контроль покрытия — sum(revenue топ-200) / daily.revenue. summary ручки ≡ сумме выдачи топ-200 до рубля (пробы 05.12, kb/49 id=224) — это агрегат той же выдачи, НЕ тоталы ниши: делить на него запрещено (топ-200 покрывает ≈72% выручки ниши: 38,04 млрд vs 27,44 млрд, «Женщинам/Верхняя одежда»). Численность продавцов предмета — mpstats_subject_daily.sellers; summary как дубль by_date не хранится (аудит kb/46)'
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

const mpstatsCategoriesTableSQL = `
-- Справочник категорий WB (/category/list, include_promo=0; TTL-upsert
-- «последний срез»). Ключ — category_path: числового ID у категорий НЕТ;
-- переименование категории = новый ключ (дыра в серии; старая строка остаётся
-- «мёртвой» — свежесть пути = snapshot_date).
CREATE TABLE IF NOT EXISTS mpstats_categories (
    category_path     TEXT PRIMARY KEY,
    revenue           NUMERIC(20,2),
    revenue_previous  NUMERIC(20,2),
    sales             BIGINT,
    sales_previous    BIGINT,
    items             BIGINT,
    items_previous    BIGINT,
    items_with_sales  BIGINT,
    brands            BIGINT,
    sellers           BIGINT,
    snapshot_date     DATE   NOT NULL,      -- дата среза (= d2 прогона)
    raw               JSONB NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

COMMENT ON TABLE mpstats_categories IS
    'Справочник категорий WB (RAW, /category/list, include_promo=0): метрики — СНИМОК на snapshot_date во внутреннем окне MPStats (в спеке ручки НЕТ d1/d2 — окно не настраивается, документации нет; параметры date/currency/currency_rate не передаём: семантика date не документирована, currency = RUB по умолчанию — аудит kb/48/V1); revenue_previous — предыдущее внутреннее окно. Дерево категорий НЕ аддитивно: родитель меньше ребёнка («Женщинам» items=1382 < «Женщинам/Брюки/Брюки» items=9837, проба 05.12) — sum() и суммирование уровней ЗАПРЕЩЕНЫ. Справочник НЕ полная вселенная категорий: ~6-8% путей связок mpstats_subject_categories отсутствует в list (витрины «Сделано в России/...», «Новый год/...» — аудит V2 kb/48) — отсутствие пути в справочнике НЕ означает несуществующей категории. У категорий нет числового ID: category_path — единственный ключ; переименование = новая строка (мёртвые пути фильтровать по snapshot_date)';
`

const mpstatsSubjectCategoriesTableSQL = `
-- Мост «предмет → его категории» (/subject/categories), ИСТОРИЯ СРЕЗОВ:
-- новый срез = новая snapshot_date, история не затирается (Требование 1
-- issue #1). ПОЛНЫЙ список связей (не топ-N — доля предмета в категориях
-- мимо топа не должна теряться, критерий 4 issue #1); rank — наша локальная
-- пересортировка revenue desc (порядок выдачи ручки не документирован).
CREATE TABLE IF NOT EXISTS mpstats_subject_categories (
    subject_id         BIGINT NOT NULL,
    snapshot_date      DATE   NOT NULL,
    category_path      TEXT   NOT NULL,
    rank               INTEGER,          -- место по revenue среди связей предмета в срезе
    period_start       DATE,             -- параметры вызова (окно метрик, у нас 28д)
    period_end         DATE,
    items              BIGINT,
    items_with_sells   BIGINT,
    items_with_sells_percent NUMERIC(8,2),
    brands             BIGINT,
    brands_with_sells  BIGINT,
    brands_with_sells_percent NUMERIC(8,2),
    sellers            BIGINT,
    sellers_with_sells BIGINT,
    sellers_with_sells_percent NUMERIC(8,2),
    sales              BIGINT,
    sales_estimated    BIGINT,
    revenue            NUMERIC(20,2),
    revenue_estimated  NUMERIC(20,2),
    revenue_estimated_before_spp NUMERIC(20,2),
    sales_per_items_average          NUMERIC(10,4),
    sales_per_items_with_sells_average NUMERIC(10,4),
    revenue_per_items_average        NUMERIC(14,2),
    revenue_per_items_with_sells_average NUMERIC(14,2),
    avg_price          NUMERIC(12,2),
    rating             NUMERIC(4,2),
    comments           NUMERIC(10,4),   -- дробное среднее, НЕ счётчик
    raw                JSONB NOT NULL,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_id, snapshot_date, category_path)
);

COMMENT ON TABLE mpstats_subject_categories IS
    'Мост «предмет → его категории» (RAW, /subject/categories, история срезов по snapshot_date): метрики строки — срез «предмет в категории» за ОКНО вызова (period_start..period_end, у нас 28д); семантика уровней дерева НЕ документирована (родитель меньше ребёнка — простое включение уровней опровергнуто, проба 05.12; трактовка «товары предмета в категории» — рабочая гипотеза); НЕ вся категория и НЕ весь предмет. Разные базы со словарём mpstats_categories (снимок на дату) и с mpstats_category_daily (поток по дням) — складывать нельзя (Требование 2 issue #1). Дерево не аддитивно — sum() по уровням и sum() метрик связок в рамках категории ЗАПРЕЩЁН (один предмет в сотнях категорий: 436 у предмета 11, из них 402 есть в словаре list — 34 витрины вне, аудит kb/48); доля «нашего предмета в категории» суммируется только по нашим предметам внутри ОДНОЙ категории, по разным категориям НЕ суммируется. Срез полный, не топ-N; rank — наша пересортировка revenue desc; мёртвые пути после переименования НЕ удаляются — фильтровать по последнему snapshot_date среза предмета';
`

const mpstatsCategoryDailyTableSQL = `
-- Дневные тоталы категории (/category/by_date, groupBy=day). upsert по
-- (category_path, period_date) идемпотентен — самолечение дыр перепрогонами.
CREATE TABLE IF NOT EXISTS mpstats_category_daily (
    category_path        TEXT NOT NULL,
    period_date          DATE NOT NULL,
    sales                BIGINT,
    sales_estimated      BIGINT,
    revenue              NUMERIC(20,2),
    revenue_estimated    NUMERIC(20,2),
    revenue_estimated_before_spp NUMERIC(20,2),
    balance              BIGINT,
    balance_price        NUMERIC(20,2),
    avg_price            NUMERIC(12,2),
    avg_sale_price       NUMERIC(12,2),
    items                BIGINT,
    items_with_sells     BIGINT,
    brands               BIGINT,
    brands_with_sells    BIGINT,
    sellers              BIGINT,
    sellers_with_sells   BIGINT,
    comments             NUMERIC(10,4),  -- дробное среднее (33.34), НЕ счётчик
    rating               NUMERIC(4,2),
    raw                  JSONB NOT NULL,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (category_path, period_date)
);

COMMENT ON TABLE mpstats_category_daily IS
    'Дневные тоталы категории WB (RAW, /category/by_date): ЕДИНСТВЕННЫЙ честный rollup категории — суммирование предметов (mpstats_subject_*) или дочерних категорий ЗАПРЕЩЕНО (двойной счёт: один товар в нескольких нишах, issue #14; дерево не аддитивно — родитель меньше ребёнка). ПОТОКИ (можно суммировать по окну): sales, sales_estimated, revenue, revenue_estimated*; СНАПШОТ-на-день (НЕ суммировать): balance*, avg_price*, items*, brands*, sellers*, comments, rating. Последний день окна может отсутствовать до готовности MPStats; у свежих дней sales_estimated/revenue_estimated = 0 — это «оценка не готова», НЕ ноль-метрика (следующий прогон долечивает upsert-ом, kb/48)';
`

const mpstatsCategorySellersTableSQL = `
-- Топ-200 продавцов категории (/category/sellers, sortModel revenue desc,
-- окно 28д, кап ручки: total=200 у крупных категорий, у малых — фактическое
-- число продавцов; пагинация мертва — 1 запрос). Клон mpstats_subject_sellers
-- с category_path; seller_id = supplier_id WB (наш — 799).
CREATE TABLE IF NOT EXISTS mpstats_category_sellers (
    category_path             TEXT NOT NULL,
    snapshot_date             DATE NOT NULL,
    seller_id                 BIGINT NOT NULL,
    position                  INTEGER,     -- ранг по revenue за окно среди топ-200
    name                      TEXT,
    inn                       TEXT,
    items                     BIGINT,      -- скоуп категории, снапшот
    items_with_sells          BIGINT,
    items_with_sells_percent  NUMERIC(8,2),
    brands                    BIGINT,      -- скоуп категории, снапшот
    brands_with_sells         BIGINT,
    brands_with_sells_percent NUMERIC(8,2),
    sales                     BIGINT,      -- агрегаты окна 28д
    sales_estimated           BIGINT,
    revenue                   NUMERIC(20,2),
    revenue_estimated         NUMERIC(20,2),
    revenue_estimated_before_spp NUMERIC(20,2),
    sales_per_items_average          NUMERIC(10,4),
    sales_per_items_with_sells_average NUMERIC(10,4),
    revenue_per_items_average        NUMERIC(14,2),
    revenue_per_items_with_sells_average NUMERIC(14,2),
    balance                   BIGINT,      -- снапшот остатков В КАТЕГОРИИ
    balance_price             NUMERIC(20,2),
    avg_price                 NUMERIC(12,2),
    rating                    NUMERIC(4,2),
    comments                  NUMERIC(10,4),
    raw                       JSONB NOT NULL, -- graph_* продавца — только здесь
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (category_path, snapshot_date, seller_id)
);

COMMENT ON TABLE mpstats_category_sellers IS
    'Продавцы категории (RAW, /category/sellers): строки = 28д-агрегаты «на snapshot_date» в пределах категории; sum() по snapshot_date и суммирование одного продавца по категориям/предметам ЗАПРЕЩЕНЫ (окна перекрываются, товар в нескольких нишах). position — ранг по revenue за окно среди топ-200 (кап ручки для крупных категорий; у малых total = фактическое число продавцов): при ~5К продавцов категории ранг вне топа невидим — отсутствие строки ≠ доля 0, фактический ранг не хранится и не выдумывается. «Доля продавца в категории» = seller.revenue / sum(mpstats_category_daily.revenue) ПОЛНОЙ ниши ЗА ТО ЖЕ ОКНО (столбцов окна в таблице НЕТ — окно = конвенция вызова 28д: period_date BETWEEN snapshot_date - 27 AND snapshot_date; инвариант F1 kb/49 — числитель и знаменатель спарены фазами одного прогона, рассинхрон дат = молча заниженный знаменатель) — делить на revenue ОДНОГО дня НЕЛЬЗЯ: числитель — 28д-агрегат (блокер B1 аудита kb/48; эталон — COMMENT mpstats_subject_sellers). Знаменателем запрещено брать сумму топ-200: summary ручки ≡ сумме выдачи топ-200 до рубля (пробы 05.12, kb/49 id=224) — это НЕ вся ниша, топ-200 покрывает ≈72% выручки (38,04 млрд ниша vs 27,44 млрд топ-200, «Женщинам/Верхняя одежда»); деление на топ-200 завышает долю ×1,39 у лидера. Численность продавцов категории — mpstats_category_daily.sellers (валидатор покрытия); summary ручки (графики категории, дубль by_date) не храним'
`

const mpstatsCategoryAliasesTableSQL = `
-- Промо-алиасы — НАША локальная деривация (0 запросов API, Требование 3-б
-- issue #1): наибольший суффикс промо-пути, присутствующий в словаре
-- mpstats_categories. Пересчитывается в C1 после обновления словаря.
CREATE TABLE IF NOT EXISTS mpstats_category_aliases (
    promo_path  TEXT PRIMARY KEY,
    clean_path  TEXT,                     -- NULL = чистого соответствия нет
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

COMMENT ON TABLE mpstats_category_aliases IS
    'Промо-алиасы категорий (наша деривация, НЕ данные API): clean_path = наибольший суффикс promo_path (по сегментам «/»), присутствующий в словаре mpstats_categories; NULL = промо-ветка без чистого соответствия. Источник promo_path — distinct mpstats_subject_items.raw->>''category'' (промо-разметка витрины «Акции/...» и т.п.); raw предметов НЕ изменяется (базовый вариант Требования 3-а сохранён). Пересчёт при каждом обновлении словаря (фаза C1 загрузчика, 0 запросов API); вес алиасов в аналитике = только нормализация, не метрика (план P4 kb/48)'
`

// ============================================================================
// Фазы D (P5, kb/54): семантика поиска — частотность слов + запросы/позиции
// фокус-SKU. Источник: /keywords/frequency (GET), /items/{nmId}/keywords
// (POST, AG-Grid). Типизированная репликация без raw-JSONB (план §7.2).
// ============================================================================

const mpstatsKeywordFrequencyTableSQL = `
-- Ряд частотности слова (фаза D1, GET /keywords/frequency). Полная история
-- с 09.2022, НЕДЕЛЬНЫЙ шаг (проба 08.12: 217+ точек, свежая = вчера);
-- d1/d2 ручка не принимает. Ряд слова переписывается целиком при каждом
-- обновлении (upsert точек; fetched_at — маркер свежести СЛОВА для TTL).
CREATE TABLE IF NOT EXISTS mpstats_keyword_frequency (
    keyword     TEXT   NOT NULL,
    date        DATE   NOT NULL,
    frequency   BIGINT,               -- частотность слова на дату (шкала провайдера, RAW)
    fetched_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (keyword, date)
);

COMMENT ON TABLE mpstats_keyword_frequency IS
    'Ряд частотности слова MPStats (RAW, фаза D1 /keywords/frequency, план P5 kb/54): точка = частотность слова на дату, НЕДЕЛЬНЫЙ шаг (точки по понедельникам, проба freq 08.12), полная история с 09.2022 (217+ точек), свежая точка = вчера; окно вызова (d1/d2) у ручки НЕТ. Ряд слова переписывается целиком при каждом обновлении — провайдерский канон истории (точки прошлого могут ретроспективно исправляться: upsert). sum(frequency) по ОДНОМУ слову за окно осмыслен (еженедельные точки); суммирование РАЗНЫХ слов запрещено (шкалы слов несопоставимы), динамика слова — серия точек, не поток снапшотов. Seed D1 = keywords_watchlist ∪ топ-K слов предметов из снапшотов P3 (mpstats_subject_keywords, round-robin кап keywords_max_words — ниши не выкидываются); fetched_at = MAX по слову — TTL-гейт фазы (keyword_frequency_ttl_days, default 7д = родной шаг метрики). Первый прогон = полный кап одним прогоном (~600 запросов), далее ~600/нед (N6 kb/54)'
`

const mpstatsItemKeywordsTableSQL = `
-- Слова SKU: снапшот «на snapshot_date» (фаза D2, POST /items/{nmId}/keywords,
-- sortModel count desc, окно 28д). Зерно (nm_id, snapshot_date, query) —
-- история снапшотов НЕ затирается (клон предметных *_items).
CREATE TABLE IF NOT EXISTS mpstats_item_keywords (
    nm_id               BIGINT NOT NULL,
    snapshot_date       DATE   NOT NULL,
    query               TEXT   NOT NULL,
    query_cluster       TEXT,
    count               BIGINT,          -- внутренний индекс MPStats (шкала не документирована)
    wb_count            BIGINT,
    wb_cluster_count    BIGINT,          -- живое поле, в спеке-примере отсутствует (пробы 08.12)
    total_found         BIGINT,
    avg_position        NUMERIC(10,2),
    avg_ad_position     NUMERIC(10,2),
    avg_organic_position NUMERIC(10,2),  -- NULL = нет органических показов (null ≠ 0, R4)
    result_avg_position NUMERIC(10,2),   -- семантика не документирована (R3)
    opencard            BIGINT,
    addtocard           BIGINT,
    opentocart          BIGINT,
    itemwithorder       BIGINT,
    conversion          INTEGER,         -- 0..100, самостоятельная метрика
    subjectwithorder    INTEGER,         -- неаддитивен (прецедент P3)
    words_total         INTEGER,         -- total ручки: всего слов SKU (фиксация скоупа)
    pages_fetched       SMALLINT,        -- страниц по 500 выкачано (скоуп: топ-1000 при 2)
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (nm_id, snapshot_date, query)
);

COMMENT ON TABLE mpstats_item_keywords IS
    'Поисковые слова КОНКРЕТНОГО SKU MPStats (RAW, фаза D2 /items/{nmId}/keywords, снапшоты на snapshot_date=d2 вызова, окно метрик 28д — параметры d1/d2 вызова): строки = агрегаты слова В ПРЕДЕЛАХ SKU за окно; sum() по snapshot_date ЗАПРЕЩЁН (окна соседних снапшотов перекрываются — ранжирование, не поток); воронка (opencard ≥ addtocard ≥ itemwithorder) — в пределах SKU. count — внутренний индекс MPStats (им ранжируется выдача), wb_count — «частотность на WB»: шкалы несопоставимы (kb/47). avg_organic_position NULL = не было органических показов (≠ 0, аудит kb/54 N1/R4). Скоуп выкачки: топ-N слов по count (N = pages_fetched × 500 ≤ item_keywords_max_pages × 500, default 1000 — известный край, прецедент P3; words_total = полное число слов SKU по ручке — доля покрытия = count строк снапшота/words_total). Состав хранится типизированно БЕЗ raw (R2: schema drift ловится золотой фикстурой тестов, сверка ключей в разведках — норма kb/53). Sparse-позиции по датам — mpstats_item_keyword_positions; дневной поток SKU — mpstats_item_visibility_daily. Фокус-SKU прогона — топ по Σfor_pay окна из public.operational_sales (ЭВРИСТИКА выбора, не хранится; kb/54 N2)'
`

const mpstatsItemKeywordPositionsTableSQL = `
-- Sparse-позиции слова SKU по датам окна (развёрнутый dates{} слова ответа
-- D2). Снапшот на snapshot_date; точка = позиция слова в выдаче SKU на дату.
CREATE TABLE IF NOT EXISTS mpstats_item_keyword_positions (
    nm_id               BIGINT NOT NULL,
    snapshot_date       DATE   NOT NULL,
    query               TEXT   NOT NULL,
    date                DATE   NOT NULL,
    position            INTEGER,
    ad_cpm              NUMERIC(12,2),   -- из auto-объекта; NULL при auto=0
    ad_original_position INTEGER,        -- NULL при auto=0 И при null внутри объекта
    ad_type             TEXT,            -- NULL при auto=0 (= автокампании нет)
    ad_position         INTEGER,         -- NULL при auto=0
    organic_position    INTEGER,         -- NULL = нет органики (null ≠ 0, R4)
    wb_count            BIGINT,
    wb_cluster_count    BIGINT,
    total_found         BIGINT,
    traffic             NUMERIC(12,2),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (nm_id, snapshot_date, query, date)
);

COMMENT ON TABLE mpstats_item_keyword_positions IS
    'Sparse-позиции слов SKU MPStats (RAW, фаза D2: разворот dates{} каждого слова /items/{nmId}/keywords, снапшоты на snapshot_date): точка = позиция слова в выдаче SKU на ДАТУ окна вызова; SPARSE — отсутствие строки на дату ≠ позиция 0 (слово не показывалось/нет данных); позиции РАЗНЫХ снапшотов перекрываются окнами — динамика = серия снапшотов, sum() запрещён. Поле auto ПОЛИМОРФНО (аудит kb/54 N1): ОБЪЕКТ {cpm, original_position, ad_type, ad_position} = активная автокампания (~69% точек) → ad_* заполнены; ЧИСЛО 0 = автокампании нет (~31%) → ВСЕ ad_* NULL — флаг не нужен, заполненность ad_type самодостаточна. original_position бывает null ВНУТРИ объекта (проба 08.12) → ad_original_position NULL. organic_position nullable (null ≠ 0, R4). ad_type — строка-тип кампании (''b'' и т.п., методика не документирована R3)'
`

const mpstatsItemVisibilityDailyTableSQL = `
-- Дневной поток видимости SKU (data.dates ответа D2): ПОТОК last-write-wins,
-- окна соседних снапшотов перекрываются (не снапшот: при дрейфе значений
-- между снапшотами хранится «что сказал API последним» — план P5 §11.2).
CREATE TABLE IF NOT EXISTS mpstats_item_visibility_daily (
    nm_id            BIGINT NOT NULL,
    date             DATE   NOT NULL,
    visibility       NUMERIC(14,4),
    sales            BIGINT,
    revenue          NUMERIC(20,2),
    balance          BIGINT,
    is_balance_capped BOOLEAN,
    client_price     NUMERIC(12,2),
    wb_count         BIGINT,
    total_found      BIGINT,
    avg_position     NUMERIC(10,2),
    traffic          NUMERIC(12,2),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (nm_id, date)
);

COMMENT ON TABLE mpstats_item_visibility_daily IS
    'Дневная видимость КОНКРЕТНОГО SKU MPStats (RAW, фаза D2: data.dates /items/{nmId}/keywords) — ПОТОК last-write-wins (PK nm_id+date): строки каждого дня = срез видимости SKU на дату (visibility/sales/revenue/balance/...); окно вызова 28д — окна соседних прогонов перекрываются, повторные прогоны upsert-ят те же даты; это НЕ снапшот: при дрейфе значений между прогонами хранится последняя версия (таблица отвечает «что говорит API сейчас», история срезов — в mpstats_item_keywords/_positions). visibility/total_found/wb_count — шкалы провайдера (RAW без интерпретации, методика не документирована); revenue/client_price — RUB по умолчанию (методика провайдера); is_balance_capped=true — оценка остатка обрезана сверху (как в mpstats_subject_items). TTL фазы D2 (item_keywords_ttl_days, default 7д) — по MAX(snapshot_date) mpstats_item_keywords: недельный прогон сохраняет дневную гранулярность без 96% повторов (план §7.3)'
`

// Журнал прогонов (P4.1, kb/49 F3): единственный машинно-читаемый источник
// «какие фазы шли в прогоне» — полнота срезов проверяется по нему, а не по
// логам. Пишется в конце прогона в любом исходе (--dry-run/--mock не пишут).
const mpstatsRunsTableSQL = `
CREATE TABLE IF NOT EXISTS mpstats_runs (
    id BIGSERIAL PRIMARY KEY,
    started_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ,
    phase_set TEXT NOT NULL,
    d1 DATE NOT NULL,
    d2 DATE NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('ok','errors','failed','interrupted')),
    subjects INT,
    daily_rows INT,
    item_rows INT,
    seller_rows INT,
    keyword_rows INT,
    categories INT,
    subjects_link INT,
    cat_daily INT,
    cat_sellers INT,
    aliases INT,
    errors INT,
    duration_sec INT,
    phases_disabled TEXT[],
    phases_ttl_skipped TEXT[],
    phase_snapshots JSONB          -- срезы фаз на момент записи (P4.2); прод-таблица получает через ALTER ниже
);
`

const mpstatsRunsCommentSQL = `
COMMENT ON TABLE mpstats_runs IS
    'журнал прогонов загрузчика: один прогон = одна строка; статус ok|errors|failed|interrupted (failed — фатальная квота/сеть, interrupted — отмена); phases_disabled — фазы, скипнутые набором --phases, phases_ttl_skipped — скипнутые TTL-гейтами свежести (фаза включена, но не перекачивалась); реестр фаз и инварианты — docs/mpstats_api/phase-registry.md (P4.1, kb/49)'
`

// Срезы фаз (P4.2): прод-таблица уже существует с данными — только
// идемпотентный ALTER, НЕ пересоздание. Каждый DDL — отдельный Exec (канон).
const mpstatsRunsPhaseSnapshotsColumnSQL = `
ALTER TABLE mpstats_runs ADD COLUMN IF NOT EXISTS phase_snapshots JSONB;
`

const mpstatsRunsPhaseSnapshotsCommentSQL = `
COMMENT ON COLUMN mpstats_runs.phase_snapshots IS
    'фактический срез фаз на момент записи: {фаза: ''YYYY-MM-DD''} по MAX(snapshot_date/period_date) таблиц фазы; ключ subjects = справочник (фаза A, по MAX(updated_at) МСК); пустая таблица фазы → ключа нет; NULL = колонка до P4.2, срезы не собраны (ошибка) или таблицы фаз пусты; MAX — верхняя граница свежести, не гарантия полноты окна (P4.2, kb/51)'
`

// Счётчики фаз D (P5, kb/54): прод-таблица уже существует с данными —
// идемпотентный ALTER (все 6 колонок одним statement), НЕ пересоздание.
const mpstatsRunsPhaseDColumnsSQL = `
ALTER TABLE mpstats_runs
    ADD COLUMN IF NOT EXISTS keyword_words INT,
    ADD COLUMN IF NOT EXISTS keyword_freq_rows INT,
    ADD COLUMN IF NOT EXISTS item_skus INT,
    ADD COLUMN IF NOT EXISTS item_keyword_rows INT,
    ADD COLUMN IF NOT EXISTS item_keyword_pos_rows INT,
    ADD COLUMN IF NOT EXISTS item_visibility_rows INT;
`

const mpstatsRunsPhaseDCommentSQL = `
COMMENT ON COLUMN mpstats_runs.keyword_words IS
    'фаза D1 (keyword_frequency, P5): сколько СЛОВ ряда частотности перекачано в прогоне (TTL-гейт скипает свежие; счётчик 0 = фаза скипнута набором/все свежи/seed пуст)'
`

const mpstatsRunsKeywordFreqRowsCommentSQL = `
COMMENT ON COLUMN mpstats_runs.keyword_freq_rows IS
    'фаза D1: сколько ТОЧЕК ряда частотности upsert-нуто (слов × точек истории ~217)'
`

const mpstatsRunsItemSkusCommentSQL = `
COMMENT ON COLUMN mpstats_runs.item_skus IS
    'фаза D2 (item_keywords, P5): сколько SKU фокус-набора перекачано (фокус = топ item_keywords_top_skus по Σfor_pay окна ∪ allow-list; TTL-гейт скипает свежие)'
`

const mpstatsRunsItemKeywordRowsCommentSQL = `
COMMENT ON COLUMN mpstats_runs.item_keyword_rows IS
    'фаза D2: строк слов SKU (снапшот mpstats_item_keywords, ≤ pages×500 на SKU)'
`

const mpstatsRunsItemKeywordPosRowsCommentSQL = `
COMMENT ON COLUMN mpstats_runs.item_keyword_pos_rows IS
    'фаза D2: sparse-позиций слов SKU (mpstats_item_keyword_positions, разворот dates{})'
`

const mpstatsRunsItemVisibilityRowsCommentSQL = `
COMMENT ON COLUMN mpstats_runs.item_visibility_rows IS
    'фаза D2: строк дневного потока видимости SKU (mpstats_item_visibility_daily, ~28 дней на SKU)'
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
		// Фаза C: категорийный rollup (P4, kb/48).
		{"mpstats_categories", mpstatsCategoriesTableSQL},
		{"mpstats_subject_categories", mpstatsSubjectCategoriesTableSQL},
		{"mpstats_category_daily", mpstatsCategoryDailyTableSQL},
		{"mpstats_category_sellers", mpstatsCategorySellersTableSQL},
		{"mpstats_category_aliases", mpstatsCategoryAliasesTableSQL},
		// Фазы D (P5, kb/54): семантика поиска.
		{"mpstats_keyword_frequency", mpstatsKeywordFrequencyTableSQL},
		{"mpstats_item_keywords", mpstatsItemKeywordsTableSQL},
		{"mpstats_item_keyword_positions", mpstatsItemKeywordPositionsTableSQL},
		{"mpstats_item_visibility_daily", mpstatsItemVisibilityDailyTableSQL},
		// Журнал прогонов (P4.1, kb/49): полнота срезов — машинно проверяемая.
		{"mpstats_runs", mpstatsRunsTableSQL},
		{"mpstats_runs_comment", mpstatsRunsCommentSQL},
		// Срезы фаз (P4.2): идемпотентный ALTER живой таблицы + комментарий.
		{"mpstats_runs_phase_snapshots", mpstatsRunsPhaseSnapshotsColumnSQL},
		{"mpstats_runs_phase_snapshots_comment", mpstatsRunsPhaseSnapshotsCommentSQL},
		// Счётчики фаз D (P5): идемпотентный ALTER живой таблицы + комментарии.
		{"mpstats_runs_phase_d_columns", mpstatsRunsPhaseDColumnsSQL},
		{"mpstats_runs_keyword_words_comment", mpstatsRunsPhaseDCommentSQL},
		{"mpstats_runs_keyword_freq_rows_comment", mpstatsRunsKeywordFreqRowsCommentSQL},
		{"mpstats_runs_item_skus_comment", mpstatsRunsItemSkusCommentSQL},
		{"mpstats_runs_item_keyword_rows_comment", mpstatsRunsItemKeywordRowsCommentSQL},
		{"mpstats_runs_item_keyword_pos_rows_comment", mpstatsRunsItemKeywordPosRowsCommentSQL},
		{"mpstats_runs_item_visibility_rows_comment", mpstatsRunsItemVisibilityRowsCommentSQL},
	} {
		if _, err := pool.Exec(ctx, stmt.sql); err != nil {
			return fmt.Errorf("%s: %w", stmt.name, err)
		}
	}
	return grantMpStatsReadonly(ctx, pool)
}

// grantMpStatsReadonly выдаёт read-only доступ к mpstats-таблицам, открытым
// MCP-каналу сразу (P2/P3: sellers и keywords; P4 — все 5 категорийных
// таблиц, kb/48: на корпбазе роль из env ANALYTICAL_RO_ROLES = arm_ai_ro,
// критерий 1 issue #1). Роли — те же, что для analytical (env
// ANALYTICAL_RO_ROLES, default mcp_ro; пустое значение = гранты off;
// отсутствующие в pg_roles пропускаются). USAGE на public уже есть у роли
// PUBLIC — хватает GRANT SELECT.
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
		for _, table := range []string{
			"mpstats_subject_sellers",
			"mpstats_subject_keywords",
			// Фаза C (P4): категорийный rollup — гранты по issue #1 (критерий 1).
			"mpstats_categories",
			"mpstats_subject_categories",
			"mpstats_category_daily",
			"mpstats_category_sellers",
			"mpstats_category_aliases",
			// Фазы D (P5): семантика поиска — открыты MCP-каналу.
			"mpstats_keyword_frequency",
			"mpstats_item_keywords",
			"mpstats_item_keyword_positions",
			"mpstats_item_visibility_daily",
			// Журнал прогонов (P4.1): потребитель проверяет полноту срезов.
			"mpstats_runs",
		} {
			if _, err := pool.Exec(ctx,
				fmt.Sprintf(`GRANT SELECT ON TABLE public.%s TO %s`, table, quoteIdent(role))); err != nil {
				return fmt.Errorf("grant %s to %s: %w", table, role, err)
			}
		}
	}
	return nil
}
