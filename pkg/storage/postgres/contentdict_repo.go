package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilkoid/poncho-ai/pkg/contentdict"
)

// Compile-time assertion: PgContentDictRepo реализует contentdict.Writer.
var _ contentdict.Writer = (*PgContentDictRepo)(nil)

// PgContentDictRepo — focused PG-репозиторий справочника WB Content API.
type PgContentDictRepo struct {
	pool *pgxpool.Pool
}

// NewPgContentDictRepo создаёт репозиторий поверх пула.
func NewPgContentDictRepo(pool *pgxpool.Pool) *PgContentDictRepo {
	return &PgContentDictRepo{pool: pool}
}

// InitSchema создаёт таблицы словаря (каждый DDL отдельным Exec).
func (r *PgContentDictRepo) InitSchema(ctx context.Context) error {
	return initContentDictSchema(ctx, r.pool)
}

// ============================================================================
// Константы: advisory-замок, ключи HWM, чанк, INSERT-префиксы и их колонки.
//
// ОДИН advisory-ключ берут ВСЕ четыре писателя первым statement'ом tx:
// сериализация любых записей словаря независимо от состояния wb_content_meta
// (FOR UPDATE по ключам на пустой таблице блокировок не берёт — baseline-гонка
// двух полных прогонов закрывается только advisory-замком). Ключ —
// 0x57564230434F4E54 («WBCONT»), в репозитории других advisory-замков нет.
// ============================================================================

const (
	// contentDictAdvisoryLockKey — единый ключ всех писателей словаря.
	contentDictAdvisoryLockKey int64 = 0x57564230434F4E54 // «WBCONT»

	// contentDictAdvisoryLockSQL — замок с ТОЙ ЖЕ константой (decimal).
	contentDictAdvisoryLockSQL = `SELECT pg_advisory_xact_lock(6293290304351981140)`

	// contentDictChunkSize — размер чанка multi-row INSERT (канон 500).
	contentDictChunkSize = 500
)

// Ключи wb_content_meta (три измерения high-water mark).
const (
	contentDictHWMParentsKey  = "parent_categories_high_water"
	contentDictHWMSubjectsKey = "subjects_high_water"
	contentDictHWMCharcsKey   = "characteristics_high_water"
)

// contentDictHWMKeys — ключи в фиксированном порядке для чтения/записи.
var contentDictHWMKeys = []string{
	contentDictHWMParentsKey,
	contentDictHWMSubjectsKey,
	contentDictHWMCharcsKey,
}

// Колонки INSERT-префиксов (updated_at НЕ входит — DDL-дефолт; DDL = cols+1).
const (
	contentDictParentsCols         = 3
	contentDictSubjectsCols        = 4
	contentDictCharacteristicsCols = 11
	contentDictMetaCols            = 2
)

const contentDictParentsPrefixSQL = `INSERT INTO wb_content_parent_categories (parent_id, name, is_visible) VALUES `

const contentDictParentsOnConflictSQL = `
ON CONFLICT (parent_id) DO UPDATE SET
    name = EXCLUDED.name,
    is_visible = EXCLUDED.is_visible,
    updated_at = now()
`

const contentDictSubjectsPrefixSQL = `INSERT INTO wb_content_subjects (subject_id, parent_id, subject_name, parent_name) VALUES `

const contentDictSubjectsOnConflictSQL = `
ON CONFLICT (subject_id) DO UPDATE SET
    parent_id = EXCLUDED.parent_id,
    subject_name = EXCLUDED.subject_name,
    parent_name = EXCLUDED.parent_name,
    updated_at = now()
`

const contentDictCharacteristicsPrefixSQL = `INSERT INTO wb_content_characteristics (
    subject_id, charc_id, name, required, unit_name, max_count, popular,
    charc_type, has_filter, is_variable, exist_named_field
) VALUES `

const contentDictCharacteristicsOnConflictSQL = `
ON CONFLICT (subject_id, charc_id) DO UPDATE SET
    name = EXCLUDED.name,
    required = EXCLUDED.required,
    unit_name = EXCLUDED.unit_name,
    max_count = EXCLUDED.max_count,
    popular = EXCLUDED.popular,
    charc_type = EXCLUDED.charc_type,
    has_filter = EXCLUDED.has_filter,
    is_variable = EXCLUDED.is_variable,
    exist_named_field = EXCLUDED.exist_named_field,
    updated_at = now()
`

const contentDictMetaPrefixSQL = `INSERT INTO wb_content_meta (key, int_value) VALUES `

const contentDictMetaOnConflictSQL = `
ON CONFLICT (key) DO UPDATE SET
    int_value = EXCLUDED.int_value,
    updated_at = now()
`

// ============================================================================
// HighWaterMarks — чтение трёх ключей (контракт нулей/ошибки §6.3 плана).
// ============================================================================

// contentDictQuerier — минимальный интерфейс чтения, общий для пула и tx.
type contentDictQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// HighWaterMarks читает HWM без замка (это чтение). Таблицы нет → нули, nil;
// пустая → нули, nil; неполный набор ключей в непустой → ошибка (corrupt meta),
// а не дозаполнение нулями: недостающий ключ молча отключил бы гейт измерения.
func (r *PgContentDictRepo) HighWaterMarks(ctx context.Context) (contentdict.HighWaterMarks, error) {
	return readContentDictHWM(ctx, r.pool)
}

func readContentDictHWM(ctx context.Context, q contentDictQuerier) (contentdict.HighWaterMarks, error) {
	var exists bool
	if err := q.QueryRow(ctx, `SELECT to_regclass('public.wb_content_meta') IS NOT NULL`).Scan(&exists); err != nil {
		return contentdict.HighWaterMarks{}, fmt.Errorf("contentdict meta: to_regclass: %w", err)
	}
	if !exists {
		return contentdict.HighWaterMarks{}, nil
	}

	rows, err := q.Query(ctx, `SELECT key, int_value FROM wb_content_meta WHERE key = ANY($1::text[])`, contentDictHWMKeys)
	if err != nil {
		return contentdict.HighWaterMarks{}, fmt.Errorf("contentdict meta: query: %w", err)
	}
	defer rows.Close()

	vals := make(map[string]int, len(contentDictHWMKeys))
	for rows.Next() {
		var key string
		var value int64
		if err := rows.Scan(&key, &value); err != nil {
			return contentdict.HighWaterMarks{}, fmt.Errorf("contentdict meta: scan: %w", err)
		}
		vals[key] = int(value)
	}
	if err := rows.Err(); err != nil {
		return contentdict.HighWaterMarks{}, fmt.Errorf("contentdict meta: rows: %w", err)
	}

	if len(vals) == 0 {
		return contentdict.HighWaterMarks{}, nil
	}
	if len(vals) != len(contentDictHWMKeys) {
		return contentdict.HighWaterMarks{}, fmt.Errorf(
			"contentdict meta: неполный набор high-water ключей (%d из %d) — corrupt meta, прогон без записей",
			len(vals), len(contentDictHWMKeys))
	}
	return contentdict.HighWaterMarks{
		Parents:         vals[contentDictHWMParentsKey],
		Subjects:        vals[contentDictHWMSubjectsKey],
		Characteristics: vals[contentDictHWMCharcsKey],
	}, nil
}

// ============================================================================
// ReplaceAll — полная замена + HWM одной транзакцией.
// ============================================================================

// ReplaceAll заменяет словарь целиком и обновляет три HWM В ОДНОЙ tx.
//
// Порядок: advisory-замок (первый statement) → чтение HWM → повторная проверка
// трёх гейтов по СВЕЖИМ значениям (forceFull снимает все; skipSubjectsGate/
// skipCharcsGate — только своё измерение; родительский гейт не снимается
// никогда) → DELETE parents → DELETE subjects (каскад) → чанковые INSERT
// parents→subjects→charcs → multi-row upsert трёх HWM. Сбой/краш → rollback:
// старый словарь и HWM целы.
//
// Пустой (после dedup) любой вход → 0,0,0,nil без изменений (guard от пустого
// ответа раньше DELETE).
func (r *PgContentDictRepo) ReplaceAll(ctx context.Context, parents []contentdict.ParentCategoryRow, subjects []contentdict.SubjectRow, charcs []contentdict.CharacteristicRow, forceFull, skipSubjectsGate, skipCharcsGate bool) (int, int, int, error) {
	parents = dedupContentDictParents(parents)
	var err error
	subjects, err = dedupContentDictSubjects(subjects)
	if err != nil {
		return 0, 0, 0, err
	}
	charcs = dedupContentDictCharcs(charcs)
	if len(parents) == 0 || len(subjects) == 0 || len(charcs) == 0 {
		return 0, 0, 0, nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("contentdict replace_all tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Первое действие tx — единый advisory-замок всех писателей словаря.
	if _, err := tx.Exec(ctx, contentDictAdvisoryLockSQL); err != nil {
		return 0, 0, 0, fmt.Errorf("contentdict replace_all advisory lock: %w", err)
	}

	h, err := readContentDictHWM(ctx, tx)
	if err != nil {
		return 0, 0, 0, err
	}
	if !forceFull {
		if h.Parents > 0 && len(parents) < h.Parents {
			return 0, 0, 0, fmt.Errorf(
				"contentdict replace_all: HWM-гейт (в tx) родителей: %d < high-water %d — замена отклонена, данные/HWM не тронуты",
				len(parents), h.Parents)
		}
		if !skipSubjectsGate && h.Subjects > 0 && len(subjects) < h.Subjects {
			return 0, 0, 0, fmt.Errorf(
				"contentdict replace_all: HWM-гейт (в tx) предметов: %d < high-water %d — замена отклонена, данные/HWM не тронуты",
				len(subjects), h.Subjects)
		}
		if !skipCharcsGate && h.Characteristics > 0 && len(charcs) < h.Characteristics {
			return 0, 0, 0, fmt.Errorf(
				"contentdict replace_all: HWM-гейт (в tx) характеристик: %d < high-water %d — замена отклонена, данные/HWM не тронуты",
				len(charcs), h.Characteristics)
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM wb_content_parent_categories`); err != nil {
		return 0, 0, 0, fmt.Errorf("contentdict replace_all delete parents: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM wb_content_subjects`); err != nil {
		return 0, 0, 0, fmt.Errorf("contentdict replace_all delete subjects: %w", err)
	}
	if err := saveContentDictParents(ctx, tx, parents); err != nil {
		return 0, 0, 0, err
	}
	if err := saveContentDictSubjects(ctx, tx, subjects); err != nil {
		return 0, 0, 0, err
	}
	if err := saveContentDictCharcs(ctx, tx, charcs); err != nil {
		return 0, 0, 0, err
	}
	if err := upsertContentDictHWM(ctx, tx, contentdict.HighWaterMarks{
		Parents:         len(parents),
		Subjects:        len(subjects),
		Characteristics: len(charcs),
	}); err != nil {
		return 0, 0, 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, 0, 0, fmt.Errorf("contentdict replace_all commit: %w", err)
	}
	return len(parents), len(subjects), len(charcs), nil
}

// ============================================================================
// UpsertParents — upsert только выбранных категорий (частичный прогон).
// ============================================================================

// UpsertParents upsert-ит выбранные категории без DELETE; advisory-замок.
// Пустой набор → 0, nil.
func (r *PgContentDictRepo) UpsertParents(ctx context.Context, rows []contentdict.ParentCategoryRow) (int, error) {
	rows = dedupContentDictParents(rows)
	if len(rows) == 0 {
		return 0, nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("contentdict upsert_parents tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Первое действие tx — единый advisory-замок всех писателей словаря.
	if _, err := tx.Exec(ctx, contentDictAdvisoryLockSQL); err != nil {
		return 0, fmt.Errorf("contentdict upsert_parents advisory lock: %w", err)
	}

	if err := saveContentDictParents(ctx, tx, rows); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("contentdict upsert_parents commit: %w", err)
	}
	return len(rows), nil
}

// ============================================================================
// ReplaceSubjectScope — одна tx на весь выбранный scope категорий.
// ============================================================================

// ReplaceSubjectScope атомарно заменяет предметы и характеристики ВСЕХ
// выбранных категорий.
//
// Порядок: first-wins dedup (subjects по subject_id с ошибкой на конфликтующий
// parent_id; charcs по (subject_id, charc_id)) → пустой набор subjects → 0,0,nil
// до любых изменений → tx + advisory-замок → shrink-гард ДО DELETE (subjects:
// потерянные по спискам за вычетом переехавших между выбранными категориями;
// charcs: curCount > len(new)) → DELETE subjects WHERE parent_id=ANY (каскад) →
// upsert subjects → явный DELETE характеристик по полному составу newIDs
// (обязателен для переехавших ИЗВНЕ scope) → чанковый INSERT характеристик.
// Сбой → rollback всего scope (переезд A→B атомарен).
func (r *PgContentDictRepo) ReplaceSubjectScope(ctx context.Context, parentIDs []int64, subjects []contentdict.SubjectRow, charcs []contentdict.CharacteristicRow, allowShrink bool) (int, int, error) {
	parentIDs = dedupContentDictIDs(parentIDs)
	var err error
	subjects, err = dedupContentDictSubjects(subjects)
	if err != nil {
		return 0, 0, err
	}
	charcs = dedupContentDictCharcs(charcs)

	if len(parentIDs) == 0 {
		if len(subjects) > 0 {
			return 0, 0, fmt.Errorf("contentdict subject_scope: scope пуст, но переданы %d subjects — контракт области нарушен", len(subjects))
		}
		return 0, 0, nil
	}

	// Контракт области ДО DELETE: subjects — row.parent_id ∈ parentIDs;
	// charcs — row.subject_id ∈ set(subjects) (полный dedup-состав).
	parentSet := make(map[int64]bool, len(parentIDs))
	for _, id := range parentIDs {
		parentSet[id] = true
	}
	for _, row := range subjects {
		if !parentSet[row.ParentID] {
			return 0, 0, fmt.Errorf("contentdict subject_scope: subject_id %d (parent_id %d) вне области замены — контракт записи нарушен", row.SubjectID, row.ParentID)
		}
	}
	subjectSet := make(map[int64]bool, len(subjects))
	for _, row := range subjects {
		subjectSet[row.SubjectID] = true
	}
	for _, row := range charcs {
		if !subjectSet[row.SubjectID] {
			return 0, 0, fmt.Errorf("contentdict subject_scope: характеристика %d предмета %d вне области замены — контракт записи нарушен", row.CharcID, row.SubjectID)
		}
	}

	// Пустой (после dedup) набор subjects — guard до любых изменений.
	if len(subjects) == 0 {
		return 0, 0, nil
	}

	newByParent := make(map[int64]map[int64]bool, len(parentIDs))
	subjectIDs := make([]int64, 0, len(subjects))
	for _, row := range subjects {
		m, ok := newByParent[row.ParentID]
		if !ok {
			m = make(map[int64]bool)
			newByParent[row.ParentID] = m
		}
		m[row.SubjectID] = true
		subjectIDs = append(subjectIDs, row.SubjectID)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("contentdict subject_scope tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Первое действие tx — единый advisory-замок всех писателей словаря.
	if _, err := tx.Exec(ctx, contentDictAdvisoryLockSQL); err != nil {
		return 0, 0, fmt.Errorf("contentdict subject_scope advisory lock: %w", err)
	}

	// Shrink-гард subjects: читается ДО любых DELETE.
	lost, err := contentDictLostSubjects(ctx, tx, parentIDs, newByParent)
	if err != nil {
		return 0, 0, err
	}
	if !allowShrink && lost > 0 {
		return 0, 0, fmt.Errorf(
			"contentdict subject_scope: сжатие scope — %d предмет(ов) пропали бы из выбранных категорий; откажись или --allow-shrink",
			lost)
	}

	// Shrink-гард charcs: старые характеристики новых subject_ids видны до DELETE.
	var curCharcs int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM wb_content_characteristics WHERE subject_id = ANY($1::bigint[])`,
		subjectIDs).Scan(&curCharcs); err != nil {
		return 0, 0, fmt.Errorf("contentdict subject_scope: count charcs: %w", err)
	}
	if !allowShrink && curCharcs > len(charcs) {
		return 0, 0, fmt.Errorf(
			"contentdict subject_scope: сжатие характеристик — старых %d > новых %d; откажись или --allow-shrink",
			curCharcs, len(charcs))
	}

	if _, err := tx.Exec(ctx,
		`DELETE FROM wb_content_subjects WHERE parent_id = ANY($1::bigint[])`,
		parentIDs); err != nil {
		return 0, 0, fmt.Errorf("contentdict subject_scope delete subjects: %w", err)
	}
	if err := saveContentDictSubjects(ctx, tx, subjects); err != nil {
		return 0, 0, err
	}

	// Явный DELETE по полному dedup-составу: каскад шага DELETE не видит
	// stale-характеристик предмета, переехавшего В scope ИЗВНЕ. Выполняется
	// ВСЕГДА при непустом составе — в т.ч. при AllowEmptyCharcs.
	if _, err := tx.Exec(ctx,
		`DELETE FROM wb_content_characteristics WHERE subject_id = ANY($1::bigint[])`,
		subjectIDs); err != nil {
		return 0, 0, fmt.Errorf("contentdict subject_scope delete charcs: %w", err)
	}
	if len(charcs) > 0 {
		if err := saveContentDictCharcs(ctx, tx, charcs); err != nil {
			return 0, 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, 0, fmt.Errorf("contentdict subject_scope commit: %w", err)
	}
	return len(subjects), len(charcs), nil
}

// contentDictLostSubjects считает предметы, которые исчезли бы из scope и НЕ
// переехали в другую выбранную категорию (moved — по полному new-маппингу).
func contentDictLostSubjects(ctx context.Context, tx pgx.Tx, parentIDs []int64, newByParent map[int64]map[int64]bool) (int, error) {
	rows, err := tx.Query(ctx,
		`SELECT subject_id, parent_id FROM wb_content_subjects WHERE parent_id = ANY($1::bigint[])`,
		parentIDs)
	if err != nil {
		return 0, fmt.Errorf("contentdict subject_scope: read current subjects: %w", err)
	}
	defer rows.Close()

	lost := make(map[int64]bool)
	for rows.Next() {
		var subjectID, parentID int64
		if err := rows.Scan(&subjectID, &parentID); err != nil {
			return 0, fmt.Errorf("contentdict subject_scope: scan current subjects: %w", err)
		}
		if !newByParent[parentID][subjectID] {
			lost[subjectID] = true
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("contentdict subject_scope: current subjects rows: %w", err)
	}

	count := 0
	for subjectID := range lost {
		moved := false
		for _, parentID := range parentIDs {
			if newByParent[parentID][subjectID] {
				moved = true
				break
			}
		}
		if !moved {
			count++
		}
	}
	return count, nil
}

// ============================================================================
// ReplaceCharacteristicsBySubject — scoped replace характеристик предмета.
// ============================================================================

// ReplaceCharacteristicsBySubject заменяет характеристики предмета (subject_ids-
// добор): first-wins dedup по charc_id → tx + advisory-замок → EXISTS предмета
// ДО skip пустого набора (несуществующий ID — честная ошибка, а не 0,nil) →
// пустой набор → 0,nil → shrink-гард curCount > len(rows) → DELETE + чанковый
// INSERT.
func (r *PgContentDictRepo) ReplaceCharacteristicsBySubject(ctx context.Context, subjectID int64, rows []contentdict.CharacteristicRow, allowShrink bool) (int, error) {
	rows = dedupContentDictCharcs(rows)
	for _, row := range rows {
		if row.SubjectID != subjectID {
			return 0, fmt.Errorf("contentdict charcs_by_subject: характеристика %d относится к предмету %d, ожидается %d — контракт записи нарушен", row.CharcID, row.SubjectID, subjectID)
		}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("contentdict charcs_by_subject tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Первое действие tx — единый advisory-замок всех писателей словаря.
	if _, err := tx.Exec(ctx, contentDictAdvisoryLockSQL); err != nil {
		return 0, fmt.Errorf("contentdict charcs_by_subject advisory lock: %w", err)
	}

	// Существование предмета — ДО skip пустого набора, иначе guard len==0 молча
	// проглатывал бы невалидный subject_id.
	var exists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM wb_content_subjects WHERE subject_id = $1)`,
		subjectID).Scan(&exists); err != nil {
		return 0, fmt.Errorf("contentdict charcs_by_subject: exists: %w", err)
	}
	if !exists {
		return 0, fmt.Errorf("contentdict charcs_by_subject: subject_id %d отсутствует в словаре", subjectID)
	}

	// Пустой набор при существующем предмете — осознанный skip (0, nil),
	// существующие строки остаются; shrink-гард не применяется.
	if len(rows) == 0 {
		return 0, nil
	}

	var curCount int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM wb_content_characteristics WHERE subject_id = $1`,
		subjectID).Scan(&curCount); err != nil {
		return 0, fmt.Errorf("contentdict charcs_by_subject: count charcs: %w", err)
	}
	if !allowShrink && curCount > len(rows) {
		return 0, fmt.Errorf(
			"contentdict charcs_by_subject: сжатие характеристик предмета %d — старых %d > новых %d; откажись или --allow-shrink",
			subjectID, curCount, len(rows))
	}

	if _, err := tx.Exec(ctx,
		`DELETE FROM wb_content_characteristics WHERE subject_id = $1`,
		subjectID); err != nil {
		return 0, fmt.Errorf("contentdict charcs_by_subject delete: %w", err)
	}
	if err := saveContentDictCharcs(ctx, tx, rows); err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("contentdict charcs_by_subject commit: %w", err)
	}
	return len(rows), nil
}

// ============================================================================
// Чанковые INSERT (внутри tx) и upsert HWM.
// ============================================================================

// saveContentDictParents вставляет категории чанками (ON CONFLICT upsert).
func saveContentDictParents(ctx context.Context, tx pgx.Tx, rows []contentdict.ParentCategoryRow) error {
	for start := 0; start < len(rows); start += contentDictChunkSize {
		end := start + contentDictChunkSize
		if end > len(rows) {
			end = len(rows)
		}
		part := rows[start:end]
		args := make([]any, 0, len(part)*contentDictParentsCols)
		for _, row := range part {
			args = append(args, row.ParentID, row.Name, row.IsVisible)
		}
		query := BuildMultiRowInsert(contentDictParentsPrefixSQL, contentDictParentsOnConflictSQL, len(part), contentDictParentsCols)
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return fmt.Errorf("contentdict insert parents (chunk %d..%d): %w", start, end, err)
		}
	}
	return nil
}

// saveContentDictSubjects вставляет предметы чанками (ON CONFLICT upsert).
func saveContentDictSubjects(ctx context.Context, tx pgx.Tx, rows []contentdict.SubjectRow) error {
	for start := 0; start < len(rows); start += contentDictChunkSize {
		end := start + contentDictChunkSize
		if end > len(rows) {
			end = len(rows)
		}
		part := rows[start:end]
		args := make([]any, 0, len(part)*contentDictSubjectsCols)
		for _, row := range part {
			args = append(args, row.SubjectID, row.ParentID, row.SubjectName, row.ParentName)
		}
		query := BuildMultiRowInsert(contentDictSubjectsPrefixSQL, contentDictSubjectsOnConflictSQL, len(part), contentDictSubjectsCols)
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return fmt.Errorf("contentdict insert subjects (chunk %d..%d): %w", start, end, err)
		}
	}
	return nil
}

// saveContentDictCharcs вставляет характеристики чанками.
func saveContentDictCharcs(ctx context.Context, tx pgx.Tx, rows []contentdict.CharacteristicRow) error {
	for start := 0; start < len(rows); start += contentDictChunkSize {
		end := start + contentDictChunkSize
		if end > len(rows) {
			end = len(rows)
		}
		part := rows[start:end]
		args := make([]any, 0, len(part)*contentDictCharacteristicsCols)
		for _, row := range part {
			args = append(args,
				row.SubjectID, row.CharcID, row.Name, row.Required, row.UnitName,
				row.MaxCount, row.Popular, row.CharcType, row.HasFilter,
				row.IsVariable, row.ExistNamedField,
			)
		}
		query := BuildMultiRowInsert(contentDictCharacteristicsPrefixSQL, contentDictCharacteristicsOnConflictSQL, len(part), contentDictCharacteristicsCols)
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return fmt.Errorf("contentdict insert charcs (chunk %d..%d): %w", start, end, err)
		}
	}
	return nil
}

// upsertContentDictHWM пишет три HWM одним multi-row upsert в ТОЙ ЖЕ tx.
func upsertContentDictHWM(ctx context.Context, tx pgx.Tx, h contentdict.HighWaterMarks) error {
	args := []any{
		contentDictHWMParentsKey, int64(h.Parents),
		contentDictHWMSubjectsKey, int64(h.Subjects),
		contentDictHWMCharcsKey, int64(h.Characteristics),
	}
	query := BuildMultiRowInsert(contentDictMetaPrefixSQL, contentDictMetaOnConflictSQL, 3, contentDictMetaCols)
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("contentdict upsert hwm: %w", err)
	}
	return nil
}

// ============================================================================
// Dedup — вторая линия защиты (первая — Downloader).
// ============================================================================

// dedupContentDictIDs — first-wins по int64.
func dedupContentDictIDs(in []int64) []int64 {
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

// dedupContentDictParents — first-wins по parent_id.
func dedupContentDictParents(in []contentdict.ParentCategoryRow) []contentdict.ParentCategoryRow {
	seen := make(map[int64]bool, len(in))
	out := make([]contentdict.ParentCategoryRow, 0, len(in))
	for _, row := range in {
		if seen[row.ParentID] {
			continue
		}
		seen[row.ParentID] = true
		out = append(out, row)
	}
	return out
}

// dedupContentDictSubjects — first-wins по subject_id; конфликтующий дубль
// (subject_id с разными parent_id) — ошибка (аномалия API).
func dedupContentDictSubjects(in []contentdict.SubjectRow) ([]contentdict.SubjectRow, error) {
	idx := make(map[int64]int, len(in))
	out := make([]contentdict.SubjectRow, 0, len(in))
	for _, row := range in {
		if i, ok := idx[row.SubjectID]; ok {
			if out[i].ParentID != row.ParentID {
				return nil, fmt.Errorf(
					"contentdict: subject_id %d пришёл с разными parent_id (%d и %d) — аномалия API, записей нет",
					row.SubjectID, out[i].ParentID, row.ParentID)
			}
			continue
		}
		idx[row.SubjectID] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupContentDictCharcs — first-wins по (subject_id, charc_id).
func dedupContentDictCharcs(in []contentdict.CharacteristicRow) []contentdict.CharacteristicRow {
	type key struct {
		subjectID int64
		charcID   int64
	}
	seen := make(map[key]bool, len(in))
	out := make([]contentdict.CharacteristicRow, 0, len(in))
	for _, row := range in {
		k := key{subjectID: row.SubjectID, charcID: row.CharcID}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, row)
	}
	return out
}
