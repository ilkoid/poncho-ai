package postgres

import (
	"context"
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
