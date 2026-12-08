package mpstats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestNumUnmarshal(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{`17.5`, 17.5},
		{`"17.00"`, 17.0}, // пример спеки /subject/list — комиссии строками
		{`" 42.5 "`, 42.5},
		{`null`, 0},
		{`""`, 0},
		{`233882514024`, 233882514024},
	}
	for _, c := range cases {
		var n num
		if err := json.Unmarshal([]byte(c.in), &n); err != nil {
			t.Fatalf("unmarshal %s: %v", c.in, err)
		}
		if n.Float() != c.want {
			t.Errorf("unmarshal %s = %v, want %v", c.in, n.Float(), c.want)
		}
	}
	if err := json.Unmarshal([]byte(`"abc"`), new(num)); err == nil {
		t.Error("нечисловая строка должна давать ошибку")
	}
}

func TestSubjectBaseNameAndMatchKey(t *testing.T) {
	cases := []struct{ in, base, key string }{
		{"Мужчинам / Одежда / Футболки", "Футболки", "ФУТБОЛКИ"},
		{"Посуда и инвентарь / Кружки", "Кружки", "КРУЖКИ"},
		{"Футболки", "Футболки", "ФУТБОЛКИ"},
		{"  Пледы  ", "Пледы", "ПЛЕДЫ"},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := SubjectBaseName(c.in); got != c.base {
			t.Errorf("SubjectBaseName(%q) = %q, want %q", c.in, got, c.base)
		}
		if got := MatchKey(c.in); got != c.key {
			t.Errorf("MatchKey(%q) = %q, want %q", c.in, got, c.key)
		}
	}
}

func TestSubjectRowUnmarshalKeepsRaw(t *testing.T) {
	src := `{"id":812,"name":"Посуда и инвентарь / Кружки","commision_fbo":"37.50","commision_fbs":42,"revenue":233882514024}`
	var r SubjectRow
	if err := json.Unmarshal([]byte(src), &r); err != nil {
		t.Fatal(err)
	}
	if r.ID != 812 || r.Name != "Посуда и инвентарь / Кружки" {
		t.Fatalf("декодирование полей: %+v", r)
	}
	if r.CommisionFBO.Float() != 37.5 {
		t.Errorf("commision_fbo строкой: got %v", r.CommisionFBO.Float())
	}
	if r.CommisionFBS.Float() != 42 {
		t.Errorf("commision_fbs числом: got %v", r.CommisionFBS.Float())
	}
	if string(r.Raw) != src {
		t.Errorf("Raw не совпадает с исходным JSON")
	}
}

func TestSellerRowUnmarshalKeepsRaw(t *testing.T) {
	// Живая строка /subject/sellers (проба kb/46): дробные rating/comments/
	// percent, пустой inn; rating=0 — «нет данных» у отдельного продавца.
	src := `{"position":138,"id":250123076,"name":"ООО Гармония","inn":"",` +
		`"items":607,"items_with_sells":153,"items_with_sells_percent":25.21,` +
		`"brands":86,"brands_with_sells":34,"brands_with_sells_percent":39.53,` +
		`"sales":3325,"sales_estimated":0,"revenue":947630,` +
		`"revenue_estimated":0,"revenue_estimated_before_spp":0,` +
		`"sales_per_items_average":5.48,"sales_per_items_with_sells_average":21.73,` +
		`"revenue_per_items_average":1561.13,"revenue_per_items_with_sells_average":6193.66,` +
		`"balance":3638,"balance_price":2177505,"avg_price":598.54,` +
		`"rating":4.83,"comments":214.83,` +
		`"graph_sales":[1,2],"graph_sales_estimated":[0,0],"graph_revenue":[100,200],"graph_revenue_estimated":[0,0]}`
	var r SellerRow
	if err := json.Unmarshal([]byte(src), &r); err != nil {
		t.Fatal(err)
	}
	if r.Position != 138 || r.SellerID != 250123076 || r.Name != "ООО Гармония" || r.INN != "" {
		t.Fatalf("декодирование полей: %+v", r)
	}
	if r.ItemsWithSellsPercent.Float() != 25.21 || r.Rating.Float() != 4.83 || r.Comments.Float() != 214.83 {
		t.Errorf("дробные: percent=%v rating=%v comments=%v",
			r.ItemsWithSellsPercent.Float(), r.Rating.Float(), r.Comments.Float())
	}
	if r.Revenue.Float() != 947630 || r.Balance.Int64() != 3638 {
		t.Errorf("целые: revenue=%v balance=%d", r.Revenue.Float(), r.Balance.Int64())
	}
	if string(r.Raw) != src {
		t.Errorf("Raw не совпадает с исходным JSON")
	}

	// rating=0 — легальное «нет данных» (у ООО РВБ в Костюмах), не ошибка.
	var zero SellerRow
	if err := json.Unmarshal([]byte(`{"position":1,"id":1,"rating":0,"comments":0}`), &zero); err != nil {
		t.Fatal(err)
	}
	if zero.Rating.Float() != 0 {
		t.Errorf("rating=0: got %v", zero.Rating.Float())
	}
}

// runMock прогоняет Downloader на MockSource+DiscardWriter.
func runMock(t *testing.T, opts DownloadOptions, src *MockSource) (*DownloadResult, error) {
	t.Helper()
	if src == nil {
		src = NewMockSource()
	}
	dl, err := NewDownloader(src, NewDiscardWriter(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return dl.Run(context.Background())
}

func TestDownloaderHappyPath(t *testing.T) {
	res, err := runMock(t, DownloadOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Матчинг: Футболки ambiguous (два кандидата), Костюмы+Брюки matched,
	// Несуществующий предмет unmatched.
	if res.Matched != 2 || res.Ambiguous != 1 || res.Unmatched != 1 {
		t.Errorf("матчинг: matched=%d ambiguous=%d unmatched=%d", res.Matched, res.Ambiguous, res.Unmatched)
	}
	// Справочник перекачан (DiscardWriter всегда «протух»): 4 предмета.
	if res.SubjectsLoaded != 4 || res.SubjectsFresh {
		t.Errorf("справочник: loaded=%d fresh=%v", res.SubjectsLoaded, res.SubjectsFresh)
	}
	// 2 предмета × (7 daily + 12 items + 5 sellers).
	if res.DailyRows != 14 {
		t.Errorf("daily rows = %d, want 14", res.DailyRows)
	}
	if res.ItemRows != 24 {
		t.Errorf("item rows = %d, want 24", res.ItemRows)
	}
	if res.SellerRows != 10 {
		t.Errorf("seller rows = %d, want 10", res.SellerRows)
	}
	if res.Errors != 0 {
		t.Errorf("errors = %d, want 0", res.Errors)
	}
}

func TestDownloaderOverride(t *testing.T) {
	res, err := runMock(t, DownloadOptions{
		SubjectOverrides: map[string]int64{"Футболки": 101},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Matched != 3 || res.Ambiguous != 0 {
		t.Errorf("override: matched=%d ambiguous=%d, want 3/0", res.Matched, res.Ambiguous)
	}
	if res.DailyRows != 21 {
		t.Errorf("daily = %d, want 21 (3 предмета × 7)", res.DailyRows)
	}
}

func TestDownloaderDryRun(t *testing.T) {
	w := NewDiscardWriter()
	dl, err := NewDownloader(NewMockSource(), w, DownloadOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if w.SubjectsSaved() != 0 || w.DailySaved() != 0 || w.ItemsSaved() != 0 || w.SellersSaved() != 0 || w.MatchSaved() != 0 || w.KeywordsSaved() != 0 {
		t.Error("dry-run не должен писать")
	}
	if res.DailyRows != 14 || res.ItemRows != 24 || res.SellerRows != 10 || res.KeywordRows != 60 {
		t.Errorf("dry-run должен скачивать: daily=%d items=%d sellers=%d keywords=%d", res.DailyRows, res.ItemRows, res.SellerRows, res.KeywordRows)
	}
}

func TestDownloaderSubjectErrorContinues(t *testing.T) {
	src := &MockSource{FailByDateAt: 201} // Костюмы падают, Брюки — нет
	res, err := runMock(t, DownloadOptions{}, src)
	if err != nil {
		t.Fatalf("ошибка предмета не должна ронять прогон: %v", err)
	}
	if res.Errors != 1 {
		t.Errorf("errors = %d, want 1", res.Errors)
	}
	if res.DailyRows != 7 {
		t.Errorf("daily = %d, want 7 (только Брюки)", res.DailyRows)
	}
	if res.ItemRows != 12 {
		t.Errorf("items = %d, want 12 (только Брюки)", res.ItemRows)
	}
	if res.SellerRows != 5 {
		t.Errorf("sellers = %d, want 5 (только Брюки)", res.SellerRows)
	}
}

func TestDownloaderSellersErrorContinues(t *testing.T) {
	// Костюмы (201) падают ТОЛЬКО на sellers: daily+items записаны, прогон
	// продолжается на Брюках — независимая Errors-политика третьего вызова.
	src := &MockSource{FailSellersAt: 201}
	res, err := runMock(t, DownloadOptions{}, src)
	if err != nil {
		t.Fatalf("ошибка sellers не должна ронять прогон: %v", err)
	}
	if res.Errors != 1 {
		t.Errorf("errors = %d, want 1", res.Errors)
	}
	if res.DailyRows != 14 || res.ItemRows != 24 {
		t.Errorf("daily/items должны быть полными: daily=%d items=%d", res.DailyRows, res.ItemRows)
	}
	if res.SellerRows != 5 {
		t.Errorf("sellers = %d, want 5 (только Брюки)", res.SellerRows)
	}
	if src.SellersCalls != 2 {
		t.Errorf("SellersCalls = %d, want 2", src.SellersCalls)
	}
}

func TestDownloaderSellersQuotaFatal(t *testing.T) {
	// Квота на sellers первого предмета (Брюки 301 — первый по сортировке):
	// daily+items первого предмета записаны, но sellers и все последующие
	// предметы не обрабатываются — квота фатальна как в by_date/items.
	src := &MockSource{QuotaAtSellers: 301}
	res, err := runMock(t, DownloadOptions{}, src)
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота на sellers должна быть фатальной, got err=%v", err)
	}
	if res.SellerRows != 0 {
		t.Errorf("после квоты sellers не записываются, sellers=%d", res.SellerRows)
	}
	if res.DailyRows != 7 || res.ItemRows != 12 {
		t.Errorf("первый предмет до квоты: daily=%d items=%d, want 7/12", res.DailyRows, res.ItemRows)
	}
}

func TestDownloaderQuotaFatal(t *testing.T) {
	// Порядок предметов отсортирован по имени: Брюки (301) — первый.
	// Квота на первом предмете → ни один daily-ряд не записан.
	src := &MockSource{QuotaAtByDate: 301}
	res, err := runMock(t, DownloadOptions{}, src)
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота должна быть фатальной, got err=%v", err)
	}
	if res.DailyRows != 0 {
		t.Errorf("после квоты предметы не обрабатываются, daily=%d", res.DailyRows)
	}
}

func TestDownloaderKeywordsHappyPath(t *testing.T) {
	// Один предмет (LimitSubjects=1): mock отдаёт 30 фраз, TopKeywords по
	// умолчанию 1000 > 30 → срез не режет, все 30 сохраняются.
	res, err := runMock(t, DownloadOptions{LimitSubjects: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.KeywordRows != 30 {
		t.Errorf("keyword rows = %d, want 30", res.KeywordRows)
	}
}

// kwCapture — обёртка DiscardWriter, запоминающая строки keywords
// (для проверки среза TopKeywords: какие именно фразы дошли до Writer).
type kwCapture struct {
	*DiscardWriter
	saved []KeywordRow
}

func (w *kwCapture) SaveSubjectKeywords(_ context.Context, rows []KeywordRow) (int, error) {
	w.saved = append(w.saved, rows...)
	return len(rows), nil
}

func TestDownloaderKeywordsTopSlice(t *testing.T) {
	// TopKeywords=10 при 30 фразах мока: сохраняются РОВНО первые 10 по
	// count desc (у мока count убывающий 1000-i → это word «mock keyword 0..9»).
	w := &kwCapture{DiscardWriter: NewDiscardWriter()}
	dl, err := NewDownloader(NewMockSource(), w, DownloadOptions{TopKeywords: 10, LimitSubjects: 1})
	if err != nil {
		t.Fatal(err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.KeywordRows != 10 {
		t.Fatalf("keyword rows = %d, want 10", res.KeywordRows)
	}
	if len(w.saved) != 10 {
		t.Fatalf("writer получил %d строк, want 10", len(w.saved))
	}
	for i, row := range w.saved {
		if want := num(1000 - i); row.Count != want {
			t.Errorf("строка %d: count = %v, want %v (сортировка по count desc)", i, row.Count, want)
		}
		if want := fmt.Sprintf("mock keyword %d", i); row.Word != want {
			t.Errorf("строка %d: word = %q, want %q", i, row.Word, want)
		}
	}
}

func TestDownloaderKeywordsErrorContinues(t *testing.T) {
	// Костюмы (201) падают ТОЛЬКО на keywords: daily/items/sellers записаны,
	// Брюки обрабатываются полностью — независимая Errors-политика четвёртого
	// вызова.
	src := &MockSource{FailKeywordsAt: 201}
	res, err := runMock(t, DownloadOptions{}, src)
	if err != nil {
		t.Fatalf("ошибка keywords не должна ронять прогон: %v", err)
	}
	if res.Errors != 1 {
		t.Errorf("errors = %d, want 1", res.Errors)
	}
	if res.DailyRows != 14 || res.ItemRows != 24 || res.SellerRows != 10 {
		t.Errorf("daily/items/sellers должны быть полными: daily=%d items=%d sellers=%d",
			res.DailyRows, res.ItemRows, res.SellerRows)
	}
	if res.KeywordRows != 30 {
		t.Errorf("keywords = %d, want 30 (только Брюки)", res.KeywordRows)
	}
	if src.KeywordsCalls != 2 {
		t.Errorf("KeywordsCalls = %d, want 2", src.KeywordsCalls)
	}
}

func TestDownloaderKeywordsQuotaFatal(t *testing.T) {
	// Квота на keywords первого предмета (Брюки 301 — первый по сортировке):
	// daily/items/sellers первого предмета записаны, keywords — нет; прогон
	// останавливается (квота фатальна, как в by_date/items/sellers).
	src := &MockSource{QuotaAtKeywords: 301}
	res, err := runMock(t, DownloadOptions{}, src)
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота на keywords должна быть фатальной, got err=%v", err)
	}
	if res.KeywordRows != 0 {
		t.Errorf("после квоты keywords не записываются, keywords=%d", res.KeywordRows)
	}
	if res.DailyRows != 7 || res.ItemRows != 12 || res.SellerRows != 5 {
		t.Errorf("первый предмет до квоты: daily=%d items=%d sellers=%d, want 7/12/5",
			res.DailyRows, res.ItemRows, res.SellerRows)
	}
}

func TestNewDownloaderDateShift(t *testing.T) {
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	yesterday := time.Now().In(timeMoscow()).AddDate(0, 0, -1).Format("2006-01-02")

	dl, err := NewDownloader(NewMockSource(), NewDiscardWriter(), DownloadOptions{Date: today})
	if err != nil {
		t.Fatal(err)
	}
	if dl.opts.Date != yesterday {
		t.Errorf("«сегодня» должно сдвигаться на вчера: %s", dl.opts.Date)
	}

	dl2, err := NewDownloader(NewMockSource(), NewDiscardWriter(), DownloadOptions{Date: "2026-12-01"})
	if err != nil {
		t.Fatal(err)
	}
	if dl2.opts.Date != "2026-12-01" {
		t.Errorf("явная дата должна сохраняться: %s", dl2.opts.Date)
	}

	if _, err := NewDownloader(NewMockSource(), NewDiscardWriter(), DownloadOptions{WindowDays: 1}); err == nil {
		t.Error("window_days=1 (d1=d2) должен отклоняться")
	}
}

func TestMockSourceDateContract(t *testing.T) {
	src := NewMockSource()
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	// Downloader с датой «сегодня» сдвигается на вчера — контракт соблюдается,
	// прогон зелёный (см. TestNewDownloaderDateShift). Здесь — прямая проверка
	// источника: d2=сегодня должно падать.
	if _, err := src.SubjectByDate(context.Background(), 1, "2026-01-01", today); err == nil {
		t.Error("d2=сегодня должен отклоняться источником")
	}
}

// ============================================================================
// Фаза C: категорийный rollup (P4, kb/48). Мок: 2 сматченных предмета
// (Брюки 301, Костюмы 201), мост по 6 связок на предмет (3 общих + 3 своих,
// у 201 — витрина вне словаря), фокус-union 9 путей, словарь 9 путей,
// промо-пути товаров: 2 с чистым суффиксом + 1 без соответствия.
// ============================================================================

// catOpts — опции с полным набором фаз (нулевой PhaseSet = полный; явно
// для читаемости).
func catOpts() DownloadOptions {
	return DownloadOptions{Phases: PhaseSet{Name: PhaseSetFull}}
}

// phaseOpts — опции с набором из canonicalSets (P4.1).
func phaseOpts(t *testing.T, name string) DownloadOptions {
	t.Helper()
	ps, err := ResolvePhases(name, "", canonicalSets())
	if err != nil {
		t.Fatal(err)
	}
	return DownloadOptions{Phases: ps}
}

func firstOpIndex(log []string, op string) int {
	for i, s := range log {
		if s == op {
			return i
		}
	}
	return -1
}

func TestDownloaderCategoryHappyPath(t *testing.T) {
	src := NewMockSource()
	var progress []string
	opts := catOpts()
	opts.OnProgress = func(msg string) { progress = append(progress, msg) }
	res, err := runMock(t, opts, src)
	if err != nil {
		t.Fatal(err)
	}

	// Фаза B прошла до C (2 предмета × 30 фраз).
	if res.KeywordRows != 60 {
		t.Fatalf("фаза B должна пройти до C: keywords=%d, want 60", res.KeywordRows)
	}

	// C1: справочник — весь словарь одним запросом.
	if src.CategoryListCalls != 1 || res.CategoryRows != 9 {
		t.Errorf("C1: list calls=%d rows=%d, want 1/9", src.CategoryListCalls, res.CategoryRows)
	}
	// C1: алиасы — 3 промо-пути (2 чистых + 1 NULL), перестроены локально.
	if res.CategoryAliasRows != 3 {
		t.Errorf("C1: aliases=%d, want 3", res.CategoryAliasRows)
	}
	// C2: мост — полный список по 2 предметам (6+6), БЕЗ среза топ-K.
	if src.SubjectCategoriesCalls != 2 || res.SubjectCategoryRows != 12 {
		t.Errorf("C2: bridge calls=%d rows=%d, want 2/12 (полный список)", src.SubjectCategoriesCalls, res.SubjectCategoryRows)
	}
	// C3: фокус — union 9 путей (cap 200 не режет), по каждому by_date(7)+sellers(5).
	if src.CategoryByDateCalls != 9 || src.CategorySellersCalls != 9 {
		t.Errorf("C3: bydate=%d sellers=%d, want 9/9", src.CategoryByDateCalls, src.CategorySellersCalls)
	}
	if res.CategoryDailyRows != 63 || res.CategorySellerRows != 45 {
		t.Errorf("C3: daily=%d sellers=%d, want 63/45", res.CategoryDailyRows, res.CategorySellerRows)
	}
	if res.Errors != 0 {
		t.Errorf("errors=%d, want 0", res.Errors)
	}

	// Порядок фаз: C1 (list) → C2 (мост) → C3 (by_date → sellers).
	il := firstOpIndex(src.OpLog, "category/list")
	ib := firstOpIndex(src.OpLog, "subject/categories")
	id := firstOpIndex(src.OpLog, "category/by_date")
	is := firstOpIndex(src.OpLog, "category/sellers")
	if il < 0 || ib < 0 || id < 0 || is < 0 {
		t.Fatalf("OpLog неполон: %v", src.OpLog)
	}
	if !(il < ib && ib < id && id < is) {
		t.Errorf("порядок фаз C нарушен: list=%d bridge=%d bydate=%d sellers=%d (%v)", il, ib, id, is, src.OpLog)
	}

	// Витрина вне справочника (аудит V2) НЕ отбрасывается: «Сделано в
	// России/Перчатки» — в фокус-наборе; лог содержит предупреждение.
	inFocus := false
	for _, p := range src.CategoryByDatePaths {
		if p == "Сделано в России/Перчатки" {
			inFocus = true
		}
	}
	if !inFocus {
		t.Errorf("путь вне справочника выпал из фокуса: %v", src.CategoryByDatePaths)
	}
	warned := false
	for _, m := range progress {
		if strings.Contains(m, "вне справочника") && strings.Contains(m, "Сделано в России/Перчатки") {
			warned = true
		}
	}
	if !warned {
		t.Error("нет dllog-предупреждения о путях вне справочника")
	}
}

func TestDownloaderPhasesNocategoriesSkipsPhaseC(t *testing.T) {
	// nocategories — воспроизведение снятого categories_enabled=false:
	// весь C-блок пропущен ДО запросов, поведение P1-P3 не меняется.
	src := NewMockSource()
	res, err := runMock(t, phaseOpts(t, "nocategories"), src)
	if err != nil {
		t.Fatal(err)
	}
	if src.CategoryListCalls != 0 || src.SubjectCategoriesCalls != 0 ||
		src.CategoryByDateCalls != 0 || src.CategorySellersCalls != 0 {
		t.Errorf("фаза C должна быть пропущена целиком: list=%d bridge=%d bydate=%d sellers=%d",
			src.CategoryListCalls, src.SubjectCategoriesCalls, src.CategoryByDateCalls, src.CategorySellersCalls)
	}
	if res.CategoryRows != 0 || res.SubjectCategoryRows != 0 || res.CategoryDailyRows != 0 || res.CategorySellerRows != 0 {
		t.Errorf("категорийные счётчики должны быть нулевыми: %+v", res)
	}
	// Поведение P1-P3 не меняется.
	if res.DailyRows != 14 || res.KeywordRows != 60 {
		t.Errorf("фаза B: daily=%d keywords=%d, want 14/60", res.DailyRows, res.KeywordRows)
	}
	// Скипнутые фазы видны в результате (для mpstats_runs и Done-строки):
	// P5 — 6 скипов (4 фазы C + D-пара: скоуп «только B» не меняется).
	if len(res.PhasesDisabled) != 6 {
		t.Errorf("PhasesDisabled = %v, want 6 фаз C+D", res.PhasesDisabled)
	}
}

func TestDownloaderPhasesCatchupSkipsB(t *testing.T) {
	// catchup: вся четвёрка B скипнута ДО запросов (мок не получает ни одного
	// вызова B-ручек), фаза A + C-блок идут; счётчики B нулевые.
	src := NewMockSource()
	res, err := runMock(t, phaseOpts(t, "catchup"), src)
	if err != nil {
		t.Fatal(err)
	}
	if src.ByDateCalls != 0 || src.ItemsCalls != 0 || src.SellersCalls != 0 || src.KeywordsCalls != 0 {
		t.Errorf("B-ручки не должны зваться: by_date=%d items=%d sellers=%d keywords=%d",
			src.ByDateCalls, src.ItemsCalls, src.SellersCalls, src.KeywordsCalls)
	}
	if res.DailyRows != 0 || res.ItemRows != 0 || res.SellerRows != 0 || res.KeywordRows != 0 {
		t.Errorf("счётчики B должны быть нулевыми: daily=%d items=%d sellers=%d keywords=%d",
			res.DailyRows, res.ItemRows, res.SellerRows, res.KeywordRows)
	}
	// Фаза A и C работают: справочник перекачан, мост по 2 предметам, C3 — 9 путей.
	if res.SubjectsLoaded != 4 {
		t.Errorf("фаза A всегда: subjects=%d, want 4", res.SubjectsLoaded)
	}
	if src.CategoryListCalls != 1 || src.SubjectCategoriesCalls != 2 ||
		src.CategoryByDateCalls != 9 || src.CategorySellersCalls != 9 {
		t.Errorf("C-блок catchup: list=%d bridge=%d bydate=%d sellers=%d, want 1/2/9/9",
			src.CategoryListCalls, src.SubjectCategoriesCalls, src.CategoryByDateCalls, src.CategorySellersCalls)
	}
	if len(res.PhasesDisabled) != 6 || res.PhasesDisabled[0] != "subjects_by_date" {
		t.Errorf("PhasesDisabled = %v (P5: B-четвёрка + D-пара)", res.PhasesDisabled)
	}
	// Алиасов нет: промо-пути берутся из B-фазы items, а она скипнута.
	if res.CategoryAliasRows != 0 {
		t.Errorf("aliases = %d, want 0 (нет items — нет промо-путей)", res.CategoryAliasRows)
	}
}

func TestDownloaderPhasesNofocusKeepsDictionaryOnly(t *testing.T) {
	// nofocus (замена category_rollup_enabled=false): B + C1 справочник
	// обновляется, мост и фокус-цикл скипнуты.
	src := NewMockSource()
	res, err := runMock(t, phaseOpts(t, "nofocus"), src)
	if err != nil {
		t.Fatal(err)
	}
	if src.CategoryListCalls != 1 || res.CategoryRows != 9 || res.CategoryAliasRows != 3 {
		t.Errorf("C1 должен работать: list=%d rows=%d aliases=%d",
			src.CategoryListCalls, res.CategoryRows, res.CategoryAliasRows)
	}
	if src.SubjectCategoriesCalls != 0 || src.CategoryByDateCalls != 0 || src.CategorySellersCalls != 0 {
		t.Errorf("C2/C3 должны быть скипнуты: bridge=%d bydate=%d sellers=%d",
			src.SubjectCategoriesCalls, src.CategoryByDateCalls, src.CategorySellersCalls)
	}
	if res.DailyRows != 14 || res.KeywordRows != 60 {
		t.Errorf("фаза B: daily=%d keywords=%d, want 14/60", res.DailyRows, res.KeywordRows)
	}
}

func TestDownloaderPhasesCustomSetRollupOffKeepsBridge(t *testing.T) {
	// Произвольный yaml-набор «rollup off» (прежнее поведение
	// category_rollup_enabled=false): мост C2 работает, C3 скипнут целиком —
	// независимые гейты category_daily/category_sellers.
	sets := map[string][]string{"rollupoff": {"category_daily", "category_sellers"}}
	ps, err := ResolvePhases("rollupoff", "", sets)
	if err != nil {
		t.Fatal(err)
	}
	src := NewMockSource()
	res, err := runMock(t, DownloadOptions{Phases: ps}, src)
	if err != nil {
		t.Fatal(err)
	}
	if src.SubjectCategoriesCalls != 2 || res.SubjectCategoryRows != 12 {
		t.Errorf("C2 должен работать: bridge=%d rows=%d", src.SubjectCategoriesCalls, res.SubjectCategoryRows)
	}
	if src.CategoryByDateCalls != 0 || src.CategorySellersCalls != 0 {
		t.Errorf("C3 должен быть скипнут: bydate=%d sellers=%d", src.CategoryByDateCalls, src.CategorySellersCalls)
	}
}

func TestDownloaderPhasesSplitCategoryDailyOnly(t *testing.T) {
	// Разлучение пары окна (F1, kb/49): только category_sellers без
	// category_daily. С P4.2 такой набор НЕ собирается через резолвер
	// (fail-fast, см. phases_test) — здесь строим PhaseSet напрямую, чтобы
	// держать покрытие гейтов downloader: independent-гейты C3 работают
	// каждый сам по себе, sellers качается, daily нет.
	ps := PhaseSet{Name: "dailyoff", disabled: map[Phase]bool{PhaseCategoryDaily: true}}
	src := NewMockSource()
	res, err := runMock(t, DownloadOptions{Phases: ps}, src)
	if err != nil {
		t.Fatal(err)
	}
	if src.CategoryByDateCalls != 0 || res.CategoryDailyRows != 0 {
		t.Errorf("category_daily должен быть скипнут: bydate=%d rows=%d", src.CategoryByDateCalls, res.CategoryDailyRows)
	}
	if src.CategorySellersCalls != 9 || res.CategorySellerRows != 45 {
		t.Errorf("category_sellers должен работать: sellers=%d rows=%d", src.CategorySellersCalls, res.CategorySellerRows)
	}
}

func TestDownloaderCategoryCapByWeight(t *testing.T) {
	// Мост мока: union 9 путей; cap=3 должен оставить ровно три ОБЩИЕ
	// категории (Σrevenue двух предметов) в порядке веса desc.
	src := NewMockSource()
	opts := catOpts()
	opts.MaxCategories = 3
	res, err := runMock(t, opts, src)
	if err != nil {
		t.Fatal(err)
	}
	if src.CategoryByDateCalls != 3 || src.CategorySellersCalls != 3 {
		t.Fatalf("cap=3: bydate=%d sellers=%d, want 3/3", src.CategoryByDateCalls, src.CategorySellersCalls)
	}
	want := []string{"Женщинам/Джинсы", "Женщинам/Брюки/Брюки", "Мужчинам/Одежда/Футболки"}
	if len(src.CategoryByDatePaths) != 3 {
		t.Fatalf("фокус-путей %d, want 3: %v", len(src.CategoryByDatePaths), src.CategoryByDatePaths)
	}
	for i, p := range src.CategoryByDatePaths {
		if p != want[i] {
			t.Errorf("фокус[%d]=%q, want %q (отбор по Σrevenue desc): %v", i, p, want[i], src.CategoryByDatePaths)
		}
	}
	if res.CategoryDailyRows != 21 { // 3 категории × 7 дней
		t.Errorf("daily=%d, want 21", res.CategoryDailyRows)
	}
}

func TestDownloaderCategoryAllowlistAddsFocus(t *testing.T) {
	// Allow-list фокуса C3 (P4.2): путь вне топа добавляется В КОНЕЦ фокуса
	// (Weight=0, FromAllowlist), качается обеими ручками в том же окне.
	// Дубликат внутри списка и пустой путь игнорируются.
	src := NewMockSource()
	opts := catOpts()
	opts.CategoryAllowlist = []string{
		"СИЗ/Перчатки защитные", // вне топа мока (9 путей моста)
		"СИЗ/Перчатки защитные", // дубль внутри allow-list'а
		"   ", // пустой — игнор
	}
	res, err := runMock(t, opts, src)
	if err != nil {
		t.Fatal(err)
	}
	// 9 топ-путей + 1 allow-путь = 10 циклов по 2 ручки.
	if src.CategoryByDateCalls != 10 || src.CategorySellersCalls != 10 {
		t.Fatalf("allow-list: bydate=%d sellers=%d, want 10/10", src.CategoryByDateCalls, src.CategorySellersCalls)
	}
	if len(src.CategoryByDatePaths) != 10 || src.CategoryByDatePaths[9] != "СИЗ/Перчатки защитные" {
		t.Fatalf("allow-путь должен быть последним в фокусе: %v", src.CategoryByDatePaths)
	}
	count := 0
	for _, p := range src.CategoryByDatePaths {
		if p == "СИЗ/Перчатки защитные" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("дубликаты внутри allow-list'а не дедупятся: %v", src.CategoryByDatePaths)
	}
	// Мок отдаёт 7 daily + 5 sellers на любой путь: 10×7 / 10×5.
	if res.CategoryDailyRows != 70 || res.CategorySellerRows != 50 {
		t.Errorf("счётчики C3: daily=%d sellers=%d, want 70/50", res.CategoryDailyRows, res.CategorySellerRows)
	}
}

func TestDownloaderCategoryAllowlistNoDupForTopPath(t *testing.T) {
	// Allow-путь, уже попавший в топ по весу моста, НЕ дублируется:
	// фокус остаётся 9 путей, вхождение ровно одно.
	src := NewMockSource()
	opts := catOpts()
	opts.CategoryAllowlist = []string{"Женщинам/Джинсы"} // топ-1 веса в моке
	res, err := runMock(t, opts, src)
	if err != nil {
		t.Fatal(err)
	}
	if src.CategoryByDateCalls != 9 || src.CategorySellersCalls != 9 {
		t.Fatalf("дубль топ-пути не должен расширять цикл: bydate=%d sellers=%d", src.CategoryByDateCalls, src.CategorySellersCalls)
	}
	count := 0
	for _, p := range src.CategoryByDatePaths {
		if p == "Женщинам/Джинсы" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("топ-путь в allow-list'е не дедупится: %v", src.CategoryByDatePaths)
	}
	if res.CategoryDailyRows != 63 || res.CategorySellerRows != 45 {
		t.Errorf("счётчики C3 без расширения: daily=%d sellers=%d, want 63/45", res.CategoryDailyRows, res.CategorySellerRows)
	}
}

func TestDownloaderCategoryQuotaFatalOnBridge(t *testing.T) {
	// Квота на мост первого предмета (Брюки 301 — первый по сортировке):
	// фатал, C3 не стартует, фаза B отработала полностью.
	src := NewMockSource()
	src.QuotaAtCategoriesAt = 301
	res, err := runMock(t, catOpts(), src)
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота на мост должна быть фатальной, got err=%v", err)
	}
	if res.SubjectCategoryRows != 0 {
		t.Errorf("после квоты мост не пишется: rows=%d", res.SubjectCategoryRows)
	}
	if src.CategoryByDateCalls != 0 || src.CategorySellersCalls != 0 {
		t.Errorf("C3 после квоты моста не стартует: bydate=%d sellers=%d", src.CategoryByDateCalls, src.CategorySellersCalls)
	}
	if res.KeywordRows != 60 {
		t.Errorf("фаза B до квоты моста: keywords=%d, want 60", res.KeywordRows)
	}
}

func TestDownloaderCategoryQuotaFatalOnByDate(t *testing.T) {
	// Квота на by_date первой фокус-категории («Женщинам/Джинсы» — топ веса):
	// daily не записан, фатал.
	src := NewMockSource()
	src.QuotaAtCategoryByDate = "Женщинам/Джинсы"
	res, err := runMock(t, catOpts(), src)
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота на category/by_date должна быть фатальной, got err=%v", err)
	}
	if res.CategoryDailyRows != 0 {
		t.Errorf("после квоты daily не пишется: %d", res.CategoryDailyRows)
	}
	if res.SubjectCategoryRows != 12 {
		t.Errorf("мост до квоты записан: %d, want 12", res.SubjectCategoryRows)
	}
}

func TestDownloaderCategoryQuotaFatalOnList(t *testing.T) {
	// Квота на справочник /category/list — фатал: C2/C3 не стартуют,
	// фаза B отработала полностью.
	src := NewMockSource()
	src.QuotaAtCategoryList = true
	res, err := runMock(t, catOpts(), src)
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота на category/list должна быть фатальной, got err=%v", err)
	}
	if res.CategoryRows != 0 || res.SubjectCategoryRows != 0 {
		t.Errorf("после квоты list ничего категорийного не пишется: cat=%d bridge=%d", res.CategoryRows, res.SubjectCategoryRows)
	}
	if src.SubjectCategoriesCalls != 0 || src.CategoryByDateCalls != 0 {
		t.Errorf("C2/C3 после квоты list не стартуют: bridge=%d bydate=%d", src.SubjectCategoriesCalls, src.CategoryByDateCalls)
	}
	if res.KeywordRows != 60 {
		t.Errorf("фаза B до квоты list: keywords=%d, want 60", res.KeywordRows)
	}
}

func TestDownloaderCategoryListAndSellersErrors(t *testing.T) {
	// Ошибка справочника — НЕ фатал: Errors++, алиасы не строятся, мост и
	// C3 работают. Ошибка sellers одной категории — Errors++, daily этой
	// категории записан, sellers — нет.
	src := NewMockSource()
	src.FailCategoryList = true
	src.FailCategorySellersAt = "Женщинам/Джинсы"
	res, err := runMock(t, catOpts(), src)
	if err != nil {
		t.Fatalf("ошибки list/sellers не должны ронять прогон: %v", err)
	}
	if res.Errors != 2 {
		t.Errorf("errors=%d, want 2 (list + sellers Женщинам/Джинсы)", res.Errors)
	}
	if res.CategoryRows != 0 || res.CategoryAliasRows != 0 {
		t.Errorf("упавший справочник не пишется: cat=%d aliases=%d", res.CategoryRows, res.CategoryAliasRows)
	}
	if res.SubjectCategoryRows != 12 {
		t.Errorf("мост жив при упавшем list: rows=%d, want 12", res.SubjectCategoryRows)
	}
	if res.CategoryDailyRows != 63 {
		t.Errorf("daily всех 9 категорий: %d, want 63", res.CategoryDailyRows)
	}
	if res.CategorySellerRows != 40 {
		t.Errorf("sellers: %d, want 40 (45 − 5 упавшей категории)", res.CategorySellerRows)
	}
	if src.CategorySellersCalls != 9 {
		t.Errorf("попытки sellers по всем категориям: %d, want 9", src.CategorySellersCalls)
	}
}

func TestDownloaderCategoryErrorsContinue(t *testing.T) {
	// Мост падает на Костюмах (201), Брюки (301) обрабатываются; ошибка
	// категории не роняет прогон. C3: by_date падает на «Дом/Посуда»
	// (уникальная Брюк) — Errors++ и цикл продолжается.
	src := NewMockSource()
	src.FailCategoriesAt = 201
	src.FailCategoryByDateAt = "Дом/Посуда"
	res, err := runMock(t, catOpts(), src)
	if err != nil {
		t.Fatalf("ошибка категории не должна ронять прогон: %v", err)
	}
	if res.Errors != 2 {
		t.Errorf("errors=%d, want 2 (мост 201 + by_date Дом/Посуда)", res.Errors)
	}
	if res.SubjectCategoryRows != 6 {
		t.Errorf("мост: rows=%d, want 6 (только Брюки)", res.SubjectCategoryRows)
	}
	// Фокус из одного предмета: 6 путей, один (Дом/Посуда) упал на by_date →
	// sellers для него не качается.
	if src.CategoryByDateCalls != 6 || src.CategorySellersCalls != 5 {
		t.Errorf("C3: bydate=%d sellers=%d, want 6/5", src.CategoryByDateCalls, src.CategorySellersCalls)
	}
}

func TestDownloaderCategoryRankResorted(t *testing.T) {
	// Мок отдаёт мост в ПЕРЕМЕШАННОМ порядке (путь desc): Rank назначается
	// после локальной пересортировки revenue desc, 1 = самая доходная.
	w := &subCatCapture{DiscardWriter: NewDiscardWriter()}
	dl, err := NewDownloader(NewMockSource(), w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dl.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	bySubject := map[int64][]SubjectCategoryRow{}
	for _, r := range w.saved {
		bySubject[r.SubjectID] = append(bySubject[r.SubjectID], r)
	}
	if len(bySubject) != 2 {
		t.Fatalf("срезы записаны для %d предметов, want 2", len(bySubject))
	}
	for sid, rows := range bySubject {
		if len(rows) != 6 {
			t.Fatalf("предмет %d: связок %d, want 6 (полный список)", sid, len(rows))
		}
		for i, r := range rows {
			if r.Rank != i+1 {
				t.Errorf("предмет %d строка %d: rank=%d, want %d", sid, i, r.Rank, i+1)
			}
			if i > 0 && rows[i-1].Revenue.Float() < r.Revenue.Float() {
				t.Errorf("предмет %d: rank не по revenue desc: %v затем %v",
					sid, rows[i-1].Revenue.Float(), r.Revenue.Float())
			}
		}
	}
}

func TestDownloaderCategoryAliasesSuffixMatch(t *testing.T) {
	// Полный прогон: алиасы из промо-путей raw товаров по словарю мока.
	w := NewDiscardWriter()
	dl, err := NewDownloader(NewMockSource(), w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dl.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	aliases := w.CategoryAliasesSaved()
	byPromo := map[string]string{}
	for _, a := range aliases {
		byPromo[a.PromoPath] = a.CleanPath
	}
	if len(aliases) != 3 {
		t.Fatalf("алиасов %d, want 3: %+v", len(aliases), aliases)
	}
	// Наибольший суффикс из словаря.
	if got := byPromo["Акции/Женщинам/Джинсы"]; got != "Женщинам/Джинсы" {
		t.Errorf("алиас «Акции/Женщинам/Джинсы» = %q, want «Женщинам/Джинсы»", got)
	}
	if got := byPromo["Акции/Дом/Посуда"]; got != "Дом/Посуда" {
		t.Errorf("алиас «Акции/Дом/Посуда» = %q, want «Дом/Посуда»", got)
	}
	if got, ok := byPromo["Хиты поспели/Нигде нет"]; !ok || got != "" {
		t.Errorf("промо-ветка без соответствия должна дать NULL (пусто): got %q ok=%v", got, ok)
	}
}

func TestMatchCategoryAliasPure(t *testing.T) {
	// Чистая функция суффикс-матча: наибольший суффикс, по сегментам «/».
	dict := map[string]struct{}{
		"Женщинам/Джинсы":      {},
		"Женщинам":             {},
		"Дом/Посуда/Кружки":    {},
		"Дом":                  {},
		"Женщинам/Брюки/Брюки": {},
	}
	cases := []struct{ promo, want string }{
		{"Акции/Женщинам/Джинсы", "Женщинам/Джинсы"},             // наибольший суффикс, не «Женщинам»
		{"Хиты/Женщинам", "Женщинам"},                            // средний суффикс
		{"Промо/Чего нет/В помине", ""},                          // NULL: соответствия нет
		{"Женщинам/Джинсы", "Женщинам/Джинсы"},                   // уже чистый путь — сам себя
		{"Промо/Глубоко/Дом/Посуда/Кружки", "Дом/Посуда/Кружки"}, // хвост глубокой ветки
		{"Дом", "Дом"}, // одиночный сегмент
		{"", ""},       // пустой путь — NULL
	}
	for _, c := range cases {
		if got := matchCategoryAlias(c.promo, dict); got != c.want {
			t.Errorf("matchCategoryAlias(%q) = %q, want %q", c.promo, got, c.want)
		}
	}
}

func TestDownloaderCategoryFreshTTLSecondRun(t *testing.T) {
	// Прогон 1: всё протухло → C1+C2 качают, C3 работает (9 путей).
	// Прогон 2 при СВЕЖИХ TTL: C1/C2 не делают ни одного запроса
	// (справочник и мост из БД), C3 продолжает ежедневный цикл по фокусу
	// из накопленного моста (план P4: TTL только у справочника и моста).
	w := NewDiscardWriter()
	src := NewMockSource()
	dl, err := NewDownloader(src, w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dl.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	listAfter1, bridgeAfter1, byDateAfter1 := src.CategoryListCalls, src.SubjectCategoriesCalls, src.CategoryByDateCalls

	w.CategoriesFresh = true
	w.SubjectCategoriesFresh = true
	dl2, err := NewDownloader(src, w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	res2, err := dl2.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if src.CategoryListCalls != listAfter1 || src.SubjectCategoriesCalls != bridgeAfter1 {
		t.Errorf("свежие TTL: лишние запросы C1/C2: list %d→%d, bridge %d→%d",
			listAfter1, src.CategoryListCalls, bridgeAfter1, src.SubjectCategoriesCalls)
	}
	if src.CategoryByDateCalls != byDateAfter1+9 {
		t.Errorf("C3 второго прогона: bydate=%d, want %d (ежедневный цикл)",
			src.CategoryByDateCalls, byDateAfter1+9)
	}
	if res2.CategoryRows != 0 || res2.SubjectCategoryRows != 0 {
		t.Errorf("второй прогон не должен перекачивать C1/C2: categories=%d bridge=%d",
			res2.CategoryRows, res2.SubjectCategoryRows)
	}
	if res2.CategoryDailyRows != 63 || res2.CategorySellerRows != 45 {
		t.Errorf("C3 второго прогона: daily=%d sellers=%d, want 63/45",
			res2.CategoryDailyRows, res2.CategorySellerRows)
	}
	// TTL-скипы видны в результате: фазы включены, но не перекачивались (P4.1).
	if len(res2.PhasesTTLSkipped) != 2 ||
		res2.PhasesTTLSkipped[0] != "categories_list" || res2.PhasesTTLSkipped[1] != "subject_categories" {
		t.Errorf("PhasesTTLSkipped = %v, want [categories_list subject_categories]", res2.PhasesTTLSkipped)
	}
	if len(res2.PhasesDisabled) != 0 {
		t.Errorf("полный набор: PhasesDisabled = %v, want пусто", res2.PhasesDisabled)
	}
}

func TestDownloaderCategoryDryRun(t *testing.T) {
	// DryRun качает, но не пишет: справочник скачан, ничего не сохранено;
	// фокус пуст (мост не писался) — C3-цикл пропущен с логом.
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
	if w.CategoriesSaved() != 0 || w.SubjectCategoriesSaved() != 0 ||
		w.CategoryDailySaved() != 0 || w.CategorySellersSaved() != 0 || len(w.CategoryAliasesSaved()) != 0 {
		t.Error("dry-run не должен писать категорийные строки")
	}
	if res.CategoryRows != 9 || res.SubjectCategoryRows != 12 {
		t.Errorf("dry-run должен скачивать: categories=%d bridge=%d, want 9/12",
			res.CategoryRows, res.SubjectCategoryRows)
	}
}

// subCatCapture — обёртка DiscardWriter, запоминающая строки моста
// (проверка Rank после пересортировки).
type subCatCapture struct {
	*DiscardWriter
	saved []SubjectCategoryRow
}

func (w *subCatCapture) SaveSubjectCategories(_ context.Context, rows []SubjectCategoryRow) (int, error) {
	w.saved = append(w.saved, rows...)
	return len(rows), nil
}

// ============================================================================
// Журнал прогонов mpstats_runs (P4.1): RunLog пишется в конце любого исхода.
// ============================================================================

// runCapture — обёртка DiscardWriter, запоминающая записи журнала прогонов.
type runCapture struct {
	*DiscardWriter
	runs []RunLog
	// phaseSnaps/phaseSnapsErr (P4.2) — что отвечает LoadPhaseSnapshots
	// (nil,nil = как DiscardWriter: срезы не собраны).
	phaseSnaps    map[string]string
	phaseSnapsErr error
}

func (w *runCapture) SaveRun(_ context.Context, r RunLog) error {
	w.runs = append(w.runs, r)
	return nil
}

func (w *runCapture) LoadPhaseSnapshots(_ context.Context) (map[string]string, error) {
	return w.phaseSnaps, w.phaseSnapsErr
}

// runWithCapture прогоняет Downloader с перехватом SaveRun.
func runWithCapture(t *testing.T, opts DownloadOptions, src *MockSource) (*DownloadResult, *runCapture, error) {
	t.Helper()
	if src == nil {
		src = NewMockSource()
	}
	w := &runCapture{DiscardWriter: NewDiscardWriter()}
	dl, err := NewDownloader(src, w, opts)
	if err != nil {
		t.Fatal(err)
	}
	res, err := dl.Run(context.Background())
	return res, w, err
}

func TestDownloaderRunLogStatusOK(t *testing.T) {
	res, w, err := runWithCapture(t, catOpts(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.runs) != 1 {
		t.Fatalf("записей журнала = %d, want 1", len(w.runs))
	}
	r := w.runs[0]
	if r.Status != "ok" {
		t.Errorf("status = %q, want ok", r.Status)
	}
	if r.PhaseSet != "full" {
		t.Errorf("phase_set = %q, want full", r.PhaseSet)
	}
	// Окно: d2 = вчера (нормализация NewDownloader), d1 = d2-27.
	yesterday := time.Now().In(timeMoscow()).AddDate(0, 0, -1).Format("2006-01-02")
	if r.D2 != yesterday || r.D1 != shiftDate(yesterday, -27) {
		t.Errorf("окно = %s..%s, want %s..%s", r.D1, r.D2, shiftDate(yesterday, -27), yesterday)
	}
	if r.DailyRows != res.DailyRows || r.KeywordRows != res.KeywordRows ||
		r.SubjectsLink != res.SubjectCategoryRows || r.CatDaily != res.CategoryDailyRows ||
		r.CatSellers != res.CategorySellerRows || r.Aliases != res.CategoryAliasRows {
		t.Errorf("счётчики журнала не зеркалят результат: %+v vs %+v", r, res)
	}
	if len(r.PhasesDisabled) != 0 || len(r.PhasesTTLSkipped) != 0 {
		t.Errorf("полный набор: disabled=%v ttl=%v", r.PhasesDisabled, r.PhasesTTLSkipped)
	}
	if r.FinishedAt.Before(r.StartedAt) {
		t.Error("finished_at раньше started_at")
	}
}

func TestDownloaderRunLogStatusErrorsAndFailed(t *testing.T) {
	// Ошибки строк (прогон дошёл до конца) → errors.
	_, w, err := runWithCapture(t, catOpts(), &MockSource{FailByDateAt: 201})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.runs) != 1 || w.runs[0].Status != "errors" || w.runs[0].Errors != 1 {
		t.Errorf("errors: %+v", w.runs)
	}

	// Фатальная квота → failed.
	_, w2, err := runWithCapture(t, catOpts(), &MockSource{QuotaAtByDate: 301})
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("квота должна быть фатальной: %v", err)
	}
	if len(w2.runs) != 1 || w2.runs[0].Status != "failed" {
		t.Errorf("failed: %+v", w2.runs)
	}
}

func TestDownloaderRunLogStatusInterrupted(t *testing.T) {
	// Отмена прогона → interrupted: журнал обязан писаться даже при
	// отменённом контексте (saveRun использует WithoutCancel).
	w := &runCapture{DiscardWriter: NewDiscardWriter()}
	dl, err := NewDownloader(NewMockSource(), w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = dl.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидалась отмена: %v", err)
	}
	if len(w.runs) != 1 || w.runs[0].Status != "interrupted" {
		t.Fatalf("interrupted: %+v", w.runs)
	}
}

func TestDownloaderRunLogDryRunNotWritten(t *testing.T) {
	// DryRun не пишет в БД — включая журнал прогонов.
	w := &runCapture{DiscardWriter: NewDiscardWriter()}
	opts := catOpts()
	opts.DryRun = true
	dl, err := NewDownloader(NewMockSource(), w, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dl.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(w.runs) != 0 {
		t.Errorf("DryRun не должен писать журнал: %+v", w.runs)
	}
}

func TestDownloaderRunLogPhaseSetNamed(t *testing.T) {
	// Имя набора и скипнутые фазы попадают в журнал (золотой кейс 2 из
	// phase-registry.md).
	_, w, err := runWithCapture(t, phaseOpts(t, "catchup"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.runs) != 1 {
		t.Fatalf("записей журнала = %d, want 1", len(w.runs))
	}
	r := w.runs[0]
	if r.PhaseSet != "catchup" {
		t.Errorf("phase_set = %q, want catchup", r.PhaseSet)
	}
	if len(r.PhasesDisabled) != 6 || r.PhasesDisabled[3] != "keywords" {
		t.Errorf("phases_disabled = %v (P5: + D-пара)", r.PhasesDisabled)
	}
}

func TestDownloaderRunLogPhaseSnapshots(t *testing.T) {
	// Срезы фаз (P4.2): LoadPhaseSnapshots собирается ДО SaveRun и попадает
	// в ту же строку журнала.
	w := &runCapture{DiscardWriter: NewDiscardWriter()}
	w.phaseSnaps = map[string]string{
		"subjects":       "2026-12-06",
		"category_daily": "2026-12-06",
	}
	dl, err := NewDownloader(NewMockSource(), w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dl.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(w.runs) != 1 {
		t.Fatalf("записей журнала = %d, want 1", len(w.runs))
	}
	got := w.runs[0].PhaseSnapshots
	if len(got) != 2 || got["subjects"] != "2026-12-06" || got["category_daily"] != "2026-12-06" {
		t.Errorf("phase_snapshots = %v, want subjects/category_daily=2026-12-06", got)
	}
}

func TestDownloaderRunLogPhaseSnapshotsErrorNotFatal(t *testing.T) {
	// Ошибка сбора срезов — НЕ фатальна: журнал пишется без срезов
	// (PhaseSnapshots nil → NULL в колонке).
	w := &runCapture{DiscardWriter: NewDiscardWriter()}
	w.phaseSnapsErr = errors.New("boom")
	dl, err := NewDownloader(NewMockSource(), w, catOpts())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dl.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(w.runs) != 1 {
		t.Fatalf("журнал обязан писаться и без срезов: %d записей", len(w.runs))
	}
	if w.runs[0].PhaseSnapshots != nil {
		t.Errorf("при ошибке сбора срезы не подставляются: %v", w.runs[0].PhaseSnapshots)
	}
	if w.runs[0].Status != "ok" {
		t.Errorf("ошибка срезов не портит статус прогона: %q", w.runs[0].Status)
	}
}
