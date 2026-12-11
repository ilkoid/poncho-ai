package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilkoid/poncho-ai/pkg/finreports"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// Compile-time assertion: репозиторий реализует Writer домена finreports.
var _ finreports.Writer = (*PgFinReportsRepo)(nil)

// PgFinReportsRepo — focused PG-репозиторий сырья финансовых отчётов WB.
type PgFinReportsRepo struct {
	pool *pgxpool.Pool
}

// NewPgFinReportsRepo создаёт репозиторий поверх пула.
func NewPgFinReportsRepo(pool *pgxpool.Pool) *PgFinReportsRepo {
	return &PgFinReportsRepo{pool: pool}
}

// InitSchema создаёт 5 таблиц и 5 индексов (каждый DDL отдельным Exec).
func (r *PgFinReportsRepo) InitSchema(ctx context.Context) error {
	return initFinReportsSchema(ctx, r.pool)
}

// ============================================================================
// Константы: advisory-замок, чанк, INSERT-префиксы, ON CONFLICT-клаузы.
//
// ОДИН advisory-ключ берут все writers первым statement'ом tx —
// сериализация любых записей домена. Ключ — 0x5756423046494E52 («WVB0FINR»,
// decimal 6293290304401919570), не пересекается с contentdirs
// (0x5756423044495253 «WVB0DIRS») и contentdict (0x57564230434F4E54
// «WBCONT»).
// ============================================================================

const (
	// finReportsAdvisoryLockKey — единый ключ всех писателей домена.
	finReportsAdvisoryLockKey int64 = 0x5756423046494E52 // «WVB0FINR»

	// finReportsAdvisoryLockSQL — замок с ТОЙ ЖЕ константой (передаётся $1).
	finReportsAdvisoryLockSQL = `SELECT pg_advisory_xact_lock($1)`

	// finReportsChunkSize — размер чанка multi-row INSERT (канон 500).
	// Максимум колонок — 78 (sales_report_rows): 500*78 = 39000 < 65535.
	finReportsChunkSize = 500
)

// Колонки INSERT-префиксов (loaded_at НЕ входит — DDL-дефолт).
const (
	finReportsSalesHeadersCols = 21
	finReportsSalesRowsCols    = 78
	finReportsAcqHeadersCols   = 8
	finReportsAcqRowsCols      = 17
	finReportsTariffsCols      = 17
)

const finReportsSalesHeadersPrefixSQL = `INSERT INTO sales_report_headers (
    report_id, seller_finance_name, date_from, date_to, create_date, currency, report_type,
    retail_amount_sum, for_pay_sum, avg_sale_percent, delivery_service_sum, paid_storage_sum,
    paid_acceptance_sum, deduction_sum, penalty_sum, additional_payment_sum, cashback_amount_sum,
    cashback_discount_sum, cashback_commission_change_sum, bank_payment_sum, payment_schedule) VALUES `

const finReportsSalesHeadersConflictSQL = `ON CONFLICT (report_id) DO UPDATE SET
    seller_finance_name = EXCLUDED.seller_finance_name,
    date_from = EXCLUDED.date_from,
    date_to = EXCLUDED.date_to,
    create_date = EXCLUDED.create_date,
    currency = EXCLUDED.currency,
    report_type = EXCLUDED.report_type,
    retail_amount_sum = EXCLUDED.retail_amount_sum,
    for_pay_sum = EXCLUDED.for_pay_sum,
    avg_sale_percent = EXCLUDED.avg_sale_percent,
    delivery_service_sum = EXCLUDED.delivery_service_sum,
    paid_storage_sum = EXCLUDED.paid_storage_sum,
    paid_acceptance_sum = EXCLUDED.paid_acceptance_sum,
    deduction_sum = EXCLUDED.deduction_sum,
    penalty_sum = EXCLUDED.penalty_sum,
    additional_payment_sum = EXCLUDED.additional_payment_sum,
    cashback_amount_sum = EXCLUDED.cashback_amount_sum,
    cashback_discount_sum = EXCLUDED.cashback_discount_sum,
    cashback_commission_change_sum = EXCLUDED.cashback_commission_change_sum,
    bank_payment_sum = EXCLUDED.bank_payment_sum,
    payment_schedule = EXCLUDED.payment_schedule`

const finReportsSalesRowsPrefixSQL = `INSERT INTO sales_report_rows (
    rrd_id, realizationreport_id, doc_type_name, sale_id, date_from, date_to,
    supplier_article, subject_name, nm_id, brand_name, tech_size, barcode, quantity,
    is_cancel, cancel_date_time, delivery_method, gi_box_type_name, office_name,
    ppvz_for_pay, retail_price, retail_amount, sale_percent, commission_percent, delivery_rub,
    order_dt, sale_dt, rr_dt, supplier_oper_name, shk_id, srid, rebill_logistic_cost,
    ppvz_vw, ppvz_vw_nds, retail_price_withdisc_rub, ppvz_spp_prc, ppvz_kvw_prc_base,
    ppvz_kvw_prc, sup_rating_prc_up, is_kgvp_v2, ppvz_sales_commission, acquiring_fee,
    acquiring_percent, product_discount_for_report, supplier_promo, seller_promo_discount,
    sale_price_promocode_discount_prc, wibes_wb_discount_percent, loyalty_discount,
    cashback_amount, cashback_discount, cashback_commission_change, penalty, deduction,
    storage_fee, acceptance, gi_id, b2b_customer_tin, order_uid, is_legal_entity,
    sale_price_affiliated_discount_prc, sale_price_wholesale_discount_prc, delivery_amount,
    return_amount, ppvz_reward, payment_processing, acquiring_bank, uuid_promocode,
    ppvz_office_id, ppvz_office_name, ppvz_supplier_name, ppvz_supplier_inn,
    declaration_number, bonus_type_name, sticker_id, country, rebill_logistic_org,
    title, order_id) VALUES `

const finReportsSalesRowsConflictSQL = `ON CONFLICT (rrd_id) DO UPDATE SET
    realizationreport_id = EXCLUDED.realizationreport_id,
    doc_type_name = EXCLUDED.doc_type_name,
    sale_id = EXCLUDED.sale_id,
    date_from = EXCLUDED.date_from,
    date_to = EXCLUDED.date_to,
    supplier_article = EXCLUDED.supplier_article,
    subject_name = EXCLUDED.subject_name,
    nm_id = EXCLUDED.nm_id,
    brand_name = EXCLUDED.brand_name,
    tech_size = EXCLUDED.tech_size,
    barcode = EXCLUDED.barcode,
    quantity = EXCLUDED.quantity,
    is_cancel = EXCLUDED.is_cancel,
    cancel_date_time = EXCLUDED.cancel_date_time,
    delivery_method = EXCLUDED.delivery_method,
    gi_box_type_name = EXCLUDED.gi_box_type_name,
    office_name = EXCLUDED.office_name,
    ppvz_for_pay = EXCLUDED.ppvz_for_pay,
    retail_price = EXCLUDED.retail_price,
    retail_amount = EXCLUDED.retail_amount,
    sale_percent = EXCLUDED.sale_percent,
    commission_percent = EXCLUDED.commission_percent,
    delivery_rub = EXCLUDED.delivery_rub,
    order_dt = EXCLUDED.order_dt,
    sale_dt = EXCLUDED.sale_dt,
    rr_dt = EXCLUDED.rr_dt,
    supplier_oper_name = EXCLUDED.supplier_oper_name,
    shk_id = EXCLUDED.shk_id,
    srid = EXCLUDED.srid,
    rebill_logistic_cost = EXCLUDED.rebill_logistic_cost,
    ppvz_vw = EXCLUDED.ppvz_vw,
    ppvz_vw_nds = EXCLUDED.ppvz_vw_nds,
    retail_price_withdisc_rub = EXCLUDED.retail_price_withdisc_rub,
    ppvz_spp_prc = EXCLUDED.ppvz_spp_prc,
    ppvz_kvw_prc_base = EXCLUDED.ppvz_kvw_prc_base,
    ppvz_kvw_prc = EXCLUDED.ppvz_kvw_prc,
    sup_rating_prc_up = EXCLUDED.sup_rating_prc_up,
    is_kgvp_v2 = EXCLUDED.is_kgvp_v2,
    ppvz_sales_commission = EXCLUDED.ppvz_sales_commission,
    acquiring_fee = EXCLUDED.acquiring_fee,
    acquiring_percent = EXCLUDED.acquiring_percent,
    product_discount_for_report = EXCLUDED.product_discount_for_report,
    supplier_promo = EXCLUDED.supplier_promo,
    seller_promo_discount = EXCLUDED.seller_promo_discount,
    sale_price_promocode_discount_prc = EXCLUDED.sale_price_promocode_discount_prc,
    wibes_wb_discount_percent = EXCLUDED.wibes_wb_discount_percent,
    loyalty_discount = EXCLUDED.loyalty_discount,
    cashback_amount = EXCLUDED.cashback_amount,
    cashback_discount = EXCLUDED.cashback_discount,
    cashback_commission_change = EXCLUDED.cashback_commission_change,
    penalty = EXCLUDED.penalty,
    deduction = EXCLUDED.deduction,
    storage_fee = EXCLUDED.storage_fee,
    acceptance = EXCLUDED.acceptance,
    gi_id = EXCLUDED.gi_id,
    b2b_customer_tin = EXCLUDED.b2b_customer_tin,
    order_uid = EXCLUDED.order_uid,
    is_legal_entity = EXCLUDED.is_legal_entity,
    sale_price_affiliated_discount_prc = EXCLUDED.sale_price_affiliated_discount_prc,
    sale_price_wholesale_discount_prc = EXCLUDED.sale_price_wholesale_discount_prc,
    delivery_amount = EXCLUDED.delivery_amount,
    return_amount = EXCLUDED.return_amount,
    ppvz_reward = EXCLUDED.ppvz_reward,
    payment_processing = EXCLUDED.payment_processing,
    acquiring_bank = EXCLUDED.acquiring_bank,
    uuid_promocode = EXCLUDED.uuid_promocode,
    ppvz_office_id = EXCLUDED.ppvz_office_id,
    ppvz_office_name = EXCLUDED.ppvz_office_name,
    ppvz_supplier_name = EXCLUDED.ppvz_supplier_name,
    ppvz_supplier_inn = EXCLUDED.ppvz_supplier_inn,
    declaration_number = EXCLUDED.declaration_number,
    bonus_type_name = EXCLUDED.bonus_type_name,
    sticker_id = EXCLUDED.sticker_id,
    country = EXCLUDED.country,
    rebill_logistic_org = EXCLUDED.rebill_logistic_org,
    title = EXCLUDED.title,
    order_id = EXCLUDED.order_id`

const finReportsAcqHeadersPrefixSQL = `INSERT INTO acquiring_report_headers (
    report_id, seller_finance_name, date_from, date_to, create_date, currency,
    acquiring_fee_sum, acquiring_fee_vat_sum) VALUES `

const finReportsAcqHeadersConflictSQL = `ON CONFLICT (report_id) DO UPDATE SET
    seller_finance_name = EXCLUDED.seller_finance_name,
    date_from = EXCLUDED.date_from,
    date_to = EXCLUDED.date_to,
    create_date = EXCLUDED.create_date,
    currency = EXCLUDED.currency,
    acquiring_fee_sum = EXCLUDED.acquiring_fee_sum,
    acquiring_fee_vat_sum = EXCLUDED.acquiring_fee_vat_sum`

const finReportsAcqRowsPrefixSQL = `INSERT INTO acquiring_report_rows (
    rrd_id, report_id, acq_date, sale_date, doc_type_name, nm_id, retail_amount,
    acquiring_fee, acquiring_fee_vat, acquiring_bank, tin, kpp, invoice_number,
    invoice_date, shk_id, srid, currency) VALUES `

const finReportsAcqRowsConflictSQL = `ON CONFLICT (rrd_id) DO UPDATE SET
    report_id = EXCLUDED.report_id,
    acq_date = EXCLUDED.acq_date,
    sale_date = EXCLUDED.sale_date,
    doc_type_name = EXCLUDED.doc_type_name,
    nm_id = EXCLUDED.nm_id,
    retail_amount = EXCLUDED.retail_amount,
    acquiring_fee = EXCLUDED.acquiring_fee,
    acquiring_fee_vat = EXCLUDED.acquiring_fee_vat,
    acquiring_bank = EXCLUDED.acquiring_bank,
    tin = EXCLUDED.tin,
    kpp = EXCLUDED.kpp,
    invoice_number = EXCLUDED.invoice_number,
    invoice_date = EXCLUDED.invoice_date,
    shk_id = EXCLUDED.shk_id,
    srid = EXCLUDED.srid,
    currency = EXCLUDED.currency`

const finReportsTariffsPrefixSQL = `INSERT INTO commission_tariffs (
    snapshot_date, subject_id, subject_name, parent_id, parent_name,
    kgvp_booking, kgvp_marketplace, kgvp_pickup, kgvp_supplier, kgvp_supplier_express,
    paid_storage_kgvp, kgvp_china, kgvp_turkey, kgvp_marketplace_uz,
    kgvp_paid_storage_uz, kgvp_supplier_uz, kgvp_uae) VALUES `

// ============================================================================
// Upsert-семантика: headers/rows/acquiring — ON CONFLICT DO UPDATE.
// Пустой набор — валидный no-op (не ошибка).
// ============================================================================

// SaveSalesReportHeaders пишет шапки отчётов реализации (upsert по report_id).
func (r *PgFinReportsRepo) SaveSalesReportHeaders(ctx context.Context, rows []finreports.SalesReportHeader) (int, error) {
	rows = dedupFinReportHeaders(rows)
	if len(rows) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(rows)*finReportsSalesHeadersCols)
	for _, row := range rows {
		dateFrom, err := finReportsDate(row.DateFrom)
		if err != nil {
			return 0, fmt.Errorf("finreports sales headers report_id=%d date_from: %w", row.ReportID, err)
		}
		dateTo, err := finReportsDate(row.DateTo)
		if err != nil {
			return 0, fmt.Errorf("finreports sales headers report_id=%d date_to: %w", row.ReportID, err)
		}
		createDate, err := finReportsDate(row.CreateDate)
		if err != nil {
			return 0, fmt.Errorf("finreports sales headers report_id=%d create_date: %w", row.ReportID, err)
		}
		args = append(args,
			row.ReportID, row.SellerFinanceName, dateFrom, dateTo, createDate,
			row.Currency, row.ReportType,
			row.RetailAmountSum, row.ForPaySum, row.AvgSalePercent, row.DeliveryServiceSum,
			row.PaidStorageSum, row.PaidAcceptanceSum, row.DeductionSum, row.PenaltySum,
			row.AdditionalPaymentSum, row.CashbackAmountSum, row.CashbackDiscountSum,
			row.CashbackCommissionChangeSum, row.BankPaymentSum, row.PaymentSchedule)
	}
	return r.upsertChunks(ctx, "sales_report_headers",
		finReportsSalesHeadersPrefixSQL, finReportsSalesHeadersConflictSQL,
		finReportsSalesHeadersCols, args, len(rows))
}

// SaveSalesReportRows пишет строки детализации отчётов реализации (upsert по rrd_id).
func (r *PgFinReportsRepo) SaveSalesReportRows(ctx context.Context, rows []wb.RealizationReportRow) (int, error) {
	rows = dedupFinReportRows(rows)
	if len(rows) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(rows)*finReportsSalesRowsCols)
	for _, row := range rows {
		args = append(args,
			row.RrdID, row.RealizationReportID, row.DocTypeName, row.SaleID,
			row.DateFrom, row.DateTo, row.SupplierArticle, row.SubjectName, row.NmID,
			row.BrandName, row.TechSize, row.Barcode, row.Quantity, row.IsCancel,
			row.CancelDateTime, row.DeliveryMethod, row.GiBoxTypeName, row.OfficeName,
			row.PPVzForPay, row.RetailPrice, row.RetailAmount, row.SalePercent,
			row.CommissionPercent, row.DeliveryRub, row.OrderDT, row.SaleDT, row.RRDT,
			row.SupplierOperName, row.ShkID, row.Srid, row.RebillLogisticCost,
			row.PPVzVw, row.PPVzVwNds, row.RetailPriceWithDiscRub, row.PPVzSppPrc,
			row.PPVzKvwPrcBase, row.PPVzKvwPrc, row.SupRatingPrcUp, row.IsKgvpV2,
			row.PPVzSalesCommission, row.AcquiringFee, row.AcquiringPercent,
			row.ProductDiscountForReport, row.SupplierPromo, row.SellerPromoDiscount,
			row.SalePricePromocodeDiscPrc, row.WibesWbDiscountPercent, row.LoyaltyDiscount,
			row.CashbackAmount, row.CashbackDiscount, row.CashbackCommissionChange,
			row.Penalty, row.Deduction, row.StorageFee, row.Acceptance, row.GiID,
			row.B2BCustomerTin, row.OrderUID, row.IsLegalEntity,
			row.SalePriceAffiliatedDiscountPrc, row.SalePriceWholesaleDiscountPrc,
			row.DeliveryAmount, row.ReturnAmount, row.PPVzReward, row.PaymentProcessing,
			row.AcquiringBank, row.UUIDPromocode, row.PPVzOfficeID, row.PPVzOfficeName,
			row.PPVzSupplierName, row.PPVzSupplierInn, row.DeclarationNumber,
			row.BonusTypeName, row.StickerID, row.Country, row.RebillLogisticOrg,
			row.Title, row.OrderID)
	}
	return r.upsertChunks(ctx, "sales_report_rows",
		finReportsSalesRowsPrefixSQL, finReportsSalesRowsConflictSQL,
		finReportsSalesRowsCols, args, len(rows))
}

// SaveAcquiringReportHeaders пишет шапки эквайринг-отчётов (upsert по report_id).
func (r *PgFinReportsRepo) SaveAcquiringReportHeaders(ctx context.Context, rows []finreports.AcquiringReportHeader) (int, error) {
	rows = dedupFinAcquiringHeaders(rows)
	if len(rows) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(rows)*finReportsAcqHeadersCols)
	for _, row := range rows {
		dateFrom, err := finReportsDate(row.DateFrom)
		if err != nil {
			return 0, fmt.Errorf("finreports acquiring headers report_id=%d date_from: %w", row.ReportID, err)
		}
		dateTo, err := finReportsDate(row.DateTo)
		if err != nil {
			return 0, fmt.Errorf("finreports acquiring headers report_id=%d date_to: %w", row.ReportID, err)
		}
		createDate, err := finReportsDate(row.CreateDate)
		if err != nil {
			return 0, fmt.Errorf("finreports acquiring headers report_id=%d create_date: %w", row.ReportID, err)
		}
		args = append(args,
			row.ReportID, row.SellerFinanceName, dateFrom, dateTo, createDate,
			row.Currency, row.AcquiringFeeSum, row.AcquiringFeeVatSum)
	}
	return r.upsertChunks(ctx, "acquiring_report_headers",
		finReportsAcqHeadersPrefixSQL, finReportsAcqHeadersConflictSQL,
		finReportsAcqHeadersCols, args, len(rows))
}

// SaveAcquiringReportRows пишет строки эквайринг-отчётов (upsert по rrd_id).
func (r *PgFinReportsRepo) SaveAcquiringReportRows(ctx context.Context, rows []wb.AcquiringDetailedRow) (int, error) {
	rows = dedupFinAcquiringRows(rows)
	if len(rows) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(rows)*finReportsAcqRowsCols)
	for _, row := range rows {
		args = append(args,
			row.RrdID, row.ReportID, row.AcqDate, row.SaleDate, row.DocTypeName,
			row.NmID, float64(row.RetailAmount), float64(row.AcquiringFee),
			float64(row.AcquiringFeeVat), row.AcquiringBank, row.Tin, row.Kpp,
			row.InvoiceNumber, row.InvoiceDate, row.ShkID, row.Srid, row.Currency)
	}
	return r.upsertChunks(ctx, "acquiring_report_rows",
		finReportsAcqRowsPrefixSQL, finReportsAcqRowsConflictSQL,
		finReportsAcqRowsCols, args, len(rows))
}

// ReplaceCommissionTariffs заменяет снапшот комиссий за snapshotDate целиком:
// DELETE WHERE snapshot_date + чанковые INSERT в одной tx. Пустой набор —
// ошибка БЕЗ удаления (старые данные целы).
func (r *PgFinReportsRepo) ReplaceCommissionTariffs(ctx context.Context, snapshotDate string, rows []finreports.CommissionTariff) (int, error) {
	rows = dedupFinTariffs(rows)
	if len(rows) == 0 {
		return 0, fmt.Errorf("finreports replace_commission_tariffs: пустой набор — снапшот не заменён, старые данные целы")
	}
	day, err := parseFinReportsDateStrict(snapshotDate)
	if err != nil {
		return 0, fmt.Errorf("finreports replace_commission_tariffs snapshot_date: %w", err)
	}

	args := make([]any, 0, len(rows)*finReportsTariffsCols)
	for _, row := range rows {
		args = append(args,
			day, row.SubjectID, row.SubjectName, row.ParentID, row.ParentName,
			row.KgvpBooking, row.KgvpMarketplace, row.KgvpPickup, row.KgvpSupplier,
			row.KgvpSupplierExpress, row.PaidStorageKgvp, row.KgvpChina, row.KgvpTurkey,
			row.KgvpMarketplaceUz, row.KgvpPaidStorageUz, row.KgvpSupplierUz, row.KgvpUAE)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("finreports replace_commission_tariffs tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, finReportsAdvisoryLockSQL, finReportsAdvisoryLockKey); err != nil {
		return 0, fmt.Errorf("finreports replace_commission_tariffs advisory lock: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM commission_tariffs WHERE snapshot_date = $1`, day); err != nil {
		return 0, fmt.Errorf("finreports replace_commission_tariffs delete: %w", err)
	}
	if err := insertFinReportsChunks(ctx, tx, finReportsTariffsPrefixSQL, "",
		finReportsTariffsCols, args, len(rows)); err != nil {
		return 0, fmt.Errorf("finreports replace_commission_tariffs insert: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("finreports replace_commission_tariffs commit: %w", err)
	}
	return len(rows), nil
}

// ============================================================================
// Общие helpers.
// ============================================================================

// upsertChunks исполняет upsert набора: tx + advisory-замок (первый
// statement) → чанковые INSERT ... ON CONFLICT DO UPDATE → commit.
func (r *PgFinReportsRepo) upsertChunks(
	ctx context.Context,
	name, prefix, conflict string,
	cols int,
	args []any,
	n int,
) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("finreports save_%s tx: %w", name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, finReportsAdvisoryLockSQL, finReportsAdvisoryLockKey); err != nil {
		return 0, fmt.Errorf("finreports save_%s advisory lock: %w", name, err)
	}
	if err := insertFinReportsChunks(ctx, tx, prefix, conflict, cols, args, n); err != nil {
		return 0, fmt.Errorf("finreports save_%s insert: %w", name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("finreports save_%s commit: %w", name, err)
	}
	return n, nil
}

// insertFinReportsChunks вставляет n строк чанками по finReportsChunkSize.
func insertFinReportsChunks(
	ctx context.Context,
	tx pgx.Tx,
	prefix, conflict string,
	cols int,
	args []any,
	n int,
) error {
	for start := 0; start < n; start += finReportsChunkSize {
		end := start + finReportsChunkSize
		if end > n {
			end = n
		}
		part := end - start
		query := BuildMultiRowInsert(prefix, conflict, part, cols)
		if _, err := tx.Exec(ctx, query, args[start*cols:end*cols]...); err != nil {
			return fmt.Errorf("chunk %d..%d: %w", start, end, err)
		}
	}
	return nil
}

// finReportsDate приводит дату WB (YYYY-MM-DD или RFC3339) к time.Time для
// колонки DATE; пустая строка → NULL.
func finReportsDate(v string) (any, error) {
	if v == "" {
		return nil, nil
	}
	return parseFinReportsDateStrict(v)
}

// parseFinReportsDateStrict парсит YYYY-MM-DD или RFC3339 (время МСК).
func parseFinReportsDateStrict(v string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("ожидается YYYY-MM-DD или RFC3339, получено %q", v)
	}
	return t, nil
}

// ============================================================================
// Counts — фактические totals пяти таблиц.
// ============================================================================

// Counts читает count(*) всех таблиц домена.
func (r *PgFinReportsRepo) Counts(ctx context.Context) (finreports.Counts, error) {
	var c finreports.Counts
	totals := []struct {
		table string
		dest  *int64
	}{
		{"sales_report_headers", &c.SalesReportHeaders},
		{"sales_report_rows", &c.SalesReportRows},
		{"acquiring_report_headers", &c.AcquiringReportHeaders},
		{"acquiring_report_rows", &c.AcquiringReportRows},
		{"commission_tariffs", &c.CommissionTariffs},
	}
	for _, q := range totals {
		if err := r.pool.QueryRow(ctx, "SELECT count(*) FROM "+q.table).Scan(q.dest); err != nil {
			return finreports.Counts{}, fmt.Errorf("finreports counts %s: %w", q.table, err)
		}
	}
	return c, nil
}

// ============================================================================
// Dedup — вторая линия защиты (первая — итераторы API/Domain).
// ============================================================================

func dedupFinReportHeaders(in []finreports.SalesReportHeader) []finreports.SalesReportHeader {
	seen := make(map[int64]bool, len(in))
	out := make([]finreports.SalesReportHeader, 0, len(in))
	for _, row := range in {
		if seen[row.ReportID] {
			continue
		}
		seen[row.ReportID] = true
		out = append(out, row)
	}
	return out
}

func dedupFinReportRows(in []wb.RealizationReportRow) []wb.RealizationReportRow {
	seen := make(map[int]bool, len(in))
	out := make([]wb.RealizationReportRow, 0, len(in))
	for _, row := range in {
		if seen[row.RrdID] {
			continue
		}
		seen[row.RrdID] = true
		out = append(out, row)
	}
	return out
}

func dedupFinAcquiringHeaders(in []finreports.AcquiringReportHeader) []finreports.AcquiringReportHeader {
	seen := make(map[int64]bool, len(in))
	out := make([]finreports.AcquiringReportHeader, 0, len(in))
	for _, row := range in {
		if seen[row.ReportID] {
			continue
		}
		seen[row.ReportID] = true
		out = append(out, row)
	}
	return out
}

func dedupFinAcquiringRows(in []wb.AcquiringDetailedRow) []wb.AcquiringDetailedRow {
	seen := make(map[int]bool, len(in))
	out := make([]wb.AcquiringDetailedRow, 0, len(in))
	for _, row := range in {
		if seen[row.RrdID] {
			continue
		}
		seen[row.RrdID] = true
		out = append(out, row)
	}
	return out
}

func dedupFinTariffs(in []finreports.CommissionTariff) []finreports.CommissionTariff {
	seen := make(map[int64]bool, len(in))
	out := make([]finreports.CommissionTariff, 0, len(in))
	for _, row := range in {
		if seen[row.SubjectID] {
			continue
		}
		seen[row.SubjectID] = true
		out = append(out, row)
	}
	return out
}
