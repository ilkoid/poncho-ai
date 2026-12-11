package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/contentdirs"
)

// ============================================================================
// Integration tests (real PostgreSQL) — только wb_data_test, под WB_TEST_PG.
//
//	WB_TEST_PG=1 PG_PWD=... go test ./pkg/storage/postgres/ -run 'TestPgContentDirs' -v
//
// Setup: NewPool → VerifyDatabase(...,"wb_data_test") → DROP девяти таблиц
// (каждый DDL отдельным Exec) → InitSchema. Teardown — тот же DROP.
// ============================================================================

// contentDirsTables — порядок DROP (FK нет; subject-таблицы первыми).
var contentDirsTables = []string{
	"wb_content_dir_subject_tnved",
	"wb_content_dir_subject_okpd",
	"wb_content_dir_colors",
	"wb_content_dir_kinds",
	"wb_content_dir_countries",
	"wb_content_dir_seasons",
	"wb_content_dir_vat",
	"wb_content_dir_tnved",
	"wb_content_dir_okpd",
}

func dropContentDirsTables(t *testing.T, pool *Pool) {
	t.Helper()
	ctx := context.Background()
	for _, table := range contentDirsTables {
		if _, err := pool.DB().Exec(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			t.Errorf("drop %s: %v", table, err)
		}
	}
}

// newPgContentDirsTestRepo поднимает чистую схему справочников в wb_data_test.
func newPgContentDirsTestRepo(t *testing.T) (*PgContentDirsRepo, *Pool) {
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
	dropContentDirsTables(t, pool)
	repo := NewPgContentDirsRepo(pool.DB())
	if err := repo.InitSchema(ctx); err != nil {
		pool.Close()
		t.Fatalf("InitSchema: %v", err)
	}
	t.Cleanup(func() {
		dropContentDirsTables(t, pool)
		pool.Close()
	})
	return repo, pool
}

func countContentDirsRows(t *testing.T, ctx context.Context, pool *Pool, table string) int64 {
	t.Helper()
	var n int64
	if err := pool.DB().QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func contentDirsSubjectTNVEDCodes(t *testing.T, ctx context.Context, pool *Pool, subjectID int64) map[string]bool {
	t.Helper()
	rows, err := pool.DB().Query(ctx,
		`SELECT tnved, is_kiz FROM wb_content_dir_subject_tnved WHERE subject_id = $1 ORDER BY tnved`, subjectID)
	if err != nil {
		t.Fatalf("tnved of subject %d: %v", subjectID, err)
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var code string
		var isKiz bool
		if err := rows.Scan(&code, &isKiz); err != nil {
			t.Fatalf("scan subject tnved: %v", err)
		}
		out[code] = isKiz
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("subject tnved rows: %v", err)
	}
	return out
}

func contentDirsSubjectOKPDCodes(t *testing.T, ctx context.Context, pool *Pool, subjectID int64) map[string]bool {
	t.Helper()
	rows, err := pool.DB().Query(ctx,
		`SELECT okpd2 FROM wb_content_dir_subject_okpd WHERE subject_id = $1`, subjectID)
	if err != nil {
		t.Fatalf("okpd of subject %d: %v", subjectID, err)
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			t.Fatalf("scan subject okpd: %v", err)
		}
		out[code] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("subject okpd rows: %v", err)
	}
	return out
}

// T20: 9 таблиц создаются; повторный InitSchema идемпотентен.
func TestPgContentDirsSchema(t *testing.T) {
	repo, _ := newPgContentDirsTestRepo(t)
	ctx := context.Background()

	check := func(stage string) {
		t.Helper()
		for _, table := range contentDirsTables {
			var exists bool
			if err := repo.pool.QueryRow(ctx,
				`SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
				t.Fatalf("%s: to_regclass %s: %v", stage, table, err)
			}
			if !exists {
				t.Fatalf("%s: таблица %s не создана", stage, table)
			}
		}
	}
	check("первый InitSchema")

	if err := repo.InitSchema(ctx); err != nil {
		t.Fatalf("повторный InitSchema: %v", err)
	}
	check("повторный InitSchema")
}

// T21: идемпотентность — два одинаковых Replace дают те же Counts.
func TestPgContentDirsIdempotent(t *testing.T) {
	repo, pool := newPgContentDirsTestRepo(t)
	ctx := context.Background()

	colors := []contentdirs.Color{{Name: "белый", ParentName: "белый"}, {Name: "алый", ParentName: "красный"}}
	countries := []contentdirs.Country{{ID: 15000170, Name: "Китай", FullName: "КНР"}}
	tnved := []contentdirs.TNVEDCode{{Code: "0101210000", Description: "лошади"}}
	subjectTNVED := []contentdirs.SubjectTNVED{{SubjectID: 69, Code: "0101210000", IsKiz: true}}
	subjectOKPD := []contentdirs.SubjectOKPD{{SubjectID: 69, Code: "01.11.11"}}

	run := func() contentdirs.Counts {
		t.Helper()
		if _, err := repo.ReplaceColors(ctx, colors); err != nil {
			t.Fatalf("ReplaceColors: %v", err)
		}
		if _, err := repo.ReplaceCountries(ctx, countries); err != nil {
			t.Fatalf("ReplaceCountries: %v", err)
		}
		if _, err := repo.ReplaceTNVED(ctx, tnved); err != nil {
			t.Fatalf("ReplaceTNVED: %v", err)
		}
		if _, err := repo.ReplaceSubjectTNVED(ctx, []int64{69}, subjectTNVED); err != nil {
			t.Fatalf("ReplaceSubjectTNVED: %v", err)
		}
		if _, err := repo.ReplaceSubjectOKPD(ctx, []int64{69}, subjectOKPD); err != nil {
			t.Fatalf("ReplaceSubjectOKPD: %v", err)
		}
		c, err := repo.Counts(ctx)
		if err != nil {
			t.Fatalf("Counts: %v", err)
		}
		return c
	}

	first := run()
	second := run()
	if first != second {
		t.Fatalf("Counts после повтора = %+v, want %+v (идемпотентно)", second, first)
	}
	if got := countContentDirsRows(t, ctx, pool, "wb_content_dir_colors"); got != 2 {
		t.Fatalf("colors rows = %d, want 2", got)
	}
	if got := countContentDirsRows(t, ctx, pool, "wb_content_dir_subject_tnved"); got != 1 {
		t.Fatalf("subject_tnved rows = %d, want 1", got)
	}
}

// T22: scoped replace двух предметов не трогает третий.
func TestPgContentDirsScopedReplaceDoesNotTouchOthers(t *testing.T) {
	repo, pool := newPgContentDirsTestRepo(t)
	ctx := context.Background()

	seed := []contentdirs.SubjectTNVED{
		{SubjectID: 10, Code: "0101210000", IsKiz: true},
		{SubjectID: 11, Code: "6206100000", IsKiz: false},
		{SubjectID: 12, Code: "6106903000", IsKiz: true},
	}
	if _, err := repo.ReplaceSubjectTNVED(ctx, []int64{10, 11, 12}, seed); err != nil {
		t.Fatalf("seed ReplaceSubjectTNVED: %v", err)
	}
	seedOKPD := []contentdirs.SubjectOKPD{
		{SubjectID: 10, Code: "01.11.11"},
		{SubjectID: 11, Code: "61.06.90.300"},
		{SubjectID: 12, Code: "01.11.11"},
	}
	if _, err := repo.ReplaceSubjectOKPD(ctx, []int64{10, 11, 12}, seedOKPD); err != nil {
		t.Fatalf("seed ReplaceSubjectOKPD: %v", err)
	}

	// Заменяем только 10 и 11; 12 должен остаться нетронутым.
	if _, err := repo.ReplaceSubjectTNVED(ctx, []int64{10, 11}, []contentdirs.SubjectTNVED{
		{SubjectID: 10, Code: "9999999999", IsKiz: false},
	}); err != nil {
		t.Fatalf("ReplaceSubjectTNVED scope: %v", err)
	}
	if _, err := repo.ReplaceSubjectOKPD(ctx, []int64{10, 11}, []contentdirs.SubjectOKPD{
		{SubjectID: 11, Code: "99.99.99"},
	}); err != nil {
		t.Fatalf("ReplaceSubjectOKPD scope: %v", err)
	}

	if got := contentDirsSubjectTNVEDCodes(t, ctx, pool, 12); len(got) != 1 || !got["6106903000"] {
		t.Fatalf("subject 12 tnved = %v, want {6106903000: true} (не тронут)", got)
	}
	if got := contentDirsSubjectOKPDCodes(t, ctx, pool, 12); len(got) != 1 || !got["01.11.11"] {
		t.Fatalf("subject 12 okpd = %v, want {01.11.11} (не тронут)", got)
	}
	if got := contentDirsSubjectTNVEDCodes(t, ctx, pool, 10); len(got) != 1 {
		t.Fatalf("subject 10 tnved = %v, want ровно {9999999999: false}", got)
	} else if v, ok := got["9999999999"]; !ok || v {
		t.Fatalf("subject 10 tnved = %v, want {9999999999: false}", got)
	}
	if got := contentDirsSubjectTNVEDCodes(t, ctx, pool, 11); len(got) != 0 {
		t.Fatalf("subject 11 tnved = %v, want [] (scope пустой набор)", got)
	}
	if got := contentDirsSubjectOKPDCodes(t, ctx, pool, 11); len(got) != 1 || !got["99.99.99"] {
		t.Fatalf("subject 11 okpd = %v, want {99.99.99}", got)
	}
}

// T23: shrink guard — пустой глобальный набор → ошибка, старые строки целы.
func TestPgContentDirsEmptyGlobalKeepsData(t *testing.T) {
	repo, pool := newPgContentDirsTestRepo(t)
	ctx := context.Background()

	if _, err := repo.ReplaceColors(ctx, []contentdirs.Color{
		{Name: "белый", ParentName: "белый"},
		{Name: "алый", ParentName: "красный"},
	}); err != nil {
		t.Fatalf("seed ReplaceColors: %v", err)
	}

	if _, err := repo.ReplaceColors(ctx, nil); err == nil {
		t.Fatalf("ReplaceColors(nil): want error, got nil")
	}
	if _, err := repo.ReplaceColors(ctx, []contentdirs.Color{}); err == nil {
		t.Fatalf("ReplaceColors(empty): want error, got nil")
	}
	if got := countContentDirsRows(t, ctx, pool, "wb_content_dir_colors"); got != 2 {
		t.Fatalf("colors rows = %d, want 2 (старые строки целы)", got)
	}

	// Тот же guard на ТНВЭД.
	if _, err := repo.ReplaceTNVED(ctx, []contentdirs.TNVEDCode{{Code: "0101210000"}}); err != nil {
		t.Fatalf("seed ReplaceTNVED: %v", err)
	}
	if _, err := repo.ReplaceTNVED(ctx, nil); err == nil {
		t.Fatalf("ReplaceTNVED(nil): want error, got nil")
	}
	if got := countContentDirsRows(t, ctx, pool, "wb_content_dir_tnved"); got != 1 {
		t.Fatalf("tnved rows = %d, want 1", got)
	}
}

// T24: типы — country_id BIGINT, is_kiz BOOLEAN, ТНВЭД '0101210000' как TEXT.
func TestPgContentDirsTypes(t *testing.T) {
	repo, pool := newPgContentDirsTestRepo(t)
	ctx := context.Background()

	// information_schema: типы колонок.
	type colCheck struct {
		table  string
		column string
		want   string
	}
	for _, c := range []colCheck{
		{"wb_content_dir_countries", "country_id", "bigint"},
		{"wb_content_dir_subject_tnved", "is_kiz", "boolean"},
		{"wb_content_dir_tnved", "tnved", "text"},
		{"wb_content_dir_subject_tnved", "tnved", "text"},
		{"wb_content_dir_okpd", "okpd2", "text"},
	} {
		var got string
		if err := pool.DB().QueryRow(ctx, `
SELECT data_type FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`,
			c.table, c.column).Scan(&got); err != nil {
			t.Fatalf("%s.%s: %v", c.table, c.column, err)
		}
		if got != c.want {
			t.Fatalf("%s.%s type = %q, want %q", c.table, c.column, got, c.want)
		}
	}

	// Round-trip BIGINT страны (значение > int32).
	if _, err := repo.ReplaceCountries(ctx, []contentdirs.Country{
		{ID: 9000000000, Name: "Тест", FullName: "Тестовая страна"},
	}); err != nil {
		t.Fatalf("ReplaceCountries: %v", err)
	}
	var countryID int64
	var countryName string
	if err := pool.DB().QueryRow(ctx,
		`SELECT country_id, name FROM wb_content_dir_countries`).Scan(&countryID, &countryName); err != nil {
		t.Fatalf("read country: %v", err)
	}
	if countryID != 9000000000 || countryName != "Тест" {
		t.Fatalf("country = %d/%q, want 9000000000/Тест", countryID, countryName)
	}

	// Round-trip ТНВЭД и ОКПД2 байт-в-байт: ведущий ноль значим, длина/формат
	// НЕ нормализуются ('0101210000' и '4015900000'; 8 и 12 симв. ОКПД2).
	if _, err := repo.ReplaceTNVED(ctx, []contentdirs.TNVEDCode{
		{Code: "0101210000", Description: "Лошади"},
		{Code: "4015900000", Description: "Прочее"},
	}); err != nil {
		t.Fatalf("ReplaceTNVED: %v", err)
	}
	tnvedRows, err := pool.DB().Query(ctx, `SELECT tnved FROM wb_content_dir_tnved ORDER BY tnved`)
	if err != nil {
		t.Fatalf("read tnved: %v", err)
	}
	var tnvedCodes []string
	for tnvedRows.Next() {
		var code string
		if err := tnvedRows.Scan(&code); err != nil {
			tnvedRows.Close()
			t.Fatalf("scan tnved: %v", err)
		}
		tnvedCodes = append(tnvedCodes, code)
	}
	tnvedRows.Close()
	if err := tnvedRows.Err(); err != nil {
		t.Fatalf("tnved rows: %v", err)
	}
	if len(tnvedCodes) != 2 || tnvedCodes[0] != "0101210000" || tnvedCodes[1] != "4015900000" {
		t.Fatalf("tnved = %v, want [0101210000 4015900000] (байт-в-байт)", tnvedCodes)
	}

	if _, err := repo.ReplaceOKPD(ctx, []contentdirs.OKPDCode{
		{Code: "01.11.11", Description: "Пшеница"},
		{Code: "01.11.11.110", Description: "Пшеница твёрдая"},
	}); err != nil {
		t.Fatalf("ReplaceOKPD: %v", err)
	}
	okpdRows, err := pool.DB().Query(ctx, `SELECT okpd2 FROM wb_content_dir_okpd ORDER BY length(okpd2)`)
	if err != nil {
		t.Fatalf("read okpd: %v", err)
	}
	var okpdCodes []string
	for okpdRows.Next() {
		var code string
		if err := okpdRows.Scan(&code); err != nil {
			okpdRows.Close()
			t.Fatalf("scan okpd: %v", err)
		}
		okpdCodes = append(okpdCodes, code)
	}
	okpdRows.Close()
	if err := okpdRows.Err(); err != nil {
		t.Fatalf("okpd rows: %v", err)
	}
	if len(okpdCodes) != 2 || okpdCodes[0] != "01.11.11" || okpdCodes[1] != "01.11.11.110" {
		t.Fatalf("okpd = %v, want [01.11.11 01.11.11.110] (байт-в-байт)", okpdCodes)
	}

	// Round-trip is_kiz BOOLEAN FALSE/TRUE.
	if _, err := repo.ReplaceSubjectTNVED(ctx, []int64{69}, []contentdirs.SubjectTNVED{
		{SubjectID: 69, Code: "0101210000", IsKiz: true},
		{SubjectID: 69, Code: "6206100000", IsKiz: false},
	}); err != nil {
		t.Fatalf("ReplaceSubjectTNVED: %v", err)
	}
	got := contentDirsSubjectTNVEDCodes(t, ctx, pool, 69)
	if v, ok := got["0101210000"]; !ok || !v {
		t.Fatalf("is_kiz 0101210000 = %v/%v, want true", v, ok)
	}
	if v, ok := got["6206100000"]; !ok || v {
		t.Fatalf("is_kiz 6206100000 = %v/%v, want false", v, ok)
	}
}

// T25: ошибка INSERT в середине → вся tx откатывается, старые данные целы.
func TestPgContentDirsInsertFailureRollsBack(t *testing.T) {
	repo, pool := newPgContentDirsTestRepo(t)
	ctx := context.Background()

	seed := []contentdirs.SubjectTNVED{
		{SubjectID: 1, Code: "0101210000", IsKiz: true},
		{SubjectID: 1, Code: "6206100000", IsKiz: false},
	}
	if _, err := repo.ReplaceSubjectTNVED(ctx, []int64{1}, seed); err != nil {
		t.Fatalf("seed ReplaceSubjectTNVED: %v", err)
	}

	// Триггер валит INSERT кода-маркера ПОСЛЕ DELETE в той же tx.
	if _, err := pool.DB().Exec(ctx, `
CREATE OR REPLACE FUNCTION wb_content_dir_test_boom() RETURNS trigger AS $func$
BEGIN
    IF NEW.tnved = '9999999999' THEN
        RAISE EXCEPTION 'boom: test insert failure';
    END IF;
    RETURN NEW;
END;
$func$ LANGUAGE plpgsql`); err != nil {
		t.Fatalf("create function: %v", err)
	}
	if _, err := pool.DB().Exec(ctx, `
CREATE TRIGGER wb_content_dir_test_boom_trg
BEFORE INSERT ON wb_content_dir_subject_tnved
FOR EACH ROW EXECUTE FUNCTION wb_content_dir_test_boom()`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = pool.DB().Exec(cleanupCtx, `DROP TRIGGER IF EXISTS wb_content_dir_test_boom_trg ON wb_content_dir_subject_tnved`)
		_, _ = pool.DB().Exec(cleanupCtx, `DROP FUNCTION IF EXISTS wb_content_dir_test_boom()`)
	})

	bad := []contentdirs.SubjectTNVED{
		{SubjectID: 1, Code: "6106903000", IsKiz: true},
		{SubjectID: 1, Code: "9999999999", IsKiz: false},
	}
	if _, err := repo.ReplaceSubjectTNVED(ctx, []int64{1}, bad); err == nil {
		t.Fatalf("ReplaceSubjectTNVED с падающим INSERT: want error, got nil")
	}

	got := contentDirsSubjectTNVEDCodes(t, ctx, pool, 1)
	if len(got) != 2 || !got["0101210000"] || got["6206100000"] {
		t.Fatalf("subject 1 tnved после отката = %v, want старые 0101210000/6206100000", got)
	}
	if _, exists := got["6106903000"]; exists {
		t.Fatalf("новая строка 6106903000 осталась после отката")
	}
	if got := countContentDirsRows(t, ctx, pool, "wb_content_dir_subject_tnved"); got != 2 {
		t.Fatalf("subject_tnved rows = %d, want 2", got)
	}
}

// Проверка текста advisory-замка: SQL-литерал совпадает с константой-ключом.
func TestPgContentDirsAdvisoryLockSQL(t *testing.T) {
	want := "SELECT pg_advisory_xact_lock(6293290304368366163)"
	if contentDirsAdvisoryLockSQL != want {
		t.Fatalf("contentDirsAdvisoryLockSQL = %q, want %q", contentDirsAdvisoryLockSQL, want)
	}
	if contentDirsAdvisoryLockKey != 0x5756423044495253 {
		t.Fatalf("contentDirsAdvisoryLockKey = %#x, want 0x5756423044495253", contentDirsAdvisoryLockKey)
	}
	if contentDirsAdvisoryLockKey == contentDictAdvisoryLockKey {
		t.Fatalf("advisory-ключи contentdirs и contentdict совпали")
	}
}

// Проверка, что INSERT-префиксы совпадают по числу колонок с cols-литералами.
func TestPgContentDirsInsertColCounts(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		want   int
	}{
		{"wb_content_dir_colors", contentDirsColorsPrefixSQL, contentDirsColorsCols},
		{"wb_content_dir_kinds", contentDirsKindsPrefixSQL, contentDirsKindsCols},
		{"wb_content_dir_countries", contentDirsCountriesPrefixSQL, contentDirsCountriesCols},
		{"wb_content_dir_seasons", contentDirsSeasonsPrefixSQL, contentDirsSeasonsCols},
		{"wb_content_dir_vat", contentDirsVatPrefixSQL, contentDirsVatCols},
		{"wb_content_dir_tnved", contentDirsTNVEDPrefixSQL, contentDirsTNVEDCols},
		{"wb_content_dir_okpd", contentDirsOKPDPrefixSQL, contentDirsOKPDCols},
		{"wb_content_dir_subject_tnved", contentDirsSubjectTNVEDPrefixSQL, contentDirsSubjectTNVEDCols},
		{"wb_content_dir_subject_okpd", contentDirsSubjectOKPDPrefixSQL, contentDirsSubjectOKPDCols},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := countColumns(t, c.prefix); got != c.want {
				t.Errorf("%s: prefix has %d columns, want %d", c.name, got, c.want)
			}
		})
	}
}

// DDL = INSERT-префикс + 1 (loaded_at с DEFAULT now()).
func TestPgContentDirsDDLColumnCounts(t *testing.T) {
	cases := []struct {
		name   string
		ddl    string
		prefix int
	}{
		{"wb_content_dir_colors", contentDirsColorsDDL, contentDirsColorsCols},
		{"wb_content_dir_kinds", contentDirsKindsDDL, contentDirsKindsCols},
		{"wb_content_dir_countries", contentDirsCountriesDDL, contentDirsCountriesCols},
		{"wb_content_dir_seasons", contentDirsSeasonsDDL, contentDirsSeasonsCols},
		{"wb_content_dir_vat", contentDirsVatDDL, contentDirsVatCols},
		{"wb_content_dir_tnved", contentDirsTNVEDDDL, contentDirsTNVEDCols},
		{"wb_content_dir_okpd", contentDirsOKPDDDL, contentDirsOKPDCols},
		{"wb_content_dir_subject_tnved", contentDirsSubjectTNVEDDDL, contentDirsSubjectTNVEDCols},
		{"wb_content_dir_subject_okpd", contentDirsSubjectOKPDDDL, contentDirsSubjectOKPDCols},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := countDDLColumns(t, c.ddl); got != c.prefix+1 {
				t.Errorf("%s: DDL has %d columns, want prefix %d + loaded_at = %d", c.name, got, c.prefix, c.prefix+1)
			}
			if !strings.Contains(c.ddl, "loaded_at") {
				t.Errorf("%s: DDL must contain loaded_at (DEFAULT now())", c.name)
			}
		})
	}
}
