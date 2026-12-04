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
