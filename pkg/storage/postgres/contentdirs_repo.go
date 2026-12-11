package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilkoid/poncho-ai/pkg/contentdirs"
)

// Compile-time assertions: репозиторий реализует Writer и SubjectLister.
var _ contentdirs.Writer = (*PgContentDirsRepo)(nil)
var _ contentdirs.SubjectLister = (*PgContentDirsRepo)(nil)

// PgContentDirsRepo — focused PG-репозиторий справочников значений WB Content API.
type PgContentDirsRepo struct {
	pool *pgxpool.Pool
}

// NewPgContentDirsRepo создаёт репозиторий поверх пула.
func NewPgContentDirsRepo(pool *pgxpool.Pool) *PgContentDirsRepo {
	return &PgContentDirsRepo{pool: pool}
}

// InitSchema создаёт 9 таблиц справочников (каждый DDL отдельным Exec).
func (r *PgContentDirsRepo) InitSchema(ctx context.Context) error {
	return initContentDirsSchema(ctx, r.pool)
}

// ============================================================================
// Константы: advisory-замок, чанк, INSERT-префиксы и их колонки.
//
// ОДИН advisory-ключ берут все writers первым statement'ом tx —
// сериализация любых записей словаря. Ключ — 0x5756423044495253 («WVB0DIRS»,
// decimal 6293290304368366163), не пересекается с contentdict
// (0x57564230434F4E54 «WVB0CONT»).
// ============================================================================

const (
	// contentDirsAdvisoryLockKey — единый ключ всех писателей справочников.
	contentDirsAdvisoryLockKey int64 = 0x5756423044495253 // «WVB0DIRS»

	// contentDirsAdvisoryLockSQL — замок с ТОЙ ЖЕ константой (decimal).
	contentDirsAdvisoryLockSQL = `SELECT pg_advisory_xact_lock(6293290304368366163)`

	// contentDirsChunkSize — размер чанка multi-row INSERT (канон 500).
	contentDirsChunkSize = 500
)

// contentDirsOnConflictSQL — после DELETE конфликтов нет; DO NOTHING —
// страховка от неожиданного дубля (репозиторий дедупит вход).
const contentDirsOnConflictSQL = `ON CONFLICT DO NOTHING`

// Колонки INSERT-префиксов (loaded_at НЕ входит — DDL-дефолт; DDL = cols+1).
const (
	contentDirsColorsCols       = 2
	contentDirsKindsCols        = 1
	contentDirsCountriesCols    = 3
	contentDirsSeasonsCols      = 1
	contentDirsVatCols          = 1
	contentDirsTNVEDCols        = 2
	contentDirsOKPDCols         = 2
	contentDirsSubjectTNVEDCols = 3
	contentDirsSubjectOKPDCols  = 2
)

const contentDirsColorsPrefixSQL = `INSERT INTO wb_content_dir_colors (name, parent_name) VALUES `

const contentDirsKindsPrefixSQL = `INSERT INTO wb_content_dir_kinds (kind) VALUES `

const contentDirsCountriesPrefixSQL = `INSERT INTO wb_content_dir_countries (country_id, name, full_name) VALUES `

const contentDirsSeasonsPrefixSQL = `INSERT INTO wb_content_dir_seasons (season) VALUES `

const contentDirsVatPrefixSQL = `INSERT INTO wb_content_dir_vat (rate) VALUES `

const contentDirsTNVEDPrefixSQL = `INSERT INTO wb_content_dir_tnved (tnved, description) VALUES `

const contentDirsOKPDPrefixSQL = `INSERT INTO wb_content_dir_okpd (okpd2, description) VALUES `

const contentDirsSubjectTNVEDPrefixSQL = `INSERT INTO wb_content_dir_subject_tnved (subject_id, tnved, is_kiz) VALUES `

const contentDirsSubjectOKPDPrefixSQL = `INSERT INTO wb_content_dir_subject_okpd (subject_id, okpd2) VALUES `

// ============================================================================
// Глобальные справочники: полная замена в одной tx; пустой набор — ошибка
// (T23, старые строки целы).
// ============================================================================

// ReplaceColors заменяет справочник цветов целиком.
func (r *PgContentDirsRepo) ReplaceColors(ctx context.Context, rows []contentdirs.Color) (int, error) {
	rows, err := dedupPgColors(rows)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, fmt.Errorf("contentdirs replace_colors: пустой набор — замена отклонена, старые строки целы")
	}
	args := make([]any, 0, len(rows)*contentDirsColorsCols)
	for _, row := range rows {
		args = append(args, row.Name, row.ParentName)
	}
	return r.replaceTable(ctx, "colors", `DELETE FROM wb_content_dir_colors`,
		contentDirsColorsPrefixSQL, contentDirsColorsCols, args, len(rows))
}

// ReplaceKinds заменяет справочник полов/видов целиком.
func (r *PgContentDirsRepo) ReplaceKinds(ctx context.Context, rows []string) (int, error) {
	rows = dedupPgStrings(rows)
	if len(rows) == 0 {
		return 0, fmt.Errorf("contentdirs replace_kinds: пустой набор — замена отклонена, старые строки целы")
	}
	args := make([]any, 0, len(rows))
	for _, row := range rows {
		args = append(args, row)
	}
	return r.replaceTable(ctx, "kinds", `DELETE FROM wb_content_dir_kinds`,
		contentDirsKindsPrefixSQL, contentDirsKindsCols, args, len(rows))
}

// ReplaceCountries заменяет справочник стран целиком.
func (r *PgContentDirsRepo) ReplaceCountries(ctx context.Context, rows []contentdirs.Country) (int, error) {
	rows, err := dedupPgCountries(rows)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, fmt.Errorf("contentdirs replace_countries: пустой набор — замена отклонена, старые строки целы")
	}
	args := make([]any, 0, len(rows)*contentDirsCountriesCols)
	for _, row := range rows {
		args = append(args, row.ID, row.Name, row.FullName)
	}
	return r.replaceTable(ctx, "countries", `DELETE FROM wb_content_dir_countries`,
		contentDirsCountriesPrefixSQL, contentDirsCountriesCols, args, len(rows))
}

// ReplaceSeasons заменяет справочник сезонов целиком.
func (r *PgContentDirsRepo) ReplaceSeasons(ctx context.Context, rows []string) (int, error) {
	rows = dedupPgStrings(rows)
	if len(rows) == 0 {
		return 0, fmt.Errorf("contentdirs replace_seasons: пустой набор — замена отклонена, старые строки целы")
	}
	args := make([]any, 0, len(rows))
	for _, row := range rows {
		args = append(args, row)
	}
	return r.replaceTable(ctx, "seasons", `DELETE FROM wb_content_dir_seasons`,
		contentDirsSeasonsPrefixSQL, contentDirsSeasonsCols, args, len(rows))
}

// ReplaceVats заменяет справочник ставок НДС целиком.
func (r *PgContentDirsRepo) ReplaceVats(ctx context.Context, rows []string) (int, error) {
	rows = dedupPgStrings(rows)
	if len(rows) == 0 {
		return 0, fmt.Errorf("contentdirs replace_vat: пустой набор — замена отклонена, старые строки целы")
	}
	args := make([]any, 0, len(rows))
	for _, row := range rows {
		args = append(args, row)
	}
	return r.replaceTable(ctx, "vat", `DELETE FROM wb_content_dir_vat`,
		contentDirsVatPrefixSQL, contentDirsVatCols, args, len(rows))
}

// ReplaceTNVED заменяет полный справочник ТН ВЭД целиком.
func (r *PgContentDirsRepo) ReplaceTNVED(ctx context.Context, rows []contentdirs.TNVEDCode) (int, error) {
	rows, err := dedupPgTNVEDCodes(rows)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, fmt.Errorf("contentdirs replace_tnved: пустой набор — замена отклонена, старые строки целы")
	}
	args := make([]any, 0, len(rows)*contentDirsTNVEDCols)
	for _, row := range rows {
		args = append(args, row.Code, row.Description)
	}
	return r.replaceTable(ctx, "tnved", `DELETE FROM wb_content_dir_tnved`,
		contentDirsTNVEDPrefixSQL, contentDirsTNVEDCols, args, len(rows))
}

// ReplaceOKPD заменяет полный справочник ОКПД2 целиком.
func (r *PgContentDirsRepo) ReplaceOKPD(ctx context.Context, rows []contentdirs.OKPDCode) (int, error) {
	rows, err := dedupPgOKPDCodes(rows)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, fmt.Errorf("contentdirs replace_okpd: пустой набор — замена отклонена, старые строки целы")
	}
	args := make([]any, 0, len(rows)*contentDirsOKPDCols)
	for _, row := range rows {
		args = append(args, row.Code, row.Description)
	}
	return r.replaceTable(ctx, "okpd", `DELETE FROM wb_content_dir_okpd`,
		contentDirsOKPDPrefixSQL, contentDirsOKPDCols, args, len(rows))
}

// replaceTable исполняет полную замену таблицы: tx + advisory-замок (первый
// statement) → DELETE → чанковые INSERT → commit.
func (r *PgContentDirsRepo) replaceTable(ctx context.Context, name, deleteSQL, prefix string, cols int, args []any, n int) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s tx: %w", name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Первое действие tx — единый advisory-замок всех писателей.
	if _, err := tx.Exec(ctx, contentDirsAdvisoryLockSQL); err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s advisory lock: %w", name, err)
	}

	if _, err := tx.Exec(ctx, deleteSQL); err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s delete: %w", name, err)
	}
	if err := insertContentDirsChunks(ctx, tx, prefix, cols, args, n); err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s insert: %w", name, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s commit: %w", name, err)
	}
	return n, nil
}

// ============================================================================
// Subject-справочники: scoped replace одной tx на пакет:
// DELETE WHERE subject_id = ANY(scope) + INSERT.
// ============================================================================

// ReplaceSubjectTNVED заменяет привязки «предмет → ТНВЭД» в scope.
func (r *PgContentDirsRepo) ReplaceSubjectTNVED(ctx context.Context, scope []int64, rows []contentdirs.SubjectTNVED) (int, error) {
	scope = dedupPgIDs(scope)
	rows, err := dedupPgSubjectTNVED(rows)
	if err != nil {
		return 0, err
	}
	if len(scope) == 0 {
		if len(rows) > 0 {
			return 0, fmt.Errorf("contentdirs replace_subject_tnved: пустой scope при %d строках — контракт области нарушен", len(rows))
		}
		return 0, nil
	}
	scopeSet := make(map[int64]bool, len(scope))
	for _, id := range scope {
		scopeSet[id] = true
	}
	for _, row := range rows {
		if !scopeSet[row.SubjectID] {
			return 0, fmt.Errorf("contentdirs replace_subject_tnved: subject_id %d вне scope — контракт области нарушен", row.SubjectID)
		}
	}

	args := make([]any, 0, len(rows)*contentDirsSubjectTNVEDCols)
	for _, row := range rows {
		args = append(args, row.SubjectID, row.Code, row.IsKiz)
	}
	return r.replaceSubjectScope(ctx, "subject_tnved",
		`DELETE FROM wb_content_dir_subject_tnved WHERE subject_id = ANY($1::bigint[])`,
		scope, contentDirsSubjectTNVEDPrefixSQL, contentDirsSubjectTNVEDCols, args, len(rows))
}

// ReplaceSubjectOKPD заменяет привязки «предмет → ОКПД2» в scope.
func (r *PgContentDirsRepo) ReplaceSubjectOKPD(ctx context.Context, scope []int64, rows []contentdirs.SubjectOKPD) (int, error) {
	scope = dedupPgIDs(scope)
	rows, err := dedupPgSubjectOKPD(rows)
	if err != nil {
		return 0, err
	}
	if len(scope) == 0 {
		if len(rows) > 0 {
			return 0, fmt.Errorf("contentdirs replace_subject_okpd: пустой scope при %d строках — контракт области нарушен", len(rows))
		}
		return 0, nil
	}
	scopeSet := make(map[int64]bool, len(scope))
	for _, id := range scope {
		scopeSet[id] = true
	}
	for _, row := range rows {
		if !scopeSet[row.SubjectID] {
			return 0, fmt.Errorf("contentdirs replace_subject_okpd: subject_id %d вне scope — контракт области нарушен", row.SubjectID)
		}
	}

	args := make([]any, 0, len(rows)*contentDirsSubjectOKPDCols)
	for _, row := range rows {
		args = append(args, row.SubjectID, row.Code)
	}
	return r.replaceSubjectScope(ctx, "subject_okpd",
		`DELETE FROM wb_content_dir_subject_okpd WHERE subject_id = ANY($1::bigint[])`,
		scope, contentDirsSubjectOKPDPrefixSQL, contentDirsSubjectOKPDCols, args, len(rows))
}

// replaceSubjectScope исполняет scoped replace: tx + advisory-замок (первый
// statement) → DELETE по scope → чанковые INSERT → commit.
func (r *PgContentDirsRepo) replaceSubjectScope(ctx context.Context, name, deleteSQL string, scope []int64, prefix string, cols int, args []any, n int) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s tx: %w", name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Первое действие tx — единый advisory-замок всех писателей.
	if _, err := tx.Exec(ctx, contentDirsAdvisoryLockSQL); err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s advisory lock: %w", name, err)
	}

	if _, err := tx.Exec(ctx, deleteSQL, scope); err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s delete: %w", name, err)
	}
	if n > 0 {
		if err := insertContentDirsChunks(ctx, tx, prefix, cols, args, n); err != nil {
			return 0, fmt.Errorf("contentdirs replace_%s insert: %w", name, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("contentdirs replace_%s commit: %w", name, err)
	}
	return n, nil
}

// insertContentDirsChunks вставляет n строк чанками по contentDirsChunkSize.
func insertContentDirsChunks(ctx context.Context, tx pgx.Tx, prefix string, cols int, args []any, n int) error {
	for start := 0; start < n; start += contentDirsChunkSize {
		end := start + contentDirsChunkSize
		if end > n {
			end = n
		}
		part := end - start
		query := BuildMultiRowInsert(prefix, contentDirsOnConflictSQL, part, cols)
		if _, err := tx.Exec(ctx, query, args[start*cols:end*cols]...); err != nil {
			return fmt.Errorf("chunk %d..%d: %w", start, end, err)
		}
	}
	return nil
}

// ============================================================================
// Counts — фактические totals девяти таблиц.
// ============================================================================

// Counts читает count(*) всех таблиц справочников.
func (r *PgContentDirsRepo) Counts(ctx context.Context) (contentdirs.Counts, error) {
	var c contentdirs.Counts
	totals := []struct {
		table string
		dest  *int64
	}{
		{"wb_content_dir_colors", &c.Colors},
		{"wb_content_dir_kinds", &c.Kinds},
		{"wb_content_dir_countries", &c.Countries},
		{"wb_content_dir_seasons", &c.Seasons},
		{"wb_content_dir_vat", &c.Vats},
		{"wb_content_dir_tnved", &c.TNVED},
		{"wb_content_dir_okpd", &c.OKPD},
		{"wb_content_dir_subject_tnved", &c.SubjectTNVED},
		{"wb_content_dir_subject_okpd", &c.SubjectOKPD},
	}
	for _, q := range totals {
		if err := r.pool.QueryRow(ctx, "SELECT count(*) FROM "+q.table).Scan(q.dest); err != nil {
			return contentdirs.Counts{}, fmt.Errorf("contentdirs counts %s: %w", q.table, err)
		}
	}
	if err := r.pool.QueryRow(ctx,
		`SELECT count(DISTINCT subject_id) FROM wb_content_dir_subject_tnved`).Scan(&c.SubjectTNVEDSubjects); err != nil {
		return contentdirs.Counts{}, fmt.Errorf("contentdirs counts subject_tnved subjects: %w", err)
	}
	if err := r.pool.QueryRow(ctx,
		`SELECT count(DISTINCT subject_id) FROM wb_content_dir_subject_okpd`).Scan(&c.SubjectOKPDSubjects); err != nil {
		return contentdirs.Counts{}, fmt.Errorf("contentdirs counts subject_okpd subjects: %w", err)
	}
	return c, nil
}

// ============================================================================
// SubjectLister — список предметов из wb_content_subjects (домен contentdict).
// ============================================================================

// SubjectIDs читает предметы, по которым идут subject-ручки. Таблицы нет →
// понятная ошибка «сначала запустите download-wb-content-dict-v2».
func (r *PgContentDirsRepo) SubjectIDs(ctx context.Context) ([]int64, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		`SELECT to_regclass('public.wb_content_subjects') IS NOT NULL`).Scan(&exists); err != nil {
		return nil, fmt.Errorf("contentdirs subjects: to_regclass: %w", err)
	}
	if !exists {
		return nil, fmt.Errorf("contentdirs: таблица wb_content_subjects отсутствует — сначала запустите download-wb-content-dict-v2")
	}

	rows, err := r.pool.Query(ctx, `SELECT subject_id FROM wb_content_subjects ORDER BY subject_id`)
	if err != nil {
		return nil, fmt.Errorf("contentdirs subjects: query: %w", err)
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("contentdirs subjects: scan: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("contentdirs subjects: rows: %w", err)
	}
	return ids, nil
}

// ============================================================================
// Dedup — вторая линия защиты (первая — Downloader).
// ============================================================================

// dedupPgIDs — first-wins по int64.
func dedupPgIDs(in []int64) []int64 {
	seen := make(map[int64]bool, len(in))
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// dedupPgStrings — first-wins по значению.
func dedupPgStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// dedupPgColors — first-wins по name; конфликт parent_name — ошибка.
func dedupPgColors(in []contentdirs.Color) ([]contentdirs.Color, error) {
	idx := make(map[string]int, len(in))
	out := make([]contentdirs.Color, 0, len(in))
	for _, row := range in {
		if i, ok := idx[row.Name]; ok {
			if out[i].ParentName != row.ParentName {
				return nil, fmt.Errorf("contentdirs: цвет %q пришёл с разными parent_name — аномалия API, записей нет", row.Name)
			}
			continue
		}
		idx[row.Name] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupPgCountries — first-wins по country_id; конфликт значения — ошибка.
func dedupPgCountries(in []contentdirs.Country) ([]contentdirs.Country, error) {
	idx := make(map[int64]int, len(in))
	out := make([]contentdirs.Country, 0, len(in))
	for _, row := range in {
		if i, ok := idx[row.ID]; ok {
			if out[i].Name != row.Name || out[i].FullName != row.FullName {
				return nil, fmt.Errorf("contentdirs: страна id=%d пришла с разными значениями — аномалия API, записей нет", row.ID)
			}
			continue
		}
		idx[row.ID] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupPgTNVEDCodes — first-wins по коду; конфликт description — ошибка.
func dedupPgTNVEDCodes(in []contentdirs.TNVEDCode) ([]contentdirs.TNVEDCode, error) {
	idx := make(map[string]int, len(in))
	out := make([]contentdirs.TNVEDCode, 0, len(in))
	for _, row := range in {
		if i, ok := idx[row.Code]; ok {
			if out[i].Description != row.Description {
				return nil, fmt.Errorf("contentdirs: ТНВЭД %q пришёл с разными описаниями — аномалия API, записей нет", row.Code)
			}
			continue
		}
		idx[row.Code] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupPgOKPDCodes — first-wins по коду; конфликт description — ошибка.
func dedupPgOKPDCodes(in []contentdirs.OKPDCode) ([]contentdirs.OKPDCode, error) {
	idx := make(map[string]int, len(in))
	out := make([]contentdirs.OKPDCode, 0, len(in))
	for _, row := range in {
		if i, ok := idx[row.Code]; ok {
			if out[i].Description != row.Description {
				return nil, fmt.Errorf("contentdirs: ОКПД2 %q пришёл с разными описаниями — аномалия API, записей нет", row.Code)
			}
			continue
		}
		idx[row.Code] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupPgSubjectTNVED — first-wins по (subject_id, tnved); конфликт is_kiz — ошибка.
func dedupPgSubjectTNVED(in []contentdirs.SubjectTNVED) ([]contentdirs.SubjectTNVED, error) {
	type key struct {
		subjectID int64
		code      string
	}
	idx := make(map[key]int, len(in))
	out := make([]contentdirs.SubjectTNVED, 0, len(in))
	for _, row := range in {
		k := key{subjectID: row.SubjectID, code: row.Code}
		if i, ok := idx[k]; ok {
			if out[i].IsKiz != row.IsKiz {
				return nil, fmt.Errorf("contentdirs: ТНВЭД %q предмета %d пришёл с разными is_kiz — аномалия API, записей нет",
					row.Code, row.SubjectID)
			}
			continue
		}
		idx[k] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupPgSubjectOKPD — first-wins по (subject_id, okpd2).
func dedupPgSubjectOKPD(in []contentdirs.SubjectOKPD) ([]contentdirs.SubjectOKPD, error) {
	type key struct {
		subjectID int64
		code      string
	}
	seen := make(map[key]bool, len(in))
	out := make([]contentdirs.SubjectOKPD, 0, len(in))
	for _, row := range in {
		k := key{subjectID: row.SubjectID, code: row.Code}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, row)
	}
	return out, nil
}
