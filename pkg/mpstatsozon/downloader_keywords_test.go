package mpstatsozon

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestDiscardWriter_TTLContracts — обязательный контракт mock/dry-run:
// StaleSince возвращает ВЕСЬ вход («всегда протухший», парный к
// NichesFreshSince=false), seed/фокус из БД не читаются, счётчики D-блока
// растут из save-методов. Без этого mock-прогон скипнул бы D1/D2 по TTL.
func TestDiscardWriter_TTLContracts(t *testing.T) {
	w := NewDiscardWriter()
	ctx := context.Background()
	words := []string{"куртка", "пуховик"}
	stale, err := w.KeywordFrequencyStaleSince(ctx, words, time.Now())
	if err != nil || len(stale) != 2 || stale[0] != "куртка" || stale[1] != "пуховик" {
		t.Fatalf("KeywordFrequencyStaleSince = %v/%v, want весь вход", stale, err)
	}
	ids := []int64{1, 2, 3}
	staleIDs, err := w.ItemKeywordsStaleSince(ctx, ids, time.Now())
	if err != nil || len(staleIDs) != 3 {
		t.Fatalf("ItemKeywordsStaleSince = %v/%v, want весь вход", staleIDs, err)
	}
	if seeds, err := w.LoadFrequencySeed(ctx, []int64{7530}, 25); err != nil || seeds != nil {
		t.Errorf("LoadFrequencySeed = %v/%v, want nil (mock без БД)", seeds, err)
	}
	if focus, err := w.LoadFocusSKUs(ctx, []int64{7530}, 100); err != nil || focus != nil {
		t.Errorf("LoadFocusSKUs = %v/%v, want nil (mock без БД)", focus, err)
	}

	if _, err := w.SaveKeywordFrequency(ctx, "куртка", []KeywordFrequencyRow{{Date: "2026-12-07"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SaveItemKeywords(ctx, 1, "2026-12-08", []ItemKeywordRow{
		{Query: "a", Positions: posList{ptrInt32(1), nil}},
		{Query: "b", Positions: posList{nil, nil}},
	}); err != nil {
		t.Fatal(err)
	}
	if w.KeywordWords != 1 || w.KeywordFreqRows != 1 {
		t.Errorf("D1 counters = %d/%d, want 1/1", w.KeywordWords, w.KeywordFreqRows)
	}
	if w.ItemKeywordSkus != 1 || w.ItemKeywordRows != 2 || w.ItemKeywordPositionRows != 1 {
		t.Errorf("D2 counters = %d/%d/%d, want 1/2/1",
			w.ItemKeywordSkus, w.ItemKeywordRows, w.ItemKeywordPositionRows)
	}
}

func ptrInt32(v int32) *int32 { return &v }

// TestDownloader_KeywordsMockRun — полный mock-прогон: D1 = 6 слов (2 ниши ×
// 6 mock-фраз, дедуп) × 12 точек = 72; D2 = 10 SKU (2 × 5) × 6 слов = 60,
// ненулевых позиций 153 на SKU (28+27+…+23) × 10 = 1530. Null в позициях не
// превращён в 0 (NonNil = 153).
func TestDownloader_KeywordsMockRun(t *testing.T) {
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
	if res.Errors != 0 {
		t.Fatalf("errors=%d: %v", res.Errors, res.ErrMessages)
	}
	if res.KeywordWords != 6 || res.KeywordFreqRows != 72 {
		t.Errorf("D1: words=%d rows=%d, want 6/72", res.KeywordWords, res.KeywordFreqRows)
	}
	if res.ItemKeywordSkus != 10 || res.ItemKeywordRows != 60 {
		t.Errorf("D2: skus=%d rows=%d, want 10/60", res.ItemKeywordSkus, res.ItemKeywordRows)
	}
	if res.ItemKeywordPositionRows != 1530 {
		t.Errorf("D2 позиции: %d, want 1530 (153 × 10)", res.ItemKeywordPositionRows)
	}
	if w.KeywordWords != 6 || w.KeywordFreqRows != 72 ||
		w.ItemKeywordSkus != 10 || w.ItemKeywordRows != 60 || w.ItemKeywordPositionRows != 1530 {
		t.Errorf("DiscardWriter counters = D1 %d/%d, D2 %d/%d/%d — mock-контракт TTL не сработал?",
			w.KeywordWords, w.KeywordFreqRows, w.ItemKeywordSkus, w.ItemKeywordRows, w.ItemKeywordPositionRows)
	}
}

// emptyFrequencySource — ряд любого слова пуст (валидное «нет данных»).
type emptyFrequencySource struct{ *MockSource }

func (s *emptyFrequencySource) KeywordFrequency(context.Context, string) ([]KeywordFrequencyRow, error) {
	return nil, nil
}

// keywordD1Capture перехватывает SaveKeywordFrequency; остальное — DiscardWriter.
type keywordD1Capture struct {
	DiscardWriter
	words []string
	rows  int
}

func (w *keywordD1Capture) SaveKeywordFrequency(_ context.Context, keyword string, rows []KeywordFrequencyRow) (int, error) {
	w.words = append(w.words, keyword)
	w.rows += len(rows)
	return len(rows), nil
}

// TestDownloader_KeywordFrequencyEmptyDoesNotAdvance — пустой ответ D1 не
// вызывает writer (fetched_at не двигается: слово остаётся протухшим), не
// считается ошибкой; слово при этом считается перекачанным (запрос потрачен).
func TestDownloader_KeywordFrequencyEmptyDoesNotAdvance(t *testing.T) {
	src := &emptyFrequencySource{MockSource: NewMockSource()}
	w := &keywordD1Capture{}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date:           "2026-12-08",
		WindowDays:     28,
		TopItems:       10,
		NicheAllowlist: []int64{7530},
		Phases:         PhaseSet{Name: PhaseSetFull},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 0 {
		t.Errorf("errors=%d: %v (пустой ответ — не ошибка)", res.Errors, res.ErrMessages)
	}
	if len(w.words) != 0 || w.rows != 0 {
		t.Errorf("writer вызван на пустом ответе: words=%v rows=%d — fetched_at сдвинется", w.words, w.rows)
	}
	if res.KeywordWords != 6 || res.KeywordFreqRows != 0 {
		t.Errorf("счётчики: words=%d rows=%d, want 6/0 (запросы потрачены, данных нет)",
			res.KeywordWords, res.KeywordFreqRows)
	}
}

// shortPositionsSource отдаёт слова SKU с длиной positions != окна (2 при 28).
type shortPositionsSource struct{ *MockSource }

func (s *shortPositionsSource) ItemKeywords(_ context.Context, nmID int64, d1, d2 string) ([]ItemKeywordRow, error) {
	v := int32(1)
	return []ItemKeywordRow{{
		NMID:         nmID,
		SnapshotDate: d2,
		WindowD1:     d1,
		WindowD2:     d2,
		Query:        "куртка",
		Count:        NumOf(10),
		Total:        NumOf(0),
		AvgPosition:  NumOf(1),
		Positions:    posList{&v, nil},
		Raw:          []byte(`{"query":"куртка"}`),
	}}, nil
}

// TestDownloader_ItemKeywordsPositionsContract — len(positions) != days(d1,d2)
// — Errors++ («контракт окна изменился»), но данные полезны и пишутся.
func TestDownloader_ItemKeywordsPositionsContract(t *testing.T) {
	src := &shortPositionsSource{MockSource: NewMockSource()}
	w := NewDiscardWriter()
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date:           "2026-12-08",
		WindowDays:     28,
		TopItems:       10,
		NicheAllowlist: []int64{7530},
		Phases:         PhaseSet{Name: PhaseSetFull},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 5 { // 5 SKU одной ниши, у каждого строка с окном 2 != 28
		t.Errorf("errors=%d, want 5 (по одному на SKU): %v", res.Errors, res.ErrMessages)
	}
	if len(res.ErrMessages) == 0 || !strings.Contains(res.ErrMessages[0], "контракт окна") {
		t.Errorf("нет сообщения о длине позиций: %v", res.ErrMessages)
	}
	if res.ItemKeywordSkus != 5 || res.ItemKeywordRows != 5 {
		t.Errorf("данные должны записываться, несмотря на дрейф: skus=%d rows=%d",
			res.ItemKeywordSkus, res.ItemKeywordRows)
	}
	if res.ItemKeywordPositionRows != 5 { // по одной ненулевой позиции на SKU
		t.Errorf("позиции=%d, want 5", res.ItemKeywordPositionRows)
	}
}

// itemKeywordsCapture фиксирует области замены и строки D2.
type itemKeywordsCapture struct {
	DiscardWriter
	nmIDs []int64
	dates []string
	rows  [][]ItemKeywordRow
}

func (w *itemKeywordsCapture) SaveItemKeywords(_ context.Context, nmID int64, snapshotDate string, rows []ItemKeywordRow) (int, error) {
	w.nmIDs = append(w.nmIDs, nmID)
	w.dates = append(w.dates, snapshotDate)
	w.rows = append(w.rows, rows)
	return len(rows), nil
}

// TestDownloader_ItemKeywordsReplaceArea — D2 пишет срез области
// (nm_id, snapshot_date=d2) сразу после SKU; строки отсортированы по count
// desc, Rank 1..N, WordsTotal = числу строк ответа.
func TestDownloader_ItemKeywordsReplaceArea(t *testing.T) {
	w := &itemKeywordsCapture{}
	dl, _ := NewDownloader(NewMockSource(), w, DownloadOptions{
		Date:           "2026-12-08",
		WindowDays:     28,
		TopItems:       10,
		NicheAllowlist: []int64{7530, 7545},
		Phases:         PhaseSet{Name: PhaseSetFull},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("errors=%d: %v", res.Errors, res.ErrMessages)
	}
	if len(w.rows) != 10 {
		t.Fatalf("SaveItemKeywords вызовов = %d, want 10 SKU", len(w.rows))
	}
	for i, rows := range w.rows {
		if w.dates[i] != "2026-12-08" {
			t.Errorf("область %d: snapshot_date=%q, want d2", i, w.dates[i])
		}
		if len(rows) != 6 {
			t.Fatalf("SKU %d: строк %d, want 6", w.nmIDs[i], len(rows))
		}
		for j := range rows {
			if rows[j].NMID != w.nmIDs[i] || rows[j].SnapshotDate != "2026-12-08" {
				t.Errorf("строка вне области: %+v", rows[j])
			}
			if rows[j].Rank != j+1 {
				t.Errorf("SKU %d: rank[%d]=%d, want %d", w.nmIDs[i], j, rows[j].Rank, j+1)
			}
			if rows[j].WordsTotal != 6 {
				t.Errorf("SKU %d: words_total=%d, want 6", w.nmIDs[i], rows[j].WordsTotal)
			}
			if j > 0 && rows[j-1].Count < rows[j].Count {
				t.Errorf("SKU %d: порядок count не desc: %v < %v",
					w.nmIDs[i], rows[j-1].Count, rows[j].Count)
			}
			if rows[j].WindowD1 != "2026-11-11" || rows[j].WindowD2 != "2026-12-08" {
				t.Errorf("окно строки: %q..%q", rows[j].WindowD1, rows[j].WindowD2)
			}
		}
	}
}

// dReadSpyWriter считает обращения к seed/фокусу/TTL — при скипе фаз D их быть
// не должно.
type dReadSpyWriter struct {
	DiscardWriter
	freqSeed, focus, freqStale, itemStale int
}

func (w *dReadSpyWriter) LoadFrequencySeed(context.Context, []int64, int) ([]NicheWordSeed, error) {
	w.freqSeed++
	return nil, nil
}

func (w *dReadSpyWriter) LoadFocusSKUs(context.Context, []int64, int) ([]SkuFocus, error) {
	w.focus++
	return nil, nil
}

func (w *dReadSpyWriter) KeywordFrequencyStaleSince(context.Context, []string, time.Time) ([]string, error) {
	w.freqStale++
	return nil, nil
}

func (w *dReadSpyWriter) ItemKeywordsStaleSince(context.Context, []int64, time.Time) ([]int64, error) {
	w.itemStale++
	return nil, nil
}

// dSourceSpyWriter считает HTTP-вызовы ручек O5.
type dSourceSpy struct {
	*MockSource
	freqCalls, itemCalls int
}

func (s *dSourceSpy) KeywordFrequency(ctx context.Context, keyword string) ([]KeywordFrequencyRow, error) {
	s.freqCalls++
	return s.MockSource.KeywordFrequency(ctx, keyword)
}

func (s *dSourceSpy) ItemKeywords(ctx context.Context, nmID int64, d1, d2 string) ([]ItemKeywordRow, error) {
	s.itemCalls++
	return s.MockSource.ItemKeywords(ctx, nmID, d1, d2)
}

// TestDownloader_NichesOnlyNoDPhases — прод-дефолт niches_only: ноль
// D-запросов и ноль чтений seed/фокуса, поведение O1–O4 не меняется.
func TestDownloader_NichesOnlyNoDPhases(t *testing.T) {
	src := &dSourceSpy{MockSource: NewMockSource()}
	w := &dReadSpyWriter{}
	ps, err := ResolvePhases("", "niches_only", map[string][]string{
		"niches_only": {"categories_list", "niche_categories", "category_daily",
			"category_sellers", "keyword_frequency", "item_keywords"},
	})
	if err != nil {
		t.Fatalf("phases: %v", err)
	}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date:           "2026-12-08",
		WindowDays:     28,
		TopItems:       10,
		NicheAllowlist: []int64{7530, 7545},
		Phases:         ps,
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if src.freqCalls != 0 || src.itemCalls != 0 {
		t.Errorf("D-запросы при niches_only: freq=%d item=%d", src.freqCalls, src.itemCalls)
	}
	if w.freqSeed+w.focus+w.freqStale+w.itemStale != 0 {
		t.Errorf("чтения D при niches_only: seed=%d focus=%d freqStale=%d itemStale=%d",
			w.freqSeed, w.focus, w.freqStale, w.itemStale)
	}
	if res.KeywordWords != 0 || res.KeywordFreqRows != 0 || res.ItemKeywordSkus != 0 ||
		res.ItemKeywordRows != 0 || res.ItemKeywordPositionRows != 0 {
		t.Errorf("D-счётчики при niches_only: %d/%d/%d/%d/%d", res.KeywordWords,
			res.KeywordFreqRows, res.ItemKeywordSkus, res.ItemKeywordRows, res.ItemKeywordPositionRows)
	}
	// O1–O4 живы: нишевые и справочник качаются, категорийные скипнуты.
	if res.NichesLoaded != 2 || res.DailyRows == 0 || res.ItemRows == 0 || res.SellerRows == 0 {
		t.Errorf("O1–O4 поведение изменилось: loaded=%d daily=%d items=%d sellers=%d",
			res.NichesLoaded, res.DailyRows, res.ItemRows, res.SellerRows)
	}
	if res.CategoryRows != 0 || res.CategoryNicheRows != 0 {
		t.Errorf("категорийные фазы не скипнуты: %d/%d", res.CategoryRows, res.CategoryNicheRows)
	}
}

// TestDownloader_KeywordsOnlySet — dev-набор keywords_only: только D1/D2,
// остальные фазы скипнуты (справочник ниш грузится всегда — это не фаза).
func TestDownloader_KeywordsOnlySet(t *testing.T) {
	src := &dSourceSpy{MockSource: NewMockSource()}
	w := NewDiscardWriter()
	ps, err := ResolvePhases("", "keywords_only", map[string][]string{
		"keywords_only": {"niches_by_date", "niche_items", "niche_sellers", "niche_keywords",
			"categories_list", "niche_categories", "category_daily", "category_sellers"},
	})
	if err != nil {
		t.Fatalf("phases: %v", err)
	}
	dl, _ := NewDownloader(src, w, DownloadOptions{
		Date:           "2026-12-08",
		WindowDays:     28,
		TopItems:       10,
		NicheAllowlist: []int64{7530, 7545},
		Phases:         ps,
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.KeywordRows != 0 || res.DailyRows != 0 || res.ItemRows != 0 ||
		res.SellerRows != 0 || res.CategoryRows != 0 {
		t.Errorf("лишние фазы исполнились: %+v", res)
	}
	// seed/фокус — из БД (нишевые фазы скипнуты, DiscardWriter вернёт nil) →
	// D-фазы пусты. Это корректно и документировано: keywords_only без
	// предварительно накачанных ниш данных не даёт; в dev-смоуке ниши уже есть.
	if res.KeywordWords != 0 || res.ItemKeywordSkus != 0 {
		t.Errorf("seed/фокус в mock без БД должен быть пуст: %d/%d", res.KeywordWords, res.ItemKeywordSkus)
	}
}
