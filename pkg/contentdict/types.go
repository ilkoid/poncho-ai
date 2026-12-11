// Package contentdict — v2-загрузчик справочника WB Content API (PG-only).
//
// Три зерна (родительские категории → предметы → характеристики предметов)
// из ручек Content API: GET /content/v2/object/parent/all,
// GET /content/v2/object/all (offset/limit), GET /content/v2/object/charcs/{subjectId}.
// Значения характеристик конкретных карточек не нужны — это словарь структуры.
//
// Семантика снапшота (план r10):
//   - полный прогон — замена только через HWM по трём измерениям, одной
//     транзакцией «данные + HWM», гейты повторяются ВНУТРИ tx под advisory-замком;
//   - частичный прогон (parent_ids/subject_ids) — без глобальных удалений,
//     scoped shrink-гард против тихого сжатия короткой страницей;
//   - домен зависит только от интерфейсов Source/Writer, не от storage-пакетов.
package contentdict

import (
	"context"
)

// Source — источник справочника. Реализуется WBSource (реальный API) и
// MockSource (--mock).
type Source interface {
	// ParentCategories отдаёт все родительские категории одним запросом.
	ParentCategories(ctx context.Context) ([]ParentCategoryRow, error)

	// Subjects отдаёт все предметы категории (пагинация offset/limit внутри).
	Subjects(ctx context.Context, parentID int64) ([]SubjectRow, error)

	// Characteristics отдаёт характеристики предмета.
	Characteristics(ctx context.Context, subjectID int64) ([]CharacteristicRow, error)
}

// ParentCategoryRow — строка родительской категории (PG BIGINT → int64).
type ParentCategoryRow struct {
	ParentID  int64
	Name      string
	IsVisible bool
}

// SubjectRow — строка предмета.
type SubjectRow struct {
	SubjectID   int64
	ParentID    int64
	SubjectName string
	ParentName  string
}

// CharacteristicRow — строка характеристики предмета.
type CharacteristicRow struct {
	SubjectID       int64
	CharcID         int64
	Name            string
	Required        bool
	UnitName        string
	MaxCount        int
	CharcType       int
	Popular         bool
	HasFilter       bool
	IsVariable      bool
	ExistNamedField bool
}

// HighWaterMarks — персистентные high-water mark'и последнего полного снимка
// (три измерения; ключи таблицы wb_content_meta).
type HighWaterMarks struct {
	Parents         int
	Subjects        int
	Characteristics int
}

// Writer — персистентность словаря (5 методов, ровно то, что зовёт Run).
//
// Все четыре писателя берут ОДИН advisory xact-замок (общая константа) первым
// statement'ом транзакции — сериализация любых записей словаря против гонки
// full↔partial и двух baseline-прогонов.
type Writer interface {
	// HighWaterMarks читает три ключа wb_content_meta. Контракт «нули/ошибка»:
	// таблицы нет или она пуста → нули, nil; неполный набор ключей в непустой
	// таблице → ошибка (corrupt meta). Замок не берёт — это чтение.
	HighWaterMarks(ctx context.Context) (HighWaterMarks, error)

	// ReplaceAll — полная замена словаря + апдейт трёх HWM ОДНОЙ транзакцией.
	// В начале tx pg_advisory_xact_lock + повторная проверка трёх гейтов по
	// свежим значениям (forceFull снимает все, skipSubjectsGate/skipCharcsGate
	// снимают только свои измерения; родительский гейт не снимается никогда).
	// Пустые входы → 0,0,0,nil без изменений.
	ReplaceAll(ctx context.Context, parents []ParentCategoryRow, subjects []SubjectRow, charcs []CharacteristicRow, forceFull, skipSubjectsGate, skipCharcsGate bool) (nParents, nSubjects, nCharcs int, err error)

	// UpsertParents upsert-ит ТОЛЬКО выбранные категории (частичный прогон,
	// без DELETE). Advisory-замок.
	UpsertParents(ctx context.Context, rows []ParentCategoryRow) (int, error)

	// ReplaceSubjectScope — атомарный scoped replace предметов и характеристик
	// ВСЕХ выбранных категорий в ОДНОЙ транзакции: advisory-замок → first-wins
	// dedup → shrink-гард ДО DELETE (subjects по спискам с вычетом переехавших,
	// charcs по count) → DELETE subjects WHERE parent_id=ANY → upsert subjects →
	// явный DELETE характеристик по dedup-составу → INSERT характеристик.
	// Пустой набор subjects → 0,0,nil.
	ReplaceSubjectScope(ctx context.Context, parentIDs []int64, subjects []SubjectRow, charcs []CharacteristicRow, allowShrink bool) (nSubjects, nCharcs int, err error)

	// ReplaceCharacteristicsBySubject — scoped replace характеристик предмета
	// (subject_ids-добор), одна tx, advisory-замок; first-wins dedup по
	// charc_id; существование предмета проверяется ДО skip пустого набора.
	ReplaceCharacteristicsBySubject(ctx context.Context, subjectID int64, rows []CharacteristicRow, allowShrink bool) (int, error)
}

// DownloadOptions — параметры прогона.
type DownloadOptions struct {
	// ParentIDs — категории частичного прогона (пусто = полный, если пуст и
	// SubjectIDs). Несовместим с непустым SubjectIDs.
	ParentIDs []int64

	// SubjectIDs — добор характеристик предметов (частичный прогон).
	SubjectIDs []int64

	// ForceFull — ре-бейзлайн всех трёх HWM: пропускает ТОЛЬКО HWM-гейты,
	// требует пустых фильтров (валидируется CLI и Run).
	ForceFull bool

	// AllowShrink — разрешить сжатие scope частичного прогона.
	AllowShrink bool

	// AllowEmptyCharcs — принять пустой ответ характеристик предмета
	// (ретрай 3 уже сделан): лог + счётчик; в полном прогоне снимает гейт charcs.
	AllowEmptyCharcs bool

	// AllowEmptySubjects — принять пустой список предметов категории:
	// лог + счётчик; в полном прогоне снимает ОБА гейта (subjects и charcs —
	// характеристики пустых subjects не скачаны); в частичном — категория
	// исключается из scope ReplaceSubjectScope.
	AllowEmptySubjects bool

	// OnProgress — колбэк статусов (nil = только dllog-предупреждения).
	OnProgress func(format string, args ...any)
}

// Режимы прогона (DownloadResult.Mode).
const (
	ModeFull    = "full"
	ModePartial = "partial"
)

// emptyAnswerRetries — всего попыток на пустой ответ (не только повторов).
const emptyAnswerRetries = 3

// DownloadResult — итог прогона.
type DownloadResult struct {
	Mode string

	ParentsTotal    int
	ParentsWritten  int
	SubjectsWritten int
	CharcsWritten   int

	EmptyCharcsSubjects  int
	EmptySubjectsParents int

	// SkipSubjectsGate/SkipCharcsGate — фактически переданный в ReplaceAll
	// per-dimension skip (только при реально сработавшем allow-флаге).
	SkipSubjectsGate bool
	SkipCharcsGate   bool

	HighWater HighWaterMarks

	BaselineSet        bool
	StoppedOnHighWater bool

	Errors      int
	ErrMessages []string
}

// addErr фиксирует ошибку прогона (без остановки — решение принимает вызывающий).
func (r *DownloadResult) addErr(msg string) {
	r.Errors++
	if len(r.ErrMessages) < 20 {
		r.ErrMessages = append(r.ErrMessages, msg)
	}
}
