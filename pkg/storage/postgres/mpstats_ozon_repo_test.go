package postgres

import (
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
		want   int // schema columns (audit 09.12: niches=42, subjects=4, daily=19, items=52, sellers=26, runs=18)
	}{
		{"ozon_mpstats_niches", insertOzonNichesPrefixSQL, 42},
		{"ozon_mpstats_niche_subjects", insertOzonNicheSubjectsPrefixSQL, 4},
		{"ozon_mpstats_niche_daily", insertOzonNicheDailyPrefixSQL, 19},
		{"ozon_mpstats_niche_items", insertOzonNicheItemsPrefixSQL, 52},
		{"ozon_mpstats_niche_sellers", insertOzonNicheSellersPrefixSQL, 26},
		{"ozon_mpstats_runs", insertOzonRunsPrefixSQL, 18},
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
}

// TestBuildOzonRunArgs_NilDisabled — nil PhasesDisabled (набор без скипов)
// должен уходить в phases_disabled TEXT[] NOT NULL как пустой массив, не SQL
// NULL; аргументов ровно 18 (по числу колонок INSERT). seller_rows — args[14]
// (между item_rows и errors), phases_disabled остаётся args[6].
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
	if len(args) != 18 {
		t.Fatalf("args = %d, want 18", len(args))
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
