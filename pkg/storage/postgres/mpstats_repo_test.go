package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/mpstats"
)

// ============================================================================
// Integration tests (real PostgreSQL). Gated on WB_TEST_PG — same convention
// as fsa_repo_test.go, so `go test ./...` skips them by default:
//
//	WB_TEST_PG=1 PG_PWD=... go test ./pkg/storage/postgres/ -run TestPgMpStats -v
//
// Runs against wb_data_test (NEVER prod). Предметы/строки используют TEST-MPS-*
// идентификаторы (subject_id ≥ 900000000) и удаляются по завершении.
// ============================================================================

const mpsTestSubjectID = int64(900000001) // вне диапазона реальных id MPStats

// Тестовые nm фазы D2 (P5): вне диапазона реальных nmId WB.
const (
	mpsTestD2Nm1 = int64(990000000001)
	mpsTestD2Nm2 = int64(990000000002)
)

func newPgMpStatsTestRepo(t *testing.T) (*PgMpStatsRepo, *Pool) {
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
	t.Cleanup(pool.Close)

	repo := NewPgMpStatsRepo(pool.DB())
	if err := repo.InitSchema(ctx); err != nil {
		t.Fatalf("InitSchema: %v", err)
	}
	return repo, pool
}

func mpsTestCleanup(t *testing.T, pool *Pool) {
	t.Helper()
	ctx := context.Background()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM mpstats_subjects WHERE mpstats_subject_id = $1`, []any{mpsTestSubjectID}},
		{`DELETE FROM mpstats_subject_match WHERE subject_name LIKE 'TEST-MPS-%'`, nil},
		{`DELETE FROM mpstats_subject_daily WHERE subject_id = $1`, []any{mpsTestSubjectID}},
		{`DELETE FROM mpstats_subject_items WHERE subject_id = $1`, []any{mpsTestSubjectID}},
		{`DELETE FROM mpstats_subject_sellers WHERE subject_id = $1`, []any{mpsTestSubjectID}},
		{`DELETE FROM mpstats_subject_keywords WHERE subject_id = $1`, []any{mpsTestSubjectID}},
		// Фаза C (P4): категорийные таблицы, маркер TEST-MPS-CAT-*.
		{`DELETE FROM mpstats_categories WHERE category_path LIKE 'TEST-MPS-CAT-%'`, nil},
		{`DELETE FROM mpstats_subject_categories WHERE subject_id IN ($1, $2)`, []any{mpsTestSubjectID, mpsTestSubjectID + 1}},
		{`DELETE FROM mpstats_category_daily WHERE category_path LIKE 'TEST-MPS-CAT-%'`, nil},
		{`DELETE FROM mpstats_category_sellers WHERE category_path LIKE 'TEST-MPS-CAT-%'`, nil},
		{`DELETE FROM mpstats_category_aliases WHERE promo_path LIKE 'TEST-MPS-CAT-A%'`, nil},
		// Журнал прогонов (P4.2-тест): строки с тестовым маркером набора.
		{`DELETE FROM mpstats_runs WHERE phase_set = 'TEST-MPS-P42'`, nil},
		// Фазы D (P5): маркерные слова/тестовые nm + строки operational_sales.
		{`DELETE FROM mpstats_keyword_frequency WHERE keyword LIKE 'TEST-MPS-D1-%'`, nil},
		{`DELETE FROM mpstats_item_keywords WHERE nm_id IN ($1, $2)`, []any{mpsTestD2Nm1, mpsTestD2Nm2}},
		{`DELETE FROM mpstats_item_keyword_positions WHERE nm_id IN ($1, $2)`, []any{mpsTestD2Nm1, mpsTestD2Nm2}},
		{`DELETE FROM mpstats_item_visibility_daily WHERE nm_id IN ($1, $2)`, []any{mpsTestD2Nm1, mpsTestD2Nm2}},
		{`DELETE FROM public.operational_sales WHERE sale_id LIKE 'TEST-MPS-D2-%'`, nil},
	} {
		if _, err := pool.DB().Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Errorf("cleanup [%s]: %v", stmt.sql, err)
		}
	}
}

func mpsTestReset(t *testing.T, pool *Pool) {
	t.Helper()
	mpsTestCleanup(t, pool)
	t.Cleanup(func() { mpsTestCleanup(t, pool) })
}

func mpsTestSubjectRow() mpstats.SubjectRow {
	raw, _ := json.Marshal(map[string]any{
		"id": mpsTestSubjectID, "name": "TEST-MPS / Футболки", "commision_fbo": "17.00",
	})
	return mpstats.SubjectRow{
		ID: mpsTestSubjectID, Name: "TEST-MPS / Футболки",
		FirstDate:           "2020-02-11",
		CommisionFBO:        17,
		CommisionFBS:        17,
		Purchase:            93.55,
		PurchaseAfterReturn: 91.94,
		Items:               15197, ItemsNew: 1097, ItemsWithSells: 308,
		Brands: 583, Sellers: 492,
		Sales: 592, SalesEstimated: 592,
		Revenue: 1138074, RevenueEstimated: 1138074,
		MedianPriceFinal: 2967.5, AvgPriceFinal: 5125.21,
		TurnoverInDays: 75, LostProfit: 506372,
		Raw: raw,
	}
}

func TestPgMpStatsRepo_SubjectsRoundTrip(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	n, err := repo.SaveSubjects(ctx, []mpstats.SubjectRow{mpsTestSubjectRow()})
	if err != nil {
		t.Fatalf("SaveSubjects: %v", err)
	}
	if n != 1 {
		t.Fatalf("SaveSubjects = %d, want 1", n)
	}

	// Повторный upsert той же строки — идемпотентен (updated_at обновляется).
	if _, err := repo.SaveSubjects(ctx, []mpstats.SubjectRow{mpsTestSubjectRow()}); err != nil {
		t.Fatalf("SaveSubjects re-run: %v", err)
	}
	var cnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_subjects WHERE mpstats_subject_id = $1`, mpsTestSubjectID).
		Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("после повторного upsert строк %d, want 1", cnt)
	}

	// Round-trip полей.
	var baseName string
	var commisionFBO float64
	var revenue float64
	var rawJSON string
	if err := pool.DB().QueryRow(ctx, `
		SELECT base_name, commision_fbo, revenue, raw::text
		FROM mpstats_subjects WHERE mpstats_subject_id = $1`, mpsTestSubjectID).
		Scan(&baseName, &commisionFBO, &revenue, &rawJSON); err != nil {
		t.Fatal(err)
	}
	if baseName != "Футболки" {
		t.Errorf("base_name = %q, want Футболки", baseName)
	}
	if commisionFBO != 17 || revenue != 1138074 {
		t.Errorf("commision_fbo=%v revenue=%v", commisionFBO, revenue)
	}
	if rawJSON == "" {
		t.Error("raw JSONB пуст")
	}

	// LoadSubjects возвращает наш предмет.
	subjects, err := repo.LoadSubjects(ctx)
	if err != nil {
		t.Fatalf("LoadSubjects: %v", err)
	}
	found := false
	for _, s := range subjects {
		if s.ID == mpsTestSubjectID {
			found = true
			if mpstats.MatchKey(s.Name) != "ФУТБОЛКИ" {
				t.Errorf("name = %q", s.Name)
			}
		}
	}
	if !found {
		t.Error("LoadSubjects не вернул тестовый предмет")
	}

	// SubjectsFreshSince: только что обновлён — свеж; год назад — нет.
	fresh, err := repo.SubjectsFreshSince(ctx, time.Now().Add(-time.Hour))
	if err != nil || !fresh {
		t.Errorf("SubjectsFreshSince(-1ч) = %v (err %v), want true", fresh, err)
	}
	stale, err := repo.SubjectsFreshSince(ctx, time.Now().Add(+time.Hour))
	if err != nil || stale {
		t.Errorf("SubjectsFreshSince(+1ч) = %v (err %v), want false", stale, err)
	}
}

func TestPgMpStatsRepo_MatchRoundTrip(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	matches := []mpstats.SubjectMatch{
		{CardSubjectName: "TEST-MPS-auto", MpSubjectID: mpsTestSubjectID, MpSubjectName: "TEST-MPS / Футболки", MatchType: "auto"},
		{CardSubjectName: "TEST-MPS-unmatched", MatchType: "unmatched"},
		{CardSubjectName: "TEST-MPS-ambiguous", MatchType: "ambiguous", Detail: "101:Мужчинам/Футболки, 102:Женщинам/Футболки"},
	}
	if _, err := repo.SaveSubjectMatch(ctx, matches); err != nil {
		t.Fatalf("SaveSubjectMatch: %v", err)
	}

	var idOut *int64
	var typeOut string
	if err := pool.DB().QueryRow(ctx, `
		SELECT mpstats_subject_id, match_type FROM mpstats_subject_match
		WHERE subject_name = 'TEST-MPS-auto'`).Scan(&idOut, &typeOut); err != nil {
		t.Fatal(err)
	}
	if idOut == nil || *idOut != mpsTestSubjectID || typeOut != "auto" {
		t.Errorf("auto-строка: id=%v type=%s", idOut, typeOut)
	}
	if err := pool.DB().QueryRow(ctx, `
		SELECT mpstats_subject_id FROM mpstats_subject_match
		WHERE subject_name = 'TEST-MPS-unmatched'`).Scan(&idOut); err != nil {
		t.Fatal(err)
	}
	if idOut != nil {
		t.Errorf("unmatched: id=%v, want NULL", *idOut)
	}

	// Пере-матчинг теми же именами — upsert без дублей.
	if _, err := repo.SaveSubjectMatch(ctx, matches); err != nil {
		t.Fatalf("SaveSubjectMatch re-run: %v", err)
	}
	var cnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_subject_match WHERE subject_name LIKE 'TEST-MPS-%'`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 3 {
		t.Fatalf("после повторного матчинга строк %d, want 3", cnt)
	}
}

func TestPgMpStatsRepo_DailyAndItemsRoundTrip(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	dailyRaw, _ := json.Marshal(map[string]any{"period": "2026-12-03", "sales": 7177, "comments": 33.34})
	daily := []mpstats.DailyRow{
		{SubjectID: mpsTestSubjectID, PeriodDate: "2026-12-03",
			Sales: 7177, Revenue: 40693538, RevenueEstimated: 16277415.2, RevenueEstimatedBeforeSPP: 23195317,
			Balance: 987259, BalancePrice: 8711665952, AvgPrice: 7342.99, AvgSalePrice: 5669.99,
			Items: 152160, ItemsWithSells: 3339, Brands: 7901, BrandsWithSells: 818,
			Sellers: 7461, SellersWithSells: 829,
			Comments: 33.34, Rating: 4.64,
			Raw: dailyRaw},
	}
	// Дубль той же строки — дедуп перед вставкой (последняя выигрывает —
	// как и в itemrating: дрейф между страницами = более свежее состояние).
	daily = append(daily, daily[0])
	n, err := repo.SaveSubjectDaily(ctx, daily)
	if err != nil {
		t.Fatalf("SaveSubjectDaily: %v", err)
	}
	if n != 1 {
		t.Fatalf("SaveSubjectDaily (с дублем) = %d, want 1", n)
	}

	var sales int64
	var comments float64
	if err := pool.DB().QueryRow(ctx, `
		SELECT sales, comments FROM mpstats_subject_daily
		WHERE subject_id = $1 AND period_date = '2026-12-03'`, mpsTestSubjectID).
		Scan(&sales, &comments); err != nil {
		t.Fatal(err)
	}
	if sales != 7177 || comments != 33.34 {
		t.Errorf("daily: sales=%d comments=%v", sales, comments)
	}

	itemRaw, _ := json.Marshal(map[string]any{"id": 92442613, "revenue": 37340560})
	items := make([]mpstats.ItemRow, 0, 3)
	for i := 0; i < 3; i++ {
		items = append(items, mpstats.ItemRow{
			SubjectID: mpsTestSubjectID, SnapshotDate: "2026-12-03",
			PeriodStart: "2026-11-06", PeriodEnd: "2026-12-03",
			NmID: 92442613 + int64(i), ItemID: 358906170 + int64(i),
			Name: fmt.Sprintf("TEST-MPS item %d", i), Brand: "MockBrand", Seller: "ООР Тест",
			SupplierID: 342070, Country: "Китай", SkuFirstDate: "2022-08-17",
			FinalPrice: 568, FinalPriceAverage: 708.05, FinalPriceMin: 568, FinalPriceMax: 978, FinalPriceMedian: 815,
			BasicSale: 76, BasicPrice: 568, ClientPrice: 568, StartPrice: 2292, WalletPrice: 556,
			Balance: 58884, IsBalanceCapped: 0, BalanceFBS: 1,
			DaysInStock: 30, DaysInSite: 1124, DaysWithSales: 30,
			Sales: 52737, Revenue: 37340560, RevenueEstimated: 14936224, RevenueEstimatedBeforeSPP: 21284119,
			SPPAvg: 30, LostProfit: 0, LostProfitPercent: 0,
			Comments: 178577, Rating: 5, CommentsValuation: 4.9,
			TurnoverDays: 33.5, TurnoverOnce: 0.9,
			SearchVisibility: 1607, SearchPositionAvg: 66, SearchWordsCount: 2018,
			CategoryPosition: 1, CategoryPositionAvg: 29,
			CommissionFBO: 27.5, CommissionFBS: 27.5, IsFBS: 1,
			Raw: itemRaw,
		})
	}
	ni, err := repo.SaveSubjectItems(ctx, items)
	if err != nil {
		t.Fatalf("SaveSubjectItems: %v", err)
	}
	if ni != 3 {
		t.Fatalf("SaveSubjectItems = %d, want 3", ni)
	}

	// Повторный upsert — идемпотентен (0 новых, строки перезаписаны).
	if _, err := repo.SaveSubjectItems(ctx, items); err != nil {
		t.Fatalf("SaveSubjectItems re-run: %v", err)
	}
	var cnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_subject_items WHERE subject_id = $1`, mpsTestSubjectID).
		Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 3 {
		t.Fatalf("items после повторного upsert: %d, want 3", cnt)
	}

	// Round-trip ключевых полей + BOOLEAN native.
	var median float64
	var capped, isFBS bool
	if err := pool.DB().QueryRow(ctx, `
		SELECT final_price_median, is_balance_capped, is_fbs
		FROM mpstats_subject_items WHERE subject_id = $1 AND nm_id = 92442613`, mpsTestSubjectID).
		Scan(&median, &capped, &isFBS); err != nil {
		t.Fatal(err)
	}
	if median != 815 || capped || !isFBS {
		t.Errorf("item round-trip: median=%v capped=%v isFBS=%v", median, capped, isFBS)
	}

	// Идемпотентность схемы.
	if err := repo.InitSchema(ctx); err != nil {
		t.Errorf("InitSchema re-run: %v", err)
	}
}

func TestPgMpStatsRepo_SellersRoundTrip(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	sellerRaw, _ := json.Marshal(map[string]any{
		"id": 250084497, "position": 1, "revenue": 353247583,
		"graph_sales": []int{100, 200}, "graph_revenue": []int{35324, 70648},
	})
	mk := func(position int64, sellerID int64, name, inn string) mpstats.SellerRow {
		return mpstats.SellerRow{
			SubjectID: mpsTestSubjectID, SnapshotDate: "2026-12-03",
			PeriodStart: "2026-11-06", PeriodEnd: "2026-12-03",
			Position: position, SellerID: sellerID, Name: name, INN: inn,
			Items: 8180, ItemsWithSells: 2328, ItemsWithSellsPercent: 28.46,
			Brands: 832, BrandsWithSells: 431, BrandsWithSellsPercent: 51.8,
			Sales: 8495, SalesEstimated: 5,
			Revenue: 353247583, RevenueEstimated: 78883, RevenueEstimatedBeforeSPP: 113002,
			SalesPerItemsAverage: 1.04, SalesPerItemsWithSellsAverage: 3.65,
			RevenuePerItemsAverage: 43184.3, RevenuePerItemsWithSellsAverage: 151738.65,
			Balance: 54660, BalancePrice: 2461352850, AvgPrice: 54659.11,
			Rating: 4.94, Comments: 664.37,
			Raw: sellerRaw,
		}
	}
	sellers := []mpstats.SellerRow{
		mk(1, 250084497, "TEST-MPS-SLR-top1", "104278529300001"),
		mk(2, 250114063, "TEST-MPS-SLR-dup-inn", "501004383504"), // один ИНН — два кабинета
		mk(3, 60227, "TEST-MPS-SLR-dup-inn", "501004383504"),
		mk(4, 799, "TEST-MPS-SLR-nash", ""), // наш продавец, inn нет данных
	}
	// Дубль строки — дедуп перед вставкой (последняя выигрывает).
	sellers = append(sellers, sellers[0])
	n, err := repo.SaveSubjectSellers(ctx, sellers)
	if err != nil {
		t.Fatalf("SaveSubjectSellers: %v", err)
	}
	if n != 4 {
		t.Fatalf("SaveSubjectSellers (с дублем) = %d, want 4", n)
	}

	// Повторный upsert — идемпотентен (строки перезаписаны, дублей нет).
	if _, err := repo.SaveSubjectSellers(ctx, sellers); err != nil {
		t.Fatalf("SaveSubjectSellers re-run: %v", err)
	}
	var cnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_subject_sellers WHERE subject_id = $1`, mpsTestSubjectID).
		Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 4 {
		t.Fatalf("sellers после повторного upsert: %d, want 4", cnt)
	}

	// Round-trip ключевых полей: дробные NUMERIC, пустой inn, dup-inn по
	// разным seller_id (PK держит).
	var percent, rating, comments, rpw float64
	var inn string
	var position int64
	if err := pool.DB().QueryRow(ctx, `
		SELECT items_with_sells_percent, rating, comments, revenue_per_items_with_sells_average, inn, position
		FROM mpstats_subject_sellers
		WHERE subject_id = $1 AND snapshot_date = '2026-12-03' AND seller_id = 250084497`, mpsTestSubjectID).
		Scan(&percent, &rating, &comments, &rpw, &inn, &position); err != nil {
		t.Fatal(err)
	}
	if percent != 28.46 || rating != 4.94 || comments != 664.37 || rpw != 151738.65 {
		t.Errorf("seller round-trip: percent=%v rating=%v comments=%v rpw=%v", percent, rating, comments, rpw)
	}
	if inn != "104278529300001" || position != 1 {
		t.Errorf("inn=%q position=%d", inn, position)
	}
	var emptyInn string
	if err := pool.DB().QueryRow(ctx, `
		SELECT inn FROM mpstats_subject_sellers WHERE subject_id = $1 AND seller_id = 799`, mpsTestSubjectID).
		Scan(&emptyInn); err != nil {
		t.Fatal(err)
	}
	if emptyInn != "" {
		t.Errorf("наш продавец: inn=%q, want пусто", emptyInn)
	}
	var dupInn int
	if err := pool.DB().QueryRow(ctx, `
		SELECT count(*) FROM mpstats_subject_sellers
		WHERE subject_id = $1 AND inn = '501004383504'`, mpsTestSubjectID).
		Scan(&dupInn); err != nil {
		t.Fatal(err)
	}
	if dupInn != 2 {
		t.Errorf("dup-inn: строк %d, want 2 (два кабинета одного юрлица)", dupInn)
	}

	// Идемпотентность схемы (включая COMMENT + GRANT).
	if err := repo.InitSchema(ctx); err != nil {
		t.Errorf("InitSchema re-run: %v", err)
	}
}

func TestPgMpStatsRepo_KeywordsRoundTrip(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	// Живые значения пробы /subject/keywords (kb/47), word — тестовые.
	// Числа — untyped-константы (поле num не принимает переменные извне пакета).
	kwRaw := func(word string) []byte {
		raw, _ := json.Marshal(map[string]any{"word": word, "query_cluster": "кольцо"})
		return raw
	}
	keywords := []mpstats.KeywordRow{
		{
			SubjectID: mpsTestSubjectID, SnapshotDate: "2026-12-03",
			PeriodStart: "2026-11-06", PeriodEnd: "2026-12-03",
			Word: "TEST-MPS-KW-koltso", QueryCluster: "кольцо",
			Count: 72712, WBCount: 185086, ItemsCount: 76,
			Opencard: 315145, Addtocard: 21043, Opentocart: 57, Itemwithorder: 3246,
			Conversion: 15, Subjectwithorder: 201,
			Raw: kwRaw("TEST-MPS-KW-koltso"),
		},
		{
			SubjectID: mpsTestSubjectID, SnapshotDate: "2026-12-03",
			PeriodStart: "2026-11-06", PeriodEnd: "2026-12-03",
			Word: "TEST-MPS-KW-biju", QueryCluster: "кольцо",
			Count: 4096, WBCount: 22019, ItemsCount: 74,
			Opencard: 4073, Addtocard: 512, Opentocart: 9, Itemwithorder: 108,
			Conversion: 21, Subjectwithorder: 62,
			Raw: kwRaw("TEST-MPS-KW-biju"),
		},
		{
			// count=0 при живой wb_count — легально (нули независимы, kb/47).
			SubjectID: mpsTestSubjectID, SnapshotDate: "2026-12-03",
			PeriodStart: "2026-11-06", PeriodEnd: "2026-12-03",
			Word: "TEST-MPS-KW-empty", QueryCluster: "кольцо",
			Count: 0, WBCount: 245, ItemsCount: 12,
			Opencard: 890, Addtocard: 100, Opentocart: 0, Itemwithorder: 4,
			Conversion: 4, Subjectwithorder: 3,
			Raw: kwRaw("TEST-MPS-KW-empty"),
		},
	}
	// Дубль строки и пустой word — дедуп/пропуск перед вставкой.
	empty := mpstats.KeywordRow{
		SubjectID: mpsTestSubjectID, SnapshotDate: "2026-12-03",
		Word: "", QueryCluster: "кольцо",
		Count: 1, WBCount: 1, Conversion: 1,
		Raw: kwRaw(""),
	}
	keywords = append(keywords, keywords[0], empty)
	n, err := repo.SaveSubjectKeywords(ctx, keywords)
	if err != nil {
		t.Fatalf("SaveSubjectKeywords: %v", err)
	}
	if n != 3 {
		t.Fatalf("SaveSubjectKeywords (с дублем и пустым word) = %d, want 3", n)
	}

	// Повторный upsert тех же строк — идемпотентен (строки перезаписаны, дублей нет).
	if _, err := repo.SaveSubjectKeywords(ctx, keywords); err != nil {
		t.Fatalf("SaveSubjectKeywords re-run: %v", err)
	}
	var cnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_subject_keywords WHERE subject_id = $1`, mpsTestSubjectID).
		Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 3 {
		t.Fatalf("keywords после повторного upsert: %d, want 3", cnt)
	}

	// Round-trip чисел: счётчики BIGINT + conversion INTEGER + текстовые поля.
	var count, wbCount int64
	var conversion int
	var cluster, rawJSON string
	if err := pool.DB().QueryRow(ctx, `
		SELECT count, wb_count, conversion, query_cluster, raw::text
		FROM mpstats_subject_keywords
		WHERE subject_id = $1 AND snapshot_date = '2026-12-03' AND keyword = 'TEST-MPS-KW-koltso'`,
		mpsTestSubjectID).Scan(&count, &wbCount, &conversion, &cluster, &rawJSON); err != nil {
		t.Fatal(err)
	}
	if count != 72712 || wbCount != 185086 || conversion != 15 {
		t.Errorf("keyword round-trip: count=%d wb_count=%d conversion=%d", count, wbCount, conversion)
	}
	if cluster != "кольцо" || rawJSON == "" {
		t.Errorf("cluster=%q rawJSON пуст=%v", cluster, rawJSON == "")
	}

	// Изоляция тестовых строк: только наш subject_id и префикс TEST-MPS-KW-.
	var perDate int
	if err := pool.DB().QueryRow(ctx, `
		SELECT count(*) FROM mpstats_subject_keywords WHERE keyword LIKE 'TEST-MPS-KW-%'`).
		Scan(&perDate); err != nil {
		t.Fatal(err)
	}
	if perDate != 3 {
		t.Errorf("TEST-MPS-KW-* строк: %d, want 3", perDate)
	}

	// Идемпотентность схемы (включая COMMENT + индекс + GRANT).
	if err := repo.InitSchema(ctx); err != nil {
		t.Errorf("InitSchema re-run: %v", err)
	}
}

func TestPgMpStatsRepo_ListCardSubjects(t *testing.T) {
	repo, _ := newPgMpStatsTestRepo(t)
	ctx := context.Background()

	// Читающий SELECT по общей таблице cards тестовой базы: метод не должен
	// падать; состав не проверяем (общая таблица, содержимое зависит от стенда).
	names, err := repo.ListCardSubjects(ctx)
	if err != nil {
		t.Fatalf("ListCardSubjects: %v", err)
	}
	if len(names) == 0 {
		t.Log("ListCardSubjects: пусто (на стенде нет карточек) — не ошибка")
	}
}

// ============================================================================
// Фаза C (P4): категорийный rollup — round-trip 5 таблиц, идемпотентность
// upsert, TTL-флаги, фокус-набор per-subject последнего среза.
// Маркеры: category_path/promo_path LIKE 'TEST-MPS-CAT-%', subject_id
// 900000001/900000002; всё удаляется по завершении.
// ============================================================================

func mpsCatRow(path string, revenue float64) mpstats.CategoryRow {
	raw, _ := json.Marshal(map[string]any{"name": path, "revenue": revenue})
	return mpstats.CategoryRow{
		Path: path, SnapshotDate: "2026-12-04",
		Revenue: mpstats.NumOf(revenue), RevenuePrevious: mpstats.NumOf(revenue + 1),
		Sales: 1000, SalesPrevious: 900,
		Items: 500, ItemsPrevious: 480, ItemsWithSales: 300,
		Brands: 100, Sellers: 90, Raw: raw,
	}
}

func mpsLinkRow(subjectID int64, snapshot, path string, rank int, revenue float64) mpstats.SubjectCategoryRow {
	raw, _ := json.Marshal(map[string]any{"name": path, "revenue": revenue})
	return mpstats.SubjectCategoryRow{
		SubjectID: subjectID, SnapshotDate: snapshot,
		PeriodStart: "2026-11-07", PeriodEnd: "2026-12-04",
		CategoryPath: path, Rank: rank,
		Items: 100, ItemsWithSells: 90, ItemsWithSellsPercent: 90,
		Brands: 50, BrandsWithSells: 40, BrandsWithSellsPercent: 80,
		Sellers: 30, SellersWithSells: 20, SellersWithSellsPercent: 66.67,
		Sales: 1000, SalesEstimated: 500,
		Revenue: mpstats.NumOf(revenue), RevenueEstimated: mpstats.NumOf(revenue / 2), RevenueEstimatedBeforeSPP: mpstats.NumOf(revenue / 3),
		SalesPerItemsAverage: 10.5, SalesPerItemsWithSellsAverage: 11.1,
		RevenuePerItemsAverage: 123.45, RevenuePerItemsWithSellsAverage: 234.56,
		AvgPrice: 1999.99, Rating: 4.95, Comments: 123.45, Raw: raw,
	}
}

func TestPgMpStatsRepo_CategoriesRoundTrip(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	rows := []mpstats.CategoryRow{
		mpsCatRow("TEST-MPS-CAT-Женщинам/Джинсы", 230820027905),
		mpsCatRow("TEST-MPS-CAT-Дом/Досуг и творчество/Творчество и рукоделие/Аксессуары/Фурнитура", 1000000),
	}
	// Дубль пути в одном батче — дедуп перед вставкой.
	rows = append(rows, rows[0])
	n, err := repo.SaveCategories(ctx, rows)
	if err != nil {
		t.Fatalf("SaveCategories: %v", err)
	}
	if n != 2 {
		t.Fatalf("SaveCategories (с дублем) = %d, want 2", n)
	}
	// Повторный upsert — идемпотентен (0 дубликатов PK).
	if _, err := repo.SaveCategories(ctx, rows); err != nil {
		t.Fatalf("SaveCategories re-run: %v", err)
	}
	var cnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_categories WHERE category_path LIKE 'TEST-MPS-CAT-%'`).
		Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 2 {
		t.Fatalf("после повторного upsert: %d строк, want 2", cnt)
	}

	// Round-trip полей (кириллица/слэши/глубина 4 в PK; снимковые метрики).
	var rev, revPrev float64
	var snapshot string
	var rawJSON string
	if err := pool.DB().QueryRow(ctx, `
		SELECT revenue, revenue_previous, snapshot_date::text, raw::text
		FROM mpstats_categories WHERE category_path = $1`,
		"TEST-MPS-CAT-Женщинам/Джинсы").Scan(&rev, &revPrev, &snapshot, &rawJSON); err != nil {
		t.Fatal(err)
	}
	if rev != 230820027905 || revPrev != 230820027906 || snapshot != "2026-12-04" || rawJSON == "" {
		t.Errorf("round-trip: rev=%v revPrev=%v snapshot=%s", rev, revPrev, snapshot)
	}

	// LoadCategoryPaths — словарь для суффикс-матча алиасов.
	paths, err := repo.LoadCategoryPaths(ctx)
	if err != nil {
		t.Fatalf("LoadCategoryPaths: %v", err)
	}
	found := 0
	for _, p := range paths {
		if len(p) > 12 && p[:12] == "TEST-MPS-CAT" {
			found++
		}
	}
	if found != 2 {
		t.Errorf("LoadCategoryPaths: тестовых путей %d, want 2", found)
	}

	// TTL: только что обновлён — свеж; из будущего порог — нет.
	fresh, err := repo.CategoriesFreshSince(ctx, time.Now().Add(-time.Hour))
	if err != nil || !fresh {
		t.Errorf("CategoriesFreshSince(-1ч) = %v (err %v), want true", fresh, err)
	}
	stale, err := repo.CategoriesFreshSince(ctx, time.Now().Add(+time.Hour))
	if err != nil || stale {
		t.Errorf("CategoriesFreshSince(+1ч) = %v (err %v), want false", stale, err)
	}

	// Идемпотентность схемы (DDL + COMMENT + GRANT).
	if err := repo.InitSchema(ctx); err != nil {
		t.Errorf("InitSchema re-run: %v", err)
	}
}

func TestPgMpStatsRepo_SubjectCategoriesAndFocus(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	s1, s2 := mpsTestSubjectID, mpsTestSubjectID+1
	// Срез 1 (2026-12-03): оба предмета.
	cut1 := []mpstats.SubjectCategoryRow{
		mpsLinkRow(s1, "2026-12-03", "TEST-MPS-CAT-А", 1, 100),
		mpsLinkRow(s1, "2026-12-03", "TEST-MPS-CAT-Б", 2, 50),
		mpsLinkRow(s2, "2026-12-03", "TEST-MPS-CAT-А", 1, 700),
		mpsLinkRow(s2, "2026-12-03", "TEST-MPS-CAT-В", 2, 60),
	}
	// Срез 2 (2026-12-04, «сегодня»): у s1 пропала «Б» (мёртвый путь в
	// истории), «А» потяжелела; s2 НЕ перекачивался — его последний срез
	// остался 2026-12-03 (per-subject свежесть).
	cut2 := []mpstats.SubjectCategoryRow{
		mpsLinkRow(s1, "2026-12-04", "TEST-MPS-CAT-А", 1, 200),
	}
	n1, err := repo.SaveSubjectCategories(ctx, cut1)
	if err != nil {
		t.Fatalf("SaveSubjectCategories cut1: %v", err)
	}
	if n1 != 4 {
		t.Fatalf("SaveSubjectCategories cut1 = %d, want 4", n1)
	}
	if _, err := repo.SaveSubjectCategories(ctx, cut2); err != nil {
		t.Fatalf("SaveSubjectCategories cut2: %v", err)
	}
	// Повторный upsert того же среза — идемпотентен.
	if _, err := repo.SaveSubjectCategories(ctx, cut2); err != nil {
		t.Fatalf("SaveSubjectCategories re-run: %v", err)
	}
	var cnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_subject_categories WHERE subject_id IN ($1, $2)`, s1, s2).
		Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 5 {
		t.Fatalf("строк моста %d, want 5 (история двух срезов: 4 + 1)", cnt)
	}

	// Round-trip: rank, дробные percent, кириллица пути.
	var rank int
	var percent, comments float64
	if err := pool.DB().QueryRow(ctx, `
		SELECT rank, sellers_with_sells_percent, comments
		FROM mpstats_subject_categories
		WHERE subject_id = $1 AND snapshot_date = '2026-12-03' AND category_path = 'TEST-MPS-CAT-Б'`, s1).
		Scan(&rank, &percent, &comments); err != nil {
		t.Fatal(err)
	}
	if rank != 2 || percent != 66.67 || comments != 123.45 {
		t.Errorf("round-trip: rank=%d percent=%v comments=%v", rank, percent, comments)
	}

	// Фокус: per-subject ПОСЛЕДНИЙ срез → Σrevenue:
	//   А = 200 (s1, срез 2) + 700 (s2, срез 1) = 900 — топ;
	//   В = 60 (s2); Б из последнего среза s1 выпала, у s2 её нет → вне фокуса.
	focus, err := repo.LoadFocusCategories(ctx, 10)
	if err != nil {
		t.Fatalf("LoadFocusCategories: %v", err)
	}
	var testFocus []mpstats.CategoryFocus
	for _, f := range focus {
		if len(f.Path) > 12 && f.Path[:12] == "TEST-MPS-CAT" {
			testFocus = append(testFocus, f)
		}
	}
	if len(testFocus) != 2 {
		t.Fatalf("фокус: %+v, want 2 категории (А и В)", testFocus)
	}
	if testFocus[0].Path != "TEST-MPS-CAT-А" || testFocus[0].Weight != 900 {
		t.Errorf("топ фокуса: %+v, want TEST-MPS-CAT-А weight=900", testFocus[0])
	}
	if testFocus[1].Path != "TEST-MPS-CAT-В" || testFocus[1].Weight != 60 {
		t.Errorf("второй фокуса: %+v, want TEST-MPS-CAT-В weight=60", testFocus[1])
	}
	// Cap: limit=1 оставляет только топ по весу.
	focus1, err := repo.LoadFocusCategories(ctx, 1)
	if err != nil {
		t.Fatalf("LoadFocusCategories(1): %v", err)
	}
	if len(focus1) != 1 || focus1[0].Path != "TEST-MPS-CAT-А" {
		t.Errorf("cap=1: %+v", focus1)
	}

	// TTL моста.
	fresh, err := repo.SubjectCategoriesFreshSince(ctx, time.Now().Add(-time.Hour))
	if err != nil || !fresh {
		t.Errorf("SubjectCategoriesFreshSince(-1ч) = %v (err %v), want true", fresh, err)
	}
	stale, err := repo.SubjectCategoriesFreshSince(ctx, time.Now().Add(+time.Hour))
	if err != nil || stale {
		t.Errorf("SubjectCategoriesFreshSince(+1ч) = %v (err %v), want false", stale, err)
	}
}

func TestPgMpStatsRepo_CategoryDailySellersAliasesRoundTrip(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	const catPath = "TEST-MPS-CAT-Женщинам/Джинсы"

	// daily: 2 дня + дубль; round-trip sales_estimated (оценка не готова = 0
	// у свежего дня — легальное значение, не NULL).
	dailyRaw, _ := json.Marshal(map[string]any{"period": "2026-12-03", "sales": 100508, "sales_estimated": 0})
	daily := []mpstats.CategoryDailyRow{
		{CategoryPath: catPath, PeriodDate: "2026-12-03",
			Sales: 100508, SalesEstimated: 0, Revenue: 287895826, RevenueEstimated: 0,
			Balance: 3643952, BalancePrice: 12975989026, AvgPrice: 3381.2, AvgSalePrice: 2864.41,
			Items: 19945, ItemsWithSells: 7775, Brands: 1737, BrandsWithSells: 854,
			Sellers: 1690, SellersWithSells: 904, Comments: 3524.84, Rating: 4.92, Raw: dailyRaw},
		{CategoryPath: catPath, PeriodDate: "2026-12-02",
			Sales: 90000, SalesEstimated: 500, Revenue: 280000000, RevenueEstimated: 1000,
			Sellers: 1680, Raw: dailyRaw},
	}
	daily = append(daily, daily[0])
	n, err := repo.SaveCategoryDaily(ctx, daily)
	if err != nil {
		t.Fatalf("SaveCategoryDaily: %v", err)
	}
	if n != 2 {
		t.Fatalf("SaveCategoryDaily (с дублем) = %d, want 2", n)
	}
	if _, err := repo.SaveCategoryDaily(ctx, daily); err != nil {
		t.Fatalf("SaveCategoryDaily re-run: %v", err)
	}
	var dCnt int
	var salesEst int64
	var comments float64
	if err := pool.DB().QueryRow(ctx, `
		SELECT count(*), min(sales_estimated), max(comments)
		FROM mpstats_category_daily WHERE category_path = $1`, catPath).
		Scan(&dCnt, &salesEst, &comments); err != nil {
		t.Fatal(err)
	}
	if dCnt != 2 || salesEst != 0 || comments != 3524.84 {
		t.Errorf("daily: cnt=%d min_sales_est=%v max_comments=%v", dCnt, salesEst, comments)
	}

	// sellers: 3 строки (включая нашего 799) + дубль; чанк 200.
	sellerRaw, _ := json.Marshal(map[string]any{"id": 47181, "position": 1, "graph_sales": []int{1, 2}})
	mkSeller := func(pos int64, id int64, name string) mpstats.CategorySellerRow {
		return mpstats.CategorySellerRow{
			CategoryPath: catPath, SnapshotDate: "2026-12-04",
			PeriodStart: "2026-11-07", PeriodEnd: "2026-12-04",
			Position: pos, SellerID: id, Name: name, INN: "7729722279",
			Items: 226, ItemsWithSells: 226, ItemsWithSellsPercent: 100,
			Brands: 1, BrandsWithSells: 1, BrandsWithSellsPercent: 100,
			Sales: 413296, SalesEstimated: 74978,
			Revenue: mpstats.NumOf(966803878 - float64(id)), RevenueEstimated: 173883020, RevenueEstimatedBeforeSPP: 224382761,
			SalesPerItemsAverage: 1828.74, SalesPerItemsWithSellsAverage: 1828.74,
			RevenuePerItemsAverage: 4277893.27, RevenuePerItemsWithSellsAverage: 4277893.27,
			Balance: 0, BalancePrice: 0, AvgPrice: 2083.68,
			Rating: 5, Comments: 100.5, Raw: sellerRaw,
		}
	}
	sellers := []mpstats.CategorySellerRow{
		mkSeller(1, 47181, "TEST-MPS-CAT-SLR-1"),
		mkSeller(2, 60227, "TEST-MPS-CAT-SLR-2"),
		mkSeller(3, 799, "TEST-MPS-CAT-SLR-nash"),
	}
	sellers = append(sellers, sellers[0])
	ns, err := repo.SaveCategorySellers(ctx, sellers)
	if err != nil {
		t.Fatalf("SaveCategorySellers: %v", err)
	}
	if ns != 3 {
		t.Fatalf("SaveCategorySellers (с дублем) = %d, want 3", ns)
	}
	if _, err := repo.SaveCategorySellers(ctx, sellers); err != nil {
		t.Fatalf("SaveCategorySellers re-run: %v", err)
	}
	var sCnt int
	var position int64
	var rev float64
	if err := pool.DB().QueryRow(ctx, `
		SELECT count(*), max(position), max(revenue)
		FROM mpstats_category_sellers WHERE category_path = $1`, catPath).
		Scan(&sCnt, &position, &rev); err != nil {
		t.Fatal(err)
	}
	if sCnt != 3 || position != 3 {
		t.Errorf("sellers: cnt=%d max_pos=%d, want 3/3", sCnt, position)
	}
	if rev != float64(966803878-799) {
		t.Errorf("sellers: max_revenue=%v, want %d", rev, 966803878-799)
	}

	// aliases: 3 промо-пути (2 чистых + 1 NULL) + дубль.
	aliases := []mpstats.CategoryAliasRow{
		{PromoPath: "TEST-MPS-CAT-Aktsii/Женщинам/Джинсы", CleanPath: catPath},
		{PromoPath: "TEST-MPS-CAT-Aktsii/Дом/Посуда", CleanPath: "TEST-MPS-CAT-Дом/Посуда"},
		{PromoPath: "TEST-MPS-CAT-Aktsii/Без соответствия"}, // NULL
	}
	aliases = append(aliases, aliases[0])
	na, err := repo.SaveCategoryAliases(ctx, aliases)
	if err != nil {
		t.Fatalf("SaveCategoryAliases: %v", err)
	}
	if na != 3 {
		t.Fatalf("SaveCategoryAliases (с дублем) = %d, want 3", na)
	}
	if _, err := repo.SaveCategoryAliases(ctx, aliases); err != nil {
		t.Fatalf("SaveCategoryAliases re-run: %v", err)
	}
	var aCnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_category_aliases WHERE promo_path LIKE 'TEST-MPS-CAT-A%'`).
		Scan(&aCnt); err != nil {
		t.Fatal(err)
	}
	if aCnt != 3 {
		t.Fatalf("aliases после повторного upsert: %d, want 3", aCnt)
	}
	var clean *string
	if err := pool.DB().QueryRow(ctx, `
		SELECT clean_path FROM mpstats_category_aliases
		WHERE promo_path = 'TEST-MPS-CAT-Aktsii/Без соответствия'`).Scan(&clean); err != nil {
		t.Fatal(err)
	}
	if clean != nil {
		t.Errorf("clean_path без соответствия = %q, want NULL", *clean)
	}
	var clean2 string
	if err := pool.DB().QueryRow(ctx, `
		SELECT clean_path FROM mpstats_category_aliases
		WHERE promo_path = 'TEST-MPS-CAT-Aktsii/Женщинам/Джинсы'`).Scan(&clean2); err != nil {
		t.Fatal(err)
	}
	if clean2 != catPath {
		t.Errorf("clean_path = %q, want %q", clean2, catPath)
	}
}

// TestPgMpStatsRepo_PhaseSnapshotsAndRunColumn (P4.2): LoadPhaseSnapshots
// собирает фактические срезы фаз (MAX по колонке среза таблиц), SaveRun
// пишет их в JSONB-колонку phase_snapshots; nil-карта → NULL.
func TestPgMpStatsRepo_PhaseSnapshotsAndRunColumn(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	// Живая тест-БД может содержать строки прошлых смоуков вне маркера
	// TEST-MPS — «таблицы фаз пусты» тут не гарантировать. Проверяем
	// инварианты карты, не зависящие от содержимого: ключи — из реестра
	// фаз P4.1 + P5 + subjects, все значения — даты YYYY-MM-DD (не пустые).
	snaps, err := repo.LoadPhaseSnapshots(ctx)
	if err != nil {
		t.Fatalf("LoadPhaseSnapshots: %v", err)
	}
	validKeys := map[string]bool{
		"subjects": true, "subjects_by_date": true, "items": true, "sellers": true,
		"keywords": true, "categories_list": true, "subject_categories": true,
		"category_daily": true, "category_sellers": true,
		// Фазы D (P5): 4 новых ключа срезов.
		"keyword_frequency": true, "item_keywords": true,
		"item_keyword_positions": true, "item_visibility_daily": true,
	}
	for k, v := range snaps {
		if !validKeys[k] {
			t.Errorf("неизвестный ключ среза %q: %v", k, snaps)
		}
		if _, err := time.Parse("2006-01-02", v); err != nil {
			t.Errorf("значение среза %q не похоже на дату YYYY-MM-DD: %q", k, v)
		}
	}

	// Строка daily с датой в будущем (смоуки будущее не пишут) → срез
	// subjects_by_date становится этой датой: MAX по всей таблице видит её
	// поверх любых строк прошлых смоуков. Raw обязателен — JSONB-колонка.
	dailyAt := time.Now().In(time.FixedZone("MSK", 3*3600)).AddDate(0, 0, 2).Format("2006-01-02")
	raw, _ := json.Marshal(map[string]any{"period": dailyAt})
	if _, err := repo.SaveSubjectDaily(ctx, []mpstats.DailyRow{
		{SubjectID: mpsTestSubjectID, PeriodDate: dailyAt, Raw: raw},
	}); err != nil {
		t.Fatalf("SaveSubjectDaily: %v", err)
	}
	snaps, err = repo.LoadPhaseSnapshots(ctx)
	if err != nil {
		t.Fatalf("LoadPhaseSnapshots: %v", err)
	}
	if got := snaps["subjects_by_date"]; got != dailyAt {
		t.Errorf("subjects_by_date = %q, want %q (карта: %v)", got, dailyAt, snaps)
	}

	// SaveRun с картой срезов → JSONB-колонка; nil → NULL.
	run := mpstats.RunLog{
		StartedAt: time.Now().Add(-time.Minute), FinishedAt: time.Now(),
		PhaseSet: "TEST-MPS-P42", D1: "2026-11-09", D2: dailyAt, Status: "ok",
		PhaseSnapshots: map[string]string{"subjects_by_date": dailyAt, "sellers": dailyAt},
	}
	if err := repo.SaveRun(ctx, run); err != nil {
		t.Fatalf("SaveRun со срезами: %v", err)
	}
	run.PhaseSnapshots = nil
	if err := repo.SaveRun(ctx, run); err != nil {
		t.Fatalf("SaveRun без срезов: %v", err)
	}
	var withSnaps, withoutSnaps int
	var snapsJSON map[string]string
	if err := pool.DB().QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE phase_snapshots IS NOT NULL),
		       count(*) FILTER (WHERE phase_snapshots IS NULL)
		FROM mpstats_runs WHERE phase_set = 'TEST-MPS-P42'`).Scan(&withSnaps, &withoutSnaps); err != nil {
		t.Fatal(err)
	}
	if withSnaps != 1 || withoutSnaps != 1 {
		t.Errorf("phase_snapshots: not-null=%d null=%d, want 1/1", withSnaps, withoutSnaps)
	}
	var snapsRaw []byte
	if err := pool.DB().QueryRow(ctx, `
		SELECT phase_snapshots::text
		FROM mpstats_runs WHERE phase_set = 'TEST-MPS-P42' AND phase_snapshots IS NOT NULL`).
		Scan(&snapsRaw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(snapsRaw, &snapsJSON); err != nil {
		t.Fatalf("phase_snapshots не JSON-объект: %v (%s)", err, snapsRaw)
	}
	if len(snapsJSON) != 2 || snapsJSON["subjects_by_date"] != dailyAt || snapsJSON["sellers"] != dailyAt {
		t.Errorf("phase_snapshots = %v, want {subjects_by_date,sellers}=%s", snapsJSON, dailyAt)
	}
}

// TestPgMpStatsRepo_PhaseDKeywordFrequency — фаза D1 (P5): upsert ряда слова,
// TTL-гейт KeywordFrequencyStaleSince (MAX(fetched_at) per word), seed из
// снапшотов P3 (свежайший срез предмета, ROW_NUMBER по count desc).
func TestPgMpStatsRepo_PhaseDKeywordFrequency(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	// До записи слово stale (строки нет).
	stale, err := repo.KeywordFrequencyStaleSince(ctx,
		[]string{"TEST-MPS-D1-перчатки", "TEST-MPS-D1-нет-строки"}, time.Now().Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 2 {
		t.Fatalf("пустая таблица: stale=%v, want оба слова", stale)
	}

	// Ряд слова: 3 точки; fetched_at=now() проставляет upsert.
	rows := []mpstats.KeywordFrequencyRow{
		{Date: "2026-11-23", Frequency: mpstats.NumOf(100)},
		{Date: "2026-11-30", Frequency: mpstats.NumOf(150)},
		{Date: "2026-12-07", Frequency: mpstats.NumOf(200)},
	}
	if n, err := repo.SaveKeywordFrequency(ctx, "TEST-MPS-D1-перчатки", rows); err != nil || n != 3 {
		t.Fatalf("SaveKeywordFrequency: n=%d err=%v", n, err)
	}
	// Идемпотентность: повторная запись — upsert, не дубли.
	if n, err := repo.SaveKeywordFrequency(ctx, "TEST-MPS-D1-перчатки", rows); err != nil || n != 3 {
		t.Fatalf("повтор SaveKeywordFrequency: n=%d err=%v", n, err)
	}
	var cnt int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM mpstats_keyword_frequency WHERE keyword = 'TEST-MPS-D1-перчатки'`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 3 {
		t.Errorf("строк ряда = %d, want 3 (upsert идемпотентен)", cnt)
	}

	// TTL: записанное слово fresh при cutoff=now-7д; второе (без строки) stale.
	stale, err = repo.KeywordFrequencyStaleSince(ctx,
		[]string{"TEST-MPS-D1-перчатки", "TEST-MPS-D1-нет-строки"}, time.Now().Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 1 || stale[0] != "TEST-MPS-D1-нет-строки" {
		t.Errorf("TTL после записи: stale=%v, want только слово без строки", stale)
	}
	// Cutoff в будущем — обе stale (fetched_at < cutoff).
	stale, err = repo.KeywordFrequencyStaleSince(ctx,
		[]string{"TEST-MPS-D1-перчатки"}, time.Now().Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 1 {
		t.Errorf("cutoff в будущем: stale=%v, want слово протухшим", stale)
	}

	// Срез фазы D1 в карте phase_snapshots: MAX(date) ряда тестового слова.
	snaps, err := repo.LoadPhaseSnapshots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := snaps["keyword_frequency"]; got != "2026-12-07" {
		t.Errorf("срез keyword_frequency = %q, want 2026-12-07 (карта: %v)", got, snaps)
	}

	// Seed: свежайший срез предмета P3, топ-2 по count; старый срез не участвует.
	insertKw := func(snapshot string, word string, count int64) {
		raw, _ := json.Marshal(map[string]any{"word": word, "count": count})
		_, err := pool.DB().Exec(ctx, `
			INSERT INTO mpstats_subject_keywords (subject_id, snapshot_date, keyword, count, wb_count, raw)
			VALUES ($1, $2, $3, $4, 0, $5)`,
			mpsTestSubjectID, snapshot, word, count, string(raw))
		if err != nil {
			t.Fatalf("insert seed keyword %s: %v", word, err)
		}
	}
	insertKw("2026-11-01", "TEST-MPS-D1-старое", 999) // старый срез — не участвует
	insertKw("2026-12-07", "TEST-MPS-D1-б", 50)
	insertKw("2026-12-07", "TEST-MPS-D1-а", 100)
	insertKw("2026-12-07", "TEST-MPS-D1-в", 10)
	seed, err := repo.LoadFrequencySeed(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range seed {
		if s.SubjectID == mpsTestSubjectID {
			got = append(got, s.Word)
		}
	}
	if len(got) != 2 || got[0] != "TEST-MPS-D1-а" || got[1] != "TEST-MPS-D1-б" {
		t.Errorf("seed топ-2 по count из свежего среза: %v, want [а, б]", got)
	}
}

// TestPgMpStatsRepo_PhaseDItemKeywords — фаза D2 (P5): фокус из
// public.operational_sales (Σfor_pay нетто, окно sale_date), TTL per SKU,
// снапшоты слов/позиций и поток видимости (auto=0 → ad_* NULL, N1;
// nullable → NULL, R4).
func TestPgMpStatsRepo_PhaseDItemKeywords(t *testing.T) {
	repo, pool := newPgMpStatsTestRepo(t)
	mpsTestReset(t, pool)
	ctx := context.Background()

	// operational_sales: nm1 = +1000 нетто, nm2 = −500 (возврат R*); строка
	// вне окна не участвует. Вставляем маркерные sale_id.
	insertOp := func(saleID string, nm int64, forPay float64, saleDate string) {
		_, err := pool.DB().Exec(ctx, `
			INSERT INTO public.operational_sales (sale_id, sale_date, nm_id, for_pay)
			VALUES ($1, $2, $3, $4)`, saleID, saleDate, nm, forPay)
		if err != nil {
			t.Fatalf("insert operational_sales %s: %v", saleID, err)
		}
	}
	insertOp("TEST-MPS-D2-1", mpsTestD2Nm1, 1000, "2026-12-01 10:00:00")
	insertOp("TEST-MPS-D2-2", mpsTestD2Nm1, -200, "2026-12-02 11:00:00")  // нетто nm1 = 800
	insertOp("TEST-MPS-D2-3", mpsTestD2Nm2, -500, "2026-12-03 12:00:00")  // возврат R*
	insertOp("TEST-MPS-D2-4", mpsTestD2Nm2, 10000, "2026-10-01 00:00:00") // вне окна
	focus, err := repo.LoadFocusSKUs(ctx, 2, "2026-11-10", "2026-12-07")
	if err != nil {
		t.Fatal(err)
	}
	if len(focus) != 2 || focus[0].NmID != mpsTestD2Nm1 || focus[0].Weight != 800 ||
		focus[1].NmID != mpsTestD2Nm2 || focus[1].Weight != -500 {
		t.Fatalf("фокус по Σfor_pay окна: %+v, want nm1=800 (нетто с R*) и nm2=-500 (возврат)", focus)
	}

	// TTL: SKU без снапшота stale.
	stale, err := repo.ItemKeywordsStaleSince(ctx,
		[]int64{mpsTestD2Nm1, mpsTestD2Nm2}, time.Now().Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 2 {
		t.Fatalf("без снапшотов оба stale: %v", stale)
	}

	// Снапшот слов SKU: слово с auto-объектом и слово с auto=0 (N1) +
	// nullable avg_organic_position (R4) + words_total/pages_fetched.
	snap := "2026-12-07"
	adType := "b"
	words := []mpstats.ItemKeywordRow{
		{
			NmID: mpsTestD2Nm1, SnapshotDate: snap, Query: "TEST-MPS слово-объект",
			Count: mpstats.NumOf(100), WBCount: mpstats.NumOf(500), WBClusterCount: mpstats.NumOf(30),
			TotalFound: mpstats.NumOf(2400), AvgPosition: mpstats.NumOf(2), AvgAdPosition: mpstats.NumOf(2),
			AvgOrganicPosition: mpstats.NumPtrOf(5), ResultAvgPosition: mpstats.NumOf(2),
			Opencard: mpstats.NumOf(100), Addtocard: mpstats.NumOf(10), Opentocart: mpstats.NumOf(1),
			Itemwithorder: mpstats.NumOf(3), Conversion: mpstats.NumOf(30), Subjectwithorder: mpstats.NumOf(2),
			WordsTotal: 610, PagesFetched: 2,
			Dates: map[string]mpstats.ItemKeywordDatePoint{
				"2026-12-06": {
					Position: 2, Auto: mpstats.AdAutoOf(50, "b", 3), // объект → ad_*
					OrganicPosition: mpstats.NumPtrOf(119),
					WBCount:         mpstats.NumOf(42316), WBClusterCount: mpstats.NumOf(33),
					TotalFound: mpstats.NumOf(2403), Traffic: mpstats.NumOf(316.3),
				},
			},
		},
		{
			NmID: mpsTestD2Nm1, SnapshotDate: snap, Query: "TEST-MPS слово-ноль",
			Count: mpstats.NumOf(0), AvgPosition: mpstats.NumOf(7), ResultAvgPosition: mpstats.NumOf(7),
			// AvgOrganicPosition не задан → NULL (R4).
			WordsTotal: 610, PagesFetched: 2,
			Dates: map[string]mpstats.ItemKeywordDatePoint{
				"2026-12-06": {
					Position: 7, Auto: mpstats.AdAutoZero(), // auto=0 → ad_* NULL (N1)
				},
			},
		},
	}
	if n, err := repo.SaveItemKeywords(ctx, words); err != nil || n != 2 {
		t.Fatalf("SaveItemKeywords: n=%d err=%v", n, err)
	}

	// Позиции: развёрнутые dates{} слов (обе формы auto).
	pos := []mpstats.ItemKeywordPositionRow{
		{
			NmID: mpsTestD2Nm1, SnapshotDate: snap, Query: "TEST-MPS слово-объект", Date: "2026-12-06",
			Position: mpstats.NumOf(2), AdCPM: mpstats.NumPtrOf(50), AdOriginalPosition: mpstats.NumPtrOf(0),
			AdType: &adType, AdPosition: mpstats.NumPtrOf(3), OrganicPosition: mpstats.NumPtrOf(119),
			WBCount: mpstats.NumOf(42316), WBClusterCount: mpstats.NumOf(33),
			TotalFound: mpstats.NumOf(2403), Traffic: mpstats.NumOf(316.3),
		},
		{
			NmID: mpsTestD2Nm1, SnapshotDate: snap, Query: "TEST-MPS слово-ноль", Date: "2026-12-06",
			Position: mpstats.NumOf(7), // ad_* nil → NULL; organic nil → NULL
		},
	}
	if n, err := repo.SaveItemKeywordPositions(ctx, pos); err != nil || n != 2 {
		t.Fatalf("SaveItemKeywordPositions: n=%d err=%v", n, err)
	}

	// Поток видимости SKU.
	vis := []mpstats.ItemVisibilityRow{
		{NmID: mpsTestD2Nm1, Date: "2026-12-06", Visibility: mpstats.NumOf(17), Sales: mpstats.NumOf(4),
			Revenue: mpstats.NumOf(31052), Balance: mpstats.NumOf(1060), IsBalanceCapped: mpstats.NumOf(1),
			ClientPrice: mpstats.NumOf(7763), WBCount: mpstats.NumOf(42316), TotalFound: mpstats.NumOf(69612),
			AvgPosition: mpstats.NumOf(168), Traffic: mpstats.NumOf(316.3)},
	}
	if n, err := repo.SaveItemVisibilityDaily(ctx, vis); err != nil || n != 1 {
		t.Fatalf("SaveItemVisibilityDaily: n=%d err=%v", n, err)
	}

	// Сверка NULL-семантики: слово-ноль → ad_* NULL И avg_organic_position NULL;
	// слово-объект → ad_type='b', cpm=50, organic_position=119.
	var n0 int
	if err := pool.DB().QueryRow(ctx, `
		SELECT count(*) FROM mpstats_item_keywords
		WHERE nm_id = $1 AND query = 'TEST-MPS слово-ноль'
		  AND avg_organic_position IS NULL AND words_total = 610 AND pages_fetched = 2`,
		mpsTestD2Nm1).Scan(&n0); err != nil {
		t.Fatal(err)
	}
	if n0 != 1 {
		t.Error("слово-ноль: avg_organic_position обязан быть NULL (R4), words_total/pages_fetched записаны")
	}
	var adTypeDB *string
	var adCPM, adOrigPos, adPos, organicPos *float64
	if err := pool.DB().QueryRow(ctx, `
		SELECT ad_type, ad_cpm, ad_original_position, organic_position
		FROM mpstats_item_keyword_positions
		WHERE nm_id = $1 AND query = 'TEST-MPS слово-объект'`,
		mpsTestD2Nm1).Scan(&adTypeDB, &adCPM, &adOrigPos, &organicPos); err != nil {
		t.Fatal(err)
	}
	if adTypeDB == nil || *adTypeDB != "b" || adCPM == nil || *adCPM != 50 || organicPos == nil || *organicPos != 119 {
		t.Errorf("позиция auto-объекта: type=%v cpm=%v organic=%v", adTypeDB, adCPM, organicPos)
	}
	if err := pool.DB().QueryRow(ctx, `
		SELECT ad_type, ad_cpm, ad_original_position, ad_position, organic_position
		FROM mpstats_item_keyword_positions
		WHERE nm_id = $1 AND query = 'TEST-MPS слово-ноль'`,
		mpsTestD2Nm1).Scan(&adTypeDB, &adCPM, &adOrigPos, &adPos, &organicPos); err != nil {
		t.Fatal(err)
	}
	if adTypeDB != nil || adCPM != nil || adOrigPos != nil || adPos != nil || organicPos != nil {
		t.Errorf("позиция auto=0: ВСЕ ad_* и organic NULL (N1): type=%v cpm=%v orig=%v pos=%v org=%v",
			adTypeDB, adCPM, adOrigPos, adPos, organicPos)
	}

	// TTL: снапшот сегодняшний → SKU fresh при cutoff=now-7д.
	stale, err = repo.ItemKeywordsStaleSince(ctx,
		[]int64{mpsTestD2Nm1, mpsTestD2Nm2}, time.Now().Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 1 || stale[0] != mpsTestD2Nm2 {
		t.Errorf("TTL после снапшота: stale=%v, want только nm2", stale)
	}

	// Срезы фаз D2: 3 ключа таблиц этого теста (ключ keyword_frequency
	// проверяется в тесте D1 — reset между тестами чистит его данные).
	snaps, err := repo.LoadPhaseSnapshots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"item_keywords", "item_keyword_positions", "item_visibility_daily"} {
		if _, ok := snaps[k]; !ok {
			t.Errorf("срез фазы %q отсутствует (карта: %v)", k, snaps)
		}
	}
	if snaps["item_keywords"] != snap || snaps["item_visibility_daily"] != "2026-12-06" {
		t.Errorf("срезы D: item_keywords=%v visibility=%v, want %s/2026-12-06",
			snaps["item_keywords"], snaps["item_visibility_daily"], snap)
	}

	// SaveRun: 6 новых счётчиков D пишутся (NOT NULL значений не требуем —
	// колонки NULL-able для строк до P5; здесь просто INSERT со значениями).
	if err := repo.SaveRun(ctx, mpstats.RunLog{
		StartedAt: time.Now().Add(-time.Minute), FinishedAt: time.Now(),
		PhaseSet: "TEST-MPS-P42", D1: "2026-11-10", D2: snap, Status: "ok",
		KeywordWords: 1, KeywordFreqRows: 3, ItemSkus: 1,
		ItemKeywordRows: 2, ItemKeywordPosRows: 2, ItemVisibilityRows: 1,
	}); err != nil {
		t.Fatalf("SaveRun со счётчиками D: %v", err)
	}
	var kwWords, itemSkus *int
	if err := pool.DB().QueryRow(ctx, `
		SELECT keyword_words, item_skus FROM mpstats_runs
		WHERE phase_set = 'TEST-MPS-P42' AND keyword_words IS NOT NULL`,
	).Scan(&kwWords, &itemSkus); err != nil {
		t.Fatal(err)
	}
	if kwWords == nil || *kwWords != 1 || itemSkus == nil || *itemSkus != 1 {
		t.Errorf("счётчики D в журнале: kw_words=%v item_skus=%v", kwWords, itemSkus)
	}
}
