package mpstatsozon

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// TestBuildWordSeedOzon_RoundRobin — watchlist первым, затем round-robin по
// рангам ниш (ранг 1 всех ниш, потом ранг 2…): кап не выкидывает нишу целиком.
// Count сравнивается только ВНУТРИ ниши (шкалы ниш несопоставимы).
func TestBuildWordSeedOzon_RoundRobin(t *testing.T) {
	seeds := []NicheWordSeed{
		{NicheID: 7530, Word: "a1", Count: 100},
		{NicheID: 7530, Word: "a2", Count: 90},
		{NicheID: 7530, Word: "a3", Count: 80},
		{NicheID: 7545, Word: "b1", Count: 999},
		{NicheID: 7545, Word: "b2", Count: 998},
		{NicheID: 7545, Word: "b3", Count: 997},
	}
	got := buildWordSeedOzon([]string{"Куртка"}, seeds, 2, 10)
	want := []string{"куртка", "a1", "b1", "a2", "b2"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("seed = %v, want %v", got, want)
	}
}

// TestBuildWordSeedOzon_TopPerNicheBothPaths — ключевой тест плана §4.1:
// отсечка keyword_seed_top_per_niche применяется в ОБОИХ seed-путях.
// Память прогона содержит до 1000 слов ниши, SQL-путь — уже rn <= top;
// результат обязан совпасть (D1 не плавает 50↔200).
func TestBuildWordSeedOzon_TopPerNicheBothPaths(t *testing.T) {
	const perNiche = 60
	memory := make([]NicheWordSeed, 0, 2*perNiche)
	for _, id := range []int64{7530, 7545} {
		for i := 0; i < perNiche; i++ {
			memory = append(memory, NicheWordSeed{
				NicheID: id,
				Word:    fmt.Sprintf("n%d-w%02d", id, i),
				Count:   float64(1000 - i),
			})
		}
	}
	// SQL-путь: последний срез уже усечён per-niche (rn <= 25), порядок
	// niche_id, rn — тот же, что buildWordSeedOzon получает из памяти.
	var fromDB []NicheWordSeed
	for _, id := range []int64{7530, 7545} {
		for _, s := range memory {
			if s.NicheID != id {
				continue
			}
			if len(fromDB) > 0 && s.NicheID == id && countNiche(fromDB, id) >= 25 {
				continue
			}
			fromDB = append(fromDB, s)
		}
	}

	fromMemory := buildWordSeedOzon(nil, memory, 25, 200)
	fromSQL := buildWordSeedOzon(nil, fromDB, 25, 200)
	if len(fromMemory) != 50 || len(fromSQL) != 50 {
		t.Fatalf("len(memory)=%d len(db)=%d, want 50/50 (2 ниши × 25)", len(fromMemory), len(fromSQL))
	}
	if !reflect.DeepEqual(fromMemory, fromSQL) {
		t.Errorf("seed-пути разошлись:\n memory=%v\n db    =%v", fromMemory, fromSQL)
	}
}

// countNiche — вспомогательная: сколько строк ниши уже набрано.
func countNiche(rows []NicheWordSeed, id int64) int {
	n := 0
	for _, r := range rows {
		if r.NicheID == id {
			n++
		}
	}
	return n
}

// TestBuildWordSeedOzon_DedupCase — нормализация lower+trim и дедуп без
// регистра: watchlist и seed не дают двух серий одного слова.
func TestBuildWordSeedOzon_DedupCase(t *testing.T) {
	seeds := []NicheWordSeed{
		{NicheID: 7530, Word: "КУРТКА", Count: 10},
		{NicheID: 7530, Word: " Пуховик ", Count: 5},
	}
	got := buildWordSeedOzon([]string{" Куртка ", "куртка"}, seeds, 25, 200)
	want := []string{"куртка", "пуховик"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("seed = %v, want %v", got, want)
	}
}

// TestBuildWordSeedOzon_MaxWords — кап глобальный и watchlist входит в него.
func TestBuildWordSeedOzon_MaxWords(t *testing.T) {
	got := buildWordSeedOzon([]string{"a", "b", "c"}, nil, 25, 2)
	if !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("seed = %v, want [a b] (кап 2)", got)
	}
}

// TestPosList_NullNotZero — null в positions остаётся nil (*int32), а не 0;
// числа принимаются числом и строкой; JSONArg сохраняет null.
func TestPosList_NullNotZero(t *testing.T) {
	var p posList
	if err := json.Unmarshal([]byte(`[1,null,"3",null]`), &p); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p.Len() != 4 || p.NonNil() != 2 {
		t.Fatalf("len=%d nonNil=%d, want 4/2", p.Len(), p.NonNil())
	}
	if p[1] != nil || p[3] != nil {
		t.Errorf("null-элементы не сохранились: %v", p)
	}
	if p[0] == nil || *p[0] != 1 || p[2] == nil || *p[2] != 3 {
		t.Errorf("числа декодированы неверно: %v", p)
	}
	if got := string(p.JSONArg()); got != `[1,null,3,null]` {
		t.Errorf("JSONArg = %s, want [1,null,3,null]", got)
	}

	var empty posList
	if err := json.Unmarshal([]byte(`[]`), &empty); err != nil {
		t.Fatalf("empty: %v", err)
	}
	if empty.Len() != 0 || string(empty.JSONArg()) != "[]" {
		t.Errorf("[]: len=%d json=%s, want 0/[]", empty.Len(), empty.JSONArg())
	}
	var nilList posList
	if got := string(nilList.JSONArg()); got != "[]" {
		t.Errorf("nil JSONArg = %s, want [] (SQL NULL недопустим)", got)
	}
	var nullList posList
	if err := json.Unmarshal([]byte(`null`), &nullList); err != nil || nullList != nil {
		t.Errorf("null: err=%v list=%v, want nil", err, nullList)
	}
	var bad posList
	if err := json.Unmarshal([]byte(`["x"]`), &bad); err == nil {
		t.Error("нечисловая позиция должна быть ошибкой строки")
	}
}

// TestDedupFrequencyRows — дубли дат: first-wins; пустые даты считаются.
func TestDedupFrequencyRows(t *testing.T) {
	rows := []KeywordFrequencyRow{
		{Date: "2026-12-07", Frequency: NullableNumOf(1)},
		{Date: "2026-12-07", Frequency: NullableNumOf(2)},
		{Date: "2026-11-30", Frequency: NullableNumOf(3)},
		{Date: "  ", Frequency: NullableNumOf(4)},
	}
	uniq, dups, blanks := dedupFrequencyRows(rows)
	if len(uniq) != 2 || dups != 1 || blanks != 1 {
		t.Fatalf("len=%d dups=%d blanks=%d, want 2/1/1", len(uniq), dups, blanks)
	}
	if uniq[0].Frequency.Float() != 1 {
		t.Errorf("first-wins нарушен: %+v", uniq[0])
	}
}

// TestRankItemKeywordRows — сортировка count desc (tie query) и Rank 1..N:
// порядок выдачи ручки не контракт.
func TestRankItemKeywordRows(t *testing.T) {
	rows := []ItemKeywordRow{
		{Query: "b", Count: NumOf(5)},
		{Query: "c", Count: NumOf(10)},
		{Query: "a", Count: NumOf(5)},
	}
	rankItemKeywordRows(rows)
	want := []string{"c", "a", "b"}
	for i, q := range want {
		if rows[i].Query != q {
			t.Errorf("позиция %d = %q, want %q", i, rows[i].Query, q)
		}
		if rows[i].Rank != i+1 {
			t.Errorf("rank[%d] = %d, want %d", i, rows[i].Rank, i+1)
		}
	}
}

// TestFocusFromNicheItems — дедуп по nm_id через MAX(revenue), сортировка
// weight desc (tie nm_id), cap.
func TestFocusFromNicheItems(t *testing.T) {
	items := []SkuFocus{
		{NmID: 1, Weight: 100},
		{NmID: 1, Weight: 50}, // та же ниша/соседняя: MAX = 100, не сумма
		{NmID: 2, Weight: 200},
		{NmID: 3, Weight: 0},
		{NmID: 0, Weight: 999}, // мусор
	}
	got := focusFromNicheItems(items, 2)
	if len(got) != 2 || got[0].NmID != 2 || got[1].NmID != 1 {
		t.Fatalf("focus = %+v, want [2 1]", got)
	}
	if got[1].Weight != 100 {
		t.Errorf("MAX(revenue) нарушен: %+v", got[1])
	}
}

// TestSuspiciousWordsLen — ровно 500/1000/2000 строк — подозрение на обрезку.
func TestSuspiciousWordsLen(t *testing.T) {
	for _, n := range []int{500, 1000, 2000} {
		if !suspiciousWordsLen(n) {
			t.Errorf("suspiciousWordsLen(%d) = false, want true", n)
		}
	}
	for _, n := range []int{0, 330, 499, 501, 1999, 2001} {
		if suspiciousWordsLen(n) {
			t.Errorf("suspiciousWordsLen(%d) = true, want false", n)
		}
	}
}

// TestAppendSKUAllowlistOzon — allow-list добавляет только отсутствующие SKU
// в конец с Weight=0/FromAllowlist, дедуп внутри списка.
func TestAppendSKUAllowlistOzon(t *testing.T) {
	focus := []SkuFocus{{NmID: 1, Weight: 10}, {NmID: 2, Weight: 5}}
	got, added := appendSKUAllowlistOzon(focus, []int64{2, 3, 3, 0, -1, 4})
	if added != 2 || len(got) != 4 {
		t.Fatalf("added=%d len=%d, want 2/4 (%+v)", added, len(got), got)
	}
	if got[2].NmID != 3 || !got[2].FromAllowlist || got[2].Weight != 0 {
		t.Errorf("allow-list строка 3: %+v", got[2])
	}
	if got[3].NmID != 4 || !got[3].FromAllowlist {
		t.Errorf("allow-list строка 4: %+v", got[3])
	}
}
