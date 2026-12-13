package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ============================================================================
// Integration test (real PostgreSQL). Gated on WB_TEST_PG — same convention as
// the other *_repo_test.go files, so `go test ./...` skips it by default:
//
//	WB_TEST_PG=1 PG_PWD=... go test ./pkg/storage/postgres/ -run TestPgCardsRepo -v
//
// Runs against wb_data_test (NEVER prod). The database name is pinned inside the
// helper: GetEffectiveDSN → GetDefaults applies the ambient $PGDATABASE override,
// which on prod machines may point to wb_data_prod. A current_database() sanity
// check refuses to proceed if the pin ever breaks.
// Test rows use nm_id 990000001+ and are deleted on completion. wb_data_test
// holds a full catalog copy, so the prune cutoff is placed below every real
// downloaded_at value: only the deliberately aged test rows match and the
// shared table is never bulk-deleted.
// ============================================================================

const (
	cardsTestNmIDFirst = 990000001
	cardsTestNmIDLast  = 990000009
)

func newPgCardsTestRepo(t *testing.T) (*PgCardsRepo, *Pool) {
	t.Helper()
	if !pgEnabled() {
		t.Skipf("skipping PostgreSQL integration test: set WB_TEST_PG=1 (and PG_PWD) to run")
	}
	ctx := context.Background()

	// Pin the test database: GetEffectiveDSN → GetDefaults applies the ambient
	// $PGDATABASE override, which on prod machines may point to wb_data_prod.
	t.Setenv("PGDATABASE", "wb_data_test")

	// Same DSN construction the downloader uses (V2StorageConfig → GetEffectiveDSN),
	// so env overrides PGHOST/PGPORT/PGUSER apply; the database is pinned above.
	dsn, err := config.V2StorageConfig{Backend: "postgres", PgDatabase: "wb_data_test"}.GetEffectiveDSN()
	if err != nil {
		t.Skipf("skipping: cannot build PG DSN (is PG_PWD set?): %v", err)
	}
	pool, err := NewPool(ctx, dsn)
	if err != nil {
		t.Skipf("skipping: cannot reach wb_data_test (%v) — is the PG test DB up?", err)
	}
	t.Cleanup(pool.Close)

	// Defense in depth: refuse any writes if the DSN pin above is ever broken.
	var dbName string
	if err := pool.DB().QueryRow(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		t.Fatalf("current_database: %v", err)
	}
	if dbName != "wb_data_test" {
		t.Fatalf("refusing to run against database %q: tests must use wb_data_test", dbName)
	}

	repo := NewPgCardsRepo(pool.DB())
	if err := repo.InitSchema(ctx); err != nil {
		t.Fatalf("InitSchema: %v", err)
	}
	return repo, pool
}

func cardsTestCleanup(t *testing.T, pool *Pool) {
	t.Helper()
	if _, err := pool.DB().Exec(context.Background(),
		`DELETE FROM cards WHERE nm_id BETWEEN $1 AND $2`, cardsTestNmIDFirst, cardsTestNmIDLast); err != nil {
		t.Errorf("cleanup cards: %v", err)
	}
}

// cardsTestReset cleans prior residue and registers an after-test cleanup, so
// the shared wb_data_test never accumulates the test rows across runs.
func cardsTestReset(t *testing.T, pool *Pool) {
	t.Helper()
	cardsTestCleanup(t, pool)
	t.Cleanup(func() { cardsTestCleanup(t, pool) })
}

func TestPgCardsRepo_PruneCardsCascadeAndCount(t *testing.T) {
	repo, pool := newPgCardsTestRepo(t)
	cardsTestReset(t, pool)
	ctx := context.Background()

	const staleID, freshID, eqID = cardsTestNmIDFirst, cardsTestNmIDFirst + 1, cardsTestNmIDFirst + 2
	mkCard := func(nmID, chrtID int, suffix string) wb.ProductCard {
		return wb.ProductCard{
			NmID:       nmID,
			VendorCode: "TEST-CARDS-" + suffix,
			Photos:     []wb.ProductPhoto{{Big: "https://photo/test/" + suffix + ".jpg"}},
			Sizes:      []wb.CardSize{{ChrtID: chrtID, TechSize: "42", WBSize: "42", Skus: []string{"TEST-SKU-" + suffix}}},
			Characteristics: []wb.CardCharacteristic{
				{ID: 1, Name: "Цвет", ValueRaw: []byte(`["Черный"]`)},
			},
			Tags: []wb.CardTag{{ID: 1, Name: "Новинка", Color: "#FF0000"}},
		}
	}
	_, err := repo.SaveCards(ctx, []wb.ProductCard{
		mkCard(staleID, 990000101, "STALE"),
		mkCard(freshID, 990000102, "FRESH"),
		mkCard(eqID, 990000103, "EQ"),
	})
	if err != nil {
		t.Fatalf("SaveCards: %v", err)
	}

	// Age one row below every real downloaded_at in wb_data_test, and put the
	// third row exactly at the cutoff (strict `<` must keep it).
	for _, u := range []struct {
		nmID         int
		downloadedAt string
	}{
		{staleID, "0001-01-01 00:00:00"},
		{eqID, "0001-01-02 00:00:00"},
	} {
		if _, err := pool.DB().Exec(ctx,
			`UPDATE cards SET downloaded_at = $1 WHERE nm_id = $2`, u.downloadedAt, u.nmID); err != nil {
			t.Fatalf("set downloaded_at nm_id=%d: %v", u.nmID, err)
		}
	}

	// Cutoff is below all real timestamps (min in wb_data_test is 2026-10) but
	// above the aged row; eqID sits exactly on the cutoff.
	cutoff := time.Date(1, 1, 2, 0, 0, 0, 0, time.UTC)
	childTables := []string{"card_photos", "card_sizes", "card_characteristics", "card_tags"}
	countRows := func(table string, nmID int) int {
		t.Helper()
		var n int
		if err := pool.DB().QueryRow(ctx,
			"SELECT count(*) FROM "+table+" WHERE nm_id = $1", nmID).Scan(&n); err != nil {
			t.Fatalf("count %s nm_id=%d: %v", table, nmID, err)
		}
		return n
	}

	// Count-only: 1 stale candidate (strict <: eqID at the cutoff is not stale),
	// nothing deleted.
	n, err := repo.CountStaleCards(ctx, cutoff)
	if err != nil {
		t.Fatalf("CountStaleCards: %v", err)
	}
	if n != 1 {
		t.Fatalf("CountStaleCards = %d, want 1 (strict cutoff, eqID must not be stale)", n)
	}
	for _, nmID := range []int{staleID, freshID, eqID} {
		var parents int
		if err := pool.DB().QueryRow(ctx, "SELECT count(*) FROM cards WHERE nm_id = $1", nmID).Scan(&parents); err != nil {
			t.Fatalf("select card nm_id=%d: %v", nmID, err)
		}
		if parents != 1 {
			t.Errorf("after CountStaleCards parent nm_id=%d = %d, want 1 (nothing deleted)", nmID, parents)
		}
		for _, table := range childTables {
			if got := countRows(table, nmID); got != 1 {
				t.Errorf("after CountStaleCards %s nm_id=%d = %d, want 1", table, nmID, got)
			}
		}
	}

	// Prune: only the stale card and all its children are deleted.
	n, err = repo.PruneCards(ctx, cutoff)
	if err != nil {
		t.Fatalf("PruneCards: %v", err)
	}
	if n != 1 {
		t.Errorf("PruneCards = %d, want 1", n)
	}
	var staleExists, freshExists, eqExists int
	if err := pool.DB().QueryRow(ctx, "SELECT count(*) FROM cards WHERE nm_id = $1", staleID).Scan(&staleExists); err != nil {
		t.Fatalf("select stale card: %v", err)
	}
	if err := pool.DB().QueryRow(ctx, "SELECT count(*) FROM cards WHERE nm_id = $1", freshID).Scan(&freshExists); err != nil {
		t.Fatalf("select fresh card: %v", err)
	}
	if err := pool.DB().QueryRow(ctx, "SELECT count(*) FROM cards WHERE nm_id = $1", eqID).Scan(&eqExists); err != nil {
		t.Fatalf("select cutoff-equal card: %v", err)
	}
	if staleExists != 0 {
		t.Errorf("stale card nm_id=%d still present", staleID)
	}
	if freshExists != 1 {
		t.Errorf("fresh card nm_id=%d deleted, want kept", freshID)
	}
	if eqExists != 1 {
		t.Errorf("cutoff-equal card nm_id=%d deleted, want kept (strict <)", eqID)
	}
	for _, table := range childTables {
		if got := countRows(table, staleID); got != 0 {
			t.Errorf("after prune %s nm_id=%d = %d, want 0 (cascade)", table, staleID, got)
		}
		for _, nmID := range []int{freshID, eqID} {
			if got := countRows(table, nmID); got != 1 {
				t.Errorf("after prune %s nm_id=%d = %d, want 1 (kept card intact)", table, nmID, got)
			}
		}
	}
}
