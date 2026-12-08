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
	// Блок D (P5): дефолты из плана §5.
	if opts.KeywordSeedTopPerSubject <= 0 {
		opts.KeywordSeedTopPerSubject = 3
	}
	if opts.KeywordsMaxWords <= 0 {
		opts.KeywordsMaxWords = 600
	}
	if opts.KeywordFrequencyTTLDays <= 0 {
		opts.KeywordFrequencyTTLDays = 7
	}
	if opts.ItemKeywordsTopSKUs <= 0 {
		opts.ItemKeywordsTopSKUs = 200
	}
	if opts.ItemKeywordsMaxPages <= 0 {
		opts.ItemKeywordsMaxPages = 2
	}
	if opts.ItemKeywordsTTLDays <= 0 {
		opts.ItemKeywordsTTLDays = 7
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
//	          последнего среза моста в БД);
//		фаза D — семантика поиска (P5, kb/54): D1 /keywords/frequency по seed'у
//	          watchlist ∪ топ-K слов предметов (TTL per word); D2 /items/{nmId}/
//	          keywords по фокус-SKU топ-Σfor_pay (operational_sales) ∪ allow-list
//	          (TTL per SKU, страницы ≤max_pages по 500).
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

	// Фазы D (P5, kb/54): семантика поиска — частотность слов (D1) и
	// запросы/позиции фокус-SKU (D2). Только если прогон не упал квотой/сетью
	// выше — новые фазы не тащатся в падающий прогон (план §1).
	if fatalErr == nil {
		if dErr := d.runKeywordFrequencyPhase(ctx, res); dErr != nil {
			fatalErr = dErr
		}
	}
	if fatalErr == nil {
		if dErr := d.runItemKeywordsPhase(ctx, d1, d2, res); dErr != nil {
			fatalErr = dErr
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

// ============================================================================
// Фазы D (P5, kb/54): семантика поиска.
// ============================================================================

// runKeywordFrequencyPhase — фаза D1 keyword_frequency (план §2): ряд
// частотности слов. Seed = watchlist ∪ топ-K слов предметов из свежайшего
// снапшота P3 (round-robin кап — ниши не выкидываются); TTL per word ДО
// запросов; 1 запрос на слово. Ошибки отдельных слов не роняют прогон
// (Errors++), квота фатальна.
func (d *Downloader) runKeywordFrequencyPhase(ctx context.Context, res *DownloadResult) error {
	if d.opts.Phases.Skip(PhaseKeywordFrequency) {
		d.progress("🔤 D1 пропущена (фаза keyword_frequency отключена набором)")
		// Watchlist без фазы не применяется — молча съесть нельзя (паттерн
		// N2 аудита kb/51 у allow-list C3, план §4 кейс 11).
		if len(d.opts.KeywordsWatchlist) > 0 {
			d.progress("⚠️ keywords_watchlist/--allow-keyword не применяется: D1 скипнута набором (%d слов проигнорировано)",
				len(d.opts.KeywordsWatchlist))
		}
		return nil
	}

	seed, err := d.writer.LoadFrequencySeed(ctx, d.opts.KeywordSeedTopPerSubject)
	if err != nil {
		return fmt.Errorf("frequency seed: %w", err)
	}
	words := buildWordSeed(d.opts.KeywordsWatchlist, seed, d.opts.KeywordsMaxWords)
	if len(words) == 0 {
		d.progress("🔤 D1: seed пуст (нет снапшотов P3 и watchlist не задан) — фаза пропущена")
		return nil
	}

	// TTL per word: слово качается, если нет строки или MAX(fetched_at) < cutoff.
	cutoff := time.Now().Add(-time.Duration(d.opts.KeywordFrequencyTTLDays) * 24 * time.Hour)
	stale, err := d.writer.KeywordFrequencyStaleSince(ctx, words, cutoff)
	if err != nil {
		return fmt.Errorf("keyword frequency staleness: %w", err)
	}
	staleSet := make(map[string]bool, len(stale))
	for _, w := range stale {
		staleSet[w] = true
	}
	d.progress("🔤 D1: %d слов seed'а (топ-%d на предмет + watchlist), протухло по TTL %dд: %d",
		len(words), d.opts.KeywordSeedTopPerSubject, d.opts.KeywordFrequencyTTLDays, len(stale))

	done := 0 // числитель — обработанные протухшие слова (TTL-скипы не считаются)
	for _, w := range words {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !staleSet[w] {
			continue
		}
		done++
		d.progress("🔤 D1: [%d/%d] %q", done, len(stale), w)
		rows, err := d.source.KeywordFrequency(ctx, w)
		if err != nil {
			if fatal := d.handleSubjectErr(err); fatal != nil {
				return fatal
			}
			res.Errors++
			d.progress("   ❌ keywords/frequency: %v", err)
			continue
		}
		if !d.opts.DryRun && len(rows) > 0 {
			if _, err := d.writer.SaveKeywordFrequency(ctx, w, rows); err != nil {
				res.Errors++
				d.progress("   ❌ save keyword frequency: %v", err)
				continue
			}
		}
		res.KeywordWords++
		res.KeywordFreqRows += len(rows)
	}
	if res.KeywordWords > 0 {
		d.progress("🔤 D1: %d слов перекачано, %d точек ряда", res.KeywordWords, res.KeywordFreqRows)
	}
	return nil
}

// buildWordSeed собирает слова фазы D1 (план §2): watchlist (yaml ∪ CLI,
// дедуп) первыми, затем автотопы предметов — round-robin по одному лучшему
// слову предмета за проход (ранг 1 всех предметов, потом ранг 2…), чтобы кап
// не выкинул целые ниши. Итог капится keywordsMaxWords ГЛОБАЛЬНО (watchlist
// входит в кап; дедуп — общий). Чистая функция (тестируется напрямую).
func buildWordSeed(watchlist []string, seed []FrequencySeed, keywordsMaxWords int) []string {
	if keywordsMaxWords <= 0 {
		keywordsMaxWords = 600
	}
	out := make([]string, 0, len(watchlist)+len(seed))
	seen := make(map[string]bool, len(watchlist)+len(seed))
	add := func(w string) bool {
		if seen[w] {
			return false
		}
		seen[w] = true
		out = append(out, w)
		return true
	}

	for _, w := range watchlist {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if add(w) && len(out) >= keywordsMaxWords {
			return out
		}
	}

	// Автотопы по предметам: seed приходит отсортированным (subject_id, rn) —
	// группируем в списки «слово по рангу» на предмет, затем ходим по рангам.
	type subjWords struct {
		subjectID int64
		words     []string
	}
	bySubject := make([]subjWords, 0, 8)
	idx := map[int64]int{}
	for _, s := range seed {
		w := strings.TrimSpace(s.Word)
		if w == "" {
			continue
		}
		i, ok := idx[s.SubjectID]
		if !ok {
			i = len(bySubject)
			idx[s.SubjectID] = i
			bySubject = append(bySubject, subjWords{subjectID: s.SubjectID})
		}
		bySubject[i].words = append(bySubject[i].words, w)
	}
	// Round-robin: ранг r = «r-е по count слово каждого предмета». Ранг с
	// одними дублями НЕ завершает обход (дубли молча пропускаются) — цикл
	// идёт до исчерпания рангов всех предметов или капа.
	maxRanks := 0
	for i := range bySubject {
		if len(bySubject[i].words) > maxRanks {
			maxRanks = len(bySubject[i].words)
		}
	}
	for rank := 1; rank <= maxRanks; rank++ {
		for i := range bySubject {
			if rank > len(bySubject[i].words) {
				continue
			}
			if add(bySubject[i].words[rank-1]) && len(out) >= keywordsMaxWords {
				return out
			}
		}
	}
	return out
}

// runItemKeywordsPhase — фаза D2 item_keywords (план §3): запросы и позиции
// фокус-SKU. Фокус = топ item_keywords_top_skus по Σ(for_pay) окна из
// public.operational_sales (настоящее нетто, kb/54 N2) ∪ allow-list (в конец,
// Weight=0); TTL per SKU ДО запросов; страницы по 500 ≤ max_pages (скоуп
// «топ-1000 слов SKU»); SKU-поток dates сохраняется только с последней
// страницы. Ошибки SKU не роняют прогон, квота фатальна.
func (d *Downloader) runItemKeywordsPhase(ctx context.Context, d1, d2 string, res *DownloadResult) error {
	if d.opts.Phases.Skip(PhaseItemKeywords) {
		d.progress("🛒 D2 пропущена (фаза item_keywords отключена набором)")
		if len(d.opts.ItemKeywordsSKUAllowlist) > 0 {
			d.progress("⚠️ item_keywords_sku_allowlist/--allow-sku не применяется: D2 скипнута набором (%d SKU проигнорировано)",
				len(d.opts.ItemKeywordsSKUAllowlist))
		}
		return nil
	}

	focus, err := d.writer.LoadFocusSKUs(ctx, d.opts.ItemKeywordsTopSKUs, d1, d2)
	if err != nil {
		return fmt.Errorf("focus skus: %w", err)
	}
	var allowlistAdded int
	focus, allowlistAdded = appendSKUAllowlist(focus, d.opts.ItemKeywordsSKUAllowlist)
	if allowlistAdded > 0 {
		d.progress("🛒 D2: allow-list +%d SKU сверх топ-%d (Weight=0)", allowlistAdded, len(focus)-allowlistAdded)
	}
	if len(focus) == 0 {
		d.progress("🛒 D2: фокус-набор пуст (operational_sales пуст и allow-list не задан) — фаза пропущена")
		return nil
	}

	// TTL per SKU: SKU качается, если нет снапшота или MAX(snapshot_date) < cutoff.
	ids := make([]int64, len(focus))
	for i, f := range focus {
		ids[i] = f.NmID
	}
	cutoff := time.Now().Add(-time.Duration(d.opts.ItemKeywordsTTLDays) * 24 * time.Hour)
	stale, err := d.writer.ItemKeywordsStaleSince(ctx, ids, cutoff)
	if err != nil {
		return fmt.Errorf("item keywords staleness: %w", err)
	}
	staleSet := make(map[int64]bool, len(stale))
	for _, id := range stale {
		staleSet[id] = true
	}
	d.progress("🛒 D2: фокус %d SKU (топ-%d по Σfor_pay окна + allow-list), протухло по TTL %dд: %d",
		len(focus), d.opts.ItemKeywordsTopSKUs, d.opts.ItemKeywordsTTLDays, len(stale))

	n := 0
	for _, f := range focus {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !staleSet[f.NmID] {
			continue
		}
		n++
		if f.FromAllowlist {
			d.progress("🛒 D2: [%d] nm=%d (allow-list, Weight=0)", n, f.NmID)
		} else {
			d.progress("🛒 D2: [%d] nm=%d (вес Σfor_pay=%.0f)", n, f.NmID, f.Weight)
		}

		// Цикл страниц: до startRow ≥ total, но не более max_pages (кап окна
		// AG-Grid 500; echo зажимает endRow к total). Слова/позиции страниц
		// копятся и пишутся одним батчем (PagesFetched/WordsTotal — фиксация
		// скоупа); dates SKU-потока — только с последней страницы (план §3:
		// каждая страница несёт поток повторно, дедуп по (nm_id, date) — не
		// сохраняем промежуточные вовсе).
		var (
			words     []ItemKeywordRow
			lastDates []ItemVisibilityRow
			total     int
			pages     int
		)
		for startRow := 0; pages < d.opts.ItemKeywordsMaxPages; startRow += PageSizeMax {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			page, err := d.source.ItemKeywords(ctx, f.NmID, d1, d2, startRow, startRow+PageSizeMax)
			if err != nil {
				if fatal := d.handleSubjectErr(err); fatal != nil {
					return fatal
				}
				res.Errors++
				d.progress("   ❌ items/keywords: %v", err)
				break
			}
			pages++
			total = page.Total
			words = append(words, page.Words...)
			lastDates = page.Dates
			if startRow+PageSizeMax >= page.Total || len(page.Words) == 0 {
				break
			}
		}
		if pages == 0 {
			continue // первый же запрос упал — к следующему SKU
		}
		for i := range words {
			words[i].WordsTotal = total
			words[i].PagesFetched = pages
		}
		if !d.opts.DryRun {
			if len(words) > 0 {
				if _, err := d.writer.SaveItemKeywords(ctx, words); err != nil {
					res.Errors++
					d.progress("   ❌ save item keywords: %v", err)
				} else {
					res.ItemKeywordRows += len(words)
				}
			}
			if len(lastDates) > 0 {
				if _, err := d.writer.SaveItemVisibilityDaily(ctx, lastDates); err != nil {
					res.Errors++
					d.progress("   ❌ save item visibility: %v", err)
				} else {
					res.ItemVisibilityRows += len(lastDates)
				}
			}
		} else {
			res.ItemKeywordRows += len(words)
			res.ItemVisibilityRows += len(lastDates)
		}
		var positions []ItemKeywordPositionRow
		if len(words) > 0 {
			positions = itemKeywordPositionRows(words)
			if !d.opts.DryRun && len(positions) > 0 {
				if _, err := d.writer.SaveItemKeywordPositions(ctx, positions); err != nil {
					res.Errors++
					d.progress("   ❌ save item keyword positions: %v", err)
				} else {
					res.ItemKeywordPosRows += len(positions)
				}
			} else if d.opts.DryRun {
				res.ItemKeywordPosRows += len(positions)
			}
		}
		res.ItemSkus++
		d.progress("   🛒 nm=%d: %d слов (total=%d, стр=%d/%d), позиций %d, поток %d дней",
			f.NmID, len(words), total, pages, d.opts.ItemKeywordsMaxPages,
			len(positions), len(lastDates))
	}
	if res.ItemSkus > 0 {
		d.progress("🛒 D2: %d SKU перекачано, слов %d, позиций %d, строк потока %d",
			res.ItemSkus, res.ItemKeywordRows, res.ItemKeywordPosRows, res.ItemVisibilityRows)
	}
	return nil
}

// appendSKUAllowlist расширяет фокус D2 allow-list'ом (клон appendAllowlist
// C3): SKU, отсутствующие в топе, добавляются В КОНЕЦ с Weight=0 и
// FromAllowlist=true. Дедуп — внутри allow-list'а и против топа.
func appendSKUAllowlist(focus []SkuFocus, allowlist []int64) ([]SkuFocus, int) {
	if len(allowlist) == 0 {
		return focus, 0
	}
	seen := make(map[int64]struct{}, len(focus)+len(allowlist))
	for _, f := range focus {
		seen[f.NmID] = struct{}{}
	}
	added := 0
	for _, id := range allowlist {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		focus = append(focus, SkuFocus{NmID: id, FromAllowlist: true})
		added++
	}
	return focus, added
}

// itemKeywordPositionRows разворачивает map Dates слов SKU в строки позиционной
// таблицы (PK nm_id, snapshot_date, query, date). Детерминизм: сортировка по
// (query, date). auto=0 (число) → ВСЕ ad_* NULL (N1); объект → поля объекта
// (original_position внутри может быть null — numPtr).
func itemKeywordPositionRows(words []ItemKeywordRow) []ItemKeywordPositionRow {
	var out []ItemKeywordPositionRow
	for _, w := range words {
		for date, p := range w.Dates {
			row := ItemKeywordPositionRow{
				NmID: w.NmID, SnapshotDate: w.SnapshotDate, Query: w.Query, Date: date,
				Position: p.Position, OrganicPosition: p.OrganicPosition,
				WBCount: p.WBCount, WBClusterCount: p.WBClusterCount,
				TotalFound: p.TotalFound, Traffic: p.Traffic,
			}
			if p.Auto.Present {
				row.AdCPM = NumPtrOf(p.Auto.CPM.Float())
				row.AdOriginalPosition = p.Auto.OriginalPosition
				adType := p.Auto.AdType
				row.AdType = &adType
				row.AdPosition = NumPtrOf(p.Auto.AdPosition.Float())
			}
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Query != out[j].Query {
			return out[i].Query < out[j].Query
		}
		return out[i].Date < out[j].Date
	})
	return out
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
		StartedAt:          start,
		FinishedAt:         time.Now(),
		PhaseSet:           res.phases,
		D1:                 res.windowD1,
		D2:                 res.windowD2,
		Status:             status,
		Subjects:           res.SubjectsLoaded,
		DailyRows:          res.DailyRows,
		ItemRows:           res.ItemRows,
		SellerRows:         res.SellerRows,
		KeywordRows:        res.KeywordRows,
		Categories:         res.CategoryRows,
		SubjectsLink:       res.SubjectCategoryRows,
		CatDaily:           res.CategoryDailyRows,
		CatSellers:         res.CategorySellerRows,
		Aliases:            res.CategoryAliasRows,
		KeywordWords:       res.KeywordWords,
		KeywordFreqRows:    res.KeywordFreqRows,
		ItemSkus:           res.ItemSkus,
		ItemKeywordRows:    res.ItemKeywordRows,
		ItemKeywordPosRows: res.ItemKeywordPosRows,
		ItemVisibilityRows: res.ItemVisibilityRows,
		Errors:             res.Errors,
		DurationSec:        int(res.Duration.Seconds()),
		PhasesDisabled:     res.PhasesDisabled,
		PhasesTTLSkipped:   res.PhasesTTLSkipped,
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
