package mpstats

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// Downloader — движок прогона рыночного среза предметов.
type Downloader struct {
	source Source
	writer Writer
	opts   DownloadOptions
}

// NewDownloader создаёт загрузчик; нормализует опции (даты, окна, лимиты).
func NewDownloader(source Source, writer Writer, opts DownloadOptions) (*Downloader, error) {
	if opts.WindowDays <= 0 {
		opts.WindowDays = 28
	}
	if opts.WindowDays < 2 {
		return nil, fmt.Errorf("window_days=%d: минимум 2 (d1=d2 не подтверждён спекой)", opts.WindowDays)
	}
	if opts.TopItems <= 0 || opts.TopItems > PageSizeMax {
		opts.TopItems = PageSizeMax
	}
	if opts.TopKeywords <= 0 {
		opts.TopKeywords = 1000
	}
	if opts.TopKeywords > KeywordsCap {
		opts.TopKeywords = KeywordsCap
	}
	if opts.SubjectTTLDays <= 0 {
		opts.SubjectTTLDays = 7
	}

	// Дата снапшота: пусто или сегодня → вчера («сегодня» у MPStats не готово).
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	if opts.Date == "" || opts.Date == today {
		if opts.Date == today {
			// Вызывающий явно попросил сегодня — сдвигаем с предупреждением.
			fmt.Fprintln(os.Stderr, "mpstats: дата снапшота «сегодня» сдвинута на вчера (данные за сегодня не готовы)")
		}
		opts.Date = time.Now().In(timeMoscow()).AddDate(0, 0, -1).Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", opts.Date); err != nil {
		return nil, fmt.Errorf("date %q: %w", opts.Date, err)
	}
	return &Downloader{source: source, writer: writer, opts: opts}, nil
}

// Run выполняет прогон:
//
//		фаза A — справочник предметов (если протух по TTL или RefreshSubjects);
//		матчинг — наши subject_name (public.cards) ↔ предметы MPStats
//		          (последнее звено « / », регистронезависимо; коллизии — ambiguous,
//	          решает subject_overrides);
//		фаза B — по каждому сматченному предмету: by_date (окно 28д) + items
//	          (топ-500) + sellers (топ-200 продавцов, кап ручки) + keywords
//	          (топ-фразы по count, кап ручки 5000, локальная сортировка).
//
// Ошибки отдельных предметов не роняют прогон (Errors++, продолжаем);
// ErrQuotaExhausted — фатален (дневная квота). DryRun скачивает, но не пишет.
func (d *Downloader) Run(ctx context.Context) (*DownloadResult, error) {
	start := time.Now()
	res := &DownloadResult{}

	d2 := d.opts.Date
	d1 := shiftDate(d2, -(d.opts.WindowDays - 1))
	d.progress("📅 Окно среза: %s → %s (fbs=1, снапшот=%s)", d1, d2, d2)

	// Фаза A: справочник.
	subjects, fetched, fresh, err := d.ensureSubjects(ctx)
	if err != nil {
		return res, err
	}
	res.SubjectsLoaded = fetched
	res.SubjectsFresh = fresh
	d.progress("📚 Справочник: %d предметов (fresh=%v)", len(subjects), fresh)

	// Матчинг.
	cardSubjects, err := d.writer.ListCardSubjects(ctx)
	if err != nil {
		return res, fmt.Errorf("list card subjects: %w", err)
	}
	matches := matchSubjects(cardSubjects, subjects, d.opts.SubjectOverrides)
	for _, m := range matches {
		switch m.MatchType {
		case "auto", "override":
			res.Matched++
		case "ambiguous":
			res.Ambiguous++
		default:
			res.Unmatched++
		}
	}
	d.progress("🔗 Матчинг: %d наших предметов — matched=%d ambiguous=%d unmatched=%d",
		len(cardSubjects), res.Matched, res.Ambiguous, res.Unmatched)
	for _, m := range matches {
		if m.MatchType == "unmatched" || m.MatchType == "ambiguous" {
			d.progress("   ⚠️  %s: %s %s", m.CardSubjectName, m.MatchType, m.Detail)
		}
	}
	if !d.opts.DryRun {
		if _, err := d.writer.SaveSubjectMatch(ctx, matches); err != nil {
			return res, fmt.Errorf("save subject match: %w", err)
		}
	}

	// Фаза B: срезы по предметам.
	todo := make([]SubjectMatch, 0, res.Matched)
	for _, m := range matches {
		if m.MpSubjectID != 0 {
			todo = append(todo, m)
		}
	}
	if d.opts.LimitSubjects > 0 && len(todo) > d.opts.LimitSubjects {
		todo = todo[:d.opts.LimitSubjects]
		d.progress("🔬 Смоук-режим: первые %d предметов из %d", d.opts.LimitSubjects, res.Matched)
	}

	var fatalErr error
	for i, m := range todo {
		if ctx.Err() != nil {
			res.Duration = time.Since(start)
			return res, ctx.Err()
		}
		d.progress("📦 [%d/%d] %s → id=%d", i+1, len(todo), m.CardSubjectName, m.MpSubjectID)

		daily, err := d.source.SubjectByDate(ctx, m.MpSubjectID, d1, d2)
		if err != nil {
			res.Errors++
			if fatalErr = d.handleSubjectErr(err); fatalErr != nil {
				break
			}
			d.progress("   ❌ by_date: %v", err)
			continue
		}
		if !d.opts.DryRun && len(daily) > 0 {
			if _, err := d.writer.SaveSubjectDaily(ctx, daily); err != nil {
				res.Errors++
				d.progress("   ❌ save daily: %v", err)
				if fatalErr = d.handleSubjectErr(err); fatalErr != nil {
					break
				}
				continue
			}
		}
		res.DailyRows += len(daily)

		items, err := d.source.SubjectItems(ctx, m.MpSubjectID, d1, d2, d.opts.TopItems)
		if err != nil {
			res.Errors++
			if fatalErr = d.handleSubjectErr(err); fatalErr != nil {
				break
			}
			d.progress("   ❌ items: %v", err)
			continue
		}
		if !d.opts.DryRun && len(items.Rows) > 0 {
			if _, err := d.writer.SaveSubjectItems(ctx, items.Rows); err != nil {
				res.Errors++
				d.progress("   ❌ save items: %v", err)
				if fatalErr = d.handleSubjectErr(err); fatalErr != nil {
					break
				}
				continue
			}
		}
		res.ItemRows += len(items.Rows)

		sellers, err := d.source.SubjectSellers(ctx, m.MpSubjectID, d1, d2)
		if err != nil {
			res.Errors++
			if fatalErr = d.handleSubjectErr(err); fatalErr != nil {
				break
			}
			d.progress("   ❌ sellers: %v", err)
			continue
		}
		if !d.opts.DryRun && len(sellers) > 0 {
			if _, err := d.writer.SaveSubjectSellers(ctx, sellers); err != nil {
				res.Errors++
				d.progress("   ❌ save sellers: %v", err)
				if fatalErr = d.handleSubjectErr(err); fatalErr != nil {
					break
				}
				continue
			}
		}
		res.SellerRows += len(sellers)

		keywords, err := d.source.SubjectKeywords(ctx, m.MpSubjectID, d1, d2)
		if err != nil {
			res.Errors++
			if fatalErr = d.handleSubjectErr(err); fatalErr != nil {
				break
			}
			d.progress("   ❌ keywords: %v", err)
			continue
		}
		keywords = d.topKeywords(keywords)
		d.progress("   🔑 keywords: %d фраз (топ-%d по count)", len(keywords), d.opts.TopKeywords)
		if !d.opts.DryRun && len(keywords) > 0 {
			if _, err := d.writer.SaveSubjectKeywords(ctx, keywords); err != nil {
				res.Errors++
				d.progress("   ❌ save keywords: %v", err)
				if fatalErr = d.handleSubjectErr(err); fatalErr != nil {
					break
				}
				continue
			}
		}
		res.KeywordRows += len(keywords)
	}

	res.Duration = time.Since(start)
	return res, fatalErr
}

// topKeywords возвращает топ-TopKeywords фраз по count desc. Порядок выдачи
// ручки не частотный (блоки кластеров повторяются, kb/47) — сортируем локально;
// sort.SliceStable — детерминированный порядок у равных count.
func (d *Downloader) topKeywords(rows []KeywordRow) []KeywordRow {
	if len(rows) > d.opts.TopKeywords {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Count > rows[j].Count })
		rows = rows[:d.opts.TopKeywords]
	}
	return rows
}

// ensureSubjects возвращает справочник для матчинга: перекачивает, если
// протух по TTL (или RefreshSubjects), иначе читает из БД.
// Второе значение — сколько строк перекачано в этом прогоне (0, если читали БД).
func (d *Downloader) ensureSubjects(ctx context.Context) ([]SubjectRow, int, bool, error) {
	freshSince := time.Now().Add(-time.Duration(d.opts.SubjectTTLDays) * 24 * time.Hour)
	fresh, err := d.writer.SubjectsFreshSince(ctx, freshSince)
	if err != nil {
		return nil, 0, false, fmt.Errorf("subjects freshness: %w", err)
	}
	if fresh && !d.opts.RefreshSubjects {
		rows, err := d.writer.LoadSubjects(ctx)
		if err != nil {
			return nil, 0, true, fmt.Errorf("load subjects: %w", err)
		}
		return rows, 0, true, nil
	}

	// Перекачка: страницы по 500 до total.
	var all []SubjectRow
	total := 0
	for startRow := 0; ; startRow += PageSizeMax {
		if ctx.Err() != nil {
			return nil, 0, false, ctx.Err()
		}
		page, err := d.source.ListSubjectsPage(ctx, startRow, startRow+PageSizeMax)
		if err != nil {
			return nil, 0, false, err
		}
		total = page.Total
		all = append(all, page.Rows...)
		d.progress("📚 справочник: %d/%d", len(all), total)
		if len(page.Rows) == 0 || len(all) >= total {
			break
		}
	}
	if !d.opts.DryRun && len(all) > 0 {
		if _, err := d.writer.SaveSubjects(ctx, all); err != nil {
			return nil, 0, false, fmt.Errorf("save subjects: %w", err)
		}
	}
	return all, len(all), false, nil
}

// handleSubjectErr классифицирует ошибку: квота — фатальна, прочее — продолжаем.
func (d *Downloader) handleSubjectErr(err error) error {
	if errors.Is(err, ErrQuotaExhausted) {
		return fmt.Errorf("прогон остановлен: %w", err)
	}
	return nil
}

// matchSubjects строит матчинг: авто по ключу (последнее звено « / », верхний
// регистр), override из конфига главнее, неоднозначности — ambiguous.
func matchSubjects(cardSubjects []string, subjects []SubjectRow, overrides map[string]int64) []SubjectMatch {
	byKey := make(map[string][]SubjectRow)
	for _, s := range subjects {
		k := MatchKey(s.Name)
		if k == "" {
			continue
		}
		byKey[k] = append(byKey[k], s)
	}

	result := make([]SubjectMatch, 0, len(cardSubjects))
	sorted := append([]string(nil), cardSubjects...)
	sort.Strings(sorted)
	for _, name := range sorted {
		m := SubjectMatch{CardSubjectName: name, MatchType: "unmatched"}
		key := MatchKey(name)

		if id, ok := overrides[name]; ok {
			m.MpSubjectID = id
			m.MatchType = "override"
			for _, s := range subjects {
				if s.ID == id {
					m.MpSubjectName = s.Name
					break
				}
			}
			if m.MpSubjectName == "" {
				m.Detail = fmt.Sprintf("override id=%d не найден в справочнике", id)
			}
			result = append(result, m)
			continue
		}

		switch cands := byKey[key]; len(cands) {
		case 0:
			result = append(result, m)
		case 1:
			m.MpSubjectID = cands[0].ID
			m.MpSubjectName = cands[0].Name
			m.MatchType = "auto"
			result = append(result, m)
		default:
			ids := make([]string, len(cands))
			for i, c := range cands {
				ids[i] = fmt.Sprintf("%d:%s", c.ID, c.Name)
			}
			m.MatchType = "ambiguous"
			m.Detail = strings.Join(ids, ", ")
			result = append(result, m)
		}
	}
	return result
}

func (d *Downloader) progress(format string, args ...any) {
	if d.opts.OnProgress != nil {
		d.opts.OnProgress(fmt.Sprintf(format, args...))
	}
}

// shiftDate сдвигает дату YYYY-MM-DD на delta дней.
func shiftDate(date string, delta int) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, delta).Format("2006-01-02")
}

// timeMoscow — рабочая таймзона конвейера (МСК).
func timeMoscow() *time.Location {
	if loc, err := time.LoadLocation("Europe/Moscow"); err == nil {
		return loc
	}
	return time.UTC
}
