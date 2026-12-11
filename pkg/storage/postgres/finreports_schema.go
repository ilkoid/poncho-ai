package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ============================================================================
// Схема сырья финансовых отчётов WB (RAW-слой, schema public).
//
// Пять таблиц:
//   - sales_report_headers   — шапки отчётов реализации (итоги периода);
//   - sales_report_rows      — построчная детализация отчётов реализации;
//   - acquiring_report_headers — шапки отчётов об издержках на приём платежей;
//   - acquiring_report_rows  — детализация эквайринг-отчётов;
//   - commission_tariffs     — снапшоты комиссий по категориям.
//
// Типы: WB-ID — BIGINT (nm_id, report_id, rrd_id, shk_id, gi_id, subject_id,
// parent_id — int4 не хватает), деньги — DOUBLE PRECISION, булевы — нативный
// BOOLEAN, счётчики (quantity/delivery_amount/return_amount) — INTEGER.
// Даты заголовков — DATE, даты строк отчётов — TEXT (WB отдаёт их строками).
// loaded_at — маркер записи: DDL-дефолт now(), в INSERT-префиксы НЕ входит.
//
// FK нет: домены независимы, порядок загрузки не должен ломать запись.
// Каждый DDL — отдельным Exec.
// ============================================================================

const finReportsSalesReportHeadersDDL = `
CREATE TABLE IF NOT EXISTS sales_report_headers (
    report_id                       BIGINT PRIMARY KEY,
    seller_finance_name             TEXT NOT NULL DEFAULT '',
    date_from                       DATE,
    date_to                         DATE,
    create_date                     DATE,
    currency                        TEXT NOT NULL DEFAULT '',
    report_type                     SMALLINT NOT NULL DEFAULT 0,
    retail_amount_sum               DOUBLE PRECISION NOT NULL DEFAULT 0,
    for_pay_sum                     DOUBLE PRECISION NOT NULL DEFAULT 0,
    avg_sale_percent                DOUBLE PRECISION NOT NULL DEFAULT 0,
    delivery_service_sum            DOUBLE PRECISION NOT NULL DEFAULT 0,
    paid_storage_sum                DOUBLE PRECISION NOT NULL DEFAULT 0,
    paid_acceptance_sum             DOUBLE PRECISION NOT NULL DEFAULT 0,
    deduction_sum                   DOUBLE PRECISION NOT NULL DEFAULT 0,
    penalty_sum                     DOUBLE PRECISION NOT NULL DEFAULT 0,
    additional_payment_sum          DOUBLE PRECISION NOT NULL DEFAULT 0,
    cashback_amount_sum             DOUBLE PRECISION NOT NULL DEFAULT 0,
    cashback_discount_sum           DOUBLE PRECISION NOT NULL DEFAULT 0,
    cashback_commission_change_sum  DOUBLE PRECISION NOT NULL DEFAULT 0,
    bank_payment_sum                DOUBLE PRECISION NOT NULL DEFAULT 0,
    payment_schedule                TEXT NOT NULL DEFAULT '',
    loaded_at                       TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const finReportsSalesReportRowsDDL = `
CREATE TABLE IF NOT EXISTS sales_report_rows (
    rrd_id                            BIGINT NOT NULL UNIQUE,
    realizationreport_id              BIGINT,
    doc_type_name                     TEXT NOT NULL DEFAULT '',
    sale_id                           TEXT NOT NULL DEFAULT '',
    date_from                         TEXT NOT NULL DEFAULT '',
    date_to                           TEXT NOT NULL DEFAULT '',
    supplier_article                  TEXT NOT NULL DEFAULT '',
    subject_name                      TEXT NOT NULL DEFAULT '',
    nm_id                             BIGINT,
    brand_name                        TEXT NOT NULL DEFAULT '',
    tech_size                         TEXT NOT NULL DEFAULT '',
    barcode                           TEXT NOT NULL DEFAULT '',
    quantity                          INTEGER NOT NULL DEFAULT 0,
    is_cancel                         BOOLEAN NOT NULL DEFAULT FALSE,
    cancel_date_time                  TEXT,
    delivery_method                   TEXT NOT NULL DEFAULT '',
    gi_box_type_name                  TEXT NOT NULL DEFAULT '',
    office_name                       TEXT NOT NULL DEFAULT '',
    ppvz_for_pay                      DOUBLE PRECISION NOT NULL DEFAULT 0,
    retail_price                      DOUBLE PRECISION NOT NULL DEFAULT 0,
    retail_amount                     DOUBLE PRECISION NOT NULL DEFAULT 0,
    sale_percent                      DOUBLE PRECISION NOT NULL DEFAULT 0,
    commission_percent                DOUBLE PRECISION NOT NULL DEFAULT 0,
    delivery_rub                      DOUBLE PRECISION NOT NULL DEFAULT 0,
    order_dt                          TEXT NOT NULL DEFAULT '',
    sale_dt                           TEXT NOT NULL DEFAULT '',
    rr_dt                             TEXT NOT NULL DEFAULT '',
    supplier_oper_name                TEXT NOT NULL DEFAULT '',
    shk_id                            BIGINT,
    srid                              TEXT NOT NULL DEFAULT '',
    rebill_logistic_cost              DOUBLE PRECISION NOT NULL DEFAULT 0,
    ppvz_vw                           DOUBLE PRECISION NOT NULL DEFAULT 0,
    ppvz_vw_nds                       DOUBLE PRECISION NOT NULL DEFAULT 0,
    retail_price_withdisc_rub         DOUBLE PRECISION NOT NULL DEFAULT 0,
    ppvz_spp_prc                      DOUBLE PRECISION NOT NULL DEFAULT 0,
    ppvz_kvw_prc_base                 DOUBLE PRECISION NOT NULL DEFAULT 0,
    ppvz_kvw_prc                      DOUBLE PRECISION NOT NULL DEFAULT 0,
    sup_rating_prc_up                 DOUBLE PRECISION NOT NULL DEFAULT 0,
    is_kgvp_v2                        DOUBLE PRECISION NOT NULL DEFAULT 0,
    ppvz_sales_commission             DOUBLE PRECISION NOT NULL DEFAULT 0,
    acquiring_fee                     DOUBLE PRECISION NOT NULL DEFAULT 0,
    acquiring_percent                 DOUBLE PRECISION NOT NULL DEFAULT 0,
    product_discount_for_report       DOUBLE PRECISION NOT NULL DEFAULT 0,
    supplier_promo                    DOUBLE PRECISION NOT NULL DEFAULT 0,
    seller_promo_discount             DOUBLE PRECISION NOT NULL DEFAULT 0,
    sale_price_promocode_discount_prc DOUBLE PRECISION NOT NULL DEFAULT 0,
    wibes_wb_discount_percent         DOUBLE PRECISION NOT NULL DEFAULT 0,
    loyalty_discount                  DOUBLE PRECISION NOT NULL DEFAULT 0,
    cashback_amount                   DOUBLE PRECISION NOT NULL DEFAULT 0,
    cashback_discount                 DOUBLE PRECISION NOT NULL DEFAULT 0,
    cashback_commission_change        DOUBLE PRECISION NOT NULL DEFAULT 0,
    penalty                           DOUBLE PRECISION NOT NULL DEFAULT 0,
    deduction                         DOUBLE PRECISION NOT NULL DEFAULT 0,
    storage_fee                       DOUBLE PRECISION NOT NULL DEFAULT 0,
    acceptance                        DOUBLE PRECISION NOT NULL DEFAULT 0,
    gi_id                             BIGINT,
    b2b_customer_tin                  TEXT NOT NULL DEFAULT '',
    order_uid                         TEXT NOT NULL DEFAULT '',
    is_legal_entity                   BOOLEAN NOT NULL DEFAULT FALSE,
    sale_price_affiliated_discount_prc DOUBLE PRECISION NOT NULL DEFAULT 0,
    sale_price_wholesale_discount_prc DOUBLE PRECISION NOT NULL DEFAULT 0,
    delivery_amount                   INTEGER NOT NULL DEFAULT 0,
    return_amount                     INTEGER NOT NULL DEFAULT 0,
    ppvz_reward                       DOUBLE PRECISION NOT NULL DEFAULT 0,
    payment_processing                TEXT NOT NULL DEFAULT '',
    acquiring_bank                    TEXT NOT NULL DEFAULT '',
    uuid_promocode                    TEXT NOT NULL DEFAULT '',
    ppvz_office_id                    BIGINT,
    ppvz_office_name                  TEXT NOT NULL DEFAULT '',
    ppvz_supplier_name                TEXT NOT NULL DEFAULT '',
    ppvz_supplier_inn                 TEXT NOT NULL DEFAULT '',
    declaration_number                TEXT NOT NULL DEFAULT '',
    bonus_type_name                   TEXT NOT NULL DEFAULT '',
    sticker_id                        TEXT NOT NULL DEFAULT '',
    country                           TEXT NOT NULL DEFAULT '',
    rebill_logistic_org               TEXT NOT NULL DEFAULT '',
    title                             TEXT NOT NULL DEFAULT '',
    order_id                          BIGINT,
    loaded_at                         TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const finReportsSalesReportRowsReportIdxDDL = `
CREATE INDEX IF NOT EXISTS sales_report_rows_realizationreport_idx
    ON sales_report_rows (realizationreport_id)`

const finReportsSalesReportRowsSaleDTIdxDDL = `
CREATE INDEX IF NOT EXISTS sales_report_rows_sale_dt_idx
    ON sales_report_rows (sale_dt)`

const finReportsSalesReportRowsNmSaleDTIdxDDL = `
CREATE INDEX IF NOT EXISTS sales_report_rows_nm_sale_dt_idx
    ON sales_report_rows (nm_id, sale_dt)`

const finReportsAcquiringReportHeadersDDL = `
CREATE TABLE IF NOT EXISTS acquiring_report_headers (
    report_id             BIGINT PRIMARY KEY,
    seller_finance_name   TEXT NOT NULL DEFAULT '',
    date_from             DATE,
    date_to               DATE,
    create_date           DATE,
    currency              TEXT NOT NULL DEFAULT '',
    acquiring_fee_sum     DOUBLE PRECISION NOT NULL DEFAULT 0,
    acquiring_fee_vat_sum DOUBLE PRECISION NOT NULL DEFAULT 0,
    loaded_at             TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const finReportsAcquiringReportRowsDDL = `
CREATE TABLE IF NOT EXISTS acquiring_report_rows (
    rrd_id           BIGINT NOT NULL UNIQUE,
    report_id        BIGINT,
    acq_date         TEXT NOT NULL DEFAULT '',
    sale_date        TEXT NOT NULL DEFAULT '',
    doc_type_name    TEXT NOT NULL DEFAULT '',
    nm_id            BIGINT,
    retail_amount    DOUBLE PRECISION NOT NULL DEFAULT 0,
    acquiring_fee    DOUBLE PRECISION NOT NULL DEFAULT 0,
    acquiring_fee_vat DOUBLE PRECISION NOT NULL DEFAULT 0,
    acquiring_bank   TEXT NOT NULL DEFAULT '',
    tin              TEXT NOT NULL DEFAULT '',
    kpp              TEXT NOT NULL DEFAULT '',
    invoice_number   TEXT NOT NULL DEFAULT '',
    invoice_date     TEXT NOT NULL DEFAULT '',
    shk_id           BIGINT,
    srid             TEXT NOT NULL DEFAULT '',
    currency         TEXT NOT NULL DEFAULT '',
    loaded_at        TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const finReportsAcquiringReportRowsReportIdxDDL = `
CREATE INDEX IF NOT EXISTS acquiring_report_rows_report_idx
    ON acquiring_report_rows (report_id)`

const finReportsAcquiringReportRowsNmIdxDDL = `
CREATE INDEX IF NOT EXISTS acquiring_report_rows_nm_idx
    ON acquiring_report_rows (nm_id)`

const finReportsCommissionTariffsDDL = `
CREATE TABLE IF NOT EXISTS commission_tariffs (
    snapshot_date        DATE NOT NULL,
    subject_id           BIGINT NOT NULL,
    subject_name         TEXT NOT NULL DEFAULT '',
    parent_id            BIGINT,
    parent_name          TEXT NOT NULL DEFAULT '',
    kgvp_booking         DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_marketplace     DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_pickup          DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_supplier        DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_supplier_express DOUBLE PRECISION NOT NULL DEFAULT 0,
    paid_storage_kgvp    DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_china           DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_turkey          DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_marketplace_uz  DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_paid_storage_uz DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_supplier_uz     DOUBLE PRECISION NOT NULL DEFAULT 0,
    kgvp_uae             DOUBLE PRECISION NOT NULL DEFAULT 0,
    loaded_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (snapshot_date, subject_id)
)`

// finReportsSchemaStatements — DDL по ОДНОМУ statement на Exec (pgx не парсит
// многооператорные блоки с индексами надёжно).
var finReportsSchemaStatements = []struct {
	name string
	sql  string
}{
	{"sales_report_headers", finReportsSalesReportHeadersDDL},
	{"sales_report_rows", finReportsSalesReportRowsDDL},
	{"sales_report_rows_realizationreport_idx", finReportsSalesReportRowsReportIdxDDL},
	{"sales_report_rows_sale_dt_idx", finReportsSalesReportRowsSaleDTIdxDDL},
	{"sales_report_rows_nm_sale_dt_idx", finReportsSalesReportRowsNmSaleDTIdxDDL},
	{"acquiring_report_headers", finReportsAcquiringReportHeadersDDL},
	{"acquiring_report_rows", finReportsAcquiringReportRowsDDL},
	{"acquiring_report_rows_report_idx", finReportsAcquiringReportRowsReportIdxDDL},
	{"acquiring_report_rows_nm_idx", finReportsAcquiringReportRowsNmIdxDDL},
	{"commission_tariffs", finReportsCommissionTariffsDDL},
}

// initFinReportsSchema создаёт 5 таблиц и 5 индексов в PostgreSQL.
func initFinReportsSchema(ctx context.Context, pool *pgxpool.Pool) error {
	for _, st := range finReportsSchemaStatements {
		if _, err := pool.Exec(ctx, st.sql); err != nil {
			return fmt.Errorf("finreports schema (%s): %w", st.name, err)
		}
	}
	return nil
}
