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
		want   int // schema columns (audit 09.12: niches=42, subjects=4, daily=19, items=52, runs=17)
	}{
		{"ozon_mpstats_niches", insertOzonNichesPrefixSQL, 42},
		{"ozon_mpstats_niche_subjects", insertOzonNicheSubjectsPrefixSQL, 4},
		{"ozon_mpstats_niche_daily", insertOzonNicheDailyPrefixSQL, 19},
		{"ozon_mpstats_niche_items", insertOzonNicheItemsPrefixSQL, 52},
		{"ozon_mpstats_runs", insertOzonRunsPrefixSQL, 17},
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
}

// TestBuildOzonRunArgs_NilDisabled — nil PhasesDisabled (набор без скипов)
// должен уходить в phases_disabled TEXT[] NOT NULL как пустой массив, не SQL
// NULL; аргументов ровно 17 (по числу колонок INSERT).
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
	if len(args) != 17 {
		t.Fatalf("args = %d, want 17", len(args))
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
}
