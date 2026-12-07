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
	if opts.MaxCategories <= 0 {
		opts.MaxCategories = 200
	}
	if opts.CategoriesTTLDays <= 0 {
		opts.CategoriesTTLDays = 7
	}
	if opts.SubjectCategoriesTTLDays <= 0 {
		opts.SubjectCategoriesTTLDays = 7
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
//	          (топ-фразы по count, кап ручки 5000, локальная сортировка);
//		фаза C — категорийный rollup (P4): C1 справочник /category/list (TTL)
//	          + перестройка промо-алиасов локально; C2 мост /subject/categories
//	          по сматченным предметам (TTL, полный список, история срезов);
//	          C3 фокус-цикл /category/by_date + /category/sellers по
//	          ≤max_categories категориям с весом Σrevenue связей (фокус — из
//	          последнего среза моста в БД).
//
// Фазы B/C управляются реестром Phases (P4.1): гейт каждой фазы стоит ДО
// первого HTTP-запроса фазы (экономия квоты — суть механизма). Фаза A —
// не фаза, исполняется всегда. Итог прогона пишется в журнал mpstats_runs
// (SaveRun; ошибка записи не роняет прогон).
//
// Ошибки отдельных предметов/категорий не роняют прогон (Errors++, продолжаем);
// ErrQuotaExhausted — фатален (дневная квота). DryRun скачивает, но не пишет
// (фокус C3 при DryRun пуст — мост не писался, справочник качается без записи;
// журнал прогона при DryRun тоже не пишется).
func (d *Downloader) Run(ctx context.Context) (*DownloadResult, error) {
	start := time.Now()
	res, err := d.run(ctx)
	res.Duration = time.Since(start)
	d.saveRun(ctx, start, res, err)
	return res, err
}

// run — тело прогона (без записи журнала; Run оборачивает).
func (d *Downloader) run(ctx context.Context) (*DownloadResult, error) {
	res := &DownloadResult{}
	res.PhasesDisabled = d.opts.Phases.Disabled()
	res.phases = d.opts.Phases.Label()

	d2 := d.opts.Date
	d1 := shiftDate(d2, -(d.opts.WindowDays - 1))
	res.windowD1, res.windowD2 = d1, d2
	d.progress("📅 Окно среза: %s → %s (fbs=1, снапшот=%s, phases=%s)", d1, d2, d2, d.opts.Phases.Label())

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

	// Вся четвёрка B-фаз скипнута набором — цикл по предметам не нужен вовсе
	// (255 предметов × 0 ручек; C2 мост всё равно использует todo).
	var fatalErr error
	bAllSkipped := d.opts.Phases.Skip(PhaseSubjectsByDate) && d.opts.Phases.Skip(PhaseItems) &&
		d.opts.Phases.Skip(PhaseSellers) && d.opts.Phases.Skip(PhaseKeywords)
	if bAllSkipped {
		d.progress("📦 Фаза B пропущена целиком (набор %s: %s)",
			d.opts.Phases.Label(), strings.Join(res.PhasesDisabled, ", "))
	} else {
		for i, m := range todo {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			d.progress("📦 [%d/%d] %s → id=%d", i+1, len(todo), m.CardSubjectName, m.MpSubjectID)

			if !d.opts.Phases.Skip(PhaseSubjectsByDate) {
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
			}

			if !d.opts.Phases.Skip(PhaseItems) {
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
			}

			if !d.opts.Phases.Skip(PhaseSellers) {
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
			}

			if !d.opts.Phases.Skip(PhaseKeywords) {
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
		}
	}

	// Фаза C: категорийный rollup — только если фаза B не остановлена квотой.
	if fatalErr == nil {
		if cErr := d.runCategoryPhase(ctx, d1, d2, todo, res); cErr != nil {
			fatalErr = cErr
		}
	}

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

// runCategoryPhase — фаза C (P4, категорийный rollup, kb/48): после цикла
// предметов. C1 — справочник категорий (TTL) + перестройка промо-алиасов
// (локально, 0 запросов API); C2 — мост «предмет → его категории» (TTL,
// полный список, история срезов); C3 — фокус-цикл by_date+sellers по
// ≤max_categories категориям с весом Σrevenue связей последнего среза моста
// (эвристика ВЫБОРА набора, не хранимая метрика — V3 аудита). Фазы
// управляются реестром Phases (P4.1): categories_list / subject_categories /
// category_daily / category_sellers — гейт ДО первого запроса фазы
// (TTL-гейты внутри). Ошибки отдельных предметов/категорий не роняют прогон
// (Errors++); квота фатальна.
func (d *Downloader) runCategoryPhase(ctx context.Context, d1, d2 string, todo []SubjectMatch, res *DownloadResult) error {
	// C1: справочник категорий.
	if d.opts.Phases.Skip(PhaseCategoriesList) {
		d.progress("🗂 C1 пропущен (фаза categories_list отключена набором)")
	} else {
		freshSince := time.Now().Add(-time.Duration(d.opts.CategoriesTTLDays) * 24 * time.Hour)
		fresh, err := d.writer.CategoriesFreshSince(ctx, freshSince)
		if err != nil {
			return fmt.Errorf("categories freshness: %w", err)
		}
		if fresh {
			res.PhasesTTLSkipped = append(res.PhasesTTLSkipped, string(PhaseCategoriesList))
			d.progress("🗂 C1: справочник категорий свеж (TTL %dд) — не перекачиваю", d.opts.CategoriesTTLDays)
		} else {
			rows, err := d.source.CategoryList(ctx, d2)
			if err != nil {
				if fatal := d.handleSubjectErr(err); fatal != nil {
					return fatal
				}
				res.Errors++
				d.progress("   ❌ category/list: %v (C1 пропущен, алиасы не перестраиваю)", err)
			} else {
				d.progress("🗂 C1: справочник категорий: %d путей", len(rows))
				if !d.opts.DryRun && len(rows) > 0 {
					if _, err := d.writer.SaveCategories(ctx, rows); err != nil {
						res.Errors++
						d.progress("   ❌ save categories: %v", err)
					} else {
						res.CategoryRows += len(rows)
						// Перестройка промо-алиасов после словаря (локально, 0 запросов).
						aliases, aErr := d.deriveAliases(ctx)
						if aErr != nil {
							res.Errors++
							d.progress("   ❌ derive aliases: %v", aErr)
						} else if len(aliases) > 0 {
							if _, err := d.writer.SaveCategoryAliases(ctx, aliases); err != nil {
								res.Errors++
								d.progress("   ❌ save aliases: %v", err)
							} else {
								res.CategoryAliasRows += len(aliases)
								d.progress("🔀 C1: промо-алиасы: %d (суффикс-матч по словарю)", len(aliases))
							}
						}
					}
				} else if d.opts.DryRun {
					res.CategoryRows += len(rows)
				}
			}
		}
	}

	// C2: мост «предмет → его категории» (история срезов).
	if d.opts.Phases.Skip(PhaseSubjectCategories) {
		d.progress("🔗 C2 пропущен (фаза subject_categories отключена набором)")
	} else {
		linkFreshSince := time.Now().Add(-time.Duration(d.opts.SubjectCategoriesTTLDays) * 24 * time.Hour)
		linkFresh, err := d.writer.SubjectCategoriesFreshSince(ctx, linkFreshSince)
		if err != nil {
			return fmt.Errorf("subject_categories freshness: %w", err)
		}
		if linkFresh {
			res.PhasesTTLSkipped = append(res.PhasesTTLSkipped, string(PhaseSubjectCategories))
			d.progress("🔗 C2: мост предмет→категории свеж (TTL %dд) — не перекачиваю", d.opts.SubjectCategoriesTTLDays)
		} else {
			for i, m := range todo {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				d.progress("🔗 C2: [%d/%d] %s → id=%d", i+1, len(todo), m.CardSubjectName, m.MpSubjectID)
				rows, err := d.source.SubjectCategories(ctx, m.MpSubjectID, d1, d2)
				if err != nil {
					if fatal := d.handleSubjectErr(err); fatal != nil {
						return fatal
					}
					res.Errors++
					d.progress("   ❌ subject/categories: %v", err)
					continue
				}
				rows = rankSubjectCategories(rows)
				if !d.opts.DryRun && len(rows) > 0 {
					if _, err := d.writer.SaveSubjectCategories(ctx, rows); err != nil {
						res.Errors++
						d.progress("   ❌ save subject_categories: %v", err)
						continue
					}
				}
				res.SubjectCategoryRows += len(rows)
			}
		}
	}

	// C3: фокус-цикл by_date + sellers — независимые гейты category_daily и
	// category_sellers (P4.1); обе скипнуты — цикл не нужен вовсе. Разлучить
	// пару одним skip'ом нельзя — резолвер отвергает такой набор fail-fast
	// (P4.2, F1 kb/49).
	if d.opts.Phases.Skip(PhaseCategoryDaily) && d.opts.Phases.Skip(PhaseCategorySellers) {
		d.progress("🗂 C3 пропущен (фазы category_daily и category_sellers отключены набором)")
		// Allow-list без C3 не применяется — молча съесть его нельзя
		// (аудит kb/51 N2): владелец должен видеть, что пути проигнорированы.
		if len(d.opts.CategoryAllowlist) > 0 {
			d.progress("⚠️ allow-list не применяется: C3 скипнут набором (%d путей проигнорировано)", len(d.opts.CategoryAllowlist))
		}
		return nil
	}
	focus, err := d.writer.LoadFocusCategories(ctx, d.opts.MaxCategories)
	if err != nil {
		return fmt.Errorf("focus categories: %w", err)
	}
	// Allow-list (P4.2): фокус C3 = топ-N ∪ allow-list. Пути allow-list'а,
	// не вошедшие в топ по весу моста, добавляются В КОНЕЦ с Weight=0 —
	// качаются теми же ручками в том же окне d1-d2 (спаренность F1
	// сохраняется автоматически). Дедуп: внутри allow-list'а и против топа.
	// Опечатка пути — НЕ ошибка: качаются 2 запроса, logFocusOutsideDict
	// предупредит о пути вне словаря (см. ниже).
	var allowlistAdded int
	focus, allowlistAdded = appendAllowlist(focus, d.opts.CategoryAllowlist)
	if allowlistAdded > 0 {
		d.progress("🗂 C3: allow-list +%d категорий сверх топ-%d (Weight=0, P4.2)", allowlistAdded, len(focus)-allowlistAdded)
	}
	if len(focus) == 0 {
		d.progress("🗂 C3: фокус-набор пуст (мост не заполнен и allow-list не задан) — цикл пропущен")
		return nil
	}
	d.logFocusOutsideDict(ctx, focus)
	for i, f := range focus {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.FromAllowlist {
			d.progress("🗂 C3: [%d/%d] %s (allow-list, Weight=0)", i+1, len(focus), f.Path)
		} else {
			d.progress("🗂 C3: [%d/%d] %s (вес Σrevenue связей=%.0f)", i+1, len(focus), f.Path, f.Weight)
		}

		if !d.opts.Phases.Skip(PhaseCategoryDaily) {
			daily, err := d.source.CategoryByDate(ctx, f.Path, d1, d2)
			if err != nil {
				if fatal := d.handleSubjectErr(err); fatal != nil {
					return fatal
				}
				res.Errors++
				d.progress("   ❌ category/by_date: %v", err)
				continue
			}
			if !d.opts.DryRun && len(daily) > 0 {
				if _, err := d.writer.SaveCategoryDaily(ctx, daily); err != nil {
					res.Errors++
					d.progress("   ❌ save category daily: %v", err)
					continue
				}
			}
			res.CategoryDailyRows += len(daily)
		}

		if !d.opts.Phases.Skip(PhaseCategorySellers) {
			sellers, err := d.source.CategorySellers(ctx, f.Path, d1, d2)
			if err != nil {
				if fatal := d.handleSubjectErr(err); fatal != nil {
					return fatal
				}
				res.Errors++
				d.progress("   ❌ category/sellers: %v", err)
				continue
			}
			if !d.opts.DryRun && len(sellers) > 0 {
				if _, err := d.writer.SaveCategorySellers(ctx, sellers); err != nil {
					res.Errors++
					d.progress("   ❌ save category sellers: %v", err)
					continue
				}
			}
			res.CategorySellerRows += len(sellers)
		}
	}
	return nil
}

// saveRun пишет строку журнала mpstats_runs в конце прогона (любой исход;
// DryRun не пишет). Контекст отвязан от родителя (context.WithoutCancel):
// статус interrupted обязан попадать в журнал даже при отмене прогона
// (ctrl-c/таймаут). Ошибка записи НЕ роняет прогон — только лог прогресса.
// Срезы фаз (P4.2) собираются ДО SaveRun в том же ctx — попадают в ту же
// строку; ошибка сбора тоже не фатальна (журнал пишется без срезов).
func (d *Downloader) saveRun(parent context.Context, start time.Time, res *DownloadResult, runErr error) {
	if d.opts.DryRun {
		return
	}
	log := runLogFrom(start, res, runErr)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
	defer cancel()
	if snaps, err := d.writer.LoadPhaseSnapshots(ctx); err != nil {
		d.progress("⚠️ срезы фаз не собраны (журнал без phase_snapshots): %v", err)
	} else if len(snaps) > 0 {
		log.PhaseSnapshots = snaps
	}
	if err := d.writer.SaveRun(ctx, log); err != nil {
		d.progress("⚠️ журнал mpstats_runs не записан: %v", err)
	}
}

// appendAllowlist расширяет фокус-набор C3 путями allow-list'а (P4.2): пути,
// отсутствующие в топе по весу моста, добавляются В КОНЕЦ с Weight=0 и
// FromAllowlist=true — качаются теми же ручками в том же окне (F1 цел).
// Возвращает расширенный набор и число добавленных категорий. Дедуп —
// внутри allow-list'а и против топа; пустые/пробельные пути игнорируются.
func appendAllowlist(focus []CategoryFocus, allowlist []string) ([]CategoryFocus, int) {
	if len(allowlist) == 0 {
		return focus, 0
	}
	seen := make(map[string]struct{}, len(focus)+len(allowlist))
	for _, f := range focus {
		seen[f.Path] = struct{}{}
	}
	added := 0
	for _, p := range allowlist {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		focus = append(focus, CategoryFocus{Path: p, FromAllowlist: true})
		added++
	}
	return focus, added
}

// runLogFrom собирает RunLog из результата прогона. Статус: interrupted —
// прогон отменён (ctx.Err), failed — фатальная ошибка (квота/сеть), errors —
// были ошибки строк (прогон дошёл до конца), ok — чисто.
func runLogFrom(start time.Time, res *DownloadResult, runErr error) RunLog {
	status := "ok"
	switch {
	case runErr != nil && (errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded)):
		status = "interrupted"
	case runErr != nil:
		status = "failed"
	case res.Errors > 0:
		status = "errors"
	}
	return RunLog{
		StartedAt:        start,
		FinishedAt:       time.Now(),
		PhaseSet:         res.phases,
		D1:               res.windowD1,
		D2:               res.windowD2,
		Status:           status,
		Subjects:         res.SubjectsLoaded,
		DailyRows:        res.DailyRows,
		ItemRows:         res.ItemRows,
		SellerRows:       res.SellerRows,
		KeywordRows:      res.KeywordRows,
		Categories:       res.CategoryRows,
		SubjectsLink:     res.SubjectCategoryRows,
		CatDaily:         res.CategoryDailyRows,
		CatSellers:       res.CategorySellerRows,
		Aliases:          res.CategoryAliasRows,
		Errors:           res.Errors,
		DurationSec:      int(res.Duration.Seconds()),
		PhasesDisabled:   res.PhasesDisabled,
		PhasesTTLSkipped: res.PhasesTTLSkipped,
	}
}

// logFocusOutsideDict логирует фокус-пути, отсутствующие в справочнике
// /category/list: ~6-8% путей связок — витрины вне товарного дерева (аудит
// V2, kb/48). Пути НЕ отбрасываются — категория может жить в by_date/sellers.
func (d *Downloader) logFocusOutsideDict(ctx context.Context, focus []CategoryFocus) {
	paths, err := d.writer.LoadCategoryPaths(ctx)
	if err != nil {
		d.progress("⚠️ C3: справочник не прочитан для сверки фокуса: %v", err)
		return
	}
	dict := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		dict[p] = struct{}{}
	}
	var outside []string
	for _, f := range focus {
		if _, ok := dict[f.Path]; !ok {
			outside = append(outside, f.Path)
		}
	}
	if len(outside) > 0 {
		d.progress("⚠️ C3: %d/%d фокус-путей вне справочника /category/list (витрины, аудит V2) — НЕ отбрасываю: %s",
			len(outside), len(focus), strings.Join(outside, ", "))
	}
}

// rankSubjectCategories пересортирует связки предмета по revenue desc и
// назначает Rank (1 = самая доходная). Порядок выдачи /subject/categories не
// документирован (по пробам совпадает с revenue desc — не полагаемся).
func rankSubjectCategories(rows []SubjectCategoryRow) []SubjectCategoryRow {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Revenue > rows[j].Revenue })
	for i := range rows {
		rows[i].Rank = i + 1
	}
	return rows
}

// deriveAliases перестраивает промо-алиасы: наибольший суффикс каждого
// distinct промо-пути из mpstats_subject_items.raw->>'category',
// присутствующий в словаре mpstats_categories (Требование 3-б issue #1).
// Чисто локально, 0 запросов API; raw предметов не меняется.
func (d *Downloader) deriveAliases(ctx context.Context) ([]CategoryAliasRow, error) {
	promo, err := d.writer.LoadPromoCategoryPaths(ctx)
	if err != nil {
		return nil, fmt.Errorf("load promo paths: %w", err)
	}
	if len(promo) == 0 {
		return nil, nil
	}
	paths, err := d.writer.LoadCategoryPaths(ctx)
	if err != nil {
		return nil, fmt.Errorf("load category dict: %w", err)
	}
	dict := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		dict[p] = struct{}{}
	}
	sort.Strings(promo) // детерминированный порядок
	rows := make([]CategoryAliasRow, 0, len(promo))
	for _, p := range promo {
		rows = append(rows, CategoryAliasRow{PromoPath: p, CleanPath: matchCategoryAlias(p, dict)})
	}
	return rows, nil
}

// matchCategoryAlias возвращает наибольший суффикс промо-пути, присутствующий
// в словаре категорий (по сегментам «/», от полного пути к последнему
// сегменту), или "" — чистого соответствия нет (в БД пишется NULL).
// «Акции/Женщинам/Джинсы» → «Женщинам/Джинсы»; путь уже из словаря → сам себя.
func matchCategoryAlias(promoPath string, dict map[string]struct{}) string {
	segments := strings.Split(promoPath, "/")
	for i := 0; i < len(segments); i++ {
		cand := strings.Join(segments[i:], "/")
		if _, ok := dict[cand]; ok {
			return cand
		}
	}
	return ""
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
