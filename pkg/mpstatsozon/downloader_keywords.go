package mpstatsozon

import (
	"context"
	"fmt"
	"time"
)

// ============================================================================
// O5 (семантика поиска Ozon): фазы D1 keyword_frequency и D2 item_keywords.
// ============================================================================

// semState — память прогона для фаз D (нужна и в --dry-run/--mock, где
// DiscardWriter ничего не читает): сохранённые наборы этого прогона.
// Правило плана §2.5: если фаза качалась в этом прогоне и дала > 0 строк —
// seed/фокус считаются из памяти, иначе — из БД. В память копятся те же
// строки, что сохранены в БД (для keywords — после dedup/top-N, для items —
// собранные страницы), поэтому пути эквивалентны; отсечку
// keyword_seed_top_per_niche/item_keywords_top_skus применяют
// buildWordSeedOzon/focusFromNicheItems — так же, как SQL rn<=$1/LIMIT.
type semState struct {
	nicheWords   []NicheWordSeed // строки niche_keywords этого прогона
	nicheItems   []SkuFocus      // {NmID, Weight: revenue} строк niche_items
	wordsFromRun bool            // niche_keywords качалась и дала > 0 строк
	skusFromRun  bool            // niche_items качалась и дала > 0 строк
}

// positiveNicheIDs отбрасывает неположительные id фокуса (мусор yaml/CLI).
func positiveNicheIDs(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// keywordWindowDays возвращает число дней окна включительно (d2−d1+1).
func keywordWindowDays(d1, d2 string) (int, error) {
	t1, err := time.Parse("2006-01-02", d1)
	if err != nil {
		return 0, fmt.Errorf("d1 %q не разобран: %w", d1, err)
	}
	t2, err := time.Parse("2006-01-02", d2)
	if err != nil {
		return 0, fmt.Errorf("d2 %q не разобран: %w", d2, err)
	}
	days := int(t2.Sub(t1).Hours()/24) + 1
	if days <= 0 {
		return 0, fmt.Errorf("окно вызова пустое: d1=%s d2=%s", d1, d2)
	}
	return days, nil
}

// frequencyCadenceIssues считает нарушения ожидаемого контракта ряда D1:
// точки не по понедельникам и шаг между соседними точками не 7 дней. Это
// повод пересмотреть TTL/гранулярность (лог-warning), а не падение: сами
// данные валидны. Вызывается на уже дедуплицированном ряду.
func frequencyCadenceIssues(rows []KeywordFrequencyRow) (notMonday, badStep int) {
	var prev time.Time
	for i, row := range rows {
		t, err := time.Parse("2006-01-02", row.Date)
		if err != nil {
			continue // Source такие строки уже отверг
		}
		if t.Weekday() != time.Monday {
			notMonday++
		}
		if i > 0 {
			d := prev.Sub(t)
			if d < 0 {
				d = -d
			}
			if d != 7*24*time.Hour {
				badStep++
			}
		}
		prev = t
	}
	return notMonday, badStep
}

// runKeywordFrequencyPhase — фаза D1 (план §4.1): ряд частотности слов.
// Seed = watchlist ∪ топ-K слов ниш фокуса (из памяти прогона, если
// niche_keywords качалась, иначе из БД); отсечка keyword_seed_top_per_niche
// применяется в buildWordSeedOzon в обоих путях. TTL per word ДО запросов
// (RefreshKeywords обходит обе TTL); 1 GET на слово. Ошибки отдельных слов не
// роняют прогон (Errors++), квота фатальна, ошибка записи — фатальна.
func (d *Downloader) runKeywordFrequencyPhase(ctx context.Context, state *semState, res *DownloadResult) error {
	if d.opts.Phases.Skip(PhaseKeywordFrequency) {
		d.progress("🔤 D1 пропущена (фаза keyword_frequency отключена набором)")
		// Watchlist без фазы не применяется — молча съесть нельзя.
		if len(d.opts.KeywordsWatchlist) > 0 {
			d.progress("⚠️ keywords_watchlist/--allow-word не применяется: D1 скипнута набором (%d слов проигнорировано)",
				len(d.opts.KeywordsWatchlist))
		}
		return nil
	}

	var seeds []NicheWordSeed
	if state.wordsFromRun {
		seeds = state.nicheWords
		d.progress("🔤 D1: seed из памяти прогона: %d строк niche_keywords", len(seeds))
	} else if niches := positiveNicheIDs(d.opts.NicheAllowlist); len(niches) > 0 {
		var err error
		seeds, err = d.writer.LoadFrequencySeed(ctx, niches, d.opts.KeywordSeedTopPerNiche)
		if err != nil {
			return fmt.Errorf("frequency seed: %w", err)
		}
		d.progress("🔤 D1: seed из БД: %d строк (%d ниш, топ-%d на нишу)",
			len(seeds), len(niches), d.opts.KeywordSeedTopPerNiche)
	}

	words := buildWordSeedOzon(d.opts.KeywordsWatchlist, seeds, d.opts.KeywordSeedTopPerNiche, d.opts.KeywordsMaxWords)
	if len(words) == 0 {
		d.progress("🔤 D1: seed пуст (нет снапшотов /niche/keywords и watchlist не задан) — фаза пропущена")
		return nil
	}

	stale := words
	if !d.opts.RefreshKeywords && d.opts.KeywordFrequencyTTLDays > 0 {
		cutoff := time.Now().Add(-time.Duration(d.opts.KeywordFrequencyTTLDays) * 24 * time.Hour)
		var err error
		stale, err = d.writer.KeywordFrequencyStaleSince(ctx, words, cutoff)
		if err != nil {
			return fmt.Errorf("keyword frequency staleness: %w", err)
		}
		d.progress("🔤 D1: слов seed=%d (кап=%d, топ-%d на нишу, watchlist=%d), протухло по TTL %dд: %d",
			len(words), d.opts.KeywordsMaxWords, d.opts.KeywordSeedTopPerNiche,
			len(d.opts.KeywordsWatchlist), d.opts.KeywordFrequencyTTLDays, len(stale))
	} else {
		d.progress("🔤 D1: слов seed=%d (кап=%d, топ-%d на нишу, watchlist=%d), TTL-гейт не применялся (--refresh-keywords)",
			len(words), d.opts.KeywordsMaxWords, d.opts.KeywordSeedTopPerNiche, len(d.opts.KeywordsWatchlist))
	}

	staleSet := make(map[string]bool, len(stale))
	for _, w := range stale {
		staleSet[w] = true
	}
	done := 0 // числитель — обработанные протухшие слова (TTL-скипы не считаются)
	for _, w := range words {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !staleSet[w] {
			continue
		}
		done++
		d.progress("🔤 D1: [%d/%d] %q", done, len(stale), w)

		rows, err := d.source.KeywordFrequency(ctx, w)
		if err != nil {
			if isQuotaExhausted(err) {
				return err
			}
			res.addErr(fmt.Sprintf("слово %q: keyword_frequency: %v", w, err))
			continue
		}
		// Слово перекачано (запрос потрачен) — даже пустой ответ считается.
		res.KeywordWords++

		uniq, dups, blanks := dedupFrequencyRows(rows)
		if dups > 0 {
			res.addErr(fmt.Sprintf("слово %q: %d дубликатов date — контракт ручки изменился", w, dups))
		}
		if blanks > 0 {
			res.addErr(fmt.Sprintf("слово %q: %d пустых date — контракт ручки изменился", w, blanks))
		}
		if len(uniq) == 0 {
			d.progress("   D1: %q — нет данных, TTL не сдвинут", w)
			continue
		}
		if notMonday, badStep := frequencyCadenceIssues(uniq); notMonday > 0 || badStep > 0 {
			d.progress("   ⚠️ D1: %q: ряд не по контракту (не понедельников=%d, шаг≠7д=%d) — повод пересмотреть TTL/гранулярность",
				w, notMonday, badStep)
		}
		n, err := d.writer.SaveKeywordFrequency(ctx, w, uniq)
		if err != nil {
			return fmt.Errorf("save keyword_frequency %q: %w", w, err)
		}
		res.KeywordFreqRows += n
		d.progress("   D1: %q: %d точек (дублей %d, пустых %d)", w, n, dups, blanks)
	}
	if res.KeywordWords > 0 {
		d.progress("🔤 D1: %d слов перекачано, %d точек ряда", res.KeywordWords, res.KeywordFreqRows)
	}
	return nil
}

// runItemKeywordsPhase — фаза D2 (план §4.2): слова и позиции фокус-SKU.
// Фокус = топ item_keywords_top_skus по MAX(revenue) последнего снапшота
// niche_items (из памяти прогона, если niche_items качалась, иначе из БД;
// MAX, не SUM — один товар в нескольких нишах) ∪ allow-list (в конец,
// Weight=0). TTL per SKU по MAX(updated_at) ДО запросов; 1 GET на SKU
// (пагинации нет). Ошибки SKU не роняют прогон, квота фатальна, ошибка
// записи — фатальна. Срез области (nm_id, snapshot_date) заменяется целиком.
func (d *Downloader) runItemKeywordsPhase(ctx context.Context, d1, d2 string, state *semState, res *DownloadResult) error {
	if d.opts.Phases.Skip(PhaseItemKeywords) {
		d.progress("🛒 D2 пропущена (фаза item_keywords отключена набором)")
		if len(d.opts.ItemKeywordsSKUAllowlist) > 0 {
			d.progress("⚠️ item_keywords_sku_allowlist/--allow-sku не применяется: D2 скипнута набором (%d SKU проигнорировано)",
				len(d.opts.ItemKeywordsSKUAllowlist))
		}
		return nil
	}

	days, err := keywordWindowDays(d1, d2)
	if err != nil {
		return fmt.Errorf("item keywords: %w", err)
	}

	var focus []SkuFocus
	if state.skusFromRun {
		focus = focusFromNicheItems(state.nicheItems, d.opts.ItemKeywordsTopSKUs)
		d.progress("🛒 D2: фокус из памяти прогона: %d SKU (MAX(revenue), кап=%d)",
			len(focus), d.opts.ItemKeywordsTopSKUs)
	} else if niches := positiveNicheIDs(d.opts.NicheAllowlist); len(niches) > 0 {
		focus, err = d.writer.LoadFocusSKUs(ctx, niches, d.opts.ItemKeywordsTopSKUs)
		if err != nil {
			return fmt.Errorf("focus skus: %w", err)
		}
		d.progress("🛒 D2: фокус из БД: %d SKU (%d ниш, MAX(revenue), кап=%d)",
			len(focus), len(niches), d.opts.ItemKeywordsTopSKUs)
	}
	var allowlistAdded int
	focus, allowlistAdded = appendSKUAllowlistOzon(focus, d.opts.ItemKeywordsSKUAllowlist)
	if allowlistAdded > 0 {
		d.progress("🛒 D2: allow-list +%d SKU сверх топа (Weight=0)", allowlistAdded)
	}
	if len(focus) == 0 {
		d.progress("🛒 D2: фокус-набор пуст (нет niche_items и allow-list не задан) — фаза пропущена")
		return nil
	}

	ids := make([]int64, len(focus))
	for i, f := range focus {
		ids[i] = f.NmID
	}
	stale := ids
	if !d.opts.RefreshKeywords && d.opts.ItemKeywordsTTLDays > 0 {
		cutoff := time.Now().Add(-time.Duration(d.opts.ItemKeywordsTTLDays) * 24 * time.Hour)
		stale, err = d.writer.ItemKeywordsStaleSince(ctx, ids, cutoff)
		if err != nil {
			return fmt.Errorf("item keywords staleness: %w", err)
		}
		d.progress("🛒 D2: фокус %d SKU (топ-%d по MAX(revenue) + allow-list), протухло по TTL %dд: %d",
			len(focus), d.opts.ItemKeywordsTopSKUs, d.opts.ItemKeywordsTTLDays, len(stale))
	} else {
		d.progress("🛒 D2: фокус %d SKU (топ-%d по MAX(revenue) + allow-list), TTL-гейт не применялся (--refresh-keywords)",
			len(focus), d.opts.ItemKeywordsTopSKUs)
	}

	staleSet := make(map[int64]bool, len(stale))
	for _, id := range stale {
		staleSet[id] = true
	}
	n := 0
	for _, f := range focus {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !staleSet[f.NmID] {
			continue
		}
		n++
		if f.FromAllowlist {
			d.progress("🛒 D2: [%d] nm=%d (allow-list, Weight=0)", n, f.NmID)
		} else {
			d.progress("🛒 D2: [%d] nm=%d (вес revenue=%.0f)", n, f.NmID, f.Weight)
		}

		rows, err := d.source.ItemKeywords(ctx, f.NmID, d1, d2)
		if err != nil {
			if isQuotaExhausted(err) {
				return err
			}
			res.addErr(fmt.Sprintf("SKU %d: item_keywords: %v", f.NmID, err))
			continue
		}
		if len(rows) == 0 {
			d.progress("   D2: nm=%d: слова не найдены — срез не заменяю", f.NmID)
			continue
		}
		uniq, dups, blanks := dedupItemKeywordRows(rows)
		if dups > 0 {
			res.addErr(fmt.Sprintf("SKU %d: item_keywords: %d дубликатов query — контракт ручки изменился", f.NmID, dups))
		}
		if blanks > 0 {
			res.addErr(fmt.Sprintf("SKU %d: item_keywords: %d пустых query — контракт ручки изменился", f.NmID, blanks))
		}
		if len(uniq) == 0 {
			d.progress("   D2: nm=%d: после отбора пусто — срез не заменяю", f.NmID)
			continue
		}
		if bad := itemKeywordPositionsLen(uniq, days); bad > 0 {
			res.addErr(fmt.Sprintf("SKU %d: позиции: %d строк с длиной != %d (окно d1=%s d2=%s) — контракт окна изменился",
				f.NmID, bad, days, d1, d2))
		}
		if suspiciousWordsLen(len(uniq)) {
			d.progress("   ⚠️ D2: nm=%d: ровно %d слов — возможно, ответ обрезан (пагинации у ручки нет)",
				f.NmID, len(uniq))
		}
		for i := range uniq {
			uniq[i].WordsTotal = len(uniq)
		}
		rankItemKeywordRows(uniq)
		saved, err := d.writer.SaveItemKeywords(ctx, f.NmID, d2, uniq)
		if err != nil {
			return fmt.Errorf("save item_keywords %d: %w", f.NmID, err)
		}
		positions := 0
		for i := range uniq {
			positions += uniq[i].Positions.NonNil()
		}
		res.ItemKeywordSkus++
		res.ItemKeywordRows += saved
		res.ItemKeywordPositionRows += positions
		d.progress("   D2: nm=%d: %d слов, %d позиций (окно %d дн)", f.NmID, saved, positions, days)
	}
	if res.ItemKeywordSkus > 0 {
		d.progress("🛒 D2: %d SKU перекачано, слов %d, ненулевых позиций %d",
			res.ItemKeywordSkus, res.ItemKeywordRows, res.ItemKeywordPositionRows)
	}
	return nil
}
