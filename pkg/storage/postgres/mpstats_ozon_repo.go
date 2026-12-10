package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilkoid/poncho-ai/pkg/mpstatsozon"
)

// Compile-time assertion: PgMpStatsOzonRepo implements mpstatsozon.Writer.
var _ mpstatsozon.Writer = (*PgMpStatsOzonRepo)(nil)

// PgMpStatsOzonRepo implements mpstatsozon.Writer for PostgreSQL,
// база ozon_data_test / ozon_data_prod (схема raw, таблицы ozon_mpstats_*).
type PgMpStatsOzonRepo struct {
	pool *pgxpool.Pool
}

// NewPgMpStatsOzonRepo создаёт репозиторий Ozon-ветки.
func NewPgMpStatsOzonRepo(pool *pgxpool.Pool) *PgMpStatsOzonRepo {
	return &PgMpStatsOzonRepo{pool: pool}
}

// InitSchema создаёт Ozon-таблицы (идемпотентно).
func (r *PgMpStatsOzonRepo) InitSchema(ctx context.Context) error {
	return initMpStatsOzonSchema(ctx, r.pool)
}

const (
	pgOzonNichesChunk        = 500
	pgOzonNicheSubjectsChunk = 500
	pgOzonNicheDailyChunk    = 500
	pgOzonNicheItemsChunk    = 100 // широкие строки (raw JSONB)
	pgOzonNicheSellersChunk  = 100 // широкие строки (raw JSONB с 4 графиками, ~1.25 КБ)
	pgOzonNicheKeywordsChunk = 500 // строки компактные (~114 Б raw), эталон WB

	// Категорийный контур O4 (этапы C1–C3).
	pgOzonCategoriesChunk      = 500
	pgOzonNicheCategoriesChunk = 200 // широкие raw с графами
	pgOzonCategoryDailyChunk   = 500
	pgOzonCategorySellersChunk = 200

	// Блок D O5 (этапы D1–D2).
	pgOzonKeywordFrequencyChunk = 500
	pgOzonItemKeywordsChunk     = 200 // широкие raw с массивом positions
)

const insertOzonNichesPrefixSQL = `INSERT INTO raw.ozon_mpstats_niches (
    niche_id, category, first_date,
    items, items_new, items_with_count, items_with_count_percent,
    items_with_sells, items_with_sells_percent, items_with_sells_percent_count,
    brands, brands_with_sells, brands_with_sells_percent,
    sellers, sellers_with_sells, sellers_with_sells_percent,
    sales, sales_estimated, revenue, revenue_estimated,
    min_price_final, max_price_final, avg_price_final, median_price_final,
    min_price_final_with_sells, max_price_final_with_sells,
    avg_price_final_with_sells, median_price_final_with_sells,
    avg_rating, avg_rating_with_sells,
    count_sum, turnover_in_days, revenue_potential, lost_profit, lost_profit_percent,
    frozen_stocks, frozen_stocks_cost, frozen_stocks_percent,
    seasonality_level, favorite, snapshot_date, raw
) VALUES `

const insertOzonNichesOnConflictSQL = `
ON CONFLICT (niche_id) DO UPDATE SET
    category                       = EXCLUDED.category,
    first_date                     = EXCLUDED.first_date,
    items                          = EXCLUDED.items,
    items_new                      = EXCLUDED.items_new,
    items_with_count               = EXCLUDED.items_with_count,
    items_with_count_percent       = EXCLUDED.items_with_count_percent,
    items_with_sells               = EXCLUDED.items_with_sells,
    items_with_sells_percent       = EXCLUDED.items_with_sells_percent,
    items_with_sells_percent_count = EXCLUDED.items_with_sells_percent_count,
    brands                         = EXCLUDED.brands,
    brands_with_sells              = EXCLUDED.brands_with_sells,
    brands_with_sells_percent      = EXCLUDED.brands_with_sells_percent,
    sellers                        = EXCLUDED.sellers,
    sellers_with_sells             = EXCLUDED.sellers_with_sells,
    sellers_with_sells_percent     = EXCLUDED.sellers_with_sells_percent,
    sales                          = EXCLUDED.sales,
    sales_estimated                = EXCLUDED.sales_estimated,
    revenue                        = EXCLUDED.revenue,
    revenue_estimated              = EXCLUDED.revenue_estimated,
    min_price_final                = EXCLUDED.min_price_final,
    max_price_final                = EXCLUDED.max_price_final,
    avg_price_final                = EXCLUDED.avg_price_final,
    median_price_final             = EXCLUDED.median_price_final,
    min_price_final_with_sells     = EXCLUDED.min_price_final_with_sells,
    max_price_final_with_sells     = EXCLUDED.max_price_final_with_sells,
    avg_price_final_with_sells     = EXCLUDED.avg_price_final_with_sells,
    median_price_final_with_sells  = EXCLUDED.median_price_final_with_sells,
    avg_rating                     = EXCLUDED.avg_rating,
    avg_rating_with_sells          = EXCLUDED.avg_rating_with_sells,
    count_sum                      = EXCLUDED.count_sum,
    turnover_in_days               = EXCLUDED.turnover_in_days,
    revenue_potential              = EXCLUDED.revenue_potential,
    lost_profit                    = EXCLUDED.lost_profit,
    lost_profit_percent            = EXCLUDED.lost_profit_percent,
    frozen_stocks                  = EXCLUDED.frozen_stocks,
    frozen_stocks_cost             = EXCLUDED.frozen_stocks_cost,
    frozen_stocks_percent          = EXCLUDED.frozen_stocks_percent,
    seasonality_level              = EXCLUDED.seasonality_level,
    favorite                       = EXCLUDED.favorite,
    snapshot_date                  = EXCLUDED.snapshot_date,
    raw                            = EXCLUDED.raw,
    updated_at                     = now()
`

const ozonNichesCols = 42

// SaveNiches upsert-ит справочник ниш.
func (r *PgMpStatsOzonRepo) SaveNiches(ctx context.Context, rows []mpstatsozon.NicheRow) (int, error) {
	seen := make(map[int64]bool, len(rows))
	dedup := rows[:0:0]
	for _, row := range rows {
		if row.ID == 0 || seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		dedup = append(dedup, row)
	}
	// Каталог пишем атомарно (одна транзакция на все чанки): иначе частично
	// сохранённый справочник получал свежий updated_at, TTL 7 дней считал его
	// свежим и следующие прогоны не перекачивали каталог и не проверяли
	// покрытие (аудит 09.12, WARNING-2).
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("niches tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	n, err := ozonSaveRows(tx, ctx, "niches", dedup, pgOzonNichesChunk, ozonNichesCols,
		insertOzonNichesPrefixSQL, insertOzonNichesOnConflictSQL,
		func(rows []mpstatsozon.NicheRow) (int, []any) {
			args := make([]any, 0, len(rows)*ozonNichesCols)
			for _, row := range rows {
				args = append(args,
					row.ID, row.Category, nilIfEmpty(row.FirstDate),
					row.Items.Int64(), row.ItemsNew.Int64(), row.ItemsWithCount.Int64(), row.ItemsWithCountPercent.Float(),
					row.ItemsWithSells.Int64(), row.ItemsWithSellsPercent.Float(), row.ItemsWithSellsPercentCount.Float(),
					row.Brands.Int64(), row.BrandsWithSells.Int64(), row.BrandsWithSellsPercent.Float(),
					row.Sellers.Int64(), row.SellersWithSells.Int64(), row.SellersWithSellsPercent.Float(),
					row.Sales.Int64(), row.SalesEstimated.Int64(), row.Revenue.Float(), row.RevenueEstimated.Float(),
					row.MinPriceFinal.Float(), row.MaxPriceFinal.Float(), row.AvgPriceFinal.Float(), row.MedianPriceFinal.Float(),
					row.MinPriceFinalWithSells.Float(), row.MaxPriceFinalWithSells.Float(),
					row.AvgPriceFinalWithSells.Float(), row.MedianPriceFinalWithSells.Float(),
					row.AvgRating.Float(), row.AvgRatingWithSells.Float(),
					row.CountSum.Int64(), row.TurnoverInDays.Float(), row.RevenuePotential.Float(),
					row.LostProfit.Float(), row.LostProfitPercent.Float(),
					row.FrozenStocks.Int64(), row.FrozenStocksCost.Float(), row.FrozenStocksPercent.Float(),
					row.SeasonalityLevel.Int64(), row.Favorite, row.SnapshotDate, []byte(row.Raw),
				)
			}
			return len(rows), args
		})
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("niches commit: %w", err)
	}
	return n, nil
}

const insertOzonNicheSubjectsPrefixSQL = `INSERT INTO raw.ozon_mpstats_niche_subjects (
    niche_id, subject_id, subject_group, subject_name
) VALUES `

const insertOzonNicheSubjectsOnConflictSQL = `
ON CONFLICT (niche_id, subject_id) DO UPDATE SET
    subject_group = EXCLUDED.subject_group,
    subject_name  = EXCLUDED.subject_name,
    updated_at    = now()
`

// SaveNicheSubjects upsert-ит мост ниша↔WB-предмет.
func (r *PgMpStatsOzonRepo) SaveNicheSubjects(ctx context.Context, rows []mpstatsozon.NicheSubjectRow) (int, error) {
	type key struct {
		N int64
		S int64
	}
	seen := make(map[key]bool, len(rows))
	dedup := rows[:0:0]
	for _, row := range rows {
		k := key{row.NicheID, row.SubjectID}
		if row.NicheID == 0 || row.SubjectID == 0 || seen[k] {
			continue
		}
		seen[k] = true
		dedup = append(dedup, row)
	}
	return ozonSaveRows(r.pool, ctx, "niche_subjects", dedup, pgOzonNicheSubjectsChunk, 4,
		insertOzonNicheSubjectsPrefixSQL, insertOzonNicheSubjectsOnConflictSQL,
		func(rows []mpstatsozon.NicheSubjectRow) (int, []any) {
			args := make([]any, 0, len(rows)*4)
			for _, row := range rows {
				args = append(args, row.NicheID, row.SubjectID, row.SubjectGroup, row.SubjectName)
			}
			return len(rows), args
		})
}

const insertOzonNicheDailyPrefixSQL = `INSERT INTO raw.ozon_mpstats_niche_daily (
    niche_id, period_date, balance, balance_price, avg_price,
    items, items_with_sells, brands, brands_with_sells, sellers, sellers_with_sells,
    sales, sales_estimated, revenue, revenue_estimated, comments, rating, avg_sale_price, raw
) VALUES `

const insertOzonNicheDailyOnConflictSQL = `
ON CONFLICT (niche_id, period_date) DO UPDATE SET
    balance            = EXCLUDED.balance,
    balance_price      = EXCLUDED.balance_price,
    avg_price          = EXCLUDED.avg_price,
    items              = EXCLUDED.items,
    items_with_sells   = EXCLUDED.items_with_sells,
    brands             = EXCLUDED.brands,
    brands_with_sells  = EXCLUDED.brands_with_sells,
    sellers            = EXCLUDED.sellers,
    sellers_with_sells = EXCLUDED.sellers_with_sells,
    sales              = EXCLUDED.sales,
    sales_estimated    = EXCLUDED.sales_estimated,
    revenue            = EXCLUDED.revenue,
    revenue_estimated  = EXCLUDED.revenue_estimated,
    comments           = EXCLUDED.comments,
    rating             = EXCLUDED.rating,
    avg_sale_price     = EXCLUDED.avg_sale_price,
    raw                = EXCLUDED.raw,
    updated_at         = now()
`

const ozonNicheDailyCols = 19

// SaveNicheDaily upsert-ит строки агрегатов ниши.
func (r *PgMpStatsOzonRepo) SaveNicheDaily(ctx context.Context, rows []mpstatsozon.NicheDailyRow) (int, error) {
	type key struct {
		N int64
		P string
	}
	seen := make(map[key]bool, len(rows))
	dedup := rows[:0:0]
	for _, row := range rows {
		k := key{row.NicheID, row.PeriodDate}
		if row.NicheID == 0 || row.PeriodDate == "" || seen[k] {
			continue
		}
		seen[k] = true
		dedup = append(dedup, row)
	}
	return ozonSaveRows(r.pool, ctx, "niche_daily", dedup, pgOzonNicheDailyChunk, ozonNicheDailyCols,
		insertOzonNicheDailyPrefixSQL, insertOzonNicheDailyOnConflictSQL,
		func(rows []mpstatsozon.NicheDailyRow) (int, []any) {
			args := make([]any, 0, len(rows)*ozonNicheDailyCols)
			for _, row := range rows {
				args = append(args,
					row.NicheID, row.PeriodDate, row.Balance.Int64(), row.BalancePrice.Float(), row.AvgPrice.Float(),
					row.Items.Int64(), row.ItemsWithSells.Int64(), row.Brands.Int64(), row.BrandsWithSells.Int64(),
					row.Sellers.Int64(), row.SellersWithSells.Int64(),
					row.Sales.Int64(), row.SalesEstimated.Int64(), row.Revenue.Float(), row.RevenueEstimated.Float(),
					row.Comments.Float(), row.Rating.Float(), row.AvgSalePrice.Float(), []byte(row.Raw),
				)
			}
			return len(rows), args
		})
}

const insertOzonNicheItemsPrefixSQL = `INSERT INTO raw.ozon_mpstats_niche_items (
    niche_id, snapshot_date, nm_id, name, brand, seller, seller_id, category,
    category_position, categories_count, final_price, final_price_average,
    final_price_min, final_price_max, final_price_median, start_price, ozon_card_price,
    balance, balance_fbs, days_in_stock, days_in_site, sales, sales_estimated,
    sales_per_day_average, sales_per_comments, revenue, revenue_estimated, days_with_sales,
    average_if_in_stock, revenue_potential, revenue_average, lost_profit, lost_profit_percent,
    percent_from_revenue, model_id, model_revenue, model_revenue_percent, comments,
    comments_for_period, rating, is_fbs, sku_first_date, picscount, hasvideo, turnover_days,
    turnover_once, frozen_stocks, frozen_stocks_cost, frozen_stocks_percent, warehouses_count,
    name_length, raw
) VALUES `

const insertOzonNicheItemsOnConflictSQL = `
ON CONFLICT (niche_id, snapshot_date, nm_id) DO UPDATE SET
    name                  = EXCLUDED.name,
    brand                 = EXCLUDED.brand,
    seller                = EXCLUDED.seller,
    seller_id             = EXCLUDED.seller_id,
    category              = EXCLUDED.category,
    category_position     = EXCLUDED.category_position,
    categories_count      = EXCLUDED.categories_count,
    final_price           = EXCLUDED.final_price,
    final_price_average   = EXCLUDED.final_price_average,
    final_price_min       = EXCLUDED.final_price_min,
    final_price_max       = EXCLUDED.final_price_max,
    final_price_median    = EXCLUDED.final_price_median,
    start_price           = EXCLUDED.start_price,
    ozon_card_price       = EXCLUDED.ozon_card_price,
    balance               = EXCLUDED.balance,
    balance_fbs           = EXCLUDED.balance_fbs,
    days_in_stock         = EXCLUDED.days_in_stock,
    days_in_site          = EXCLUDED.days_in_site,
    sales                 = EXCLUDED.sales,
    sales_estimated       = EXCLUDED.sales_estimated,
    sales_per_day_average = EXCLUDED.sales_per_day_average,
    sales_per_comments    = EXCLUDED.sales_per_comments,
    revenue               = EXCLUDED.revenue,
    revenue_estimated     = EXCLUDED.revenue_estimated,
    days_with_sales       = EXCLUDED.days_with_sales,
    average_if_in_stock   = EXCLUDED.average_if_in_stock,
    revenue_potential     = EXCLUDED.revenue_potential,
    revenue_average       = EXCLUDED.revenue_average,
    lost_profit           = EXCLUDED.lost_profit,
    lost_profit_percent   = EXCLUDED.lost_profit_percent,
    percent_from_revenue  = EXCLUDED.percent_from_revenue,
    model_id              = EXCLUDED.model_id,
    model_revenue         = EXCLUDED.model_revenue,
    model_revenue_percent = EXCLUDED.model_revenue_percent,
    comments              = EXCLUDED.comments,
    comments_for_period   = EXCLUDED.comments_for_period,
    rating                = EXCLUDED.rating,
    is_fbs                = EXCLUDED.is_fbs,
    sku_first_date        = EXCLUDED.sku_first_date,
    picscount             = EXCLUDED.picscount,
    hasvideo              = EXCLUDED.hasvideo,
    turnover_days         = EXCLUDED.turnover_days,
    turnover_once         = EXCLUDED.turnover_once,
    frozen_stocks         = EXCLUDED.frozen_stocks,
    frozen_stocks_cost    = EXCLUDED.frozen_stocks_cost,
    frozen_stocks_percent = EXCLUDED.frozen_stocks_percent,
    warehouses_count      = EXCLUDED.warehouses_count,
    name_length           = EXCLUDED.name_length,
    raw                   = EXCLUDED.raw,
    updated_at            = now()
`

const ozonNicheItemsCols = 52

// SaveNicheItems upsert-ит товары ниши.
func (r *PgMpStatsOzonRepo) SaveNicheItems(ctx context.Context, rows []mpstatsozon.NicheItemRow) (int, error) {
	type key struct {
		N int64
		D string
		I int64
	}
	seen := make(map[key]bool, len(rows))
	dedup := rows[:0:0]
	for _, row := range rows {
		k := key{row.NicheID, row.SnapshotDate, row.NMID}
		if row.NMID == 0 || row.SnapshotDate == "" || seen[k] {
			continue
		}
		seen[k] = true
		dedup = append(dedup, row)
	}
	return ozonSaveRows(r.pool, ctx, "niche_items", dedup, pgOzonNicheItemsChunk, ozonNicheItemsCols,
		insertOzonNicheItemsPrefixSQL, insertOzonNicheItemsOnConflictSQL,
		func(rows []mpstatsozon.NicheItemRow) (int, []any) {
			args := make([]any, 0, len(rows)*ozonNicheItemsCols)
			for _, row := range rows {
				args = append(args,
					row.NicheID, row.SnapshotDate, row.NMID, row.Name, row.Brand, row.Seller,
					row.SellerID.Int64(), row.Category, row.CategoryPosition.Int64(), row.CategoriesCount.Int64(),
					row.FinalPrice.Float(), row.FinalPriceAverage.Float(), row.FinalPriceMin.Float(),
					row.FinalPriceMax.Float(), row.FinalPriceMedian.Float(), row.StartPrice.Float(), row.OzonCardPrice.Float(),
					row.Balance.Int64(), row.BalanceFBS.Int64(), row.DaysInStock.Int64(), row.DaysInSite.Int64(),
					row.Sales.Int64(), row.SalesEstimated.Int64(), row.SalesPerDayAverage.Float(),
					row.SalesPerComments.Float(), row.Revenue.Float(), row.RevenueEstimated.Float(),
					row.DaysWithSales.Int64(), row.AverageIfInStock.Float(), row.RevenuePotential.Float(),
					row.RevenueAverage.Float(), row.LostProfit.Float(), row.LostProfitPercent.Float(),
					row.PercentFromRevenue.Float(), row.ModelID.Int64(), row.ModelRevenue.Float(),
					row.ModelRevenuePercent.Float(), row.Comments.Int64(), row.CommentsForPeriod.Int64(),
					row.Rating.Float(), row.IsFBS.Int64(), nilIfEmpty(row.SKUFirstDate), row.PicsCount.Int64(),
					row.HasVideo.Int64(), row.TurnoverDays.Float(), row.TurnoverOnce.Float(),
					row.FrozenStocks.Int64(), row.FrozenStocksCost.Float(), row.FrozenStocksPercent.Float(),
					row.WarehousesCount.Int64(), row.NameLength.Int64(), []byte(row.Raw),
				)
			}
			return len(rows), args
		})
}

const insertOzonNicheSellersPrefixSQL = `INSERT INTO raw.ozon_mpstats_niche_sellers (
    niche_id, snapshot_date, seller_id, position, name, ogrn,
    items, items_with_sells, items_with_sells_percent,
    brands, brands_with_sells, brands_with_sells_percent,
    sales, sales_estimated, revenue, revenue_estimated,
    sales_per_items_average, sales_per_items_with_sells_average,
    revenue_per_items_average, revenue_per_items_with_sells_average,
    balance, balance_price, avg_price, rating, comments, raw
) VALUES `

const insertOzonNicheSellersOnConflictSQL = `
ON CONFLICT (niche_id, snapshot_date, seller_id) DO UPDATE SET
    position                             = EXCLUDED.position,
    name                                 = EXCLUDED.name,
    ogrn                                 = EXCLUDED.ogrn,
    items                                = EXCLUDED.items,
    items_with_sells                     = EXCLUDED.items_with_sells,
    items_with_sells_percent             = EXCLUDED.items_with_sells_percent,
    brands                               = EXCLUDED.brands,
    brands_with_sells                    = EXCLUDED.brands_with_sells,
    brands_with_sells_percent            = EXCLUDED.brands_with_sells_percent,
    sales                                = EXCLUDED.sales,
    sales_estimated                      = EXCLUDED.sales_estimated,
    revenue                              = EXCLUDED.revenue,
    revenue_estimated                    = EXCLUDED.revenue_estimated,
    sales_per_items_average              = EXCLUDED.sales_per_items_average,
    sales_per_items_with_sells_average   = EXCLUDED.sales_per_items_with_sells_average,
    revenue_per_items_average            = EXCLUDED.revenue_per_items_average,
    revenue_per_items_with_sells_average = EXCLUDED.revenue_per_items_with_sells_average,
    balance                              = EXCLUDED.balance,
    balance_price                        = EXCLUDED.balance_price,
    avg_price                            = EXCLUDED.avg_price,
    rating                               = EXCLUDED.rating,
    comments                             = EXCLUDED.comments,
    raw                                  = EXCLUDED.raw,
    updated_at                           = now()
`

const ozonNicheSellersCols = 26

// dedupNicheSellerRows — дедуп по (niche_id, snapshot_date, seller_id);
// возвращает число дубликатов. seller_id=0 ВАЛИДЕН: собственный продавец
// Ozon «Озон» (live position=17, revenue=105 969 244); в
// raw.ozon_mpstats_niche_items seller_id=0 встречается 4 и 21 раз у ниш
// 7530/7545 (psql 09.12), NULL нет. Отбрасываем только строки без id
// (SellerIDPresent=false — Source такие уже отвергает), отрицательные id и
// пустые ключи. Дубликат — контрактный дрейф: SaveNicheSellers вернёт
// ошибку, а не молча потеряет строку.
func dedupNicheSellerRows(rows []mpstatsozon.NicheSellerRow) (dedup []mpstatsozon.NicheSellerRow, duplicates int) {
	type key struct {
		N int64
		D string
		S int64
	}
	seen := make(map[key]bool, len(rows))
	dedup = rows[:0:0]
	for _, row := range rows {
		k := key{row.NicheID, row.SnapshotDate, row.SellerID}
		if !row.SellerIDPresent || row.NicheID == 0 || row.SnapshotDate == "" || row.SellerID < 0 {
			continue
		}
		if seen[k] {
			duplicates++
			continue
		}
		seen[k] = true
		dedup = append(dedup, row)
	}
	return dedup, duplicates
}

// buildOzonNicheSellerArgs собирает 26 аргументов INSERT в порядке
// insertOzonNicheSellersPrefixSQL. Вынесен из SaveNicheSellers ради
// unit-теста порядка/типов без БД: перестановка position/seller_id иначе
// прошла бы все счётчики колонок и проявилась только живым INSERT.
func buildOzonNicheSellerArgs(rows []mpstatsozon.NicheSellerRow) (int, []any) {
	args := make([]any, 0, len(rows)*ozonNicheSellersCols)
	for _, row := range rows {
		args = append(args,
			row.NicheID, row.SnapshotDate, row.SellerID, row.Position.Int64(), row.Name, row.OGRN,
			row.Items.Int64(), row.ItemsWithSells.Int64(), row.ItemsWithSellsPercent.Float(),
			row.Brands.Int64(), row.BrandsWithSells.Int64(), row.BrandsWithSellsPercent.Float(),
			row.Sales.Int64(), row.SalesEstimated.Int64(), row.Revenue.Float(), row.RevenueEstimated.Float(),
			row.SalesPerItemsAverage.Float(), row.SalesPerItemsWithSellsAverage.Float(),
			row.RevenuePerItemsAverage.Float(), row.RevenuePerItemsWithSellsAverage.Float(),
			row.Balance.Int64(), row.BalancePrice.Float(), row.AvgPrice.Float(),
			row.Rating.Float(), row.Comments.Float(), []byte(row.Raw),
		)
	}
	return len(rows), args
}

// SaveNicheSellers upsert-ит топ-200 продавцов ниши. Дубликат ключа —
// ошибка (контрактный дрейф), а не молчаливая потеря строки.
func (r *PgMpStatsOzonRepo) SaveNicheSellers(ctx context.Context, rows []mpstatsozon.NicheSellerRow) (int, error) {
	dedup, dup := dedupNicheSellerRows(rows)
	if dup > 0 {
		return 0, fmt.Errorf("niche_sellers: %d дубликатов (niche_id, snapshot_date, seller_id) — контракт ручки изменился", dup)
	}
	return ozonSaveRows(r.pool, ctx, "niche_sellers", dedup, pgOzonNicheSellersChunk, ozonNicheSellersCols,
		insertOzonNicheSellersPrefixSQL, insertOzonNicheSellersOnConflictSQL, buildOzonNicheSellerArgs)
}

const insertOzonNicheKeywordsPrefixSQL = `INSERT INTO raw.ozon_mpstats_niche_keywords (
    niche_id, snapshot_date, word, count, wb_count, items_count, efficiency,
    period_start, period_end, raw
) VALUES `

// insertOzonNicheKeywordsOnConflictSQL — страховка: после DELETE конфликтов
// быть не должно, но upsert делает повторный чанк безопасным. period_start/
// period_end обновляются вместе с метриками: окно в строке не должно врать,
// если окно сменили.
const insertOzonNicheKeywordsOnConflictSQL = `
ON CONFLICT (niche_id, snapshot_date, word) DO UPDATE SET
    count        = EXCLUDED.count,
    wb_count     = EXCLUDED.wb_count,
    items_count  = EXCLUDED.items_count,
    efficiency   = EXCLUDED.efficiency,
    period_start = EXCLUDED.period_start,
    period_end   = EXCLUDED.period_end,
    raw          = EXCLUDED.raw,
    updated_at   = now()
`

const ozonNicheKeywordsCols = 10

// buildOzonNicheKeywordArgs собирает 10 аргументов INSERT в порядке
// insertOzonNicheKeywordsPrefixSQL. Вынесен из SaveNicheKeywords ради
// unit-теста порядка/типов без БД.
func buildOzonNicheKeywordArgs(rows []mpstatsozon.NicheKeywordRow) (int, []any) {
	args := make([]any, 0, len(rows)*ozonNicheKeywordsCols)
	for _, row := range rows {
		args = append(args,
			row.NicheID, row.SnapshotDate, row.Word,
			row.Count.Int64(), row.WBCount.Int64(), row.ItemsCount.Int64(), row.Efficiency.Float(),
			row.PeriodStart, row.PeriodEnd, []byte(row.Raw),
		)
	}
	return len(rows), args
}

// SaveNicheKeywords заменяет снапшот поисковых запросов ниши: DELETE
// (nicheID, snapshotDate) + INSERT rows в одной транзакции. Снапшоты других
// дат не трогаются; при ошибке любого чанка — rollback, старый снапшот
// остаётся нетронутым. Пустой (в т.ч. после dedup) набор не делает DELETE —
// снапшот не затирается. nicheID/snapshotDate задают область замены явно:
// строки обязаны им соответствовать, иначе DELETE одной области + INSERT
// чужой = потеря данных. Дубли word (contract drift) снимаются
// детерминированно, first-wins: ON CONFLICT в одном INSERT дал бы PG-ошибку
// «cannot affect row a second time».
func (r *PgMpStatsOzonRepo) SaveNicheKeywords(ctx context.Context, nicheID int64, snapshotDate string, rows []mpstatsozon.NicheKeywordRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	for _, row := range rows {
		if row.NicheID != nicheID || row.SnapshotDate != snapshotDate {
			return 0, fmt.Errorf(
				"niche_keywords: строка (%d, %q) вне области замены (%d, %q) — контракт записи нарушен",
				row.NicheID, row.SnapshotDate, nicheID, snapshotDate)
		}
	}
	seen := make(map[string]bool, len(rows))
	dedup := make([]mpstatsozon.NicheKeywordRow, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Word) == "" {
			continue
		}
		if seen[row.Word] {
			continue
		}
		seen[row.Word] = true
		dedup = append(dedup, row)
	}
	// Post-dedup guard: ответ целиком из пустых word не должен выполнить
	// DELETE и заменить снапшот пустым набором (keyword_rows=0, status=ok —
	// ложное «всё хорошо»). Вторая линия защиты, независимо от Downloader.
	if len(dedup) == 0 {
		return 0, nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("niche_keywords tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`DELETE FROM raw.ozon_mpstats_niche_keywords WHERE niche_id = $1 AND snapshot_date = $2`,
		nicheID, snapshotDate); err != nil {
		return 0, fmt.Errorf("niche_keywords delete: %w", err)
	}
	n, err := ozonSaveRows(tx, ctx, "niche_keywords", dedup, pgOzonNicheKeywordsChunk, ozonNicheKeywordsCols,
		insertOzonNicheKeywordsPrefixSQL, insertOzonNicheKeywordsOnConflictSQL, buildOzonNicheKeywordArgs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("niche_keywords commit: %w", err)
	}
	return n, nil
}

// ============================================================================
// Категорийный контур O4 (этапы C1–C3).
// ============================================================================

const insertOzonCategoriesPrefixSQL = `INSERT INTO raw.ozon_mpstats_categories (
    category_path, revenue, revenue_previous, sales, sales_previous,
    items, items_previous, items_with_sales, brands, sellers, snapshot_date, raw
) VALUES `

const insertOzonCategoriesOnConflictSQL = `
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
    updated_at        = now()
`

const ozonCategoriesCols = 12

// buildOzonCategoryArgs собирает 12 аргументов INSERT в порядке
// insertOzonCategoriesPrefixSQL. Вынесен ради unit-теста порядка/типов.
func buildOzonCategoryArgs(rows []mpstatsozon.CategoryRow) (int, []any) {
	args := make([]any, 0, len(rows)*ozonCategoriesCols)
	for _, row := range rows {
		args = append(args,
			row.Path, row.Revenue.Float(), row.RevenuePrevious.Float(),
			row.Sales.Int64(), row.SalesPrevious.Int64(),
			row.Items.Int64(), row.ItemsPrevious.Int64(), row.ItemsWithSales.Int64(),
			row.Brands.Int64(), row.Sellers.Int64(), row.SnapshotDate, []byte(row.Raw),
		)
	}
	return len(rows), args
}

// SaveCategories upsert-ит справочник категорий. Дедуп по нормализованному
// пути (first-wins, пустые пропускаются). Одна транзакция на все чанки — как
// SaveNiches: частично сохранённый справочник получил бы свежий updated_at,
// TTL 7д счёл бы его свежим, и следующие прогоны не перекачивали словарь.
func (r *PgMpStatsOzonRepo) SaveCategories(ctx context.Context, rows []mpstatsozon.CategoryRow) (int, error) {
	seen := make(map[string]bool, len(rows))
	dedup := rows[:0:0]
	for _, row := range rows {
		row.Path = mpstatsozon.NormalizeCategoryPath(row.Path)
		if row.Path == "" || seen[row.Path] {
			continue
		}
		seen[row.Path] = true
		dedup = append(dedup, row)
	}
	if len(dedup) == 0 {
		return 0, nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("categories tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	n, err := ozonSaveRows(tx, ctx, "categories", dedup, pgOzonCategoriesChunk, ozonCategoriesCols,
		insertOzonCategoriesPrefixSQL, insertOzonCategoriesOnConflictSQL, buildOzonCategoryArgs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("categories commit: %w", err)
	}
	return n, nil
}

// CategoriesFreshSince — обновлялся ли справочник категорий после t (TTL-гард).
func (r *PgMpStatsOzonRepo) CategoriesFreshSince(ctx context.Context, t time.Time) (bool, error) {
	var fresh bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM raw.ozon_mpstats_categories WHERE updated_at > $1)`, t).Scan(&fresh)
	return fresh, err
}

// CountCategories — число путей последнего среза справочника. Считать все
// строки нельзя: мёртвые пути после переименований остаются в таблице
// навсегда, и shrink-гард/инварианты ломались бы.
func (r *PgMpStatsOzonRepo) CountCategories(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM raw.ozon_mpstats_categories
WHERE snapshot_date = (SELECT MAX(snapshot_date) FROM raw.ozon_mpstats_categories)`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count categories: %w", err)
	}
	return n, nil
}

// LoadCategoryPaths — словарь путей последнего среза справочника (предки моста
// и сверка фокуса; мёртвые пути прошлых переименований не попадают).
func (r *PgMpStatsOzonRepo) LoadCategoryPaths(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
SELECT category_path FROM raw.ozon_mpstats_categories
WHERE snapshot_date = (SELECT MAX(snapshot_date) FROM raw.ozon_mpstats_categories)`)
	if err != nil {
		return nil, fmt.Errorf("load category paths: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scan category path: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LoadNichePaths возвращает id→путь ниш справочника. Запрошенные, но
// отсутствующие id получают пустую запись: Downloader считает это ошибкой
// (без пути ниши мост по ней не построить).
func (r *PgMpStatsOzonRepo) LoadNichePaths(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	for _, id := range ids {
		out[id] = ""
	}
	rows, err := r.pool.Query(ctx,
		`SELECT niche_id, category FROM raw.ozon_mpstats_niches WHERE niche_id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("load niche paths: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, fmt.Errorf("scan niche path: %w", err)
		}
		out[id] = path
	}
	return out, rows.Err()
}

// LoadFocusCategories возвращает фокус-набор C3: per-category ПОСЛЕДНИЙ срез
// моста (не один глобальный MAX — после обрыва прогона часть категорий на d2,
// часть на d1), Σrevenue связей по категории, сортировка по весу desc, cap
// limit. Вес = Σrevenue связей последнего среза = выручка категории за окно
// моста (эвристика ВЫБОРА набора, не хранимая метрика).
func (r *PgMpStatsOzonRepo) LoadFocusCategories(ctx context.Context, limit int) ([]mpstatsozon.CategoryFocus, error) {
	rows, err := r.pool.Query(ctx, `
		WITH latest AS (
		    SELECT category_path, MAX(snapshot_date) AS d
		    FROM raw.ozon_mpstats_niche_categories GROUP BY category_path
		)
		SELECT nc.category_path, COALESCE(SUM(nc.revenue), 0) AS weight
		FROM raw.ozon_mpstats_niche_categories nc
		JOIN latest l ON nc.category_path = l.category_path AND nc.snapshot_date = l.d
		GROUP BY nc.category_path
		ORDER BY weight DESC, nc.category_path
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("load focus categories: %w", err)
	}
	defer rows.Close()
	var out []mpstatsozon.CategoryFocus
	for rows.Next() {
		var f mpstatsozon.CategoryFocus
		if err := rows.Scan(&f.Path, &f.Weight); err != nil {
			return nil, fmt.Errorf("scan focus category: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

const insertOzonNicheCategoriesPrefixSQL = `INSERT INTO raw.ozon_mpstats_niche_categories (
    category_path, snapshot_date, niche_id, rank, period_start, period_end, name,
    revenue_percent, sales, sales_estimated, balance, revenue, revenue_estimated,
    revenue_potential, revenue_per_items_average, revenue_per_items_with_sells_average,
    lost_profit, lost_profit_percent, items, items_with_sells, items_with_sells_percent,
    items_with_count, items_with_count_percent, live_items, sellers, sellers_with_sells,
    sellers_with_sells_percent, brands, brands_with_sells, brands_with_sells_percent,
    sales_per_items_average, sales_per_items_with_sells_average, avg_price,
    avg_price_with_sells, min_price, min_price_with_sells, max_price,
    max_price_with_sells, median_price, median_price_with_sells, rating,
    rating_with_sells, comments, turnover_in_days, raw
) VALUES `

const insertOzonNicheCategoriesOnConflictSQL = `
ON CONFLICT (category_path, snapshot_date, niche_id) DO UPDATE SET
    rank                                 = EXCLUDED.rank,
    period_start                         = EXCLUDED.period_start,
    period_end                           = EXCLUDED.period_end,
    name                                 = EXCLUDED.name,
    revenue_percent                      = EXCLUDED.revenue_percent,
    sales                                = EXCLUDED.sales,
    sales_estimated                      = EXCLUDED.sales_estimated,
    balance                              = EXCLUDED.balance,
    revenue                              = EXCLUDED.revenue,
    revenue_estimated                    = EXCLUDED.revenue_estimated,
    revenue_potential                    = EXCLUDED.revenue_potential,
    revenue_per_items_average            = EXCLUDED.revenue_per_items_average,
    revenue_per_items_with_sells_average = EXCLUDED.revenue_per_items_with_sells_average,
    lost_profit                          = EXCLUDED.lost_profit,
    lost_profit_percent                  = EXCLUDED.lost_profit_percent,
    items                                = EXCLUDED.items,
    items_with_sells                     = EXCLUDED.items_with_sells,
    items_with_sells_percent             = EXCLUDED.items_with_sells_percent,
    items_with_count                     = EXCLUDED.items_with_count,
    items_with_count_percent             = EXCLUDED.items_with_count_percent,
    live_items                           = EXCLUDED.live_items,
    sellers                              = EXCLUDED.sellers,
    sellers_with_sells                   = EXCLUDED.sellers_with_sells,
    sellers_with_sells_percent           = EXCLUDED.sellers_with_sells_percent,
    brands                               = EXCLUDED.brands,
    brands_with_sells                    = EXCLUDED.brands_with_sells,
    brands_with_sells_percent            = EXCLUDED.brands_with_sells_percent,
    sales_per_items_average              = EXCLUDED.sales_per_items_average,
    sales_per_items_with_sells_average   = EXCLUDED.sales_per_items_with_sells_average,
    avg_price                            = EXCLUDED.avg_price,
    avg_price_with_sells                 = EXCLUDED.avg_price_with_sells,
    min_price                            = EXCLUDED.min_price,
    min_price_with_sells                 = EXCLUDED.min_price_with_sells,
    max_price                            = EXCLUDED.max_price,
    max_price_with_sells                 = EXCLUDED.max_price_with_sells,
    median_price                         = EXCLUDED.median_price,
    median_price_with_sells              = EXCLUDED.median_price_with_sells,
    rating                               = EXCLUDED.rating,
    rating_with_sells                    = EXCLUDED.rating_with_sells,
    comments                             = EXCLUDED.comments,
    turnover_in_days                     = EXCLUDED.turnover_in_days,
    raw                                  = EXCLUDED.raw,
    updated_at                           = now()
`

const ozonNicheCategoriesCols = 45

// buildOzonCategoryNicheArgs собирает 45 аргументов INSERT в порядке
// insertOzonNicheCategoriesPrefixSQL (nullable-поля — через Ptr(): nil = NULL).
func buildOzonCategoryNicheArgs(rows []mpstatsozon.CategoryNicheRow) (int, []any) {
	args := make([]any, 0, len(rows)*ozonNicheCategoriesCols)
	for _, row := range rows {
		args = append(args,
			row.CategoryPath, row.SnapshotDate, row.NicheID, row.Rank, row.PeriodStart, row.PeriodEnd, row.Name,
			row.RevenuePercent.Float(), row.Sales.Int64(), row.SalesEstimated.Int64(), row.Balance.Int64(),
			row.Revenue.Float(), row.RevenueEstimated.Float(), row.RevenuePotential.Float(),
			row.RevenuePerItemsAverage.Float(), row.RevenuePerItemsWithSellsAverage.Float(),
			row.LostProfit.Float(), row.LostProfitPercent.Float(),
			row.Items.Int64(), row.ItemsWithSells.Int64(), row.ItemsWithSellsPercent.Float(),
			row.ItemsWithCount.Int64(), row.ItemsWithCountPercent.Float(), row.LiveItems.Int64(),
			row.Sellers.Int64(), row.SellersWithSells.Int64(), row.SellersWithSellsPercent.Float(),
			row.Brands.Int64(), row.BrandsWithSells.Int64(), row.BrandsWithSellsPercent.Float(),
			row.SalesPerItemsAverage.Float(), row.SalesPerItemsWithSellsAverage.Float(),
			row.AvgPrice.Float(), row.AvgPriceWithSells.Ptr(),
			row.MinPrice.Float(), row.MinPriceWithSells.Float(), row.MaxPrice.Float(), row.MaxPriceWithSells.Float(),
			row.MedianPrice.Float(), row.MedianPriceWithSells.Ptr(),
			row.Rating.Ptr(), row.RatingWithSells.Ptr(), row.Comments.Ptr(),
			row.TurnoverInDays.Float(), []byte(row.Raw),
		)
	}
	return len(rows), args
}

// SaveCategoryNiches заменяет срез моста (categoryPath, snapshotDate):
// DELETE + INSERT в одной транзакции. Строки обязаны соответствовать области
// (иначе DELETE одной области + INSERT чужой = потеря данных); дубликат
// niche_id — ошибка (второй рубеж: Downloader уже считает дубли в Errors);
// пустой (после dedup) набор DELETE не делает — срез не затирается.
func (r *PgMpStatsOzonRepo) SaveCategoryNiches(ctx context.Context, categoryPath, snapshotDate string, rows []mpstatsozon.CategoryNicheRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	seen := make(map[int64]bool, len(rows))
	dedup := rows[:0:0]
	for _, row := range rows {
		if row.CategoryPath != categoryPath || row.SnapshotDate != snapshotDate {
			return 0, fmt.Errorf(
				"niche_categories: строка (%q, %q) вне области замены (%q, %q) — контракт записи нарушен",
				row.CategoryPath, row.SnapshotDate, categoryPath, snapshotDate)
		}
		if seen[row.NicheID] {
			return 0, fmt.Errorf("niche_categories %q: дубликат niche_id=%d — контракт ручки изменился",
				categoryPath, row.NicheID)
		}
		seen[row.NicheID] = true
		dedup = append(dedup, row)
	}
	if len(dedup) == 0 {
		return 0, nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("niche_categories tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`DELETE FROM raw.ozon_mpstats_niche_categories WHERE category_path = $1 AND snapshot_date = $2`,
		categoryPath, snapshotDate); err != nil {
		return 0, fmt.Errorf("niche_categories delete: %w", err)
	}
	n, err := ozonSaveRows(tx, ctx, "niche_categories", dedup, pgOzonNicheCategoriesChunk, ozonNicheCategoriesCols,
		insertOzonNicheCategoriesPrefixSQL, insertOzonNicheCategoriesOnConflictSQL, buildOzonCategoryNicheArgs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("niche_categories commit: %w", err)
	}
	return n, nil
}

const insertOzonCategoryDailyPrefixSQL = `INSERT INTO raw.ozon_mpstats_category_daily (
    category_path, period_date, coverage_days, window_d1, window_d2,
    balance, balance_price, avg_price, avg_sale_price, items, items_with_sells,
    brands, brands_with_sells, sellers, sellers_with_sells,
    sales, sales_estimated, revenue, revenue_estimated, comments, rating, raw
) VALUES `

// insertOzonCategoryDailyOnConflictSQL — upsert БЕЗ УМЕНЬШЕНИЯ ПОКРЫТИЯ:
// ежедневный скользящий d1 иначе перезаписывал бы сохранённую неделю всё более
// коротким фрагментом (клип ведущего бакета доказан: 20.34 млрд → 7.67 млрд).
// Равное покрытие перезаписывается (коррекции API), меньшее — игнорируется.
const insertOzonCategoryDailyOnConflictSQL = `
ON CONFLICT (category_path, period_date) DO UPDATE SET
    coverage_days      = EXCLUDED.coverage_days,
    window_d1          = EXCLUDED.window_d1,
    window_d2          = EXCLUDED.window_d2,
    balance            = EXCLUDED.balance,
    balance_price      = EXCLUDED.balance_price,
    avg_price          = EXCLUDED.avg_price,
    avg_sale_price     = EXCLUDED.avg_sale_price,
    items              = EXCLUDED.items,
    items_with_sells   = EXCLUDED.items_with_sells,
    brands             = EXCLUDED.brands,
    brands_with_sells  = EXCLUDED.brands_with_sells,
    sellers            = EXCLUDED.sellers,
    sellers_with_sells = EXCLUDED.sellers_with_sells,
    sales              = EXCLUDED.sales,
    sales_estimated    = EXCLUDED.sales_estimated,
    revenue            = EXCLUDED.revenue,
    revenue_estimated  = EXCLUDED.revenue_estimated,
    comments           = EXCLUDED.comments,
    rating             = EXCLUDED.rating,
    raw                = EXCLUDED.raw,
    updated_at         = now()
WHERE EXCLUDED.coverage_days >= raw.ozon_mpstats_category_daily.coverage_days
`

const ozonCategoryDailyCols = 22

// buildOzonCategoryDailyArgs собирает 22 аргумента INSERT в порядке
// insertOzonCategoryDailyPrefixSQL.
func buildOzonCategoryDailyArgs(rows []mpstatsozon.CategoryDailyRow) (int, []any) {
	args := make([]any, 0, len(rows)*ozonCategoryDailyCols)
	for _, row := range rows {
		args = append(args,
			row.CategoryPath, row.PeriodDate, row.CoverageDays, row.WindowD1, row.WindowD2,
			row.Balance.Int64(), row.BalancePrice.Float(), row.AvgPrice.Float(), row.AvgSalePrice.Float(),
			row.Items.Int64(), row.ItemsWithSells.Int64(), row.Brands.Int64(), row.BrandsWithSells.Int64(),
			row.Sellers.Int64(), row.SellersWithSells.Int64(),
			row.Sales.Int64(), row.SalesEstimated.Int64(), row.Revenue.Float(), row.RevenueEstimated.Float(),
			row.Comments.Float(), row.Rating.Float(), []byte(row.Raw),
		)
	}
	return len(rows), args
}

// SaveCategoryDaily upsert-ит недельные бакеты категорий. Дедуп по
// (category_path, period_date) в рамках вызова; пустые ключи и
// coverage_days <= 0 пропускаются (до-O4/битые строки не должны писать).
// Возвращает RowsAffected: строки, отклонённые WHERE-условием (меньшее
// покрытие), не считаются — на первом прогоне окна счётчик = выкачанному,
// далее ≤ выкачанного.
func (r *PgMpStatsOzonRepo) SaveCategoryDaily(ctx context.Context, rows []mpstatsozon.CategoryDailyRow) (int, error) {
	type key struct {
		P string
		D string
	}
	seen := make(map[key]bool, len(rows))
	dedup := rows[:0:0]
	for _, row := range rows {
		if row.CategoryPath == "" || row.PeriodDate == "" || row.CoverageDays <= 0 {
			continue
		}
		k := key{row.CategoryPath, row.PeriodDate}
		if seen[k] {
			continue
		}
		seen[k] = true
		dedup = append(dedup, row)
	}
	if len(dedup) == 0 {
		return 0, nil
	}
	return ozonSaveRows(r.pool, ctx, "category_daily", dedup, pgOzonCategoryDailyChunk, ozonCategoryDailyCols,
		insertOzonCategoryDailyPrefixSQL, insertOzonCategoryDailyOnConflictSQL, buildOzonCategoryDailyArgs)
}

const insertOzonCategorySellersPrefixSQL = `INSERT INTO raw.ozon_mpstats_category_sellers (
    category_path, snapshot_date, seller_id, position, name, ogrn,
    items, items_with_sells, items_with_sells_percent,
    brands, brands_with_sells, brands_with_sells_percent,
    sales, sales_estimated, revenue, revenue_estimated,
    sales_per_items_average, sales_per_items_with_sells_average,
    revenue_per_items_average, revenue_per_items_with_sells_average,
    balance, balance_price, avg_price, rating, comments, raw
) VALUES `

// insertOzonCategorySellersOnConflictSQL — страховка: после DELETE конфликтов
// быть не должно, но upsert делает повторный чанк безопасным.
const insertOzonCategorySellersOnConflictSQL = `
ON CONFLICT (category_path, snapshot_date, seller_id) DO UPDATE SET
    position                             = EXCLUDED.position,
    name                                 = EXCLUDED.name,
    ogrn                                 = EXCLUDED.ogrn,
    items                                = EXCLUDED.items,
    items_with_sells                     = EXCLUDED.items_with_sells,
    items_with_sells_percent             = EXCLUDED.items_with_sells_percent,
    brands                               = EXCLUDED.brands,
    brands_with_sells                    = EXCLUDED.brands_with_sells,
    brands_with_sells_percent            = EXCLUDED.brands_with_sells_percent,
    sales                                = EXCLUDED.sales,
    sales_estimated                      = EXCLUDED.sales_estimated,
    revenue                              = EXCLUDED.revenue,
    revenue_estimated                    = EXCLUDED.revenue_estimated,
    sales_per_items_average              = EXCLUDED.sales_per_items_average,
    sales_per_items_with_sells_average   = EXCLUDED.sales_per_items_with_sells_average,
    revenue_per_items_average            = EXCLUDED.revenue_per_items_average,
    revenue_per_items_with_sells_average = EXCLUDED.revenue_per_items_with_sells_average,
    balance                              = EXCLUDED.balance,
    balance_price                        = EXCLUDED.balance_price,
    avg_price                            = EXCLUDED.avg_price,
    rating                               = EXCLUDED.rating,
    comments                             = EXCLUDED.comments,
    raw                                  = EXCLUDED.raw,
    updated_at                           = now()
`

const ozonCategorySellersCols = 26

// buildOzonCategorySellerArgs собирает 26 аргументов INSERT в порядке
// insertOzonCategorySellersPrefixSQL.
func buildOzonCategorySellerArgs(rows []mpstatsozon.CategorySellerRow) (int, []any) {
	args := make([]any, 0, len(rows)*ozonCategorySellersCols)
	for _, row := range rows {
		args = append(args,
			row.CategoryPath, row.SnapshotDate, row.SellerID, row.Position.Int64(), row.Name, row.OGRN,
			row.Items.Int64(), row.ItemsWithSells.Int64(), row.ItemsWithSellsPercent.Float(),
			row.Brands.Int64(), row.BrandsWithSells.Int64(), row.BrandsWithSellsPercent.Float(),
			row.Sales.Int64(), row.SalesEstimated.Int64(), row.Revenue.Float(), row.RevenueEstimated.Float(),
			row.SalesPerItemsAverage.Float(), row.SalesPerItemsWithSellsAverage.Float(),
			row.RevenuePerItemsAverage.Float(), row.RevenuePerItemsWithSellsAverage.Float(),
			row.Balance.Int64(), row.BalancePrice.Float(), row.AvgPrice.Float(),
			row.Rating.Float(), row.Comments.Float(), []byte(row.Raw),
		)
	}
	return len(rows), args
}

// dedupCategorySellerRows — дедуп по (category_path, snapshot_date, seller_id);
// возвращает уникальные строки и число дубликатов. Пропускаются строки без id
// (SellerIDPresent=false — Source такие уже отвергает), отрицательные id и
// пустые ключи. Дубликат — контрактный дрейф: SaveCategorySellers вернёт
// ошибку, а не молча потеряет строку.
func dedupCategorySellerRows(rows []mpstatsozon.CategorySellerRow) (dedup []mpstatsozon.CategorySellerRow, duplicates int) {
	type key struct {
		P string
		D string
		S int64
	}
	seen := make(map[key]bool, len(rows))
	dedup = rows[:0:0]
	for _, row := range rows {
		if !row.SellerIDPresent || row.CategoryPath == "" || row.SnapshotDate == "" || row.SellerID < 0 {
			continue
		}
		k := key{row.CategoryPath, row.SnapshotDate, row.SellerID}
		if seen[k] {
			duplicates++
			continue
		}
		seen[k] = true
		dedup = append(dedup, row)
	}
	return dedup, duplicates
}

// SaveCategorySellers заменяет срез продавцов области
// (category_path, snapshot_date): DELETE + INSERT в одной транзакции — иначе
// повторный прогон той же даты при сдвиге топ-200 оставил бы >200 строк на
// срез. Все строки вызова обязаны быть одной области (Downloader качает по
// категории); дубликат seller_id — ошибка; пустой набор DELETE не делает.
func (r *PgMpStatsOzonRepo) SaveCategorySellers(ctx context.Context, rows []mpstatsozon.CategorySellerRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	path, date := rows[0].CategoryPath, rows[0].SnapshotDate
	if path == "" || date == "" {
		return 0, fmt.Errorf("category_sellers: пустая область замены (%q, %q)", path, date)
	}
	for _, row := range rows {
		if row.CategoryPath != path || row.SnapshotDate != date {
			return 0, fmt.Errorf(
				"category_sellers: строка (%q, %q) вне области замены (%q, %q) — контракт записи нарушен",
				row.CategoryPath, row.SnapshotDate, path, date)
		}
	}
	dedup, dup := dedupCategorySellerRows(rows)
	if dup > 0 {
		return 0, fmt.Errorf("category_sellers %q: %d дубликатов seller_id — контракт ручки изменился", path, dup)
	}
	if len(dedup) == 0 {
		return 0, nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("category_sellers tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`DELETE FROM raw.ozon_mpstats_category_sellers WHERE category_path = $1 AND snapshot_date = $2`,
		path, date); err != nil {
		return 0, fmt.Errorf("category_sellers delete: %w", err)
	}
	n, err := ozonSaveRows(tx, ctx, "category_sellers", dedup, pgOzonCategorySellersChunk, ozonCategorySellersCols,
		insertOzonCategorySellersPrefixSQL, insertOzonCategorySellersOnConflictSQL, buildOzonCategorySellerArgs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("category_sellers commit: %w", err)
	}
	return n, nil
}

// ============================================================================
// Блок D O5 (этапы D1–D2): ряд частотности слова и слова/позиции SKU.
// ============================================================================

const insertOzonKeywordFrequencyPrefixSQL = `INSERT INTO raw.ozon_mpstats_keyword_frequency (
    keyword, date, frequency, raw
) VALUES `

// insertOzonKeywordFrequencyOnConflictSQL — upsert точки ряда: ретроспективные
// правки провайдера применяются; fetched_at = now() на затронутых строках —
// маркер свежести СЛОВА для TTL. Точки, выпавшие из ответа, не удаляются.
const insertOzonKeywordFrequencyOnConflictSQL = `
ON CONFLICT (keyword, date) DO UPDATE SET
    frequency  = EXCLUDED.frequency,
    raw        = EXCLUDED.raw,
    fetched_at = now()
`

const ozonKeywordFrequencyCols = 4

// buildOzonKeywordFrequencyArgs собирает 4 аргумента INSERT в порядке
// insertOzonKeywordFrequencyPrefixSQL. frequency — nullableNum: null уходит
// SQL NULL (не 0); raw — исходный JSON элемента.
func buildOzonKeywordFrequencyArgs(rows []mpstatsozon.KeywordFrequencyRow) (int, []any) {
	args := make([]any, 0, len(rows)*ozonKeywordFrequencyCols)
	for _, row := range rows {
		args = append(args, row.Keyword, row.Date, row.Frequency.Int64Ptr(), []byte(row.Raw))
	}
	return len(rows), args
}

// SaveKeywordFrequency upsert-ит точки ряда слова ОДНОЙ транзакцией на все
// чанки: частичная запись обновила бы MAX(fetched_at) при усечённом ряде, и
// слово считалось бы свежим с дырой. Пустой (после dedup) набор → 0, nil:
// DELETE не делается, fetched_at не двигается (пустой ответ оставляет слово
// протухшим). Дубли дат — first-wins (контрактный дрейф считает Downloader).
func (r *PgMpStatsOzonRepo) SaveKeywordFrequency(ctx context.Context, keyword string, rows []mpstatsozon.KeywordFrequencyRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	seen := make(map[string]bool, len(rows))
	dedup := make([]mpstatsozon.KeywordFrequencyRow, 0, len(rows))
	for _, row := range rows {
		date := strings.TrimSpace(row.Date)
		if date == "" || seen[date] {
			continue
		}
		seen[date] = true
		row.Keyword = keyword
		row.Date = date
		dedup = append(dedup, row)
	}
	if len(dedup) == 0 {
		return 0, nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("keyword_frequency tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	n, err := ozonSaveRows(tx, ctx, "keyword_frequency", dedup, pgOzonKeywordFrequencyChunk, ozonKeywordFrequencyCols,
		insertOzonKeywordFrequencyPrefixSQL, insertOzonKeywordFrequencyOnConflictSQL, buildOzonKeywordFrequencyArgs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("keyword_frequency commit: %w", err)
	}
	return n, nil
}

// KeywordFrequencyStaleSince — STALE-подмножество слов: нет строки или
// MAX(fetched_at) < cutoff (TTL per word, D1; гейт ДО запросов). Слово без
// строк всегда stale: пустой ответ не двигает fetched_at.
func (r *PgMpStatsOzonRepo) KeywordFrequencyStaleSince(ctx context.Context, words []string, cutoff time.Time) ([]string, error) {
	if len(words) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
SELECT keyword, MAX(fetched_at)
FROM raw.ozon_mpstats_keyword_frequency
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

// LoadFrequencySeed возвращает seed D1: топ-K слов (count desc, tie word)
// ПОСЛЕДНЕГО среза /niche/keywords каждой ниши из nicheIDs (per-niche
// MAX(snapshot_date), прецедент LoadFocusCategories); пустой nicheIDs → nil.
// Ранг по count — В ПРЕДЕЛАХ ниши: шкала count между нишами несопоставима.
func (r *PgMpStatsOzonRepo) LoadFrequencySeed(ctx context.Context, nicheIDs []int64, topPerNiche int) ([]mpstatsozon.NicheWordSeed, error) {
	if len(nicheIDs) == 0 {
		return nil, nil
	}
	if topPerNiche <= 0 {
		topPerNiche = 25
	}
	rows, err := r.pool.Query(ctx, `
WITH latest AS (
    SELECT niche_id, MAX(snapshot_date) AS d
    FROM raw.ozon_mpstats_niche_keywords
    WHERE niche_id = ANY($2)
    GROUP BY niche_id
), ranked AS (
    SELECT k.niche_id, k.word, k.count,
           ROW_NUMBER() OVER (PARTITION BY k.niche_id ORDER BY k.count DESC, k.word) AS rn
    FROM raw.ozon_mpstats_niche_keywords k
    JOIN latest l ON k.niche_id = l.niche_id AND k.snapshot_date = l.d
)
SELECT niche_id, word, COALESCE(count, 0)
FROM ranked WHERE rn <= $1
ORDER BY niche_id, rn`, topPerNiche, nicheIDs)
	if err != nil {
		return nil, fmt.Errorf("load frequency seed: %w", err)
	}
	defer rows.Close()
	var out []mpstatsozon.NicheWordSeed
	for rows.Next() {
		var s mpstatsozon.NicheWordSeed
		if err := rows.Scan(&s.NicheID, &s.Word, &s.Count); err != nil {
			return nil, fmt.Errorf("scan frequency seed: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

const insertOzonItemKeywordsPrefixSQL = `INSERT INTO raw.ozon_mpstats_item_keywords (
    nm_id, snapshot_date, query, rank, count, total, avg_position,
    positions, positions_len, window_d1, window_d2, words_total, raw
) VALUES `

// insertOzonItemKeywordsOnConflictSQL — страховка: после DELETE области
// конфликтов быть не должно, но upsert делает повторный чанк безопасным.
const insertOzonItemKeywordsOnConflictSQL = `
ON CONFLICT (nm_id, snapshot_date, query) DO UPDATE SET
    rank          = EXCLUDED.rank,
    count         = EXCLUDED.count,
    total         = EXCLUDED.total,
    avg_position  = EXCLUDED.avg_position,
    positions     = EXCLUDED.positions,
    positions_len = EXCLUDED.positions_len,
    window_d1     = EXCLUDED.window_d1,
    window_d2     = EXCLUDED.window_d2,
    words_total   = EXCLUDED.words_total,
    raw           = EXCLUDED.raw,
    updated_at    = now()
`

const ozonItemKeywordsCols = 13

// buildOzonItemKeywordArgs собирает 13 аргументов INSERT в порядке
// insertOzonItemKeywordsPrefixSQL. positions — JSONB (null-элементы
// сохраняются), positions_len = длина массива; rank обязателен (назначает
// Downloader после локальной сортировки count desc).
func buildOzonItemKeywordArgs(rows []mpstatsozon.ItemKeywordRow) (int, []any) {
	args := make([]any, 0, len(rows)*ozonItemKeywordsCols)
	for _, row := range rows {
		args = append(args,
			row.NMID, row.SnapshotDate, row.Query, row.Rank,
			row.Count.Int64(), row.Total.Int64(), row.AvgPosition.Float(),
			row.Positions.JSONArg(), row.Positions.Len(),
			row.WindowD1, row.WindowD2, row.WordsTotal, []byte(row.Raw),
		)
	}
	return len(rows), args
}

// SaveItemKeywords заменяет срез области (nmID, snapshotDate): DELETE +
// INSERT в одной транзакции (повторный прогон той же даты не оставляет слова
// прошлого ответа). Строки обязаны соответствовать области; дубликат query —
// ошибка (второй рубеж: Downloader уже считает дубли в Errors); пустой query
// пропускается; rank <= 0 — ошибка (Downloader обязан назначить сортировку).
// Пустой (после отбора) набор DELETE не делает — срез не затирается.
func (r *PgMpStatsOzonRepo) SaveItemKeywords(ctx context.Context, nmID int64, snapshotDate string, rows []mpstatsozon.ItemKeywordRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	seen := make(map[string]bool, len(rows))
	dedup := make([]mpstatsozon.ItemKeywordRow, 0, len(rows))
	for _, row := range rows {
		if row.NMID != nmID || row.SnapshotDate != snapshotDate {
			return 0, fmt.Errorf(
				"item_keywords: строка (%d, %q) вне области замены (%d, %q) — контракт записи нарушен",
				row.NMID, row.SnapshotDate, nmID, snapshotDate)
		}
		q := strings.TrimSpace(row.Query)
		if q == "" {
			continue
		}
		if seen[q] {
			return 0, fmt.Errorf("item_keywords %d@%s: дубликат query=%q — контракт ручки изменился",
				nmID, snapshotDate, row.Query)
		}
		if row.Rank <= 0 {
			return 0, fmt.Errorf("item_keywords %d@%s: rank не назначен (query=%q) — нарушен порядок записи",
				nmID, snapshotDate, row.Query)
		}
		seen[q] = true
		dedup = append(dedup, row)
	}
	if len(dedup) == 0 {
		return 0, nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("item_keywords tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`DELETE FROM raw.ozon_mpstats_item_keywords WHERE nm_id = $1 AND snapshot_date = $2`,
		nmID, snapshotDate); err != nil {
		return 0, fmt.Errorf("item_keywords delete: %w", err)
	}
	n, err := ozonSaveRows(tx, ctx, "item_keywords", dedup, pgOzonItemKeywordsChunk, ozonItemKeywordsCols,
		insertOzonItemKeywordsPrefixSQL, insertOzonItemKeywordsOnConflictSQL, buildOzonItemKeywordArgs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("item_keywords commit: %w", err)
	}
	return n, nil
}

// ItemKeywordsStaleSince — STALE-подмножество SKU: нет снапшота или
// MAX(updated_at) < cutoff (TTL per SKU, D2). TTL по МАРКЕРУ СЪЁМКИ, не по
// snapshot_date: при --date-бэкфилле snapshot_date уходит в прошлое, и TTL по
// дате снапшота считал бы SKU протухшим вечно.
func (r *PgMpStatsOzonRepo) ItemKeywordsStaleSince(ctx context.Context, nmIDs []int64, cutoff time.Time) ([]int64, error) {
	if len(nmIDs) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
SELECT nm_id, MAX(updated_at)
FROM raw.ozon_mpstats_item_keywords
WHERE nm_id = ANY($1)
GROUP BY nm_id`, nmIDs)
	if err != nil {
		return nil, fmt.Errorf("item keywords staleness: %w", err)
	}
	defer rows.Close()
	fresh := make(map[int64]bool, len(nmIDs))
	for rows.Next() {
		var id int64
		var last time.Time
		if err := rows.Scan(&id, &last); err != nil {
			return nil, fmt.Errorf("scan item keywords staleness: %w", err)
		}
		if !last.Before(cutoff) {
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

// LoadFocusSKUs возвращает фокус D2: топ limit по MAX(revenue) ПОСЛЕДНЕГО
// снапшота /niche/items КАЖДОЙ ниши из nicheIDs. MAX, а не SUM: один товар
// живёт в нескольких нишах — SUM дал бы двойной счёт; SUM по snapshot_date
// запрещён контрактом таблицы. Вес = revenue окна вызова [d1,d2] (в таблице
// окно не хранится) — эвристика выбора, не хранимая метрика. nicheIDs пуст → nil.
func (r *PgMpStatsOzonRepo) LoadFocusSKUs(ctx context.Context, nicheIDs []int64, limit int) ([]mpstatsozon.SkuFocus, error) {
	if len(nicheIDs) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 100
	}
	rows, err := r.pool.Query(ctx, `
WITH latest AS (
    SELECT niche_id, MAX(snapshot_date) AS d
    FROM raw.ozon_mpstats_niche_items
    WHERE niche_id = ANY($2)
    GROUP BY niche_id
)
SELECT i.nm_id, COALESCE(MAX(i.revenue), 0) AS weight
FROM raw.ozon_mpstats_niche_items i
JOIN latest l ON i.niche_id = l.niche_id AND i.snapshot_date = l.d
GROUP BY i.nm_id
ORDER BY weight DESC, i.nm_id
LIMIT $1`, limit, nicheIDs)
	if err != nil {
		return nil, fmt.Errorf("load focus skus: %w", err)
	}
	defer rows.Close()
	var out []mpstatsozon.SkuFocus
	for rows.Next() {
		var f mpstatsozon.SkuFocus
		if err := rows.Scan(&f.NmID, &f.Weight); err != nil {
			return nil, fmt.Errorf("scan focus sku: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

const insertOzonRunsPrefixSQL = `INSERT INTO raw.ozon_mpstats_runs (
    started_at, finished_at, snapshot_date, window_d1, window_d2,
    phase_set, phases_disabled, niches_loaded, niches_fresh, niches_total,
    focused_niches, bridge_rows, daily_rows, item_rows, seller_rows, keyword_rows,
    categories_rows, niche_category_rows, category_daily_rows, category_seller_rows,
    keyword_words, keyword_freq_rows, item_keyword_skus, item_keyword_rows,
    item_keyword_position_rows, errors, status, error
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,
          $21,$22,$23,$24,$25,$26,$27,$28)`

// SaveRun пишет журнал прогона. Сборка аргументов — в buildOzonRunArgs
// (чистая функция, юнит-тестируется без БД).
func (r *PgMpStatsOzonRepo) SaveRun(ctx context.Context, log mpstatsozon.RunLog) error {
	_, err := r.pool.Exec(ctx, insertOzonRunsPrefixSQL, buildOzonRunArgs(log)...)
	if err != nil {
		return fmt.Errorf("save ozon run: %w", err)
	}
	return nil
}

// buildOzonRunArgs собирает 28 аргументов INSERT-а журнала в порядке
// insertOzonRunsPrefixSQL. nil PhasesDisabled нормализуется в пустой срез:
// TEXT[] NOT NULL не принимает SQL NULL — набор без скипов (ниль-список)
// иначе роняет прогон на записи журнала (эталон WB:
// mpstats_repo.go SaveRun). Вынесено из SaveRun для unit-теста без БД.
// Порядок: O4-счётчики args[16..19], O5-счётчики args[20..24] (между
// category_seller_rows и errors), errors=args[25], status=args[26],
// error=args[27].
func buildOzonRunArgs(l mpstatsozon.RunLog) []any {
	disabled := l.PhasesDisabled
	if disabled == nil {
		disabled = []string{}
	}
	return []any{
		l.StartedAt, l.FinishedAt, nilIfEmpty(l.SnapshotDate), nilIfEmpty(l.WindowD1), nilIfEmpty(l.WindowD2),
		l.PhaseSet, disabled, l.NichesLoaded, l.NichesFresh, l.NichesTotal,
		l.FocusedNiches, l.BridgeRows, l.DailyRows, l.ItemRows, l.SellerRows, l.KeywordRows,
		l.CategoryRows, l.CategoryNicheRows, l.CategoryDailyRows, l.CategorySellerRows,
		l.KeywordWords, l.KeywordFreqRows, l.ItemKeywordSkus, l.ItemKeywordRows, l.ItemKeywordPositionRows,
		l.Errors, l.Status, l.Error,
	}
}

// NichesFreshSince — обновлялся ли справочник ниш после t (TTL-гард).
func (r *PgMpStatsOzonRepo) NichesFreshSince(ctx context.Context, t time.Time) (bool, error) {
	var fresh bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM raw.ozon_mpstats_niches WHERE updated_at > $1)`, t).Scan(&fresh)
	return fresh, err
}

// ozonExecer — минимальный интерфейс Exec, общий для *pgxpool.Pool и pgx.Tx.
// Нужен, чтобы один и тот же чанк-цикл работал и вне, и внутри транзакции.
type ozonExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// ozonSaveRows — общий чанк-dedup-exec цикл (аналогичен mpstats_repo.saveRows).
func ozonSaveRows[T any](
	exec ozonExecer,
	ctx context.Context, label string, rows []T, chunk, cols int,
	prefix, onConflict string, build func([]T) (int, []any),
) (int, error) {
	total := 0
	for start := 0; start < len(rows); start += chunk {
		end := start + chunk
		if end > len(rows) {
			end = len(rows)
		}
		part := rows[start:end]
		n, args := build(part)
		query := BuildMultiRowInsert(prefix, onConflict, n, cols)
		tag, err := exec.Exec(ctx, query, args...)
		if err != nil {
			return total, fmt.Errorf("%s: %w", label, err)
		}
		total += int(tag.RowsAffected())
	}
	return total, nil
}

// nilIfEmpty — пустая строка в NULL (для DATE/TEXT-полей, которых может не быть).
func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
