package postgres

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilkoid/poncho-ai/pkg/moneyreports"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// Compile-time assertion: репозиторий реализует Writer домена moneyreports.
var _ moneyreports.Writer = (*PgMoneyReportsRepo)(nil)

// PgMoneyReportsRepo — focused PG-репозиторий money-отчётов WB.
type PgMoneyReportsRepo struct {
	pool *pgxpool.Pool
}

// NewPgMoneyReportsRepo создаёт репозиторий поверх пула.
func NewPgMoneyReportsRepo(pool *pgxpool.Pool) *PgMoneyReportsRepo {
	return &PgMoneyReportsRepo{pool: pool}
}

// InitSchema создаёт public-таблицы домена, schema analytical и staging.
// Только CREATE IF NOT EXISTS — существующие таблицы в проде не трогаются.
func (r *PgMoneyReportsRepo) InitSchema(ctx context.Context) error {
	return initMoneyReportsSchema(ctx, r.pool)
}

// AcquireRunLock берёт session-level advisory lock на ОТДЕЛЬНОМ соединении
// (W7): конкурентный live-прогон получает ошибку «уже идёт прогон», а не
// интерливинг staging/снапшотов. Возвращённую release-функцию вызывать в
// конце прогона; она идемпотентна.
func (r *PgMoneyReportsRepo) AcquireRunLock(ctx context.Context) (func(), error) {
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("moneyreports run lock: acquire conn: %w", err)
	}
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, moneyReportsRunLockKey).Scan(&locked); err != nil {
		conn.Release()
		return nil, fmt.Errorf("moneyreports run lock: %w", err)
	}
	if !locked {
		conn.Release()
		return nil, fmt.Errorf("moneyreports: уже идёт прогон (run-lock занят) — дождитесь завершения или проверьте зависший процесс")
	}
	var once sync.Once
	release := func() { //nolint:contextcheck // unlock обязан пережить отменённый run-ctx, иначе lock останется на соединении
		once.Do(func() {
			// Unlock — на фоне отменённого ctx, иначе соединение вернётся в пул
			// с занятым advisory-lock.
			_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, moneyReportsRunLockKey)
			conn.Release()
		})
	}
	return release, nil
}

// HasDownloadedWindow — W1: окно reportType успешно скачано и downloaded_at не
// старше newerThan.
func (r *PgMoneyReportsRepo) HasDownloadedWindow(ctx context.Context, reportType, dateFrom, dateTo string, newerThan time.Time) (bool, error) {
	fromDate, err := parseMoneyReportsDateStrict(dateFrom, "date_from")
	if err != nil {
		return false, fmt.Errorf("moneyreports has_downloaded_window: %w", err)
	}
	toDate, err := parseMoneyReportsDateStrict(dateTo, "date_to")
	if err != nil {
		return false, fmt.Errorf("moneyreports has_downloaded_window: %w", err)
	}
	var exists bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM money_report_tasks
		    WHERE report_type = $1 AND date_from = $2 AND date_to = $3
		      AND status = 'done' AND error = ''
		      AND downloaded_at IS NOT NULL AND downloaded_at >= $4
		)`, reportType, fromDate, toDate, newerThan).Scan(&exists); err != nil {
		return false, fmt.Errorf("moneyreports has_downloaded_window: %w", err)
	}
	return exists, nil
}

// MaxMeasurementDt — M2: max(dt) замеров; ok=false — таблица пуста.
func (r *PgMoneyReportsRepo) MaxMeasurementDt(ctx context.Context) (string, bool, error) {
	var max *time.Time
	if err := r.pool.QueryRow(ctx, `SELECT max(dt) FROM warehouse_measurements`).Scan(&max); err != nil {
		return "", false, fmt.Errorf("moneyreports max_measurement_dt: %w", err)
	}
	return formatMaxTime(max)
}

// MaxDeductionDt — M2: max(dt_bonus) удержаний; ok=false — таблица пуста.
func (r *PgMoneyReportsRepo) MaxDeductionDt(ctx context.Context) (string, bool, error) {
	var max *time.Time
	if err := r.pool.QueryRow(ctx, `SELECT max(dt_bonus) FROM deductions`).Scan(&max); err != nil {
		return "", false, fmt.Errorf("moneyreports max_deduction_dt: %w", err)
	}
	return formatMaxTime(max)
}

// formatMaxTime — NULL aggregate → ok=false; иначе RFC3339 UTC.
func formatMaxTime(max *time.Time) (string, bool, error) {
	if max == nil {
		return "", false, nil
	}
	return max.UTC().Format(time.RFC3339), true, nil
}

// ============================================================================
// Константы: advisory-замок, чанк, INSERT-префиксы, ON CONFLICT-клаузы.
//
// Новый advisory-ключ домена — 0x575642304D4F4E59 («WVB0MONY»), не
// пересекается с finreports (0x5756423046494E52), contentdirs
// (0x5756423044495253) и contentdict (0x57564230434F4E54).
// ============================================================================

const (
	moneyReportsAdvisoryLockKey int64 = 0x575642304D4F4E59 // «WVB0MONY»
	// moneyReportsRunLockKey — session-level run-lock (W7), отдельно от
	// транзакционного lock батчей. «WVB0RUNL».
	moneyReportsRunLockKey int64 = 0x5756423052554E4C

	moneyReportsAdvisoryLockSQL = `SELECT pg_advisory_xact_lock($1)`

	// Канон 500: multi-row INSERT. Максимум колонок — 27 (tariff_return),
	// 500*27 = 13500 < 65535.
	moneyReportsChunkSize = 500
)

// Колонки INSERT-префиксов (loaded_at НЕ входит — DDL-дефолт).
const (
	moneyAcceptanceCols   = 9
	moneyMeasurementsCols = 9
	moneyDeductionsCols   = 15
	moneyReturnsCols      = 19
	moneyTariffBoxCols    = 24 // 6 meta + 9 тарифных полей × (raw, numeric)
	moneyTariffPalletCols = 15
	moneyTariffReturnCols = 27
	moneyBalanceCols      = 4
	moneyTaskCols         = 8
)

const moneyAcceptancePrefixSQL = `INSERT INTO acceptance_report_rows (
    source_from, source_to, items_count, gi_create_date, income_id, nm_id,
    shk_create_date, subject_name, total) VALUES `

// moneyAcceptanceKeyConflictSQL — upsert по ЖИВОМУ ключу (проба 2025:
// income_id+nm_id+shk_create_date+gi_create_date+total уникален; пары ± имеют
// разные total и сохраняются обеими строками).
const moneyAcceptanceKeyConflictSQL = `ON CONFLICT (income_id, nm_id, shk_create_date, gi_create_date, total) DO UPDATE SET
    items_count = EXCLUDED.items_count,
    subject_name = EXCLUDED.subject_name,
    source_from = EXCLUDED.source_from,
    source_to = EXCLUDED.source_to,
    loaded_at = now()`

const moneyMeasurementsPrefixSQL = `INSERT INTO warehouse_measurements (
    dim_id, nm_id, subject_name, volume, width, length, height, photo_urls, dt) VALUES `

const moneyMeasurementsConflictSQL = `ON CONFLICT (dim_id) DO UPDATE SET
    nm_id = EXCLUDED.nm_id,
    subject_name = EXCLUDED.subject_name,
    volume = EXCLUDED.volume,
    width = EXCLUDED.width,
    length = EXCLUDED.length,
    height = EXCLUDED.height,
    photo_urls = EXCLUDED.photo_urls,
    dt = EXCLUDED.dt`

const moneyDeductionsPrefixSQL = `INSERT INTO deductions (
    dt_bonus, nm_id, old_shk_id, old_color, old_size, old_sku, old_vendor_code,
    new_shk_id, new_color, new_size, new_sku, new_vendor_code, bonus_summ,
    bonus_type, photo_urls) VALUES `

const moneyDeductionsConflictSQL = `ON CONFLICT (dt_bonus, nm_id, old_shk_id, new_shk_id, bonus_summ) DO UPDATE SET
    old_color = EXCLUDED.old_color,
    old_size = EXCLUDED.old_size,
    old_sku = EXCLUDED.old_sku,
    old_vendor_code = EXCLUDED.old_vendor_code,
    new_color = EXCLUDED.new_color,
    new_size = EXCLUDED.new_size,
    new_sku = EXCLUDED.new_sku,
    new_vendor_code = EXCLUDED.new_vendor_code,
    bonus_type = EXCLUDED.bonus_type,
    photo_urls = EXCLUDED.photo_urls`

const moneyReturnsPrefixSQL = `INSERT INTO item_returns (
    srid, sku, brand, completed_dt, dst_office_address, dst_office_id, expired_dt,
    kiz, nm_id, order_dt, order_id, ready_to_return_dt, return_type, return_status,
    shk_id, sticker_id, subject_name, tech_size, return_reason) VALUES `

const moneyReturnsConflictSQL = `ON CONFLICT (srid) DO UPDATE SET
    sku = EXCLUDED.sku,
    brand = EXCLUDED.brand,
    completed_dt = EXCLUDED.completed_dt,
    dst_office_address = EXCLUDED.dst_office_address,
    dst_office_id = EXCLUDED.dst_office_id,
    expired_dt = EXCLUDED.expired_dt,
    kiz = EXCLUDED.kiz,
    nm_id = EXCLUDED.nm_id,
    order_dt = EXCLUDED.order_dt,
    order_id = EXCLUDED.order_id,
    ready_to_return_dt = EXCLUDED.ready_to_return_dt,
    return_type = EXCLUDED.return_type,
    return_status = EXCLUDED.return_status,
    shk_id = EXCLUDED.shk_id,
    sticker_id = EXCLUDED.sticker_id,
    subject_name = EXCLUDED.subject_name,
    tech_size = EXCLUDED.tech_size,
    return_reason = EXCLUDED.return_reason`

const moneyTariffBoxPrefixSQL = `INSERT INTO tariff_box_snapshots (
    snapshot_date, warehouse_name, geo_name, currency, dt_next_box, dt_till_max,
    box_delivery_base_raw, box_delivery_base,
    box_delivery_coef_expr_raw, box_delivery_coef_expr,
    box_delivery_liter_raw, box_delivery_liter,
    box_delivery_marketplace_base_raw, box_delivery_marketplace_base,
    box_delivery_marketplace_coef_raw, box_delivery_marketplace_coef,
    box_delivery_marketplace_liter_raw, box_delivery_marketplace_liter,
    box_storage_base_raw, box_storage_base,
    box_storage_coef_expr_raw, box_storage_coef_expr,
    box_storage_liter_raw, box_storage_liter) VALUES `

const moneyTariffPalletPrefixSQL = `INSERT INTO tariff_pallet_snapshots (
    snapshot_date, warehouse_name, currency, dt_next_pallet, dt_till_max,
    pallet_delivery_expr_raw, pallet_delivery_expr,
    pallet_delivery_value_base_raw, pallet_delivery_value_base,
    pallet_delivery_value_liter_raw, pallet_delivery_value_liter,
    pallet_storage_expr_raw, pallet_storage_expr,
    pallet_storage_value_expr_raw, pallet_storage_value_expr) VALUES `

const moneyTariffReturnPrefixSQL = `INSERT INTO tariff_return_snapshots (
    snapshot_date, warehouse_name, is_baseline, currency,
    dt_next_delivery_dump_kgt, dt_next_delivery_dump_srg, dt_next_delivery_dump_sup,
    delivery_dump_kgt_office_base_raw, delivery_dump_kgt_office_base,
    delivery_dump_kgt_office_liter_raw, delivery_dump_kgt_office_liter,
    delivery_dump_kgt_return_expr_raw, delivery_dump_kgt_return_expr,
    delivery_dump_srg_office_expr_raw, delivery_dump_srg_office_expr,
    delivery_dump_srg_return_expr_raw, delivery_dump_srg_return_expr,
    delivery_dump_sup_courier_base_raw, delivery_dump_sup_courier_base,
    delivery_dump_sup_courier_liter_raw, delivery_dump_sup_courier_liter,
    delivery_dump_sup_office_base_raw, delivery_dump_sup_office_base,
    delivery_dump_sup_office_liter_raw, delivery_dump_sup_office_liter,
    delivery_dump_sup_return_expr_raw, delivery_dump_sup_return_expr) VALUES `

const moneyBalancePrefixSQL = `INSERT INTO account_balance_snapshots (
    snapshot_ts, currency, current, for_withdraw) VALUES `

const moneyBalanceConflictSQL = `ON CONFLICT (snapshot_ts) DO UPDATE SET
    currency = EXCLUDED.currency,
    current = EXCLUDED.current,
    for_withdraw = EXCLUDED.for_withdraw`

// ============================================================================
// storage: staging + агрегат окна.
// ============================================================================

// TruncatePaidStorageStaging очищает UNLOGGED staging в начале части storage.
// Staging — приватный буфер прогона (частичные строки прошлого сбоя не должны
// попасть в агрегат); TRUNCATE на UNLOGGED-таблице дешёвый.
func (r *PgMoneyReportsRepo) TruncatePaidStorageStaging(ctx context.Context) error {
	if _, err := r.pool.Exec(ctx, `TRUNCATE paid_storage_staging`); err != nil {
		return fmt.Errorf("moneyreports truncate paid_storage_staging: %w", err)
	}
	return nil
}

// SavePaidStorageBatch пишет батч сырых строк в staging через COPY.
// Advisory-замок берётся на батч (как у остальных писателей домена).
func (r *PgMoneyReportsRepo) SavePaidStorageBatch(ctx context.Context, rows []wb.PaidStorageRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}

	records := make([][]any, len(rows))
	for i, row := range rows {
		date, err := parseMoneyReportsDateStrict(row.Date, "date")
		if err != nil {
			return 0, fmt.Errorf("moneyreports staging row %d: %w", i, err)
		}
		originalDateRaw := row.OriginalDate
		if originalDateRaw == "" {
			// Живьём originalDate всегда заполнен; пустое значение — не повод
			// терять строку: при отсутствии перерасчёта дата первичного = date.
			originalDateRaw = row.Date
		}
		originalDate, err := parseMoneyReportsDateStrict(originalDateRaw, "originalDate")
		if err != nil {
			return 0, fmt.Errorf("moneyreports staging row %d: %w", i, err)
		}
		records[i] = []any{
			date, originalDate, row.NmID, row.ChrtID, row.GiID,
			row.CalcType, row.TariffFixDate, row.WarehousePrice, row.BarcodesCount,
		}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("moneyreports staging tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, moneyReportsAdvisoryLockSQL, moneyReportsAdvisoryLockKey); err != nil {
		return 0, fmt.Errorf("moneyreports staging advisory lock: %w", err)
	}
	ct, err := tx.CopyFrom(ctx,
		pgx.Identifier{"paid_storage_staging"},
		[]string{"date", "original_date", "nm_id", "chrt_id", "gi_id", "calc_type", "tariff_fix_date", "warehouse_price", "barcodes_count"},
		pgx.CopyFromRows(records),
	)
	if err != nil {
		return 0, fmt.Errorf("moneyreports staging copy: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("moneyreports staging commit: %w", err)
	}
	return int(ct), nil
}

// ReplacePaidStorageWindow агрегирует staging за окно [from, to] и заменяет
// окно в analytical.paid_storage_daily одной транзакцией:
//
//	staging → DELETE окна durable → INSERT ... SELECT SUM GROUP BY →
//	DELETE окна из staging.
//
// Строки не дедуплицируются: SUM(warehouse_price) и SUM(barcodes_count) по
// разрезу; отрицательные скидки складываются с положительными. Пустой staging
// в окне — ошибка (окно не заменено; старые данные целы).
func (r *PgMoneyReportsRepo) ReplacePaidStorageWindow(ctx context.Context, from, to string) (int, error) {
	fromDate, err := parseMoneyReportsDateStrict(from, "from")
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window: %w", err)
	}
	toDate, err := parseMoneyReportsDateStrict(to, "to")
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window: %w", err)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, moneyReportsAdvisoryLockSQL, moneyReportsAdvisoryLockKey); err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window advisory lock: %w", err)
	}

	var staged int64
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM paid_storage_staging WHERE date BETWEEN $1 AND $2`,
		fromDate, toDate).Scan(&staged); err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window count staging: %w", err)
	}
	if staged == 0 {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window: пустой staging за %s..%s — окно не заменено", from, to)
	}
	// W4: строки вне окна — чужая/частичная загрузка; молча терять их нельзя.
	var outside int64
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM paid_storage_staging WHERE date NOT BETWEEN $1 AND $2`,
		fromDate, toDate).Scan(&outside); err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window count outside: %w", err)
	}
	if outside > 0 {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window: в staging %d строк вне окна %s..%s — окно не заменено", outside, from, to)
	}

	if _, err := tx.Exec(ctx,
		`DELETE FROM analytical.paid_storage_daily WHERE date BETWEEN $1 AND $2`,
		fromDate, toDate); err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window delete: %w", err)
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO analytical.paid_storage_daily (
		    date, original_date, nm_id, chrt_id, gi_id, calc_type, tariff_fix_date,
		    warehouse_price_sum, barcodes_count_sum, rows_count)
		SELECT date, original_date, nm_id, chrt_id, gi_id, calc_type, tariff_fix_date,
		       SUM(warehouse_price), SUM(barcodes_count), count(*)
		FROM paid_storage_staging
		WHERE date BETWEEN $1 AND $2
		GROUP BY date, original_date, nm_id, chrt_id, gi_id, calc_type, tariff_fix_date`,
		fromDate, toDate)
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window insert: %w", err)
	}

	// Строки окна больше не нужны; неполные окна других дат остаются до
	// ближайшего TruncatePaidStorageStaging.
	if _, err := tx.Exec(ctx,
		`DELETE FROM paid_storage_staging WHERE date BETWEEN $1 AND $2`,
		fromDate, toDate); err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window delete staging: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window commit: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// ============================================================================
// acceptance: replace по окну-источнику.
// ============================================================================

// ReplaceAcceptanceReportRows заменяет строки окна [from, to]:
// DELETE WHERE source_from/source_to + чанковые INSERT в одной tx.
// Пустой набор — ошибка БЕЗ удаления (старые строки целы).
func (r *PgMoneyReportsRepo) ReplaceAcceptanceReportRows(ctx context.Context, from, to string, rows []wb.AcceptanceReportRow) (int, error) {
	if len(rows) == 0 {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows: пустой набор — окно не заменено, старые строки целы")
	}
	// Dedup по 5-полюсному ключу: полный дубль в одном батче нельзя отдать в
	// ON CONFLICT DO UPDATE (PG: "cannot affect row a second time"). Пары ±
	// различаются total и остаются обеими.
	rows = dedupMoneyAcceptance(rows)
	fromDate, err := parseMoneyReportsDateStrict(from, "from")
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows: %w", err)
	}
	toDate, err := parseMoneyReportsDateStrict(to, "to")
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows: %w", err)
	}

	args := make([]any, 0, len(rows)*moneyAcceptanceCols)
	for i, row := range rows {
		giDate, err := moneyReportsDate(row.GiCreateDate)
		if err != nil {
			return 0, fmt.Errorf("moneyreports acceptance row %d gi_create_date: %w", i, err)
		}
		shkDate, err := moneyReportsDate(row.ShkCreateDate)
		if err != nil {
			return 0, fmt.Errorf("moneyreports acceptance row %d shk_create_date: %w", i, err)
		}
		args = append(args,
			fromDate, toDate, row.Count, giDate, row.IncomeID, row.NmID,
			shkDate, row.SubjectName, row.Total)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, moneyReportsAdvisoryLockSQL, moneyReportsAdvisoryLockKey); err != nil {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows advisory lock: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM acceptance_report_rows WHERE source_from = $1 AND source_to = $2`,
		fromDate, toDate); err != nil {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows delete: %w", err)
	}
	if err := insertMoneyReportsChunks(ctx, tx, moneyAcceptancePrefixSQL, moneyAcceptanceKeyConflictSQL,
		moneyAcceptanceCols, args, len(rows)); err != nil {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows insert: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows commit: %w", err)
	}
	return len(rows), nil
}

// ============================================================================
// measurements / deductions / returns: upsert по естественному ключу.
// ============================================================================

// SaveWarehouseMeasurements пишет замеры склада (upsert по dim_id).
func (r *PgMoneyReportsRepo) SaveWarehouseMeasurements(ctx context.Context, rows []wb.WarehouseMeasurementRow) (int, error) {
	rows = dedupMoneyMeasurements(rows)
	if len(rows) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(rows)*moneyMeasurementsCols)
	for i, row := range rows {
		dt, err := moneyReportsTimestamp(row.Dt)
		if err != nil {
			return 0, fmt.Errorf("moneyreports measurements row %d dt: %w", i, err)
		}
		photoURLs := row.PhotoURLs
		if photoURLs == nil {
			photoURLs = []string{}
		}
		args = append(args,
			row.DimID, row.NmID, row.SubjectName, row.Volume,
			row.Width, row.Length, row.Height, photoURLs, dt)
	}
	return r.upsertChunks(ctx, "warehouse_measurements",
		moneyMeasurementsPrefixSQL, moneyMeasurementsConflictSQL,
		moneyMeasurementsCols, args, len(rows))
}

// SaveDeductions пишет удержания (upsert по ключу-кандидату).
func (r *PgMoneyReportsRepo) SaveDeductions(ctx context.Context, rows []wb.DeductionRow) (int, error) {
	rows = dedupMoneyDeductions(rows)
	if len(rows) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(rows)*moneyDeductionsCols)
	for i, row := range rows {
		dt, err := parseMoneyReportsTimestampStrict(row.DtBonus, "dtBonus")
		if err != nil {
			return 0, fmt.Errorf("moneyreports deductions row %d: %w", i, err)
		}
		photoURLs := row.PhotoURLs
		if photoURLs == nil {
			photoURLs = []string{}
		}
		args = append(args,
			dt, row.NmID, row.OldShkID, row.OldColor, row.OldSize, row.OldSku,
			row.OldVendorCode, row.NewShkID, row.NewColor, row.NewSize, row.NewSku,
			row.NewVendorCode, row.BonusSumm, row.BonusType, photoURLs)
	}
	return r.upsertChunks(ctx, "deductions",
		moneyDeductionsPrefixSQL, moneyDeductionsConflictSQL,
		moneyDeductionsCols, args, len(rows))
}

// SaveItemReturns пишет возвраты (upsert по srid).
func (r *PgMoneyReportsRepo) SaveItemReturns(ctx context.Context, rows []wb.ItemReturnRow) (int, error) {
	rows = dedupMoneyReturns(rows)
	if len(rows) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(rows)*moneyReturnsCols)
	for i, row := range rows {
		if row.Srid == "" {
			return 0, fmt.Errorf("moneyreports returns row %d: пустой srid", i)
		}
		orderDt, err := moneyReportsDate(row.OrderDt)
		if err != nil {
			return 0, fmt.Errorf("moneyreports returns row %d order_dt: %w", i, err)
		}
		completedDt, err := moneyReportsTimestampPtr(row.CompletedDt)
		if err != nil {
			return 0, fmt.Errorf("moneyreports returns row %d completed_dt: %w", i, err)
		}
		expiredDt, err := moneyReportsTimestampPtr(row.ExpiredDt)
		if err != nil {
			return 0, fmt.Errorf("moneyreports returns row %d expired_dt: %w", i, err)
		}
		readyDt, err := moneyReportsTimestampPtr(row.ReadyToReturnDt)
		if err != nil {
			return 0, fmt.Errorf("moneyreports returns row %d ready_to_return_dt: %w", i, err)
		}
		args = append(args,
			row.Srid, row.Sku, row.Brand, completedDt, row.DstOfficeAddress,
			row.DstOfficeID, expiredDt, row.Kiz, row.NmID, orderDt, row.OrderID,
			readyDt, row.ReturnType, row.ReturnStatus, row.ShkID, row.StickerID,
			row.SubjectName, row.TechSize, row.ReturnReason)
	}
	return r.upsertChunks(ctx, "item_returns",
		moneyReturnsPrefixSQL, moneyReturnsConflictSQL,
		moneyReturnsCols, args, len(rows))
}

// ============================================================================
// tariffs: снапшот на дату заменяется целиком.
// ============================================================================

// ReplaceTariffsBox заменяет снапшот box за snapshotDate.
func (r *PgMoneyReportsRepo) ReplaceTariffsBox(ctx context.Context, snapshotDate string, snap moneyreports.TariffBoxSnapshot) (int, error) {
	if len(snap.Warehouses) == 0 {
		return 0, fmt.Errorf("moneyreports replace_tariffs_box: пустой набор — снапшот не заменён")
	}
	day, err := parseMoneyReportsDateStrict(snapshotDate, "snapshot_date")
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_tariffs_box: %w", err)
	}

	args := make([]any, 0, len(snap.Warehouses)*moneyTariffBoxCols)
	for i, row := range snap.Warehouses {
		dtNext, err := moneyReportsDate(snap.DtNextBox)
		if err != nil {
			return 0, fmt.Errorf("moneyreports box row %d dt_next_box: %w", i, err)
		}
		dtTill, err := moneyReportsDate(snap.DtTillMax)
		if err != nil {
			return 0, fmt.Errorf("moneyreports box row %d dt_till_max: %w", i, err)
		}
		args = append(args,
			day, row.WarehouseName, row.GeoName, snap.Currency, dtNext, dtTill,
			row.BoxDeliveryBase.Raw, row.BoxDeliveryBase.Value,
			row.BoxDeliveryCoefExpr.Raw, row.BoxDeliveryCoefExpr.Value,
			row.BoxDeliveryLiter.Raw, row.BoxDeliveryLiter.Value,
			row.BoxDeliveryMarketplaceBase.Raw, row.BoxDeliveryMarketplaceBase.Value,
			row.BoxDeliveryMarketplaceCoefExpr.Raw, row.BoxDeliveryMarketplaceCoefExpr.Value,
			row.BoxDeliveryMarketplaceLiter.Raw, row.BoxDeliveryMarketplaceLiter.Value,
			row.BoxStorageBase.Raw, row.BoxStorageBase.Value,
			row.BoxStorageCoefExpr.Raw, row.BoxStorageCoefExpr.Value,
			row.BoxStorageLiter.Raw, row.BoxStorageLiter.Value)
	}
	return r.replaceTariffSnapshot(ctx, "tariff_box_snapshots",
		moneyTariffBoxPrefixSQL, moneyTariffBoxCols, day, args, len(snap.Warehouses))
}

// ReplaceTariffsPallet заменяет снапшот pallet за snapshotDate.
func (r *PgMoneyReportsRepo) ReplaceTariffsPallet(ctx context.Context, snapshotDate string, snap moneyreports.TariffPalletSnapshot) (int, error) {
	if len(snap.Warehouses) == 0 {
		return 0, fmt.Errorf("moneyreports replace_tariffs_pallet: пустой набор — снапшот не заменён")
	}
	day, err := parseMoneyReportsDateStrict(snapshotDate, "snapshot_date")
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_tariffs_pallet: %w", err)
	}

	args := make([]any, 0, len(snap.Warehouses)*moneyTariffPalletCols)
	for i, row := range snap.Warehouses {
		dtNext, err := moneyReportsDate(snap.DtNextPallet)
		if err != nil {
			return 0, fmt.Errorf("moneyreports pallet row %d dt_next_pallet: %w", i, err)
		}
		dtTill, err := moneyReportsDate(snap.DtTillMax)
		if err != nil {
			return 0, fmt.Errorf("moneyreports pallet row %d dt_till_max: %w", i, err)
		}
		args = append(args,
			day, row.WarehouseName, snap.Currency, dtNext, dtTill,
			row.PalletDeliveryExpr.Raw, row.PalletDeliveryExpr.Value,
			row.PalletDeliveryValueBase.Raw, row.PalletDeliveryValueBase.Value,
			row.PalletDeliveryValueLiter.Raw, row.PalletDeliveryValueLiter.Value,
			row.PalletStorageExpr.Raw, row.PalletStorageExpr.Value,
			row.PalletStorageValueExpr.Raw, row.PalletStorageValueExpr.Value)
	}
	return r.replaceTariffSnapshot(ctx, "tariff_pallet_snapshots",
		moneyTariffPalletPrefixSQL, moneyTariffPalletCols, day, args, len(snap.Warehouses))
}

// ReplaceTariffsReturn заменяет снапшот return за snapshotDate. Строка
// «Базовые тарифы» помечается is_baseline=true (не склад).
func (r *PgMoneyReportsRepo) ReplaceTariffsReturn(ctx context.Context, snapshotDate string, snap moneyreports.TariffReturnSnapshot) (int, error) {
	if len(snap.Warehouses) == 0 {
		return 0, fmt.Errorf("moneyreports replace_tariffs_return: пустой набор — снапшот не заменён")
	}
	day, err := parseMoneyReportsDateStrict(snapshotDate, "snapshot_date")
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace_tariffs_return: %w", err)
	}

	args := make([]any, 0, len(snap.Warehouses)*moneyTariffReturnCols)
	for i, row := range snap.Warehouses {
		kgt, err := moneyReportsDate(snap.DtNextDeliveryDumpKgt)
		if err != nil {
			return 0, fmt.Errorf("moneyreports return row %d dt_next_delivery_dump_kgt: %w", i, err)
		}
		srg, err := moneyReportsDate(snap.DtNextDeliveryDumpSrg)
		if err != nil {
			return 0, fmt.Errorf("moneyreports return row %d dt_next_delivery_dump_srg: %w", i, err)
		}
		sup, err := moneyReportsDate(snap.DtNextDeliveryDumpSup)
		if err != nil {
			return 0, fmt.Errorf("moneyreports return row %d dt_next_delivery_dump_sup: %w", i, err)
		}
		args = append(args,
			day, row.WarehouseName, isBaselineTariffRow(row.WarehouseName), snap.Currency,
			kgt, srg, sup,
			row.DeliveryDumpKgtOfficeBase.Raw, row.DeliveryDumpKgtOfficeBase.Value,
			row.DeliveryDumpKgtOfficeLiter.Raw, row.DeliveryDumpKgtOfficeLiter.Value,
			row.DeliveryDumpKgtReturnExpr.Raw, row.DeliveryDumpKgtReturnExpr.Value,
			row.DeliveryDumpSrgOfficeExpr.Raw, row.DeliveryDumpSrgOfficeExpr.Value,
			row.DeliveryDumpSrgReturnExpr.Raw, row.DeliveryDumpSrgReturnExpr.Value,
			row.DeliveryDumpSupCourierBase.Raw, row.DeliveryDumpSupCourierBase.Value,
			row.DeliveryDumpSupCourierLiter.Raw, row.DeliveryDumpSupCourierLiter.Value,
			row.DeliveryDumpSupOfficeBase.Raw, row.DeliveryDumpSupOfficeBase.Value,
			row.DeliveryDumpSupOfficeLiter.Raw, row.DeliveryDumpSupOfficeLiter.Value,
			row.DeliveryDumpSupReturnExpr.Raw, row.DeliveryDumpSupReturnExpr.Value)
	}
	return r.replaceTariffSnapshot(ctx, "tariff_return_snapshots",
		moneyTariffReturnPrefixSQL, moneyTariffReturnCols, day, args, len(snap.Warehouses))
}

// isBaselineTariffRow — «Базовые тарифы» не склад, а тариф по умолчанию.
func isBaselineTariffRow(name string) bool {
	return name == "Базовые тарифы"
}

// replaceTariffSnapshot — tx: lock → DELETE snapshot_date → чанковые INSERT.
func (r *PgMoneyReportsRepo) replaceTariffSnapshot(
	ctx context.Context,
	table, prefix string,
	cols int,
	day time.Time,
	args []any,
	n int,
) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("moneyreports replace %s tx: %w", table, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, moneyReportsAdvisoryLockSQL, moneyReportsAdvisoryLockKey); err != nil {
		return 0, fmt.Errorf("moneyreports replace %s advisory lock: %w", table, err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE snapshot_date = $1", day); err != nil {
		return 0, fmt.Errorf("moneyreports replace %s delete: %w", table, err)
	}
	if err := insertMoneyReportsChunks(ctx, tx, prefix, "", cols, args, n); err != nil {
		return 0, fmt.Errorf("moneyreports replace %s insert: %w", table, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("moneyreports replace %s commit: %w", table, err)
	}
	return n, nil
}

// ============================================================================
// balance: снапшот (upsert по timestamp).
// ============================================================================

// SaveAccountBalance пишет снапшот баланса (1 строка на прогон).
func (r *PgMoneyReportsRepo) SaveAccountBalance(ctx context.Context, snap moneyreports.BalanceSnapshot) (int, error) {
	ts := snap.SnapshotTS
	if ts.IsZero() {
		ts = time.Now()
	}
	args := []any{ts, snap.Currency, snap.Current, snap.ForWithdraw}
	return r.upsertChunks(ctx, "account_balance_snapshots",
		moneyBalancePrefixSQL, moneyBalanceConflictSQL, moneyBalanceCols, args, 1)
}

// ============================================================================
// Журнал заданий.
// ============================================================================

const moneyTaskUpsertSQL = `INSERT INTO money_report_tasks (
    task_id, report_type, date_from, date_to, status, rows_loaded, error, downloaded_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (task_id) DO UPDATE SET
    report_type = EXCLUDED.report_type,
    date_from = EXCLUDED.date_from,
    date_to = EXCLUDED.date_to,
    status = EXCLUDED.status,
    rows_loaded = EXCLUDED.rows_loaded,
    error = EXCLUDED.error,
    updated_at = now(),
    -- M3: downloaded_at ставится только при успешном done (error=''); первый
    -- успех фиксируется, последующие error-обновления его не сбрасывают.
    downloaded_at = COALESCE(money_report_tasks.downloaded_at, EXCLUDED.downloaded_at)`

// SaveTask пишет/обновляет запись журнала заданий (upsert по task_id).
func (r *PgMoneyReportsRepo) SaveTask(ctx context.Context, task moneyreports.TaskRecord) error {
	fromDate, err := moneyReportsDate(task.DateFrom)
	if err != nil {
		return fmt.Errorf("moneyreports task %s date_from: %w", task.TaskID, err)
	}
	toDate, err := moneyReportsDate(task.DateTo)
	if err != nil {
		return fmt.Errorf("moneyreports task %s date_to: %w", task.TaskID, err)
	}
	var downloadedAt any
	if task.Status == wb.WrStatusDone && task.Error == "" {
		downloadedAt = time.Now()
	}
	if _, err := r.pool.Exec(ctx, moneyTaskUpsertSQL,
		task.TaskID, task.ReportType, fromDate, toDate, task.Status,
		task.RowsLoaded, task.Error, downloadedAt); err != nil {
		return fmt.Errorf("moneyreports save_task %s: %w", task.TaskID, err)
	}
	return nil
}

// ============================================================================
// Общие helpers.
// ============================================================================

// upsertChunks исполняет upsert набора: tx + advisory-замок (первый
// statement) → чанковые INSERT ... ON CONFLICT DO UPDATE → commit.
func (r *PgMoneyReportsRepo) upsertChunks(
	ctx context.Context,
	name, prefix, conflict string,
	cols int,
	args []any,
	n int,
) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("moneyreports save_%s tx: %w", name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, moneyReportsAdvisoryLockSQL, moneyReportsAdvisoryLockKey); err != nil {
		return 0, fmt.Errorf("moneyreports save_%s advisory lock: %w", name, err)
	}
	if err := insertMoneyReportsChunks(ctx, tx, prefix, conflict, cols, args, n); err != nil {
		return 0, fmt.Errorf("moneyreports save_%s insert: %w", name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("moneyreports save_%s commit: %w", name, err)
	}
	return n, nil
}

// insertMoneyReportsChunks вставляет n строк чанками по moneyReportsChunkSize.
func insertMoneyReportsChunks(
	ctx context.Context,
	tx pgx.Tx,
	prefix, conflict string,
	cols int,
	args []any,
	n int,
) error {
	for start := 0; start < n; start += moneyReportsChunkSize {
		end := start + moneyReportsChunkSize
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

// moneyReportsDate приводит дату WB (YYYY-MM-DD или RFC3339) к time.Time для
// колонки DATE; пустая строка → NULL.
func moneyReportsDate(v string) (any, error) {
	if v == "" {
		return nil, nil
	}
	return parseMoneyReportsDateStrict(v, "date")
}

// parseMoneyReportsDateStrict парсит YYYY-MM-DD или RFC3339.
func parseMoneyReportsDateStrict(v, field string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%s: ожидается YYYY-MM-DD или RFC3339, получено %q", field, v)
}

// moneyReportsTimestamp приводит timestamp WB к TIMESTAMPTZ; пусто → NULL.
func moneyReportsTimestamp(v string) (any, error) {
	if v == "" {
		return nil, nil
	}
	return parseMoneyReportsTimestampStrict(v, "timestamp")
}

// moneyReportsTimestampPtr — nullable-строка из API → TIMESTAMP/NULL.
func moneyReportsTimestampPtr(v *string) (any, error) {
	if v == nil || *v == "" {
		return nil, nil
	}
	return parseMoneyReportsTimestampStrict(*v, "timestamp")
}

// parseMoneyReportsTimestampStrict принимает RFC3339, "YYYY-MM-DD HH:MM:SS"
// (живой item-returns) и "YYYY-MM-DDTHH:MM:SS" (пример спеки).
func parseMoneyReportsTimestampStrict(v, field string) (time.Time, error) {
	layouts := []string{
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%s: не распознан формат времени %q", field, v)
}

// ============================================================================
// Counts — фактические totals таблиц домена.
// ============================================================================

// Counts читает count(*) всех durable-таблиц домена.
func (r *PgMoneyReportsRepo) Counts(ctx context.Context) (moneyreports.Counts, error) {
	var c moneyreports.Counts
	totals := []struct {
		table string
		dest  *int64
	}{
		{"analytical.paid_storage_daily", &c.PaidStorageDaily},
		{"acceptance_report_rows", &c.AcceptanceReportRows},
		{"warehouse_measurements", &c.WarehouseMeasurements},
		{"deductions", &c.Deductions},
		{"item_returns", &c.ItemReturns},
		{"tariff_box_snapshots", &c.TariffBoxSnapshots},
		{"tariff_pallet_snapshots", &c.TariffPalletSnapshots},
		{"tariff_return_snapshots", &c.TariffReturnSnapshots},
		{"account_balance_snapshots", &c.AccountBalanceSnapshots},
		{"money_report_tasks", &c.MoneyReportTasks},
	}
	for _, q := range totals {
		if err := r.pool.QueryRow(ctx, "SELECT count(*) FROM "+q.table).Scan(q.dest); err != nil {
			return moneyreports.Counts{}, fmt.Errorf("moneyreports counts %s: %w", q.table, err)
		}
	}
	return c, nil
}

// ============================================================================
// Dedup — вторая линия защиты (первая — пагинация/ключи API).
// ============================================================================

type deductionKey struct {
	dtBonus time.Time
	nmID    int64
	oldShk  int64
	newShk  int64
	sum     float64
}

// acceptanceKey — живой ключ acceptance_report_rows: даты нормализуются в
// time.Time, чтобы эквивалентные форматы ("2026-01-10" / RFC3339) считались
// одним ключом (как в UNIQUE-индексе по DATE).
type acceptanceKey struct {
	incomeID int64
	nmID     int64
	shkDate  time.Time
	giDate   time.Time
	total    float64
}

// dedupMoneyAcceptance схлопывает полные дубли по 5-полюсному ключу (оставляет
// последнюю строку: count/subjectName могут уточняться). Строки с разным total
// (+X/-X) — разные ключи и сохраняются обеими; отрицательные total не
// отбрасываются.
func dedupMoneyAcceptance(in []wb.AcceptanceReportRow) []wb.AcceptanceReportRow {
	out := make([]wb.AcceptanceReportRow, 0, len(in))
	index := make(map[acceptanceKey]int, len(in))
	for _, row := range in {
		shkDate, shkErr := parseMoneyReportsDateStrict(row.ShkCreateDate, "shkCreateDate")
		giDate, giErr := parseMoneyReportsDateStrict(row.GiCreateDate, "giCreateDate")
		if shkErr != nil || giErr != nil {
			// Невалидные даты не дедуплицируем: пусть упадёт на INSERT с
			// внятным сообщением.
			out = append(out, row)
			continue
		}
		key := acceptanceKey{
			incomeID: row.IncomeID, nmID: row.NmID,
			shkDate: shkDate, giDate: giDate, total: row.Total,
		}
		if idx, ok := index[key]; ok {
			out[idx] = row
			continue
		}
		index[key] = len(out)
		out = append(out, row)
	}
	return out
}

func dedupMoneyMeasurements(in []wb.WarehouseMeasurementRow) []wb.WarehouseMeasurementRow {
	seen := make(map[int64]bool, len(in))
	out := make([]wb.WarehouseMeasurementRow, 0, len(in))
	for _, row := range in {
		if seen[row.DimID] {
			continue
		}
		seen[row.DimID] = true
		out = append(out, row)
	}
	return out
}

func dedupMoneyDeductions(in []wb.DeductionRow) []wb.DeductionRow {
	seen := make(map[deductionKey]bool, len(in))
	out := make([]wb.DeductionRow, 0, len(in))
	for _, row := range in {
		dt, err := parseMoneyReportsTimestampStrict(row.DtBonus, "dtBonus")
		if err != nil {
			// Невалидную строку не дедуплицируем — пусть упадёт на INSERT с
			// внятным сообщением.
			out = append(out, row)
			continue
		}
		key := deductionKey{dtBonus: dt, nmID: row.NmID, oldShk: row.OldShkID, newShk: row.NewShkID, sum: row.BonusSumm}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, row)
	}
	return out
}

func dedupMoneyReturns(in []wb.ItemReturnRow) []wb.ItemReturnRow {
	seen := make(map[string]bool, len(in))
	out := make([]wb.ItemReturnRow, 0, len(in))
	for _, row := range in {
		if seen[row.Srid] {
			continue
		}
		seen[row.Srid] = true
		out = append(out, row)
	}
	return out
}
