package mpstats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
