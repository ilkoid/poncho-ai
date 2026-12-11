package postgres

import (
	"context"
	"testing"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/finreports"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ============================================================================
// Integration tests (real PostgreSQL) — только wb_data_test, под WB_TEST_PG.
//
//	WB_TEST_PG=1 PG_PWD=... go test ./pkg/storage/postgres/ -run 'TestPgFinReports' -v
//
// Setup: NewPool → VerifyDatabase(...,"wb_data_test") → DROP пяти таблиц
// (каждый DDL отдельным Exec) → InitSchema. Teardown — тот же DROP.
// ============================================================================

var finReportsTables = []string{
	"sales_report_rows",
	"sales_report_headers",
	"acquiring_report_rows",
	"acquiring_report_headers",
	"commission_tariffs",
}

func dropFinReportsTables(t *testing.T, pool *Pool) {
	t.Helper()
	ctx := context.Background()
	for _, table := range finReportsTables {
		if _, err := pool.DB().Exec(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			t.Errorf("drop %s: %v", table, err)
		}
	}
}

func newPgFinReportsTestRepo(t *testing.T) (*PgFinReportsRepo, *Pool) {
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
	dropFinReportsTables(t, pool)
	repo := NewPgFinReportsRepo(pool.DB())
	if err := repo.InitSchema(ctx); err != nil {
		pool.Close()
		t.Fatalf("InitSchema: %v", err)
	}
	t.Cleanup(func() {
		dropFinReportsTables(t, pool)
		pool.Close()
	})
	return repo, pool
}

func countFinReportsRows(t *testing.T, ctx context.Context, pool *Pool, table string) int64 {
	t.Helper()
	var n int64
	if err := pool.DB().QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// TestPgFinReportsHeadersAndRows: upsert шапок/строк, повторный прогон
// перезаписывает значения, пустой набор — no-op.
func TestPgFinReportsHeadersAndRows(t *testing.T) {
	repo, pool := newPgFinReportsTestRepo(t)
	ctx := context.Background()

	headers := []finreports.SalesReportHeader{
		{
			ReportID: 79920261201, SellerFinanceName: "ООО Ромашка",
			DateFrom: "2026-12-01", DateTo: "2026-12-01", CreateDate: "2026-12-02",
			Currency: "RUB", ReportType: 1, RetailAmountSum: 24324883.21,
			ForPaySum: 17945984.88, PenaltySum: 33108.4, BankPaymentSum: 14103452.46,
			PaymentSchedule: "0",
		},
		{
			ReportID: 799202612011, SellerFinanceName: "ООО Ромашка",
			DateFrom: "2026-12-01", DateTo: "2026-12-01", CreateDate: "2026-12-02",
			Currency: "RUB", ReportType: 2, RetailAmountSum: 568789.60, ForPaySum: 421224,
		},
	}
	n, err := repo.SaveSalesReportHeaders(ctx, headers)
	if err != nil {
		t.Fatalf("SaveSalesReportHeaders: %v", err)
	}
	if n != 2 || countFinReportsRows(t, ctx, pool, "sales_report_headers") != 2 {
		t.Fatalf("headers saved=%d table=%d, want 2/2", n, countFinReportsRows(t, ctx, pool, "sales_report_headers"))
	}

	var (
		dateFrom string
		retail   float64
		sched    string
	)
	if err := pool.DB().QueryRow(ctx,
		`SELECT date_from::text, retail_amount_sum, payment_schedule
		   FROM sales_report_headers WHERE report_id = $1`, int64(79920261201)).
		Scan(&dateFrom, &retail, &sched); err != nil {
		t.Fatalf("scan header: %v", err)
	}
	if dateFrom != "2026-12-01" || !floatEqPg(retail, 24324883.21) || sched != "0" {
		t.Fatalf("header = %s/%v/%s", dateFrom, retail, sched)
	}

	// Ретро-изменение: тот же report_id, увеличенный штраф — строка одна.
	headers[0].PenaltySum = 99999.99
	if _, err := repo.SaveSalesReportHeaders(ctx, headers[:1]); err != nil {
		t.Fatalf("SaveSalesReportHeaders upsert: %v", err)
	}
	if got := countFinReportsRows(t, ctx, pool, "sales_report_headers"); got != 2 {
		t.Fatalf("headers after upsert = %d, want 2", got)
	}
	var penalty float64
	if err := pool.DB().QueryRow(ctx,
		`SELECT penalty_sum FROM sales_report_headers WHERE report_id = $1`, int64(79920261201)).Scan(&penalty); err != nil {
		t.Fatalf("scan penalty: %v", err)
	}
	if !floatEqPg(penalty, 99999.99) {
		t.Fatalf("penalty = %v, want 99999.99", penalty)
	}

	rows := []wb.RealizationReportRow{
		{
			RrdID: 3139285453476, RealizationReportID: 79920261201, DocTypeName: "Продажа",
			SupplierArticle: "32232302", SubjectName: "Мини-печи", NmID: 95619686,
			BrandName: "Ромашка", TechSize: "0", Barcode: "2000000000001", Quantity: 1,
			DeliveryMethod: "FBW", OfficeName: "Коледино", PPVzForPay: 6084.06,
			RetailPrice: 10814, RetailAmount: 10814, CommissionPercent: 41.6,
			OrderDT: "2026-11-30T00:00:00Z", SaleDT: "2026-12-01T00:00:00Z",
			RRDT: "2026-12-01", SupplierOperName: "Продажа", ShkID: 1239159661,
			Srid: "D0.r3f", IsLegalEntity: false, DeliveryAmount: 1,
			PaymentProcessing: "Комиссия за организацию платежа с НДС", Country: "Россия",
			Title: "ДС тарелка", OrderID: 2816993144,
		},
		{
			RrdID: 3139285453477, RealizationReportID: 79920261201, DocTypeName: "Возврат",
			NmID: 95619686, Quantity: 1, PPVzForPay: -1000, ReturnAmount: 1,
			SaleDT: "2026-12-01T00:00:00Z",
		},
	}
	n, err = repo.SaveSalesReportRows(ctx, rows)
	if err != nil {
		t.Fatalf("SaveSalesReportRows: %v", err)
	}
	if n != 2 || countFinReportsRows(t, ctx, pool, "sales_report_rows") != 2 {
		t.Fatalf("rows saved=%d table=%d, want 2/2", n, countFinReportsRows(t, ctx, pool, "sales_report_rows"))
	}
	var docType, country, title string
	var deliveryAmount int
	var orderID int64
	if err := pool.DB().QueryRow(ctx,
		`SELECT doc_type_name, country, delivery_amount, title, order_id
		   FROM sales_report_rows WHERE rrd_id = $1`,
		int64(3139285453476)).Scan(&docType, &country, &deliveryAmount, &title, &orderID); err != nil {
		t.Fatalf("scan row: %v", err)
	}
	if docType != "Продажа" || country != "Россия" || deliveryAmount != 1 {
		t.Fatalf("row = %s/%s/%d", docType, country, deliveryAmount)
	}
	if title != "ДС тарелка" || orderID != 2816993144 {
		t.Fatalf("title/order_id = %q/%d, want \"ДС тарелка\"/2816993144", title, orderID)
	}

	// Пустой набор — валидный no-op.
	if n, err := repo.SaveSalesReportRows(ctx, nil); err != nil || n != 0 {
		t.Fatalf("empty rows = %d/%v, want 0/nil", n, err)
	}
	if n, err := repo.SaveSalesReportHeaders(ctx, nil); err != nil || n != 0 {
		t.Fatalf("empty headers = %d/%v, want 0/nil", n, err)
	}
}

// TestPgFinReportsAcquiring: шапки и строки эквайринга + Counts.
func TestPgFinReportsAcquiring(t *testing.T) {
	repo, pool := newPgFinReportsTestRepo(t)
	ctx := context.Background()

	headers := []finreports.AcquiringReportHeader{
		{ReportID: 1234567, SellerFinanceName: "ООО Ромашка", DateFrom: "2026-12-01",
			DateTo: "2026-12-01", CreateDate: "2026-12-02", Currency: "RUB",
			AcquiringFeeSum: 14.89, AcquiringFeeVatSum: 4.06},
	}
	if n, err := repo.SaveAcquiringReportHeaders(ctx, headers); err != nil || n != 1 {
		t.Fatalf("SaveAcquiringReportHeaders = %d/%v", n, err)
	}

	rows := []wb.AcquiringDetailedRow{
		{RrdID: 1232610467, ReportID: 1234567, AcqDate: "2026-12-01", SaleDate: "2026-12-01",
			DocTypeName: "Продажа", NmID: 1234567, RetailAmount: 367, AcquiringFee: 14.89,
			AcquiringFeeVat: 4.06, AcquiringBank: "Тинькофф", Tin: "010101010101",
			Kpp: "7701123301", InvoiceNumber: "С/Ф 123", InvoiceDate: "2026-11-30",
			ShkID: 1239159661, Srid: "D0.r3f", Currency: "RUB"},
	}
	if n, err := repo.SaveAcquiringReportRows(ctx, rows); err != nil || n != 1 {
		t.Fatalf("SaveAcquiringReportRows = %d/%v", n, err)
	}

	var tin string
	if err := pool.DB().QueryRow(ctx,
		`SELECT tin FROM acquiring_report_rows WHERE rrd_id = $1`, int64(1232610467)).Scan(&tin); err != nil {
		t.Fatalf("scan acquiring row: %v", err)
	}
	if tin != "010101010101" {
		t.Fatalf("tin = %q, want 010101010101 (ведущие нули сохранены)", tin)
	}

	counts, err := repo.Counts(ctx)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if counts.AcquiringReportHeaders != 1 || counts.AcquiringReportRows != 1 {
		t.Fatalf("counts = %+v", counts)
	}
}

// TestPgFinReportsTariffsSnapshot: снапшот на дату заменяется целиком,
// другие даты не тронуты, пустой набор — ошибка без удаления.
func TestPgFinReportsTariffsSnapshot(t *testing.T) {
	repo, pool := newPgFinReportsTestRepo(t)
	ctx := context.Background()

	old := []finreports.CommissionTariff{
		{SubjectID: 1, SubjectName: "Старый", ParentID: 10, ParentName: "Одежда", KgvpMarketplace: 10},
	}
	if n, err := repo.ReplaceCommissionTariffs(ctx, "2026-12-01", old); err != nil || n != 1 {
		t.Fatalf("snapshot 2026-12-01 = %d/%v", n, err)
	}

	cur := []finreports.CommissionTariff{
		{SubjectID: 69, SubjectName: "Блузки", ParentID: 1, ParentName: "Одежда",
			KgvpBooking: 15.5, KgvpMarketplace: 18, KgvpPickup: 12, KgvpSupplier: 10.5,
			KgvpSupplierExpress: 22, PaidStorageKgvp: 25.75},
		{SubjectID: 11, SubjectName: "Носки", ParentID: 1, ParentName: "Одежда",
			KgvpBooking: 14, KgvpMarketplace: 16},
	}
	if n, err := repo.ReplaceCommissionTariffs(ctx, "2026-12-02", cur); err != nil || n != 2 {
		t.Fatalf("snapshot 2026-12-02 = %d/%v", n, err)
	}
	if got := countFinReportsRows(t, ctx, pool, "commission_tariffs"); got != 3 {
		t.Fatalf("tariffs total = %d, want 3 (1 старая + 2 новые)", got)
	}

	// Повторная запись той же даты — замена (2 → 1), старая дата цела.
	if n, err := repo.ReplaceCommissionTariffs(ctx, "2026-12-02", cur[:1]); err != nil || n != 1 {
		t.Fatalf("snapshot replace = %d/%v", n, err)
	}
	if got := countFinReportsRows(t, ctx, pool, "commission_tariffs"); got != 2 {
		t.Fatalf("tariffs total after replace = %d, want 2", got)
	}

	var kgvp float64
	if err := pool.DB().QueryRow(ctx,
		`SELECT kgvp_marketplace FROM commission_tariffs WHERE snapshot_date = $1 AND subject_id = $2`,
		"2026-12-02", int64(69)).Scan(&kgvp); err != nil {
		t.Fatalf("scan tariff: %v", err)
	}
	if !floatEqPg(kgvp, 18) {
		t.Fatalf("kgvp_marketplace = %v, want 18", kgvp)
	}

	// Пустой набор — ошибка, старые строки целы.
	if _, err := repo.ReplaceCommissionTariffs(ctx, "2026-12-02", nil); err == nil {
		t.Fatalf("empty snapshot: want error")
	}
	if got := countFinReportsRows(t, ctx, pool, "commission_tariffs"); got != 2 {
		t.Fatalf("tariffs total after empty = %d, want 2 (старые целы)", got)
	}
}

func floatEqPg(a, b float64) bool {
	const eps = 1e-9
	if a > b {
		return a-b < eps
	}
	return b-a < eps
}
