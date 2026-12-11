package contentdict

import (
	"context"
	"fmt"

	"github.com/ilkoid/poncho-ai/pkg/dllog"
)

// Downloader исполняет прогон справочника Content API.
type Downloader struct {
	source Source
	writer Writer
	opts   DownloadOptions
}

// NewDownloader создаёт загрузчик.
func NewDownloader(source Source, writer Writer, opts DownloadOptions) (*Downloader, error) {
	if source == nil {
		return nil, fmt.Errorf("contentdict: nil source")
	}
	if writer == nil {
		return nil, fmt.Errorf("contentdict: nil writer")
	}
	return &Downloader{source: source, writer: writer, opts: opts}, nil
}

// progress отправляет статус в OnProgress (если задан).
func (d *Downloader) progress(format string, args ...any) {
	if d.opts.OnProgress != nil {
		d.opts.OnProgress(format, args...)
	}
}

// Run определяет режим и исполняет прогон.
//
// Режим: непустой (после dedup) ParentIDs или SubjectIDs → частичный;
// оба пусты → полный. Оба непусты — ошибка на старте до любых вызовов
// Source/Writer (scope мог бы удалить предмет, после чего EXISTS добора упал бы
// уже после коммита scope).
func (d *Downloader) Run(ctx context.Context) (*DownloadResult, error) {
	res := &DownloadResult{}

	if len(d.opts.ParentIDs) > 0 && len(d.opts.SubjectIDs) > 0 {
		return res, fmt.Errorf("contentdict: parent_ids и subject_ids несовместимы — категории и добор характеристик запускаются раздельными прогонами")
	}
	if d.opts.ForceFull && (len(d.opts.ParentIDs) > 0 || len(d.opts.SubjectIDs) > 0) {
		return res, fmt.Errorf("contentdict: --force-full требует пустых parent_ids/subject_ids (ре-бейзлайн HWM возможен только полным прогоном)")
	}

	switch {
	case len(d.opts.SubjectIDs) > 0:
		res.Mode = ModePartial
		return d.runSubjectCollect(ctx, res)
	case len(d.opts.ParentIDs) > 0:
		res.Mode = ModePartial
		return d.runPartial(ctx, res)
	default:
		res.Mode = ModeFull
		return d.runFull(ctx, res)
	}
}

// ============================================================================
// Полный прогон (§6.2 плана): HWM-гейты по трём измерениям, одна tx.
// ============================================================================

func (d *Downloader) runFull(ctx context.Context, res *DownloadResult) (*DownloadResult, error) {
	// Шаг 1: parent/all + first-wins dedup. Пустой ответ — ошибка, без записей.
	rawParents, err := d.source.ParentCategories(ctx)
	if err != nil {
		return res, fmt.Errorf("родительские категории: %w", err)
	}
	parents := dedupParents(rawParents)
	res.ParentsTotal = len(parents)
	if len(parents) == 0 {
		return fail(res, "пустой ответ parent/all — прогон без записей")
	}
	d.progress("полный прогон: категорий %d", len(parents))

	// Шаг 2: чтение HWM (три ключа). prevCount из таблиц НЕ используется.
	h, err := d.writer.HighWaterMarks(ctx)
	if err != nil {
		return res, fmt.Errorf("high-water marks: %w", err)
	}
	res.HighWater = h
	res.BaselineSet = h.Parents == 0 || h.Subjects == 0 || h.Characteristics == 0

	// Шаг 3: родительский гейт ДО скачивания.
	if !d.opts.ForceFull && h.Parents > 0 && len(parents) < h.Parents {
		res.StoppedOnHighWater = true
		d.progress("HWM-гейт: родителей %d < high-water %d — стоп без записей", len(parents), h.Parents)
		return res, nil
	}

	// Шаг 4: скачиваем ВСЁ (предметы всех категорий → характеристики).
	var subjects []SubjectRow
	for _, p := range parents {
		rows, err := d.fetchSubjects(ctx, p.ParentID)
		if err != nil {
			return res, err
		}
		if len(rows) == 0 {
			if !d.opts.AllowEmptySubjects {
				return fail(res, fmt.Sprintf("категория %d: пустой ответ предметов после %d попыток — прогон без записей (allow_empty_subjects разрешает принять пустоту)", p.ParentID, emptyAnswerRetries))
			}
			res.EmptySubjectsParents++
			dllog.Log("warning: категория %d: пустой ответ предметов принят allow_empty_subjects — характеристики этих предметов не скачаны, HWM-гейты subjects+charcs сняты", p.ParentID)
			continue
		}
		subjects = append(subjects, rows...)
	}

	subjects, err = dedupSubjects(subjects)
	if err != nil {
		return res, err
	}
	if len(subjects) == 0 {
		return fail(res, "глобально 0 предметов — прогон без записей (guard, вне зависимости от allow-флагов)")
	}

	var charcs []CharacteristicRow
	for _, s := range subjects {
		rows, err := d.fetchCharacteristics(ctx, s.SubjectID)
		if err != nil {
			return res, err
		}
		if len(rows) == 0 {
			if !d.opts.AllowEmptyCharcs {
				return fail(res, fmt.Sprintf("предмет %d: пустой ответ характеристик после %d попыток — прогон без записей (allow_empty_charcs разрешает принять пустоту)", s.SubjectID, emptyAnswerRetries))
			}
			res.EmptyCharcsSubjects++
			dllog.Log("warning: предмет %d: пустой ответ характеристик принят allow_empty_charcs — гейт charcs снят", s.SubjectID)
			continue
		}
		charcs = append(charcs, rows...)
	}
	charcs = dedupCharcs(charcs)
	if len(charcs) == 0 {
		return fail(res, "глобально 0 характеристик — прогон без записей (guard, вне зависимости от allow-флагов)")
	}

	d.progress("скачано: предметов %d, характеристик %d", len(subjects), len(charcs))

	// Шаг 5: гейты subjects/charcs ПОСЛЕ скачивания (числа известны).
	// Реально сработавший allow-флаг — per-dimension skip, доведённый до
	// внутри-tx перепроверки ReplaceAll: allow_empty_subjects снимает ОБА гейта
	// (характеристики пустых subjects не скачаны), allow_empty_charcs — charcs.
	if res.EmptySubjectsParents > 0 {
		res.SkipSubjectsGate = true
		res.SkipCharcsGate = true
	}
	if res.EmptyCharcsSubjects > 0 {
		res.SkipCharcsGate = true
	}
	if !d.opts.ForceFull {
		if !res.SkipSubjectsGate && h.Subjects > 0 && len(subjects) < h.Subjects {
			res.StoppedOnHighWater = true
			d.progress("HWM-гейт: предметов %d < high-water %d — стоп без записей", len(subjects), h.Subjects)
			return res, nil
		}
		if !res.SkipCharcsGate && h.Characteristics > 0 && len(charcs) < h.Characteristics {
			res.StoppedOnHighWater = true
			d.progress("HWM-гейт: характеристик %d < high-water %d — стоп без записей", len(charcs), h.Characteristics)
			return res, nil
		}
	}

	// Шаг 6: полная замена + HWM одной транзакцией (гейты повторяются внутри tx).
	nP, nS, nC, err := d.writer.ReplaceAll(ctx, parents, subjects, charcs,
		d.opts.ForceFull, res.SkipSubjectsGate, res.SkipCharcsGate)
	if err != nil {
		return res, fmt.Errorf("полная замена: %w", err)
	}
	res.ParentsWritten, res.SubjectsWritten, res.CharcsWritten = nP, nS, nC
	res.HighWater = HighWaterMarks{Parents: nP, Subjects: nS, Characteristics: nC}
	return res, nil
}

// ============================================================================
// Частичный прогон по категориям (§6.1 плана): без глобальных удалений,
// одна tx на весь выбранный scope.
// ============================================================================

func (d *Downloader) runPartial(ctx context.Context, res *DownloadResult) (*DownloadResult, error) {
	parentIDs := dedupInt64(d.opts.ParentIDs)
	d.progress("частичный прогон: категорий %d", len(parentIDs))

	// Родители: один запрос, в БД — только выбранные (UpsertParents).
	rawParents, err := d.source.ParentCategories(ctx)
	if err != nil {
		return res, fmt.Errorf("родительские категории: %w", err)
	}
	byID := make(map[int64]ParentCategoryRow, len(rawParents))
	for _, p := range rawParents {
		if _, ok := byID[p.ParentID]; !ok {
			byID[p.ParentID] = p
		}
	}
	selected := make([]ParentCategoryRow, 0, len(parentIDs))
	var missing []string
	for _, id := range parentIDs {
		p, ok := byID[id]
		if !ok {
			missing = append(missing, fmt.Sprintf("%d", id))
			continue
		}
		selected = append(selected, p)
	}
	if len(missing) > 0 {
		return fail(res, fmt.Sprintf("parent_id %v отсутствует в parent/all — fail-fast по родителю, записей нет", missing))
	}
	res.ParentsTotal = len(selected)

	// Скачиваем ВСЁ до записей: предметы всех выбранных категорий.
	var subjects []SubjectRow
	scopeParentIDs := make([]int64, 0, len(selected))
	for _, p := range selected {
		rows, err := d.fetchSubjects(ctx, p.ParentID)
		if err != nil {
			return res, err
		}
		if len(rows) == 0 {
			if !d.opts.AllowEmptySubjects {
				return fail(res, fmt.Sprintf("категория %d: пустой ответ предметов после %d попыток — записей нет (allow_empty_subjects разрешает принять пустоту)", p.ParentID, emptyAnswerRetries))
			}
			res.EmptySubjectsParents++
			dllog.Log("warning: категория %d: пустой ответ предметов принят allow_empty_subjects — категория исключена из scope (старые строки и характеристики остаются)", p.ParentID)
			continue
		}
		scopeParentIDs = append(scopeParentIDs, p.ParentID)
		subjects = append(subjects, rows...)
	}

	subjects, err = dedupSubjects(subjects)
	if err != nil {
		return res, err
	}

	var charcs []CharacteristicRow
	for _, s := range subjects {
		rows, err := d.fetchCharacteristics(ctx, s.SubjectID)
		if err != nil {
			return res, err
		}
		if len(rows) == 0 {
			if !d.opts.AllowEmptyCharcs {
				return fail(res, fmt.Sprintf("предмет %d: пустой ответ характеристик после %d попыток — записей нет (allow_empty_charcs разрешает принять пустоту)", s.SubjectID, emptyAnswerRetries))
			}
			res.EmptyCharcsSubjects++
			dllog.Log("warning: предмет %d: пустой ответ характеристик принят allow_empty_charcs — в scope запишется пустой набор (нужен --allow-shrink, если старый набор непуст)", s.SubjectID)
			continue
		}
		charcs = append(charcs, rows...)
	}
	charcs = dedupCharcs(charcs)

	d.progress("скачано: предметов %d, характеристик %d (scope категорий %d)", len(subjects), len(charcs), len(scopeParentIDs))

	// Сначала всё скачано — только теперь пишем: родители, затем scope.
	if _, err := d.writer.UpsertParents(ctx, selected); err != nil {
		return res, fmt.Errorf("upsert родителей: %w", err)
	}
	res.ParentsWritten = len(selected)

	nS, nC, err := d.writer.ReplaceSubjectScope(ctx, scopeParentIDs, subjects, charcs, d.opts.AllowShrink)
	if err != nil {
		return res, fmt.Errorf("замена scope категорий: %w", err)
	}
	res.SubjectsWritten, res.CharcsWritten = nS, nC
	return res, nil
}

// ============================================================================
// subject_ids-добор: только характеристики, одна tx на предмет.
// ============================================================================

func (d *Downloader) runSubjectCollect(ctx context.Context, res *DownloadResult) (*DownloadResult, error) {
	ids := dedupInt64(d.opts.SubjectIDs)
	d.progress("добор характеристик: предметов %d", len(ids))

	// Сначала скачиваем всё, затем пишем (ошибка выборки → никаких записей).
	rowsBySubject := make(map[int64][]CharacteristicRow, len(ids))
	for _, id := range ids {
		rows, err := d.fetchCharacteristics(ctx, id)
		if err != nil {
			return res, err
		}
		if len(rows) == 0 {
			// Пустой набор — осознанный skip: существующий предмет сохраняет
			// старые строки (0,nil в репозитории), несуществующий даёт ошибку
			// EXISTS. Shrink-гард к пустому набору не применяется.
			dllog.Log("warning: предмет %d: пустой ответ характеристик после %d попыток — репозиторий сохранит старый набор (0,nil) либо отклонит несуществующий предмет", id, emptyAnswerRetries)
		}
		rowsBySubject[id] = rows
	}

	total := 0
	for _, id := range ids {
		n, err := d.writer.ReplaceCharacteristicsBySubject(ctx, id, rowsBySubject[id], d.opts.AllowShrink)
		if err != nil {
			return res, fmt.Errorf("добор характеристик предмета %d: %w", id, err)
		}
		total += n
	}
	res.SubjectsWritten = len(ids)
	res.CharcsWritten = total
	return res, nil
}

// ============================================================================
// Выборка с ретраем пустого ответа (3 попытки ВСЕГО; транспортные ошибки
// ретраит сам wb.Client — здесь не дублируем).
// ============================================================================

func (d *Downloader) fetchSubjects(ctx context.Context, parentID int64) ([]SubjectRow, error) {
	for attempt := 1; attempt <= emptyAnswerRetries; attempt++ {
		rows, err := d.source.Subjects(ctx, parentID)
		if err != nil {
			return nil, fmt.Errorf("предметы категории %d: %w", parentID, err)
		}
		if len(rows) > 0 {
			return rows, nil
		}
		if attempt < emptyAnswerRetries {
			d.progress("категория %d: пустой ответ предметов (попытка %d/%d)", parentID, attempt, emptyAnswerRetries)
		}
	}
	return nil, nil
}

func (d *Downloader) fetchCharacteristics(ctx context.Context, subjectID int64) ([]CharacteristicRow, error) {
	for attempt := 1; attempt <= emptyAnswerRetries; attempt++ {
		rows, err := d.source.Characteristics(ctx, subjectID)
		if err != nil {
			return nil, fmt.Errorf("характеристики предмета %d: %w", subjectID, err)
		}
		if len(rows) > 0 {
			return rows, nil
		}
		if attempt < emptyAnswerRetries {
			d.progress("предмет %d: пустой ответ характеристик (попытка %d/%d)", subjectID, attempt, emptyAnswerRetries)
		}
	}
	return nil, nil
}

// ============================================================================
// Dedup (first-wins) и guards — вторая линия защиты к репозиторию.
// ============================================================================

// fail фиксирует ошибку данных в результате и возвращает её вызывающему:
// вызывающий CLI видит и res.Errors, и текст причины.
func fail(res *DownloadResult, msg string) (*DownloadResult, error) {
	res.addErr(msg)
	return res, fmt.Errorf("contentdict: %s", msg)
}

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

// dedupParents — first-wins по parent_id.
func dedupParents(in []ParentCategoryRow) []ParentCategoryRow {
	seen := make(map[int64]bool, len(in))
	out := make([]ParentCategoryRow, 0, len(in))
	for _, row := range in {
		if seen[row.ParentID] {
			continue
		}
		seen[row.ParentID] = true
		out = append(out, row)
	}
	return out
}

// dedupSubjects — first-wins по subject_id. Одинаковый дубль (тот же parent_id)
// снимается молча (дрейф offset-пагинации); конфликтующий дубль (subject_id с
// РАЗНЫМИ parent_id) — контрактный сбой API: ошибка, никаких записей.
func dedupSubjects(in []SubjectRow) ([]SubjectRow, error) {
	idx := make(map[int64]int, len(in))
	out := make([]SubjectRow, 0, len(in))
	for _, row := range in {
		if i, ok := idx[row.SubjectID]; ok {
			if out[i].ParentID != row.ParentID {
				return nil, fmt.Errorf("contentdict: subject_id %d пришёл с разными parent_id (%d и %d) — аномалия API, записей нет",
					row.SubjectID, out[i].ParentID, row.ParentID)
			}
			continue
		}
		idx[row.SubjectID] = len(out)
		out = append(out, row)
	}
	return out, nil
}

// dedupCharcs — first-wins по (subject_id, charc_id): дубль в одном чанковом
// INSERT дал бы «cannot affect row a second time» (ON CONFLICT) или PK violation.
func dedupCharcs(in []CharacteristicRow) []CharacteristicRow {
	type key struct {
		subjectID int64
		charcID   int64
	}
	seen := make(map[key]bool, len(in))
	out := make([]CharacteristicRow, 0, len(in))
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
