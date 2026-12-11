package contentdirs

import (
	"context"
	"fmt"

	"github.com/ilkoid/poncho-ai/pkg/dllog"
)

// Downloader исполняет прогон справочников WB Content API.
type Downloader struct {
	source Source
	writer Writer
	lister SubjectLister
	opts   Options
}

// NewDownloader создаёт загрузчик. lister может быть nil, если список
// предметов передаётся статически через Options.SubjectIDs.
func NewDownloader(source Source, writer Writer, lister SubjectLister, opts Options) (*Downloader, error) {
	if source == nil {
		return nil, fmt.Errorf("contentdirs: nil source")
	}
	if writer == nil {
		return nil, fmt.Errorf("contentdirs: nil writer")
	}
	return &Downloader{source: source, writer: writer, lister: lister, opts: opts}, nil
}

// progress отправляет статус в OnProgress (если задан).
func (d *Downloader) progress(format string, args ...any) {
	if d.opts.OnProgress != nil {
		d.opts.OnProgress(format, args...)
	}
}

// Run выбирает справочники (--only), собирает данные, проходит гейты G1–G6 и
// пишет таблицы. Ни один Writer-метод не вызывается, пока не собраны все
// данные: ошибка/пустота глобального справочника или конфликт dedup оставляют
// старые строки целыми.
func (d *Downloader) Run(ctx context.Context) (*Result, error) {
	res := &Result{}

	only, err := ParseOnly(d.opts.Only)
	if err != nil {
		return res, err // G5: до любых API-вызовов
	}
	res.Only = only

	subjectIDs, err := d.resolveSubjectIDs(ctx, only)
	if err != nil {
		return res, err
	}
	res.Subjects = len(subjectIDs)

	globals, err := d.fetchGlobals(ctx, only)
	if err != nil {
		return res, err // G1 / транспортные ошибки: записей нет
	}

	subjects, err := d.fetchSubjects(ctx, only, subjectIDs, res)
	if err != nil {
		return res, err // конфликт dedup (G6): записей нет
	}

	if err := d.write(ctx, only, globals, subjects); err != nil {
		return res, err
	}

	counts, err := d.writer.Counts(ctx)
	if err != nil {
		return res, fmt.Errorf("contentdirs: counts: %w", err)
	}
	res.Counts = counts

	if res.Errors > 0 {
		return res, fmt.Errorf("contentdirs: прогон завершён с ошибками (%d), данные успешных предметов записаны", res.Errors)
	}
	return res, nil
}

// resolveSubjectIDs определяет список предметов для subject-ручек:
// статический Options.SubjectIDs имеет приоритет; пусто → SubjectLister.
func (d *Downloader) resolveSubjectIDs(ctx context.Context, only []string) ([]int64, error) {
	if !HasSubjectRepositories(only) {
		return nil, nil
	}

	ids := dedupInt64(d.opts.SubjectIDs)
	if len(ids) == 0 {
		if d.lister == nil {
			return nil, fmt.Errorf("contentdirs: subject-ручки выбраны, но список предметов пуст (--subject-id или wb_content_subjects)")
		}
		got, err := d.lister.SubjectIDs(ctx)
		if err != nil {
			return nil, fmt.Errorf("contentdirs: список предметов: %w", err)
		}
		ids = dedupInt64(got)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("contentdirs: список предметов пуст — сначала запустите download-wb-content-dict-v2 или задайте --subject-id")
	}
	return ids, nil
}

// ============================================================================
// Глобальные справочники: сбор всех ДО первой записи (G1).
// ============================================================================

// globalData — собранные (post-dedup) строки глобальных справочников.
type globalData struct {
	colors    []Color
	kinds     []string
	countries []Country
	seasons   []string
	vats      []string
	tnved     []TNVEDCode
	okpd      []OKPDCode
}

func (d *Downloader) fetchGlobals(ctx context.Context, only []string) (*globalData, error) {
	g := &globalData{}
	var err error

	if Selected(only, RepoColors) {
		var rows []Color
		rows, err = fetchGlobalRows(d, "colors", func() ([]Color, error) { return d.source.Colors(ctx) })
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("contentdirs: пустой ответ colors — прогон без записей (старые строки целы)")
		}
		if g.colors, err = dedupColors(rows); err != nil {
			return nil, err
		}
	}

	if Selected(only, RepoKinds) {
		var rows []string
		rows, err = fetchGlobalRows(d, "kinds", func() ([]string, error) { return d.source.Kinds(ctx) })
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("contentdirs: пустой ответ kinds — прогон без записей (старые строки целы)")
		}
		g.kinds = dedupStrings(rows)
	}

	if Selected(only, RepoCountries) {
		var rows []Country
		rows, err = fetchGlobalRows(d, "countries", func() ([]Country, error) { return d.source.Countries(ctx) })
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("contentdirs: пустой ответ countries — прогон без записей (старые строки целы)")
		}
		if g.countries, err = dedupCountries(rows); err != nil {
			return nil, err
		}
	}

	if Selected(only, RepoSeasons) {
		var rows []string
		rows, err = fetchGlobalRows(d, "seasons", func() ([]string, error) { return d.source.Seasons(ctx) })
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("contentdirs: пустой ответ seasons — прогон без записей (старые строки целы)")
		}
		g.seasons = dedupStrings(rows)
	}

	if Selected(only, RepoVats) {
		var rows []string
		rows, err = fetchGlobalRows(d, "vat", func() ([]string, error) { return d.source.Vats(ctx) })
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("contentdirs: пустой ответ vat — прогон без записей (старые строки целы)")
		}
		g.vats = dedupStrings(rows)
	}

	if Selected(only, RepoTNVEDAll) {
		var rows []TNVEDCode
		rows, err = fetchGlobalRows(d, "tnved_all", func() ([]TNVEDCode, error) { return d.source.TNVEDAll(ctx) })
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("contentdirs: пустой ответ tnved_all — прогон без записей (старые строки целы)")
		}
		if g.tnved, err = dedupTNVEDCodes(rows); err != nil {
			return nil, err
		}
	}

	if Selected(only, RepoOKPDAll) {
		var rows []OKPDCode
		rows, err = fetchGlobalRows(d, "okpd_all", func() ([]OKPDCode, error) { return d.source.OKPDAll(ctx) })
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("contentdirs: пустой ответ okpd_all — прогон без записей (старые строки целы)")
		}
		if g.okpd, err = dedupOKPDCodes(rows); err != nil {
			return nil, err
		}
	}

	return g, nil
}

// ============================================================================
// Subject-справочники: G2 (пустой ответ — легитимен), G3 (все пусты — ошибка
// без записи), G4 (упавшие предметы не затираются, ошибка наружу).
// ============================================================================

// subjectRepoData — собранные subject-привязки и scope успешных предметов.
type subjectRepoData struct {
	tnvedScope []int64
	tnvedRows  []SubjectTNVED
	tnvedWrite bool

	okpdScope []int64
	okpdRows  []SubjectOKPD
	okpdWrite bool
}

func (d *Downloader) fetchSubjects(ctx context.Context, only []string, ids []int64, res *Result) (*subjectRepoData, error) {
	data := &subjectRepoData{}

	if Selected(only, RepoTNVEDSubjects) {
		data.tnvedWrite = true
		scope := make([]int64, 0, len(ids))
		rows := make([]SubjectTNVED, 0, len(ids))
		for _, id := range ids {
			subjectID := id
			got, err := fetchSubjectRows(d, fmt.Sprintf("tnved предмета %d", subjectID),
				func() ([]SubjectTNVED, error) { return d.source.SubjectTNVED(ctx, subjectID) })
			if err != nil {
				res.addErr(fmt.Sprintf("tnved предмета %d: %v", subjectID, err))
				res.SubjectFailures = append(res.SubjectFailures, subjectID)
				continue
			}
			scope = append(scope, subjectID)
			rows = append(rows, got...)
		}

		var err error
		if data.tnvedRows, err = dedupSubjectTNVED(rows); err != nil {
			return nil, err // G6: конфликт is_kiz — записей нет
		}
		data.tnvedScope = scope
		switch {
		case len(scope) == 0:
			data.tnvedWrite = false
			res.addErr("tnved_subjects: все предметы упали после 3 попыток — замена не выполнена, старые строки целы")
		case len(data.tnvedRows) == 0:
			// G3: все УСПЕШНЫЕ ответы пусты — fail-closed: таблица не трогается.
			// Если часть предметов упала, их (и успешные-пустые) строки НЕ
			// затираются: лучше устаревшие данные, чем потеря при аномалии API.
			data.tnvedWrite = false
			res.addErr("tnved_subjects: все ответы пусты (G3) — замена не выполнена, старые строки целы")
			dllog.Log("warning: tnved_subjects: все %d ответов пусты — старые строки не тронуты", len(scope))
		}
	}

	if Selected(only, RepoOKPDSubjects) {
		data.okpdWrite = true
		scope := make([]int64, 0, len(ids))
		rows := make([]SubjectOKPD, 0, len(ids))
		for _, id := range ids {
			subjectID := id
			got, err := fetchSubjectRows(d, fmt.Sprintf("okpd предмета %d", subjectID),
				func() ([]SubjectOKPD, error) { return d.source.SubjectOKPD(ctx, subjectID) })
			if err != nil {
				res.addErr(fmt.Sprintf("okpd предмета %d: %v", subjectID, err))
				res.SubjectFailures = append(res.SubjectFailures, subjectID)
				continue
			}
			scope = append(scope, subjectID)
			rows = append(rows, got...)
		}

		var err error
		if data.okpdRows, err = dedupSubjectOKPD(rows); err != nil {
			return nil, err // G6: конфликт значения
		}
		data.okpdScope = scope
		switch {
		case len(scope) == 0:
			data.okpdWrite = false
			res.addErr("okpd_subjects: все предметы упали после 3 попыток — замена не выполнена, старые строки целы")
		case len(data.okpdRows) == 0:
			// G3: все УСПЕШНЫЕ ответы пусты — fail-closed: таблица не трогается.
			data.okpdWrite = false
			res.addErr("okpd_subjects: все ответы пусты (G3) — замена не выполнена, старые строки целы")
			dllog.Log("warning: okpd_subjects: все %d ответов пусты — старые строки не тронуты", len(scope))
		}
	}

	return data, nil
}

// ============================================================================
// Запись: только после полного сбора данных.
// ============================================================================

func (d *Downloader) write(ctx context.Context, only []string, g *globalData, s *subjectRepoData) error {
	if Selected(only, RepoColors) {
		n, err := d.writer.ReplaceColors(ctx, g.colors)
		if err != nil {
			return fmt.Errorf("contentdirs: запись colors: %w", err)
		}
		d.progress("colors: записано %d", n)
	}
	if Selected(only, RepoKinds) {
		n, err := d.writer.ReplaceKinds(ctx, g.kinds)
		if err != nil {
			return fmt.Errorf("contentdirs: запись kinds: %w", err)
		}
		d.progress("kinds: записано %d", n)
	}
	if Selected(only, RepoCountries) {
		n, err := d.writer.ReplaceCountries(ctx, g.countries)
		if err != nil {
			return fmt.Errorf("contentdirs: запись countries: %w", err)
		}
		d.progress("countries: записано %d", n)
	}
	if Selected(only, RepoSeasons) {
		n, err := d.writer.ReplaceSeasons(ctx, g.seasons)
		if err != nil {
			return fmt.Errorf("contentdirs: запись seasons: %w", err)
		}
		d.progress("seasons: записано %d", n)
	}
	if Selected(only, RepoVats) {
		n, err := d.writer.ReplaceVats(ctx, g.vats)
		if err != nil {
			return fmt.Errorf("contentdirs: запись vat: %w", err)
		}
		d.progress("vat: записано %d", n)
	}
	if Selected(only, RepoTNVEDAll) {
		n, err := d.writer.ReplaceTNVED(ctx, g.tnved)
		if err != nil {
			return fmt.Errorf("contentdirs: запись tnved_all: %w", err)
		}
		d.progress("tnved_all: записано %d", n)
	}
	if Selected(only, RepoOKPDAll) {
		n, err := d.writer.ReplaceOKPD(ctx, g.okpd)
		if err != nil {
			return fmt.Errorf("contentdirs: запись okpd_all: %w", err)
		}
		d.progress("okpd_all: записано %d", n)
	}

	if s.tnvedWrite {
		n, err := d.writer.ReplaceSubjectTNVED(ctx, s.tnvedScope, s.tnvedRows)
		if err != nil {
			return fmt.Errorf("contentdirs: запись tnved_subjects: %w", err)
		}
		d.progress("tnved_subjects: предметов %d, кодов %d", len(s.tnvedScope), n)
	}
	if s.okpdWrite {
		n, err := d.writer.ReplaceSubjectOKPD(ctx, s.okpdScope, s.okpdRows)
		if err != nil {
			return fmt.Errorf("contentdirs: запись okpd_subjects: %w", err)
		}
		d.progress("okpd_subjects: предметов %d, кодов %d", len(s.okpdScope), n)
	}

	return nil
}

// ============================================================================
// Выборка с ретраем: глобальные — ошибка и пустота (3 попытки всего);
// subject — только ошибки (пустой ответ по G2 легитимен сразу).
// ============================================================================

func fetchGlobalRows[T any](d *Downloader, label string, f func() ([]T, error)) ([]T, error) {
	var lastErr error
	for attempt := 1; attempt <= emptyAnswerRetries; attempt++ {
		rows, err := f()
		if err != nil {
			lastErr = err
			if attempt < emptyAnswerRetries {
				d.progress("%s: ошибка (попытка %d/%d): %v", label, attempt, emptyAnswerRetries, err)
				continue
			}
			return nil, fmt.Errorf("contentdirs: %s после %d попыток: %w", label, emptyAnswerRetries, lastErr)
		}
		if len(rows) > 0 {
			return rows, nil
		}
		if attempt < emptyAnswerRetries {
			d.progress("%s: пустой ответ (попытка %d/%d)", label, attempt, emptyAnswerRetries)
		}
	}
	return nil, nil
}

func fetchSubjectRows[T any](d *Downloader, label string, f func() ([]T, error)) ([]T, error) {
	var lastErr error
	for attempt := 1; attempt <= emptyAnswerRetries; attempt++ {
		rows, err := f()
		if err != nil {
			lastErr = err
			if attempt < emptyAnswerRetries {
				d.progress("%s: ошибка (попытка %d/%d): %v", label, attempt, emptyAnswerRetries, err)
				continue
			}
			return nil, fmt.Errorf("%s после %d попыток: %w", label, emptyAnswerRetries, lastErr)
		}
		return rows, nil
	}
	return nil, lastErr
}

// ============================================================================
// Dedup first-wins + конфликт значения → ошибка (G6). Вторая линия защиты —
// репозиторий.
// ============================================================================

// dedupInt64 снимает дубли с сохранением первого вхождения.
func dedupInt64(in []int64) []int64 {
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

// dedupStrings — first-wins по значению (дубликат строки всегда тот же ключ).
func dedupStrings(in []string) []string {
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

// dedupColors — first-wins по name; конфликт parent_name — ошибка.
func dedupColors(in []Color) ([]Color, error) {
	idx := make(map[string]int, len(in))
	out := make([]Color, 0, len(in))
	for _, row := range in {
		if i, ok := idx[row.Name]; ok {
			if out[i].ParentName != row.ParentName {
				return nil, fmt.Errorf("contentdirs: цвет %q пришёл с разными parent_name (%q и %q) — аномалия API, записей нет",
					row.Name, out[i].ParentName, row.ParentName)
			}
			continue
		}
		idx[row.Name] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupCountries — first-wins по country_id; конфликт name/full_name — ошибка.
func dedupCountries(in []Country) ([]Country, error) {
	idx := make(map[int64]int, len(in))
	out := make([]Country, 0, len(in))
	for _, row := range in {
		if i, ok := idx[row.ID]; ok {
			if out[i].Name != row.Name || out[i].FullName != row.FullName {
				return nil, fmt.Errorf("contentdirs: страна id=%d пришла с разными значениями (%q/%q и %q/%q) — аномалия API, записей нет",
					row.ID, out[i].Name, out[i].FullName, row.Name, row.FullName)
			}
			continue
		}
		idx[row.ID] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupTNVEDCodes — first-wins по коду; конфликт description — ошибка.
func dedupTNVEDCodes(in []TNVEDCode) ([]TNVEDCode, error) {
	idx := make(map[string]int, len(in))
	out := make([]TNVEDCode, 0, len(in))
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

// dedupOKPDCodes — first-wins по коду; конфликт description — ошибка.
func dedupOKPDCodes(in []OKPDCode) ([]OKPDCode, error) {
	idx := make(map[string]int, len(in))
	out := make([]OKPDCode, 0, len(in))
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

// dedupSubjectTNVED — first-wins по (subject_id, tnved); конфликт is_kiz — ошибка.
func dedupSubjectTNVED(in []SubjectTNVED) ([]SubjectTNVED, error) {
	type key struct {
		subjectID int64
		code      string
	}
	idx := make(map[key]int, len(in))
	out := make([]SubjectTNVED, 0, len(in))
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

// dedupSubjectOKPD — first-wins по (subject_id, okpd2).
func dedupSubjectOKPD(in []SubjectOKPD) ([]SubjectOKPD, error) {
	type key struct {
		subjectID int64
		code      string
	}
	seen := make(map[key]bool, len(in))
	out := make([]SubjectOKPD, 0, len(in))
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
