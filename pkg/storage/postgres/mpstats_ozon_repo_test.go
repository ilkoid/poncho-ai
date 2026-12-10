package postgres

import (
	"context"
	"regexp"
	"strconv"
	"testing"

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
		want   int // schema columns (audit 09.12: niches=42, subjects=4, daily=19, items=52, sellers=26, keywords=10, runs=19)
	}{
		{"ozon_mpstats_niches", insertOzonNichesPrefixSQL, 42},
		{"ozon_mpstats_niche_subjects", insertOzonNicheSubjectsPrefixSQL, 4},
		{"ozon_mpstats_niche_daily", insertOzonNicheDailyPrefixSQL, 19},
		{"ozon_mpstats_niche_items", insertOzonNicheItemsPrefixSQL, 52},
		{"ozon_mpstats_niche_sellers", insertOzonNicheSellersPrefixSQL, 26},
		{"ozon_mpstats_niche_keywords", insertOzonNicheKeywordsPrefixSQL, 10},
		{"ozon_mpstats_runs", insertOzonRunsPrefixSQL, 19},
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
}

// TestBuildOzonRunArgs_NilDisabled — nil PhasesDisabled (набор без скипов)
// должен уходить в phases_disabled TEXT[] NOT NULL как пустой массив, не SQL
// NULL; аргументов ровно 19 (по числу колонок INSERT). keyword_rows — args[15]
// (между seller_rows и errors), seller_rows — args[14], phases_disabled
// остаётся args[6].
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
	if len(args) != 19 {
		t.Fatalf("args = %d, want 19", len(args))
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

	// keyword_rows — позиция 15, между seller_rows и errors.
	args = buildOzonRunArgs(mpstatsozon.RunLog{KeywordRows: 2000})
	if args[15] != 2000 {
		t.Errorf("args[15] = %v (%T), want 2000 (keyword_rows)", args[15], args[15])
	}
	if args[16] != 0 {
		t.Errorf("args[16] = %v (%T), want 0 (errors после keyword_rows)", args[16], args[16])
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
