package mpstatsozon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// runCapture — Writer, перехватывающий журнал прогона (SaveRun) и умеющий
// притворяться свежим справочником (NichesFreshSince). Встраивает
// DiscardWriter — остальные методы no-op; SaveRun переопределён.
type runCapture struct {
	DiscardWriter
	fresh   bool // ответ NichesFreshSince (TTL-гард)
	runs    int
	lastRun *RunLog
}

func (w *runCapture) SaveRun(_ context.Context, log RunLog) error {
	w.runs++
	l := log
	w.lastRun = &l
	return nil
}

func (w *runCapture) NichesFreshSince(_ context.Context, _ time.Time) (bool, error) {
	return w.fresh, nil
}

// failingSource отдаёт ошибку на NicheByDate/NicheSellers (проверка honest-errors).
type failingSource struct {
	*MockSource
	failByDate  bool
	failSellers bool
}

func (f *failingSource) NicheByDate(ctx context.Context, id int64, d1, d2, groupBy string) ([]NicheDailyRow, error) {
	if f.failByDate {
		return nil, errors.New("ниша недоступна")
	}
	return f.MockSource.NicheByDate(ctx, id, d1, d2, groupBy)
}

func (f *failingSource) NicheSellers(ctx context.Context, id int64, d1, d2 string) ([]NicheSellerRow, error) {
	if f.failSellers {
		return nil, errors.New("продавцы недоступны")
	}
	return f.MockSource.NicheSellers(ctx, id, d1, d2)
}

// sellersQuotaSource — NicheSellers вернул исчерпанную квоту (429 с долгим
// Retry-After): прогон обязан прерваться через finish (status=failed).
type sellersQuotaSource struct{ *MockSource }

func (s *sellersQuotaSource) NicheSellers(context.Context, int64, string, string) ([]NicheSellerRow, error) {
	return nil, fmt.Errorf("%w: Retry-After=2h", ErrQuotaExhausted)
}

// shortPageSource отдаёт короткую страницу справочника при завышенном total —
// проверка гарда пагинации (WARNING 5) и сверки покрытия (WARNING 4).
type shortPageSource struct {
	*MockSource
	total int
}

func (s *shortPageSource) ListNichesPage(ctx context.Context, d string, startRow, endRow int) (NichePage, error) {
	page, err := s.MockSource.ListNichesPage(ctx, d, startRow, endRow)
	if err != nil {
		return page, err
	}
	page.Total = s.total
	return page, nil
}

func TestDownloader_HappyPath(t *testing.T) {
	src := NewMockSource()
	w := NewDiscardWriter()
	dl, err := NewDownloader(src, w, DownloadOptions{
		Date:           "2026-12-08",
		WindowDays:     28,
		TopItems:       10,
		NicheAllowlist: []int64{7530, 7545},
		Phases:         PhaseSet{Name: PhaseSetFull},
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.NichesLoaded != 2 || res.NichesTotal != 2 {
		t.Errorf("справочник: loaded=%d total=%d", res.NichesLoaded, res.NichesTotal)
	}
	if res.FocusedNiches != 2 || res.BridgeRows != 3 {
		t.Errorf("фокус/мост: %d/%d", res.FocusedNiches, res.BridgeRows)
	}
	if res.DailyRows != 8 { // 2 ниши × 4 строки
		t.Errorf("daily=%d, want 8", res.DailyRows)
	}
	if res.ItemRows != 10 { // 2 ниши × 5
		t.Errorf("items=%d, want 10", res.ItemRows)
	}
	if res.SellerRows != 6 { // 2 ниши × 3 mock-продавца
		t.Errorf("sellers=%d, want 6", res.SellerRows)
	}
	if res.KeywordRows != 12 { // 2 ниши × 6 mock-фраз (регресс-гард O1–O2 выше)
		t.Errorf("keywords=%d, want 12", res.KeywordRows)
	}
	if res.Errors != 0 {
		t.Errorf("errors=%d: %v", res.Errors, res.ErrMessages)
	}
	if w.Runs != 1 {
		t.Errorf("runs=%d, want 1", w.Runs)
	}
}

func TestDownloader_PhasesSkip(t *testing.T) {
	src := NewMockSource()
	w := NewDiscardWriter()
	ps, err := ResolvePhases("niches_only", "", map[string][]string{
		"niches_only": {"niches_by_date", "niche_items", "niche_sellers"},
	})
	if err != nil {
		t.Fatalf("phases: %v", err)
	}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530}, Phases: ps,
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.DailyRows != 0 || res.ItemRows != 0 || res.SellerRows != 0 {
		t.Errorf("скипнутые фазы должны давать 0: daily=%d items=%d sellers=%d", res.DailyRows, res.ItemRows, res.SellerRows)
	}
	if res.BridgeRows == 0 {
		t.Error("мост не скипается — должен быть > 0")
	}
	if len(res.PhasesDisabled) != 3 {
		t.Errorf("disabled=%v", res.PhasesDisabled)
	}
}

func TestDownloader_EmptyFocus(t *testing.T) {
	src := NewMockSource()
	w := NewDiscardWriter()
	dl, _ := NewDownloader(src, w, DownloadOptions{Date: "2026-12-08", WindowDays: 28})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.FocusedNiches != 0 || res.DailyRows != 0 || res.ItemRows != 0 || res.SellerRows != 0 {
		t.Errorf("пустой фокус: focus=%d daily=%d items=%d sellers=%d",
			res.FocusedNiches, res.DailyRows, res.ItemRows, res.SellerRows)
	}
	if res.NichesLoaded != 2 {
		t.Errorf("справочник должен загрузиться: %d", res.NichesLoaded)
	}
}

func TestDownloader_ErrorsAreHonest(t *testing.T) {
	src := &failingSource{MockSource: NewMockSource(), failByDate: true}
	w := NewDiscardWriter()
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530, 7545},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("ошибки ниш не должны давать run-error: %v", err)
	}
	if res.Errors != 2 {
		t.Errorf("errors=%d, want 2: %v", res.Errors, res.ErrMessages)
	}
	if len(res.ErrMessages) == 0 || !strings.Contains(res.ErrMessages[0], "by_date") {
		t.Errorf("сообщения об ошибках: %v", res.ErrMessages)
	}
}

func TestDownloader_DefaultDateIsYesterday(t *testing.T) {
	src := NewMockSource()
	w := NewDiscardWriter()
	dl, _ := NewDownloader(src, w, DownloadOptions{WindowDays: 28})
	got := dl.resolveDate()
	if got == "" {
		t.Fatal("resolveDate вернул пусто")
	}
	// Сдвиг окна: d1 = d2−27.
	if d1 := shiftDate(got, -27); d1 == got {
		t.Error("shiftDate не сдвинул дату")
	}
}

// TestDownloader_RunLogCaptured проверяет, что после Run журнал получает
// непустые даты окна, корректный набор фаз и честный статус ok.
func TestDownloader_RunLogCaptured(t *testing.T) {
	src := NewMockSource()
	w := &runCapture{}
	dl, err := NewDownloader(src, w, DownloadOptions{
		Date:           "2026-12-08",
		WindowDays:     28,
		TopItems:       10,
		NicheAllowlist: []int64{7530},
		Phases:         PhaseSet{Name: PhaseSetFull},
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err := dl.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if w.runs != 1 || w.lastRun == nil {
		t.Fatalf("SaveRun: runs=%d log=%v", w.runs, w.lastRun)
	}
	lg := w.lastRun
	if lg.SnapshotDate != "2026-12-08" || lg.WindowD2 != "2026-12-08" || lg.WindowD1 != "2026-11-11" {
		t.Errorf("даты журнала: snapshot=%q d1=%q d2=%q", lg.SnapshotDate, lg.WindowD1, lg.WindowD2)
	}
	if lg.PhaseSet != PhaseSetFull {
		t.Errorf("PhaseSet = %q, want %q", lg.PhaseSet, PhaseSetFull)
	}
	if lg.Status != "ok" {
		t.Errorf("Status = %q, want ok (errors=%d error=%q)", lg.Status, lg.Errors, lg.Error)
	}
	if lg.NichesLoaded != 2 || lg.NichesTotal != 2 || lg.FocusedNiches != 1 {
		t.Errorf("справочник/фокус: loaded=%d total=%d focus=%d", lg.NichesLoaded, lg.NichesTotal, lg.FocusedNiches)
	}
	if lg.BridgeRows != 2 || lg.DailyRows != 4 || lg.ItemRows != 5 {
		t.Errorf("строки: bridge=%d daily=%d items=%d", lg.BridgeRows, lg.DailyRows, lg.ItemRows)
	}
	if lg.SellerRows != 3 { // 1 ниша × 3 mock-продавца
		t.Errorf("SellerRows = %d, want 3", lg.SellerRows)
	}
	if lg.KeywordRows != 6 { // 1 ниша × 6 mock-фраз
		t.Errorf("KeywordRows = %d, want 6", lg.KeywordRows)
	}
	if len(lg.PhasesDisabled) != 0 {
		t.Errorf("PhasesDisabled = %v, want пусто", lg.PhasesDisabled)
	}
	if lg.StartedAt == "" || lg.FinishedAt == "" {
		t.Errorf("started/finished пусты: %q/%q", lg.StartedAt, lg.FinishedAt)
	}
}

// TestDownloader_RunLogStatusErrors — при ошибках ниш прогон не прерывается,
// но журнал пишет status=errors (не врёт «ok»).
func TestDownloader_RunLogStatusErrors(t *testing.T) {
	src := &failingSource{MockSource: NewMockSource(), failByDate: true}
	w := &runCapture{}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530, 7545},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("ошибки ниш не должны давать run-error: %v", err)
	}
	if res.Errors != 2 {
		t.Fatalf("errors=%d, want 2: %v", res.Errors, res.ErrMessages)
	}
	if w.lastRun == nil {
		t.Fatal("журнал не записан")
	}
	if w.lastRun.Status != "errors" {
		t.Errorf("Status = %q, want errors", w.lastRun.Status)
	}
	if w.lastRun.Error != "" {
		t.Errorf("Error = %q, want пусто (runErr nil)", w.lastRun.Error)
	}
}

// TestDownloader_NichesTTL — свежий справочник по TTL не перекачивается;
// --refresh-niches перекачивает принудительно.
func TestDownloader_NichesTTL(t *testing.T) {
	src := NewMockSource()

	// Свежий по TTL и без refresh: перекачки нет.
	w := &runCapture{fresh: true}
	dl, _ := NewDownloader(src, w, DownloadOptions{Date: "2026-12-08", WindowDays: 28, NichesTTLDays: 7})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !res.NichesFresh || res.NichesLoaded != 0 || res.NichesTotal != 0 {
		t.Errorf("TTL-пропуск: fresh=%v loaded=%d total=%d", res.NichesFresh, res.NichesLoaded, res.NichesTotal)
	}
	if w.Niches != 0 {
		t.Errorf("SaveNiches вызван при свежем справочнике: %d строк", w.Niches)
	}

	// Тот же свежий справочник, но --refresh-niches: перекачка.
	w2 := &runCapture{fresh: true}
	dl2, _ := NewDownloader(src, w2, DownloadOptions{Date: "2026-12-08", WindowDays: 28, NichesTTLDays: 7, RefreshNiches: true})
	res2, err := dl2.Run(context.Background())
	if err != nil {
		t.Fatalf("run refresh: %v", err)
	}
	if res2.NichesFresh || res2.NichesLoaded != 2 {
		t.Errorf("refresh: fresh=%v loaded=%d, want false/2", res2.NichesFresh, res2.NichesLoaded)
	}
}

// TestDownloader_DefaultTTL — дефолт TTL справочника = 7 (как у WB).
func TestDownloader_DefaultTTL(t *testing.T) {
	dl, err := NewDownloader(NewMockSource(), NewDiscardWriter(), DownloadOptions{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if dl.opts.NichesTTLDays != 7 {
		t.Errorf("NichesTTLDays = %d, want 7", dl.opts.NichesTTLDays)
	}
}

// TestDownloader_NichesCoverage — короткая страница при завышенном total даёт
// ошибки пагинации и покрытия (срез неполон → honest FAIL).
func TestDownloader_NichesCoverage(t *testing.T) {
	src := &shortPageSource{MockSource: NewMockSource(), total: 4377}
	w := NewDiscardWriter()
	dl, _ := NewDownloader(src, w, DownloadOptions{Date: "2026-12-08", WindowDays: 28})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors < 2 { // гард пагинации + сверка покрытия
		t.Fatalf("errors=%d, want >=2: %v", res.Errors, res.ErrMessages)
	}
	joined := strings.Join(res.ErrMessages, "; ")
	if !strings.Contains(joined, "возможны дыры") {
		t.Errorf("нет сообщения гарда пагинации: %v", res.ErrMessages)
	}
	if !strings.Contains(joined, "справочник неполный: loaded=2 total=4377") {
		t.Errorf("нет сообщения покрытия: %v", res.ErrMessages)
	}
}

// TestDownloader_SellersHonestErrors — ошибка sellers по нише не валит
// соседние фазы: errors честный, журнал status=errors.
func TestDownloader_SellersHonestErrors(t *testing.T) {
	src := &failingSource{MockSource: NewMockSource(), failSellers: true}
	w := &runCapture{}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530, 7545},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("ошибки sellers не должны давать run-error: %v", err)
	}
	if res.Errors != 2 {
		t.Errorf("errors=%d, want 2: %v", res.Errors, res.ErrMessages)
	}
	if len(res.ErrMessages) == 0 || !strings.Contains(res.ErrMessages[0], "sellers") {
		t.Errorf("сообщения об ошибках: %v", res.ErrMessages)
	}
	if res.DailyRows == 0 || res.ItemRows == 0 {
		t.Errorf("соседние фазы пострадали: daily=%d items=%d", res.DailyRows, res.ItemRows)
	}
	if res.SellerRows != 0 {
		t.Errorf("seller=%d, want 0 (ни одна строка не записана)", res.SellerRows)
	}
	if w.lastRun == nil || w.lastRun.Status != "errors" {
		t.Errorf("журнал: %+v, want status=errors", w.lastRun)
	}
}

// TestDownloader_SellersQuotaAbort — исчерпанная квота на sellers прерывает
// прогон: Run возвращает ErrQuotaExhausted, журнал status=failed.
func TestDownloader_SellersQuotaAbort(t *testing.T) {
	src := &sellersQuotaSource{MockSource: NewMockSource()}
	w := &runCapture{}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530, 7545},
	})
	res, err := dl.Run(context.Background())
	if err == nil || !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("err = %v, want ErrQuotaExhausted", err)
	}
	if res == nil {
		t.Fatal("res = nil")
	}
	if w.lastRun == nil {
		t.Fatal("журнал не записан")
	}
	if w.lastRun.Status != "failed" {
		t.Errorf("Status = %q, want failed", w.lastRun.Status)
	}
	if !strings.Contains(w.lastRun.Error, "Retry-After=2h") {
		t.Errorf("Error = %q, want текст причины квоты", w.lastRun.Error)
	}
	if res.SellerRows != 0 {
		t.Errorf("seller=%d, want 0", res.SellerRows)
	}
}

// keywordsCapture — Writer, перехватывающий SaveNicheKeywords (вызовы,
// области замены и строки); остальное — no-op из DiscardWriter.
type keywordsCapture struct {
	DiscardWriter
	calls  int
	niches []int64
	dates  []string
	rows   [][]NicheKeywordRow
}

var _ Writer = (*keywordsCapture)(nil)

func (w *keywordsCapture) SaveNicheKeywords(_ context.Context, nicheID int64, snapshotDate string, rows []NicheKeywordRow) (int, error) {
	w.calls++
	w.niches = append(w.niches, nicheID)
	w.dates = append(w.dates, snapshotDate)
	w.rows = append(w.rows, rows)
	return len(rows), nil
}

// keywordRowsSource подменяет NicheKeywords готовым набором (остальное —
// MockSource); служебные поля заполняются как RESTSource.
type keywordRowsSource struct {
	*MockSource
	rows []NicheKeywordRow
}

func (s *keywordRowsSource) NicheKeywords(_ context.Context, nicheID int64, d1, d2 string) ([]NicheKeywordRow, error) {
	out := make([]NicheKeywordRow, len(s.rows))
	copy(out, s.rows)
	for i := range out {
		out[i].NicheID = nicheID
		out[i].SnapshotDate = d2
		out[i].PeriodStart = d1
		out[i].PeriodEnd = d2
	}
	return out, nil
}

// TestDownloader_TopKeywords — mock 6 фраз, TopKeywords=3 → 3 на нишу в
// порядке count desc; порядок ответа не контракт — перевёрнутый источник
// тоже даёт топ по count (локальная страховочная сортировка).
func TestDownloader_TopKeywords(t *testing.T) {
	w := &keywordsCapture{}
	dl, _ := NewDownloader(NewMockSource(), w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10, TopKeywords: 3,
		NicheAllowlist: []int64{7530, 7545}, Phases: PhaseSet{Name: PhaseSetFull},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.KeywordRows != 6 || w.calls != 2 {
		t.Fatalf("keywords=%d calls=%d, want 6/2", res.KeywordRows, w.calls)
	}
	wantCounts := []float64{1000, 999, 998}
	for _, saved := range w.rows {
		if len(saved) != 3 {
			t.Fatalf("сохранено %d фраз, want 3", len(saved))
		}
		for i, want := range wantCounts {
			if got := saved[i].Count.Float(); got != want {
				t.Errorf("позиция %d: count=%v, want %v", i, got, want)
			}
			if saved[i].NicheID == 0 || saved[i].SnapshotDate != "2026-12-08" ||
				saved[i].PeriodStart != "2026-11-11" || saved[i].PeriodEnd != "2026-12-08" {
				t.Errorf("служебные поля не заполнены: %+v", saved[i])
			}
		}
	}

	// Ответ отсортирован по возрастанию count — топ-2 должен дать high, mid.
	rev := &keywordRowsSource{MockSource: NewMockSource(), rows: []NicheKeywordRow{
		{Word: "low", Count: NumOf(1)},
		{Word: "mid", Count: NumOf(50)},
		{Word: "high", Count: NumOf(100)},
	}}
	w2 := &keywordsCapture{}
	dl2, _ := NewDownloader(rev, w2, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10, TopKeywords: 2,
		NicheAllowlist: []int64{7530},
	})
	res2, err := dl2.Run(context.Background())
	if err != nil {
		t.Fatalf("run rev: %v", err)
	}
	if res2.Errors != 0 || res2.KeywordRows != 2 || len(w2.rows) != 1 {
		t.Fatalf("rev: errors=%d keywords=%d calls=%d", res2.Errors, res2.KeywordRows, len(w2.rows))
	}
	if w2.rows[0][0].Word != "high" || w2.rows[0][1].Word != "mid" {
		t.Errorf("топ-2 по count desc: %q, %q", w2.rows[0][0].Word, w2.rows[0][1].Word)
	}
}

// TestDownloader_KeywordDups — дубль word в ответе: honest FAIL (addErr),
// но уникальные строки сохраняются (first-wins по порядку ответа).
func TestDownloader_KeywordDups(t *testing.T) {
	src := &keywordRowsSource{MockSource: NewMockSource(), rows: []NicheKeywordRow{
		{Word: "куртка", Count: NumOf(100)},
		{Word: "куртка", Count: NumOf(1)},
		{Word: "пуховик", Count: NumOf(50)},
	}}
	w := &keywordsCapture{}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 1 || len(res.ErrMessages) == 0 || !strings.Contains(res.ErrMessages[0], "дубликатов word") {
		t.Fatalf("errors=%d msgs=%v, want 1 «дубликатов word»", res.Errors, res.ErrMessages)
	}
	if res.KeywordRows != 2 || w.calls != 1 || len(w.rows[0]) != 2 {
		t.Fatalf("сохранено ошибкой: keywords=%d calls=%d rows=%d", res.KeywordRows, w.calls, len(w.rows))
	}
	if w.rows[0][0].Word != "куртка" || w.rows[0][0].Count.Float() != 100 {
		t.Errorf("first-wins нарушен: %+v", w.rows[0][0])
	}
}

// TestDownloader_KeywordCapDrift — 5001 строка при капе 5000: addErr (дрейф
// контракта), не паника; данные топ-N всё равно сохраняются.
func TestDownloader_KeywordCapDrift(t *testing.T) {
	src := NewMockSource()
	src.KeywordsPerNiche = KeywordsCap + 1
	w := &keywordsCapture{}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 1 || len(res.ErrMessages) == 0 || !strings.Contains(res.ErrMessages[0], "при капе") {
		t.Fatalf("errors=%d msgs=%v, want 1 «при капе»", res.Errors, res.ErrMessages)
	}
	if res.KeywordRows != 1000 { // дефолт TopKeywords
		t.Errorf("keywords=%d, want 1000 (дефолт top_keywords)", res.KeywordRows)
	}
}

// TestDownloader_KeywordEmpty — пустой ответ (queries: []) — валидная пустая
// ниша: 0 строк, без ошибки, writer НЕ вызывается (снапшот не затирается).
func TestDownloader_KeywordEmpty(t *testing.T) {
	src := &keywordRowsSource{MockSource: NewMockSource()}
	w := &keywordsCapture{}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 0 || res.KeywordRows != 0 {
		t.Errorf("errors=%d keywords=%d, want 0/0", res.Errors, res.KeywordRows)
	}
	if w.calls != 0 || w.NicheKeywords != 0 {
		t.Errorf("writer вызван на пустом ответе: calls=%d n=%d — снапшот затрётся", w.calls, w.NicheKeywords)
	}
}

// TestDownloader_KeywordBlankWord — ответ только с пробельными word:
// addErr «пустой word» (контрактный дрейф), writer НЕ вызывается,
// снапшот не удаляется (repo-guard — вторая линия).
func TestDownloader_KeywordBlankWord(t *testing.T) {
	src := &keywordRowsSource{MockSource: NewMockSource(), rows: []NicheKeywordRow{
		{Word: "   ", Count: NumOf(1), ItemsCount: NumOf(1)},
		{Word: "", Count: NumOf(1)},
	}}
	w := &keywordsCapture{}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 1 || len(res.ErrMessages) == 0 || !strings.Contains(res.ErrMessages[0], "пустых word") {
		t.Fatalf("errors=%d msgs=%v, want 1 «пустых word»", res.Errors, res.ErrMessages)
	}
	if res.KeywordRows != 0 || w.calls != 0 || w.NicheKeywords != 0 {
		t.Errorf("blank-набор не должен доходить до writer: keywords=%d calls=%d n=%d",
			res.KeywordRows, w.calls, w.NicheKeywords)
	}
}
