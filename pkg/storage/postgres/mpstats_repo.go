package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilkoid/poncho-ai/pkg/mpstats"
)

// Compile-time assertion: PgMpStatsRepo implements mpstats.Writer.
var _ mpstats.Writer = (*PgMpStatsRepo)(nil)

// PgMpStatsRepo implements mpstats.Writer for PostgreSQL (wb_data_prod/test).
type PgMpStatsRepo struct {
	pool *pgxpool.Pool
}

// NewPgMpStatsRepo creates a new MPStats repository.
func NewPgMpStatsRepo(pool *pgxpool.Pool) *PgMpStatsRepo {
	return &PgMpStatsRepo{pool: pool}
}

// InitSchema создаёт mpstats-таблицы (идемпотентно).
func (r *PgMpStatsRepo) InitSchema(ctx context.Context) error {
	return initMpStatsSchema(ctx, r.pool)
}

const (
	pgMpStatsSubjectsChunk         = 500
	pgMpStatsDailyChunk            = 500
	pgMpStatsItemsChunk            = 100 // широкие строки (63 колонки с raw JSONB)
	pgMpStatsSellersChunk          = 500 // строка уже items (200 строк × кап ручки)
	insertMpStatsSubjectsPrefixSQL = `INSERT INTO mpstats_subjects (
    mpstats_subject_id, name, base_name, category, first_date,
    commision_fbo, commision_fbs, purchase, purchase_after_return,
    items, items_new, items_with_sells, brands, sellers,
    sales, sales_estimated, revenue, revenue_estimated,
    median_price_final, avg_price_final, turnover_in_days, lost_profit, raw
) VALUES `
	insertMpStatsSubjectsOnConflictSQL = `
ON CONFLICT (mpstats_subject_id) DO UPDATE SET
    name                  = EXCLUDED.name,
    base_name             = EXCLUDED.base_name,
    category              = EXCLUDED.category,
    first_date            = EXCLUDED.first_date,
    commision_fbo         = EXCLUDED.commision_fbo,
    commision_fbs         = EXCLUDED.commision_fbs,
    purchase              = EXCLUDED.purchase,
    purchase_after_return = EXCLUDED.purchase_after_return,
    items                 = EXCLUDED.items,
    items_new             = EXCLUDED.items_new,
    items_with_sells      = EXCLUDED.items_with_sells,
    brands                = EXCLUDED.brands,
    sellers               = EXCLUDED.sellers,
    sales                 = EXCLUDED.sales,
    sales_estimated       = EXCLUDED.sales_estimated,
    revenue               = EXCLUDED.revenue,
    revenue_estimated     = EXCLUDED.revenue_estimated,
    median_price_final    = EXCLUDED.median_price_final,
    avg_price_final       = EXCLUDED.avg_price_final,
    turnover_in_days      = EXCLUDED.turnover_in_days,
    lost_profit           = EXCLUDED.lost_profit,
    raw                   = EXCLUDED.raw,
    updated_at            = now()`
	pgMpStatsSubjectsCols = 23

	insertMpStatsMatchPrefixSQL = `INSERT INTO mpstats_subject_match (
    subject_name, mpstats_subject_id, mpstats_subject_name, match_type, detail
) VALUES `
	insertMpStatsMatchOnConflictSQL = `
ON CONFLICT (subject_name) DO UPDATE SET
    mpstats_subject_id   = EXCLUDED.mpstats_subject_id,
    mpstats_subject_name = EXCLUDED.mpstats_subject_name,
    match_type           = EXCLUDED.match_type,
    detail               = EXCLUDED.detail,
    updated_at           = now()`
	pgMpStatsMatchCols = 5

	insertMpStatsDailyPrefixSQL = `INSERT INTO mpstats_subject_daily (
    subject_id, period_date,
    sales, revenue, revenue_estimated, revenue_estimated_before_spp,
    balance, balance_price, avg_price, avg_sale_price,
    items, items_with_sells, brands, brands_with_sells,
    sellers, sellers_with_sells, comments, rating, raw
) VALUES `
	insertMpStatsDailyOnConflictSQL = `
ON CONFLICT (subject_id, period_date) DO UPDATE SET
    sales                        = EXCLUDED.sales,
    revenue                      = EXCLUDED.revenue,
    revenue_estimated            = EXCLUDED.revenue_estimated,
    revenue_estimated_before_spp = EXCLUDED.revenue_estimated_before_spp,
    balance                      = EXCLUDED.balance,
    balance_price                = EXCLUDED.balance_price,
    avg_price                    = EXCLUDED.avg_price,
    avg_sale_price               = EXCLUDED.avg_sale_price,
    items                        = EXCLUDED.items,
    items_with_sells             = EXCLUDED.items_with_sells,
    brands                       = EXCLUDED.brands,
    brands_with_sells            = EXCLUDED.brands_with_sells,
    sellers                      = EXCLUDED.sellers,
    sellers_with_sells           = EXCLUDED.sellers_with_sells,
    comments                     = EXCLUDED.comments,
    rating                       = EXCLUDED.rating,
    raw                          = EXCLUDED.raw,
    updated_at                   = now()`
	pgMpStatsDailyCols = 19

	insertMpStatsSellersPrefixSQL = `INSERT INTO mpstats_subject_sellers (
    subject_id, snapshot_date, seller_id, position, name, inn,
    items, items_with_sells, items_with_sells_percent,
    brands, brands_with_sells, brands_with_sells_percent,
    sales, sales_estimated, revenue, revenue_estimated, revenue_estimated_before_spp,
    sales_per_items_average, sales_per_items_with_sells_average,
    revenue_per_items_average, revenue_per_items_with_sells_average,
    balance, balance_price, avg_price, rating, comments, raw
) VALUES `
	insertMpStatsSellersOnConflictSQL = `
ON CONFLICT (subject_id, snapshot_date, seller_id) DO UPDATE SET
    position                     = EXCLUDED.position,
    name                         = EXCLUDED.name,
    inn                          = EXCLUDED.inn,
    items                        = EXCLUDED.items,
    items_with_sells             = EXCLUDED.items_with_sells,
    items_with_sells_percent     = EXCLUDED.items_with_sells_percent,
    brands                       = EXCLUDED.brands,
    brands_with_sells            = EXCLUDED.brands_with_sells,
    brands_with_sells_percent    = EXCLUDED.brands_with_sells_percent,
    sales                        = EXCLUDED.sales,
    sales_estimated              = EXCLUDED.sales_estimated,
    revenue                      = EXCLUDED.revenue,
    revenue_estimated            = EXCLUDED.revenue_estimated,
    revenue_estimated_before_spp = EXCLUDED.revenue_estimated_before_spp,
    sales_per_items_average      = EXCLUDED.sales_per_items_average,
    sales_per_items_with_sells_average = EXCLUDED.sales_per_items_with_sells_average,
    revenue_per_items_average    = EXCLUDED.revenue_per_items_average,
    revenue_per_items_with_sells_average = EXCLUDED.revenue_per_items_with_sells_average,
    balance                      = EXCLUDED.balance,
    balance_price                = EXCLUDED.balance_price,
    avg_price                    = EXCLUDED.avg_price,
    rating                       = EXCLUDED.rating,
    comments                     = EXCLUDED.comments,
    raw                          = EXCLUDED.raw,
    updated_at                   = now()`
	pgMpStatsSellersCols = 27

	insertMpStatsKeywordsPrefixSQL = `INSERT INTO mpstats_subject_keywords (
    subject_id, snapshot_date, keyword, query_cluster,
    count, wb_count, items_count,
    opencard, addtocard, opentocart, itemwithorder, conversion, subjectwithorder,
    period_start, period_end, raw
) VALUES `
	insertMpStatsKeywordsOnConflictSQL = `
ON CONFLICT (subject_id, snapshot_date, keyword) DO UPDATE SET
    query_cluster     = EXCLUDED.query_cluster,
    count             = EXCLUDED.count,
    wb_count          = EXCLUDED.wb_count,
    items_count       = EXCLUDED.items_count,
    opencard          = EXCLUDED.opencard,
    addtocard         = EXCLUDED.addtocard,
    opentocart        = EXCLUDED.opentocart,
    itemwithorder     = EXCLUDED.itemwithorder,
    conversion        = EXCLUDED.conversion,
    subjectwithorder  = EXCLUDED.subjectwithorder,
    period_start      = EXCLUDED.period_start,
    period_end        = EXCLUDED.period_end,
    raw               = EXCLUDED.raw,
    updated_at        = now()`
	pgMpStatsKeywordsCols  = 16
	pgMpStatsKeywordsChunk = 500 // строки компактные (~256 Б raw), 16 колонок

	insertMpStatsItemsPrefixSQL = `INSERT INTO mpstats_subject_items (
    subject_id, snapshot_date, nm_id, itemid, period_start, period_end,
    name, brand, seller, supplier_id, country, sku_first_date,
    final_price, final_price_average, final_price_min, final_price_max, final_price_median,
    basic_sale, basic_price, promo_sale, client_sale, client_price, start_price, wallet_price,
    balance, is_balance_capped, balance_fbs, days_in_stock, days_in_site, days_with_sales,
    sales, revenue, revenue_estimated, revenue_estimated_before_spp, spp_avg,
    lost_profit, lost_profit_percent, comments, comments_for_period, rating, comments_valuation,
    turnover_days, turnover_once, search_visibility, search_position_avg, search_words_count,
    category_position, category_position_avg, commission_fbo, commission_fbs, is_fbs, raw
) VALUES `
	insertMpStatsItemsOnConflictSQL = `
ON CONFLICT (subject_id, snapshot_date, nm_id) DO UPDATE SET
    itemid                    = EXCLUDED.itemid,
    period_start              = EXCLUDED.period_start,
    period_end                = EXCLUDED.period_end,
    name                      = EXCLUDED.name,
    brand                     = EXCLUDED.brand,
    seller                    = EXCLUDED.seller,
    supplier_id               = EXCLUDED.supplier_id,
    country                   = EXCLUDED.country,
    sku_first_date            = EXCLUDED.sku_first_date,
    final_price               = EXCLUDED.final_price,
    final_price_average       = EXCLUDED.final_price_average,
    final_price_min           = EXCLUDED.final_price_min,
    final_price_max           = EXCLUDED.final_price_max,
    final_price_median        = EXCLUDED.final_price_median,
    basic_sale                = EXCLUDED.basic_sale,
    basic_price               = EXCLUDED.basic_price,
    promo_sale                = EXCLUDED.promo_sale,
    client_sale               = EXCLUDED.client_sale,
    client_price              = EXCLUDED.client_price,
    start_price               = EXCLUDED.start_price,
    wallet_price              = EXCLUDED.wallet_price,
    balance                   = EXCLUDED.balance,
    is_balance_capped         = EXCLUDED.is_balance_capped,
    balance_fbs               = EXCLUDED.balance_fbs,
    days_in_stock             = EXCLUDED.days_in_stock,
    days_in_site              = EXCLUDED.days_in_site,
    days_with_sales           = EXCLUDED.days_with_sales,
    sales                     = EXCLUDED.sales,
    revenue                   = EXCLUDED.revenue,
    revenue_estimated         = EXCLUDED.revenue_estimated,
    revenue_estimated_before_spp = EXCLUDED.revenue_estimated_before_spp,
    spp_avg                   = EXCLUDED.spp_avg,
    lost_profit               = EXCLUDED.lost_profit,
    lost_profit_percent       = EXCLUDED.lost_profit_percent,
    comments                  = EXCLUDED.comments,
    comments_for_period       = EXCLUDED.comments_for_period,
    rating                    = EXCLUDED.rating,
    comments_valuation        = EXCLUDED.comments_valuation,
    turnover_days             = EXCLUDED.turnover_days,
    turnover_once             = EXCLUDED.turnover_once,
    search_visibility         = EXCLUDED.search_visibility,
    search_position_avg       = EXCLUDED.search_position_avg,
    search_words_count        = EXCLUDED.search_words_count,
    category_position         = EXCLUDED.category_position,
    category_position_avg     = EXCLUDED.category_position_avg,
    commission_fbo            = EXCLUDED.commission_fbo,
    commission_fbs            = EXCLUDED.commission_fbs,
    is_fbs                    = EXCLUDED.is_fbs,
    raw                       = EXCLUDED.raw,
    updated_at                = now()`
	pgMpStatsItemsCols = 52

	insertMpStatsCategoriesPrefixSQL = `INSERT INTO mpstats_categories (
    category_path, revenue, revenue_previous, sales, sales_previous,
    items, items_previous, items_with_sales, brands, sellers,
    snapshot_date, raw
) VALUES `
	insertMpStatsCategoriesOnConflictSQL = `
ON CONFLICT (category_path) DO UPDATE SET
    revenue           = EXCLUDED.revenue,
    revenue_previous  = EXCLUDED.revenue_previous,
    sales             = EXCLUDED.sales,
    sales_previous    = EXCLUDED.sales_previous,
    items             = EXCLUDED.items,
    items_previous    = EXCLUDED.items_previous,
    items_with_sales  = EXCLUDED.items_with_sales,
    brands            = EXCLUDED.brands,
    sellers           = EXCLUDED.sellers,
    snapshot_date     = EXCLUDED.snapshot_date,
    raw               = EXCLUDED.raw,
    updated_at        = now()`
	pgMpStatsCategoriesCols  = 12
	pgMpStatsCategoriesChunk = 500

	insertMpStatsSubjectCategoriesPrefixSQL = `INSERT INTO mpstats_subject_categories (
    subject_id, snapshot_date, category_path, rank, period_start, period_end,
    items, items_with_sells, items_with_sells_percent,
    brands, brands_with_sells, brands_with_sells_percent,
    sellers, sellers_with_sells, sellers_with_sells_percent,
    sales, sales_estimated, revenue, revenue_estimated, revenue_estimated_before_spp,
    sales_per_items_average, sales_per_items_with_sells_average,
    revenue_per_items_average, revenue_per_items_with_sells_average,
    avg_price, rating, comments, raw
) VALUES `
	insertMpStatsSubjectCategoriesOnConflictSQL = `
ON CONFLICT (subject_id, snapshot_date, category_path) DO UPDATE SET
    rank                              = EXCLUDED.rank,
    period_start                      = EXCLUDED.period_start,
    period_end                        = EXCLUDED.period_end,
    items                             = EXCLUDED.items,
    items_with_sells                  = EXCLUDED.items_with_sells,
    items_with_sells_percent          = EXCLUDED.items_with_sells_percent,
    brands                            = EXCLUDED.brands,
    brands_with_sells                 = EXCLUDED.brands_with_sells,
    brands_with_sells_percent         = EXCLUDED.brands_with_sells_percent,
    sellers                           = EXCLUDED.sellers,
    sellers_with_sells                = EXCLUDED.sellers_with_sells,
    sellers_with_sells_percent        = EXCLUDED.sellers_with_sells_percent,
    sales                             = EXCLUDED.sales,
    sales_estimated                   = EXCLUDED.sales_estimated,
    revenue                           = EXCLUDED.revenue,
    revenue_estimated                 = EXCLUDED.revenue_estimated,
    revenue_estimated_before_spp      = EXCLUDED.revenue_estimated_before_spp,
    sales_per_items_average           = EXCLUDED.sales_per_items_average,
    sales_per_items_with_sells_average = EXCLUDED.sales_per_items_with_sells_average,
    revenue_per_items_average         = EXCLUDED.revenue_per_items_average,
    revenue_per_items_with_sells_average = EXCLUDED.revenue_per_items_with_sells_average,
    avg_price                         = EXCLUDED.avg_price,
    rating                            = EXCLUDED.rating,
    comments                          = EXCLUDED.comments,
    raw                               = EXCLUDED.raw,
    updated_at                        = now()`
	pgMpStatsSubjectCategoriesCols  = 28
	pgMpStatsSubjectCategoriesChunk = 500

	insertMpStatsCategoryDailyPrefixSQL = `INSERT INTO mpstats_category_daily (
    category_path, period_date,
    sales, sales_estimated, revenue, revenue_estimated, revenue_estimated_before_spp,
    balance, balance_price, avg_price, avg_sale_price,
    items, items_with_sells, brands, brands_with_sells,
    sellers, sellers_with_sells, comments, rating, raw
) VALUES `
	insertMpStatsCategoryDailyOnConflictSQL = `
ON CONFLICT (category_path, period_date) DO UPDATE SET
    sales                        = EXCLUDED.sales,
    sales_estimated              = EXCLUDED.sales_estimated,
    revenue                      = EXCLUDED.revenue,
    revenue_estimated            = EXCLUDED.revenue_estimated,
    revenue_estimated_before_spp = EXCLUDED.revenue_estimated_before_spp,
    balance                      = EXCLUDED.balance,
    balance_price                = EXCLUDED.balance_price,
    avg_price                    = EXCLUDED.avg_price,
    avg_sale_price               = EXCLUDED.avg_sale_price,
    items                        = EXCLUDED.items,
    items_with_sells             = EXCLUDED.items_with_sells,
    brands                       = EXCLUDED.brands,
    brands_with_sells            = EXCLUDED.brands_with_sells,
    sellers                      = EXCLUDED.sellers,
    sellers_with_sells           = EXCLUDED.sellers_with_sells,
    comments                     = EXCLUDED.comments,
    rating                       = EXCLUDED.rating,
    raw                          = EXCLUDED.raw,
    updated_at                   = now()`
	pgMpStatsCategoryDailyCols  = 20
	pgMpStatsCategoryDailyChunk = 500

	insertMpStatsCategorySellersPrefixSQL = `INSERT INTO mpstats_category_sellers (
    category_path, snapshot_date, seller_id, position, name, inn,
    items, items_with_sells, items_with_sells_percent,
    brands, brands_with_sells, brands_with_sells_percent,
    sales, sales_estimated, revenue, revenue_estimated, revenue_estimated_before_spp,
    sales_per_items_average, sales_per_items_with_sells_average,
    revenue_per_items_average, revenue_per_items_with_sells_average,
    balance, balance_price, avg_price, rating, comments, raw
) VALUES `
	insertMpStatsCategorySellersOnConflictSQL = `
ON CONFLICT (category_path, snapshot_date, seller_id) DO UPDATE SET
    position                     = EXCLUDED.position,
    name                         = EXCLUDED.name,
    inn                          = EXCLUDED.inn,
    items                        = EXCLUDED.items,
    items_with_sells             = EXCLUDED.items_with_sells,
    items_with_sells_percent     = EXCLUDED.items_with_sells_percent,
    brands                       = EXCLUDED.brands,
    brands_with_sells            = EXCLUDED.brands_with_sells,
    brands_with_sells_percent    = EXCLUDED.brands_with_sells_percent,
    sales                        = EXCLUDED.sales,
    sales_estimated              = EXCLUDED.sales_estimated,
    revenue                      = EXCLUDED.revenue,
    revenue_estimated            = EXCLUDED.revenue_estimated,
    revenue_estimated_before_spp = EXCLUDED.revenue_estimated_before_spp,
    sales_per_items_average      = EXCLUDED.sales_per_items_average,
    sales_per_items_with_sells_average = EXCLUDED.sales_per_items_with_sells_average,
    revenue_per_items_average    = EXCLUDED.revenue_per_items_average,
    revenue_per_items_with_sells_average = EXCLUDED.revenue_per_items_with_sells_average,
    balance                      = EXCLUDED.balance,
    balance_price                = EXCLUDED.balance_price,
    avg_price                    = EXCLUDED.avg_price,
    rating                       = EXCLUDED.rating,
    comments                     = EXCLUDED.comments,
    raw                          = EXCLUDED.raw,
    updated_at                   = now()`
	pgMpStatsCategorySellersCols  = 27
	pgMpStatsCategorySellersChunk = 200 // широкие строки с raw (graph_*)

	insertMpStatsAliasesPrefixSQL = `INSERT INTO mpstats_category_aliases (
    promo_path, clean_path
) VALUES `
	insertMpStatsAliasesOnConflictSQL = `
ON CONFLICT (promo_path) DO UPDATE SET
    clean_path = EXCLUDED.clean_path,
    updated_at = now()`
	pgMpStatsAliasesCols  = 2
	pgMpStatsAliasesChunk = 500

	insertMpStatsKeywordFrequencyPrefixSQL = `INSERT INTO mpstats_keyword_frequency (
    keyword, date, frequency
) VALUES `
	insertMpStatsKeywordFrequencyOnConflictSQL = `
ON CONFLICT (keyword, date) DO UPDATE SET
    frequency  = EXCLUDED.frequency,
    fetched_at = now()`
	pgMpStatsKeywordFrequencyCols  = 3
	pgMpStatsKeywordFrequencyChunk = 500

	insertMpStatsItemKeywordsPrefixSQL = `INSERT INTO mpstats_item_keywords (
    nm_id, snapshot_date, query, query_cluster,
    count, wb_count, wb_cluster_count, total_found,
    avg_position, avg_ad_position, avg_organic_position, result_avg_position,
    opencard, addtocard, opentocart, itemwithorder, conversion, subjectwithorder,
    words_total, pages_fetched
) VALUES `
	insertMpStatsItemKeywordsOnConflictSQL = `
ON CONFLICT (nm_id, snapshot_date, query) DO UPDATE SET
    query_cluster        = EXCLUDED.query_cluster,
    count                = EXCLUDED.count,
    wb_count             = EXCLUDED.wb_count,
    wb_cluster_count     = EXCLUDED.wb_cluster_count,
    total_found          = EXCLUDED.total_found,
    avg_position         = EXCLUDED.avg_position,
    avg_ad_position      = EXCLUDED.avg_ad_position,
    avg_organic_position = EXCLUDED.avg_organic_position,
    result_avg_position  = EXCLUDED.result_avg_position,
    opencard             = EXCLUDED.opencard,
    addtocard            = EXCLUDED.addtocard,
    opentocart           = EXCLUDED.opentocart,
    itemwithorder        = EXCLUDED.itemwithorder,
    conversion           = EXCLUDED.conversion,
    subjectwithorder     = EXCLUDED.subjectwithorder,
    words_total          = EXCLUDED.words_total,
    pages_fetched        = EXCLUDED.pages_fetched,
    updated_at           = now()`
	pgMpStatsItemKeywordsCols  = 20
	pgMpStatsItemKeywordsChunk = 500

	insertMpStatsItemPositionsPrefixSQL = `INSERT INTO mpstats_item_keyword_positions (
    nm_id, snapshot_date, query, date,
    position, ad_cpm, ad_original_position, ad_type, ad_position, organic_position,
    wb_count, wb_cluster_count, total_found, traffic
) VALUES `
	insertMpStatsItemPositionsOnConflictSQL = `
ON CONFLICT (nm_id, snapshot_date, query, date) DO UPDATE SET
    position             = EXCLUDED.position,
    ad_cpm               = EXCLUDED.ad_cpm,
    ad_original_position = EXCLUDED.ad_original_position,
    ad_type              = EXCLUDED.ad_type,
    ad_position          = EXCLUDED.ad_position,
    organic_position     = EXCLUDED.organic_position,
    wb_count             = EXCLUDED.wb_count,
    wb_cluster_count     = EXCLUDED.wb_cluster_count,
    total_found          = EXCLUDED.total_found,
    traffic              = EXCLUDED.traffic,
    updated_at           = now()`
	pgMpStatsItemPositionsCols  = 14
	pgMpStatsItemPositionsChunk = 500

	insertMpStatsItemVisibilityPrefixSQL = `INSERT INTO mpstats_item_visibility_daily (
    nm_id, date, visibility, sales, revenue, balance, is_balance_capped,
    client_price, wb_count, total_found, avg_position, traffic
) VALUES `
	insertMpStatsItemVisibilityOnConflictSQL = `
ON CONFLICT (nm_id, date) DO UPDATE SET
    visibility        = EXCLUDED.visibility,
    sales             = EXCLUDED.sales,
    revenue           = EXCLUDED.revenue,
    balance           = EXCLUDED.balance,
    is_balance_capped = EXCLUDED.is_balance_capped,
    client_price      = EXCLUDED.client_price,
    wb_count          = EXCLUDED.wb_count,
    total_found       = EXCLUDED.total_found,
    avg_position      = EXCLUDED.avg_position,
    traffic           = EXCLUDED.traffic,
    updated_at        = now()`
	pgMpStatsItemVisibilityCols  = 12
	pgMpStatsItemVisibilityChunk = 500
)

// SaveSubjects upsert-ит справочник предметов (чанки 500, дедуп по id —
// дубль в одном INSERT ловится SQLSTATE 23505 unique_violation).
func (r *PgMpStatsRepo) SaveSubjects(ctx context.Context, rows []mpstats.SubjectRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[int64]mpstats.SubjectRow, len(rows))
	for _, row := range rows {
		if row.ID > 0 {
			dedup[row.ID] = row
		}
	}
	uniq := make([]mpstats.SubjectRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsSubjectsChunk {
		end := min(i+pgMpStatsSubjectsChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsSubjectsCols)
		for _, row := range chunk {
			args = append(args,
				row.ID, row.Name, mpstats.SubjectBaseName(row.Name), row.Category, row.FirstDate,
				row.CommisionFBO.Float(), row.CommisionFBS.Float(),
				row.Purchase.Float(), row.PurchaseAfterReturn.Float(),
				row.Items.Int64(), row.ItemsNew.Int64(), row.ItemsWithSells.Int64(),
				row.Brands.Int64(), row.Sellers.Int64(),
				row.Sales.Int64(), row.SalesEstimated.Int64(),
				row.Revenue.Float(), row.RevenueEstimated.Float(),
				row.MedianPriceFinal.Float(), row.AvgPriceFinal.Float(),
				row.TurnoverInDays.Float(), row.LostProfit.Float(),
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsSubjectsPrefixSQL, insertMpStatsSubjectsOnConflictSQL, len(chunk), pgMpStatsSubjectsCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_subjects chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// LoadSubjects возвращает весь справочник (для матчинга).
func (r *PgMpStatsRepo) LoadSubjects(ctx context.Context) ([]mpstats.SubjectRow, error) {
	rows, err := r.pool.Query(ctx, `SELECT mpstats_subject_id, name FROM mpstats_subjects`)
	if err != nil {
		return nil, fmt.Errorf("load mpstats_subjects: %w", err)
	}
	defer rows.Close()
	var out []mpstats.SubjectRow
	for rows.Next() {
		var s mpstats.SubjectRow
		if err := rows.Scan(&s.ID, &s.Name); err != nil {
			return nil, fmt.Errorf("scan mpstats_subjects: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SubjectsFreshSince — обновлялся ли справочник после t.
func (r *PgMpStatsRepo) SubjectsFreshSince(ctx context.Context, t time.Time) (bool, error) {
	var fresh bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM mpstats_subjects WHERE updated_at > $1)`, t).Scan(&fresh)
	return fresh, err
}

// ListCardSubjects — наша вселенная предметов: distinct subject_name из public.cards.
func (r *PgMpStatsRepo) ListCardSubjects(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT DISTINCT subject_name FROM public.cards WHERE COALESCE(subject_name, '') <> '' ORDER BY 1`)
	if err != nil {
		return nil, fmt.Errorf("list card subjects: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan card subject: %w", err)
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// SaveSubjectMatch пишет результаты матчинга (включая unmatched/ambiguous).
func (r *PgMpStatsRepo) SaveSubjectMatch(ctx context.Context, rows []mpstats.SubjectMatch) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	var saved int
	for i := 0; i < len(rows); i += pgMpStatsSubjectsChunk {
		end := min(i+pgMpStatsSubjectsChunk, len(rows))
		chunk := rows[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsMatchCols)
		for _, row := range chunk {
			subjectID := any(nil)
			if row.MpSubjectID > 0 {
				subjectID = row.MpSubjectID
			}
			args = append(args, row.CardSubjectName, subjectID, row.MpSubjectName, row.MatchType, row.Detail)
		}
		query := BuildMultiRowInsert(insertMpStatsMatchPrefixSQL, insertMpStatsMatchOnConflictSQL, len(chunk), pgMpStatsMatchCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_subject_match chunk [%d:%d]: %w", i, end, err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveSubjectDaily upsert-ит дневные строки (дедуп по (subject_id, period_date)).
func (r *PgMpStatsRepo) SaveSubjectDaily(ctx context.Context, rows []mpstats.DailyRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.DailyRow, len(rows))
	for _, row := range rows {
		dedup[fmt.Sprintf("%d|%s", row.SubjectID, row.PeriodDate)] = row
	}
	uniq := make([]mpstats.DailyRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsDailyChunk {
		end := min(i+pgMpStatsDailyChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsDailyCols)
		for _, row := range chunk {
			args = append(args,
				row.SubjectID, row.PeriodDate,
				row.Sales.Int64(), row.Revenue.Float(), row.RevenueEstimated.Float(), row.RevenueEstimatedBeforeSPP.Float(),
				row.Balance.Int64(), row.BalancePrice.Float(), row.AvgPrice.Float(), row.AvgSalePrice.Float(),
				row.Items.Int64(), row.ItemsWithSells.Int64(), row.Brands.Int64(), row.BrandsWithSells.Int64(),
				row.Sellers.Int64(), row.SellersWithSells.Int64(),
				row.Comments.Float(), row.Rating.Float(),
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsDailyPrefixSQL, insertMpStatsDailyOnConflictSQL, len(chunk), pgMpStatsDailyCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_subject_daily chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveSubjectItems upsert-ит топ-товары (дедуп по (subject_id, snapshot_date, nm_id);
// чанк 100 — широкие строки, 52 колонки × raw JSONB).
func (r *PgMpStatsRepo) SaveSubjectItems(ctx context.Context, rows []mpstats.ItemRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.ItemRow, len(rows))
	for _, row := range rows {
		if row.NmID > 0 {
			dedup[fmt.Sprintf("%d|%s|%d", row.SubjectID, row.SnapshotDate, row.NmID)] = row
		}
	}
	uniq := make([]mpstats.ItemRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsItemsChunk {
		end := min(i+pgMpStatsItemsChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsItemsCols)
		for _, row := range chunk {
			args = append(args,
				row.SubjectID, row.SnapshotDate, row.NmID, row.ItemID, row.PeriodStart, row.PeriodEnd,
				row.Name, row.Brand, row.Seller, row.SupplierID, row.Country, row.SkuFirstDate,
				row.FinalPrice.Float(), row.FinalPriceAverage.Float(), row.FinalPriceMin.Float(),
				row.FinalPriceMax.Float(), row.FinalPriceMedian.Float(),
				row.BasicSale.Float(), row.BasicPrice.Float(), row.PromoSale.Float(),
				row.ClientSale.Float(), row.ClientPrice.Float(), row.StartPrice.Float(), row.WalletPrice.Float(),
				row.Balance.Int64(), row.IsBalanceCapped.Float() != 0, row.BalanceFBS.Int64(),
				row.DaysInStock.Int64(), row.DaysInSite.Int64(), row.DaysWithSales.Int64(),
				row.Sales.Int64(), row.Revenue.Float(), row.RevenueEstimated.Float(),
				row.RevenueEstimatedBeforeSPP.Float(), row.SPPAvg.Float(),
				row.LostProfit.Float(), row.LostProfitPercent.Float(),
				row.Comments.Int64(), row.CommentsForPeriod.Int64(), row.Rating.Float(), row.CommentsValuation.Float(),
				row.TurnoverDays.Float(), row.TurnoverOnce.Float(),
				row.SearchVisibility.Float(), row.SearchPositionAvg.Float(), row.SearchWordsCount.Int64(),
				row.CategoryPosition.Int64(), row.CategoryPositionAvg.Float(),
				row.CommissionFBO.Float(), row.CommissionFBS.Float(), row.IsFBS.Float() != 0,
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsItemsPrefixSQL, insertMpStatsItemsOnConflictSQL, len(chunk), pgMpStatsItemsCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_subject_items chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveSubjectSellers upsert-ит топ-200 продавцов предмета (дедуп по
// (subject_id, snapshot_date, seller_id); чанк 500 — строки компактнее items).
func (r *PgMpStatsRepo) SaveSubjectSellers(ctx context.Context, rows []mpstats.SellerRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.SellerRow, len(rows))
	for _, row := range rows {
		if row.SellerID > 0 {
			dedup[fmt.Sprintf("%d|%s|%d", row.SubjectID, row.SnapshotDate, row.SellerID)] = row
		}
	}
	uniq := make([]mpstats.SellerRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsSellersChunk {
		end := min(i+pgMpStatsSellersChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsSellersCols)
		for _, row := range chunk {
			args = append(args,
				row.SubjectID, row.SnapshotDate, row.SellerID, row.Position, row.Name, row.INN,
				row.Items.Int64(), row.ItemsWithSells.Int64(), row.ItemsWithSellsPercent.Float(),
				row.Brands.Int64(), row.BrandsWithSells.Int64(), row.BrandsWithSellsPercent.Float(),
				row.Sales.Int64(), row.SalesEstimated.Int64(),
				row.Revenue.Float(), row.RevenueEstimated.Float(), row.RevenueEstimatedBeforeSPP.Float(),
				row.SalesPerItemsAverage.Float(), row.SalesPerItemsWithSellsAverage.Float(),
				row.RevenuePerItemsAverage.Float(), row.RevenuePerItemsWithSellsAverage.Float(),
				row.Balance.Int64(), row.BalancePrice.Float(), row.AvgPrice.Float(),
				row.Rating.Float(), row.Comments.Float(),
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsSellersPrefixSQL, insertMpStatsSellersOnConflictSQL, len(chunk), pgMpStatsSellersCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_subject_sellers chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveSubjectKeywords upsert-ит топ-фразы предмета (дедуп по
// (subject_id, snapshot_date, keyword), пустые word пропускаем; чанк 500).
// Числовые поля — счётчики (num.Int64), conversion — целое 0..100.
func (r *PgMpStatsRepo) SaveSubjectKeywords(ctx context.Context, rows []mpstats.KeywordRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.KeywordRow, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Word) != "" {
			dedup[fmt.Sprintf("%d|%s|%s", row.SubjectID, row.SnapshotDate, row.Word)] = row
		}
	}
	uniq := make([]mpstats.KeywordRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsKeywordsChunk {
		end := min(i+pgMpStatsKeywordsChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsKeywordsCols)
		for _, row := range chunk {
			args = append(args,
				row.SubjectID, row.SnapshotDate, row.Word, row.QueryCluster,
				row.Count.Int64(), row.WBCount.Int64(), row.ItemsCount.Int64(),
				row.Opencard.Int64(), row.Addtocard.Int64(), row.Opentocart.Int64(),
				row.Itemwithorder.Int64(), row.Conversion.Int64(), row.Subjectwithorder.Int64(),
				row.PeriodStart, row.PeriodEnd,
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsKeywordsPrefixSQL, insertMpStatsKeywordsOnConflictSQL, len(chunk), pgMpStatsKeywordsCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_subject_keywords chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// ============================================================================
// Фаза C: категорийный rollup (P4, kb/48).
// ============================================================================

// SaveCategories upsert-ит справочник категорий (дедуп по category_path,
// пустые пути пропускаем; чанк 500).
func (r *PgMpStatsRepo) SaveCategories(ctx context.Context, rows []mpstats.CategoryRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.CategoryRow, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Path) != "" {
			dedup[row.Path] = row
		}
	}
	uniq := make([]mpstats.CategoryRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsCategoriesChunk {
		end := min(i+pgMpStatsCategoriesChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsCategoriesCols)
		for _, row := range chunk {
			args = append(args,
				row.Path,
				row.Revenue.Float(), row.RevenuePrevious.Float(),
				row.Sales.Int64(), row.SalesPrevious.Int64(),
				row.Items.Int64(), row.ItemsPrevious.Int64(),
				row.ItemsWithSales.Int64(), row.Brands.Int64(), row.Sellers.Int64(),
				row.SnapshotDate,
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsCategoriesPrefixSQL, insertMpStatsCategoriesOnConflictSQL, len(chunk), pgMpStatsCategoriesCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_categories chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// CategoriesFreshSince — обновлялся ли справочник категорий после t.
func (r *PgMpStatsRepo) CategoriesFreshSince(ctx context.Context, t time.Time) (bool, error) {
	var fresh bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM mpstats_categories WHERE updated_at > $1)`, t).Scan(&fresh)
	return fresh, err
}

// LoadCategoryPaths — словарь путей справочника (вход суффикс-матча алиасов
// и сверки фокус-набора).
func (r *PgMpStatsRepo) LoadCategoryPaths(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT category_path FROM mpstats_categories`)
	if err != nil {
		return nil, fmt.Errorf("load mpstats_categories paths: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scan mpstats_categories path: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveSubjectCategories пишет срез моста «предмет → категории» (дедуп по
// (subject_id, snapshot_date, category_path); чанк 500; upsert идемпотентен
// в пределах среза, новая snapshot_date = новая история).
func (r *PgMpStatsRepo) SaveSubjectCategories(ctx context.Context, rows []mpstats.SubjectCategoryRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.SubjectCategoryRow, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.CategoryPath) != "" {
			dedup[fmt.Sprintf("%d|%s|%s", row.SubjectID, row.SnapshotDate, row.CategoryPath)] = row
		}
	}
	uniq := make([]mpstats.SubjectCategoryRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsSubjectCategoriesChunk {
		end := min(i+pgMpStatsSubjectCategoriesChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsSubjectCategoriesCols)
		for _, row := range chunk {
			args = append(args,
				row.SubjectID, row.SnapshotDate, row.CategoryPath, row.Rank,
				row.PeriodStart, row.PeriodEnd,
				row.Items.Int64(), row.ItemsWithSells.Int64(), row.ItemsWithSellsPercent.Float(),
				row.Brands.Int64(), row.BrandsWithSells.Int64(), row.BrandsWithSellsPercent.Float(),
				row.Sellers.Int64(), row.SellersWithSells.Int64(), row.SellersWithSellsPercent.Float(),
				row.Sales.Int64(), row.SalesEstimated.Int64(),
				row.Revenue.Float(), row.RevenueEstimated.Float(), row.RevenueEstimatedBeforeSPP.Float(),
				row.SalesPerItemsAverage.Float(), row.SalesPerItemsWithSellsAverage.Float(),
				row.RevenuePerItemsAverage.Float(), row.RevenuePerItemsWithSellsAverage.Float(),
				row.AvgPrice.Float(), row.Rating.Float(), row.Comments.Float(),
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsSubjectCategoriesPrefixSQL, insertMpStatsSubjectCategoriesOnConflictSQL, len(chunk), pgMpStatsSubjectCategoriesCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_subject_categories chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SubjectCategoriesFreshSince — перекачивался ли мост после t.
func (r *PgMpStatsRepo) SubjectCategoriesFreshSince(ctx context.Context, t time.Time) (bool, error) {
	var fresh bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM mpstats_subject_categories WHERE updated_at > $1)`, t).Scan(&fresh)
	return fresh, err
}

// LoadFocusCategories возвращает фокус-набор C3: per-subject ПОСЛЕДНИЙ срез
// моста ЦЕЛИКОМ (MAX(snapshot_date) на предмет — мёртвые пути, выпавшие из
// последнего среза, в фокус не попадают), Σrevenue связей по категории,
// сортировка по весу desc, cap limit. Вес — эвристика ВЫБОРА набора, не
// хранимая метрика (план P4/V3).
func (r *PgMpStatsRepo) LoadFocusCategories(ctx context.Context, limit int) ([]mpstats.CategoryFocus, error) {
	rows, err := r.pool.Query(ctx, `
		WITH latest AS (
		    SELECT subject_id, MAX(snapshot_date) AS snapshot_date
		    FROM mpstats_subject_categories
		    GROUP BY subject_id
		)
		SELECT sc.category_path, SUM(sc.revenue) AS weight
		FROM mpstats_subject_categories sc
		JOIN latest l USING (subject_id, snapshot_date)
		GROUP BY sc.category_path
		ORDER BY weight DESC, sc.category_path
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("load focus categories: %w", err)
	}
	defer rows.Close()
	var out []mpstats.CategoryFocus
	for rows.Next() {
		var f mpstats.CategoryFocus
		var weight *float64
		if err := rows.Scan(&f.Path, &weight); err != nil {
			return nil, fmt.Errorf("scan focus category: %w", err)
		}
		if weight != nil {
			f.Weight = *weight
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// LoadPromoCategoryPaths — distinct промо-пути из raw товаров предметов
// (вход деривации алиасов; 0 запросов API).
func (r *PgMpStatsRepo) LoadPromoCategoryPaths(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT DISTINCT raw->>'category'
		FROM mpstats_subject_items
		WHERE raw->>'category' IS NOT NULL AND raw->>'category' <> ''`)
	if err != nil {
		return nil, fmt.Errorf("load promo category paths: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scan promo category path: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveCategoryDaily upsert-ит дневные тоталы категории (дедуп по
// (category_path, period_date); чанк 500).
func (r *PgMpStatsRepo) SaveCategoryDaily(ctx context.Context, rows []mpstats.CategoryDailyRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.CategoryDailyRow, len(rows))
	for _, row := range rows {
		dedup[row.CategoryPath+"|"+row.PeriodDate] = row
	}
	uniq := make([]mpstats.CategoryDailyRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsCategoryDailyChunk {
		end := min(i+pgMpStatsCategoryDailyChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsCategoryDailyCols)
		for _, row := range chunk {
			args = append(args,
				row.CategoryPath, row.PeriodDate,
				row.Sales.Int64(), row.SalesEstimated.Int64(),
				row.Revenue.Float(), row.RevenueEstimated.Float(), row.RevenueEstimatedBeforeSPP.Float(),
				row.Balance.Int64(), row.BalancePrice.Float(), row.AvgPrice.Float(), row.AvgSalePrice.Float(),
				row.Items.Int64(), row.ItemsWithSells.Int64(), row.Brands.Int64(), row.BrandsWithSells.Int64(),
				row.Sellers.Int64(), row.SellersWithSells.Int64(),
				row.Comments.Float(), row.Rating.Float(),
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsCategoryDailyPrefixSQL, insertMpStatsCategoryDailyOnConflictSQL, len(chunk), pgMpStatsCategoryDailyCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_category_daily chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveCategorySellers upsert-ит топ-200 продавцов категории (дедуп по
// (category_path, snapshot_date, seller_id); чанк 200 — широкие строки с raw).
func (r *PgMpStatsRepo) SaveCategorySellers(ctx context.Context, rows []mpstats.CategorySellerRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.CategorySellerRow, len(rows))
	for _, row := range rows {
		if row.SellerID > 0 {
			dedup[fmt.Sprintf("%s|%s|%d", row.CategoryPath, row.SnapshotDate, row.SellerID)] = row
		}
	}
	uniq := make([]mpstats.CategorySellerRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsCategorySellersChunk {
		end := min(i+pgMpStatsCategorySellersChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsCategorySellersCols)
		for _, row := range chunk {
			args = append(args,
				row.CategoryPath, row.SnapshotDate, row.SellerID, row.Position, row.Name, row.INN,
				row.Items.Int64(), row.ItemsWithSells.Int64(), row.ItemsWithSellsPercent.Float(),
				row.Brands.Int64(), row.BrandsWithSells.Int64(), row.BrandsWithSellsPercent.Float(),
				row.Sales.Int64(), row.SalesEstimated.Int64(),
				row.Revenue.Float(), row.RevenueEstimated.Float(), row.RevenueEstimatedBeforeSPP.Float(),
				row.SalesPerItemsAverage.Float(), row.SalesPerItemsWithSellsAverage.Float(),
				row.RevenuePerItemsAverage.Float(), row.RevenuePerItemsWithSellsAverage.Float(),
				row.Balance.Int64(), row.BalancePrice.Float(), row.AvgPrice.Float(),
				row.Rating.Float(), row.Comments.Float(),
				string(row.Raw),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsCategorySellersPrefixSQL, insertMpStatsCategorySellersOnConflictSQL, len(chunk), pgMpStatsCategorySellersCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_category_sellers chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveCategoryAliases upsert-ит промо-алиасы (дедуп по promo_path; пустой
// CleanPath пишется как NULL = чистого соответствия нет).
func (r *PgMpStatsRepo) SaveCategoryAliases(ctx context.Context, rows []mpstats.CategoryAliasRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.CategoryAliasRow, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.PromoPath) != "" {
			dedup[row.PromoPath] = row
		}
	}
	uniq := make([]mpstats.CategoryAliasRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsAliasesChunk {
		end := min(i+pgMpStatsAliasesChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsAliasesCols)
		for _, row := range chunk {
			clean := any(nil)
			if row.CleanPath != "" {
				clean = row.CleanPath
			}
			args = append(args, row.PromoPath, clean)
		}
		query := BuildMultiRowInsert(insertMpStatsAliasesPrefixSQL, insertMpStatsAliasesOnConflictSQL, len(chunk), pgMpStatsAliasesCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_category_aliases chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// ============================================================================
// Фазы D (P5, kb/54): семантика поиска.
// ============================================================================

// SaveKeywordFrequency upsert-ит ряд частотности слова (фаза D1, PK
// (keyword, date); fetched_at=now() на каждой строке — маркер свежести слова;
// дедуп по (keyword, date); чанк 500).
func (r *PgMpStatsRepo) SaveKeywordFrequency(ctx context.Context, keyword string, rows []mpstats.KeywordFrequencyRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	uniq := make([]mpstats.KeywordFrequencyRow, 0, len(rows))
	dedup := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.Date == "" || dedup[row.Date] {
			continue
		}
		dedup[row.Date] = true
		row.Keyword = keyword
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsKeywordFrequencyChunk {
		end := min(i+pgMpStatsKeywordFrequencyChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsKeywordFrequencyCols)
		for _, row := range chunk {
			args = append(args, row.Keyword, row.Date, row.Frequency.Int64())
		}
		query := BuildMultiRowInsert(insertMpStatsKeywordFrequencyPrefixSQL, insertMpStatsKeywordFrequencyOnConflictSQL, len(chunk), pgMpStatsKeywordFrequencyCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_keyword_frequency %q chunk [%d:%d] of %d: %w", keyword, i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// KeywordFrequencyStaleSince возвращает STALE-подмножество слов: нет строки
// или MAX(fetched_at) < cutoff (TTL per word, фаза D1; гейт ДО запросов).
func (r *PgMpStatsRepo) KeywordFrequencyStaleSince(ctx context.Context, words []string, cutoff time.Time) ([]string, error) {
	if len(words) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT keyword, MAX(fetched_at)
		FROM mpstats_keyword_frequency
		WHERE keyword = ANY($1)
		GROUP BY keyword`, words)
	if err != nil {
		return nil, fmt.Errorf("keyword frequency staleness: %w", err)
	}
	defer rows.Close()
	fresh := make(map[string]bool, len(words))
	for rows.Next() {
		var kw string
		var last time.Time
		if err := rows.Scan(&kw, &last); err != nil {
			return nil, fmt.Errorf("scan keyword frequency staleness: %w", err)
		}
		if !last.Before(cutoff) {
			fresh[kw] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("keyword frequency staleness: %w", err)
	}
	var stale []string
	for _, w := range words {
		if !fresh[w] {
			stale = append(stale, w)
		}
	}
	return stale, nil
}

// LoadFrequencySeed возвращает seed D1: топ-K слов (count desc) СВЕЖАЙШЕГО
// среза mpstats_subject_keywords каждого предмета (MAX(snapshot_date) per
// subject; прецедент LoadFocusCategories; план P5 §2).
func (r *PgMpStatsRepo) LoadFrequencySeed(ctx context.Context, topPerSubject int) ([]mpstats.FrequencySeed, error) {
	if topPerSubject <= 0 {
		topPerSubject = 3
	}
	rows, err := r.pool.Query(ctx, `
		WITH latest AS (
		    SELECT subject_id, MAX(snapshot_date) AS snapshot_date
		    FROM mpstats_subject_keywords
		    GROUP BY subject_id
		),
		ranked AS (
		    SELECT k.subject_id, k.keyword, k.count,
		           ROW_NUMBER() OVER (PARTITION BY k.subject_id ORDER BY k.count DESC, k.keyword) AS rn
		    FROM mpstats_subject_keywords k
		    JOIN latest l USING (subject_id, snapshot_date)
		)
		SELECT subject_id, keyword, count
		FROM ranked
		WHERE rn <= $1
		ORDER BY subject_id, rn`, topPerSubject)
	if err != nil {
		return nil, fmt.Errorf("load frequency seed: %w", err)
	}
	defer rows.Close()
	var out []mpstats.FrequencySeed
	for rows.Next() {
		var s mpstats.FrequencySeed
		var count *float64
		if err := rows.Scan(&s.SubjectID, &s.Word, &count); err != nil {
			return nil, fmt.Errorf("scan frequency seed: %w", err)
		}
		if count != nil {
			s.Count = *count
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// LoadFocusSKUs возвращает фокус-набор D2: топ limit НАШИХ nm_id по Σ(for_pay)
// окна [d1, d2] из public.operational_sales (настоящее нетто: R*-возвраты
// отрицательные; public.sales отвергнут аудитом kb/54 N2 — там возвраты
// ПОЛОЖИТЕЛЬНЫЕ, денежная колонка ppvz_for_pay). sale_date — TEXT, каст
// обязательный; окно [d1, d2] включительно. Эвристика ВЫБОРА набора, не
// хранимая метрика.
func (r *PgMpStatsRepo) LoadFocusSKUs(ctx context.Context, limit int, d1, d2 string) ([]mpstats.SkuFocus, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := r.pool.Query(ctx, `
		SELECT nm_id, SUM(for_pay) AS weight
		FROM public.operational_sales
		WHERE sale_date::timestamp >= $2::timestamp
		  AND sale_date::timestamp < ($3::timestamp + interval '1 day')
		GROUP BY nm_id
		ORDER BY weight DESC, nm_id
		LIMIT $1`, limit, d1, d2)
	if err != nil {
		return nil, fmt.Errorf("load focus skus: %w", err)
	}
	defer rows.Close()
	var out []mpstats.SkuFocus
	for rows.Next() {
		var f mpstats.SkuFocus
		var weight *float64
		if err := rows.Scan(&f.NmID, &weight); err != nil {
			return nil, fmt.Errorf("scan focus sku: %w", err)
		}
		if weight != nil {
			f.Weight = *weight
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ItemKeywordsStaleSince возвращает STALE-подмножество SKU: нет снапшота или
// MAX(snapshot_date) старше cutoff (TTL per SKU, фаза D2; гейт ДО запросов).
// Сравнение по КАЛЕНДАРНОЙ дате (snapshot_date — DATE без времени).
func (r *PgMpStatsRepo) ItemKeywordsStaleSince(ctx context.Context, nmIDs []int64, cutoff time.Time) ([]int64, error) {
	if len(nmIDs) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT nm_id, MAX(snapshot_date)::text
		FROM mpstats_item_keywords
		WHERE nm_id = ANY($1)
		GROUP BY nm_id`, nmIDs)
	if err != nil {
		return nil, fmt.Errorf("item keywords staleness: %w", err)
	}
	defer rows.Close()
	fresh := make(map[int64]bool, len(nmIDs))
	for rows.Next() {
		var id int64
		var snap string
		if err := rows.Scan(&id, &snap); err != nil {
			return nil, fmt.Errorf("scan item keywords staleness: %w", err)
		}
		if snap >= cutoff.Format("2006-01-02") {
			fresh[id] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("item keywords staleness: %w", err)
	}
	var stale []int64
	for _, id := range nmIDs {
		if !fresh[id] {
			stale = append(stale, id)
		}
	}
	return stale, nil
}

// SaveItemKeywords upsert-ит снапшот слов SKU (дедуп по (nm_id, snapshot_date,
// query), пустые query пропускаем; чанк 500; идемпотентен при ретрае страницы).
func (r *PgMpStatsRepo) SaveItemKeywords(ctx context.Context, rows []mpstats.ItemKeywordRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.ItemKeywordRow, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Query) != "" {
			dedup[fmt.Sprintf("%d|%s|%s", row.NmID, row.SnapshotDate, row.Query)] = row
		}
	}
	uniq := make([]mpstats.ItemKeywordRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsItemKeywordsChunk {
		end := min(i+pgMpStatsItemKeywordsChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsItemKeywordsCols)
		for _, row := range chunk {
			args = append(args,
				row.NmID, row.SnapshotDate, row.Query, row.QueryCluster,
				row.Count.Int64(), row.WBCount.Int64(), row.WBClusterCount.Int64(), row.TotalFound.Int64(),
				row.AvgPosition.Float(), row.AvgAdPosition.Float(), row.AvgOrganicPosition.Arg(), row.ResultAvgPosition.Float(),
				row.Opencard.Int64(), row.Addtocard.Int64(), row.Opentocart.Int64(),
				row.Itemwithorder.Int64(), row.Conversion.Int64(), row.Subjectwithorder.Int64(),
				row.WordsTotal, row.PagesFetched,
			)
		}
		query := BuildMultiRowInsert(insertMpStatsItemKeywordsPrefixSQL, insertMpStatsItemKeywordsOnConflictSQL, len(chunk), pgMpStatsItemKeywordsCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_item_keywords chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveItemKeywordPositions upsert-ит sparse-позиции слов SKU (дедуп по
// (nm_id, snapshot_date, query, date); чанк 500). ad_* = nil → NULL
// (auto=0, N1); organic_position nil → NULL (R4).
func (r *PgMpStatsRepo) SaveItemKeywordPositions(ctx context.Context, rows []mpstats.ItemKeywordPositionRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.ItemKeywordPositionRow, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Query) != "" && row.Date != "" {
			dedup[fmt.Sprintf("%d|%s|%s|%s", row.NmID, row.SnapshotDate, row.Query, row.Date)] = row
		}
	}
	uniq := make([]mpstats.ItemKeywordPositionRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsItemPositionsChunk {
		end := min(i+pgMpStatsItemPositionsChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsItemPositionsCols)
		for _, row := range chunk {
			adType := any(nil)
			if row.AdType != nil {
				adType = *row.AdType
			}
			args = append(args,
				row.NmID, row.SnapshotDate, row.Query, row.Date,
				row.Position.Int64(),
				row.AdCPM.Arg(), row.AdOriginalPosition.Arg(), adType, row.AdPosition.Arg(),
				row.OrganicPosition.Arg(),
				row.WBCount.Int64(), row.WBClusterCount.Int64(), row.TotalFound.Int64(),
				row.Traffic.Float(),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsItemPositionsPrefixSQL, insertMpStatsItemPositionsOnConflictSQL, len(chunk), pgMpStatsItemPositionsCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_item_keyword_positions chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveItemVisibilityDaily upsert-ит поток дневной видимости SKU (дедуп по
// (nm_id, date); чанк 500; last-write-wins — окна перекрываются).
func (r *PgMpStatsRepo) SaveItemVisibilityDaily(ctx context.Context, rows []mpstats.ItemVisibilityRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dedup := make(map[string]mpstats.ItemVisibilityRow, len(rows))
	for _, row := range rows {
		if row.Date != "" && row.NmID > 0 {
			dedup[fmt.Sprintf("%d|%s", row.NmID, row.Date)] = row
		}
	}
	uniq := make([]mpstats.ItemVisibilityRow, 0, len(dedup))
	for _, row := range dedup {
		uniq = append(uniq, row)
	}

	var saved int
	for i := 0; i < len(uniq); i += pgMpStatsItemVisibilityChunk {
		end := min(i+pgMpStatsItemVisibilityChunk, len(uniq))
		chunk := uniq[i:end]

		args := make([]any, 0, len(chunk)*pgMpStatsItemVisibilityCols)
		for _, row := range chunk {
			args = append(args,
				row.NmID, row.Date,
				row.Visibility.Float(), row.Sales.Int64(), row.Revenue.Float(), row.Balance.Int64(),
				row.IsBalanceCapped.Float() != 0,
				row.ClientPrice.Float(), row.WBCount.Int64(), row.TotalFound.Int64(),
				row.AvgPosition.Float(), row.Traffic.Float(),
			)
		}
		query := BuildMultiRowInsert(insertMpStatsItemVisibilityPrefixSQL, insertMpStatsItemVisibilityOnConflictSQL, len(chunk), pgMpStatsItemVisibilityCols)
		tag, err := r.pool.Exec(ctx, query, args...)
		if err != nil {
			return saved, fmt.Errorf("upsert mpstats_item_visibility_daily chunk [%d:%d] of %d: %w", i, end, len(uniq), err)
		}
		saved += int(tag.RowsAffected())
	}
	return saved, nil
}

// SaveRun пишет строку журнала прогонов mpstats_runs (P4.1): один прогон =
// одна строка, чанков не нужно. TEXT[] — pgx v5 кодирует []string нативно;
// nil-списки нормализуются в пустой массив (не NULL), чтобы фильтры вида
// `'x' = ANY(phases_disabled)` не спотыкались о NULL. phase_snapshots (P4.2)
// — наоборот, JSONB: nil/пустая карта → NULL (не '{}') — «срезы не собраны»
// отличимо от «таблицы фаз пусты».
func (r *PgMpStatsRepo) SaveRun(ctx context.Context, run mpstats.RunLog) error {
	disabled := run.PhasesDisabled
	if disabled == nil {
		disabled = []string{}
	}
	ttlSkipped := run.PhasesTTLSkipped
	if ttlSkipped == nil {
		ttlSkipped = []string{}
	}
	// JSONB-срез фаз: json.Marshal сортирует ключи map — детерминизм.
	// nil-байты → NULL (пустая карта тоже NULL: без срезов и без данных
	// неразличимы для потребителя, оба означают «нет карты фаз»).
	var snapshots []byte
	if len(run.PhaseSnapshots) > 0 {
		var err error
		if snapshots, err = json.Marshal(run.PhaseSnapshots); err != nil {
			return fmt.Errorf("marshal phase_snapshots: %w", err)
		}
	}
	_, err := r.pool.Exec(ctx, `
INSERT INTO mpstats_runs (
    started_at, finished_at, phase_set, d1, d2, status,
    subjects, daily_rows, item_rows, seller_rows, keyword_rows,
    categories, subjects_link, cat_daily, cat_sellers, aliases,
    keyword_words, keyword_freq_rows, item_skus, item_keyword_rows, item_keyword_pos_rows, item_visibility_rows,
    errors, duration_sec, phases_disabled, phases_ttl_skipped, phase_snapshots
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27)`,
		run.StartedAt, run.FinishedAt, run.PhaseSet, run.D1, run.D2, run.Status,
		run.Subjects, run.DailyRows, run.ItemRows, run.SellerRows, run.KeywordRows,
		run.Categories, run.SubjectsLink, run.CatDaily, run.CatSellers, run.Aliases,
		run.KeywordWords, run.KeywordFreqRows, run.ItemSkus,
		run.ItemKeywordRows, run.ItemKeywordPosRows, run.ItemVisibilityRows,
		run.Errors, run.DurationSec,
		disabled, ttlSkipped, snapshots)
	if err != nil {
		return fmt.Errorf("insert mpstats_runs: %w", err)
	}
	return nil
}

// LoadPhaseSnapshots возвращает фактические срезы фаз (P4.2 + P5): один
// SELECT из 13 подзапросов MAX по колонке среза таблицы фазы. Ключи — имена
// фаз реестра P4.1/P5 + subjects (фаза A, справочник). Фактические колонки:
// у потоков — date/period_date, у снапшотных таблиц — snapshot_date;
// mpstats_subjects даты среза НЕ имеет — берём дату MAX(updated_at) по МСК
// (конвейер работает в Europe/Moscow). MAX по пустой таблице = NULL → ключ
// из карты опускается (сканируем в *string).
func (r *PgMpStatsRepo) LoadPhaseSnapshots(ctx context.Context) (map[string]string, error) {
	var subjects, subjectsByDate, items, sellers, keywords,
		categoriesList, subjectCategories, categoryDaily, categorySellers,
		keywordFrequency, itemKeywords, itemKeywordPositions, itemVisibilityDaily *string
	err := r.pool.QueryRow(ctx, `
SELECT
    (SELECT (MAX(updated_at) AT TIME ZONE 'Europe/Moscow')::date::text FROM mpstats_subjects)          AS subjects,
    (SELECT MAX(period_date)::text   FROM mpstats_subject_daily)      AS subjects_by_date,
    (SELECT MAX(snapshot_date)::text  FROM mpstats_subject_items)     AS items,
    (SELECT MAX(snapshot_date)::text  FROM mpstats_subject_sellers)   AS sellers,
    (SELECT MAX(snapshot_date)::text  FROM mpstats_subject_keywords)  AS keywords,
    (SELECT MAX(snapshot_date)::text  FROM mpstats_categories)        AS categories_list,
    (SELECT MAX(snapshot_date)::text  FROM mpstats_subject_categories) AS subject_categories,
    (SELECT MAX(period_date)::text    FROM mpstats_category_daily)    AS category_daily,
    (SELECT MAX(snapshot_date)::text  FROM mpstats_category_sellers)  AS category_sellers,
    (SELECT MAX(date)::text           FROM mpstats_keyword_frequency)  AS keyword_frequency,
    (SELECT MAX(snapshot_date)::text  FROM mpstats_item_keywords)     AS item_keywords,
    (SELECT MAX(snapshot_date)::text  FROM mpstats_item_keyword_positions) AS item_keyword_positions,
    (SELECT MAX(date)::text           FROM mpstats_item_visibility_daily)  AS item_visibility_daily`,
	).Scan(&subjects, &subjectsByDate, &items, &sellers, &keywords,
		&categoriesList, &subjectCategories, &categoryDaily, &categorySellers,
		&keywordFrequency, &itemKeywords, &itemKeywordPositions, &itemVisibilityDaily)
	if err != nil {
		return nil, fmt.Errorf("load phase snapshots: %w", err)
	}
	out := make(map[string]string, 13)
	for k, v := range map[string]*string{
		"subjects":               subjects,
		"subjects_by_date":       subjectsByDate,
		"items":                  items,
		"sellers":                sellers,
		"keywords":               keywords,
		"categories_list":        categoriesList,
		"subject_categories":     subjectCategories,
		"category_daily":         categoryDaily,
		"category_sellers":       categorySellers,
		"keyword_frequency":      keywordFrequency,
		"item_keywords":          itemKeywords,
		"item_keyword_positions": itemKeywordPositions,
		"item_visibility_daily":  itemVisibilityDaily,
	} {
		if v != nil && *v != "" {
			out[k] = *v
		}
	}
	return out, nil
}
