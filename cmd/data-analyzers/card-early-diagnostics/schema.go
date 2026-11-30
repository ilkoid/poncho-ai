// schema.go — DDL аналитической таблицы card-early-diagnostics.
//
// Таблица analytical.card_health_daily — единственная сущность утилиты: ежедневный
// срез карточек, удовлетворяющих критериям гендира (вотчлист). Никаких статусов
// и рекомендаций — только анализ. Каждый DDL отдельным Exec (конвенция initFSASchema:
// pgx не парсит несколько операторов в одном Exec).
package main

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

const createSchemaSQL = `CREATE SCHEMA IF NOT EXISTS analytical`

const createTableSQL = `
CREATE TABLE IF NOT EXISTS analytical.card_health_daily (
    snapshot_date TEXT NOT NULL,
    nm_id BIGINT NOT NULL,

    -- А. Идентификация (фильтры xlsx)
    category_1c TEXT NOT NULL DEFAULT '',
    subject_wb TEXT NOT NULL DEFAULT '',
    article_1c TEXT NOT NULL DEFAULT '',
    title_wb TEXT NOT NULL DEFAULT '',
    season_1c TEXT NOT NULL DEFAULT '',

    -- Б. Показывают продажи
    sales_start_date TEXT,               -- первый день остатка>0 на складах WB (FBO), NULL = не начались
    anchor_source TEXT NOT NULL DEFAULT '', -- stocks | funnel_open | cards_created
    full_days_no_orders INTEGER NOT NULL DEFAULT 0, -- полных дней без заказов (сегодня не считается)
    signal TEXT NOT NULL DEFAULT '',     -- slow_start | stall | pre_sales
    last_order_date TEXT,                -- MAX(orders.order_date) неотменённых, NULL = заказов не было никогда
    orders_total BIGINT NOT NULL DEFAULT 0, -- заказов за жизнь (is_cancel=false) — критерий разреза
    cancels_total BIGINT NOT NULL DEFAULT 0, -- отменённых заказов за жизнь (is_cancel=true) — не спрос
    opens_7d BIGINT NOT NULL DEFAULT 0,  -- открытия карточки, окно funnel_window_days
    carts_7d BIGINT NOT NULL DEFAULT 0,  -- добавления в корзину, то же окно

    -- В. Влияют на продажи
    is_shadowed BOOLEAN,                 -- WB скрыл из каталога; NULL = нет данных item_ratings
    card_rating DOUBLE PRECISION,        -- рейтинг карточки WB 0-10 (item_ratings; 0→NULL = нет оценки)
    title_len INTEGER NOT NULL DEFAULT 0,
    description_len INTEGER NOT NULL DEFAULT 0, -- длина описания, символы (0 = описания нет)
    name_im_1c TEXT NOT NULL DEFAULT '', -- наименование 1С — образец для исправления
    photo_count INTEGER NOT NULL DEFAULT 0,
    has_video BOOLEAN NOT NULL DEFAULT false, -- у карточки есть видео (cards.video непуст)
    char_count INTEGER NOT NULL DEFAULT 0,
    wb_stock_total BIGINT,              -- остаток на складах WB (FBO) — единственный источник (правило FBO 29.11)
    sizes_wb_in_stock INTEGER,           -- размеров с qty>0 на складах WB; NULL = нет размерных данных
    sizes_total INTEGER,                 -- всего размеров в карточке WB (card_sizes); NULL = строки нет
    sizes_avail_pct DOUBLE PRECISION,    -- доступно размеров, % (с остатком FBO / всего); NULL = н/д
    stock_availability TEXT NOT NULL DEFAULT '', -- nonLiquid | balanced | invalidData | '' (товарный отчёт — диагностика)
    campaigns_active INTEGER NOT NULL DEFAULT 0,
    feedbacks_count INTEGER,            -- отзывов за жизнь; NULL = нет данных
    questions_count INTEGER,            -- вопросов покупателей за жизнь; NULL = нет данных

    -- Б/В. Воронка и выкуп (v1.1, вердикт семаудита kb/22: н/д ≠ ноль — все NULLable без DEFAULT)
    funnel_days_7d INTEGER,             -- дней окна со строками воронки; NULL = воронка карточку не покрывает
    conv_open_cart_7d DOUBLE PRECISION, -- конверсия открытие→корзина, % (окно 7д); NULL = нет данных воронки
    conv_cart_order_7d DOUBLE PRECISION, -- конверсия корзина→заказ, %; NULL = нет данных/нет корзин
    conv_reliability TEXT,              -- ok | low («низкая достоверность» при min≤opens<high); NULL = нет данных
    buyout_pct_14d DOUBLE PRECISION,    -- выкуп среди ЗАВЕРШЁННЫХ заказов (buyout/(buyout+cancel)), %, окно 14д
    buyout_orders_14d INTEGER,          -- заказы воронки за окно выкупа (прозрачность гарда ≥50)

    -- В. Высокий спрос и приоритет (v1.1)
    orders_rate_7d DOUBLE PRECISION,    -- заказов/день за 7д (воронка = спрос, вкл. отменённые)
    stock_days_left DOUBLE PRECISION,   -- запас в днях = остаток/темп; NULL при темпе 0 (не 0 и не ∞)
    fast_sell_risk BOOLEAN,             -- риск ранней распродажи: days_left < горизонта (решение о цене — ДУА)
    stock_value_rub BIGINT,             -- оценка ВСЕГО товара артикула в розничных ценах WB (stock_products.stock_sum), не себестоимость
    stock_value_wb_rub BIGINT,          -- «держит на WB»: остаток WB × цена WB (product_prices); nil = н/д (решение 29.11)
    p1_significant_stock BOOLEAN,       -- «значимый остаток»: stock_value_wb_rub ≥ порога p1_stock_value_rub
    priority TEXT,                      -- P1 (значимый остаток ИЛИ критическая ошибка) | P2 (стандарт) | P3 (мало данных)

    -- В2. Поставка и поиск (v2.0, бэклог kb/26: Б3/Б7)
    last_supply_date TEXT,              -- последняя поставка с этим nm (supplies⋈supply_goods, MAX create_date); NULL = нет в истории
    last_supply_status INTEGER,         -- statusID той поставки (1-6, официальный enum WB)
    search_avg_pos DOUBLE PRECISION,    -- средняя позиция в органике (search_positions_daily, последний срез); NULL = нет строки

    -- В3. Цена (v2.1, kb/27: только сырьё, без производных — спред отвергнут)
    price_wb DOUBLE PRECISION,          -- розничная цена WB (product_prices: discounted_price, fallback price); NULL = нет строки
    price_club_wb DOUBLE PRECISION,     -- цена WB Клуба (club_discounted_price); NULL = нет строки
    discount_pct INTEGER,               -- скидка продавца, % (готовое поле WB); NULL = нет строки
    price_oek DOUBLE PRECISION,         -- «Розничная цена ОЭК» (1С onec_prices, джойн article→guid); NULL = типа цены нет
    price_changed_14d BOOLEAN,          -- витринная цена WB менялась за 14д (срезы product_prices); NULL = нет среза −14д
    oek_reval_14d BOOLEAN,              -- переоценка 1С: «Розничная цена ОЭК» менялась за 14д (срезы onec_prices); NULL = нет цены ОЭК или среза −14д

    -- Г. Итог
    top_hypothesis TEXT NOT NULL DEFAULT '',

    -- Служебное
    updated_at TEXT NOT NULL DEFAULT TO_CHAR(NOW() AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS'),

    PRIMARY KEY (snapshot_date, nm_id)
)`

const idxNmSQL = `CREATE INDEX IF NOT EXISTS idx_card_health_daily_nm ON analytical.card_health_daily(nm_id)`

const idxDaysSQL = `CREATE INDEX IF NOT EXISTS idx_card_health_daily_days
    ON analytical.card_health_daily(snapshot_date, full_days_no_orders)`

// migrateOrdersTotal — эволюция схемы: колонка заказов за жизнь (появилась после
// первой версии таблицы; IF NOT EXISTS делает миграцию идемпотентной).
const migrateOrdersTotal = `ALTER TABLE analytical.card_health_daily
    ADD COLUMN IF NOT EXISTS orders_total BIGINT NOT NULL DEFAULT 0`

// migrateContentLen — эволюция схемы: длина описания + наличие видео
// (контентные метрики; каждый DDL отдельным Exec — конвенция pgx).
const migrateDescriptionLen = `ALTER TABLE analytical.card_health_daily
    ADD COLUMN IF NOT EXISTS description_len INTEGER NOT NULL DEFAULT 0`

const migrateHasVideo = `ALTER TABLE analytical.card_health_daily
    ADD COLUMN IF NOT EXISTS has_video BOOLEAN NOT NULL DEFAULT false`

// migrateV11 — эволюция схемы v1.1 (факторы ОЭК, семаудит kb/business-logic/22):
// все колонки NULLable без DEFAULT («н/д ≠ ноль»); один оператор ALTER — одно Exec.
const migrateV11 = `ALTER TABLE analytical.card_health_daily
    ADD COLUMN IF NOT EXISTS feedbacks_count INTEGER,
    ADD COLUMN IF NOT EXISTS questions_count INTEGER,
    ADD COLUMN IF NOT EXISTS funnel_days_7d INTEGER,
    ADD COLUMN IF NOT EXISTS conv_open_cart_7d DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS conv_cart_order_7d DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS conv_reliability TEXT,
    ADD COLUMN IF NOT EXISTS buyout_pct_14d DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS buyout_orders_14d INTEGER,
    ADD COLUMN IF NOT EXISTS orders_rate_7d DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS stock_days_left DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS fast_sell_risk BOOLEAN,
    ADD COLUMN IF NOT EXISTS stock_value_rub BIGINT,
    ADD COLUMN IF NOT EXISTS p1_significant_stock BOOLEAN,
    ADD COLUMN IF NOT EXISTS priority TEXT`

// migrateV12 — эволюция схемы v1.2 (правки 29.11 по итогам curl-проб и разбора
// периметров): «Держит ₽ WB» — главный денежной показатель; P1 «значимый остаток»
// переключён на него. Без DEFAULT: nil = н/д.
const migrateV12 = `ALTER TABLE analytical.card_health_daily
    ADD COLUMN IF NOT EXISTS stock_value_wb_rub BIGINT`

// migrateV20 — эволюция схемы v2.0 (бэклог kb/26: Б1 FBO-only, Б2/Б3/Б6/Б7):
// целостность ряда по карточке WB (вместо WB/1С), отменённые заказы, последняя
// поставка, позиция в поиске; 1С-размерный каскад удалён (правило FBO 29.11).
// DROP стирает старые значения и из исторических срезов — пилот молодой,
// значимой истории не накоплено (осознанное решение рефакторинга).
const migrateV20 = `ALTER TABLE analytical.card_health_daily
    ADD COLUMN IF NOT EXISTS cancels_total BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sizes_total INTEGER,
    ADD COLUMN IF NOT EXISTS sizes_avail_pct DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS last_supply_date TEXT,
    ADD COLUMN IF NOT EXISTS last_supply_status INTEGER,
    ADD COLUMN IF NOT EXISTS search_avg_pos DOUBLE PRECISION,
    DROP COLUMN IF EXISTS sizes_1c_fbo,
    DROP COLUMN IF EXISTS fbo_storage_used,
    DROP COLUMN IF EXISTS sizes_ratio`

// migrateV21 — эволюция схемы v2.1 (kb/27, ценовой контекст): пять сырьевых
// колонок цен, все NULLable без DEFAULT («н/д ≠ ноль»). Производных (спред)
// нет — решение пользователя 29.11. Один ALTER — одно Exec.
const migrateV21 = `ALTER TABLE analytical.card_health_daily
    ADD COLUMN IF NOT EXISTS price_wb DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS price_club_wb DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS discount_pct INTEGER,
    ADD COLUMN IF NOT EXISTS price_oek DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS price_changed_14d BOOLEAN`

// migrateV22 — эволюция схемы v2.2 (терминология 30.11): «переоценка» = смена
// базовой цены 1С («Розничная цена ОЭК», onec_prices — ежедневные срезы с
// 2026-10-12); витринный факт остаётся в price_changed_14d. Один ALTER — одно Exec.
const migrateV22 = `ALTER TABLE analytical.card_health_daily
    ADD COLUMN IF NOT EXISTS oek_reval_14d BOOLEAN`

// ensureSchema создаёт схему и таблицу, если их нет.
func ensureSchema(ctx context.Context, db *pgxpool.Pool) error {
	stmts := []struct {
		name string
		sql  string
	}{
		{"schema", createSchemaSQL},
		{"table", createTableSQL},
		{"idx_nm", idxNmSQL},
		{"idx_days", idxDaysSQL},
		{"migrate_orders_total", migrateOrdersTotal},
		{"migrate_description_len", migrateDescriptionLen},
		{"migrate_has_video", migrateHasVideo},
		{"migrate_v11", migrateV11},
		{"migrate_v12", migrateV12},
		{"migrate_v20", migrateV20},
		{"migrate_v21", migrateV21},
		{"migrate_v22", migrateV22},
	}
	for _, s := range stmts {
		if _, err := db.Exec(ctx, s.sql); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	return nil
}

// deleteSnapshotSQL — идемпотентность: перед вставкой срез дня пересобирается целиком
// (upsert не удаляет карточки, вышедшие из вотчлиста, — остались бы призраками дня).
const deleteSnapshotSQL = `DELETE FROM analytical.card_health_daily WHERE snapshot_date = $1`

// insertRowSQL — upsert одной строки среза (ON CONFLICT по PK дня).
const insertRowSQL = `
INSERT INTO analytical.card_health_daily (
    snapshot_date, nm_id,
    category_1c, subject_wb, article_1c, title_wb, season_1c,
    sales_start_date, anchor_source, full_days_no_orders, signal, last_order_date,
    orders_total, cancels_total, opens_7d, carts_7d,
    is_shadowed, card_rating, title_len, description_len, name_im_1c,
    photo_count, has_video, char_count,
    wb_stock_total, sizes_wb_in_stock, sizes_total, sizes_avail_pct,
    last_supply_date, last_supply_status, search_avg_pos,
    price_wb, price_club_wb, discount_pct, price_oek, price_changed_14d, oek_reval_14d,
    stock_availability, campaigns_active,
    top_hypothesis,
    feedbacks_count, questions_count,
    funnel_days_7d, conv_open_cart_7d, conv_cart_order_7d, conv_reliability,
    buyout_pct_14d, buyout_orders_14d,
    orders_rate_7d, stock_days_left, fast_sell_risk,
    stock_value_rub, stock_value_wb_rub, p1_significant_stock, priority,
    updated_at
) VALUES (
    $1,$2,
    $3,$4,$5,$6,$7,
    $8,$9,$10,$11,$12,
    $13,$14,$15,$16,
    $17,$18,$19,$20,$21,
    $22,$23,$24,
    $25,$26,$27,$28,
    $29,$30,$31,
    $32,$33,$34,$35,$36,$37,
    $38,$39,
    $40,
    $41,$42,
    $43,$44,$45,$46,
    $47,$48,
    $49,$50,$51,
    $52,$53,$54,$55,
    TO_CHAR(NOW() AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS')
)
ON CONFLICT (snapshot_date, nm_id) DO UPDATE SET
    category_1c = EXCLUDED.category_1c, subject_wb = EXCLUDED.subject_wb,
    article_1c = EXCLUDED.article_1c, title_wb = EXCLUDED.title_wb,
    season_1c = EXCLUDED.season_1c,
    sales_start_date = EXCLUDED.sales_start_date, anchor_source = EXCLUDED.anchor_source,
    full_days_no_orders = EXCLUDED.full_days_no_orders, signal = EXCLUDED.signal,
    last_order_date = EXCLUDED.last_order_date,
    orders_total = EXCLUDED.orders_total, cancels_total = EXCLUDED.cancels_total,
    opens_7d = EXCLUDED.opens_7d, carts_7d = EXCLUDED.carts_7d,
    is_shadowed = EXCLUDED.is_shadowed, card_rating = EXCLUDED.card_rating,
    title_len = EXCLUDED.title_len, description_len = EXCLUDED.description_len,
    name_im_1c = EXCLUDED.name_im_1c,
    photo_count = EXCLUDED.photo_count, has_video = EXCLUDED.has_video,
    char_count = EXCLUDED.char_count,
    wb_stock_total = EXCLUDED.wb_stock_total, sizes_wb_in_stock = EXCLUDED.sizes_wb_in_stock,
    sizes_total = EXCLUDED.sizes_total, sizes_avail_pct = EXCLUDED.sizes_avail_pct,
    last_supply_date = EXCLUDED.last_supply_date, last_supply_status = EXCLUDED.last_supply_status,
    search_avg_pos = EXCLUDED.search_avg_pos,
    price_wb = EXCLUDED.price_wb, price_club_wb = EXCLUDED.price_club_wb,
    discount_pct = EXCLUDED.discount_pct, price_oek = EXCLUDED.price_oek,
    price_changed_14d = EXCLUDED.price_changed_14d,
    oek_reval_14d = EXCLUDED.oek_reval_14d,
    stock_availability = EXCLUDED.stock_availability,
    campaigns_active = EXCLUDED.campaigns_active,
    top_hypothesis = EXCLUDED.top_hypothesis,
    feedbacks_count = EXCLUDED.feedbacks_count, questions_count = EXCLUDED.questions_count,
    funnel_days_7d = EXCLUDED.funnel_days_7d,
    conv_open_cart_7d = EXCLUDED.conv_open_cart_7d, conv_cart_order_7d = EXCLUDED.conv_cart_order_7d,
    conv_reliability = EXCLUDED.conv_reliability,
    buyout_pct_14d = EXCLUDED.buyout_pct_14d, buyout_orders_14d = EXCLUDED.buyout_orders_14d,
    orders_rate_7d = EXCLUDED.orders_rate_7d, stock_days_left = EXCLUDED.stock_days_left,
    fast_sell_risk = EXCLUDED.fast_sell_risk,
    stock_value_rub = EXCLUDED.stock_value_rub, stock_value_wb_rub = EXCLUDED.stock_value_wb_rub,
    p1_significant_stock = EXCLUDED.p1_significant_stock, priority = EXCLUDED.priority,
    updated_at = EXCLUDED.updated_at`

// trimRetentionSQL — срезы старше N дней (0 = не чистить).
const trimRetentionSQL = `DELETE FROM analytical.card_health_daily WHERE snapshot_date < $1`
