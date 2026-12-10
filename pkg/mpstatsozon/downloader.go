package mpstatsozon

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Downloader исполняет прогон Ozon-ветки MPStats (этапы O1–O4).
type Downloader struct {
	source Source
	writer Writer
	opts   DownloadOptions
}

// NewDownloader создаёт загрузчик.
func NewDownloader(source Source, writer Writer, opts DownloadOptions) (*Downloader, error) {
	if source == nil {
		return nil, fmt.Errorf("mpstatsozon: nil source")
	}
	if writer == nil {
		return nil, fmt.Errorf("mpstatsozon: nil writer")
	}
	if opts.WindowDays <= 0 {
		opts.WindowDays = 28
	}
	if opts.TopItems <= 0 {
		opts.TopItems = 1000
	}
	if opts.TopKeywords <= 0 {
		opts.TopKeywords = 1000
	}
	if opts.TopKeywords > KeywordsCap {
		opts.TopKeywords = KeywordsCap
	}
	if opts.GroupBy == "" {
		opts.GroupBy = "week"
	}
	if opts.NichesTTLDays <= 0 {
		opts.NichesTTLDays = 7 // как у WB (subject_ttl_days)
	}
	if opts.MaxCategories <= 0 {
		opts.MaxCategories = 200 // как у WB (кап фокус-набора C3)
	}
	if opts.CategoriesTTLDays <= 0 {
		opts.CategoriesTTLDays = 7 // как у WB (categories_ttl_days)
	}
	// Блок D O5: дефолты плана §2.6 (страховка к GetDefaults).
	if opts.KeywordsMaxWords <= 0 {
		opts.KeywordsMaxWords = 200
	}
	if opts.KeywordSeedTopPerNiche <= 0 {
		opts.KeywordSeedTopPerNiche = 25
	}
	if opts.KeywordFrequencyTTLDays <= 0 {
		opts.KeywordFrequencyTTLDays = 7
	}
	if opts.ItemKeywordsTopSKUs <= 0 {
		opts.ItemKeywordsTopSKUs = 100
	}
	if opts.ItemKeywordsTTLDays <= 0 {
		opts.ItemKeywordsTTLDays = 7
	}
	return &Downloader{source: source, writer: writer, opts: opts}, nil
}

// Run исполняет прогон и возвращает итог.
func (d *Downloader) Run(ctx context.Context) (*DownloadResult, error) {
	res := &DownloadResult{PhasesDisabled: d.opts.Phases.Disabled()}
	start := time.Now()

	d2 := d.resolveDate()
	d1 := shiftDate(d2, -(d.opts.WindowDays - 1))
	res.snapshotD2, res.windowD1 = d2, d1

	d.progress("старт Ozon-ниши: d1=%s d2=%s фаз-набор=%s", d1, d2, d.opts.Phases.Label())

	// state — память прогона для категорийного контура (этап O4): пути ниш и
	// словарь категорий, фактически выкачанные этим прогоном; недостающее
	// догружается из БД (нужно и в --dry-run, где DiscardWriter ничего не вернёт).
	state := &categoryState{
		nichePaths: make(map[int64]string),
		dict:       make(map[string]string),
	}
	// sem — память прогона для фаз D O5 (seed/фокус из этого прогона, если
	// нишевые фазы качались; иначе — из БД). Нужна и в --dry-run/--mock.
	sem := &semState{}

	// 1) Справочник ниш: TTL-гард (свежий справочник не перекачиваем) +
	// пагинация до Total, кэп — страховка от бесконечного цикла.
	fresh := false
	if d.opts.NichesTTLDays > 0 {
		freshSince := time.Now().Add(-time.Duration(d.opts.NichesTTLDays) * 24 * time.Hour)
		var err error
		fresh, err = d.writer.NichesFreshSince(ctx, freshSince)
		if err != nil {
			return d.finish(ctx, start, res, fmt.Errorf("справочник ниш: freshness: %w", err))
		}
	}
	if fresh && !d.opts.RefreshNiches {
		res.NichesFresh = true
		d.progress("справочник ниш свеж по TTL (%d дн) — перекачка пропущена", d.opts.NichesTTLDays)
	} else {
		d.progress("справочник ниш на %s", d2)
		var niches []NicheRow
		for startRow := 0; startRow < PageSizeMax*1000; startRow += PageSizeMax {
			page, err := d.source.ListNichesPage(ctx, d2, startRow, startRow+PageSizeMax)
			if err != nil {
				return d.finish(ctx, start, res, err)
			}
			for i := range page.Rows {
				page.Rows[i].SnapshotDate = d2
				// Путь ниши — вход моста «категория → ниши» (C2): берём из
				// фактически выкачанного справочника этого прогона.
				if p := NormalizeCategoryPath(page.Rows[i].Category); p != "" && page.Rows[i].ID != 0 {
					state.nichePaths[page.Rows[i].ID] = p
				}
			}
			niches = append(niches, page.Rows...)
			res.NichesTotal = page.Total
			// Короткая страница при невыбранном total — молчаливые дыры:
			// фиксируем ошибкой (срез неполон), цикл не продолжаем.
			if got := len(page.Rows); got > 0 && got < PageSizeMax && startRow+PageSizeMax < page.Total {
				res.addErr(fmt.Sprintf("справочник ниш: страница startRow=%d вернула %d строк при total=%d — возможны дыры",
					startRow, got, page.Total))
				break
			}
			if startRow+PageSizeMax >= page.Total || len(page.Rows) == 0 {
				break
			}
		}
		saved, err := d.writer.SaveNiches(ctx, niches)
		if err != nil {
			return d.finish(ctx, start, res, err)
		}
		res.NichesLoaded = saved
		d.progress("справочник: %d ниш (total=%d)", saved, res.NichesTotal)
		// Сверка покрытия: справочник неполный — реальная дыра в срезе,
		// честный FAIL (exit 1 оправдан).
		if res.NichesTotal > 0 && res.NichesLoaded < res.NichesTotal {
			res.addErr(fmt.Sprintf("справочник неполный: loaded=%d total=%d", res.NichesLoaded, res.NichesTotal))
		}
	}

	// 2) Фокус-набор ниш: карточка (мост к WB) + by_date + items. Результаты
	// каждой ниши сохраняются СРАЗУ (upsert идемпотентен) — quota-abort/отмена
	// ctx посреди цикла не выбрасывают уже собранное.
	focus := d.opts.NicheAllowlist
	res.FocusedNiches = len(focus)
	if len(focus) == 0 {
		// Раньше прогон здесь завершался. С O4 категорийный контур не зависит
		// от фокуса ниш: область моста = предки ниш ∪ category_allowlist.
		d.progress("фокус ниш пуст — нишевые фазы пропущены (справочник и категорийный контур продолжаются)")
	}

	for _, nicheID := range focus {
		if err := ctx.Err(); err != nil {
			return d.finish(ctx, start, res, err)
		}
		info, err := d.source.NicheInfo(ctx, nicheID)
		if err != nil {
			res.addErr(fmt.Sprintf("ниша %d: карточка: %v", nicheID, err))
			if isQuotaExhausted(err) {
				return d.finish(ctx, start, res, err)
			}
			continue
		}
		bridge := make([]NicheSubjectRow, 0, len(info.WBSubjects))
		for _, s := range info.WBSubjects {
			bridge = append(bridge, NicheSubjectRow{
				NicheID:      nicheID,
				SubjectID:    s.SubjectID,
				SubjectGroup: s.SubjectGroup,
				SubjectName:  s.SubjectName,
			})
		}
		if len(bridge) > 0 {
			n, err := d.writer.SaveNicheSubjects(ctx, bridge)
			if err != nil {
				return d.finish(ctx, start, res, err)
			}
			res.BridgeRows += n
		}

		// by_date — агрегаты ниши за окно.
		if !d.opts.Phases.Skip(PhaseNichesByDate) {
			rows, err := d.source.NicheByDate(ctx, nicheID, d1, d2, d.opts.GroupBy)
			if err != nil {
				res.addErr(fmt.Sprintf("ниша %d: by_date: %v", nicheID, err))
				if isQuotaExhausted(err) {
					return d.finish(ctx, start, res, err)
				}
			} else if len(rows) > 0 {
				n, err := d.writer.SaveNicheDaily(ctx, rows)
				if err != nil {
					return d.finish(ctx, start, res, err)
				}
				res.DailyRows += n
			}
		}

		// items — топ товаров (страницы по 500 до TopItems); сохраняем после ниши.
		if !d.opts.Phases.Skip(PhaseNicheItems) {
			got := 0
			var nicheItems []NicheItemRow
			for startRow := 0; startRow < d.opts.TopItems; startRow += PageSizeMax {
				endRow := startRow + PageSizeMax
				if endRow > d.opts.TopItems {
					endRow = d.opts.TopItems
				}
				page, err := d.source.NicheItems(ctx, nicheID, d1, d2, startRow, endRow)
				if err != nil {
					res.addErr(fmt.Sprintf("ниша %d: items: %v", nicheID, err))
					if isQuotaExhausted(err) {
						return d.finish(ctx, start, res, err)
					}
					break
				}
				for i := range page.Rows {
					page.Rows[i].SnapshotDate = d2
				}
				got += len(page.Rows)
				nicheItems = append(nicheItems, page.Rows...)
				// Короткая страница при невыбранном total — дыры по нише.
				span := endRow - startRow
				if g := len(page.Rows); g > 0 && g < span && startRow+span < page.Total {
					res.addErr(fmt.Sprintf("ниша %d: items: страница startRow=%d вернула %d строк при total=%d — возможны дыры",
						nicheID, startRow, g, page.Total))
					break
				}
				if startRow+PageSizeMax >= page.Total || len(page.Rows) == 0 {
					break
				}
			}
			if len(nicheItems) > 0 {
				n, err := d.writer.SaveNicheItems(ctx, nicheItems)
				if err != nil {
					return d.finish(ctx, start, res, err)
				}
				res.ItemRows += n
				// O5/D2: фокус следующей фазы — из памяти прогона (те же
				// строки, что в БД; отсечку top_skus применит
				// focusFromNicheItems так же, как SQL LIMIT).
				for i := range nicheItems {
					sem.nicheItems = append(sem.nicheItems, SkuFocus{
						NmID:   nicheItems[i].NMID,
						Weight: nicheItems[i].Revenue.Float(),
					})
				}
				sem.skusFromRun = true
			}
			d.progress("ниша %d: %d товаров", nicheID, got)
		}

		// sellers — топ-200 продавцов ниши; 1 запрос, кап ручки 200.
		if !d.opts.Phases.Skip(PhaseNicheSellers) {
			sellers, err := d.source.NicheSellers(ctx, nicheID, d1, d2)
			if err != nil {
				res.addErr(fmt.Sprintf("ниша %d: sellers: %v", nicheID, err))
				if isQuotaExhausted(err) {
					return d.finish(ctx, start, res, err)
				}
			} else {
				if len(sellers) > PageSizeMax {
					// Контракт ручки изменился: при окне 500 пришло больше.
					res.addErr(fmt.Sprintf("ниша %d: sellers: %d строк при окне %d — контракт ручки изменился",
						nicheID, len(sellers), PageSizeMax))
				}
				if len(sellers) > 0 {
					n, err := d.writer.SaveNicheSellers(ctx, sellers)
					if err != nil {
						return d.finish(ctx, start, res, err)
					}
					res.SellerRows += n
				}
				d.progress("ниша %d: %d продавцов", nicheID, len(sellers))
			}
		}

		// keywords — поисковые запросы ниши; 1 запрос, кап 5000, сохраняем топ-N.
		if !d.opts.Phases.Skip(PhaseNicheKeywords) {
			rows, err := d.source.NicheKeywords(ctx, nicheID, d1, d2)
			if err != nil {
				res.addErr(fmt.Sprintf("ниша %d: keywords: %v", nicheID, err))
				if isQuotaExhausted(err) {
					return d.finish(ctx, start, res, err)
				}
			} else {
				if len(rows) > KeywordsCap {
					res.addErr(fmt.Sprintf("ниша %d: keywords: %d строк при капе %d — контракт ручки изменился",
						nicheID, len(rows), KeywordsCap))
				}
				uniq, dups, blanks := dedupKeywordRows(rows)
				if dups > 0 {
					res.addErr(fmt.Sprintf("ниша %d: keywords: %d дубликатов word — контракт ручки изменился",
						nicheID, dups))
				}
				if blanks > 0 {
					res.addErr(fmt.Sprintf("ниша %d: keywords: %d пустых word — контракт ручки изменился",
						nicheID, blanks))
				}
				kws := d.topKeywords(uniq)
				if len(kws) > 0 {
					// snapshot replace внутри (nicheID, d2): строки прошлого ответа
					// этой же даты удаляются в той же транзакции — накопления нет.
					// Пустой после dedup набор сюда не доходит — снапшот не затирается.
					n, err := d.writer.SaveNicheKeywords(ctx, nicheID, d2, kws)
					if err != nil {
						return d.finish(ctx, start, res, err)
					}
					res.KeywordRows += n
					// O5/D1: seed следующей фазы — из памяти прогона (сохранённый
					// топ-N; per-niche отсечку применит buildWordSeedOzon).
					for _, kw := range kws {
						sem.nicheWords = append(sem.nicheWords, NicheWordSeed{
							NicheID: nicheID,
							Word:    kw.Word,
							Count:   kw.Count.Float(),
						})
					}
					sem.wordsFromRun = true
				}
				d.progress("ниша %d: %d фраз (из %d выданных, топ-%d по count)",
					nicheID, len(kws), len(rows), d.opts.TopKeywords)
			}
		}
	}

	// 3) Категорийный контур O4 (C1–C3): справочник категорий (TTL) → мост
	// «категория → ниши» (область = предки фокуса ниш ∪ category_allowlist) →
	// недельные бакеты и топ-200 продавцов категорий. При niches_only
	// (прод-дефолт) все 4 фазы скипнуты — поведение O1–O3 не меняется.
	if err := d.runCategoryPhase(ctx, d1, d2, state, res); err != nil {
		return d.finish(ctx, start, res, err)
	}

	// 4) Блок D O5 (D1→D2, порядок реестра): частотность слов и слова/позиции
	// фокус-SKU. Гейты скипа стоят ДО любых чтений БД/HTTP: при niches_only
	// (прод-дефолт) обе фазы скипнуты — поведение O1–O4 не меняется.
	if err := d.runKeywordFrequencyPhase(ctx, sem, res); err != nil {
		return d.finish(ctx, start, res, err)
	}
	if err := d.runItemKeywordsPhase(ctx, d1, d2, sem, res); err != nil {
		return d.finish(ctx, start, res, err)
	}

	return d.finish(ctx, start, res, nil)
}

// ============================================================================
// Категорийный контур O4 (фазы C1–C3)
// ============================================================================

// categoryState — память прогона: пути ниш и словарь категорий, фактически
// выкачанные этим прогоном; недостающее догружается из БД. Нужна и в --dry-run
// (DiscardWriter ничего не возвращает): фокус и область моста считаются из
// памяти, БД — только fallback.
type categoryState struct {
	nichePaths map[int64]string    // niche_id → нормализованный путь
	dict       map[string]string   // ключ categoryDictKey → канонический путь справочника
	bridge     []categoryBridgeRow // успешные срезы моста этого прогона
}

// categoryDictKey — ключ словаря категорий: нормализованный путь в нижнем
// регистре. Сравнение путей — без регистра (план §1.1/§1.5: «сравнение без
// регистра там, где нужно»): дрейф регистра между /niche/list и /category/list
// не должен молча выкидывать предков из области моста (иначе у категории не
// появится знаменателя доли), а C1-дедуп уже регистронезависим.
func categoryDictKey(p string) string {
	return strings.ToLower(NormalizeCategoryPath(p))
}

// categoryBridgeRow — агрегат среза моста одной категории (Σrevenue строк =
// выручка категории за окно моста; вес фокуса C3).
type categoryBridgeRow struct {
	path    string
	revenue float64
}

// runCategoryPhase — фаза C O4: C1 справочник категорий (TTL) → C2 мост
// «категория → ниши» (область = предки фокуса ниш ∪ category_allowlist) →
// C3 недельные бакеты + топ-200 продавцов категорий фокуса. Гейт каждой фазы
// стоит ДО первого HTTP-запроса фазы (квота — суть механизма). Ошибки
// отдельных категорий не роняют прогон (Errors++); квота фатальна.
func (d *Downloader) runCategoryPhase(ctx context.Context, d1, d2 string, state *categoryState, res *DownloadResult) error {
	if err := d.runCategoriesList(ctx, d2, state, res); err != nil {
		return err
	}
	bridgeRan, err := d.runNicheCategories(ctx, d1, d2, state, res)
	if err != nil {
		return err
	}
	return d.runCategoryFocus(ctx, d1, d2, state, res, bridgeRan)
}

// runCategoriesList — C1: справочник категорий (TTL-upsert «последний срез»).
// Гарды: пустой ответ / все пути пустые / сокращение >50% против прошлого
// среза — ошибка и НИКАКОЙ записи (частичный ответ не должен затереть словарь).
// При скипе фазы и TTL-пропуске словарь всё равно грузится из БД: иначе C2
// схлопнется до путей самих ниш, а C3 будет ругаться «путь вне словаря».
func (d *Downloader) runCategoriesList(ctx context.Context, d2 string, state *categoryState, res *DownloadResult) error {
	if d.opts.Phases.Skip(PhaseCategoriesList) {
		d.progress("🗂 C1 пропущен (фаза categories_list отключена набором)")
		return d.loadCategoryDict(ctx, state)
	}
	if d.opts.CategoriesTTLDays > 0 && !d.opts.RefreshCategories {
		freshSince := time.Now().Add(-time.Duration(d.opts.CategoriesTTLDays) * 24 * time.Hour)
		fresh, err := d.writer.CategoriesFreshSince(ctx, freshSince)
		if err != nil {
			return fmt.Errorf("справочник категорий: freshness: %w", err)
		}
		if fresh {
			res.CategoriesFresh = true
			d.progress("🗂 C1: справочник категорий свеж по TTL (%d дн) — перекачка пропущена", d.opts.CategoriesTTLDays)
			return d.loadCategoryDict(ctx, state)
		}
	}

	d.progress("🗂 C1: справочник категорий на %s", d2)
	rows, err := d.source.CategoryList(ctx)
	if err != nil {
		res.addErr(fmt.Sprintf("справочник категорий: %v", err))
		if isQuotaExhausted(err) {
			return err
		}
		return d.loadCategoryDict(ctx, state)
	}
	if len(rows) == 0 {
		res.addErr("справочник категорий: пустой ответ — справочник не записан (старый срез остаётся)")
		return d.loadCategoryDict(ctx, state)
	}
	uniq, blanks, dups := normalizeDedupCategories(rows)
	if len(uniq) == 0 {
		res.addErr(fmt.Sprintf("справочник категорий: все %d путей пустые — справочник не записан", len(rows)))
		return d.loadCategoryDict(ctx, state)
	}
	if blanks > 0 || dups > 0 {
		d.progress("🗂 C1: путей %d (пустых %d, дублей %d отброшено)", len(uniq), blanks, dups)
	}
	prev, err := d.writer.CountCategories(ctx)
	if err != nil {
		return fmt.Errorf("справочник категорий: count: %w", err)
	}
	if prev > 0 && len(uniq) < prev/2 {
		res.addErr(fmt.Sprintf("справочник категорий: %d путей при прежних %d (сокращение >50%%) — не записываю (защита от частичного ответа)",
			len(uniq), prev))
		return d.loadCategoryDict(ctx, state)
	}
	for i := range uniq {
		uniq[i].SnapshotDate = d2
	}
	n, err := d.writer.SaveCategories(ctx, uniq)
	if err != nil {
		return fmt.Errorf("save categories: %w", err)
	}
	res.CategoryRows = n
	state.dict = make(map[string]string, len(uniq))
	for _, row := range uniq {
		state.dict[categoryDictKey(row.Path)] = row.Path
	}
	d.progress("🗂 C1: справочник категорий: %d путей записано", n)
	return nil
}

// loadCategoryDict грузит словарь категорий из БД (fallback TTL/скипа/ошибки
// C1). Пустая таблица — предупреждение, не ошибка: справочник появится
// следующим прогоном.
func (d *Downloader) loadCategoryDict(ctx context.Context, state *categoryState) error {
	paths, err := d.writer.LoadCategoryPaths(ctx)
	if err != nil {
		return fmt.Errorf("справочник категорий: чтение: %w", err)
	}
	if len(paths) == 0 {
		d.progress("⚠️ C1: справочник категорий пуст — словарь пуст (мост пойдёт по путям самих ниш)")
		return nil
	}
	state.dict = make(map[string]string, len(paths))
	for _, p := range paths {
		np := NormalizeCategoryPath(p)
		if np == "" {
			continue
		}
		state.dict[categoryDictKey(np)] = np
	}
	d.progress("🗂 C1: словарь категорий из БД: %d путей", len(state.dict))
	return nil
}

// normalizeDedupCategories нормализует пути справочника, отбрасывает пустые и
// дубли (без регистра, first-wins — детерминированное правило по порядку
// ответа). Возвращает уникальные строки, число пустых и дублей.
func normalizeDedupCategories(rows []CategoryRow) (uniq []CategoryRow, blanks, dups int) {
	seen := make(map[string]bool, len(rows))
	uniq = make([]CategoryRow, 0, len(rows))
	for _, row := range rows {
		row.Path = NormalizeCategoryPath(row.Path)
		if row.Path == "" {
			blanks++
			continue
		}
		key := strings.ToLower(row.Path)
		if seen[key] {
			dups++
			continue
		}
		seen[key] = true
		uniq = append(uniq, row)
	}
	return uniq, blanks, dups
}

// runNicheCategories — C2: мост «категория → ниши» на каждый путь области.
// Область = предки фокуса ниш (все префиксы по сегментам ∩ словарь) ∪ пути
// category_allowlist (обязательно: иначе у категории нет знаменателя доли).
// Сам путь ниши включается всегда (он валиден из /niche/list), даже если его
// нет в словаре. У моста TTL НЕТ: срез пишется каждый прогон (история
// snapshot_date), повторный прогон той же даты заменяет срез.
// Возвращает true, если хотя бы один срез моста записан (источник фокуса C3).
func (d *Downloader) runNicheCategories(ctx context.Context, d1, d2 string, state *categoryState, res *DownloadResult) (bool, error) {
	if d.opts.Phases.Skip(PhaseNicheCategories) {
		d.progress("🔗 C2 пропущен (фаза niche_categories отключена набором)")
		return false, nil
	}
	area, err := d.bridgeArea(ctx, state, res)
	if err != nil {
		return false, err
	}
	if len(area) == 0 {
		d.progress("🔗 C2: мост пропущен — фокус ниш пуст и category_allowlist не задан")
		return false, nil
	}
	if d.opts.LimitCategories > 0 && len(area) > d.opts.LimitCategories {
		d.progress("🔗 C2: смоук — первые %d путей из %d", d.opts.LimitCategories, len(area))
		area = area[:d.opts.LimitCategories]
	}
	d.progress("🔗 C2: область моста — %d путей", len(area))

	for i, path := range area {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		d.progress("🔗 C2: [%d/%d] %s", i+1, len(area), path)
		rows, err := d.source.CategoryNiches(ctx, path, d1, d2)
		if err != nil {
			res.addErr(fmt.Sprintf("категория %q: мост: %v", path, err))
			if isQuotaExhausted(err) {
				return false, err
			}
			continue
		}
		uniq, dups := dedupCategoryNicheRows(rows)
		if dups > 0 {
			// Дубли не прячем: это дрейф контракта, а не норма.
			res.addErr(fmt.Sprintf("категория %q: мост: %d дубликатов niche_id — контракт ручки изменился", path, dups))
		}
		if len(uniq) == 0 {
			// Пустой ответ не заменяет срез (доля не должна обнулиться).
			res.addErr(fmt.Sprintf("категория %q: мост: пустой ответ — срез не заменяю", path))
			continue
		}
		rankCategoryNicheRows(uniq)
		n, err := d.writer.SaveCategoryNiches(ctx, path, d2, uniq)
		if err != nil {
			return false, fmt.Errorf("save niche_categories %q: %w", path, err)
		}
		res.CategoryNicheRows += n
		var revenue, percent float64
		blankNames := 0
		for _, row := range uniq {
			revenue += row.Revenue.Float()
			percent += row.RevenuePercent.Float()
			if strings.TrimSpace(row.Name) == "" {
				blankNames++
			}
		}
		state.bridge = append(state.bridge, categoryBridgeRow{path: path, revenue: revenue})
		d.progress("🔗 C2: %s: %d ниш, Σrevenue=%.0f, Σ%%=%.2f (ожидаемо ≈100)", path, len(uniq), revenue, percent)
		if blankNames > 0 {
			// Пустой name не отбрасываем (пишем как есть), но фиксируем в лог.
			d.progress("🔗 C2: %s: %d строк с пустым name — пишу как есть", path, blankNames)
		}
	}
	return len(state.bridge) > 0, nil
}

// bridgeArea собирает область моста: для каждой ниши фокуса — её путь и все
// предки-префиксы по сегментам, присутствующие в словаре категорий (сам путь
// ниши — всегда), плюс каждый путь category_allowlist. Недостающие пути ниш
// догружаются из БД; нет и там — ошибка ниши (мост по ней не построить).
// Дедуп без регистра, детерминированная сортировка.
func (d *Downloader) bridgeArea(ctx context.Context, state *categoryState, res *DownloadResult) ([]string, error) {
	ids := make([]int64, 0, len(d.opts.NicheAllowlist))
	var missing []int64
	for _, id := range d.opts.NicheAllowlist {
		if id <= 0 {
			continue
		}
		ids = append(ids, id)
		if state.nichePaths[id] == "" {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		loaded, err := d.writer.LoadNichePaths(ctx, missing)
		if err != nil {
			return nil, fmt.Errorf("категории: пути ниш: %w", err)
		}
		for id, p := range loaded {
			if np := NormalizeCategoryPath(p); np != "" {
				state.nichePaths[id] = np
			}
		}
	}

	seen := make(map[string]bool)
	area := make([]string, 0, len(ids)+len(d.opts.CategoryAllowlist))
	add := func(p string) {
		np := NormalizeCategoryPath(p)
		if np == "" {
			return
		}
		key := strings.ToLower(np)
		if seen[key] {
			return
		}
		seen[key] = true
		area = append(area, np)
	}

	for _, id := range ids {
		path := state.nichePaths[id]
		if path == "" {
			res.addErr(fmt.Sprintf("ниша %d: путь ниши не найден (справочник ниш свеж и в БД нет) — мост по ней пропущен", id))
			continue
		}
		np := NormalizeCategoryPath(path)
		if _, ok := state.dict[categoryDictKey(np)]; !ok {
			d.progress("⚠️ C2: путь ниши %q отсутствует в справочнике категорий — качаю всё равно", np)
		}
		segs := strings.Split(np, "/")
		for i := range segs {
			if i == len(segs)-1 {
				// Сам путь ниши — всегда; если он есть в справочнике,
				// предпочитаем канонический (справочный) вариант написания.
				if canonical, ok := state.dict[categoryDictKey(np)]; ok {
					add(canonical)
				} else {
					add(np)
				}
				continue
			}
			ancestor := strings.Join(segs[:i+1], "/")
			if canonical, ok := state.dict[categoryDictKey(ancestor)]; ok {
				add(canonical)
			}
		}
	}
	for _, p := range d.opts.CategoryAllowlist {
		np := NormalizeCategoryPath(p)
		if np == "" {
			continue
		}
		canonical, inDict := state.dict[categoryDictKey(np)]
		if !inDict {
			canonical = np
			d.progress("⚠️ C2: путь allow-list %q отсутствует в справочнике категорий — качаю всё равно", np)
		}
		add(canonical)
	}
	sort.Strings(area)
	return area, nil
}

// dedupCategoryNicheRows — дедуп по niche_id в рамках (path, snapshot) вызова;
// first-wins по порядку ответа, дубли считаются (Downloader пишет их в Errors).
func dedupCategoryNicheRows(rows []CategoryNicheRow) (uniq []CategoryNicheRow, dups int) {
	seen := make(map[int64]bool, len(rows))
	uniq = make([]CategoryNicheRow, 0, len(rows))
	for _, row := range rows {
		if seen[row.NicheID] {
			dups++
			continue
		}
		seen[row.NicheID] = true
		uniq = append(uniq, row)
	}
	return uniq, dups
}

// rankCategoryNicheRows пересортирует связи по revenue desc (tie — niche_id)
// и назначает Rank (1 = лидер). Порядок выдачи ручки не контракт спеки.
func rankCategoryNicheRows(rows []CategoryNicheRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Revenue != rows[j].Revenue {
			return rows[i].Revenue > rows[j].Revenue
		}
		return rows[i].NicheID < rows[j].NicheID
	})
	for i := range rows {
		rows[i].Rank = i + 1
	}
}

// runCategoryFocus — C3: недельные бакеты + топ-200 продавцов категорий фокуса.
// Фокус = Σrevenue моста этого прогона (desc, cap max_categories), иначе —
// последний срез моста из БД; category_allowlist добавляется в конец с
// Weight=0. Обе фазы одного окна качаются вместе (резолвер не разлучает пару);
// обе скипнуты — allowlist не применяется (предупреждение).
func (d *Downloader) runCategoryFocus(ctx context.Context, d1, d2 string, state *categoryState, res *DownloadResult, bridgeRan bool) error {
	dailyOn := !d.opts.Phases.Skip(PhaseCategoryDaily)
	sellersOn := !d.opts.Phases.Skip(PhaseCategorySellers)
	if !dailyOn && !sellersOn {
		d.progress("🗂 C3 пропущен (фазы category_daily и category_sellers отключены набором)")
		if len(d.opts.CategoryAllowlist) > 0 {
			d.progress("⚠️ category_allowlist не применяется: C3 скипнут набором (%d путей проигнорировано)", len(d.opts.CategoryAllowlist))
		}
		return nil
	}

	var focus []CategoryFocus
	if bridgeRan {
		focus = focusFromBridge(state.bridge, d.opts.MaxCategories)
	} else {
		var err error
		focus, err = d.writer.LoadFocusCategories(ctx, d.opts.MaxCategories)
		if err != nil {
			return fmt.Errorf("фокус категорий: %w", err)
		}
		if d.opts.Phases.Skip(PhaseNicheCategories) {
			d.progress("⚠️ C3: мост не качался этим прогоном — доли за snapshot_date недоступны (знаменатель появится при прогоне с мостом)")
		} else {
			d.progress("⚠️ C3: мост не дал срезов (все пути с ошибками) — доли за snapshot_date недоступны")
		}
	}
	var added int
	focus, added = appendCategoryAllowlist(focus, d.opts.CategoryAllowlist)
	if added > 0 {
		d.progress("🗂 C3: allow-list +%d категорий сверх топа (Weight=0)", added)
	}
	if d.opts.LimitCategories > 0 && len(focus) > d.opts.LimitCategories {
		d.progress("🗂 C3: смоук — первые %d категорий из %d", d.opts.LimitCategories, len(focus))
		focus = focus[:d.opts.LimitCategories]
	}
	if len(focus) == 0 {
		d.progress("🗂 C3: фокус пуст (мост не заполнен и allow-list не задан) — C3 пропущен")
		return nil
	}
	d.logFocusOutsideDict(state, focus)

	bridged := make(map[string]bool, len(state.bridge))
	for _, b := range state.bridge {
		bridged[b.path] = true
	}
	for i, f := range focus {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.FromAllowlist {
			d.progress("🗂 C3: [%d/%d] %s (allow-list, Weight=0)", i+1, len(focus), f.Path)
		} else {
			d.progress("🗂 C3: [%d/%d] %s (вес Σrevenue связей=%.0f)", i+1, len(focus), f.Path, f.Weight)
		}
		if bridgeRan && !bridged[f.Path] {
			d.progress("⚠️ C3: %q — среза моста за %s нет: доля недоступна (daily/sellers качаются)", f.Path, d2)
		}

		if dailyOn {
			rows, err := d.source.CategoryByDate(ctx, f.Path, d1, d2, CategoryGroupByWeek)
			if err != nil {
				res.addErr(fmt.Sprintf("категория %q: by_date: %v", f.Path, err))
				if isQuotaExhausted(err) {
					return err
				}
				continue
			}
			if len(rows) == 0 {
				d.progress("   category/by_date: 0 бакетов — строки не пишутся, старое не удаляется")
			} else {
				// CoverageDays/Window* заполнены Source; строки с coverage<=0
				// отбрасывает репозиторий (Downloader не пересчитывает).
				n, err := d.writer.SaveCategoryDaily(ctx, rows)
				if err != nil {
					return fmt.Errorf("save category_daily %q: %w", f.Path, err)
				}
				res.CategoryDailyRows += n
				d.progress("   category/by_date: %d бакетов (в БД затронуто %d)", len(rows), n)
			}
		}

		if sellersOn {
			rows, err := d.source.CategorySellers(ctx, f.Path, d1, d2)
			if err != nil {
				res.addErr(fmt.Sprintf("категория %q: sellers: %v", f.Path, err))
				if isQuotaExhausted(err) {
					return err
				}
				continue
			}
			switch {
			case len(rows) > CategorySellersCap:
				res.addErr(fmt.Sprintf("категория %q: sellers: %d строк при капе %d — контракт ручки изменился",
					f.Path, len(rows), CategorySellersCap))
			case len(rows) == 0:
				d.progress("   category/sellers: пустой ответ — срез не заменяю")
			default:
				n, err := d.writer.SaveCategorySellers(ctx, rows)
				if err != nil {
					return fmt.Errorf("save category_sellers %q: %w", f.Path, err)
				}
				res.CategorySellerRows += n
				d.progress("   category/sellers: %d продавцов", n)
			}
		}
	}
	return nil
}

// focusFromBridge строит фокус C3 из срезов моста этого прогона: вес
// Σrevenue связей категории, сортировка weight desc (tie — path), cap limit.
func focusFromBridge(bridge []categoryBridgeRow, limit int) []CategoryFocus {
	sorted := append([]categoryBridgeRow(nil), bridge...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].revenue != sorted[j].revenue {
			return sorted[i].revenue > sorted[j].revenue
		}
		return sorted[i].path < sorted[j].path
	})
	if limit > 0 && len(sorted) > limit {
		sorted = sorted[:limit]
	}
	out := make([]CategoryFocus, 0, len(sorted))
	for _, b := range sorted {
		out = append(out, CategoryFocus{Path: b.path, Weight: b.revenue})
	}
	return out
}

// appendCategoryAllowlist расширяет фокус C3 путями category_allowlist: пути,
// отсутствующие в топе по весу, добавляются В КОНЕЦ с Weight=0 и
// FromAllowlist=true (качаются теми же ручками в том же окне). Дедуп — внутри
// allow-list'а и против топа; пустые/пробельные пути игнорируются.
func appendCategoryAllowlist(focus []CategoryFocus, allowlist []string) ([]CategoryFocus, int) {
	if len(allowlist) == 0 {
		return focus, 0
	}
	seen := make(map[string]struct{}, len(focus)+len(allowlist))
	for _, f := range focus {
		seen[f.Path] = struct{}{}
	}
	added := 0
	for _, p := range allowlist {
		np := NormalizeCategoryPath(p)
		if np == "" {
			continue
		}
		if _, dup := seen[np]; dup {
			continue
		}
		seen[np] = struct{}{}
		focus = append(focus, CategoryFocus{Path: np, FromAllowlist: true})
		added++
	}
	return focus, added
}

// logFocusOutsideDict логирует фокус-пути, отсутствующие в справочнике
// категорий: /category/list не полная вселенная — пути НЕ отбрасываются.
func (d *Downloader) logFocusOutsideDict(state *categoryState, focus []CategoryFocus) {
	if len(state.dict) == 0 {
		return
	}
	var outside []string
	for _, f := range focus {
		if _, ok := state.dict[categoryDictKey(f.Path)]; !ok {
			outside = append(outside, f.Path)
		}
	}
	if len(outside) > 0 {
		d.progress("⚠️ C3: %d/%d фокус-путей вне справочника категорий — не отбрасываю: %s",
			len(outside), len(focus), strings.Join(outside, ", "))
	}
}

// resolveDate — d2 = вчера МСК, если в опциях пусто или «сегодня».
func (d *Downloader) resolveDate() string {
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	if d.opts.Date == "" || d.opts.Date == today {
		return shiftDate(today, -1)
	}
	return d.opts.Date
}

// finish пишет журнал и возвращает результат/ошибку.
// Статус журнала: failed — прогон прерван ошибкой (runErr); errors — прогон
// дошёл, но были ошибки ниш (main.go завершится с exit 1 — статус честный);
// ok — без ошибок. Журнал не должен врать «ok» при частичных ошибках.
func (d *Downloader) finish(ctx context.Context, start time.Time, res *DownloadResult, runErr error) (*DownloadResult, error) {
	status := "ok"
	errText := ""
	switch {
	case runErr != nil:
		status = "failed"
		errText = runErr.Error()
	case res.Errors > 0:
		status = "errors"
	}
	log := RunLog{
		StartedAt:          start.In(timeMoscow()).Format(time.RFC3339),
		FinishedAt:         time.Now().In(timeMoscow()).Format(time.RFC3339),
		SnapshotDate:       res.snapshotD2,
		WindowD1:           res.windowD1,
		WindowD2:           res.snapshotD2,
		PhaseSet:           d.opts.Phases.Label(),
		PhasesDisabled:     res.PhasesDisabled,
		NichesLoaded:       res.NichesLoaded,
		NichesFresh:        res.NichesFresh,
		NichesTotal:        res.NichesTotal,
		FocusedNiches:      res.FocusedNiches,
		BridgeRows:         res.BridgeRows,
		DailyRows:          res.DailyRows,
		ItemRows:           res.ItemRows,
		SellerRows:         res.SellerRows,
		KeywordRows:        res.KeywordRows,
		CategoryRows:       res.CategoryRows,
		CategoryNicheRows:  res.CategoryNicheRows,
		CategoryDailyRows:  res.CategoryDailyRows,
		CategorySellerRows: res.CategorySellerRows,

		KeywordWords:            res.KeywordWords,
		KeywordFreqRows:         res.KeywordFreqRows,
		ItemKeywordSkus:         res.ItemKeywordSkus,
		ItemKeywordRows:         res.ItemKeywordRows,
		ItemKeywordPositionRows: res.ItemKeywordPositionRows,

		Errors: res.Errors,
		Status: status,
		Error:  errText,
	}
	// Ошибка журнала не должна маскировать основную ошибку прогона. ctx
	// вызывающего (contextcheck), но WithoutCancel: журнал обязан записаться
	// даже при отмене (квота/сигнал) — values сохраняются, отмена снимается.
	if err := d.writer.SaveRun(context.WithoutCancel(ctx), log); err != nil && runErr == nil {
		return res, fmt.Errorf("save run log: %w", err)
	}
	return res, runErr
}

// addErr копит ошибку ниши (честный FAIL при Errors > 0), хранит первые 20.
func (r *DownloadResult) addErr(msg string) {
	r.Errors++
	if len(r.ErrMessages) < 20 {
		r.ErrMessages = append(r.ErrMessages, msg)
	}
}

// dedupKeywordRows дедуплицирует фразы по word (ниша/снапшот внутри вызова
// фиксированы) и отдельно считает пустые (пробельные) word. Сохраняется
// ПЕРВОЕ вхождение — детерминированное правило по порядку ответа: live API
// сортирует count desc, но сортировка не контракт спеки, поэтому first-wins
// = детерминизм, а не гарантия «первое = максимум»; расхождение вскрывается
// через dups (addErr). Пустые word отбрасываются: иначе такой ответ заменил
// бы снапшот пустым набором.
func dedupKeywordRows(rows []NicheKeywordRow) (uniq []NicheKeywordRow, dups, blanks int) {
	seen := make(map[string]bool, len(rows))
	uniq = make([]NicheKeywordRow, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Word) == "" {
			blanks++
			continue
		}
		if seen[row.Word] {
			dups++
			continue
		}
		seen[row.Word] = true
		uniq = append(uniq, row)
	}
	return uniq, dups, blanks
}

// topKeywords возвращает топ-TopKeywords фраз по count desc. Live выдача уже
// отсортирована, но это не контракт спеки — сортируем локально как страховку;
// sort.SliceStable — детерминированный порядок у равных count (эталон WB).
func (d *Downloader) topKeywords(rows []NicheKeywordRow) []NicheKeywordRow {
	if len(rows) > d.opts.TopKeywords {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Count > rows[j].Count })
		rows = rows[:d.opts.TopKeywords]
	}
	return rows
}

func (d *Downloader) progress(format string, args ...any) {
	if d.opts.OnProgress != nil {
		d.opts.OnProgress(format, args...)
	}
}

// shiftDate прибавляет delta дней к дате YYYY-MM-DD.
func shiftDate(date string, delta int) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, delta).Format("2006-01-02")
}

// timeMoscow — часовой пояс МСК.
func timeMoscow() *time.Location {
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return time.FixedZone("MSK", 3*3600)
	}
	return loc
}
