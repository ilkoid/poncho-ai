package mpstats

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// ============================================================================
// Фазы D (P5, kb/54): декод золотой живой пробы, seed D1, пагинация D2,
// TTL-гейты, warn-кейсы. Золотая фикстура — testdata/itemkw-probe-golden.json
// (живая проба /items/{nmId}/keywords 08.12, kb/53 id=240): ОБЕ формы auto
// (объект ~69% точек и число 0 ~31% — N1), nullable-поля (R4), полнота
// ключей (17 у слова, 10 у даты SKU) — страховка schema drift (R2).
// ============================================================================

// goldenItemKw — конверт золотой фикстуры (как ответ API).
type goldenItemKw struct {
	StartRow int `json:"startRow"`
	EndRow   int `json:"endRow"`
	Total    int `json:"total"`
	Data     struct {
		Dates map[string]ItemVisibilityRow `json:"dates"`
		Words []ItemKeywordRow             `json:"words"`
	} `json:"data"`
}

func loadGoldenItemKw(t *testing.T) goldenItemKw {
	t.Helper()
	b, err := os.ReadFile("testdata/itemkw-probe-golden.json")
	if err != nil {
		t.Fatalf("прочитать золотую фикстуру: %v", err)
	}
	var g goldenItemKw
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatalf("декод золотой фикстуры (обе формы auto обязаны проходить, N1): %v", err)
	}
	return g
}

func TestItemKeywordsGoldenFixtureDecodes(t *testing.T) {
	// Кейс 12 §4 плана + R2: золотая живая проба декодируется БЕЗ ошибки,
	// включая nullable avg_organic_position=null и ПОЛИМОРФНЫЙ auto
	// (объект и число 0 в одном файле — N1).
	g := loadGoldenItemKw(t)
	if g.Total != 610 {
		t.Errorf("total = %d, want 610 (проба 08.12)", g.Total)
	}
	if len(g.Data.Words) != 100 {
		t.Errorf("words = %d, want 100", len(g.Data.Words))
	}
	if len(g.Data.Dates) != 28 {
		t.Errorf("dates = %d, want 28 (окно 28д)", len(g.Data.Dates))
	}

	// Обе формы auto реально присутствуют и развязаны по Present.
	var autoObj, autoNum int
	for _, w := range g.Data.Words {
		for _, p := range w.Dates {
			if p.Auto.Present {
				autoObj++
				if p.Auto.AdType == "" {
					t.Error("auto-объект с пустым ad_type (ожидался тип кампании)")
				}
			} else {
				autoNum++
			}
		}
	}
	if autoObj == 0 || autoNum == 0 {
		t.Errorf("фикстура обязана содержать ОБЕ формы auto: объект=%d число0=%d (N1)", autoObj, autoNum)
	}
	if autoObj != 609 || autoNum != 274 {
		t.Errorf("распределение форм auto дрейфнуло: объект=%d число0=%d, want 609/274 (проба 08.12 — сверка разведки)", autoObj, autoNum)
	}

	// Nullable: avg_organic_position=null у части слов — декод без ошибки,
	// флаг IsSet честно false (null ≠ 0, R4); у остальных — задан.
	var nullAvg, setAvg int
	for _, w := range g.Data.Words {
		if w.AvgOrganicPosition.IsSet() {
			setAvg++
		} else {
			nullAvg++
		}
	}
	if nullAvg != 66 || setAvg != 100-66 {
		t.Errorf("avg_organic_position: null=%d set=%d, want 66/34 (проба 08.12)", nullAvg, setAvg)
	}

	// Первое слово пробы: query «школьный комбинезон для девочек», count=0,
	// avg_organic_position=null — живой пример nullable (R4, кейс 12).
	w0 := g.Data.Words[0]
	if w0.Query != "школьный комбинезон для девочек" {
		t.Errorf("words[0].query = %q", w0.Query)
	}
	if w0.AvgOrganicPosition.IsSet() {
		t.Error("words[0].avg_organic_position обязан быть NULL (проба: null при count=0)")
	}
}

func TestItemKeywordsGoldenFixtureKeyCompleteness(t *testing.T) {
	// R2 (schema drift): состав ключей живого ответа — ровно 17 у слова
	// (включая живые result_avg_position/wb_cluster_count, которых НЕТ в
	// примере спеки) и 10 у даты SKU. Дрейф провайдера (новое поле) заметит
	// сверка следующей разведки — фикстура фиксирует сегодняшний срез.
	b, err := os.ReadFile("testdata/itemkw-probe-golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Data struct {
			Dates map[string]map[string]any `json:"dates"`
			Words []map[string]any          `json:"words"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}

	wantWordKeys := []string{
		"addtocard", "avg_ad_position", "avg_organic_position", "avg_position",
		"conversion", "count", "dates", "itemwithorder", "opencard", "opentocart",
		"query", "query_cluster", "result_avg_position", "subjectwithorder",
		"total_found", "wb_cluster_count", "wb_count",
	}
	// Третий уровень — точки words[].dates{} (предмет разворота позиционной
	// таблицы): 7 ключей, состав = ItemKeywordDatePoint (аудит 08.12, id=249).
	wantPointKeys := []string{
		"auto", "organic_position", "position", "total_found", "traffic",
		"wb_cluster_count", "wb_count",
	}
	for i, w := range raw.Data.Words {
		if len(w) != len(wantWordKeys) {
			t.Fatalf("слово %d: ключей %d, want %d (%v)", i, len(w), len(wantWordKeys), keysOf(w))
		}
		for _, k := range wantWordKeys {
			if _, ok := w[k]; !ok {
				t.Errorf("слово %d: нет ключа %q (schema drift? — сверить разведку, R2)", i, k)
			}
		}
		points, ok := w["dates"].(map[string]any)
		if !ok {
			t.Fatalf("слово %d: dates не объект", i)
		}
		for d, pv := range points {
			point, ok := pv.(map[string]any)
			if !ok {
				t.Fatalf("слово %d дата %s: точка не объект", i, d)
			}
			if len(point) != len(wantPointKeys) {
				t.Errorf("слово %d дата %s: ключей %d, want %d (%v)", i, d, len(point), len(wantPointKeys), keysOf(point))
			}
			for _, k := range wantPointKeys {
				if _, ok := point[k]; !ok {
					t.Errorf("слово %d дата %s: нет ключа %q (schema drift? — R2)", i, d, k)
				}
			}
		}
	}

	wantDateKeys := []string{
		"avg_position", "balance", "client_price", "is_balance_capped",
		"revenue", "sales", "total_found", "traffic", "visibility", "wb_count",
	}
	for d, v := range raw.Data.Dates {
		if len(v) != len(wantDateKeys) {
			t.Fatalf("дата %s: ключей %d, want %d (%v)", d, len(v), len(wantDateKeys), keysOf(v))
		}
		for _, k := range wantDateKeys {
			if _, ok := v[k]; !ok {
				t.Errorf("дата %s: нет ключа %q", d, k)
			}
		}
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestAdAutoPolymorphicUnmarshal(t *testing.T) {
	// N1 (блокер аудита kb/54): auto — объект ИЛИ число 0. Число в структуру
	// не декодируется стандартно — свой UnmarshalJSON; null (в пробах не
	// встречался) безопасно трактуем как «кампании нет».
	var obj adAuto
	if err := json.Unmarshal([]byte(`{"cpm":0,"original_position":null,"ad_type":"b","ad_position":2}`), &obj); err != nil {
		t.Fatal(err)
	}
	if !obj.Present || obj.AdType != "b" || obj.AdPosition.Int64() != 2 {
		t.Errorf("auto-объект: %+v", obj)
	}
	if obj.OriginalPosition.IsSet() {
		t.Error("original_position=null внутри объекта → NULL (R4), не 0")
	}

	var zero adAuto
	if err := json.Unmarshal([]byte(`0`), &zero); err != nil {
		t.Fatalf("auto=0 (число) обязан декодироваться без ошибки (31%% точек, N1): %v", err)
	}
	if zero.Present {
		t.Error("auto=0 → Present=false (ad_* NULL)")
	}

	var null adAuto
	if err := json.Unmarshal([]byte(`null`), &null); err != nil {
		t.Fatal(err)
	}
	if null.Present {
		t.Error("auto=null → Present=false")
	}
}

func TestNumPtrNullVsZero(t *testing.T) {
	// R4: num разворачивает null в 0 — для nullable-полей это искажение;
	// numPtr обязан различать null и 0.
	var v numPtr
	if err := json.Unmarshal([]byte(`null`), &v); err != nil {
		t.Fatal(err)
	}
	if v.IsSet() || v.Arg() != nil {
		t.Errorf("null: set=%v arg=%v — ждём NULL, не 0", v.IsSet(), v.Arg())
	}
	if err := json.Unmarshal([]byte(`0`), &v); err != nil {
		t.Fatal(err)
	}
	if !v.IsSet() || v.Arg() == nil || v.Float() != 0 {
		t.Errorf("0: set=%v arg=%v — заданное НУЛЕВОЕ значение, не NULL", v.IsSet(), v.Arg())
	}
	// Строка с числом (спека любит строки) — тоже валидна.
	if err := json.Unmarshal([]byte(`"17.00"`), &v); err != nil {
		t.Fatal(err)
	}
	if !v.IsSet() || v.Float() != 17 {
		t.Errorf("строка-число: set=%v v=%v", v.IsSet(), v.Float())
	}
}

// ============================================================================
// Seed D1: union/дедуп/кап round-robin (план §2).
// ============================================================================

func TestBuildWordSeedUnionDedupCap(t *testing.T) {
	seed := []FrequencySeed{
		{SubjectID: 101, Word: "перчатки", Count: 900},
		{SubjectID: 101, Word: "шарф", Count: 800},
		{SubjectID: 101, Word: "шапка", Count: 700},
		{SubjectID: 102, Word: "перчатки", Count: 850}, // дубль меж предметов
		{SubjectID: 102, Word: "зонт", Count: 100},
		{SubjectID: 102, Word: "плед", Count: 90},
	}
	watch := []string{"школьный комбинезон", "перчатки", "  ", "школьный комбинезон"}

	got := buildWordSeed(watch, seed, 10)
	want := []string{
		"школьный комбинезон", // watchlist первыми (дедуп внутри + пустые игнор)
		"перчатки",            // watchlist-экземпляр; автотоп-дубль не дублируется
		"шарф",                // round-robin: ранг-2 всех предметов
		"зонт",
		"шапка", // ранг-3
		"плед",
	}
	if len(got) != len(want) {
		t.Fatalf("seed = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("seed[%d] = %q, want %q (полный: %v)", i, got[i], want[i], got)
		}
	}
}

func TestBuildWordSeedRoundRobinCap(t *testing.T) {
	// Кап обрезает round-robin'ом: 3 предмета × 3 слова, кап 5 → первый ранг
	// всех трёх + второй ранг двух. Глобальный топ-5 по count выкинул бы
	// предмет 103 целиком (его count=1..3) — кап защищает ниши (§11.6).
	seed := []FrequencySeed{
		{SubjectID: 201, Word: "a1", Count: 9},
		{SubjectID: 201, Word: "a2", Count: 8},
		{SubjectID: 201, Word: "a3", Count: 7},
		{SubjectID: 202, Word: "b1", Count: 6},
		{SubjectID: 202, Word: "b2", Count: 5},
		{SubjectID: 202, Word: "b3", Count: 4},
		{SubjectID: 203, Word: "c1", Count: 3},
		{SubjectID: 203, Word: "c2", Count: 2},
		{SubjectID: 203, Word: "c3", Count: 1},
	}
	got := buildWordSeed(nil, seed, 5)
	want := []string{"a1", "b1", "c1", "a2", "b2"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("round-robin кап: got %v, want %v", got, want)
	}
}

func TestBuildWordSeedWatchlistFillsCap(t *testing.T) {
	// Глобальный кап: watchlist входит в кап, автотопы ДОБИРАЮТСЯ до него
	// (план §2: watchlist ∪ топ-K → глобальный кап).
	seed := []FrequencySeed{{SubjectID: 1, Word: "авто", Count: 5}}
	got := buildWordSeed([]string{"цель1", "цель2"}, seed, 3)
	if strings.Join(got, ",") != "цель1,цель2,авто" {
		t.Errorf("кап с watchlist: %v", got)
	}
	// Вырожденный случай watchlist ≥ кап: автотопы не входят.
	got = buildWordSeed([]string{"цель1", "цель2", "цель3", "цель4"}, seed, 3)
	if len(got) != 3 || got[0] != "цель1" {
		t.Errorf("kap < watchlist: %v", got)
	}
}

// ============================================================================
// Фаза D1: прогоны Downloader на моках.
// ============================================================================

func TestDownloaderPhaseD1FullRun(t *testing.T) {
	// Полный прогон: D1 качает seed 2×3 = 6 слов (watchlist пуст), по 5 точек.
	src := NewMockSource()
	res, err := runMock(t, catOpts(), src)
	if err != nil {
		t.Fatal(err)
	}
	if res.KeywordWords != 6 || res.KeywordFreqRows != 30 {
		t.Errorf("D1: words=%d rows=%d, want 6/30", res.KeywordWords, res.KeywordFreqRows)
	}
	if src.KeywordFrequencyCalls != 6 {
		t.Errorf("KeywordFrequencyCalls = %d, want 6", src.KeywordFrequencyCalls)
	}
	// Порядок слов: round-robin 201-a, 301-a, 201-b, 301-b, 201-c, 301-c.
	seen := strings.Join(src.FrequencyKeywordsSeen, ",")
	want := "mock seed 201-a,mock seed 301-a,mock seed 201-b,mock seed 301-b,mock seed 201-c,mock seed 301-c"
	if seen != want {
		t.Errorf("порядок seed D1 = %s, want %s", seen, want)
	}
}

func TestDownloaderPhaseD1WatchlistAndAllowKeyword(t *testing.T) {
	// Watchlist ∪ автотопы; дедуп: слово «mock seed 301-a» не качается дважды.
	src := NewMockSource()
	opts := catOpts()
	opts.KeywordsWatchlist = []string{"перчатки", "mock seed 301-a"}
	res, err := runMock(t, opts, src)
	if err != nil {
		t.Fatal(err)
	}
	if res.KeywordWords != 7 { // 6 автотопов + «перчатки» (301-a уже в seed)
		t.Errorf("D1 watchlist: words=%d, want 7", res.KeywordWords)
	}
	found := false
	for _, w := range src.FrequencyKeywordsSeen {
		if w == "перчатки" {
			found = true
		}
	}
	if !found {
		t.Errorf("watchlist-слово не качалось: %v", src.FrequencyKeywordsSeen)
	}
}

func TestDownloaderPhaseD1TTLGateSkipsFresh(t *testing.T) {
	// TTL per word ДО запросов: свежие слова не качаются вовсе.
	w := NewDiscardWriter()
	now := time.Now()
	w.KeywordFreqFetched = map[string]time.Time{
		"mock seed 201-a": now, "mock seed 301-a": now, "mock seed 201-b": now,
		"mock seed 301-b": now, "mock seed 201-c": now,
		// «mock seed 301-c» нет в карте → stale; 201-b протух (время в прошлом).
	}
	// Против: перезапишем 201-b протухшим значением.
	w.KeywordFreqFetched["mock seed 201-b"] = now.Add(-30 * 24 * time.Hour)
	src := NewMockSource()
	dl, err := NewDownloader(src, w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Stale: 201-b (протух) + 301-c (нет строки) = 2 слова.
	if res.KeywordWords != 2 || src.KeywordFrequencyCalls != 2 {
		t.Errorf("TTL-гейт D1: words=%d calls=%d, want 2/2", res.KeywordWords, src.KeywordFrequencyCalls)
	}
	seen := strings.Join(src.FrequencyKeywordsSeen, ",")
	if seen != "mock seed 201-b,mock seed 301-c" {
		t.Errorf("перекачаны не те слова: %s", seen)
	}
}

func TestDownloaderPhaseD1ErrorContinuesQuotaFatal(t *testing.T) {
	// Ошибка слова не роняет прогон (Errors++), квота фатальна — как в B/C.
	src := &MockSource{FailKeywordFrequencyAt: "mock seed 201-a"}
	res, err := runMock(t, catOpts(), src)
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors != 1 || res.KeywordWords != 5 {
		t.Errorf("D1 ошибка слова: errors=%d words=%d, want 1/5", res.Errors, res.KeywordWords)
	}

	src = &MockSource{QuotaAtFrequencyAt: "mock seed 201-a"}
	res, err = runMock(t, catOpts(), src)
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота D1 должна быть фатальной: %v", err)
	}
	if res.KeywordWords != 0 {
		t.Errorf("после квоты слова не пишутся: %d", res.KeywordWords)
	}
	// D2 после квоты D1 не стартует (fatalErr останавливает цепочку фаз).
	if src.ItemKeywordsCalls != 0 {
		t.Errorf("D2 не должен стартовать после квоты D1: calls=%d", src.ItemKeywordsCalls)
	}
}

// ============================================================================
// Фаза D2: пагинация, TTL, allow-list, дедуп visibility-потока.
// ============================================================================

func TestDownloaderPhaseD2FullRun(t *testing.T) {
	// total=7 ≤ 500: одна страница на SKU (echo-зажим), dates сохранены ОДИН
	// раз на SKU, позиции = слова × 2 даты.
	src := NewMockSource()
	res, err := runMock(t, catOpts(), src)
	if err != nil {
		t.Fatal(err)
	}
	if res.ItemSkus != 2 || res.ItemKeywordRows != 14 || res.ItemKeywordPosRows != 28 || res.ItemVisibilityRows != 14 {
		t.Errorf("D2: skus=%d words=%d pos=%d vis=%d, want 2/14/28/14",
			res.ItemSkus, res.ItemKeywordRows, res.ItemKeywordPosRows, res.ItemVisibilityRows)
	}
	if src.ItemKeywordsCalls != 2 { // по одному на SKU
		t.Errorf("ItemKeywordsCalls = %d, want 2", src.ItemKeywordsCalls)
	}
}

func TestDownloaderPhaseD2PaginationTwoPages(t *testing.T) {
	// total=1200 > 500: max_pages=2 → 2 страницы по 500 (скоуп топ-1000),
	// 1000 слов сохранено; dates SKU-потока — ТОЛЬКО с последней страницы
	// (7 строк, не 14 — план §3 дедуп по (nm_id, date)).
	w := NewDiscardWriter()
	src := NewMockSource()
	src.ItemKeywordsRows = 1200
	dl, err := NewDownloader(src, w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if src.ItemKeywordsCalls != 4 { // 2 SKU × 2 страницы (0..500, 500..1000)
		t.Fatalf("страниц = %d, want 4 (2 SKU × max_pages=2)", src.ItemKeywordsCalls)
	}
	if res.ItemSkus != 2 {
		t.Errorf("skus=%d, want 2", res.ItemSkus)
	}
	if res.ItemKeywordRows != 2000 { // 2 SKU × 1000 слов
		t.Errorf("слов = %d, want 2000 (скоуп топ-1000/SKU)", res.ItemKeywordRows)
	}
	if res.ItemVisibilityRows != 14 { // 2 SKU × 7 дней — по ОДНОЙ странице dates на SKU
		t.Errorf("visibility = %d, want 14 (поток только с последней страницы)", res.ItemVisibilityRows)
	}
	if res.ItemKeywordPosRows != 4000 { // 2 SKU × 1000 слов × 2 даты
		t.Errorf("позиций = %d, want 4000", res.ItemKeywordPosRows)
	}
}

func TestDownloaderPhaseD2MaxPagesCap(t *testing.T) {
	// item_keywords_max_pages=1: сколько бы слов ни было — одна страница
	// (500), total известен (words_total фиксирует скоуп).
	src := NewMockSource()
	src.ItemKeywordsRows = 1200
	opts := catOpts()
	opts.ItemKeywordsMaxPages = 1
	res, err := runMock(t, opts, src)
	if err != nil {
		t.Fatal(err)
	}
	if src.ItemKeywordsCalls != 2 { // 2 SKU × 1 страница
		t.Fatalf("calls = %d, want 2", src.ItemKeywordsCalls)
	}
	if res.ItemKeywordRows != 1000 { // 2 SKU × 500
		t.Errorf("слов = %d, want 1000 (жёсткий кап 1 стр)", res.ItemKeywordRows)
	}
}

func TestDownloaderPhaseD2TTLGatePerSKU(t *testing.T) {
	// TTL per SKU: снапшот 162301001 сегодняшней датой → свеж, качается
	// только 162301002 (stale-подмножество).
	w := NewDiscardWriter()
	w.ItemKwSnapshots = map[int64]string{
		162301001: time.Now().Format("2006-01-02"),
	}
	src := NewMockSource()
	dl, err := NewDownloader(src, w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.ItemSkus != 1 || len(src.ItemKeywordsSeen) != 1 || src.ItemKeywordsSeen[0] != 162301002 {
		t.Errorf("TTL-гейт D2: skus=%d seen=%v, want 1/[162301002]", res.ItemSkus, src.ItemKeywordsSeen)
	}
}

func TestDownloaderPhaseD2SKUAllowlist(t *testing.T) {
	// Allow-list поверх топа (в конец, Weight=0) + дедуп против топа.
	src := NewMockSource()
	opts := catOpts()
	opts.ItemKeywordsSKUAllowlist = []int64{999999001, 999999001, 162301001, -5}
	res, err := runMock(t, opts, src)
	if err != nil {
		t.Fatal(err)
	}
	if res.ItemSkus != 3 { // 2 топ + 1 новый allow
		t.Errorf("allow-sku: skus=%d, want 3", res.ItemSkus)
	}
	seen := src.ItemKeywordsSeen
	if len(seen) != 3 || seen[2] != 999999001 {
		t.Errorf("allow-SKU должен качаться последним: %v", seen)
	}
}

func TestDownloaderPhaseD2ErrorContinuesQuotaFatal(t *testing.T) {
	// Ошибка SKU не роняет прогон; квота на первом SKU фатальна.
	src := &MockSource{FailItemKeywordsAt: 162301001}
	res, err := runMock(t, catOpts(), src)
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors != 1 || res.ItemSkus != 1 {
		t.Errorf("D2 ошибка SKU: errors=%d skus=%d, want 1/1", res.Errors, res.ItemSkus)
	}

	src = &MockSource{QuotaAtItemKeywordsAt: 162301001}
	res, err = runMock(t, catOpts(), src)
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота D2 фатальна: %v", err)
	}
	if res.ItemSkus != 0 {
		t.Errorf("после квоты SKU не пишутся: %d", res.ItemSkus)
	}
}

func TestDownloaderPhaseD2FocusFromAllowlistOnly(t *testing.T) {
	// Фокус пуст (operational_sales пуст и allow-list не задан) — фаза
	// пропущена с логом, 0 запросов.
	w := NewDiscardWriter()
	w.FocusSKUs = []int64{}
	src := NewMockSource()
	dl, err := NewDownloader(src, w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if src.ItemKeywordsCalls != 0 || res.ItemSkus != 0 {
		t.Errorf("пустой фокус: calls=%d skus=%d, want 0/0", src.ItemKeywordsCalls, res.ItemSkus)
	}
}

func TestDownloaderPhaseDWarnWhenSkipped(t *testing.T) {
	// Кейс 11 §4 плана (симметрия N2 P4.2): --allow-keyword/--allow-sku при
	// скипнутых фазах D — warn «не применяется», данные не теряются молча.
	var progress []string
	opts := phaseOpts(t, "catchup") // D-пара в skip у catchup
	opts.KeywordsWatchlist = []string{"перчатки"}
	opts.ItemKeywordsSKUAllowlist = []int64{12345}
	opts.OnProgress = func(msg string) { progress = append(progress, msg) }
	src := NewMockSource()
	res, err := runMock(t, opts, src)
	if err != nil {
		t.Fatal(err)
	}
	if src.KeywordFrequencyCalls != 0 || src.ItemKeywordsCalls != 0 {
		t.Errorf("фазы D скипнуты: freq=%d items=%d", src.KeywordFrequencyCalls, src.ItemKeywordsCalls)
	}
	if res.KeywordWords != 0 || res.ItemSkus != 0 {
		t.Errorf("счётчики D при скипе: %+v", res)
	}
	var warnedKw, warnedSku bool
	for _, m := range progress {
		if strings.Contains(m, "не применяется") && strings.Contains(m, "allow-keyword") {
			warnedKw = true
		}
		if strings.Contains(m, "не применяется") && strings.Contains(m, "allow-sku") {
			warnedSku = true
		}
	}
	if !warnedKw || !warnedSku {
		t.Errorf("warn-ы кейса 11: kw=%v sku=%v (лог: %v)", warnedKw, warnedSku, progress)
	}
}

func TestDownloaderPhaseDDryRun(t *testing.T) {
	// DryRun качает, но не пишет (счётчики растут, writer пуст).
	w := NewDiscardWriter()
	opts := catOpts()
	opts.DryRun = true
	dl, err := NewDownloader(NewMockSource(), w, opts)
	if err != nil {
		t.Fatal(err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if w.KeywordFreqSaved() != 0 || w.ItemKeywordSaved() != 0 ||
		w.ItemPositionsSaved() != 0 || w.ItemVisibilitySaved() != 0 {
		t.Error("dry-run не должен писать D-строки")
	}
	if res.KeywordWords != 6 || res.ItemSkus != 2 || res.ItemKeywordRows != 14 {
		t.Errorf("dry-run должен скачивать D: %+v", res)
	}
}

func TestItemKeywordPositionRowsAdNullOnAutoZero(t *testing.T) {
	// N1: разворот позиций — слово с auto-объектом и слово с auto=0:
	// у второго ВСЕ ad_* NULL (AdType=nil, numPtr не заданы).
	words := []ItemKeywordRow{
		{
			NmID: 1, SnapshotDate: "2026-12-07", Query: "объект",
			Dates: map[string]ItemKeywordDatePoint{
				"2026-12-01": {
					Position: 2,
					Auto:     adAuto{Present: true, CPM: num(50), AdType: "b", AdPosition: num(3)},
				},
			},
		},
		{
			NmID: 1, SnapshotDate: "2026-12-07", Query: "ноль",
			Dates: map[string]ItemKeywordDatePoint{
				"2026-12-01": {Position: 7, Auto: adAuto{}}, // auto=0 → Present=false
			},
		},
	}
	rows := itemKeywordPositionRows(words)
	if len(rows) != 2 {
		t.Fatalf("позиций %d, want 2", len(rows))
	}
	// Сортировка по query: «ноль» < «объект».
	if rows[0].Query != "ноль" || rows[1].Query != "объект" {
		t.Fatalf("порядок позиций: %v", rows)
	}
	if rows[0].AdType != nil || rows[0].AdCPM.IsSet() || rows[0].AdPosition.IsSet() || rows[0].AdOriginalPosition.IsSet() {
		t.Errorf("auto=0 → ВСЕ ad_* NULL: %+v", rows[0])
	}
	if rows[1].AdType == nil || *rows[1].AdType != "b" || !rows[1].AdCPM.IsSet() || rows[1].AdCPM.Float() != 50 {
		t.Errorf("auto-объект → ad_* заполнены: %+v", rows[1])
	}
	if rows[1].AdOriginalPosition.IsSet() {
		t.Error("original_position=null внутри объекта → NULL (R4)")
	}
}
