// query.go — чтение последнего среза analytical.card_health_daily + фото.
//
// Один запрос среза (все колонки, кроме updated_at) + один запрос фото
// (public.card_photos, первая по id). Ничего не пишется: утилита read-only.
package main

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// snapshotSQL — последний срез целиком (рендер-колонки v2.0 + ценовой контекст
// v2.1: price_wb/price_club_wb/discount_pct/price_oek/price_changed_14d +
// v2.2 oek_reval_14d — терминология переоценки 30.11).
// Тех-поля среза (last_order_date, funnel_days_7d, контент-количества,
// p1_significant_stock) дашборду не нужны — не читаются; размерный каскад 1С
// удалён миграцией v2.0. Порядок сортировки — как у xlsx источника (sortRows):
// сначала хуже (больше дней без заказов), внутри — по категории/артикулу.
// Дашборд сортирует на клиенте, но payload выходит пресортированным
// (дефолт-вид совпадает с xlsx).
const snapshotSQL = `
SELECT
    nm_id, category_1c, subject_wb, article_1c, title_wb, season_1c,
    sales_start_date, anchor_source, full_days_no_orders, signal,
    orders_total, cancels_total, opens_7d, carts_7d,
    is_shadowed, card_rating, name_im_1c,
    wb_stock_total, sizes_wb_in_stock, sizes_total, sizes_avail_pct,
    last_supply_date, last_supply_status, search_avg_pos,
    stock_availability, campaigns_active,
    feedbacks_count, questions_count,
    conv_open_cart_7d, conv_cart_order_7d, conv_reliability,
    buyout_pct_14d, buyout_orders_14d,
    orders_rate_7d, stock_days_left, fast_sell_risk,
    stock_value_rub, stock_value_wb_rub, priority,
    price_wb, price_club_wb, discount_pct, price_oek, price_changed_14d, oek_reval_14d,
    top_hypothesis
FROM analytical.card_health_daily
WHERE snapshot_date = (SELECT MAX(snapshot_date) FROM analytical.card_health_daily)
ORDER BY full_days_no_orders DESC, category_1c, article_1c`

// photosSQL — tm/big/c246x328 первой фотографии карточки (та же механика, что
// photoURL в card-early-diagnostics: MIN(id) на nm_id; c246 — для HTML-колонки:
// tm 75×100 в ячейке 46px мылится, c246 чёткий при том же CDN).
const photosSQL = `
SELECT nm_id, tm, big, c246x328 FROM public.card_photos
WHERE id IN (SELECT MIN(id) FROM public.card_photos WHERE nm_id = ANY($1) GROUP BY nm_id)`

// snapshotDateSQL — дата последнего среза (для шапки и имени файла).
const snapshotDateSQL = `SELECT MAX(snapshot_date) FROM analytical.card_health_daily`

// loadSnapshot читает последний срез и возвращает (дата, строки).
func loadSnapshot(ctx context.Context, db *pgxpool.Pool) (string, []SnapshotRow, error) {
	var snapshotDate string
	if err := db.QueryRow(ctx, snapshotDateSQL).Scan(&snapshotDate); err != nil {
		return "", nil, fmt.Errorf("дата среза: %w", err)
	}

	rows, err := db.Query(ctx, snapshotSQL)
	if err != nil {
		return "", nil, fmt.Errorf("срез card_health_daily: %w", err)
	}
	defer rows.Close()

	out := make([]SnapshotRow, 0, 1024)
	for rows.Next() {
		var r SnapshotRow
		if err := rows.Scan(
			&r.NmID, &r.Category1C, &r.SubjectWB, &r.Article1C, &r.TitleWB, &r.Season1C,
			&r.SalesStart, &r.AnchorSource, &r.FullDays, &r.Signal,
			&r.OrdersTotal, &r.CancelsTotal, &r.Opens7d, &r.Carts7d,
			&r.IsShadowed, &r.CardRating, &r.NameIM1C,
			&r.WBStockTotal, &r.SizesWB, &r.SizesTotal, &r.SizesAvailPct,
			&r.LastSupplyDate, &r.LastSupplyStatus, &r.SearchAvgPosDB,
			&r.StockAvail, &r.Campaigns,
			&r.Feedbacks, &r.Questions,
			&r.ConvOpenCart, &r.ConvCartOrder, &r.ConvReliability,
			&r.BuyoutPct, &r.BuyoutOrders,
			&r.OrdersRate, &r.DaysLeft, &r.FastSellRisk,
			&r.StockValue, &r.StockValueWB, &r.Priority,
			&r.PriceWB, &r.PriceClubWB, &r.DiscountPct, &r.PriceOEK, &r.PriceChanged14d, &r.OekReval14d,
			&r.TopHypothesis,
		); err != nil {
			return "", nil, fmt.Errorf("scan среза: %w", err)
		}
		out = append(out, r)
	}
	return snapshotDate, out, rows.Err()
}

// photoURLs — URL первой фотографии карточки: миниатюра (предпочтён c246x328,
// fallback tm) и полноразмерная big.
type photoURLs struct {
	Thumb string
	Big   string
}

// promoViewsSQL — показы кампаний карточки за 7д (сумма views всех кампаний,
// где состоит nm; сырьё campaign_stats_daily ⋈ campaign_products; окно как у
// воронки). Нет кампаний/статистики → строки нет → н/д.
const promoViewsSQL = `
SELECT cp.nm_id, SUM(cs.views)
FROM public.campaign_products cp
JOIN public.campaign_stats_daily cs ON cs.advert_id = cp.advert_id
WHERE cp.nm_id = ANY($1) AND cs.stats_date >= $2
GROUP BY cp.nm_id`

// searchVisSQL — «видимость в поиске» последнего среза search_positions_daily
// (nightly search-vis): доля видимости, число кластеров топ-100, средняя
// позиция. Карточки вне срезов поиска → строк нет → н/д («если есть»).
const searchVisSQL = `
SELECT nm_id, visibility, cluster_first_hundred, avg_position
FROM public.search_positions_daily
WHERE snapshot_date = (SELECT MAX(snapshot_date) FROM public.search_positions_daily)
  AND nm_id = ANY($1)`

// searchVis — метрики видимости в поиске для одной карточки.
type searchVis struct {
	Visibility float64 // доля 0..1
	Top100     int64   // кластеров в первой сотне
	AvgPos     float64 // средняя позиция
}

// loadPromoViews — показы кампаний за 7д по набору nm.
func loadPromoViews(ctx context.Context, db *pgxpool.Pool, nmIDs []int64, fromDate string) (map[int64]int64, error) {
	result := make(map[int64]int64, len(nmIDs))
	if len(nmIDs) == 0 {
		return result, nil
	}
	rows, err := db.Query(ctx, promoViewsSQL, nmIDs, fromDate)
	if err != nil {
		return nil, fmt.Errorf("campaign_stats_daily: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var nm, views int64
		if err := rows.Scan(&nm, &views); err != nil {
			return nil, fmt.Errorf("scan promo views: %w", err)
		}
		result[nm] = views
	}
	return result, rows.Err()
}

// loadSearchVis — видимость в поиске (последний срез) по набору nm.
func loadSearchVis(ctx context.Context, db *pgxpool.Pool, nmIDs []int64) (map[int64]searchVis, error) {
	result := make(map[int64]searchVis, len(nmIDs))
	if len(nmIDs) == 0 {
		return result, nil
	}
	rows, err := db.Query(ctx, searchVisSQL, nmIDs)
	if err != nil {
		return nil, fmt.Errorf("search_positions_daily: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var nm int64
		var v searchVis
		if err := rows.Scan(&nm, &v.Visibility, &v.Top100, &v.AvgPos); err != nil {
			return nil, fmt.Errorf("scan search vis: %w", err)
		}
		result[nm] = v
	}
	return result, rows.Err()
}

// loadPhotos — URL первой фотографии для набора nm (CDN WB).
func loadPhotos(ctx context.Context, db *pgxpool.Pool, nmIDs []int64) (map[int64]photoURLs, error) {
	result := make(map[int64]photoURLs, len(nmIDs))
	if len(nmIDs) == 0 {
		return result, nil
	}
	rows, err := db.Query(ctx, photosSQL, nmIDs)
	if err != nil {
		return nil, fmt.Errorf("card_photos: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var nm int64
		var tm, big, c246 string
		if err := rows.Scan(&nm, &tm, &big, &c246); err != nil {
			return nil, fmt.Errorf("scan card_photos: %w", err)
		}
		thumb := c246
		if thumb == "" {
			thumb = tm
		}
		result[nm] = photoURLs{Thumb: thumb, Big: big}
	}
	return result, rows.Err()
}
