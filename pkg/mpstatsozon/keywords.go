package mpstatsozon

import (
	"sort"
	"strings"
)

// ============================================================================
// O5 (семантика поиска Ozon): чистые функции фаз D1/D2.
// ============================================================================

// normalizeKeyword приводит слово к виду, в котором оно живёт в PK
// (keyword, date): lower+trim. Ручка /keywords/frequency регистронезависима
// (ср. /keywords/info: «регистр не важен»), шкала/серия у регистра не меняется,
// а PK регистрозависим — без нормализации «Куртка» и «куртка» дали бы две
// независимые серии одного слова.
func normalizeKeyword(w string) string {
	return strings.ToLower(strings.TrimSpace(w))
}

// buildWordSeedOzon собирает слова фазы D1 (план §4.1): watchlist (yaml ∪ CLI)
// первыми, затем автотопы ниш — round-robin по рангам (ранг 1 всех ниш, потом
// ранг 2…), чтобы кап не выкинул целиком нишу. Отсечка
// keyword_seed_top_per_niche применяется ЗДЕСЬ в обоих seed-путях: память
// прогона содержит до top_keywords (1000) слов ниши, SQL-путь — уже усечённый
// rn <= topPerNiche; функция ранжирует per-niche (count desc, tie word) и
// оставляет rn <= topPerNiche сама — иначе объём D1 плавал бы 50↔200.
// Итог капится maxWords глобально; слова нормализуются lower+trim, дедуп без
// регистра. Чистая функция (тестируется напрямую).
func buildWordSeedOzon(watchlist []string, seeds []NicheWordSeed, topPerNiche, maxWords int) []string {
	if maxWords <= 0 {
		maxWords = 200
	}
	if topPerNiche <= 0 {
		topPerNiche = 25
	}

	out := make([]string, 0, len(watchlist)+len(seeds))
	seen := make(map[string]bool, len(watchlist)+len(seeds))
	add := func(w string) bool {
		w = normalizeKeyword(w)
		if w == "" || seen[w] {
			return false
		}
		seen[w] = true
		out = append(out, w)
		return true
	}

	for _, w := range watchlist {
		if add(w) && len(out) >= maxWords {
			return out
		}
	}

	// Группировка per-niche с детерминированным порядком ниш.
	byNiche := make(map[int64][]NicheWordSeed)
	nicheIDs := make([]int64, 0, 8)
	for _, s := range seeds {
		if s.NicheID == 0 || normalizeKeyword(s.Word) == "" {
			continue
		}
		if _, ok := byNiche[s.NicheID]; !ok {
			nicheIDs = append(nicheIDs, s.NicheID)
		}
		byNiche[s.NicheID] = append(byNiche[s.NicheID], s)
	}
	sort.Slice(nicheIDs, func(i, j int) bool { return nicheIDs[i] < nicheIDs[j] })

	ranked := make([][]string, 0, len(nicheIDs))
	maxRanks := 0
	for _, id := range nicheIDs {
		list := byNiche[id]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Count != list[j].Count {
				return list[i].Count > list[j].Count
			}
			return normalizeKeyword(list[i].Word) < normalizeKeyword(list[j].Word)
		})
		if len(list) > topPerNiche {
			list = list[:topPerNiche]
		}
		words := make([]string, 0, len(list))
		for _, s := range list {
			if w := normalizeKeyword(s.Word); w != "" {
				words = append(words, w)
			}
		}
		if len(words) > maxRanks {
			maxRanks = len(words)
		}
		ranked = append(ranked, words)
	}

	for rank := 0; rank < maxRanks; rank++ {
		for _, words := range ranked {
			if rank >= len(words) {
				continue
			}
			if add(words[rank]) && len(out) >= maxWords {
				return out
			}
		}
	}
	return out
}

// dedupFrequencyRows дедуплицирует точки ряда по date (first-wins по порядку
// ответа) и отдельно считает пустые даты (контрактный дрейф: пустой ключ PK
// молча пропал бы на записи). Ряд одного слова — одна транзакция, поэтому
// first-wins детерминирован.
func dedupFrequencyRows(rows []KeywordFrequencyRow) (uniq []KeywordFrequencyRow, dups, blanks int) {
	seen := make(map[string]bool, len(rows))
	uniq = make([]KeywordFrequencyRow, 0, len(rows))
	for _, row := range rows {
		date := strings.TrimSpace(row.Date)
		if date == "" {
			blanks++
			continue
		}
		if seen[date] {
			dups++
			continue
		}
		seen[date] = true
		uniq = append(uniq, row)
	}
	return uniq, dups, blanks
}

// dedupItemKeywordRows дедуплицирует слова SKU по query (first-wins) и считает
// пустые query. Порядок выдачи ручки не контракт спеки, поэтому first-wins —
// детерминизм, а не гарантия «первое = максимум»; дубли/пустые — контрактный
// дрейф (Downloader пишет их в Errors).
func dedupItemKeywordRows(rows []ItemKeywordRow) (uniq []ItemKeywordRow, dups, blanks int) {
	seen := make(map[string]bool, len(rows))
	uniq = make([]ItemKeywordRow, 0, len(rows))
	for _, row := range rows {
		q := strings.TrimSpace(row.Query)
		if q == "" {
			blanks++
			continue
		}
		if seen[q] {
			dups++
			continue
		}
		seen[q] = true
		uniq = append(uniq, row)
	}
	return uniq, dups, blanks
}

// rankItemKeywordRows пересортирует слова SKU по count desc (tie — query) и
// назначит Rank (1 = лидер). Порядок ответа ручки не сортирован (проба:
// 25, 25, 117, 38, 267, …) и не контракт спеки — rank = наша сортировка.
func rankItemKeywordRows(rows []ItemKeywordRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Count != rows[j].Count {
			return rows[i].Count > rows[j].Count
		}
		return rows[i].Query < rows[j].Query
	})
	for i := range rows {
		rows[i].Rank = i + 1
	}
}

// itemKeywordPositionsLen возвращает число строк, у которых длина positions не
// равна ожидаемому окну want (d2−d1+1): инвариант окна ловит смену контракта
// ручки; данные при этом полезны и пишутся (Downloader считает Errors++).
func itemKeywordPositionsLen(rows []ItemKeywordRow, want int) (bad int) {
	for i := range rows {
		if rows[i].Positions.Len() != want {
			bad++
		}
	}
	return bad
}

// suspiciousWordsLen сообщает, что число слов SKU похоже на обрезку ответа
// ручки (ровно 500/1000/2000 строк): пагинации и total у ручки нет — полноту
// проверить нельзя, это лог-warning, а не доказательство обрезки.
func suspiciousWordsLen(n int) bool {
	return n == 500 || n == 1000 || n == 2000
}

// focusFromNicheItems строит фокус D2 из памяти прогона (строки niche_items
// этого прогона): дедуп по nm_id через MAX(revenue) — один товар живёт в
// нескольких нишах, SUM дал бы двойной счёт; сортировка weight desc (tie
// nm_id), cap limit. Тот же результат, что SQL LoadFocusSKUs (MAX(revenue)
// последнего снапшота + LIMIT).
func focusFromNicheItems(items []SkuFocus, limit int) []SkuFocus {
	byID := make(map[int64]float64, len(items))
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		if it.NmID <= 0 {
			continue
		}
		if w, ok := byID[it.NmID]; ok {
			if it.Weight > w {
				byID[it.NmID] = it.Weight
			}
			continue
		}
		byID[it.NmID] = it.Weight
		ids = append(ids, it.NmID)
	}
	out := make([]SkuFocus, 0, len(ids))
	for _, id := range ids {
		out = append(out, SkuFocus{NmID: id, Weight: byID[id]})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		return out[i].NmID < out[j].NmID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// appendSKUAllowlistOzon расширяет фокус D2 allow-list'ом (зеркало
// appendSKUAllowlist WB): SKU, отсутствующие в топе, добавляются В КОНЕЦ с
// Weight=0 и FromAllowlist=true. Дедуп — внутри allow-list'а и против топа.
func appendSKUAllowlistOzon(focus []SkuFocus, allowlist []int64) ([]SkuFocus, int) {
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
