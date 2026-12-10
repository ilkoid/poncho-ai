package postgres

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ilkoid/poncho-ai/pkg/mpstatsozon"
)

// ============================================================================
// Unit tests (no DB) — guard the Ozon-branch insert contracts.
//
// BuildMultiRowInsert generates $1..$(rows*cols) placeholders from the literal
// cols passed to ozonSaveRows. A mismatch between that literal and the column
// list of the matching INSERT prefix is a runtime PG error ("INSERT has
// more/fewer expressions than target columns") that only surfaces on the first
// real insert. Mirrors TestPgWbscraperInsertColCounts; countColumns lives in
// wbscraper_repo_test.go and is reused as-is.
// ============================================================================

// TestPgMpStatsOzonInsertColCounts verifies every Ozon INSERT prefix's column
// count matches both the cols literal passed to ozonSaveRows and the DDL column
// count of the table. If you add/drop a column in a prefix, update BOTH the
// prefix AND the literal/schema at once.
func TestPgMpStatsOzonInsertColCounts(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		want   int // schema columns (audit 09.12: niches=42, subjects=4, daily=19, items=52, sellers=26, keywords=10, runs=19; O4: runs=23)
	}{
		{"ozon_mpstats_niches", insertOzonNichesPrefixSQL, 42},
		{"ozon_mpstats_niche_subjects", insertOzonNicheSubjectsPrefixSQL, 4},
		{"ozon_mpstats_niche_daily", insertOzonNicheDailyPrefixSQL, 19},
		{"ozon_mpstats_niche_items", insertOzonNicheItemsPrefixSQL, 52},
		{"ozon_mpstats_niche_sellers", insertOzonNicheSellersPrefixSQL, 26},
		{"ozon_mpstats_niche_keywords", insertOzonNicheKeywordsPrefixSQL, 10},
		{"ozon_mpstats_categories", insertOzonCategoriesPrefixSQL, 12},
		{"ozon_mpstats_niche_categories", insertOzonNicheCategoriesPrefixSQL, 45},
		{"ozon_mpstats_category_daily", insertOzonCategoryDailyPrefixSQL, 22},
		{"ozon_mpstats_category_sellers", insertOzonCategorySellersPrefixSQL, 26},
		{"ozon_mpstats_keyword_frequency", insertOzonKeywordFrequencyPrefixSQL, 4},
		{"ozon_mpstats_item_keywords", insertOzonItemKeywordsPrefixSQL, 13},
		{"ozon_mpstats_runs", insertOzonRunsPrefixSQL, 28},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := countColumns(t, c.prefix); got != c.want {
				t.Errorf("%s: prefix has %d columns but schema/colCount literal = %d — "+
					"BuildMultiRowInsert will generate wrong $N placeholders → "+
					"runtime SQL error on first insert", c.name, got, c.want)
			}
		})
	}
}

// TestPgMpStatsOzonColCountLiterals verifies the package-level cols constants
// (passed to ozonSaveRows) equal the same schema counts. A silent drift between
// the prefix and its literal constant is caught by the test above; this test
// pins the constants themselves.
func TestPgMpStatsOzonColCountLiterals(t *testing.T) {
	if ozonNichesCols != 42 {
		t.Errorf("ozonNichesCols = %d, want 42", ozonNichesCols)
	}
	if ozonNicheDailyCols != 19 {
		t.Errorf("ozonNicheDailyCols = %d, want 19", ozonNicheDailyCols)
	}
	if ozonNicheItemsCols != 52 {
		t.Errorf("ozonNicheItemsCols = %d, want 52", ozonNicheItemsCols)
	}
	if ozonNicheSellersCols != 26 {
		t.Errorf("ozonNicheSellersCols = %d, want 26", ozonNicheSellersCols)
	}
	if ozonNicheKeywordsCols != 10 {
		t.Errorf("ozonNicheKeywordsCols = %d, want 10", ozonNicheKeywordsCols)
	}
	// O4: категорийный контур.
	if ozonCategoriesCols != 12 {
		t.Errorf("ozonCategoriesCols = %d, want 12", ozonCategoriesCols)
	}
	if ozonNicheCategoriesCols != 45 {
		t.Errorf("ozonNicheCategoriesCols = %d, want 45", ozonNicheCategoriesCols)
	}
	if ozonCategoryDailyCols != 22 {
		t.Errorf("ozonCategoryDailyCols = %d, want 22", ozonCategoryDailyCols)
	}
	if ozonCategorySellersCols != 26 {
		t.Errorf("ozonCategorySellersCols = %d, want 26", ozonCategorySellersCols)
	}
	// O5: блок D.
	if ozonKeywordFrequencyCols != 4 {
		t.Errorf("ozonKeywordFrequencyCols = %d, want 4", ozonKeywordFrequencyCols)
	}
	if ozonItemKeywordsCols != 13 {
		t.Errorf("ozonItemKeywordsCols = %d, want 13", ozonItemKeywordsCols)
	}
}

// TestBuildOzonRunArgs_NilDisabled — nil PhasesDisabled (набор без скипов)
// должен уходить в phases_disabled TEXT[] NOT NULL как пустой массив, не SQL
// NULL; аргументов ровно 28 (по числу колонок INSERT). O4-счётчики стоят
// между keyword_rows (args[15]) и errors: categories_rows=16,
// niche_category_rows=17, category_daily_rows=18, category_seller_rows=19;
// O5-счётчики args[20..24]; errors=args[25], status=args[26], error=args[27].
func TestBuildOzonRunArgs_NilDisabled(t *testing.T) {
	args := buildOzonRunArgs(mpstatsozon.RunLog{
		StartedAt:    "2026-12-09T11:00:00+03:00",
		FinishedAt:   "2026-12-09T11:01:00+03:00",
		SnapshotDate: "2026-12-08",
		WindowD1:     "2026-11-11",
		WindowD2:     "2026-12-08",
		PhaseSet:     "full",
		Status:       "ok",
	})
	if len(args) != 28 {
		t.Fatalf("args = %d, want 28", len(args))
	}
	disabled, ok := args[6].([]string)
	if !ok {
		t.Fatalf("args[6] = %T, want []string (phases_disabled)", args[6])
	}
	if disabled == nil {
		t.Error("phases_disabled = nil: pgx отправит SQL NULL → NOT NULL violation на записи журнала")
	}
	if len(disabled) != 0 {
		t.Errorf("phases_disabled = %v, want пусто", disabled)
	}

	// Непустой список проходит как есть (порядок сохраняется).
	args = buildOzonRunArgs(mpstatsozon.RunLog{PhasesDisabled: []string{"niche_items", "niches_by_date"}})
	got, ok := args[6].([]string)
	if !ok || len(got) != 2 || got[0] != "niche_items" || got[1] != "niches_by_date" {
		t.Errorf("phases_disabled = %v, want [niche_items niches_by_date]", args[6])
	}

	// seller_rows — позиция 14, между item_rows и errors.
	args = buildOzonRunArgs(mpstatsozon.RunLog{SellerRows: 400})
	if args[14] != 400 {
		t.Errorf("args[14] = %v (%T), want 400 (seller_rows)", args[14], args[14])
	}

	// keyword_rows — позиция 15, между seller_rows и O4-счётчиками.
	args = buildOzonRunArgs(mpstatsozon.RunLog{KeywordRows: 2000})
	if args[15] != 2000 {
		t.Errorf("args[15] = %v (%T), want 2000 (keyword_rows)", args[15], args[15])
	}
	if args[25] != 0 {
		t.Errorf("args[25] = %v (%T), want 0 (errors после O5-счётчиков)", args[25], args[25])
	}
}

// TestBuildOzonRunArgs_KeywordPositions — O5-счётчики журнала стоят на
// позициях 20..24 (между category_seller_rows и errors); перестановка ловится
// здесь, а не живым INSERT.
func TestBuildOzonRunArgs_KeywordPositions(t *testing.T) {
	args := buildOzonRunArgs(mpstatsozon.RunLog{
		KeywordWords:            50,
		KeywordFreqRows:         7400,
		ItemKeywordSkus:         100,
		ItemKeywordRows:         33000,
		ItemKeywordPositionRows: 174300,
		Errors:                  1,
		Status:                  "errors",
	})
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{20, 50, "keyword_words"},
		{21, 7400, "keyword_freq_rows"},
		{22, 100, "item_keyword_skus"},
		{23, 33000, "item_keyword_rows"},
		{24, 174300, "item_keyword_position_rows"},
		{25, 1, "errors"},
		{26, "errors", "status"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)",
				c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
}

// TestBuildOzonRunArgs_CategoryPositions — O4-счётчики журнала стоят на
// позициях 16..19 (между keyword_rows и errors); перестановка ловится здесь,
// а не живым INSERT.
func TestBuildOzonRunArgs_CategoryPositions(t *testing.T) {
	args := buildOzonRunArgs(mpstatsozon.RunLog{
		CategoryRows:       6303,
		CategoryNicheRows:  600,
		CategoryDailyRows:  28,
		CategorySellerRows: 21,
		Errors:             2,
		Status:             "errors",
	})
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{16, 6303, "categories_rows"},
		{17, 600, "niche_category_rows"},
		{18, 28, "category_daily_rows"},
		{19, 21, "category_seller_rows"},
		{25, 2, "errors"},
		{26, "errors", "status"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)",
				c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
}

// TestDedupNicheSellerRows_KeepsZeroSellerID — seller_id=0 («Озон», live
// position=17) НЕ отбрасывается; без id / отрицательный id / пустые ключи —
// отбрасываются; дубликат ключа считается (SaveNicheSellers вернёт ошибку).
func TestDedupNicheSellerRows_KeepsZeroSellerID(t *testing.T) {
	ozon := mpstatsozon.NicheSellerRow{NicheID: 7530, SnapshotDate: "2026-12-08", SellerID: 0, SellerIDPresent: true}

	dedup, dup := dedupNicheSellerRows([]mpstatsozon.NicheSellerRow{ozon})
	if len(dedup) != 1 || dup != 0 {
		t.Fatalf("seller_id=0: len=%d dup=%d, want 1/0", len(dedup), dup)
	}

	noID := mpstatsozon.NicheSellerRow{NicheID: 7530, SnapshotDate: "2026-12-08", SellerID: 0}
	if dedup, _ = dedupNicheSellerRows([]mpstatsozon.NicheSellerRow{noID}); len(dedup) != 0 {
		t.Errorf("строка без id (SellerIDPresent=false) не должна сохраняться: %+v", dedup)
	}

	neg := mpstatsozon.NicheSellerRow{NicheID: 7530, SnapshotDate: "2026-12-08", SellerID: -1, SellerIDPresent: true}
	if dedup, _ = dedupNicheSellerRows([]mpstatsozon.NicheSellerRow{neg}); len(dedup) != 0 {
		t.Errorf("отрицательный seller_id не должен сохраняться: %+v", dedup)
	}

	dedup, dup = dedupNicheSellerRows([]mpstatsozon.NicheSellerRow{ozon, ozon})
	if len(dedup) != 1 || dup != 1 {
		t.Errorf("дубликат ключа: len=%d dup=%d, want 1/1", len(dedup), dup)
	}

	noDate := mpstatsozon.NicheSellerRow{NicheID: 7530, SellerID: 5, SellerIDPresent: true}
	noNiche := mpstatsozon.NicheSellerRow{SnapshotDate: "2026-12-08", SellerID: 5, SellerIDPresent: true}
	if dedup, _ = dedupNicheSellerRows([]mpstatsozon.NicheSellerRow{noDate, noNiche}); len(dedup) != 0 {
		t.Errorf("пустые ключи не должны сохраняться: %+v", dedup)
	}

	mixed := []mpstatsozon.NicheSellerRow{
		ozon,
		{NicheID: 7530, SnapshotDate: "2026-12-08", SellerID: 5, SellerIDPresent: true},
		{NicheID: 7545, SnapshotDate: "2026-12-08", SellerID: 0, SellerIDPresent: true},
		{NicheID: 7545, SnapshotDate: "2026-12-08", SellerID: 6, SellerIDPresent: true},
	}
	if dedup, dup = dedupNicheSellerRows(mixed); len(dedup) != 4 || dup != 0 {
		t.Errorf("смешанный набор: len=%d dup=%d, want 4/0", len(dedup), dup)
	}
}

// TestBuildOzonNicheSellerArgs_Order — порядок и типы 26 аргументов INSERT:
// перестановка position/seller_id или balance/balance_price ловится здесь,
// а не живым INSERT.
func TestBuildOzonNicheSellerArgs_Order(t *testing.T) {
	raw := []byte(`{"id":0}`)
	rows := []mpstatsozon.NicheSellerRow{{
		NicheID:         7530,
		SnapshotDate:    "2026-12-08",
		SellerID:        0,
		SellerIDPresent: true,
		Position:        mpstatsozon.NumOf(17),
		Name:            "Озон",
		Items:           mpstatsozon.NumOf(4998),
		Revenue:         mpstatsozon.NumOf(105969244),
		Rating:          mpstatsozon.NumOf(4.9),
		Comments:        mpstatsozon.NumOf(674.6),
		Raw:             raw,
	}}
	n, args := buildOzonNicheSellerArgs(rows)
	if n != 1 || len(args) != 26 {
		t.Fatalf("n=%d len(args)=%d, want 1/26", n, len(args))
	}
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{0, int64(7530), "niche_id"},
		{1, "2026-12-08", "snapshot_date"},
		{2, int64(0), "seller_id"},
		{3, int64(17), "position"},
		{4, "Озон", "name"},
		{5, "", "ogrn"},
		{14, float64(105969244), "revenue"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)", c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
	rawArg, ok := args[25].([]byte)
	if !ok || string(rawArg) != `{"id":0}` {
		t.Errorf("args[25] = %v, want raw JSONB []byte", args[25])
	}
}

// TestBuildOzonNicheKeywordArgs_Order — порядок и типы 10 аргументов INSERT
// (niche_id, snapshot_date, word, count, wb_count, items_count, efficiency,
// period_start, period_end, raw): перестановка count/items_count или
// period_start/period_end ловится здесь, а не живым INSERT.
func TestBuildOzonNicheKeywordArgs_Order(t *testing.T) {
	raw := []byte(`{"word":"куртка мужская зимняя","count":193147,"efficiency":16095}`)
	rows := []mpstatsozon.NicheKeywordRow{{
		NicheID:      7530,
		SnapshotDate: "2026-12-08",
		PeriodStart:  "2026-11-11",
		PeriodEnd:    "2026-12-08",
		Word:         "куртка мужская зимняя",
		Count:        mpstatsozon.NumOf(193147),
		WBCount:      mpstatsozon.NumOf(0),
		ItemsCount:   mpstatsozon.NumOf(12),
		Efficiency:   mpstatsozon.NumOf(16095.58),
		Raw:          raw,
	}}
	n, args := buildOzonNicheKeywordArgs(rows)
	if n != 1 || len(args) != 10 {
		t.Fatalf("n=%d len(args)=%d, want 1/10", n, len(args))
	}
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{0, int64(7530), "niche_id"},
		{1, "2026-12-08", "snapshot_date"},
		{2, "куртка мужская зимняя", "word"},
		{3, int64(193147), "count"},
		{4, int64(0), "wb_count"},
		{5, int64(12), "items_count"},
		{6, float64(16095.58), "efficiency"},
		{7, "2026-11-11", "period_start"},
		{8, "2026-12-08", "period_end"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)", c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
	rawArg, ok := args[9].([]byte)
	if !ok || string(rawArg) != string(raw) {
		t.Errorf("args[9] = %v, want raw JSONB []byte", args[9])
	}
}

// TestSaveNicheKeywords_GuardsWithoutDB — guard-ветки репозитория до
// транзакции/DELETE: пустой срез и срез из одних пробельных word → (0, nil)
// без паники на nil pool (иначе снапшот затирался бы пустым набором);
// строка с чужими niche_id/snapshot_date — ошибка до обращения к pool
// (DELETE одной области + INSERT чужой = потеря данных). Вторая линия
// защиты repo-уровня, независимо от Downloader.
func TestSaveNicheKeywords_GuardsWithoutDB(t *testing.T) {
	repo := NewPgMpStatsOzonRepo(nil)
	ctx := context.Background()

	if n, err := repo.SaveNicheKeywords(ctx, 7530, "2026-12-08", nil); err != nil || n != 0 {
		t.Fatalf("пустой срез: n=%d err=%v, want 0/nil", n, err)
	}
	blank := []mpstatsozon.NicheKeywordRow{
		{NicheID: 7530, SnapshotDate: "2026-12-08", Word: "   ", Count: mpstatsozon.NumOf(1)},
		{NicheID: 7530, SnapshotDate: "2026-12-08", Word: "", Count: mpstatsozon.NumOf(1)},
	}
	if n, err := repo.SaveNicheKeywords(ctx, 7530, "2026-12-08", blank); err != nil || n != 0 {
		t.Fatalf("только blank word: n=%d err=%v, want 0/nil (post-dedup guard)", n, err)
	}

	foreignNiche := []mpstatsozon.NicheKeywordRow{
		{NicheID: 7545, SnapshotDate: "2026-12-08", Word: "куртка"},
	}
	if _, err := repo.SaveNicheKeywords(ctx, 7530, "2026-12-08", foreignNiche); err == nil {
		t.Error("чужой niche_id должен быть ошибкой до tx/DELETE")
	}
	foreignDate := []mpstatsozon.NicheKeywordRow{
		{NicheID: 7530, SnapshotDate: "2026-12-07", Word: "куртка"},
	}
	if _, err := repo.SaveNicheKeywords(ctx, 7530, "2026-12-08", foreignDate); err == nil {
		t.Error("чужой snapshot_date должен быть ошибкой до tx/DELETE")
	}
}

// TestPgMpStatsOzonRunsPlaceholderCount — число $N в VALUES журнала равно
// числу аргументов buildOzonRunArgs (19), индексы — ровно 1..N без дыр и
// повторов. countColumns считает только список колонок и пропустил бы
// забытый $19 — такой SQL упал бы на первом же SaveRun (runtime).
func TestPgMpStatsOzonRunsPlaceholderCount(t *testing.T) {
	re := regexp.MustCompile(`\$(\d+)`)
	matches := re.FindAllStringSubmatch(insertOzonRunsPrefixSQL, -1)
	want := len(buildOzonRunArgs(mpstatsozon.RunLog{}))
	if len(matches) != want {
		t.Fatalf("плейсхолдеров $N = %d, аргументов = %d — забытый $N даст runtime-ошибку первого SaveRun",
			len(matches), want)
	}
	seen := make(map[int]bool, len(matches))
	for _, m := range matches {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("parse %q: %v", m[0], err)
		}
		if n < 1 || n > want {
			t.Errorf("%s вне диапазона 1..%d", m[0], want)
		}
		if seen[n] {
			t.Errorf("%s повторяется", m[0])
		}
		seen[n] = true
	}
}

// ============================================================================
// O4: категорийный контур — контракты INSERT, дедуп, области замены.
// ============================================================================

// TestBuildOzonCategoryArgs_Order — порядок и типы 12 аргументов справочника
// категорий (category_path, revenue, revenue_previous, sales, sales_previous,
// items, items_previous, items_with_sales, brands, sellers, snapshot_date, raw).
func TestBuildOzonCategoryArgs_Order(t *testing.T) {
	raw := []byte(`{"name":"Одежда/Женская одежда","revenue":27323941976}`)
	rows := []mpstatsozon.CategoryRow{{
		Path:            "Одежда/Женская одежда",
		Revenue:         mpstatsozon.NumOf(27323941976),
		RevenuePrevious: mpstatsozon.NumOf(26000000000),
		Sales:           mpstatsozon.NumOf(21275919),
		SalesPrevious:   mpstatsozon.NumOf(21464731),
		Items:           mpstatsozon.NumOf(17112784),
		ItemsPrevious:   mpstatsozon.NumOf(15544349),
		ItemsWithSales:  mpstatsozon.NumOf(1724972),
		Brands:          mpstatsozon.NumOf(29062),
		Sellers:         mpstatsozon.NumOf(170541),
		SnapshotDate:    "2026-12-08",
		Raw:             raw,
	}}
	n, args := buildOzonCategoryArgs(rows)
	if n != 1 || len(args) != 12 {
		t.Fatalf("n=%d len(args)=%d, want 1/12", n, len(args))
	}
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{0, "Одежда/Женская одежда", "category_path"},
		{1, float64(27323941976), "revenue"},
		{2, float64(26000000000), "revenue_previous"},
		{3, int64(21275919), "sales"},
		{4, int64(21464731), "sales_previous"},
		{5, int64(17112784), "items"},
		{6, int64(15544349), "items_previous"},
		{7, int64(1724972), "items_with_sales"},
		{8, int64(29062), "brands"},
		{9, int64(170541), "sellers"},
		{10, "2026-12-08", "snapshot_date"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)",
				c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
	rawArg, ok := args[11].([]byte)
	if !ok || string(rawArg) != string(raw) {
		t.Errorf("args[11] = %v, want raw JSONB []byte", args[11])
	}
}

// TestBuildOzonCategoryNicheArgs_Order — порядок и типы 45 аргументов моста
// категория→ниши; nullable-поля (avg_price_with_sells/median_price_with_sells/
// rating/rating_with_sells/comments) уходят через Ptr(): nil = SQL NULL.
func TestBuildOzonCategoryNicheArgs_Order(t *testing.T) {
	raw := []byte(`{"id":7530,"revenue_percent":97.49,"graph":[1,2]}`)
	rows := []mpstatsozon.CategoryNicheRow{{
		CategoryPath:    "Одежда/Женская одежда",
		SnapshotDate:    "2026-12-08",
		PeriodStart:     "2026-11-11",
		PeriodEnd:       "2026-12-08",
		NicheID:         7530,
		Rank:            1,
		Name:            "Куртки и пуховики женские",
		RevenuePercent:  mpstatsozon.NumOf(97.49),
		Revenue:         mpstatsozon.NumOf(10533245184),
		AvgPrice:        mpstatsozon.NumOf(7851.17),
		MedianPrice:     mpstatsozon.NumOf(3181.5),
		TurnoverInDays:  mpstatsozon.NumOf(82.17),
		RatingWithSells: mpstatsozon.NullableNumOf(486.35),
		Raw:             raw,
	}}
	n, args := buildOzonCategoryNicheArgs(rows)
	if n != 1 || len(args) != 45 {
		t.Fatalf("n=%d len(args)=%d, want 1/45", n, len(args))
	}
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{0, "Одежда/Женская одежда", "category_path"},
		{1, "2026-12-08", "snapshot_date"},
		{2, int64(7530), "niche_id"},
		{3, 1, "rank"},
		{4, "2026-11-11", "period_start"},
		{5, "2026-12-08", "period_end"},
		{6, "Куртки и пуховики женские", "name"},
		{7, float64(97.49), "revenue_percent"},
		{11, float64(10533245184), "revenue"},
		{32, float64(7851.17), "avg_price"},
		{38, float64(3181.5), "median_price"},
		{43, float64(82.17), "turnover_in_days"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)",
				c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
	// NULL-поля (avg_price_with_sells=33, median_price_with_sells=39,
	// rating=40, comments=42): *float64(nil), не голый nil и не 0.
	for _, idx := range []int{33, 39, 40, 42} {
		p, ok := args[idx].(*float64)
		if !ok || p != nil {
			t.Errorf("args[%d] = %v (%T), want *float64(nil) → SQL NULL", idx, args[idx], args[idx])
		}
	}
	// Заданное nullable-значение — указатель на число.
	if p, ok := args[41].(*float64); !ok || p == nil || *p != 486.35 {
		t.Errorf("args[41] (rating_with_sells) = %v, want *486.35", args[41])
	}
	rawArg, ok := args[44].([]byte)
	if !ok || string(rawArg) != string(raw) {
		t.Errorf("args[44] = %v, want raw JSONB []byte", args[44])
	}
}

// TestBuildOzonCategoryDailyArgs_Order — порядок и типы 22 аргументов
// недельного бакета (coverage_days/window_* идут сразу после period_date).
func TestBuildOzonCategoryDailyArgs_Order(t *testing.T) {
	raw := []byte(`{"period":"2026-12-07","revenue":206747485}`)
	rows := []mpstatsozon.CategoryDailyRow{{
		CategoryPath:     "Одежда/Женская одежда",
		PeriodDate:       "2026-12-07",
		CoverageDays:     2,
		WindowD1:         "2026-11-11",
		WindowD2:         "2026-12-08",
		Balance:          mpstatsozon.NumOf(166526401),
		BalancePrice:     mpstatsozon.NumOf(500000000),
		AvgPrice:         mpstatsozon.NumOf(2888.05),
		AvgSalePrice:     mpstatsozon.NumOf(1430.08),
		Items:            mpstatsozon.NumOf(1385765),
		ItemsWithSells:   mpstatsozon.NumOf(47120),
		Brands:           mpstatsozon.NumOf(27000),
		BrandsWithSells:  mpstatsozon.NumOf(11000),
		Sellers:          mpstatsozon.NumOf(118052),
		SellersWithSells: mpstatsozon.NumOf(15508),
		Sales:            mpstatsozon.NumOf(1434482),
		SalesEstimated:   mpstatsozon.NumOf(1147586),
		Revenue:          mpstatsozon.NumOf(206747485),
		RevenueEstimated: mpstatsozon.NumOf(168560678),
		Comments:         mpstatsozon.NumOf(511.75),
		Rating:           mpstatsozon.NumOf(468.28),
		Raw:              raw,
	}}
	n, args := buildOzonCategoryDailyArgs(rows)
	if n != 1 || len(args) != 22 {
		t.Fatalf("n=%d len(args)=%d, want 1/22", n, len(args))
	}
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{0, "Одежда/Женская одежда", "category_path"},
		{1, "2026-12-07", "period_date"},
		{2, 2, "coverage_days"},
		{3, "2026-11-11", "window_d1"},
		{4, "2026-12-08", "window_d2"},
		{5, int64(166526401), "balance"},
		{6, float64(500000000), "balance_price"},
		{7, float64(2888.05), "avg_price"},
		{8, float64(1430.08), "avg_sale_price"},
		{9, int64(1385765), "items"},
		{10, int64(47120), "items_with_sells"},
		{11, int64(27000), "brands"},
		{12, int64(11000), "brands_with_sells"},
		{13, int64(118052), "sellers"},
		{14, int64(15508), "sellers_with_sells"},
		{15, int64(1434482), "sales"},
		{16, int64(1147586), "sales_estimated"},
		{17, float64(206747485), "revenue"},
		{18, float64(168560678), "revenue_estimated"},
		{19, float64(511.75), "comments"},
		{20, float64(468.28), "rating"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)",
				c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
	rawArg, ok := args[21].([]byte)
	if !ok || string(rawArg) != string(raw) {
		t.Errorf("args[21] = %v, want raw JSONB []byte", args[21])
	}
}

// TestBuildOzonCategorySellerArgs_Order — порядок и типы 26 аргументов
// продавца категории.
func TestBuildOzonCategorySellerArgs_Order(t *testing.T) {
	raw := []byte(`{"id":7984,"position":1,"graph":[1,2]}`)
	rows := []mpstatsozon.CategorySellerRow{{
		CategoryPath:    "Одежда/Женская одежда",
		SnapshotDate:    "2026-12-08",
		SellerID:        7984,
		SellerIDPresent: true,
		Position:        mpstatsozon.NumOf(1),
		Name:            "ELECTRONIC ECOSYSTEMS",
		OGRN:            "1177746271196",
		Items:           mpstatsozon.NumOf(280),
		Revenue:         mpstatsozon.NumOf(72671285),
		Balance:         mpstatsozon.NumOf(4049),
		BalancePrice:    mpstatsozon.NumOf(71176295),
		AvgPrice:        mpstatsozon.NumOf(14268.06),
		Rating:          mpstatsozon.NumOf(485.27),
		Comments:        mpstatsozon.NumOf(399.69),
		Raw:             raw,
	}}
	n, args := buildOzonCategorySellerArgs(rows)
	if n != 1 || len(args) != 26 {
		t.Fatalf("n=%d len(args)=%d, want 1/26", n, len(args))
	}
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{0, "Одежда/Женская одежда", "category_path"},
		{1, "2026-12-08", "snapshot_date"},
		{2, int64(7984), "seller_id"},
		{3, int64(1), "position"},
		{4, "ELECTRONIC ECOSYSTEMS", "name"},
		{5, "1177746271196", "ogrn"},
		{6, int64(280), "items"},
		{14, float64(72671285), "revenue"},
		{20, int64(4049), "balance"},
		{21, float64(71176295), "balance_price"},
		{22, float64(14268.06), "avg_price"},
		{23, float64(485.27), "rating"},
		{24, float64(399.69), "comments"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)",
				c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
	rawArg, ok := args[25].([]byte)
	if !ok || string(rawArg) != string(raw) {
		t.Errorf("args[25] = %v, want raw JSONB []byte", args[25])
	}
}

// TestInsertOzonCategoryDaily_NonShrink — upsert daily НЕ уменьшает покрытие:
// WHERE-условие по coverage_days обязано быть в тексте конфликт-клаузы
// (иначе ежедневный скользящий d1 перезапишет неделю фрагментом).
func TestInsertOzonCategoryDaily_NonShrink(t *testing.T) {
	const want = "WHERE EXCLUDED.coverage_days >= raw.ozon_mpstats_category_daily.coverage_days"
	if !strings.Contains(insertOzonCategoryDailyOnConflictSQL, want) {
		t.Fatalf("insertOzonCategoryDailyOnConflictSQL без non-shrink guard %q:\n%s",
			want, insertOzonCategoryDailyOnConflictSQL)
	}
	for _, col := range []string{
		"coverage_days      = EXCLUDED.coverage_days",
		"window_d1          = EXCLUDED.window_d1",
		"window_d2          = EXCLUDED.window_d2",
	} {
		if !strings.Contains(insertOzonCategoryDailyOnConflictSQL, col) {
			t.Errorf("конфликт-клауза не обновляет %q", col)
		}
	}
}

// TestSaveCategoryNiches_Guards — guard-ветки до транзакции: пустой набор →
// (0, nil) без DELETE; чужая область и дубликат niche_id — ошибки (второй
// рубеж; Downloader уже считает дубли в Errors).
func TestSaveCategoryNiches_Guards(t *testing.T) {
	repo := NewPgMpStatsOzonRepo(nil)
	ctx := context.Background()
	const path, date = "Одежда/Женская одежда", "2026-12-08"

	if n, err := repo.SaveCategoryNiches(ctx, path, date, nil); err != nil || n != 0 {
		t.Fatalf("пустой набор: n=%d err=%v, want 0/nil", n, err)
	}
	foreign := []mpstatsozon.CategoryNicheRow{{CategoryPath: "Одежда", SnapshotDate: date, NicheID: 1}}
	if _, err := repo.SaveCategoryNiches(ctx, path, date, foreign); err == nil {
		t.Error("чужая category_path должна быть ошибкой до tx/DELETE")
	}
	foreignDate := []mpstatsozon.CategoryNicheRow{{CategoryPath: path, SnapshotDate: "2026-12-07", NicheID: 1}}
	if _, err := repo.SaveCategoryNiches(ctx, path, date, foreignDate); err == nil {
		t.Error("чужой snapshot_date должен быть ошибкой до tx/DELETE")
	}
	dup := []mpstatsozon.CategoryNicheRow{
		{CategoryPath: path, SnapshotDate: date, NicheID: 7530},
		{CategoryPath: path, SnapshotDate: date, NicheID: 7530},
	}
	if _, err := repo.SaveCategoryNiches(ctx, path, date, dup); err == nil {
		t.Error("дубликат niche_id должен быть ошибкой до tx/DELETE")
	}
}

// TestSaveCategorySellers_Guards — guard-ветки до транзакции: пустой набор →
// (0, nil); разные области в одном вызове — ошибка; дубликат seller_id —
// ошибка; seller_id=0 валиден («Озон» не встретился, но 0 не отбрасывается).
func TestSaveCategorySellers_Guards(t *testing.T) {
	repo := NewPgMpStatsOzonRepo(nil)
	ctx := context.Background()
	const path, date = "Одежда/Женская одежда", "2026-12-08"

	if n, err := repo.SaveCategorySellers(ctx, nil); err != nil || n != 0 {
		t.Fatalf("пустой набор: n=%d err=%v, want 0/nil", n, err)
	}
	mixed := []mpstatsozon.CategorySellerRow{
		{CategoryPath: path, SnapshotDate: date, SellerID: 1, SellerIDPresent: true},
		{CategoryPath: "Одежда", SnapshotDate: date, SellerID: 2, SellerIDPresent: true},
	}
	if _, err := repo.SaveCategorySellers(ctx, mixed); err == nil {
		t.Error("строки разных областей должны быть ошибкой до tx/DELETE")
	}
	dup := []mpstatsozon.CategorySellerRow{
		{CategoryPath: path, SnapshotDate: date, SellerID: 1, SellerIDPresent: true},
		{CategoryPath: path, SnapshotDate: date, SellerID: 1, SellerIDPresent: true},
	}
	if _, err := repo.SaveCategorySellers(ctx, dup); err == nil {
		t.Error("дубликат seller_id должен быть ошибкой до tx/DELETE")
	}
	noDate := []mpstatsozon.CategorySellerRow{{CategoryPath: path, SellerID: 1, SellerIDPresent: true}}
	if _, err := repo.SaveCategorySellers(ctx, noDate); err == nil {
		t.Error("пустой snapshot_date (пустая область) должен быть ошибкой")
	}
}

// TestDedupCategorySellerRows — дедуп по (path, snapshot, seller_id):
// без id / отрицательный id / пустые ключи отбрасываются, дубликат считается.
func TestDedupCategorySellerRows(t *testing.T) {
	const path, date = "Одежда", "2026-12-08"
	okRow := mpstatsozon.CategorySellerRow{CategoryPath: path, SnapshotDate: date, SellerID: 0, SellerIDPresent: true}
	dedup, dup := dedupCategorySellerRows([]mpstatsozon.CategorySellerRow{okRow})
	if len(dedup) != 1 || dup != 0 {
		t.Fatalf("seller_id=0: len=%d dup=%d, want 1/0", len(dedup), dup)
	}
	noID := mpstatsozon.CategorySellerRow{CategoryPath: path, SnapshotDate: date, SellerID: 0}
	neg := mpstatsozon.CategorySellerRow{CategoryPath: path, SnapshotDate: date, SellerID: -1, SellerIDPresent: true}
	if dedup, _ = dedupCategorySellerRows([]mpstatsozon.CategorySellerRow{noID, neg}); len(dedup) != 0 {
		t.Errorf("строки без id/с отрицательным id не должны сохраняться: %+v", dedup)
	}
	other := mpstatsozon.CategorySellerRow{CategoryPath: path, SnapshotDate: date, SellerID: 5, SellerIDPresent: true}
	if dedup, dup = dedupCategorySellerRows([]mpstatsozon.CategorySellerRow{okRow, other, okRow}); len(dedup) != 2 || dup != 1 {
		t.Errorf("дубликат ключа: len=%d dup=%d, want 2/1", len(dedup), dup)
	}
}

// TestSaveCategoryDaily_Guards — строки без ключей и coverage_days<=0
// пропускаются; набор целиком из таких строк не обращается к pool (0, nil).
func TestSaveCategoryDaily_Guards(t *testing.T) {
	repo := NewPgMpStatsOzonRepo(nil)
	rows := []mpstatsozon.CategoryDailyRow{
		{CategoryPath: "", PeriodDate: "2026-12-07", CoverageDays: 7},
		{CategoryPath: "Одежда", PeriodDate: "", CoverageDays: 7},
		{CategoryPath: "Одежда", PeriodDate: "2026-12-07", CoverageDays: 0},
	}
	if n, err := repo.SaveCategoryDaily(context.Background(), rows); err != nil || n != 0 {
		t.Fatalf("битые ключи/покрытие: n=%d err=%v, want 0/nil", n, err)
	}
}

// ============================================================================
// O5: блок D — контракты INSERT, дедуп, области замены, view.
// ============================================================================

// TestBuildOzonKeywordFrequencyArgs_Order — порядок и типы 4 аргументов
// точки ряда: (keyword, date, frequency, raw); frequency nullableNum: null
// уходит *int64(nil) → SQL NULL (null ≠ 0), raw — []byte JSONB.
func TestBuildOzonKeywordFrequencyArgs_Order(t *testing.T) {
	raw := []byte(`{"date":"2026-12-07","frequency":259421}`)
	rows := []mpstatsozon.KeywordFrequencyRow{{
		Keyword:   "куртка",
		Date:      "2026-12-07",
		Frequency: mpstatsozon.NullableNumOf(259421),
		Raw:       raw,
	}}
	n, args := buildOzonKeywordFrequencyArgs(rows)
	if n != 1 || len(args) != 4 {
		t.Fatalf("n=%d len(args)=%d, want 1/4", n, len(args))
	}
	if args[0] != "куртка" || args[1] != "2026-12-07" {
		t.Errorf("args[0..1] = %v/%v, want keyword/date", args[0], args[1])
	}
	f, ok := args[2].(*int64)
	if !ok || f == nil || *f != 259421 {
		t.Errorf("args[2] (frequency) = %v (%T), want *int64(259421)", args[2], args[2])
	}
	rawArg, ok := args[3].([]byte)
	if !ok || string(rawArg) != string(raw) {
		t.Errorf("args[3] = %v, want raw JSONB []byte", args[3])
	}

	// null frequency → SQL NULL, не 0.
	nullRows := []mpstatsozon.KeywordFrequencyRow{{Keyword: "куртка", Date: "2026-12-07", Raw: raw}}
	_, args = buildOzonKeywordFrequencyArgs(nullRows)
	p, ok := args[2].(*int64)
	if !ok || p != nil {
		t.Errorf("args[2] (null frequency) = %v (%T), want *int64(nil)", args[2], args[2])
	}
}

// TestBuildOzonItemKeywordArgs_Order — порядок и типы 13 аргументов строки
// слова SKU; positions — JSONB с null-элементами, positions_len — длина
// массива, rank/words_total — назначены Downloader'ом.
func TestBuildOzonItemKeywordArgs_Order(t *testing.T) {
	raw := []byte(`{"query":"куртка","count":25,"total":0,"avg_position":2,"positions":[null,2,3]}`)
	var row mpstatsozon.ItemKeywordRow
	if err := json.Unmarshal(raw, &row); err != nil {
		t.Fatalf("unmarshal row: %v", err)
	}
	row.NMID = 5421314738
	row.SnapshotDate = "2026-12-08"
	row.WindowD1 = "2026-11-11"
	row.WindowD2 = "2026-12-08"
	row.Rank = 4
	row.WordsTotal = 6
	n, args := buildOzonItemKeywordArgs([]mpstatsozon.ItemKeywordRow{row})
	if n != 1 || len(args) != 13 {
		t.Fatalf("n=%d len(args)=%d, want 1/13", n, len(args))
	}
	checks := []struct {
		idx  int
		want any
		name string
	}{
		{0, int64(5421314738), "nm_id"},
		{1, "2026-12-08", "snapshot_date"},
		{2, "куртка", "query"},
		{3, 4, "rank"},
		{4, int64(25), "count"},
		{5, int64(0), "total"},
		{6, float64(2), "avg_position"},
		{8, 3, "positions_len"},
		{9, "2026-11-11", "window_d1"},
		{10, "2026-12-08", "window_d2"},
		{11, 6, "words_total"},
	}
	for _, c := range checks {
		if args[c.idx] != c.want {
			t.Errorf("args[%d] (%s) = %v (%T), want %v (%T)",
				c.idx, c.name, args[c.idx], args[c.idx], c.want, c.want)
		}
	}
	pos, ok := args[7].([]byte)
	if !ok || string(pos) != `[null,2,3]` {
		t.Errorf("args[7] (positions) = %v (%T), want JSONB [null,2,3] — null не должен стать 0",
			args[7], args[7])
	}
	rawArg, ok := args[12].([]byte)
	if !ok || string(rawArg) != string(raw) {
		t.Errorf("args[12] = %v, want raw JSONB []byte", args[12])
	}
}

// TestSaveKeywordFrequency_GuardsWithoutDB — guard-ветки до транзакции:
// пустой срез и срез из одних пустых дат → (0, nil) без обращения к pool
// (fetched_at не двигается — слово остаётся протухшим).
func TestSaveKeywordFrequency_GuardsWithoutDB(t *testing.T) {
	repo := NewPgMpStatsOzonRepo(nil)
	ctx := context.Background()
	if n, err := repo.SaveKeywordFrequency(ctx, "куртка", nil); err != nil || n != 0 {
		t.Fatalf("пустой срез: n=%d err=%v, want 0/nil", n, err)
	}
	blank := []mpstatsozon.KeywordFrequencyRow{
		{Keyword: "куртка", Date: "", Raw: []byte(`{}`)},
		{Keyword: "куртка", Date: "   ", Raw: []byte(`{}`)},
	}
	if n, err := repo.SaveKeywordFrequency(ctx, "куртка", blank); err != nil || n != 0 {
		t.Fatalf("только пустые даты: n=%d err=%v, want 0/nil", n, err)
	}
}

// TestSaveItemKeywords_GuardsWithoutDB — guard-ветки до транзакции: пустой
// набор → (0, nil); чужая область и дубликат query — ошибки; rank <= 0 —
// ошибка (сортировку обязан назначить Downloader); строки из одних пустых
// query → (0, nil) без DELETE.
func TestSaveItemKeywords_GuardsWithoutDB(t *testing.T) {
	repo := NewPgMpStatsOzonRepo(nil)
	ctx := context.Background()
	const nm, date = int64(5421314738), "2026-12-08"

	if n, err := repo.SaveItemKeywords(ctx, nm, date, nil); err != nil || n != 0 {
		t.Fatalf("пустой набор: n=%d err=%v, want 0/nil", n, err)
	}
	foreign := []mpstatsozon.ItemKeywordRow{{NMID: 1, SnapshotDate: date, Query: "q", Rank: 1}}
	if _, err := repo.SaveItemKeywords(ctx, nm, date, foreign); err == nil {
		t.Error("чужой nm_id должен быть ошибкой до tx/DELETE")
	}
	foreignDate := []mpstatsozon.ItemKeywordRow{{NMID: nm, SnapshotDate: "2026-12-07", Query: "q", Rank: 1}}
	if _, err := repo.SaveItemKeywords(ctx, nm, date, foreignDate); err == nil {
		t.Error("чужой snapshot_date должен быть ошибкой до tx/DELETE")
	}
	dup := []mpstatsozon.ItemKeywordRow{
		{NMID: nm, SnapshotDate: date, Query: "куртка", Rank: 1},
		{NMID: nm, SnapshotDate: date, Query: "куртка", Rank: 2},
	}
	if _, err := repo.SaveItemKeywords(ctx, nm, date, dup); err == nil {
		t.Error("дубликат query должен быть ошибкой до tx/DELETE")
	}
	noRank := []mpstatsozon.ItemKeywordRow{{NMID: nm, SnapshotDate: date, Query: "куртка"}}
	if _, err := repo.SaveItemKeywords(ctx, nm, date, noRank); err == nil {
		t.Error("rank <= 0 должен быть ошибкой (сортировка не назначена)")
	}
	blank := []mpstatsozon.ItemKeywordRow{
		{NMID: nm, SnapshotDate: date, Query: "  ", Rank: 1},
		{NMID: nm, SnapshotDate: date, Query: "", Rank: 2},
	}
	if n, err := repo.SaveItemKeywords(ctx, nm, date, blank); err != nil || n != 0 {
		t.Fatalf("только пустые query: n=%d err=%v, want 0/nil (срез не затирается)", n, err)
	}
}

// fakeOzonExecer считает Exec-вызовы и размеры аргументов — проверка
// чанк-цикла ozonSaveRows без БД.
type fakeOzonExecer struct {
	queries int
	sizes   []int
}

func (f *fakeOzonExecer) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	f.queries++
	f.sizes = append(f.sizes, len(args))
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

// TestOzonSaveRows_TwoChunks_KeywordFrequency — ряд слова чанкуется по
// pgOzonKeywordFrequencyChunk: 501 точка → ровно 2 Exec (500 + 1), аргументы
// кратны 4. Одна транзакция на все чанки — свойство SaveKeywordFrequency
// (частичная запись двигала бы TTL при усечённом ряде).
func TestOzonSaveRows_TwoChunks_KeywordFrequency(t *testing.T) {
	rows := make([]mpstatsozon.KeywordFrequencyRow, pgOzonKeywordFrequencyChunk+1)
	for i := range rows {
		rows[i] = mpstatsozon.KeywordFrequencyRow{
			Keyword: "куртка",
			Date:    "2026-12-07",
			Raw:     []byte(`{}`),
		}
	}
	f := &fakeOzonExecer{}
	if _, err := ozonSaveRows(f, context.Background(), "keyword_frequency", rows,
		pgOzonKeywordFrequencyChunk, ozonKeywordFrequencyCols,
		insertOzonKeywordFrequencyPrefixSQL, insertOzonKeywordFrequencyOnConflictSQL,
		buildOzonKeywordFrequencyArgs); err != nil {
		t.Fatalf("ozonSaveRows: %v", err)
	}
	if f.queries != 2 {
		t.Fatalf("Exec-вызовов = %d, want 2 (500 + 1)", f.queries)
	}
	if len(f.sizes) != 2 || f.sizes[0] != 500*ozonKeywordFrequencyCols || f.sizes[1] != 1*ozonKeywordFrequencyCols {
		t.Errorf("размеры чанков = %v, want [%d %d]", f.sizes, 500*ozonKeywordFrequencyCols, ozonKeywordFrequencyCols)
	}
}

// TestOzonSaveRows_TwoChunks_ItemKeywords — цикл SaveItemKeywords чанкует
// 330 слов по pgOzonItemKeywordsChunk=200: ровно 2 Exec (200 + 130),
// аргументы кратны 13. Сам SaveItemKeywords требует *pgxpool.Pool, поэтому
// тестируется тот же ozonSaveRows + buildOzonItemKeywordArgs, которыми он
// пишет после DELETE области (без БД проверяется только чанк-механика).
func TestOzonSaveRows_TwoChunks_ItemKeywords(t *testing.T) {
	const total = 330
	rows := make([]mpstatsozon.ItemKeywordRow, total)
	for i := range rows {
		rows[i] = mpstatsozon.ItemKeywordRow{
			NMID:         5421314738,
			SnapshotDate: "2026-12-08",
			Query:        "куртка",
			Rank:         1,
			WindowD1:     "2026-11-11",
			WindowD2:     "2026-12-08",
			WordsTotal:   total,
			Raw:          []byte(`{}`),
		}
	}
	f := &fakeOzonExecer{}
	if _, err := ozonSaveRows(f, context.Background(), "item_keywords", rows,
		pgOzonItemKeywordsChunk, ozonItemKeywordsCols,
		insertOzonItemKeywordsPrefixSQL, insertOzonItemKeywordsOnConflictSQL,
		buildOzonItemKeywordArgs); err != nil {
		t.Fatalf("ozonSaveRows: %v", err)
	}
	if f.queries != 2 {
		t.Fatalf("Exec-вызовов = %d, want 2 (200 + 130)", f.queries)
	}
	if len(f.sizes) != 2 || f.sizes[0] != 200*ozonItemKeywordsCols || f.sizes[1] != 130*ozonItemKeywordsCols {
		t.Errorf("размеры чанков = %v, want [%d %d]", f.sizes, 200*ozonItemKeywordsCols, 130*ozonItemKeywordsCols)
	}
}

// TestOzonItemKeywordPositionViewSQL — view производного представления:
// разворот positions с WITH ORDINALITY, только ненулевые, дата =
// window_d1 + ord − 1 (index 0 = d1 подтверждён §6.0), позиция — int.
// Схема — analytics (существующий аналитический слой Ozon-БД, создаётся
// ensureOzonSchemas), НЕ analytical (блокер аудита B1: такой схемы в
// Ozon-БД нет, и view в ней ронял InitSchema).
func TestOzonItemKeywordPositionViewSQL(t *testing.T) {
	// ensureOzonSchemas создаёт analytics ДО Exec view (initMpStatsOzonSchema
	// вызывает ensureOzonSchemas первым, view идёт в общем списке ниже).
	if ozonSchemaAnalytics != "analytics" {
		t.Fatalf("ozonSchemaAnalytics = %q, want analytics", ozonSchemaAnalytics)
	}
	created := false
	for _, s := range ozonLayerSchemas {
		if s == ozonSchemaAnalytics {
			created = true
			break
		}
	}
	if !created {
		t.Fatalf("ensureOzonSchemas не создаёт схему %q — view упадёт на InitSchema", ozonSchemaAnalytics)
	}

	// Ловим точную строку схемы+имени, а не вхождение подстроки: опечатка
	// analytics/analytical или другое имя объекта обязана покраснеть.
	viewDecl := regexp.MustCompile(`(?m)^CREATE OR REPLACE VIEW ` +
		regexp.QuoteMeta(ozonSchemaAnalytics) + `\.ozon_item_keyword_position_daily AS$`)
	if !viewDecl.MatchString(ozonItemKeywordPositionViewSQL) {
		t.Fatalf("view SQL не начинается строкой CREATE OR REPLACE VIEW %s.ozon_item_keyword_position_daily AS:\n%s",
			ozonSchemaAnalytics, ozonItemKeywordPositionViewSQL)
	}
	commentDecl := regexp.MustCompile(`(?m)^COMMENT ON VIEW ` +
		regexp.QuoteMeta(ozonSchemaAnalytics) + `\.ozon_item_keyword_position_daily IS$`)
	if !commentDecl.MatchString(ozonItemKeywordPositionViewSQL) {
		t.Errorf("COMMENT ON VIEW идёт не по схеме %s:\n%s",
			ozonSchemaAnalytics, ozonItemKeywordPositionViewSQL)
	}
	if strings.Contains(ozonItemKeywordPositionViewSQL, "analytical.") {
		t.Errorf("view SQL ссылается на несуществующую схему analytical.:\n%s",
			ozonItemKeywordPositionViewSQL)
	}

	for _, want := range []string{
		"jsonb_array_elements(k.positions)",
		"WITH ORDINALITY",
		"jsonb_typeof(v.val) <> 'null'",
		"(k.window_d1 + (v.ord - 1)::int) AS date",
		"(v.val #>> '{}')::int AS position",
	} {
		if !strings.Contains(ozonItemKeywordPositionViewSQL, want) {
			t.Errorf("view SQL без %q:\n%s", want, ozonItemKeywordPositionViewSQL)
		}
	}
}
