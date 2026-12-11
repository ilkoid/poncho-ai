// Package contentdirs — v2-загрузчик справочников значений WB Content API.
//
// Девять справочников категории «Контент»:
//   - глобальные (полная замена): colors, kinds, countries, seasons, vat,
//     tnved_all, okpd_all;
//   - subject-привязки (scoped replace): tnved по предмету (с isKiz) и okpd
//     по предмету.
//
// Семантика снапшота (план r1):
//   - глобальный справочник: пустой ответ — ошибка, старые строки целы (G1);
//   - subject-ответ: 0 кодов легитимен — предмет в scope, старые строки
//     удаляются (G2); все пустые — ошибка без записи (G3);
//   - ошибки отдельных предметов: успешные пишутся, scope = только успешные,
//     упавшие не затираются, наружу error (G4);
//   - невалидное имя в --only — ошибка до API-вызовов (G5);
//   - dedup first-wins, конфликт значения — ошибка (G6).
//
// Домен зависит только от интерфейсов Source/Writer/SubjectLister, не от
// storage-пакетов.
package contentdirs

import (
	"context"
	"fmt"
	"strings"
)

// Имена справочников для --only (порядок — канонический порядок загрузки).
const (
	RepoColors        = "colors"
	RepoKinds         = "kinds"
	RepoCountries     = "countries"
	RepoSeasons       = "seasons"
	RepoVats          = "vat"
	RepoTNVEDAll      = "tnved_all"
	RepoOKPDAll       = "okpd_all"
	RepoTNVEDSubjects = "tnved_subjects"
	RepoOKPDSubjects  = "okpd_subjects"
)

// AllRepositories — все девять справочников в каноническом порядке.
var AllRepositories = []string{
	RepoColors,
	RepoKinds,
	RepoCountries,
	RepoSeasons,
	RepoVats,
	RepoTNVEDAll,
	RepoOKPDAll,
	RepoTNVEDSubjects,
	RepoOKPDSubjects,
}

var repositorySet = func() map[string]bool {
	m := make(map[string]bool, len(AllRepositories))
	for _, name := range AllRepositories {
		m[name] = true
	}
	return m
}()

// ParseOnly валидирует и нормализует список справочников прогона.
// Пустой вход — все девять. Пустой элемент или неизвестное имя — ошибка до
// любых вызовов Source/Writer (гейт G5).
func ParseOnly(only []string) ([]string, error) {
	if len(only) == 0 {
		return append([]string(nil), AllRepositories...), nil
	}
	seen := make(map[string]bool, len(only))
	out := make([]string, 0, len(only))
	for _, raw := range only {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, fmt.Errorf("contentdirs: пустое имя справочника в --only (допустимо: %s)", strings.Join(AllRepositories, ", "))
		}
		if !repositorySet[name] {
			return nil, fmt.Errorf("contentdirs: неизвестный справочник %q в --only (допустимо: %s)", name, strings.Join(AllRepositories, ", "))
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

// Selected сообщает, входит ли справочник в нормализованный набор.
func Selected(only []string, name string) bool {
	for _, v := range only {
		if v == name {
			return true
		}
	}
	return false
}

// HasSubjectRepositories сообщает, выбран ли хотя бы один subject-справочник.
func HasSubjectRepositories(only []string) bool {
	return Selected(only, RepoTNVEDSubjects) || Selected(only, RepoOKPDSubjects)
}

// Color — строка справочника цветов (ключ name).
type Color struct {
	Name       string
	ParentName string
}

// Country — строка справочника стран (ключ country_id).
type Country struct {
	ID       int64
	Name     string
	FullName string
}

// TNVEDCode — строка полного справочника ТН ВЭД (ключ tnved). Код — TEXT,
// хранится байт-в-байт: часть кодов имеет ведущий ноль ('0101210000'), часть —
// нет ('4015900000'); длина/формат не нормализуются.
type TNVEDCode struct {
	Code        string
	Description string
}

// OKPDCode — строка полного справочника ОКПД2 (ключ okpd2). Код — TEXT,
// хранится байт-в-байт: 8 или 12 символов с точками ('01.11.11',
// '01.11.11.110'), нормализации нет.
type OKPDCode struct {
	Code        string
	Description string
}

// SubjectTNVED — привязка «предмет → код ТН ВЭД» (isKiz есть только в
// subject-ручке, в tnved/all его нет).
type SubjectTNVED struct {
	SubjectID int64
	Code      string
	IsKiz     bool
}

// SubjectOKPD — привязка «предмет → код ОКПД2».
type SubjectOKPD struct {
	SubjectID int64
	Code      string
}

// Counts — фактические totals таблиц после прогона.
type Counts struct {
	Colors    int64
	Kinds     int64
	Countries int64
	Seasons   int64
	Vats      int64
	TNVED     int64
	OKPD      int64

	SubjectTNVED int64
	SubjectOKPD  int64

	SubjectTNVEDSubjects int64
	SubjectOKPDSubjects  int64
}

// Options — параметры прогона.
type Options struct {
	// Only — справочники прогона (имена из AllRepositories; пусто = все).
	Only []string

	// SubjectIDs — статический список предметов для subject-ручек. Пусто →
	// Downloader берёт список у SubjectLister.
	SubjectIDs []int64

	// OnProgress — колбэк статусов (nil = только dllog-предупреждения).
	OnProgress func(format string, args ...any)
}

// Result — итог прогона.
type Result struct {
	// Only — фактически обработанные справочники (после ParseOnly).
	Only []string

	// Subjects — число предметов, по которым шли subject-ручки.
	Subjects int

	// SubjectFailures — предметы, ответы которых не удались после 3 попыток
	// (их старые строки не тронуты).
	SubjectFailures []int64

	// Counts — totals таблиц после записи.
	Counts Counts

	Errors      int
	ErrMessages []string
}

// addErr фиксирует ошибку прогона (без остановки — решение принимает вызывающий).
func (r *Result) addErr(msg string) {
	r.Errors++
	if len(r.ErrMessages) < 50 {
		r.ErrMessages = append(r.ErrMessages, msg)
	}
}

// Source — источник справочников. Реализуется WBSource (реальный API) и
// MockSource (--mock и тесты).
type Source interface {
	Colors(ctx context.Context) ([]Color, error)
	Kinds(ctx context.Context) ([]string, error)
	Countries(ctx context.Context) ([]Country, error)
	Seasons(ctx context.Context) ([]string, error)
	Vats(ctx context.Context) ([]string, error)
	TNVEDAll(ctx context.Context) ([]TNVEDCode, error)
	OKPDAll(ctx context.Context) ([]OKPDCode, error)
	SubjectTNVED(ctx context.Context, subjectID int64) ([]SubjectTNVED, error)
	SubjectOKPD(ctx context.Context, subjectID int64) ([]SubjectOKPD, error)
}

// SubjectLister — источник списка предметов для subject-ручек. PG-реализация
// читает wb_content_subjects (создаётся download-wb-content-dict-v2).
type SubjectLister interface {
	SubjectIDs(ctx context.Context) ([]int64, error)
}

// Writer — персистентность справочников (9 замен + Counts).
//
// Каждый Replace глобального справочника — полная замена таблицы в одной tx;
// ReplaceSubjectTNVED/ReplaceSubjectOKPD — scoped replace: DELETE WHERE
// subject_id = ANY(scope) + INSERT в одной tx. Пустой глобальный набор —
// ошибка (старые строки целы).
type Writer interface {
	ReplaceColors(ctx context.Context, rows []Color) (int, error)
	ReplaceKinds(ctx context.Context, rows []string) (int, error)
	ReplaceCountries(ctx context.Context, rows []Country) (int, error)
	ReplaceSeasons(ctx context.Context, rows []string) (int, error)
	ReplaceVats(ctx context.Context, rows []string) (int, error)
	ReplaceTNVED(ctx context.Context, rows []TNVEDCode) (int, error)
	ReplaceOKPD(ctx context.Context, rows []OKPDCode) (int, error)
	ReplaceSubjectTNVED(ctx context.Context, scope []int64, rows []SubjectTNVED) (int, error)
	ReplaceSubjectOKPD(ctx context.Context, scope []int64, rows []SubjectOKPD) (int, error)
	Counts(ctx context.Context) (Counts, error)
}

// emptyAnswerRetries — всего попыток на пустой/ошибочный ответ (не только
// повторов): 3 попытки, как в contentdict.
const emptyAnswerRetries = 3
