package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/moneyreports"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ============================================================================
// Integration tests (real PostgreSQL) — только wb_data_test, под WB_TEST_PG.
//
//	WB_TEST_PG=1 PG_PWD=... go test ./pkg/storage/postgres/ -run 'TestPgMoneyReports' -v
//
// Setup: NewPool → VerifyDatabase(...,"wb_data_test") → DROP таблиц домена
// (каждый DDL отдельным Exec) → InitSchema. Teardown — тот же DROP.
// ============================================================================

var moneyReportsTables = []string{
	"analytical.paid_storage_daily",
	"paid_storage_staging",
	"money_report_tasks",
	"acceptance_report_rows",
	"warehouse_measurements",
	"deductions",
	"item_returns",
	"tariff_box_snapshots",
	"tariff_pallet_snapshots",
	"tariff_return_snapshots",
	"account_balance_snapshots",
}

func dropMoneyReportsTables(t *testing.T, pool *Pool) {
	t.Helper()
	ctx := context.Background()
	for _, table := range moneyReportsTables {
		if _, err := pool.DB().Exec(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			t.Errorf("drop %s: %v", table, err)
		}
	}
}

func newPgMoneyReportsTestRepo(t *testing.T) (*PgMoneyReportsRepo, *Pool) {
	t.Helper()
	if !pgEnabled() {
		t.Skipf("skipping PostgreSQL integration test: set WB_TEST_PG=1 (and PG_PWD) to run")
	}
	ctx := context.Background()

	dsn, err := config.V2StorageConfig{Backend: "postgres", PgDatabase: "wb_data_test"}.GetEffectiveDSN()
	if err != nil {
		t.Skipf("skipping: cannot build PG DSN (is PG_PWD set?): %v", err)
	}
	pool, err := NewPool(ctx, dsn)
	if err != nil {
		t.Skipf("skipping: cannot reach wb_data_test (%v) — is the PG test DB up?", err)
	}
	if err := VerifyDatabase(ctx, pool.DB(), "wb_data_test"); err != nil {
		pool.Close()
		t.Fatalf("VerifyDatabase: %v", err)
	}
	dropMoneyReportsTables(t, pool)
	repo := NewPgMoneyReportsRepo(pool.DB())
	if err := repo.InitSchema(ctx); err != nil {
		pool.Close()
		t.Fatalf("InitSchema: %v", err)
	}
	t.Cleanup(func() {
		dropMoneyReportsTables(t, pool)
		pool.Close()
	})
	return repo, pool
}

func countMoneyReportsRows(t *testing.T, ctx context.Context, pool *Pool, table string) int64 {
	t.Helper()
	var n int64
	if err := pool.DB().QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// TestPgMoneyReportsPaidStorageAggregation: staging → SUM-агрегат окна,
// replace идемпотентен, пустое окно — ошибка без удаления.
func TestPgMoneyReportsPaidStorageAggregation(t *testing.T) {
	repo, pool := newPgMoneyReportsTestRepo(t)
	ctx := context.Background()

	batch := []wb.PaidStorageRow{
		{
			Date: "2026-12-01", OriginalDate: "2026-12-01", NmID: 1502857195,
			ChrtID: 2267295950, GiID: 41355954, CalcType: "короба: товары свыше базы",
			TariffFixDate: "2026-09-15", WarehousePrice: 10, BarcodesCount: 1,
		},
		{
			Date: "2026-12-01", OriginalDate: "2026-12-01", NmID: 1502857195,
			ChrtID: 2267295950, GiID: 41355954, CalcType: "короба: товары свыше базы",
			TariffFixDate: "2026-09-15", WarehousePrice: 5, BarcodesCount: 2,
		},
		{
			Date: "2026-12-01", OriginalDate: "2026-12-01", NmID: 1502857195,
			ChrtID: 2267295950, GiID: 41355954, CalcType: "скидка по спецусловиям",
			TariffFixDate: "2026-09-15", WarehousePrice: -4, BarcodesCount: 0,
		},
		{
			// Вне окна замены — останется в staging.
			Date: "2026-12-02", OriginalDate: "2026-12-02", NmID: 42,
			ChrtID: 43, GiID: 44, CalcType: "короба: товары ниже базы",
			TariffFixDate: "", WarehousePrice: 1, BarcodesCount: 1,
		},
	}
	if n, err := repo.SavePaidStorageBatch(ctx, batch); err != nil || n != 4 {
		t.Fatalf("SavePaidStorageBatch = %d/%v", n, err)
	}

	// W4: строка 2026-12-02 вне окна 12-01 — агрегат окна обязан отказать,
	// durable не трогается.
	if _, err := repo.ReplacePaidStorageWindow(ctx, "2026-12-01", "2026-12-01"); err == nil {
		t.Fatalf("staging с строкой вне окна: want error (W4)")
	}
	if got := countMoneyReportsRows(t, ctx, pool, "analytical.paid_storage_daily"); got != 0 {
		t.Fatalf("paid_storage_daily после W4-ошибки = %d, want 0", got)
	}

	// Чистый старт окна: только строки окна.
	if err := repo.TruncatePaidStorageStaging(ctx); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	if n, err := repo.SavePaidStorageBatch(ctx, batch[:3]); err != nil || n != 3 {
		t.Fatalf("SavePaidStorageBatch window rows = %d/%v", n, err)
	}
	n, err := repo.ReplacePaidStorageWindow(ctx, "2026-12-01", "2026-12-01")
	if err != nil {
		t.Fatalf("ReplacePaidStorageWindow: %v", err)
	}
	if n != 2 {
		t.Fatalf("aggregates = %d, want 2 (свыше базы SUM + скидка)", n)
	}

	var barcodes, rows int64
	var priceSum float64
	if err := pool.DB().QueryRow(ctx, `
		SELECT warehouse_price_sum, barcodes_count_sum, rows_count
		FROM analytical.paid_storage_daily
		WHERE date = $1 AND nm_id = $2 AND calc_type = $3`,
		"2026-12-01", int64(1502857195), "короба: товары свыше базы").
		Scan(&priceSum, &barcodes, &rows); err != nil {
		t.Fatalf("scan aggregate: %v", err)
	}
	if !floatEqPg(priceSum, 15) || barcodes != 3 || rows != 2 {
		t.Fatalf("aggregate = %v/%d/%d, want 15/3/2", priceSum, barcodes, rows)
	}

	if got := countMoneyReportsRows(t, ctx, pool, "analytical.paid_storage_daily"); got != 2 {
		t.Fatalf("paid_storage_daily rows = %d, want 2", got)
	}

	// Повторное сохранение того же окна + replace не плодит дубли.
	if _, err := repo.SavePaidStorageBatch(ctx, batch[:3]); err != nil {
		t.Fatalf("second batch: %v", err)
	}
	if _, err := repo.ReplacePaidStorageWindow(ctx, "2026-12-01", "2026-12-01"); err != nil {
		t.Fatalf("second replace: %v", err)
	}
	if got := countMoneyReportsRows(t, ctx, pool, "analytical.paid_storage_daily"); got != 2 {
		t.Fatalf("paid_storage_daily after second replace = %d, want 2", got)
	}

	// Пустое окно — ошибка, данные целы.
	if _, err := repo.ReplacePaidStorageWindow(ctx, "2026-12-03", "2026-12-03"); err == nil {
		t.Fatalf("empty window: want error")
	}
	if got := countMoneyReportsRows(t, ctx, pool, "analytical.paid_storage_daily"); got != 2 {
		t.Fatalf("paid_storage_daily after empty = %d, want 2", got)
	}

	// Truncate очищает staging (безопасный старт прогона).
	if err := repo.TruncatePaidStorageStaging(ctx); err != nil {
		t.Fatalf("TruncatePaidStorageStaging: %v", err)
	}
	if got := countMoneyReportsRows(t, ctx, pool, "paid_storage_staging"); got != 0 {
		t.Fatalf("staging rows = %d, want 0", got)
	}
}

// TestPgMoneyReportsAcceptanceDedup — unit: ключ acceptance включает total.
// Пара +X/-X при одинаковых 4 полях сохраняется обеими строками; полный дубль
// (все 5 полей) схлопывается с уточнением count (последняя строка).
func TestPgMoneyReportsAcceptanceDedup(t *testing.T) {
	rows := []wb.AcceptanceReportRow{
		{Count: 40, GiCreateDate: "2026-01-05", IncomeID: 11834106, NmID: 123456789,
			ShkCreateDate: "2026-01-10", SubjectName: "Добавки пищевые", Total: 873.04},
		{Count: -40, GiCreateDate: "2026-01-05", IncomeID: 11834106, NmID: 123456789,
			ShkCreateDate: "2026-01-10", SubjectName: "Добавки пищевые", Total: -873.04},
		{Count: 41, GiCreateDate: "2026-01-05", IncomeID: 11834106, NmID: 123456789,
			ShkCreateDate: "2026-01-10", SubjectName: "Добавки пищевые", Total: 873.04},
		{Count: 5, GiCreateDate: "2026-01-06", IncomeID: 11834106, NmID: 123456789,
			ShkCreateDate: "2026-01-10", SubjectName: "Добавки пищевые", Total: 873.04},
	}

	out := dedupMoneyAcceptance(rows)
	if len(out) != 3 {
		t.Fatalf("dedup rows = %d, want 3 (пара ± + строка с другой gi-датой)", len(out))
	}
	if !floatEqPg(out[0].Total, 873.04) || out[0].Count != 41 {
		t.Fatalf("row0 = total %v count %d, want 873.04/41 (полный дубль upsert)", out[0].Total, out[0].Count)
	}
	if !floatEqPg(out[1].Total, -873.04) || out[1].Count != -40 {
		t.Fatalf("row1 = total %v count %d, want -873.04/-40 (отрицательный total сохранён)", out[1].Total, out[1].Count)
	}
	if !floatEqPg(out[2].Total, 873.04) || out[2].GiCreateDate != "2026-01-06" {
		t.Fatalf("row2 = %+v, want отдельный ключ по giCreateDate", out[2])
	}
}

// TestPgMoneyReportsAcceptanceUniqueKey — integration: UNIQUE по 5 полям,
// пары ± обе в БД, полный дубль — upsert (в т.ч. через границу окон), повтор
// replace идемпотентен.
func TestPgMoneyReportsAcceptanceUniqueKey(t *testing.T) {
	repo, pool := newPgMoneyReportsTestRepo(t)
	ctx := context.Background()

	positive := wb.AcceptanceReportRow{
		Count: 40, GiCreateDate: "2025-01-05", IncomeID: 11834106, NmID: 123456789,
		ShkCreateDate: "2025-01-10", SubjectName: "Добавки пищевые", Total: 873.04,
	}
	negative := wb.AcceptanceReportRow{
		Count: -40, GiCreateDate: "2025-01-05", IncomeID: 11834106, NmID: 123456789,
		ShkCreateDate: "2025-01-10", SubjectName: "Добавки пищевые", Total: -873.04,
	}

	if n, err := repo.ReplaceAcceptanceReportRows(ctx, "2025-01-01", "2025-01-31",
		[]wb.AcceptanceReportRow{positive}); err != nil || n != 1 {
		t.Fatalf("first replace = %d/%v", n, err)
	}

	// Второе окно перекрывает первое: полный дубль (5 полей) должен обновиться
	// через ON CONFLICT, а не создать вторую строку; пара −X вставляется.
	dup := positive
	dup.Count = 41
	if n, err := repo.ReplaceAcceptanceReportRows(ctx, "2025-01-02", "2025-02-01",
		[]wb.AcceptanceReportRow{dup, negative}); err != nil || n != 2 {
		t.Fatalf("second replace = %d/%v", n, err)
	}
	if got := countMoneyReportsRows(t, ctx, pool, "acceptance_report_rows"); got != 2 {
		t.Fatalf("acceptance rows = %d, want 2 (+X/-X; полный дубль upsert)", got)
	}

	var pos, neg int64
	var posCount int
	if err := pool.DB().QueryRow(ctx, `
		SELECT
		    count(*) FILTER (WHERE total > 0),
		    count(*) FILTER (WHERE total < 0),
		    max(items_count) FILTER (WHERE total > 0)
		FROM acceptance_report_rows`).Scan(&pos, &neg, &posCount); err != nil {
		t.Fatalf("scan acceptance pair: %v", err)
	}
	if pos != 1 || neg != 1 || posCount != 41 {
		t.Fatalf("pair = pos %d neg %d posCount %d, want 1/1/41 (upsert)", pos, neg, posCount)
	}

	// Повтор того же окна — replace идемпотентен.
	if n, err := repo.ReplaceAcceptanceReportRows(ctx, "2025-01-02", "2025-02-01",
		[]wb.AcceptanceReportRow{dup, negative}); err != nil || n != 2 {
		t.Fatalf("repeat replace = %d/%v", n, err)
	}
	if got := countMoneyReportsRows(t, ctx, pool, "acceptance_report_rows"); got != 2 {
		t.Fatalf("acceptance rows after repeat = %d, want 2", got)
	}
}

// TestPgMoneyReportsSnapshotsAndTables: тарифные снапшоты (raw+numeric,
// is_baseline), upsert measurements/deductions/returns, replace приёмки,
// баланс, журнал заданий и Counts.
func TestPgMoneyReportsSnapshotsAndTables(t *testing.T) {
	repo, pool := newPgMoneyReportsTestRepo(t)
	ctx := context.Background()

	// --- Тарифы box: replace на дату + raw/numeric.
	box := moneyreports.TariffBoxSnapshot{
		Currency: "RUB", DtTillMax: "2026-12-19",
		Warehouses: []wb.TariffBoxWarehouse{{
			WarehouseName: "Склад ПФЦ РФ", GeoName: "Россия",
			BoxDeliveryBase: mustRatePg("78,2"),
			BoxStorageBase:  mustRatePg("-"),
		}},
	}
	if n, err := repo.ReplaceTariffsBox(ctx, "2026-12-12", box); err != nil || n != 1 {
		t.Fatalf("ReplaceTariffsBox = %d/%v", n, err)
	}
	var raw string
	var numeric *float64
	if err := pool.DB().QueryRow(ctx, `
		SELECT box_delivery_base_raw, box_delivery_base
		FROM tariff_box_snapshots WHERE snapshot_date = $1 AND warehouse_name = $2`,
		"2026-12-12", "Склад ПФЦ РФ").Scan(&raw, &numeric); err != nil {
		t.Fatalf("scan box tariff: %v", err)
	}
	if raw != "78,2" || numeric == nil || !floatEqPg(*numeric, 78.2) {
		t.Fatalf("box raw/numeric = %q/%v, want 78,2/78.2", raw, numeric)
	}
	if n, err := repo.ReplaceTariffsBox(ctx, "2026-12-12", box); err != nil || n != 1 {
		t.Fatalf("ReplaceTariffsBox repeat = %d/%v", n, err)
	}
	if got := countMoneyReportsRows(t, ctx, pool, "tariff_box_snapshots"); got != 1 {
		t.Fatalf("box snapshot rows = %d, want 1 (replace)", got)
	}
	// Пустой снапшот — ошибка без удаления.
	if _, err := repo.ReplaceTariffsBox(ctx, "2026-12-12", moneyreports.TariffBoxSnapshot{}); err == nil {
		t.Fatalf("empty box snapshot: want error")
	}
	if got := countMoneyReportsRows(t, ctx, pool, "tariff_box_snapshots"); got != 1 {
		t.Fatalf("box snapshot rows after empty = %d, want 1", got)
	}

	// --- Return: «Базовые тарифы» → is_baseline=true.
	ret := moneyreports.TariffReturnSnapshot{
		Currency: "RUB",
		Warehouses: []wb.TariffReturnWarehouse{
			{WarehouseName: "Склад WB РФ ДФО СГТ", DeliveryDumpKgtOfficeBase: mustRatePg("1 046")},
			{WarehouseName: "Базовые тарифы", DeliveryDumpKgtOfficeBase: mustRatePg("1 046")},
		},
	}
	if n, err := repo.ReplaceTariffsReturn(ctx, "2026-12-12", ret); err != nil || n != 2 {
		t.Fatalf("ReplaceTariffsReturn = %d/%v", n, err)
	}
	var baseline bool
	var dumpBase *float64
	if err := pool.DB().QueryRow(ctx, `
		SELECT is_baseline, delivery_dump_kgt_office_base
		FROM tariff_return_snapshots WHERE snapshot_date = $1 AND warehouse_name = $2`,
		"2026-12-12", "Базовые тарифы").Scan(&baseline, &dumpBase); err != nil {
		t.Fatalf("scan return tariff: %v", err)
	}
	if !baseline || dumpBase == nil || !floatEqPg(*dumpBase, 1046) {
		t.Fatalf("baseline = %v/%v, want true/1046", baseline, dumpBase)
	}

	// --- Приёмка: replace окна идемпотентен, строки с одинаковым кандидатом
	// (неуникальность) не теряются — суррогатный PK.
	acceptance := []wb.AcceptanceReportRow{
		{Count: 40, GiCreateDate: "2026-11-04", IncomeID: 11834106, NmID: 123456789,
			ShkCreateDate: "2026-11-14", SubjectName: "Добавки пищевые", Total: 873.04},
		{Count: 7, GiCreateDate: "2026-11-04", IncomeID: 11834106, NmID: 123456789,
			ShkCreateDate: "2026-11-14", SubjectName: "Добавки пищевые", Total: 100},
	}
	if n, err := repo.ReplaceAcceptanceReportRows(ctx, "2026-11-01", "2026-11-30", acceptance); err != nil || n != 2 {
		t.Fatalf("ReplaceAcceptanceReportRows = %d/%v", n, err)
	}
	if n, err := repo.ReplaceAcceptanceReportRows(ctx, "2026-11-01", "2026-11-30", acceptance[:1]); err != nil || n != 1 {
		t.Fatalf("ReplaceAcceptanceReportRows repeat = %d/%v", n, err)
	}
	if got := countMoneyReportsRows(t, ctx, pool, "acceptance_report_rows"); got != 1 {
		t.Fatalf("acceptance rows = %d, want 1 (replace окна)", got)
	}
	if _, err := repo.ReplaceAcceptanceReportRows(ctx, "2026-11-01", "2026-11-30", nil); err == nil {
		t.Fatalf("empty acceptance: want error")
	}

	// --- Measurements: upsert по dim_id.
	measure := []wb.WarehouseMeasurementRow{
		{NmID: 200289474, SubjectName: "Куртки", DimID: 37436150, Volume: 24.924,
			Width: 67, Length: 31, Height: 12, PhotoURLs: []string{"https://example.invalid/a.jpg"},
			Dt: "2024-03-23T10:30:52Z"},
	}
	if n, err := repo.SaveWarehouseMeasurements(ctx, measure); err != nil || n != 1 {
		t.Fatalf("SaveWarehouseMeasurements = %d/%v", n, err)
	}
	measure[0].Volume = 25.5
	if n, err := repo.SaveWarehouseMeasurements(ctx, measure); err != nil || n != 1 {
		t.Fatalf("SaveWarehouseMeasurements upsert = %d/%v", n, err)
	}
	var volume float64
	if err := pool.DB().QueryRow(ctx,
		`SELECT volume FROM warehouse_measurements WHERE dim_id = $1`, int64(37436150)).Scan(&volume); err != nil {
		t.Fatalf("scan measurement: %v", err)
	}
	if !floatEqPg(volume, 25.5) {
		t.Fatalf("volume = %v, want 25.5 (upsert)", volume)
	}

	// --- Deductions: уникальный ключ-кандидат.
	deduct := []wb.DeductionRow{
		{DtBonus: "2026-01-01T00:00:00Z", NmID: 173257104, OldShkID: 40805496036,
			NewShkID: 47135551431, BonusSumm: 1903, BonusType: "Неверное вложение FBW",
			PhotoURLs: []string{"https://example.invalid/b.jpg"}},
		{DtBonus: "2026-01-01T00:00:00Z", NmID: 173257104, OldShkID: 40805496036,
			NewShkID: 47135551431, BonusSumm: 1903, BonusType: "Подмена FBW"},
	}
	if n, err := repo.SaveDeductions(ctx, deduct); err != nil || n != 1 {
		t.Fatalf("SaveDeductions (dedup) = %d/%v", n, err)
	}
	if got := countMoneyReportsRows(t, ctx, pool, "deductions"); got != 1 {
		t.Fatalf("deductions rows = %d, want 1", got)
	}

	// --- Returns: upsert по srid, формат даты с пробелом.
	completed := "2026-01-05 09:57:09"
	returns := []wb.ItemReturnRow{
		{Srid: "06d81e413530403f8ee9ed8eb51c9999", NmID: 166752645, ShkID: 12183566870,
			OrderDt: "2024-01-02", CompletedDt: &completed, ReturnStatus: "Выдано"},
	}
	if n, err := repo.SaveItemReturns(ctx, returns); err != nil || n != 1 {
		t.Fatalf("SaveItemReturns = %d/%v", n, err)
	}
	returns[0].ReturnStatus = "Неподбор"
	if n, err := repo.SaveItemReturns(ctx, returns); err != nil || n != 1 {
		t.Fatalf("SaveItemReturns upsert = %d/%v", n, err)
	}
	var returnStatus string
	var completedAt *time.Time
	if err := pool.DB().QueryRow(ctx,
		`SELECT return_status, completed_dt FROM item_returns WHERE srid = $1`,
		"06d81e413530403f8ee9ed8eb51c9999").Scan(&returnStatus, &completedAt); err != nil {
		t.Fatalf("scan return: %v", err)
	}
	if returnStatus != "Неподбор" || completedAt == nil {
		t.Fatalf("return = %q/%v", returnStatus, completedAt)
	}

	// --- Баланс: два снапшота.
	ts1 := time.Now().UTC().Truncate(time.Second)
	if n, err := repo.SaveAccountBalance(ctx, moneyreports.BalanceSnapshot{
		SnapshotTS: ts1, Currency: "RUB", Current: 306123456.7, ForWithdraw: 0,
	}); err != nil || n != 1 {
		t.Fatalf("SaveAccountBalance = %d/%v", n, err)
	}
	if n, err := repo.SaveAccountBalance(ctx, moneyreports.BalanceSnapshot{
		SnapshotTS: ts1.Add(time.Minute), Currency: "RUB", Current: 100, ForWithdraw: 50,
	}); err != nil || n != 1 {
		t.Fatalf("SaveAccountBalance second = %d/%v", n, err)
	}
	if got := countMoneyReportsRows(t, ctx, pool, "account_balance_snapshots"); got != 2 {
		t.Fatalf("balance snapshots = %d, want 2", got)
	}

	// --- Журнал заданий: upsert, downloaded_at при done.
	if err := repo.SaveTask(ctx, moneyreports.TaskRecord{
		TaskID: "task-1", ReportType: "storage", DateFrom: "2026-12-01", DateTo: "2026-12-08",
		Status: wb.WrStatusNew,
	}); err != nil {
		t.Fatalf("SaveTask new: %v", err)
	}
	if err := repo.SaveTask(ctx, moneyreports.TaskRecord{
		TaskID: "task-1", ReportType: "storage", DateFrom: "2026-12-01", DateTo: "2026-12-08",
		Status: wb.WrStatusDone, RowsLoaded: 100,
	}); err != nil {
		t.Fatalf("SaveTask done: %v", err)
	}
	var taskStatus string
	var rowsLoaded int64
	var downloadedAt *time.Time
	if err := pool.DB().QueryRow(ctx,
		`SELECT status, rows_loaded, downloaded_at FROM money_report_tasks WHERE task_id = $1`,
		"task-1").Scan(&taskStatus, &rowsLoaded, &downloadedAt); err != nil {
		t.Fatalf("scan task: %v", err)
	}
	if taskStatus != wb.WrStatusDone || rowsLoaded != 100 || downloadedAt == nil {
		t.Fatalf("task = %q/%d/%v, want done/100/set", taskStatus, rowsLoaded, downloadedAt)
	}

	counts, err := repo.Counts(ctx)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if counts.PaidStorageDaily != 0 || counts.AcceptanceReportRows != 1 ||
		counts.WarehouseMeasurements != 1 || counts.Deductions != 1 ||
		counts.ItemReturns != 1 || counts.TariffBoxSnapshots != 1 ||
		counts.TariffReturnSnapshots != 2 || counts.AccountBalanceSnapshots != 2 ||
		counts.MoneyReportTasks != 1 {
		t.Fatalf("counts = %+v", counts)
	}
}

// mustRatePg собирает wb.RateValue из строки (nil для "-"/"").
func mustRatePg(raw string) wb.RateValue {
	var v wb.RateValue
	_ = v.UnmarshalJSON([]byte(`"` + raw + `"`))
	return v
}

// TestPgMoneyReportsPalletSnapshot — W6: интеграционный тест pallet
// (raw+numeric, метаданные снапшота, replace).
func TestPgMoneyReportsPalletSnapshot(t *testing.T) {
	repo, pool := newPgMoneyReportsTestRepo(t)
	ctx := context.Background()

	snap := moneyreports.TariffPalletSnapshot{
		Currency: "RUB", DtNextPallet: "", DtTillMax: "2026-12-19",
		Warehouses: []wb.TariffPalletWarehouse{{
			WarehouseName:            "Атакент",
			PalletDeliveryExpr:       mustRatePg("70"),
			PalletDeliveryValueBase:  mustRatePg("32,2"),
			PalletDeliveryValueLiter: mustRatePg("9,8"),
			PalletStorageExpr:        mustRatePg("55"),
			PalletStorageValueExpr:   mustRatePg("12.65"),
		}},
	}
	if n, err := repo.ReplaceTariffsPallet(ctx, "2026-12-12", snap); err != nil || n != 1 {
		t.Fatalf("ReplaceTariffsPallet = %d/%v", n, err)
	}
	var raw string
	var numeric *float64
	var dtTill *time.Time
	if err := pool.DB().QueryRow(ctx, `
		SELECT pallet_storage_value_expr_raw, pallet_storage_value_expr, dt_till_max
		FROM tariff_pallet_snapshots
		WHERE snapshot_date = $1 AND warehouse_name = $2`,
		"2026-12-12", "Атакент").Scan(&raw, &numeric, &dtTill); err != nil {
		t.Fatalf("scan pallet: %v", err)
	}
	if raw != "12.65" || numeric == nil || !floatEqPg(*numeric, 12.65) {
		t.Fatalf("pallet raw/numeric = %q/%v, want 12.65/12.65", raw, numeric)
	}
	if dtTill == nil || dtTill.Format("2006-01-02") != "2026-12-19" {
		t.Fatalf("dt_till_max = %v, want 2026-12-19", dtTill)
	}
	if _, err := repo.ReplaceTariffsPallet(ctx, "2026-12-12", moneyreports.TariffPalletSnapshot{}); err == nil {
		t.Fatalf("empty pallet: want error")
	}
	if got := countMoneyReportsRows(t, ctx, pool, "tariff_pallet_snapshots"); got != 1 {
		t.Fatalf("pallet rows after empty = %d, want 1", got)
	}
}

// TestPgMoneyReportsWatermarks — M2: max-функции пустой/непустой таблицы.
func TestPgMoneyReportsWatermarks(t *testing.T) {
	repo, pool := newPgMoneyReportsTestRepo(t)
	ctx := context.Background()

	if _, ok, err := repo.MaxMeasurementDt(ctx); err != nil || ok {
		t.Fatalf("empty measurements max = ok %v err %v, want false/nil", ok, err)
	}
	if _, ok, err := repo.MaxDeductionDt(ctx); err != nil || ok {
		t.Fatalf("empty deductions max = ok %v err %v, want false/nil", ok, err)
	}

	if _, err := repo.SaveWarehouseMeasurements(ctx, []wb.WarehouseMeasurementRow{
		{DimID: 1, NmID: 10, Width: 28.5, Length: 30.25, Height: 12.75, Dt: "2024-03-23T10:30:52Z"},
		{DimID: 2, NmID: 10, Dt: "2024-03-25T08:00:00Z"},
	}); err != nil {
		t.Fatalf("SaveWarehouseMeasurements: %v", err)
	}
	if v, ok, err := repo.MaxMeasurementDt(ctx); err != nil || !ok || v != "2024-03-25T08:00:00Z" {
		t.Fatalf("measurements max = %q/%v/%v, want 2024-03-25T08:00:00Z/true/nil", v, ok, err)
	}
	var width, length, height float64
	if err := pool.DB().QueryRow(ctx,
		`SELECT width, length, height FROM warehouse_measurements WHERE dim_id = $1`,
		int64(1)).Scan(&width, &length, &height); err != nil {
		t.Fatalf("scan fractional dims: %v", err)
	}
	if !floatEqPg(width, 28.5) || !floatEqPg(length, 30.25) || !floatEqPg(height, 12.75) {
		t.Fatalf("fractional dims = %v/%v/%v, want 28.5/30.25/12.75", width, length, height)
	}

	if _, err := repo.SaveDeductions(ctx, []wb.DeductionRow{
		{DtBonus: "2026-01-01T00:00:00Z", NmID: 10, OldShkID: 1, NewShkID: 2, BonusSumm: 5},
		{DtBonus: "2026-02-01T00:00:00Z", NmID: 11, OldShkID: 3, NewShkID: 4, BonusSumm: 6},
	}); err != nil {
		t.Fatalf("SaveDeductions: %v", err)
	}
	if v, ok, err := repo.MaxDeductionDt(ctx); err != nil || !ok || v != "2026-02-01T00:00:00Z" {
		t.Fatalf("deductions max = %q/%v/%v, want 2026-02-01T00:00:00Z/true/nil", v, ok, err)
	}
}

// TestPgMoneyReportsDownloadedWindowAndError — W1/M3: downloaded_at только у
// успешного done; HasDownloadedWindow учитывает 24-часовое окно.
func TestPgMoneyReportsDownloadedWindowAndError(t *testing.T) {
	repo, pool := newPgMoneyReportsTestRepo(t)
	ctx := context.Background()

	if err := repo.SaveTask(ctx, moneyreports.TaskRecord{
		TaskID: "ok-task", ReportType: "storage", DateFrom: "2026-12-01", DateTo: "2026-12-08",
		Status: wb.WrStatusDone,
	}); err != nil {
		t.Fatalf("SaveTask ok: %v", err)
	}
	if err := repo.SaveTask(ctx, moneyreports.TaskRecord{
		TaskID: "err-task", ReportType: "storage", DateFrom: "2026-11-01", DateTo: "2026-11-08",
		Status: "error", Error: "download failed",
	}); err != nil {
		t.Fatalf("SaveTask err: %v", err)
	}

	ok, err := repo.HasDownloadedWindow(ctx, "storage", "2026-12-01", "2026-12-08", time.Now().Add(-time.Hour))
	if err != nil || !ok {
		t.Fatalf("HasDownloadedWindow recent = %v/%v, want true/nil", ok, err)
	}
	if ok, err := repo.HasDownloadedWindow(ctx, "storage", "2026-12-01", "2026-12-08", time.Now().Add(time.Hour)); err != nil || ok {
		t.Fatalf("HasDownloadedWindow future = %v/%v, want false/nil", ok, err)
	}
	if ok, err := repo.HasDownloadedWindow(ctx, "storage", "2026-11-01", "2026-11-08", time.Now().Add(-time.Hour)); err != nil || ok {
		t.Fatalf("HasDownloadedWindow error-task = %v/%v, want false/nil", ok, err)
	}

	var errDownloaded *time.Time
	if err := pool.DB().QueryRow(ctx,
		`SELECT downloaded_at FROM money_report_tasks WHERE task_id = $1`, "err-task").Scan(&errDownloaded); err != nil {
		t.Fatalf("scan err task: %v", err)
	}
	if errDownloaded != nil {
		t.Fatalf("err-task downloaded_at = %v, want NULL (M3)", errDownloaded)
	}
}

// TestPgMoneyReportsRunLock — W7: второй run-lock не берётся, после release —
// снова берётся.
func TestPgMoneyReportsRunLock(t *testing.T) {
	repo, _ := newPgMoneyReportsTestRepo(t)
	ctx := context.Background()

	release, err := repo.AcquireRunLock(ctx)
	if err != nil {
		t.Fatalf("first AcquireRunLock: %v", err)
	}
	if _, err := repo.AcquireRunLock(ctx); err == nil {
		t.Fatalf("second AcquireRunLock: want error «уже идёт прогон»")
	}
	release()
	release() // идемпотентный

	release2, err := repo.AcquireRunLock(ctx)
	if err != nil {
		t.Fatalf("AcquireRunLock after release: %v", err)
	}
	release2()
}

// TestPgMoneyReportsMeasurementsMigration — идемпотентная миграция уже
// созданной таблицы: INTEGER width/length/height → DOUBLE PRECISION, повторный
// InitSchema безопасен; дробные значения round-trip.
func TestPgMoneyReportsMeasurementsMigration(t *testing.T) {
	repo, pool := newPgMoneyReportsTestRepo(t)
	ctx := context.Background()

	// Симулируем старую прод-схему (INTEGER) на пустой таблице.
	for _, col := range []string{"width", "length", "height"} {
		if _, err := pool.DB().Exec(ctx, "ALTER TABLE warehouse_measurements ALTER COLUMN "+col+" TYPE INTEGER USING "+col+"::integer"); err != nil {
			t.Fatalf("simulate old schema %s: %v", col, err)
		}
	}
	// Повторный InitSchema — миграция обратно на DOUBLE PRECISION.
	if err := repo.InitSchema(ctx); err != nil {
		t.Fatalf("InitSchema migration: %v", err)
	}
	// Идемпотентность: второй прогон тоже ок.
	if err := repo.InitSchema(ctx); err != nil {
		t.Fatalf("InitSchema second run: %v", err)
	}

	if _, err := repo.SaveWarehouseMeasurements(ctx, []wb.WarehouseMeasurementRow{
		{DimID: 99, NmID: 10, Width: 28.5, Length: 30.25, Height: 12.75, Dt: "2024-03-23T10:30:52Z"},
	}); err != nil {
		t.Fatalf("SaveWarehouseMeasurements after migration: %v", err)
	}

	var dataType string
	if err := pool.DB().QueryRow(ctx, `
		SELECT data_type FROM information_schema.columns
		WHERE table_name = 'warehouse_measurements' AND column_name = 'width'`).Scan(&dataType); err != nil {
		t.Fatalf("scan column type: %v", err)
	}
	if dataType != "double precision" {
		t.Fatalf("width type = %q, want double precision", dataType)
	}
	var width float64
	if err := pool.DB().QueryRow(ctx,
		`SELECT width FROM warehouse_measurements WHERE dim_id = $1`, int64(99)).Scan(&width); err != nil {
		t.Fatalf("scan migrated width: %v", err)
	}
	if !floatEqPg(width, 28.5) {
		t.Fatalf("width = %v, want 28.5", width)
	}
}
