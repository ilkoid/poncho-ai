// query.go — SQL выборки сырых данных среза и запись в analytical.card_health_daily.
//
// Источники (RAW, schema public):
//
//   - cards ⋈ onec_goods — популяция: белый список model_status, не заблокирован;
//     onec_goods дедуплицируется DISTINCT ON (article) по свежести (конвенция v1);
//   - stocks_daily_warehouses — ЕДИНСТВЕННЫЙ источник остатка: склады WB (FBO).
//     Первый день qty>0 (якорь) и последний срез (сумма + размеры по chrt).
//     Правило FBO 29.11: остаток склада продавца (FBS) не учитывается ни при
//     каких обстоятельствах — warehouse_remains и товарный отчёт из каскада
//     остатков вырезаны, карточки с FBO=0 в популяцию не попадают;
//   - stock_products — товарный отчёт WB (API stocks-report/products, stockType=""
//     = все склады): только ДИАГНОСТИКА последнего среза (stock_sum + availability;
//     invalidData = «не рассчитано» → н/д), ни якоря, ни остатка;
//   - card_sizes — всего размеров в карточке WB (знаменатель целостности ряда);
//   - supplies ⋈ supply_goods — последняя поставка с этим nm (дата + статус);
//   - search_positions_daily — средняя позиция в органике, последний срез;
//   - funnel_metrics_daily — первый open (якорь-fallback) + окно 7д
//     (opens/carts/orders + дни со строками — признак «есть данные» для н/д≠0)
//     и окно 14д выкупа (orders/buyouts/cancels, «вчера без сегодня»);
//   - orders — последний заказ и счётчики за жизнь (is_cancel=false — спрос;
//     is_cancel=true — «Отменённых», не спрос: якорь не двигает);
//   - item_ratings — is_shadowed последнего периода + card_rating 0-10
//     (контентная оценка WB; 0 → NULL = оценки нет);
//   - feedbacks / questions — счётчики за жизнь;
//   - card_photos / card_characteristics — количества;
//   - campaign_products ⋈ campaigns — живые кампании (статус из конфига);
//   - product_prices — цена продавца после скидки последнего среза
//     (discounted_price; fallback price) — множитель «Держит ₽ WB» (решение
//     29.11) и сырьё колонок цены v2.1: клубная цена + скидка + факт «Цена WB
//     менялась 14д» (сравнение с последним срезом ≤ сегодня−14; история
//     с 2026-10-12). НЕ витринная цена: витрина ниже ещё на слой площадки
//     ×0,79 (СПП-гипотеза, замер 01.12) и ×0,97 клуб — см. глоссарий;
//   - onec_prices — «Розничная цена ОЭК» (тип цены 1С): последний срез +
//     срез ≤ сегодня−14 → «Переоценка ОЭК 14д». Терминология 30.11: «переоценка»
//     = смена БАЗОВОЙ цены в 1С; смена витринной цены WB — отдельная колонка.
//     Джойн goods.guid → good_guid; NULL = типа цены у товара нет.
package main

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// mskTZ — часовой пояс МСК: все TEXT-даты WB/1С в базе — московские.
var mskTZ = time.FixedZone("MSK", 3*60*60)

// todayMoscow — сегодняшняя дата МСК в каноническом формате среза.
func todayMoscow() string {
	return time.Now().In(mskTZ).Format(dateLayout)
}

// rawRow — сырые данные SQL до обогащения в Go.
type rawRow struct {
	NmID           int64
	Article        string
	Title          string
	Subject        string
	Category1C     string
	Season1C       string
	NameIM         string
	CardCreated    string
	DescriptionLen int  // длина описания карточки, символы (0 = описания нет)
	HasVideo       bool // у карточки есть видео (cards.video непуст)
	FirstStock     *string
	FirstOpen      *string
	LastOrder      *string
	OrdersTotal    int64 // заказов за жизнь (is_cancel=false) — критерий разреза slow_start/stall
	CancelsTotal   int64 // отменённых заказов за жизнь (is_cancel=true) — не спрос, только диагностика
	Opens7d        int64
	Carts7d        int64
	// v1.1: NULL-поля воронки = «строк в окне нет» (н/д ≠ ноль, П1 семаудита)
	Orders7d         *int64 // SUM(order_count) за окно 7д (знаменатель воронки — все заказанные)
	FunnelDays       *int   // дней окна 7д со строками воронки; NULL = карточку не покрывает
	Orders14         *int64 // SUM(order_count) за окно 14д выкупа
	Buyouts14        *int64 // SUM(buyout_count), то же окно
	Cancels14        *int64 // SUM(cancel_count) — «отменили И вернули» (в спеке слиты)
	IsShadowed       *bool
	CardRating       *float64 // item_ratings.card_rating; 0 уже погашен в NULLIF (нет оценки)
	PhotoCount       int
	CharCount        int
	StockQty         *int64   // stocks (склады WB, FBO), последний срез — единственный остаток
	StockSizes       *int     // stocks, последний срез: размеров с qty>0
	SizesTotal       *int     // card_sizes: всего размеров в карточке WB; NULL = строки нет
	PortalQty        *int64   // stock_products, последний срез (invalidData → NULL) — только диагностика
	StockValue       *int64   // stock_products.stock_sum — оценка ВСЕГО товара в розничных ценах WB; nil = н/д
	PriceWB          *float64 // product_prices, последний срез: цена продавца после скидки (не витринная)
	PriceClubWB      *float64 // club_discounted_price того же среза; nil = нет строки/клубной цены
	DiscountPct      *int     // discount того же среза (готовое поле WB); nil = нет строки
	PricePrev        *float64 // product_prices, последний срез ≤ сегодня−14 (для «Цена WB менялась 14д»)
	PriceOEK         *float64 // 1С onec_prices, тип «Розничная цена ОЭК», последний срез; nil = типа нет
	PriceOEKPrev     *float64 // 1С onec_prices, тот же тип, последний срез ≤ сегодня−14 (для переоценки ОЭК)
	PortalAvail      string
	LastSupplyDate   *string  // последняя поставка с nm (MAX create_date); NULL = нет в истории
	LastSupplyStatus *int     // statusID той поставки (1-6, официальный enum WB)
	SearchAvgPos     *float64 // search_positions_daily.avg_position, последний срез; NULL = нет строки
	Campaigns        int
	Feedbacks        int // отзывов за жизнь (0 = правда ноль: таблица полная, свежая)
	Questions        int // вопросов покупателей за жизнь
}

// loadRawSQL — вся сырая выборка популяции одним запросом (CTE по последним срезам).
//
// $1 — белый список model_status; $2 — начало окна воронки 'YYYY-MM-DD';
// $3 — статусы живых кампаний; $4 — годы коллекции (2-значные строки, символы 2-3
// артикула; NULL = без фильтра — конвенция allowed_years: при активном фильтре
// артикулы с невалидным «годом» отсеиваются SQL-side, включая легаси-мусор
// 6/7-значной нумерации); $5/$6 — окно выкупа 14д «вчера без сегодня».
const loadRawSQL = `
WITH goods AS (
    SELECT DISTINCT ON (article) article, guid, category_level2_name, category_level1_name,
           category, season, name_im, model_status, is_article_blocked, is_model_cancelled,
           is_exclude_from_site
    FROM public.onec_goods
    ORDER BY article, downloaded_at DESC, guid
),
pop AS (
    SELECT c.nm_id, c.vendor_code AS article, c.title, c.subject_name, c.created_at,
           COALESCE(length(c.description), 0) AS description_len, -- length(text)=символы, не байты
           (NULLIF(c.video, '') IS NOT NULL) AS has_video,
           COALESCE(NULLIF(o.category_level2_name, ''), NULLIF(o.category_level1_name, ''), o.category) AS category_1c,
           o.season AS season_1c, o.name_im, o.guid AS good_guid
    FROM public.cards c
    JOIN goods o ON o.article = c.vendor_code
    WHERE o.model_status = ANY($1::text[])
      AND NOT o.is_article_blocked AND NOT o.is_model_cancelled AND NOT o.is_exclude_from_site
      AND (substring(o.article FROM 2 FOR 2) = ANY($4::text[]) OR $4::text[] IS NULL)
),
stocks_first AS (
    SELECT nm_id, MIN(snapshot_date) AS d
    FROM public.stocks_daily_warehouses WHERE quantity > 0 GROUP BY nm_id
),
stocks_last AS (
    SELECT nm_id, SUM(quantity) AS qty,
           COUNT(DISTINCT chrt_id) FILTER (WHERE quantity > 0) AS sizes
    FROM public.stocks_daily_warehouses
    WHERE snapshot_date = (SELECT MAX(snapshot_date) FROM public.stocks_daily_warehouses)
    GROUP BY nm_id
),
sizes_total AS (
    -- Знаменатель целостности ряда: ВСЕ размеры карточки WB (включая нулевые).
    SELECT nm_id, COUNT(*) AS total FROM public.card_sizes GROUP BY nm_id
),
portal AS (
    -- invalidData = «не рассчитано» (проверено curl-пробами 29.11): WB сам не
    -- посчитал строку — остаток и сумма такой строки н/д, а не ноль.
    SELECT DISTINCT ON (nm_id) nm_id,
           CASE WHEN availability = 'invalidData' THEN NULL ELSE stock_count END AS stock_count,
           availability,
           CASE WHEN availability = 'invalidData' THEN NULL ELSE stock_sum END AS stock_sum
    FROM public.stock_products ORDER BY nm_id, snapshot_date DESC
),
prices AS (
    -- Сырьё цен WB последнего среза (v2.1): цена продавца после скидки
    -- (fallback базовой — как в множителе «Держит ₽ WB»; НЕ витринная),
    -- клубная и скидка — готовые поля, не расчёт.
    SELECT DISTINCT ON (nm_id) nm_id,
           COALESCE(discounted_price, price) AS p,
           club_discounted_price AS club, discount AS disc
    FROM public.product_prices ORDER BY nm_id, snapshot_date DESC
),
prices_prev AS (
    -- Последний срез ≤ сегодня−14 ($6 = today): точка сравнения для факта
    -- переоценки. История срезов с 2026-10-12; нет строки = н/д, не «нет».
    SELECT DISTINCT ON (nm_id) nm_id, COALESCE(discounted_price, price) AS p
    FROM public.product_prices
    WHERE snapshot_date <= to_char(to_date($6, 'YYYY-MM-DD') - INTERVAL '14 days', 'YYYY-MM-DD')
    ORDER BY nm_id, snapshot_date DESC
),
oek AS (
    -- «Розничная цена ОЭК» — ПРЯМОЙ тип цены 1С (onec_prices, найден 29.11),
    -- последний срез по типу. Джойн по good_guid (guid справочника goods).
    SELECT DISTINCT ON (good_guid) good_guid, price
    FROM public.onec_prices
    WHERE type_name = 'Розничная цена ОЭК'
      AND snapshot_date = (SELECT MAX(snapshot_date) FROM public.onec_prices
                           WHERE type_name = 'Розничная цена ОЭК')
    ORDER BY good_guid
),
oek_prev AS (
    -- Тот же тип цены 1С, последний срез ≤ сегодня−14 ($6): точка сравнения
    -- для «Переоценки ОЭК 14д» — смена БАЗОВОЙ цены в 1С (термин пользователя,
    -- 30.11). Джойн ограничен популяцией (паттерн supply_last): onec_prices —
    -- 24млн строк (50 срезов × 17 типов), глобальный DISTINCT ON разваливал
    -- план выборки (инцидент 30.11 23:02, 57014). ORDER BY snapshot_date DESC
    -- обязателен — без него DISTINCT ON берёт произвольный срез.
    SELECT DISTINCT ON (p.nm_id) p.nm_id, op.price
    FROM pop p
    JOIN public.onec_prices op ON op.good_guid = p.good_guid
    WHERE op.type_name = 'Розничная цена ОЭК'
      AND op.snapshot_date <= to_char(to_date($6, 'YYYY-MM-DD') - INTERVAL '14 days', 'YYYY-MM-DD')
    ORDER BY p.nm_id, op.snapshot_date DESC
),
supply_last AS (
    -- Последняя поставка, в которой ехал этот nm: джойн ПО ОБОИМ ключам
    -- (составной PK supplies); create_date ISO-строка — сортировка текстом
    -- надёжна, дата = substring(1,10). NULL = строки в истории поставок нет.
    SELECT DISTINCT ON (sg.nm_id) sg.nm_id,
           substring(s.create_date FROM 1 FOR 10) AS d, s.status_id
    FROM public.supply_goods sg
    JOIN public.supplies s ON s.supply_id = sg.supply_id AND s.preorder_id = sg.preorder_id
    ORDER BY sg.nm_id, s.create_date DESC, sg.id DESC
),
search_pos AS (
    -- Средняя позиция в органике последнего среза ночного search-vis;
    -- покрытие ротационное — «нет строки» ≠ «не видно» (оговорка в глоссарии).
    SELECT DISTINCT ON (nm_id) nm_id, avg_position
    FROM public.search_positions_daily ORDER BY nm_id, snapshot_date DESC
),
funnel7 AS (
    SELECT nm_id, SUM(open_count) AS opens, SUM(cart_count) AS carts,
           SUM(order_count) AS orders, COUNT(DISTINCT metric_date) AS days
    FROM public.funnel_metrics_daily WHERE metric_date >= $2 GROUP BY nm_id
),
	funnel14 AS (
    -- Окно выкупа: [вчера−13 .. вчера] — «вчера без сегодня»; заказы и выкупы
    -- воронки привязаны WB ко дню ЗАКАЗА, т.е. окно сопоставляет одну группу.
    SELECT nm_id, SUM(order_count) AS orders,
           SUM(buyout_count) AS buyouts, SUM(cancel_count) AS cancels
    FROM public.funnel_metrics_daily
    WHERE metric_date >= $5 AND metric_date < $6 GROUP BY nm_id
),
funnel_first AS (
    SELECT nm_id, MIN(metric_date) AS d
    FROM public.funnel_metrics_daily WHERE open_count > 0 GROUP BY nm_id
),
lastord AS (
    -- Спрос = только неотменённые (kb/22); отменённые считаем отдельно —
    -- центральная факта разбора v2 (популяция отменяет в 1,7× чаще базы).
    SELECT nm_id,
           MAX(substring(order_date, 1, 10)) FILTER (WHERE NOT is_cancel) AS d,
           COUNT(*) FILTER (WHERE NOT is_cancel) AS cnt,
           COUNT(*) FILTER (WHERE is_cancel) AS cancels
    FROM public.orders GROUP BY nm_id
),
shadow AS (
    SELECT DISTINCT ON (nm_id) nm_id, is_shadowed, NULLIF(card_rating, 0) AS card_rating
    FROM public.item_ratings ORDER BY nm_id, period_start DESC, period_end DESC
),
fb AS (
    SELECT product_nm_id AS nm_id, COUNT(*) AS cnt FROM public.feedbacks GROUP BY product_nm_id
),
qs AS (
    SELECT product_nm_id AS nm_id, COUNT(*) AS cnt FROM public.questions GROUP BY product_nm_id
),
photos AS (
    SELECT nm_id, COUNT(*) AS cnt FROM public.card_photos GROUP BY nm_id
),
chars AS (
    SELECT nm_id, COUNT(*) AS cnt FROM public.card_characteristics GROUP BY nm_id
),
camp AS (
    SELECT cp.nm_id, COUNT(DISTINCT c.advert_id) AS cnt
    FROM public.campaign_products cp
    JOIN public.campaigns c ON c.advert_id = cp.advert_id
    WHERE c.status = ANY($3::int[])
    GROUP BY cp.nm_id
)
SELECT p.nm_id, p.article, p.title, p.subject_name, p.category_1c, p.season_1c,
       p.name_im, p.created_at, p.description_len, p.has_video,
       sf.d, ff.d, lo.d, COALESCE(lo.cnt, 0), COALESCE(lo.cancels, 0),
       COALESCE(f7.opens, 0), COALESCE(f7.carts, 0),
       f7.orders, f7.days, fo.orders, fo.buyouts, fo.cancels,
       sh.is_shadowed, sh.card_rating,
       COALESCE(ph.cnt, 0), COALESCE(ch.cnt, 0),
       sl.qty, sl.sizes, st.total,
       po.stock_count, po.stock_sum, COALESCE(po.availability, ''),
       sup.d, sup.status_id, sp.avg_position,
       pr.p, pr.club, pr.disc, prp.p, ok.price, okp.price,
       COALESCE(cm.cnt, 0),
       COALESCE(fb.cnt, 0), COALESCE(qs.cnt, 0)
FROM pop p
LEFT JOIN stocks_first sf ON sf.nm_id = p.nm_id
LEFT JOIN funnel_first  ff ON ff.nm_id = p.nm_id
LEFT JOIN lastord       lo ON lo.nm_id = p.nm_id
LEFT JOIN funnel7       f7 ON f7.nm_id = p.nm_id
LEFT JOIN funnel14      fo ON fo.nm_id = p.nm_id
LEFT JOIN shadow        sh ON sh.nm_id = p.nm_id
LEFT JOIN photos        ph ON ph.nm_id = p.nm_id
LEFT JOIN chars         ch ON ch.nm_id = p.nm_id
LEFT JOIN stocks_last   sl ON sl.nm_id = p.nm_id
LEFT JOIN sizes_total   st ON st.nm_id = p.nm_id
LEFT JOIN portal        po ON po.nm_id = p.nm_id
LEFT JOIN supply_last   sup ON sup.nm_id = p.nm_id
	LEFT JOIN search_pos    sp ON sp.nm_id = p.nm_id
	LEFT JOIN prices        pr ON pr.nm_id = p.nm_id
	LEFT JOIN prices_prev   prp ON prp.nm_id = p.nm_id
	LEFT JOIN oek           ok ON ok.good_guid = p.good_guid
	LEFT JOIN oek_prev      okp ON okp.nm_id = p.nm_id
	LEFT JOIN camp          cm ON cm.nm_id = p.nm_id
	LEFT JOIN fb            fb ON fb.nm_id = p.nm_id
	LEFT JOIN qs            qs ON qs.nm_id = p.nm_id
`

// loadRaw — выполняет сырую выборку и сканирует строки. buyoutFrom/today задают
// окно выкупа 14д «вчера без сегодня» ($5/$6 запроса).
func loadRaw(ctx context.Context, db *pgxpool.Pool, cfg *Config, funnelFrom, buyoutFrom, today string) ([]rawRow, error) {
	// Годы коллекции → 2-значные строки; пустой список → NULL (фильтр выключен).
	var yearFilter []string
	for _, y := range cfg.Watch.AllowedYears {
		yearFilter = append(yearFilter, fmt.Sprintf("%02d", y%100))
	}
	if len(yearFilter) == 0 {
		yearFilter = nil
	}
	rows, err := db.Query(ctx, loadRawSQL,
		cfg.Watch.ModelStatusWhitelist, funnelFrom, cfg.Thresholds.CampaignActiveStatuses, yearFilter,
		buyoutFrom, today)
	if err != nil {
		return nil, fmt.Errorf("сырая выборка: %w", err)
	}
	defer rows.Close()

	out := make([]rawRow, 0, 512)
	for rows.Next() {
		var r rawRow
		if err := rows.Scan(
			&r.NmID, &r.Article, &r.Title, &r.Subject, &r.Category1C, &r.Season1C,
			&r.NameIM, &r.CardCreated, &r.DescriptionLen, &r.HasVideo,
			&r.FirstStock, &r.FirstOpen, &r.LastOrder, &r.OrdersTotal, &r.CancelsTotal,
			&r.Opens7d, &r.Carts7d,
			&r.Orders7d, &r.FunnelDays, &r.Orders14, &r.Buyouts14, &r.Cancels14,
			&r.IsShadowed, &r.CardRating,
			&r.PhotoCount, &r.CharCount,
			&r.StockQty, &r.StockSizes, &r.SizesTotal,
			&r.PortalQty, &r.StockValue, &r.PortalAvail,
			&r.LastSupplyDate, &r.LastSupplyStatus, &r.SearchAvgPos,
			&r.PriceWB, &r.PriceClubWB, &r.DiscountPct, &r.PricePrev, &r.PriceOEK, &r.PriceOEKPrev,
			&r.Campaigns,
			&r.Feedbacks, &r.Questions,
		); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// EnrichRow — обогащение сырой строки до финальной: якорь начала продаж, счётчик
// полных дней, сигнал гендира, целостность размерного ряда, гипотеза. Возвращает
// nil, если строка критериям не соответствует (в срез не попадает).
func EnrichRow(r rawRow, cfg *Config, today string) *Row {
	salesStart, anchorSrc := SalesStartCascade(
		deref(r.FirstStock), deref(r.FirstOpen), r.CardCreated)

	lastOrder := deref(r.LastOrder)
	fullDays := FullDaysNoOrders(today, lastOrder, salesStart)

	// Остаток — ТОЛЬКО склады WB (FBO): остаток склада продавца (FBS) не
	// учитывается ни при каких обстоятельствах (решение 29.11 22:10) —
	// карточки с FBO=0 в мониторинг slow_start не попадают.
	wbStock := r.StockQty
	var stock int64
	if wbStock != nil {
		stock = *wbStock
	}

	signal := ClassifySignal(salesStart, fullDays, stock, r.OrdersTotal, &cfg.Watch)
	// Режим популяции (семаудит kb/24, С4): фильтр до любых расчётов — срез дня
	// не содержит «призраков», идемпотентность DELETE+INSERT не затронута.
	if signal == "" || !cfg.Watch.SignalAllowed(signal) {
		return nil
	}

	// Целостность размерного ряда КАРТОЧКИ WB: доступно (с остатком FBO) / всего.
	// Оба сырья одного WB-периметра — правило «сырьё, не производные» соблюдено.
	sizesWB := r.StockSizes
	var availPct *float64
	if sizesWB != nil && r.SizesTotal != nil && *r.SizesTotal > 0 {
		v := 100.0 * float64(*sizesWB) / float64(*r.SizesTotal)
		availPct = &v
	}

	// Критерий входа из презентации ОЭК: доступно ≥51% размеров карточки.
	// NULL (нет размерных данных) не отсекает — «нет данных» ≠ вина товара.
	if min := cfg.Watch.MinSizesRatio; min > 0 && availPct != nil && *availPct/100 < min {
		return nil
	}

	// Метрики v1.1 (чистые функции — см. metrics.go; все «нет данных» = NULL, не 0).
	var orders7 int64 // nil-заказы окна воронки → 0: при funnelDays==nil конверсии всё равно nil
	if r.Orders7d != nil {
		orders7 = *r.Orders7d
	}
	convOC, convCO, convRel := Conversions(r.Opens7d, r.Carts7d, orders7, r.FunnelDays, &cfg.Thresholds)
	buyoutPct := Buyout(r.Orders14, r.Buyouts14, r.Cancels14, cfg.Thresholds.BuyoutMinOrders)
	rate := OrdersRate(r.Orders7d, r.FunnelDays, cfg.Watch.FunnelWindowDays)
	daysLeft := StockDaysLeft(wbStock, rate)
	var fastSell *bool
	if daysLeft != nil {
		v := *daysLeft < float64(cfg.Thresholds.FastSellHorizonDays)
		fastSell = &v
	}
	// «Держит ₽ WB» — потенциальная выручка на маркетплейсе (решение 29.11:
	// главный денежной показатель). Расчёт из двух сырьёв одного WB-периметра
	// (остаток складов WB × розничная цена WB); нет цены или данных остатка = н/д.
	var stockValueWB *int64
	if wbStock != nil && r.PriceWB != nil {
		v := int64(math.Round(float64(*wbStock) * *r.PriceWB))
		stockValueWB = &v
	}

	// Ценовой контекст v2.1 (kb/27): колонки только сырьевые, без производных.
	// «Цена WB менялась 14д» — факт сравнения двух срезов витринной цены;
	// нет любого из них = н/д.
	var priceChanged *bool
	if r.PriceWB != nil && r.PricePrev != nil {
		v := *r.PriceWB != *r.PricePrev
		priceChanged = &v
	}

	// «Переоценка ОЭК 14д» (терминология 30.11): «переоценка» = смена БАЗОВОЙ
	// цены в 1С (тип «Розничная цена ОЭК»), не витринной цены WB. Тот же
	// принцип два-срезного сравнения; нет цены ОЭК или среза −14д = н/д.
	var oekReval *bool
	if r.PriceOEK != nil && r.PriceOEKPrev != nil {
		v := *r.PriceOEK != *r.PriceOEKPrev
		oekReval = &v
	}

	// «Значимый остаток» — по главному показателю («Держит ₽ WB»): оценка
	// товарного отчёта слепа на invalidData-строках и не видит половину денег.
	var p1Significant *bool
	if stockValueWB != nil {
		v := *stockValueWB >= cfg.Thresholds.P1StockValueRub
		p1Significant = &v
	}
	titleBad := TitleBad(r.Title, r.Subject, &cfg.Thresholds)
	criticalCardErr := (r.IsShadowed != nil && *r.IsShadowed) || titleBad
	priority := Priority(p1Significant, criticalCardErr, r.FunnelDays)

	row := &Row{
		SnapshotDate:     today,
		NmID:             r.NmID,
		Category1C:       r.Category1C,
		SubjectWB:        r.Subject,
		Article1C:        r.Article,
		TitleWB:          r.Title,
		Season1C:         r.Season1C,
		SalesStart:       salesStart,
		AnchorSource:     anchorSrc,
		FullDays:         fullDays,
		Signal:           signal,
		LastOrder:        lastOrder,
		OrdersTotal:      r.OrdersTotal,
		CancelsTotal:     r.CancelsTotal,
		Opens7d:          r.Opens7d,
		Carts7d:          r.Carts7d,
		FunnelDays:       r.FunnelDays,
		ConvOpenCart:     convOC,
		ConvCartOrder:    convCO,
		ConvReliability:  convRel,
		BuyoutPct:        buyoutPct,
		BuyoutOrders:     r.Orders14,
		OrdersRate:       rate,
		DaysLeft:         daysLeft,
		FastSellRisk:     fastSell,
		StockValue:       r.StockValue,
		StockValueWB:     stockValueWB,
		P1Significant:    p1Significant,
		Priority:         priority,
		IsShadowed:       r.IsShadowed,
		CardRating:       r.CardRating,
		TitleLen:         len([]rune(r.Title)),
		DescLen:          r.DescriptionLen,
		NameIM1C:         r.NameIM,
		PhotoCount:       r.PhotoCount,
		HasVideo:         r.HasVideo,
		CharCount:        r.CharCount,
		WBStockTotal:     wbStock,
		SizesWB:          sizesWB,
		SizesTotal:       r.SizesTotal,
		SizesAvailPct:    availPct,
		StockAvail:       r.PortalAvail,
		Campaigns:        r.Campaigns,
		Feedbacks:        r.Feedbacks,
		Questions:        r.Questions,
		LastSupplyDate:   r.LastSupplyDate,
		LastSupplyStatus: r.LastSupplyStatus,
		SearchAvgPos:     r.SearchAvgPos,

		PriceWB:         r.PriceWB,
		PriceClubWB:     r.PriceClubWB,
		DiscountPct:     r.DiscountPct,
		PriceOEK:        r.PriceOEK,
		PriceChanged14d: priceChanged,
		OekReval14d:     oekReval,
	}

	// Пороговые флаги конверсий считаются только при достаточной достоверности
	// (reliability = ok): «низкая достоверность» не источник вердикта (П5 семаудита).
	convCOLow := convCO != nil && convRel != nil && *convRel == ReliabilityOK &&
		*convCO < cfg.Thresholds.ConvCartOrderPct
	convOCLow := convOC != nil && convRel != nil && *convRel == ReliabilityOK &&
		r.Opens7d >= int64(cfg.Thresholds.ConvMinOpens) &&
		*convOC < cfg.Thresholds.ConvOpenCartPct

	h := Hypothesis{
		Signal:           signal,
		IsShadowed:       r.IsShadowed,
		Opens7d:          r.Opens7d,
		Carts7d:          r.Carts7d,
		TitleBad:         titleBad,
		PhotoLow:         r.PhotoCount < cfg.Thresholds.PhotoMin,
		SizesAvailLow:    availPct != nil && *availPct/100 < cfg.Thresholds.SizesRatioMin,
		StockTotal:       wbStock,
		Campaigns:        r.Campaigns,
		ConvCartOrderLow: convCOLow,
		ConvOpenCartLow:  convOCLow,
	}
	row.HypoCode, row.TopHypothesis = TopHypothesis(h)
	return row
}

// saveSnapshot — атомарная пересборка среза дня: DELETE + INSERT одной транзакцией
// (при ошибке старый срез остаётся нетронутым). Чанки по 500 строк (конвенция репо).
func saveSnapshot(ctx context.Context, db *pgxpool.Pool, rows []Row) (int, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("tx begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()
	if _, err = tx.Exec(ctx, deleteSnapshotSQL, rows[0].SnapshotDate); err != nil {
		return 0, fmt.Errorf("delete snapshot: %w", err)
	}
	const chunk = 500
	saved := 0
	for start := 0; start < len(rows); start += chunk {
		end := start + chunk
		if end > len(rows) {
			end = len(rows)
		}
		b := &pgx.Batch{}
		for i := start; i < end; i++ {
			r := rows[i]
			b.Queue(insertRowSQL,
				r.SnapshotDate, r.NmID,
				r.Category1C, r.SubjectWB, r.Article1C, r.TitleWB, r.Season1C,
				nullIfEmpty(r.SalesStart), r.AnchorSource, r.FullDays, r.Signal,
				nullIfEmpty(r.LastOrder),
				r.OrdersTotal, r.CancelsTotal, r.Opens7d, r.Carts7d,
				r.IsShadowed, r.CardRating, r.TitleLen, r.DescLen, r.NameIM1C, r.PhotoCount,
				r.HasVideo, r.CharCount,
				r.WBStockTotal, r.SizesWB, r.SizesTotal, r.SizesAvailPct,
				r.LastSupplyDate, r.LastSupplyStatus, r.SearchAvgPos,
				r.PriceWB, r.PriceClubWB, r.DiscountPct, r.PriceOEK, r.PriceChanged14d, r.OekReval14d,
				r.StockAvail, r.Campaigns,
				r.TopHypothesis,
				r.Feedbacks, r.Questions,
				r.FunnelDays, r.ConvOpenCart, r.ConvCartOrder, r.ConvReliability,
				r.BuyoutPct, r.BuyoutOrders,
				r.OrdersRate, r.DaysLeft, r.FastSellRisk,
				r.StockValue, r.StockValueWB, r.P1Significant, r.Priority)
		}
		if err = tx.SendBatch(ctx, b).Close(); err != nil {
			return 0, fmt.Errorf("insert chunk %d: %w", start, err)
		}
		saved += end - start
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("tx commit: %w", err)
	}
	return saved, nil
}

// trimRetention — удалить срезы старше retentionDays; возвращает число удалённых.
func trimRetention(ctx context.Context, db *pgxpool.Pool, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := time.Now().In(mskTZ).AddDate(0, 0, -retentionDays).Format(dateLayout)
	ct, err := db.Exec(ctx, trimRetentionSQL, cutoff)
	if err != nil {
		return 0, fmt.Errorf("retention delete: %w", err)
	}
	return ct.RowsAffected(), nil
}

// photoURL — tm/big первой фотографии карточки (для миниатюры и ссылки).
type photoURL struct {
	TM  string
	Big string
}

// loadPhotoURLs — URL первых фото для списка nmID (после фильтрации вотчлиста).
func loadPhotoURLs(ctx context.Context, db *pgxpool.Pool, nmIDs []int64) (map[int64]photoURL, error) {
	if len(nmIDs) == 0 {
		return map[int64]photoURL{}, nil
	}
	rows, err := db.Query(ctx, `
		SELECT nm_id, tm, big FROM public.card_photos
		WHERE id IN (SELECT MIN(id) FROM public.card_photos WHERE nm_id = ANY($1) GROUP BY nm_id)`,
		nmIDs)
	if err != nil {
		return nil, fmt.Errorf("photo urls: %w", err)
	}
	defer rows.Close()

	out := make(map[int64]photoURL, len(nmIDs))
	for rows.Next() {
		var nm int64
		var u photoURL
		if err := rows.Scan(&nm, &u.TM, &u.Big); err != nil {
			return nil, fmt.Errorf("photo scan: %w", err)
		}
		out[nm] = u
	}
	return out, rows.Err()
}

// coverage — свежесть источников для шапки и fail-fast (как coverageSQL в
// size-availability: пустой источник роняет прогон ДО пустого среза).
type coverage struct {
	StocksDate    string // последний срез stocks_daily_warehouses
	StocksQtyRows int64  // строк с quantity>0 в последнем срезе stocks
	SuppliesGoods int64  // строк supply_goods (история поставок)
	SuppliesDate  string // самая поздняя create_date поставок
	CardSizes     int64  // строк card_sizes (знаменатель целостности ряда)
	ProductPrices int64  // строк product_prices (сырьё цен + множитель денег)
	Cards         int64
}

// loadCoverage — проверка источников v2.0: складской остаток WB (единственный
// источник популяции), история поставок и размерные ряды карточек. Пустой
// источник молча дал бы вырожденный срез — роняем прогон с внятной причиной.
func loadCoverage(ctx context.Context, db *pgxpool.Pool) (coverage, error) {
	var c coverage
	err := db.QueryRow(ctx, `
		SELECT
		  (SELECT COALESCE(MAX(snapshot_date), '') FROM public.stocks_daily_warehouses),
		  (SELECT COUNT(*) FROM public.stocks_daily_warehouses
		     WHERE snapshot_date = (SELECT MAX(snapshot_date) FROM public.stocks_daily_warehouses)
		       AND quantity > 0),
		  (SELECT COUNT(*) FROM public.supply_goods),
		  (SELECT COALESCE(MAX(substring(create_date FROM 1 FOR 10)), '') FROM public.supplies),
		  (SELECT COUNT(*) FROM public.card_sizes),
		  (SELECT COUNT(*) FROM public.product_prices),
		  (SELECT COUNT(*) FROM public.cards)`).
		Scan(&c.StocksDate, &c.StocksQtyRows, &c.SuppliesGoods, &c.SuppliesDate, &c.CardSizes, &c.ProductPrices, &c.Cards)
	if err != nil {
		return c, fmt.Errorf("coverage: %w", err)
	}
	if c.StocksDate == "" || c.StocksQtyRows == 0 {
		return c, fmt.Errorf(
			"складской остаток WB пуст (stocks_daily_warehouses, срез %q): ночной конвейер не доехал — прогон смысла не имеет",
			c.StocksDate)
	}
	if c.SuppliesGoods == 0 {
		return c, fmt.Errorf("история поставок пуста (supply_goods): загрузчик поставок не отработал — колонка «Посл. поставка» будет вся н/д")
	}
	if c.CardSizes == 0 {
		return c, fmt.Errorf("размерные ряды карточек пусты (card_sizes): критерий входа ≥51%% ряда деградирует — прогон остановлен")
	}
	if c.ProductPrices == 0 {
		return c, fmt.Errorf("цены WB пусты (product_prices): загрузчик цен не отработал — колонки цен и «Держит ₽ WB» будут н/д")
	}
	return c, nil
}

// deref — значение указателя или ” (для TEXT-дат).
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// nullIfEmpty — пустая строка → NULL для записи в БД.
func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
