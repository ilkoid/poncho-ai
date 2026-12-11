package postgres

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/contentdict"
)

// ============================================================================
// Unit tests (БЕЗ БД): insert-префиксы ↔ cols ↔ DDL и advisory-замок.
//
// countColumns и pgEnabled живут в wbscraper_repo_test.go и переиспользуются.
// ============================================================================

// TestPgContentDictInsertColCounts сверяет число колонок INSERT-префиксов с
// cols-литералами (BuildMultiRowInsert генерирует $1..N по литералу; расхождение
// — runtime PG error на первом реальном INSERT).
func TestPgContentDictInsertColCounts(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		want   int
	}{
		{"wb_content_parent_categories", contentDictParentsPrefixSQL, contentDictParentsCols},
		{"wb_content_subjects", contentDictSubjectsPrefixSQL, contentDictSubjectsCols},
		{"wb_content_characteristics", contentDictCharacteristicsPrefixSQL, contentDictCharacteristicsCols},
		{"wb_content_meta", contentDictMetaPrefixSQL, contentDictMetaCols},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := countColumns(t, c.prefix); got != c.want {
				t.Errorf("%s: prefix has %d columns but cols literal = %d — "+
					"BuildMultiRowInsert will generate wrong $N placeholders", c.name, got, c.want)
			}
		})
	}
}

// TestPgContentDictColCountLiterals пиннит сами константы cols.
func TestPgContentDictColCountLiterals(t *testing.T) {
	if contentDictParentsCols != 3 {
		t.Errorf("contentDictParentsCols = %d, want 3", contentDictParentsCols)
	}
	if contentDictSubjectsCols != 4 {
		t.Errorf("contentDictSubjectsCols = %d, want 4", contentDictSubjectsCols)
	}
	if contentDictCharacteristicsCols != 11 {
		t.Errorf("contentDictCharacteristicsCols = %d, want 11", contentDictCharacteristicsCols)
	}
	if contentDictMetaCols != 2 {
		t.Errorf("contentDictMetaCols = %d, want 2", contentDictMetaCols)
	}
}

// countDDLColumns считает определения колонок в CREATE TABLE: top-level
// запятые внутри скобок таблицы за вычетом constraint-строк (PK/FK/UNIQUE).
func countDDLColumns(t *testing.T, ddl string) int {
	t.Helper()
	start := strings.Index(ddl, "(")
	end := strings.LastIndex(ddl, ")")
	if start < 0 || end <= start {
		t.Fatalf("cannot locate column list in DDL:\n%s", ddl)
	}
	inner := ddl[start+1 : end]

	var parts []string
	var cur strings.Builder
	depth := 0
	for _, r := range inner {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if r == ',' && depth == 0 {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	parts = append(parts, cur.String())

	count := 0
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		upper := strings.ToUpper(trimmed)
		if strings.HasPrefix(upper, "PRIMARY KEY") ||
			strings.HasPrefix(upper, "FOREIGN KEY") ||
			strings.HasPrefix(upper, "UNIQUE") ||
			strings.HasPrefix(upper, "CONSTRAINT") {
			continue
		}
		count++
	}
	return count
}

// TestPgContentDictDDLColumnCounts: DDL = INSERT-префикс + 1 (updated_at с
// DEFAULT now(), в префиксы не входит).
func TestPgContentDictDDLColumnCounts(t *testing.T) {
	cases := []struct {
		name   string
		ddl    string
		prefix int
	}{
		{"wb_content_parent_categories", contentDictParentsDDL, contentDictParentsCols},
		{"wb_content_subjects", contentDictSubjectsDDL, contentDictSubjectsCols},
		{"wb_content_characteristics", contentDictCharacteristicsDDL, contentDictCharacteristicsCols},
		{"wb_content_meta", contentDictMetaDDL, contentDictMetaCols},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := countDDLColumns(t, c.ddl); got != c.prefix+1 {
				t.Errorf("%s: DDL has %d columns, want prefix %d + updated_at = %d", c.name, got, c.prefix, c.prefix+1)
			}
			if !strings.Contains(c.ddl, "updated_at") {
				t.Errorf("%s: DDL must contain updated_at (DEFAULT now())", c.name)
			}
		})
	}
}

// TestPgContentDictAdvisoryLockSQL сверяет SQL-литерал замка с единой
// константой-ключом и текстом DDL-комментария.
func TestPgContentDictAdvisoryLockSQL(t *testing.T) {
	want := "SELECT pg_advisory_xact_lock(" + strconv.FormatInt(contentDictAdvisoryLockKey, 10) + ")"
	if contentDictAdvisoryLockSQL != want {
		t.Fatalf("contentDictAdvisoryLockSQL = %q, want %q", contentDictAdvisoryLockSQL, want)
	}
	schemaSrc, err := os.ReadFile("contentdict_schema.go")
	if err != nil {
		t.Fatalf("read contentdict_schema.go: %v", err)
	}
	if !strings.Contains(string(schemaSrc), "0x57564230434F4E54") {
		t.Fatalf("contentdict_schema.go: DDL-комментарий не содержит ключ 0x57564230434F4E54")
	}
}

// extractFuncBody вырезает текст функции из исходника (до следующего "\nfunc ").
func extractFuncBody(t *testing.T, src, name string) string {
	t.Helper()
	start := strings.Index(src, "func (r *PgContentDictRepo) "+name+"(")
	if start < 0 {
		t.Fatalf("function %s not found in source", name)
	}
	rest := src[start:]
	if end := strings.Index(rest[1:], "\nfunc "); end >= 0 {
		return rest[:end+1]
	}
	return rest
}

// TestPgContentDictAdvisoryLockFirstStatement текстуально проверяет: у ВСЕХ
// четырёх писателей advisory-замок с ЕДИНОЙ константой — первый tx.Exec после
// Begin, ровно один вызов в теле функции.
func TestPgContentDictAdvisoryLockFirstStatement(t *testing.T) {
	src, err := os.ReadFile("contentdict_repo.go")
	if err != nil {
		t.Fatalf("read contentdict_repo.go: %v", err)
	}
	text := string(src)

	writers := []string{
		"ReplaceAll",
		"UpsertParents",
		"ReplaceSubjectScope",
		"ReplaceCharacteristicsBySubject",
	}
	for _, name := range writers {
		t.Run(name, func(t *testing.T) {
			body := extractFuncBody(t, text, name)
			beginIdx := strings.Index(body, "r.pool.Begin(ctx)")
			lockIdx := strings.Index(body, "contentDictAdvisoryLockSQL")
			execIdx := strings.Index(body, "tx.Exec(ctx")
			if beginIdx < 0 {
				t.Fatalf("%s: r.pool.Begin(ctx) не найден", name)
			}
			if lockIdx < 0 {
				t.Fatalf("%s: advisory-замок (contentDictAdvisoryLockSQL) не найден", name)
			}
			if execIdx < 0 {
				t.Fatalf("%s: tx.Exec не найден", name)
			}
			if beginIdx >= lockIdx {
				t.Fatalf("%s: advisory-замок стоит ДО Begin tx", name)
			}
			if execIdx >= lockIdx {
				t.Fatalf("%s: первый tx.Exec не является advisory-замком", name)
			}
			if got := strings.Count(body, "contentDictAdvisoryLockSQL"); got != 1 {
				t.Fatalf("%s: advisory-замок вызывается %d раз в теле, want 1", name, got)
			}
		})
	}
}

// ============================================================================
// Integration tests (real PostgreSQL) — только wb_data_test, под WB_TEST_PG.
//
//	WB_TEST_PG=1 PG_PWD=... go test ./pkg/storage/postgres/ -run 'TestPgContentDict' -v
//
// Setup: NewPool → VerifyDatabase(...,"wb_data_test") → DROP четырёх таблиц
// (каждый DDL отдельным Exec) → InitSchema. Teardown — тот же DROP.
// ============================================================================

// contentDictTables — порядок DROP: характеристики (FK) → предметы → категории → мета.
var contentDictTables = []string{
	"wb_content_characteristics",
	"wb_content_subjects",
	"wb_content_parent_categories",
	"wb_content_meta",
}

func dropContentDictTables(t *testing.T, pool *Pool) {
	t.Helper()
	ctx := context.Background()
	for _, table := range contentDictTables {
		if _, err := pool.DB().Exec(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			t.Errorf("drop %s: %v", table, err)
		}
	}
}

// newPgContentDictTestRepo поднимает чистую схему словаря в wb_data_test.
func newPgContentDictTestRepo(t *testing.T) (*PgContentDictRepo, *Pool) {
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
	dropContentDictTables(t, pool)
	repo := NewPgContentDictRepo(pool.DB())
	if err := repo.InitSchema(ctx); err != nil {
		pool.Close()
		t.Fatalf("InitSchema: %v", err)
	}
	t.Cleanup(func() {
		dropContentDictTables(t, pool)
		pool.Close()
	})
	return repo, pool
}

func countRows(t *testing.T, ctx context.Context, pool *Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.DB().QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func countSubjectsUnderParent(t *testing.T, ctx context.Context, pool *Pool, parentID int64) int {
	t.Helper()
	var n int
	if err := pool.DB().QueryRow(ctx,
		`SELECT count(*) FROM wb_content_subjects WHERE parent_id = $1`, parentID).Scan(&n); err != nil {
		t.Fatalf("count subjects parent=%d: %v", parentID, err)
	}
	return n
}

func subjectParentID(t *testing.T, ctx context.Context, pool *Pool, subjectID int64) int64 {
	t.Helper()
	var parentID int64
	if err := pool.DB().QueryRow(ctx,
		`SELECT parent_id FROM wb_content_subjects WHERE subject_id = $1`, subjectID).Scan(&parentID); err != nil {
		t.Fatalf("parent of subject %d: %v", subjectID, err)
	}
	return parentID
}

func charcIDsOfSubject(t *testing.T, ctx context.Context, pool *Pool, subjectID int64) []int64 {
	t.Helper()
	rows, err := pool.DB().Query(ctx,
		`SELECT charc_id FROM wb_content_characteristics WHERE subject_id = $1 ORDER BY charc_id`, subjectID)
	if err != nil {
		t.Fatalf("charcs of subject %d: %v", subjectID, err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan charc: %v", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("charcs rows: %v", err)
	}
	return out
}

func int64sEqual(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// setHWM пишет три ключа напрямую (фикстура теста, не путь писателя).
func setHWM(t *testing.T, ctx context.Context, pool *Pool, h contentdict.HighWaterMarks) {
	t.Helper()
	_, err := pool.DB().Exec(ctx, `
INSERT INTO wb_content_meta (key, int_value) VALUES
    ('parent_categories_high_water', $1),
    ('subjects_high_water', $2),
    ('characteristics_high_water', $3)
ON CONFLICT (key) DO UPDATE SET int_value = EXCLUDED.int_value, updated_at = now()`,
		h.Parents, h.Subjects, h.Characteristics)
	if err != nil {
		t.Fatalf("setHWM: %v", err)
	}
}

// Последовательности для больших срезов.
func parentsSeq(n int) []contentdict.ParentCategoryRow {
	out := make([]contentdict.ParentCategoryRow, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, contentdict.ParentCategoryRow{ParentID: int64(i), Name: "cat"})
	}
	return out
}

func subjectsSeq(parentID int64, n int) []contentdict.SubjectRow {
	out := make([]contentdict.SubjectRow, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, contentdict.SubjectRow{SubjectID: parentID*100000 + int64(i), ParentID: parentID})
	}
	return out
}

func charcsOnePerSubject(subjects []contentdict.SubjectRow) []contentdict.CharacteristicRow {
	out := make([]contentdict.CharacteristicRow, 0, len(subjects))
	for _, s := range subjects {
		out = append(out, contentdict.CharacteristicRow{SubjectID: s.SubjectID, CharcID: 1, Name: "c"})
	}
	return out
}

func charcsSeq(subjectID int64, ids ...int64) []contentdict.CharacteristicRow {
	out := make([]contentdict.CharacteristicRow, 0, len(ids))
	for _, id := range ids {
		out = append(out, contentdict.CharacteristicRow{SubjectID: subjectID, CharcID: id, Name: "c"})
	}
	return out
}

// seedSubjectDirect сажает категорию/предмет/характеристики прямым SQL —
// фикстура «предмет уже был под A» для кейсов переезда.
func seedSubjectDirect(t *testing.T, ctx context.Context, pool *Pool, parentID, subjectID int64, charcIDs ...int64) {
	t.Helper()
	if _, err := pool.DB().Exec(ctx,
		`INSERT INTO wb_content_parent_categories (parent_id, name, is_visible) VALUES ($1, 'p', true)
		 ON CONFLICT (parent_id) DO NOTHING`, parentID); err != nil {
		t.Fatalf("seed parent %d: %v", parentID, err)
	}
	if _, err := pool.DB().Exec(ctx,
		`INSERT INTO wb_content_subjects (subject_id, parent_id, subject_name) VALUES ($1, $2, 's')
		 ON CONFLICT (subject_id) DO UPDATE SET parent_id = EXCLUDED.parent_id`, subjectID, parentID); err != nil {
		t.Fatalf("seed subject %d: %v", subjectID, err)
	}
	for _, charcID := range charcIDs {
		if _, err := pool.DB().Exec(ctx,
			`INSERT INTO wb_content_characteristics (subject_id, charc_id, name) VALUES ($1, $2, 'c')
			 ON CONFLICT (subject_id, charc_id) DO NOTHING`, subjectID, charcID); err != nil {
			t.Fatalf("seed charc %d/%d: %v", subjectID, charcID, err)
		}
	}
}

func mustReplaceAll(t *testing.T, ctx context.Context, repo *PgContentDictRepo, parents []contentdict.ParentCategoryRow, subjects []contentdict.SubjectRow, charcs []contentdict.CharacteristicRow, forceFull, skipSubjects, skipCharcs bool) {
	t.Helper()
	if _, _, _, err := repo.ReplaceAll(ctx, parents, subjects, charcs, forceFull, skipSubjects, skipCharcs); err != nil {
		t.Fatalf("ReplaceAll: %v", err)
	}
}

func mustScope(t *testing.T, ctx context.Context, repo *PgContentDictRepo, parentIDs []int64, subjects []contentdict.SubjectRow, charcs []contentdict.CharacteristicRow, allowShrink bool) {
	t.Helper()
	if _, _, err := repo.ReplaceSubjectScope(ctx, parentIDs, subjects, charcs, allowShrink); err != nil {
		t.Fatalf("ReplaceSubjectScope: %v", err)
	}
}

// (1) ReplaceAll идемпотентен и обновляет HWM фактическими числами.
func TestPgContentDictReplaceAllIdempotentAndHWM(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	parents := []contentdict.ParentCategoryRow{{ParentID: 1, Name: "A", IsVisible: true}, {ParentID: 2, Name: "B"}}
	subjects := []contentdict.SubjectRow{
		{SubjectID: 10, ParentID: 1, SubjectName: "s10", ParentName: "A"},
		{SubjectID: 11, ParentID: 1, SubjectName: "s11", ParentName: "A"},
		{SubjectID: 20, ParentID: 2, SubjectName: "s20", ParentName: "B"},
	}
	charcs := []contentdict.CharacteristicRow{
		{SubjectID: 10, CharcID: 100, Name: "c100", CharcType: 4, Required: true, ExistNamedField: true},
		{SubjectID: 11, CharcID: 101, Name: "c101", CharcType: 1, Popular: true},
		{SubjectID: 20, CharcID: 102, Name: "c102", UnitName: "см"},
	}

	nP, nS, nC, err := repo.ReplaceAll(ctx, parents, subjects, charcs, false, false, false)
	if err != nil {
		t.Fatalf("ReplaceAll #1: %v", err)
	}
	if nP != 2 || nS != 3 || nC != 3 {
		t.Fatalf("counts #1 = %d/%d/%d, want 2/3/3", nP, nS, nC)
	}
	h, err := repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("HighWaterMarks: %v", err)
	}
	if h != (contentdict.HighWaterMarks{Parents: 2, Subjects: 3, Characteristics: 3}) {
		t.Fatalf("HWM #1 = %+v, want 2/3/3", h)
	}

	// Повтор тех же данных: HWM == N → гейты проходят, результат тот же.
	nP, nS, nC, err = repo.ReplaceAll(ctx, parents, subjects, charcs, false, false, false)
	if err != nil {
		t.Fatalf("ReplaceAll #2 (idempotent): %v", err)
	}
	if nP != 2 || nS != 3 || nC != 3 {
		t.Fatalf("counts #2 = %d/%d/%d, want 2/3/3", nP, nS, nC)
	}
	if got := countRows(t, ctx, pool, "wb_content_parent_categories"); got != 2 {
		t.Fatalf("parents rows = %d, want 2", got)
	}
	if got := countRows(t, ctx, pool, "wb_content_subjects"); got != 3 {
		t.Fatalf("subjects rows = %d, want 3", got)
	}
	if got := countRows(t, ctx, pool, "wb_content_characteristics"); got != 3 {
		t.Fatalf("charcs rows = %d, want 3", got)
	}
}

// (2) Частичный scope не трогает чужие категории/предметы.
func TestPgContentDictPartialScopeDoesNotTouchOthers(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	parents := []contentdict.ParentCategoryRow{{ParentID: 1}, {ParentID: 2}}
	subjects := []contentdict.SubjectRow{
		{SubjectID: 11, ParentID: 1}, {SubjectID: 12, ParentID: 1},
		{SubjectID: 21, ParentID: 2},
	}
	charcs := []contentdict.CharacteristicRow{
		{SubjectID: 11, CharcID: 1}, {SubjectID: 12, CharcID: 1}, {SubjectID: 21, CharcID: 1},
	}
	mustReplaceAll(t, ctx, repo, parents, subjects, charcs, false, false, false)

	// Scope [1]: 2 → 1 предмет; сжатие разрешено флагом.
	mustScope(t, ctx, repo, []int64{1},
		[]contentdict.SubjectRow{{SubjectID: 11, ParentID: 1}},
		[]contentdict.CharacteristicRow{{SubjectID: 11, CharcID: 2}}, true)

	if got := countSubjectsUnderParent(t, ctx, pool, 1); got != 1 {
		t.Fatalf("parent 1 subjects = %d, want 1", got)
	}
	if got := countSubjectsUnderParent(t, ctx, pool, 2); got != 1 {
		t.Fatalf("parent 2 subjects = %d, want 1 (чужая категория не тронута)", got)
	}
	if got := countRows(t, ctx, pool, "wb_content_parent_categories"); got != 2 {
		t.Fatalf("parents = %d, want 2 (частичный прогон не удаляет чужие)", got)
	}
	if got := charcIDsOfSubject(t, ctx, pool, 21); !int64sEqual(got, []int64{1}) {
		t.Fatalf("charcs subject 21 = %v, want [1]", got)
	}
	if got := charcIDsOfSubject(t, ctx, pool, 11); !int64sEqual(got, []int64{2}) {
		t.Fatalf("charcs subject 11 = %v, want [2]", got)
	}
}

// (3) Перевешивание предмета из чужой категории в scope: seed {c1,c2} →
// {c2,c3}; без явного DELETE c1 остался бы, c2 дал бы PK-конфликт.
func TestPgContentDictSubjectMovedAcrossParentsSeed(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	seedSubjectDirect(t, ctx, pool, 1, 999, 1, 2) // S под A=1 с {c1,c2}

	nS, nC, err := repo.ReplaceSubjectScope(ctx, []int64{2},
		[]contentdict.SubjectRow{{SubjectID: 999, ParentID: 2}},
		charcsSeq(999, 2, 3), false)
	if err != nil {
		t.Fatalf("ReplaceSubjectScope: %v", err)
	}
	if nS != 1 || nC != 2 {
		t.Fatalf("counts = %d/%d, want 1/2", nS, nC)
	}
	if got := subjectParentID(t, ctx, pool, 999); got != 2 {
		t.Fatalf("parent of S = %d, want 2", got)
	}
	if got := charcIDsOfSubject(t, ctx, pool, 999); !int64sEqual(got, []int64{2, 3}) {
		t.Fatalf("charcs S = %v, want [2 3] (c1 удалён, c2/c3 есть)", got)
	}
	if got := countRows(t, ctx, pool, "wb_content_characteristics"); got != 2 {
		t.Fatalf("total charcs = %d, want 2 (без stale/дублей)", got)
	}
}

// (4a) Baseline-гонка при ПУСТОЙ meta: A(N=100) фиксирует HWM, поздний B(N=90)
// с «устаревшим» гейтом откатывается внутри tx.
func TestPgContentDictReplaceAllBaselineRaceEmptyMeta(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	parentsA := parentsSeq(100)
	subjectsA := subjectsSeq(1, 100)
	charcsA := charcsOnePerSubject(subjectsA)
	mustReplaceAll(t, ctx, repo, parentsA, subjectsA, charcsA, false, false, false)

	parentsB := parentsSeq(90)
	subjectsB := subjectsSeq(1, 90)
	charcsB := charcsOnePerSubject(subjectsB)
	if _, _, _, err := repo.ReplaceAll(ctx, parentsB, subjectsB, charcsB, false, false, false); err == nil {
		t.Fatalf("ReplaceAll B(N=90) при H=100: want error, got nil")
	}

	if got := countRows(t, ctx, pool, "wb_content_parent_categories"); got != 100 {
		t.Fatalf("parents = %d, want 100 (данные A целы)", got)
	}
	h, err := repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("HighWaterMarks: %v", err)
	}
	if h != (contentdict.HighWaterMarks{Parents: 100, Subjects: 100, Characteristics: 100}) {
		t.Fatalf("HWM = %+v, want 100/100/100", h)
	}
}

// (4b) То же при предзаполненной meta H=80: 90 проходит, поздний 85 отказ.
func TestPgContentDictReplaceAllStaleGatePrefilledMeta(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()
	setHWM(t, ctx, pool, contentdict.HighWaterMarks{Parents: 80, Subjects: 80, Characteristics: 80})

	parentsB := parentsSeq(90)
	subjectsB := subjectsSeq(1, 90)
	charcsB := charcsOnePerSubject(subjectsB)
	mustReplaceAll(t, ctx, repo, parentsB, subjectsB, charcsB, false, false, false)

	parentsC := parentsSeq(85)
	subjectsC := subjectsSeq(1, 85)
	charcsC := charcsOnePerSubject(subjectsC)
	if _, _, _, err := repo.ReplaceAll(ctx, parentsC, subjectsC, charcsC, false, false, false); err == nil {
		t.Fatalf("ReplaceAll C(N=85) при H=90: want error, got nil")
	}
	h, err := repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("HighWaterMarks: %v", err)
	}
	if h.Parents != 90 {
		t.Fatalf("HWM parents = %d, want 90 (отказ не понизил HWM)", h.Parents)
	}
	if got := countRows(t, ctx, pool, "wb_content_parent_categories"); got != 90 {
		t.Fatalf("parents = %d, want 90", got)
	}
}

// (4c) allow-skip доходит до внутри-tx гейта: skipCharcsGate=true понижает
// ТОЛЬКО H_charcs; контр-кейс без skip — отказ, HWM не тронуты.
func TestPgContentDictReplaceAllSkipReachesInTxGate(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	parents := parentsSeq(100)
	subjects := subjectsSeq(1, 100)
	charcs := charcsOnePerSubject(subjects)[:90] // 90 < 100

	setHWM(t, ctx, pool, contentdict.HighWaterMarks{Parents: 100, Subjects: 100, Characteristics: 100})
	mustReplaceAll(t, ctx, repo, parents, subjects, charcs, false, false, true)

	h, err := repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("HighWaterMarks: %v", err)
	}
	if h != (contentdict.HighWaterMarks{Parents: 100, Subjects: 100, Characteristics: 90}) {
		t.Fatalf("HWM после skip = %+v, want 100/100/90 (понижено только skip-измерение)", h)
	}

	// Контр-кейс: те же числа без skip — отказ, данные и HWM не тронуты.
	setHWM(t, ctx, pool, contentdict.HighWaterMarks{Parents: 100, Subjects: 100, Characteristics: 100})
	if _, _, _, err := repo.ReplaceAll(ctx, parents, subjects, charcs, false, false, false); err == nil {
		t.Fatalf("ReplaceAll без skip: want error, got nil")
	}
	h, err = repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("HighWaterMarks: %v", err)
	}
	if h != (contentdict.HighWaterMarks{Parents: 100, Subjects: 100, Characteristics: 100}) {
		t.Fatalf("HWM контр-кейса = %+v, want 100/100/100 (не тронуты)", h)
	}
	if got := countRows(t, ctx, pool, "wb_content_characteristics"); got != 90 {
		t.Fatalf("charcs rows = %d, want 90 (отказ не писал)", got)
	}
}

// (4d) Реальность advisory-замка: cross-connection pg_try_advisory_lock +
// двух-горутинный baseline-кейс (B блокируется на замке A и после коммита
// видит свежий H → отказ).
func TestPgContentDictAdvisoryLockSerializes(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	t.Run("cross-connection try_lock", func(t *testing.T) {
		connA, err := pool.DB().Acquire(ctx)
		if err != nil {
			t.Fatalf("acquire A: %v", err)
		}
		defer connA.Release()

		tx, err := connA.Begin(ctx)
		if err != nil {
			t.Fatalf("begin A: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, contentDictAdvisoryLockSQL); err != nil {
			t.Fatalf("lock A: %v", err)
		}

		connB, err := pool.DB().Acquire(ctx)
		if err != nil {
			t.Fatalf("acquire B: %v", err)
		}
		defer connB.Release()

		var got bool
		if err := connB.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, contentDictAdvisoryLockKey).Scan(&got); err != nil {
			t.Fatalf("try_lock B: %v", err)
		}
		if got {
			t.Fatalf("pg_try_advisory_lock на втором соединении = true при держимом xact-замке")
		}

		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit A: %v", err)
		}
		if err := connB.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, contentDictAdvisoryLockKey).Scan(&got); err != nil {
			t.Fatalf("try_lock B после commit: %v", err)
		}
		if !got {
			t.Fatalf("pg_try_advisory_lock после коммита = false, want true")
		}
		if _, err := connB.Exec(ctx, `SELECT pg_advisory_unlock($1)`, contentDictAdvisoryLockKey); err != nil {
			t.Fatalf("unlock B: %v", err)
		}
	})

	t.Run("two goroutines", func(t *testing.T) {
		// Чистый старт: пустая meta, чтобы baseline-ветка была настоящей.
		for _, table := range contentDictTables {
			if _, err := pool.DB().Exec(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatalf("drop %s: %v", table, err)
			}
		}
		if err := repo.InitSchema(ctx); err != nil {
			t.Fatalf("InitSchema: %v", err)
		}

		locked := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)

		go func() {
			conn, err := pool.DB().Acquire(ctx)
			if err != nil {
				done <- err
				return
			}
			defer conn.Release()
			tx, err := conn.Begin(ctx)
			if err != nil {
				done <- err
				return
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, contentDictAdvisoryLockSQL); err != nil {
				done <- err
				return
			}
			if err := upsertContentDictHWM(ctx, tx, contentdict.HighWaterMarks{Parents: 100, Subjects: 100, Characteristics: 100}); err != nil {
				done <- err
				return
			}
			close(locked)
			<-release
			done <- tx.Commit(ctx)
		}()

		<-locked
		parentsB := parentsSeq(90)
		subjectsB := subjectsSeq(1, 90)
		charcsB := charcsOnePerSubject(subjectsB)
		errB := make(chan error, 1)
		go func() {
			_, _, _, err := repo.ReplaceAll(ctx, parentsB, subjectsB, charcsB, false, false, false)
			errB <- err
		}()

		select {
		case <-errB:
			t.Fatalf("ReplaceAll завершился до коммита держателя замка — блокировки нет")
		case <-time.After(300 * time.Millisecond):
		}

		close(release)
		if err := <-done; err != nil {
			t.Fatalf("commit A: %v", err)
		}
		select {
		case err := <-errB:
			if err == nil {
				t.Fatalf("ReplaceAll B(N=90) после A(N=100): want gate error, got nil")
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("ReplaceAll B не завершился за 15с после коммита A")
		}
	})
}

// (4e) Переезд S A→B в одном scope не даёт ложного shrink.
func TestPgContentDictScopeMoveNoFalseShrink(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	// Seed: A=1, 80 предметов + S=999 с 4 характеристиками; B=2 пуст.
	seedSubjects := subjectsSeq(1, 80)
	seedSubjects = append(seedSubjects, contentdict.SubjectRow{SubjectID: 999, ParentID: 1})
	seedCharcs := charcsSeq(999, 1, 2, 3, 4)
	mustScope(t, ctx, repo, []int64{1}, seedSubjects, seedCharcs, false)

	// Новый срез: те же 80 под A + S под B с НОВЫМ набором из 4.
	newSubjects := subjectsSeq(1, 80)
	newSubjects = append(newSubjects, contentdict.SubjectRow{SubjectID: 999, ParentID: 2})
	newCharcs := charcsSeq(999, 11, 12, 13, 14)
	mustScope(t, ctx, repo, []int64{1, 2}, newSubjects, newCharcs, false)

	if got := countSubjectsUnderParent(t, ctx, pool, 1); got != 80 {
		t.Fatalf("parent 1 subjects = %d, want 80", got)
	}
	if got := subjectParentID(t, ctx, pool, 999); got != 2 {
		t.Fatalf("parent of S = %d, want 2", got)
	}
	if got := charcIDsOfSubject(t, ctx, pool, 999); !int64sEqual(got, []int64{11, 12, 13, 14}) {
		t.Fatalf("charcs S = %v, want [11 12 13 14] (непрерывность набора)", got)
	}
}

// (4f) charcs-гард переехавшего S + атомарность scope при сбое INSERT.
func TestPgContentDictScopeMovedCharcsGuardAndAtomicity(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	seed := func() {
		t.Helper()
		seedSubjects := subjectsSeq(1, 80)
		seedSubjects = append(seedSubjects, contentdict.SubjectRow{SubjectID: 999, ParentID: 1})
		mustScope(t, ctx, repo, []int64{1}, seedSubjects, charcsSeq(999, 1, 2, 3, 4), false)
	}

	t.Run("charcs guard sees old set", func(t *testing.T) {
		seed()
		newSubjects := subjectsSeq(1, 80)
		newSubjects = append(newSubjects, contentdict.SubjectRow{SubjectID: 999, ParentID: 2})

		if _, _, err := repo.ReplaceSubjectScope(ctx, []int64{1, 2}, newSubjects, charcsSeq(999, 11, 12), false); err == nil {
			t.Fatalf("усечённый набор переехавшего S без allowShrink: want error, got nil")
		}
		if got := subjectParentID(t, ctx, pool, 999); got != 1 {
			t.Fatalf("parent of S после отказа = %d, want 1 (rollback)", got)
		}
		if got := charcIDsOfSubject(t, ctx, pool, 999); !int64sEqual(got, []int64{1, 2, 3, 4}) {
			t.Fatalf("charcs S после отказа = %v, want [1 2 3 4]", got)
		}

		mustScope(t, ctx, repo, []int64{1, 2}, newSubjects, charcsSeq(999, 11, 12), true)
		if got := subjectParentID(t, ctx, pool, 999); got != 2 {
			t.Fatalf("parent of S с allowShrink = %d, want 2", got)
		}
		if got := charcIDsOfSubject(t, ctx, pool, 999); !int64sEqual(got, []int64{11, 12}) {
			t.Fatalf("charcs S с allowShrink = %v, want [11 12]", got)
		}
	})

	t.Run("insert failure rolls back whole scope", func(t *testing.T) {
		// Пересоздаём чистый seed (предмет S под A с 4 характеристиками).
		for _, table := range contentDictTables {
			if _, err := pool.DB().Exec(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatalf("drop %s: %v", table, err)
			}
		}
		if err := repo.InitSchema(ctx); err != nil {
			t.Fatalf("InitSchema: %v", err)
		}
		seed()

		// MaxCount=2^31 не влезает в int4: ошибка на INSERT характеристик
		// ПОСЛЕ DELETE subjects/upsert subjects → rollback всего scope.
		overflow := []contentdict.CharacteristicRow{{SubjectID: 999, CharcID: 200, Name: "x", MaxCount: 1 << 31}}
		if _, _, err := repo.ReplaceSubjectScope(ctx,
			[]int64{1},
			[]contentdict.SubjectRow{{SubjectID: 999, ParentID: 1}},
			overflow, true); err == nil {
			t.Fatalf("INSERT с переполнением int4: want error, got nil")
		}

		if got := subjectParentID(t, ctx, pool, 999); got != 1 {
			t.Fatalf("parent of S после сбоя INSERT = %d, want 1 (rollback scope)", got)
		}
		if got := charcIDsOfSubject(t, ctx, pool, 999); !int64sEqual(got, []int64{1, 2, 3, 4}) {
			t.Fatalf("charcs S после сбоя INSERT = %v, want [1 2 3 4]", got)
		}
	})
}

// (5) Shrink-гард subjects: 81 → 41 без флага отказ, с флагом — 41 + каскад.
func TestPgContentDictSubjectsShrinkGuard(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	all := subjectsSeq(1, 81)
	mustScope(t, ctx, repo, []int64{1}, all, charcsOnePerSubject(all), false)

	short := subjectsSeq(1, 41)
	if _, _, err := repo.ReplaceSubjectScope(context.Background(), []int64{1}, short, charcsOnePerSubject(short), false); err == nil {
		t.Fatalf("81→41 без allowShrink: want error, got nil")
	}
	if got := countSubjectsUnderParent(t, ctx, pool, 1); got != 81 {
		t.Fatalf("после отказа subjects = %d, want 81", got)
	}
	if got := countRows(t, ctx, pool, "wb_content_characteristics"); got != 81 {
		t.Fatalf("после отказа charcs = %d, want 81 (не тронуты)", got)
	}

	mustScope(t, ctx, repo, []int64{1}, short, charcsOnePerSubject(short), true)
	if got := countSubjectsUnderParent(t, ctx, pool, 1); got != 41 {
		t.Fatalf("с allowShrink subjects = %d, want 41", got)
	}
	if got := countRows(t, ctx, pool, "wb_content_characteristics"); got != 41 {
		t.Fatalf("с allowShrink charcs = %d, want 41 (каскад чистит)", got)
	}
}

// (5b) Shrink-гард charcs: S с 4 → 2 без флага отказ, с флагом — 2.
func TestPgContentDictCharacteristicsShrinkGuard(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	mustScope(t, ctx, repo, []int64{1}, []contentdict.SubjectRow{{SubjectID: 5, ParentID: 1}}, charcsSeq(5, 1, 2, 3, 4), false)

	if _, _, err := repo.ReplaceSubjectScope(context.Background(), []int64{1},
		[]contentdict.SubjectRow{{SubjectID: 5, ParentID: 1}}, charcsSeq(5, 1, 2), false); err == nil {
		t.Fatalf("4→2 charcs без allowShrink: want error, got nil")
	}
	if got := charcIDsOfSubject(t, ctx, pool, 5); !int64sEqual(got, []int64{1, 2, 3, 4}) {
		t.Fatalf("после отказа charcs = %v, want [1 2 3 4]", got)
	}

	mustScope(t, ctx, repo, []int64{1}, []contentdict.SubjectRow{{SubjectID: 5, ParentID: 1}}, charcsSeq(5, 1, 2), true)
	if got := charcIDsOfSubject(t, ctx, pool, 5); !int64sEqual(got, []int64{1, 2}) {
		t.Fatalf("с allowShrink charcs = %v, want [1 2]", got)
	}
}

// (6) HighWaterMarks: нет таблицы → нули; пустая → нули; неполный набор → ошибка;
// все три → значения.
func TestPgContentDictHighWaterMarks(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	if _, err := pool.DB().Exec(ctx, `DROP TABLE wb_content_meta`); err != nil {
		t.Fatalf("drop meta: %v", err)
	}
	h, err := repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("нет таблицы: HighWaterMarks error = %v, want nil", err)
	}
	if h != (contentdict.HighWaterMarks{}) {
		t.Fatalf("нет таблицы: HWM = %+v, want нули", h)
	}

	if err := repo.InitSchema(ctx); err != nil {
		t.Fatalf("InitSchema: %v", err)
	}
	h, err = repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("пустая таблица: HighWaterMarks error = %v, want nil", err)
	}
	if h != (contentdict.HighWaterMarks{}) {
		t.Fatalf("пустая таблица: HWM = %+v, want нули", h)
	}

	if _, err := pool.DB().Exec(ctx,
		`INSERT INTO wb_content_meta (key, int_value) VALUES ('subjects_high_water', 42)`); err != nil {
		t.Fatalf("insert partial key: %v", err)
	}
	if _, err := repo.HighWaterMarks(ctx); err == nil {
		t.Fatalf("неполный набор ключей: want error (corrupt meta), got nil")
	}

	setHWM(t, ctx, pool, contentdict.HighWaterMarks{Parents: 3, Subjects: 42, Characteristics: 7})
	h, err = repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("полный набор: HighWaterMarks error = %v", err)
	}
	if h != (contentdict.HighWaterMarks{Parents: 3, Subjects: 42, Characteristics: 7}) {
		t.Fatalf("полный набор: HWM = %+v, want 3/42/7", h)
	}
}

// (7) Матрица ReplaceCharacteristicsBySubject.
func TestPgContentDictReplaceCharacteristicsBySubjectMatrix(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	// Существующий предмет S=5 под P=1 с {c1,c2}.
	mustScope(t, ctx, repo, []int64{1}, []contentdict.SubjectRow{{SubjectID: 5, ParentID: 1}}, charcsSeq(5, 1, 2), false)

	t.Run("existing new set", func(t *testing.T) {
		n, err := repo.ReplaceCharacteristicsBySubject(ctx, 5, charcsSeq(5, 2, 3), false)
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if n != 2 {
			t.Fatalf("n = %d, want 2", n)
		}
		if got := charcIDsOfSubject(t, ctx, pool, 5); !int64sEqual(got, []int64{2, 3}) {
			t.Fatalf("charcs = %v, want [2 3]", got)
		}
	})

	t.Run("existing empty set keeps rows", func(t *testing.T) {
		n, err := repo.ReplaceCharacteristicsBySubject(ctx, 5, nil, false)
		if err != nil {
			t.Fatalf("error = %v, want nil (0,nil)", err)
		}
		if n != 0 {
			t.Fatalf("n = %d, want 0", n)
		}
		if got := charcIDsOfSubject(t, ctx, pool, 5); !int64sEqual(got, []int64{2, 3}) {
			t.Fatalf("charcs = %v, want [2 3] (старые строки остались)", got)
		}
	})

	t.Run("nonexistent empty set", func(t *testing.T) {
		if _, err := repo.ReplaceCharacteristicsBySubject(ctx, 404, nil, false); err == nil {
			t.Fatalf("несуществующий предмет + пусто: want error (EXISTS до skip), got nil")
		}
	})

	t.Run("nonexistent nonempty set", func(t *testing.T) {
		if _, err := repo.ReplaceCharacteristicsBySubject(ctx, 404, charcsSeq(404, 1), false); err == nil {
			t.Fatalf("несуществующий предмет + набор: want error, got nil")
		}
	})

	t.Run("shrink without flag", func(t *testing.T) {
		if _, err := repo.ReplaceCharacteristicsBySubject(ctx, 5, charcsSeq(5, 2), false); err == nil {
			t.Fatalf("2→1 без allowShrink: want error, got nil")
		}
		if got := charcIDsOfSubject(t, ctx, pool, 5); !int64sEqual(got, []int64{2, 3}) {
			t.Fatalf("charcs = %v, want [2 3] (не тронуты)", got)
		}
	})

	t.Run("shrink with flag", func(t *testing.T) {
		n, err := repo.ReplaceCharacteristicsBySubject(ctx, 5, charcsSeq(5, 2), true)
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if n != 1 {
			t.Fatalf("n = %d, want 1", n)
		}
		if got := charcIDsOfSubject(t, ctx, pool, 5); !int64sEqual(got, []int64{2}) {
			t.Fatalf("charcs = %v, want [2]", got)
		}
	})
}

// (8) Guard от пустого ответа НА НЕПУСТЫХ данных: строки и HWM не тронуты.
func TestPgContentDictEmptyGuardsKeepData(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	parents := []contentdict.ParentCategoryRow{{ParentID: 1}}
	subjects := []contentdict.SubjectRow{{SubjectID: 5, ParentID: 1}}
	charcs := charcsSeq(5, 1, 2)
	mustReplaceAll(t, ctx, repo, parents, subjects, charcs, false, false, false)

	nP, nS, nC, err := repo.ReplaceAll(ctx, nil, subjects, charcs, false, false, false)
	if err != nil || nP != 0 || nS != 0 || nC != 0 {
		t.Fatalf("ReplaceAll(empty parents) = %d/%d/%d, %v; want 0/0/0, nil", nP, nS, nC, err)
	}
	if got := countRows(t, ctx, pool, "wb_content_parent_categories"); got != 1 {
		t.Fatalf("parents = %d, want 1", got)
	}
	if got := countRows(t, ctx, pool, "wb_content_subjects"); got != 1 {
		t.Fatalf("subjects = %d, want 1", got)
	}
	h, err := repo.HighWaterMarks(ctx)
	if err != nil {
		t.Fatalf("HighWaterMarks: %v", err)
	}
	if h != (contentdict.HighWaterMarks{Parents: 1, Subjects: 1, Characteristics: 2}) {
		t.Fatalf("HWM = %+v, want 1/1/2 (не тронуты)", h)
	}

	nS, nC, err = repo.ReplaceSubjectScope(ctx, []int64{1}, nil, nil, false)
	if err != nil || nS != 0 || nC != 0 {
		t.Fatalf("ReplaceSubjectScope(empty subjects) = %d/%d, %v; want 0/0, nil", nS, nC, err)
	}
	if got := countSubjectsUnderParent(t, ctx, pool, 1); got != 1 {
		t.Fatalf("subjects P=1 = %d, want 1 (guard до DELETE)", got)
	}

	n, err := repo.ReplaceCharacteristicsBySubject(ctx, 5, nil, false)
	if err != nil || n != 0 {
		t.Fatalf("ReplaceCharacteristicsBySubject(empty) = %d, %v; want 0, nil", n, err)
	}
	if got := charcIDsOfSubject(t, ctx, pool, 5); !int64sEqual(got, []int64{1, 2}) {
		t.Fatalf("charcs S = %v, want [1 2] (guard до DELETE)", got)
	}
}

// (9) AllowEmptyCharcs: subjects=[S], charcs=[] при allowShrink=true — старые
// характеристики S удалены явным DELETE, вставки нет.
func TestPgContentDictScopeEmptyCharcsStaleCleanup(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	mustScope(t, ctx, repo, []int64{1}, []contentdict.SubjectRow{{SubjectID: 5, ParentID: 1}}, charcsSeq(5, 1, 2), false)

	mustScope(t, ctx, repo, []int64{1}, []contentdict.SubjectRow{{SubjectID: 5, ParentID: 1}}, nil, true)

	if got := countSubjectsUnderParent(t, ctx, pool, 1); got != 1 {
		t.Fatalf("subjects P=1 = %d, want 1", got)
	}
	if got := charcIDsOfSubject(t, ctx, pool, 5); len(got) != 0 {
		t.Fatalf("charcs S = %v, want [] (stale очищен шагом 6)", got)
	}
}

// (10) first-wins dedup на всех трёх путях + конфликтующий parent_id.
func TestPgContentDictDedupAllPaths(t *testing.T) {
	repo, pool := newPgContentDictTestRepo(t)
	ctx := context.Background()

	t.Run("scope same duplicate", func(t *testing.T) {
		subjects := []contentdict.SubjectRow{
			{SubjectID: 11, ParentID: 1},
			{SubjectID: 11, ParentID: 1},
		}
		charcs := []contentdict.CharacteristicRow{
			{SubjectID: 11, CharcID: 1},
			{SubjectID: 11, CharcID: 1},
		}
		nS, nC, err := repo.ReplaceSubjectScope(ctx, []int64{1}, subjects, charcs, false)
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if nS != 1 || nC != 1 {
			t.Fatalf("counts = %d/%d, want 1/1 (post-dedup)", nS, nC)
		}
		if got := countSubjectsUnderParent(t, ctx, pool, 1); got != 1 {
			t.Fatalf("subjects = %d, want 1", got)
		}
	})

	t.Run("scope conflicting parent", func(t *testing.T) {
		beforeSubjects := countRows(t, ctx, pool, "wb_content_subjects")
		beforeCharcs := countRows(t, ctx, pool, "wb_content_characteristics")
		subjects := []contentdict.SubjectRow{
			{SubjectID: 9, ParentID: 1},
			{SubjectID: 9, ParentID: 2},
		}
		if _, _, err := repo.ReplaceSubjectScope(ctx, []int64{1, 2}, subjects, nil, true); err == nil {
			t.Fatalf("конфликтующий subject_id (разные parent_id): want error, got nil")
		}
		if got := countRows(t, ctx, pool, "wb_content_subjects"); got != beforeSubjects {
			t.Fatalf("subjects = %d, want %d (ничего не записано)", got, beforeSubjects)
		}
		if got := countRows(t, ctx, pool, "wb_content_characteristics"); got != beforeCharcs {
			t.Fatalf("charcs = %d, want %d (ничего не записано)", got, beforeCharcs)
		}
	})

	t.Run("replace all duplicates", func(t *testing.T) {
		parents := []contentdict.ParentCategoryRow{{ParentID: 7}}
		subjects := []contentdict.SubjectRow{
			{SubjectID: 70, ParentID: 7},
			{SubjectID: 70, ParentID: 7},
		}
		charcs := []contentdict.CharacteristicRow{
			{SubjectID: 70, CharcID: 1},
			{SubjectID: 70, CharcID: 1},
		}
		nP, nS, nC, err := repo.ReplaceAll(ctx, parents, subjects, charcs, false, false, false)
		if err != nil {
			t.Fatalf("ReplaceAll: %v", err)
		}
		if nP != 1 || nS != 1 || nC != 1 {
			t.Fatalf("counts = %d/%d/%d, want 1/1/1 (post-dedup, без PK violation)", nP, nS, nC)
		}
	})

	t.Run("charcs by subject duplicates", func(t *testing.T) {
		mustScope(t, ctx, repo, []int64{8}, []contentdict.SubjectRow{{SubjectID: 80, ParentID: 8}}, nil, false)
		rows := []contentdict.CharacteristicRow{
			{SubjectID: 80, CharcID: 1},
			{SubjectID: 80, CharcID: 1},
			{SubjectID: 80, CharcID: 2},
		}
		n, err := repo.ReplaceCharacteristicsBySubject(ctx, 80, rows, false)
		if err != nil {
			t.Fatalf("error = %v (dedup обязателен: путь без ON CONFLICT)", err)
		}
		if n != 2 {
			t.Fatalf("n = %d, want 2 (post-dedup)", n)
		}
		if got := charcIDsOfSubject(t, ctx, pool, 80); !int64sEqual(got, []int64{1, 2}) {
			t.Fatalf("charcs = %v, want [1 2]", got)
		}
	})
}
