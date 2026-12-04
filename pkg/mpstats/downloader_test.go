package mpstats

import (
	"context"
	"encoding/json"
	"errors"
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
	// 2 предмета × (7 daily + 12 items).
	if res.DailyRows != 14 {
		t.Errorf("daily rows = %d, want 14", res.DailyRows)
	}
	if res.ItemRows != 24 {
		t.Errorf("item rows = %d, want 24", res.ItemRows)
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
	if w.SubjectsSaved() != 0 || w.DailySaved() != 0 || w.ItemsSaved() != 0 || w.MatchSaved() != 0 {
		t.Error("dry-run не должен писать")
	}
	if res.DailyRows != 14 || res.ItemRows != 24 {
		t.Errorf("dry-run должен скачивать: daily=%d items=%d", res.DailyRows, res.ItemRows)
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
