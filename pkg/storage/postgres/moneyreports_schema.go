package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ============================================================================
// Схема money-отчётов WB.
//
// RAW (schema public):
//   - money_report_tasks       — журнал заданий task-flow (2-часовой TTL отчёта,
//     дедупа create нет: окно → taskId → status);
//   - acceptance_report_rows   — операции приёмки (суррогатный PK; replace по
//     окну-источнику, см. комментарий к таблице);
//   - warehouse_measurements   — замеры склада (PK dim_id);
//   - deductions               — подмены/невложения (уникальный ключ-кандидат);
//   - item_returns             — возвраты (PK srid);
//   - tariff_box_snapshots / tariff_pallet_snapshots / tariff_return_snapshots —
//     снапшоты тарифов (PK snapshot_date+warehouse_name; raw + numeric);
//   - account_balance_snapshots — снапшоты баланса (PK snapshot_ts).
//
// ANALYTICAL (schema analytical):
//   - paid_storage_daily — агрегат платного хранения по разрезу
//     (date, original_date, nm_id, chrt_id, gi_id, calc_type, tariff_fix_date);
//   - UNLOGGED paid_storage_staging — поток сырых строк до агрегации.
//
// Типы: WB-ID — BIGINT (int4 не хватает), деньги — DOUBLE PRECISION, булевы —
// нативный BOOLEAN, счётчики — INTEGER/BIGINT. FK нет. Каждый DDL — отдельным
// Exec (pgx не парсит multi-statement блоки с индексами надёжно).
// ============================================================================

const moneyReportsAnalyticalSchemaDDL = `CREATE SCHEMA IF NOT EXISTS analytical`

const moneyReportTasksDDL = `
CREATE TABLE IF NOT EXISTS money_report_tasks (
    task_id       TEXT PRIMARY KEY,
    report_type   TEXT NOT NULL DEFAULT '',
    date_from     DATE,
    date_to       DATE,
    status        TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    downloaded_at TIMESTAMPTZ,
    rows_loaded   BIGINT NOT NULL DEFAULT 0,
    error         TEXT NOT NULL DEFAULT ''
)`

// acceptance_report_rows: живая проба 2025 (9 окон, 39 842 строки) показала,
// что кандидат income_id+nm_id+shk_create_date+gi_create_date НЕ уникален:
// 14 дублей в январе 2025 — пары total +X/-X при идентичных остальных полях.
// С добавлением total ключ уникален (39 842/39 842). Поэтому UNIQUE-индекс по
// 5 полям, а пары ± сохраняются обеими строками; replace по окну-источнику
// (source_from/source_to) остаётся для идемпотентности прогонов. Суррогатный
// BIGSERIAL — PK.
const acceptanceReportRowsDDL = `
CREATE TABLE IF NOT EXISTS acceptance_report_rows (
    id                BIGSERIAL PRIMARY KEY,
    source_from       DATE NOT NULL,
    source_to         DATE NOT NULL,
    items_count       INTEGER NOT NULL DEFAULT 0,
    gi_create_date    DATE,
    income_id         BIGINT,
    nm_id             BIGINT,
    shk_create_date   DATE,
    subject_name      TEXT NOT NULL DEFAULT '',
    total             DOUBLE PRECISION NOT NULL DEFAULT 0,
    loaded_at         TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// acceptanceReportRowsKeyUidxDDL — ключ с total: живая проба 2025 подтвердила
// уникальность 39 842/39 842; пары total +X/-X сохраняются обеими строками.
// Только CREATE: DROP старых индексов в InitSchema не выполняется (план).
const acceptanceReportRowsKeyUidxDDL = `
CREATE UNIQUE INDEX IF NOT EXISTS acceptance_report_rows_key_uidx
    ON acceptance_report_rows (income_id, nm_id, shk_create_date, gi_create_date, total)`

const acceptanceReportRowsWindowIdxDDL = `
CREATE INDEX IF NOT EXISTS acceptance_report_rows_window_idx
    ON acceptance_report_rows (source_from, source_to)`

const warehouseMeasurementsDDL = `
CREATE TABLE IF NOT EXISTS warehouse_measurements (
    dim_id       BIGINT PRIMARY KEY,
    nm_id        BIGINT,
    subject_name TEXT NOT NULL DEFAULT '',
    volume       DOUBLE PRECISION NOT NULL DEFAULT 0,
    width        DOUBLE PRECISION NOT NULL DEFAULT 0,
    length       DOUBLE PRECISION NOT NULL DEFAULT 0,
    height       DOUBLE PRECISION NOT NULL DEFAULT 0,
    photo_urls   TEXT[] NOT NULL DEFAULT '{}',
    dt           TIMESTAMPTZ,
    loaded_at    TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const warehouseMeasurementsNmIdxDDL = `
CREATE INDEX IF NOT EXISTS warehouse_measurements_nm_idx
    ON warehouse_measurements (nm_id)`

// Миграция уже созданной в wb_data_prod таблицы: width/length/height были
// INTEGER, а WHM отдаёт дробные сантиметры (28.5). ALTER ... TYPE идемпотентен
// (повторный запуск безопасен), таблица маленькая. Каждый ALTER — отдельный
// Exec; DROP не выполняется.
const warehouseMeasurementsWidthDoubleDDL = `
ALTER TABLE warehouse_measurements ALTER COLUMN width TYPE DOUBLE PRECISION USING width::double precision`

const warehouseMeasurementsLengthDoubleDDL = `
ALTER TABLE warehouse_measurements ALTER COLUMN length TYPE DOUBLE PRECISION USING length::double precision`

const warehouseMeasurementsHeightDoubleDDL = `
ALTER TABLE warehouse_measurements ALTER COLUMN height TYPE DOUBLE PRECISION USING height::double precision`

const deductionsDDL = `
CREATE TABLE IF NOT EXISTS deductions (
    id              BIGSERIAL PRIMARY KEY,
    dt_bonus        TIMESTAMPTZ NOT NULL,
    nm_id           BIGINT NOT NULL DEFAULT 0,
    old_shk_id      BIGINT NOT NULL DEFAULT 0,
    old_color       TEXT NOT NULL DEFAULT '',
    old_size        TEXT NOT NULL DEFAULT '',
    old_sku         TEXT NOT NULL DEFAULT '',
    old_vendor_code TEXT NOT NULL DEFAULT '',
    new_shk_id      BIGINT NOT NULL DEFAULT 0,
    new_color       TEXT NOT NULL DEFAULT '',
    new_size        TEXT NOT NULL DEFAULT '',
    new_sku         TEXT NOT NULL DEFAULT '',
    new_vendor_code TEXT NOT NULL DEFAULT '',
    bonus_summ      DOUBLE PRECISION NOT NULL DEFAULT 0,
    bonus_type      TEXT NOT NULL DEFAULT '',
    photo_urls      TEXT[] NOT NULL DEFAULT '{}',
    loaded_at       TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const deductionsKeyUidxDDL = `
CREATE UNIQUE INDEX IF NOT EXISTS deductions_key_uidx
    ON deductions (dt_bonus, nm_id, old_shk_id, new_shk_id, bonus_summ)`

const itemReturnsDDL = `
CREATE TABLE IF NOT EXISTS item_returns (
    srid               TEXT PRIMARY KEY,
    sku                TEXT NOT NULL DEFAULT '',
    brand              TEXT NOT NULL DEFAULT '',
    completed_dt       TIMESTAMP,
    dst_office_address TEXT NOT NULL DEFAULT '',
    dst_office_id      BIGINT,
    expired_dt         TIMESTAMP,
    kiz                TEXT,
    nm_id              BIGINT,
    order_dt           DATE,
    order_id           BIGINT,
    ready_to_return_dt TIMESTAMP,
    return_type        TEXT NOT NULL DEFAULT '',
    return_status      TEXT NOT NULL DEFAULT '',
    shk_id             BIGINT,
    sticker_id         TEXT NOT NULL DEFAULT '',
    subject_name       TEXT NOT NULL DEFAULT '',
    tech_size          TEXT NOT NULL DEFAULT '',
    return_reason      TEXT,
    loaded_at          TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const itemReturnsOrderDtIdxDDL = `
CREATE INDEX IF NOT EXISTS item_returns_order_dt_idx
    ON item_returns (order_dt)`

const itemReturnsNmIdxDDL = `
CREATE INDEX IF NOT EXISTS item_returns_nm_idx
    ON item_returns (nm_id)`

const tariffBoxSnapshotsDDL = `
CREATE TABLE IF NOT EXISTS tariff_box_snapshots (
    snapshot_date                     DATE NOT NULL,
    warehouse_name                    TEXT NOT NULL,
    geo_name                          TEXT NOT NULL DEFAULT '',
    currency                          TEXT NOT NULL DEFAULT '',
    dt_next_box                       DATE,
    dt_till_max                       DATE,
    box_delivery_base_raw             TEXT NOT NULL DEFAULT '',
    box_delivery_base                 DOUBLE PRECISION,
    box_delivery_coef_expr_raw        TEXT NOT NULL DEFAULT '',
    box_delivery_coef_expr            DOUBLE PRECISION,
    box_delivery_liter_raw            TEXT NOT NULL DEFAULT '',
    box_delivery_liter                DOUBLE PRECISION,
    box_delivery_marketplace_base_raw TEXT NOT NULL DEFAULT '',
    box_delivery_marketplace_base     DOUBLE PRECISION,
    box_delivery_marketplace_coef_raw TEXT NOT NULL DEFAULT '',
    box_delivery_marketplace_coef     DOUBLE PRECISION,
    box_delivery_marketplace_liter_raw TEXT NOT NULL DEFAULT '',
    box_delivery_marketplace_liter    DOUBLE PRECISION,
    box_storage_base_raw              TEXT NOT NULL DEFAULT '',
    box_storage_base                  DOUBLE PRECISION,
    box_storage_coef_expr_raw         TEXT NOT NULL DEFAULT '',
    box_storage_coef_expr             DOUBLE PRECISION,
    box_storage_liter_raw             TEXT NOT NULL DEFAULT '',
    box_storage_liter                 DOUBLE PRECISION,
    loaded_at                         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (snapshot_date, warehouse_name)
)`

const tariffPalletSnapshotsDDL = `
CREATE TABLE IF NOT EXISTS tariff_pallet_snapshots (
    snapshot_date               DATE NOT NULL,
    warehouse_name              TEXT NOT NULL,
    currency                    TEXT NOT NULL DEFAULT '',
    dt_next_pallet              DATE,
    dt_till_max                 DATE,
    pallet_delivery_expr_raw    TEXT NOT NULL DEFAULT '',
    pallet_delivery_expr        DOUBLE PRECISION,
    pallet_delivery_value_base_raw TEXT NOT NULL DEFAULT '',
    pallet_delivery_value_base  DOUBLE PRECISION,
    pallet_delivery_value_liter_raw TEXT NOT NULL DEFAULT '',
    pallet_delivery_value_liter DOUBLE PRECISION,
    pallet_storage_expr_raw     TEXT NOT NULL DEFAULT '',
    pallet_storage_expr         DOUBLE PRECISION,
    pallet_storage_value_expr_raw TEXT NOT NULL DEFAULT '',
    pallet_storage_value_expr   DOUBLE PRECISION,
    loaded_at                   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (snapshot_date, warehouse_name)
)`

const tariffReturnSnapshotsDDL = `
CREATE TABLE IF NOT EXISTS tariff_return_snapshots (
    snapshot_date                    DATE NOT NULL,
    warehouse_name                   TEXT NOT NULL,
    is_baseline                      BOOLEAN NOT NULL DEFAULT FALSE,
    currency                         TEXT NOT NULL DEFAULT '',
    dt_next_delivery_dump_kgt        DATE,
    dt_next_delivery_dump_srg        DATE,
    dt_next_delivery_dump_sup        DATE,
    delivery_dump_kgt_office_base_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_kgt_office_base    DOUBLE PRECISION,
    delivery_dump_kgt_office_liter_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_kgt_office_liter   DOUBLE PRECISION,
    delivery_dump_kgt_return_expr_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_kgt_return_expr    DOUBLE PRECISION,
    delivery_dump_srg_office_expr_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_srg_office_expr    DOUBLE PRECISION,
    delivery_dump_srg_return_expr_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_srg_return_expr    DOUBLE PRECISION,
    delivery_dump_sup_courier_base_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_sup_courier_base   DOUBLE PRECISION,
    delivery_dump_sup_courier_liter_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_sup_courier_liter  DOUBLE PRECISION,
    delivery_dump_sup_office_base_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_sup_office_base    DOUBLE PRECISION,
    delivery_dump_sup_office_liter_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_sup_office_liter   DOUBLE PRECISION,
    delivery_dump_sup_return_expr_raw TEXT NOT NULL DEFAULT '',
    delivery_dump_sup_return_expr    DOUBLE PRECISION,
    loaded_at                        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (snapshot_date, warehouse_name)
)`

const accountBalanceSnapshotsDDL = `
CREATE TABLE IF NOT EXISTS account_balance_snapshots (
    snapshot_ts TIMESTAMPTZ PRIMARY KEY,
    currency    TEXT NOT NULL DEFAULT '',
    current     DOUBLE PRECISION NOT NULL DEFAULT 0,
    for_withdraw DOUBLE PRECISION NOT NULL DEFAULT 0,
    loaded_at   TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const paidStorageDailyDDL = `
CREATE TABLE IF NOT EXISTS analytical.paid_storage_daily (
    date                DATE NOT NULL,
    original_date       DATE NOT NULL,
    nm_id               BIGINT NOT NULL,
    chrt_id             BIGINT NOT NULL,
    gi_id               BIGINT NOT NULL,
    calc_type           TEXT NOT NULL,
    tariff_fix_date     TEXT NOT NULL DEFAULT '',
    warehouse_price_sum DOUBLE PRECISION NOT NULL DEFAULT 0,
    barcodes_count_sum  BIGINT NOT NULL DEFAULT 0,
    rows_count          BIGINT NOT NULL DEFAULT 0,
    loaded_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (date, original_date, nm_id, chrt_id, gi_id, calc_type, tariff_fix_date)
)`

const paidStorageStagingDDL = `
CREATE UNLOGGED TABLE IF NOT EXISTS paid_storage_staging (
    date            DATE NOT NULL,
    original_date   DATE NOT NULL,
    nm_id           BIGINT NOT NULL,
    chrt_id         BIGINT NOT NULL,
    gi_id           BIGINT NOT NULL,
    calc_type       TEXT NOT NULL,
    tariff_fix_date TEXT NOT NULL DEFAULT '',
    warehouse_price DOUBLE PRECISION NOT NULL DEFAULT 0,
    barcodes_count  BIGINT NOT NULL DEFAULT 0
)`

// moneyReportsSchemaStatements — DDL по ОДНОМУ statement на Exec.
var moneyReportsSchemaStatements = []struct {
	name string
	sql  string
}{
	{"analytical_schema", moneyReportsAnalyticalSchemaDDL},
	{"money_report_tasks", moneyReportTasksDDL},
	{"acceptance_report_rows", acceptanceReportRowsDDL},
	{"acceptance_report_rows_key_uidx", acceptanceReportRowsKeyUidxDDL},
	{"acceptance_report_rows_window_idx", acceptanceReportRowsWindowIdxDDL},
	{"warehouse_measurements", warehouseMeasurementsDDL},
	{"warehouse_measurements_width_double", warehouseMeasurementsWidthDoubleDDL},
	{"warehouse_measurements_length_double", warehouseMeasurementsLengthDoubleDDL},
	{"warehouse_measurements_height_double", warehouseMeasurementsHeightDoubleDDL},
	{"warehouse_measurements_nm_idx", warehouseMeasurementsNmIdxDDL},
	{"deductions", deductionsDDL},
	{"deductions_key_uidx", deductionsKeyUidxDDL},
	{"item_returns", itemReturnsDDL},
	{"item_returns_order_dt_idx", itemReturnsOrderDtIdxDDL},
	{"item_returns_nm_idx", itemReturnsNmIdxDDL},
	{"tariff_box_snapshots", tariffBoxSnapshotsDDL},
	{"tariff_pallet_snapshots", tariffPalletSnapshotsDDL},
	{"tariff_return_snapshots", tariffReturnSnapshotsDDL},
	{"account_balance_snapshots", accountBalanceSnapshotsDDL},
	{"analytical_paid_storage_daily", paidStorageDailyDDL},
	{"paid_storage_staging", paidStorageStagingDDL},
}

// initMoneyReportsSchema создаёт таблицы домена (public + analytical) и staging.
// CREATE ... IF NOT EXISTS + идемпотентные ALTER TYPE (миграция
// INTEGER→DOUBLE PRECISION); DROP существующих таблиц не выполняется.
func initMoneyReportsSchema(ctx context.Context, pool *pgxpool.Pool) error {
	for _, st := range moneyReportsSchemaStatements {
		if _, err := pool.Exec(ctx, st.sql); err != nil {
			return fmt.Errorf("moneyreports schema (%s): %w", st.name, err)
		}
	}
	return nil
}
