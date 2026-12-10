package mpstatsozon

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Downloader исполняет прогон Ozon-ветки MPStats (этапы O1–O3).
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
		d.progress("фокус пуст — прогон завершён (только справочник)")
		return d.finish(ctx, start, res, nil)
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
				}
				d.progress("ниша %d: %d фраз (из %d выданных, топ-%d по count)",
					nicheID, len(kws), len(rows), d.opts.TopKeywords)
			}
		}
	}

	return d.finish(ctx, start, res, nil)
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
		StartedAt:      start.In(timeMoscow()).Format(time.RFC3339),
		FinishedAt:     time.Now().In(timeMoscow()).Format(time.RFC3339),
		SnapshotDate:   res.snapshotD2,
		WindowD1:       res.windowD1,
		WindowD2:       res.snapshotD2,
		PhaseSet:       d.opts.Phases.Label(),
		PhasesDisabled: res.PhasesDisabled,
		NichesLoaded:   res.NichesLoaded,
		NichesFresh:    res.NichesFresh,
		NichesTotal:    res.NichesTotal,
		FocusedNiches:  res.FocusedNiches,
		BridgeRows:     res.BridgeRows,
		DailyRows:      res.DailyRows,
		ItemRows:       res.ItemRows,
		SellerRows:     res.SellerRows,
		KeywordRows:    res.KeywordRows,
		Errors:         res.Errors,
		Status:         status,
		Error:          errText,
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
