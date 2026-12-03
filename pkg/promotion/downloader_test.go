package promotion

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// TestRun_AllPhasesComplete verifies that Run() executes all 14 phases
// when all skip flags are off and V1 campaign data exists.
func TestRun_AllPhasesComplete(t *testing.T) {
	opts := DownloadOptions{
		ProductIDs: []wb.NormqueryItem{
			{AdvertID: 12345, NmID: 100001},
			{AdvertID: 12345, NmID: 100002},
			{AdvertID: 67890, NmID: 200001},
		},
		BeginDate:     "2026-05-28",
		EndDate:       "2026-06-03",
		CalendarBegin: "2026-05-04",
		CalendarEnd:   "2026-07-04",
		RateLimits: RateLimits{
			Normquery:           300,
			NormqueryBurst:      10,
			NormqueryStats:      10,
			NormqueryStatsBurst: 10,
			BidRec:              5,
			BidRecBurst:         3,
			Finance:             60,
			FinanceBurst:        5,
			Calendar:            100,
			CalendarBurst:       5,
			MinBids:             20,
			MinBidsBurst:        5,
		},
		// No skip flags — all phases enabled.
	}

	dl := NewDownloader(NewMockSource(), NewDiscardWriter(), NewMockReader(), opts)
	result, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	// 14 phases total: bids(1) + normquery(4) + recommendations(1) + finance(3) + calendar(3) + budgets(1) + min_bids(1)
	expectedSteps := 14
	if result.TotalSteps != expectedSteps {
		t.Errorf("TotalSteps = %d, want %d", result.TotalSteps, expectedSteps)
	}
	if result.CompletedSteps != expectedSteps {
		t.Errorf("CompletedSteps = %d, want %d", result.CompletedSteps, expectedSteps)
	}
	if result.Errors != 0 {
		t.Errorf("Errors = %d, want 0", result.Errors)
	}
	if result.Duration == 0 {
		t.Error("Duration should be > 0")
	}
}

// TestRun_AllSkipped verifies that Run() does nothing when all skip flags are on.
func TestRun_AllSkipped(t *testing.T) {
	opts := DownloadOptions{
		ProductIDs: []wb.NormqueryItem{
			{AdvertID: 12345, NmID: 100001},
		},
		BeginDate:           "2026-05-28",
		EndDate:             "2026-06-03",
		CalendarBegin:       "2026-05-04",
		CalendarEnd:         "2026-07-04",
		SkipBids:            true,
		SkipNormquery:       true,
		SkipRecommendations: true,
		SkipFinance:         true,
		SkipCalendar:        true,
		SkipBudgets:         true,
		SkipMinBids:         true,
	}

	dl := NewDownloader(NewMockSource(), NewDiscardWriter(), NewMockReader(), opts)
	result, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	if result.TotalSteps != 0 {
		t.Errorf("TotalSteps = %d, want 0 (all skipped)", result.TotalSteps)
	}
	if result.CompletedSteps != 0 {
		t.Errorf("CompletedSteps = %d, want 0", result.CompletedSteps)
	}
}

// TestRun_NoV1Data verifies that only finance + calendar phases run
// when there are no V1 campaign products (empty ProductIDs).
func TestRun_NoV1Data(t *testing.T) {
	opts := DownloadOptions{
		ProductIDs:    nil, // no V1 data
		BeginDate:     "2026-05-28",
		EndDate:       "2026-06-03",
		CalendarBegin: "2026-05-04",
		CalendarEnd:   "2026-07-04",
		RateLimits: RateLimits{
			Finance:       60,
			FinanceBurst:  5,
			Calendar:      100,
			CalendarBurst: 5,
		},
	}

	dl := NewDownloader(NewMockSource(), NewDiscardWriter(), NewMockReader(), opts)
	result, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	// Without V1 data: only finance(3) + calendar(3) = 6 phases
	expectedSteps := 6
	if result.TotalSteps != expectedSteps {
		t.Errorf("TotalSteps = %d, want %d (finance+calendar only)", result.TotalSteps, expectedSteps)
	}
	if result.CompletedSteps != expectedSteps {
		t.Errorf("CompletedSteps = %d, want %d", result.CompletedSteps, expectedSteps)
	}
}

// TestExtractAdvertIDs verifies deduplication of advert IDs from product pairs.
func TestExtractAdvertIDs(t *testing.T) {
	tests := []struct {
		name  string
		input []wb.NormqueryItem
		want  int // expected unique count
	}{
		{
			name:  "empty",
			input: nil,
			want:  0,
		},
		{
			name:  "single",
			input: []wb.NormqueryItem{{AdvertID: 1, NmID: 100}},
			want:  1,
		},
		{
			name: "all_same_advert",
			input: []wb.NormqueryItem{
				{AdvertID: 1, NmID: 100},
				{AdvertID: 1, NmID: 200},
				{AdvertID: 1, NmID: 300},
			},
			want: 1,
		},
		{
			name: "mixed",
			input: []wb.NormqueryItem{
				{AdvertID: 1, NmID: 100},
				{AdvertID: 2, NmID: 200},
				{AdvertID: 1, NmID: 300},
				{AdvertID: 3, NmID: 400},
				{AdvertID: 2, NmID: 500},
			},
			want: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractAdvertIDs(tt.input)
			if len(got) != tt.want {
				t.Errorf("extractAdvertIDs returned %d IDs, want %d", len(got), tt.want)
			}
			// Verify no duplicates
			seen := make(map[int]bool)
			for _, id := range got {
				if seen[id] {
					t.Errorf("duplicate advert ID %d in result", id)
				}
				seen[id] = true
			}
		})
	}
}

// TestRun_DryRun verifies that DryRun mode completes without errors
// but doesn't actually write (DiscardWriter counter stays at 0 for
// phases that skip saving when DryRun=true).
func TestRun_DryRun(t *testing.T) {
	opts := DownloadOptions{
		ProductIDs: []wb.NormqueryItem{
			{AdvertID: 12345, NmID: 100001},
		},
		BeginDate:     "2026-05-28",
		EndDate:       "2026-06-03",
		CalendarBegin: "2026-05-04",
		CalendarEnd:   "2026-07-04",
		DryRun:        true,
		RateLimits: RateLimits{
			Normquery:           300,
			NormqueryBurst:      10,
			NormqueryStats:      10,
			NormqueryStatsBurst: 10,
			BidRec:              5,
			BidRecBurst:         3,
			Finance:             60,
			FinanceBurst:        5,
			Calendar:            100,
			CalendarBurst:       5,
			MinBids:             20,
			MinBidsBurst:        5,
		},
	}

	dw := NewDiscardWriter()
	dl := NewDownloader(NewMockSource(), dw, NewMockReader(), opts)
	result, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	if result.CompletedSteps != 14 {
		t.Errorf("CompletedSteps = %d, want 14", result.CompletedSteps)
	}
	// In DryRun mode, writer is never called (each phase checks !d.opts.DryRun before saving)
	if dw.Saved() != 0 {
		t.Errorf("DiscardWriter.Saved() = %d, want 0 (DryRun should skip all writes)", dw.Saved())
	}
}

// rescueTestSource fails the first N GetNormqueryStats calls (429-подобное),
// дальше отвечает как обычный мок — для тестов rescue-долива.
type rescueTestSource struct {
	*MockSource
	failCalls int
	calls     int
}

func (s *rescueTestSource) GetNormqueryStats(ctx context.Context, req wb.NormqueryStatsRequest, rateLimit, burst int) (*wb.NormqueryStatsResponse, error) {
	s.calls++
	if s.calls <= s.failCalls {
		return nil, fmt.Errorf("429 rate limited: test storm")
	}
	return s.MockSource.GetNormqueryStats(ctx, req, rateLimit, burst)
}

func rescueTestOpts() DownloadOptions {
	return DownloadOptions{
		ProductIDs: []wb.NormqueryItem{
			{AdvertID: 12345, NmID: 100001},
			{AdvertID: 12345, NmID: 100002},
			{AdvertID: 67890, NmID: 200001},
		},
		BeginDate: "2026-10-13",
		EndDate:   "2026-10-15",
		// Только normquery-фазы: stats + clusters + bids + minus.
		SkipBids: true, SkipRecommendations: true, SkipFinance: true,
		SkipCalendar: true, SkipBudgets: true, SkipMinBids: true,
		RescueTimeout:   5 * time.Second,
		RescuePassSleep: 5 * time.Millisecond,
	}
}

// TestNormqueryStatsRescue_Recovers: батч упал в основном проходе → rescue-долив
// вытащил его первым же проходом → фаза без ошибок (ночь 16.10: 12/12 так).
func TestNormqueryStatsRescue_Recovers(t *testing.T) {
	src := &rescueTestSource{MockSource: NewMockSource(), failCalls: 1}
	dl := NewDownloader(src, NewDiscardWriter(), NewMockReader(), rescueTestOpts())

	result, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if result.Errors != 0 {
		t.Errorf("Errors = %d, want 0 (долив должен вытащить упавший батч)", result.Errors)
	}
	if src.calls != 2 {
		t.Errorf("GetNormqueryStats calls = %d, want 2 (основной + rescue-проход)", src.calls)
	}
}

// TestNormqueryStatsRescue_LostAfterBudget: батч падает всегда → проходы до
// исчерпания бюджета → остаток потерь → честная ошибка фазы (а не «done» с дыркой).
func TestNormqueryStatsRescue_LostAfterBudget(t *testing.T) {
	src := &rescueTestSource{MockSource: NewMockSource(), failCalls: 1_000_000}
	opts := rescueTestOpts()
	opts.RescueTimeout = 40 * time.Millisecond
	opts.RescuePassSleep = 5 * time.Millisecond
	dl := NewDownloader(src, NewDiscardWriter(), NewMockReader(), opts)

	result, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v (Run считает ошибки шагов, не фейлит сам)", err)
	}
	if result.Errors != 1 {
		t.Errorf("Errors = %d, want 1 (normquery-stats: потери после бюджета)", result.Errors)
	}
	if src.calls < 3 {
		t.Errorf("calls = %d, want ≥ 3 (основной + несколько rescue-проходов в бюджете)", src.calls)
	}
}

// TestNormqueryStatsRescue_AllowedThreshold: потери в пределах max_allowed_errors
// не валят фазу (порог задаётся явно).
func TestNormqueryStatsRescue_AllowedThreshold(t *testing.T) {
	src := &rescueTestSource{MockSource: NewMockSource(), failCalls: 1_000_000}
	opts := rescueTestOpts()
	opts.RescueTimeout = 40 * time.Millisecond
	opts.RescuePassSleep = 5 * time.Millisecond
	opts.MaxAllowedErrors = 100 // 3 потерянных items — в пределах порога
	dl := NewDownloader(src, NewDiscardWriter(), NewMockReader(), opts)

	result, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if result.Errors != 0 {
		t.Errorf("Errors = %d, want 0 (потери 3 ≤ порога 100)", result.Errors)
	}
}

// bidsRecordingSource считает вызовы GetAdvertDetails (периметр фазы bids).
type bidsRecordingSource struct {
	*MockSource
	calls [][]int
}

func (s *bidsRecordingSource) GetAdvertDetails(ctx context.Context, ids []int) ([]wb.AdvertDetail, error) {
	s.calls = append(s.calls, append([]int(nil), ids...))
	return s.MockSource.GetAdvertDetails(ctx, ids)
}

// bidsOnlyOpts включает только фазу bids.
func bidsOnlyOpts() DownloadOptions {
	return DownloadOptions{
		BeginDate:     "2026-12-01",
		EndDate:       "2026-12-02",
		SkipNormquery: true, SkipRecommendations: true, SkipFinance: true,
		SkipCalendar: true, SkipBudgets: true, SkipMinBids: true,
	}
}

// TestDownloadCampaignBids_PerimeterSelection: BidsAdvertIDs задан → фаза
// берёт advert ID из него (не из ProductIDs); nil → старое поведение
// (extractAdvertIDs из ProductIDs). Аудит kb business-logic/43.
func TestDownloadCampaignBids_PerimeterSelection(t *testing.T) {
	// Задан периметр: источник = opts.BidsAdvertIDs, даже при пустых ProductIDs.
	src := &bidsRecordingSource{MockSource: NewMockSource()}
	opts := bidsOnlyOpts()
	opts.ProductIDs = nil
	opts.BidsAdvertIDs = []int{7, 8, 9}
	if _, err := NewDownloader(src, NewDiscardWriter(), NewMockReader(), opts).Run(context.Background()); err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if len(src.calls) != 1 || len(src.calls[0]) != 3 || src.calls[0][0] != 7 || src.calls[0][2] != 9 {
		t.Fatalf("calls = %v, want один батч [7 8 9] из BidsAdvertIDs", src.calls)
	}

	// Периметр не задан: источник = ProductIDs (фильтр statuses, как раньше).
	src2 := &bidsRecordingSource{MockSource: NewMockSource()}
	opts2 := bidsOnlyOpts()
	opts2.ProductIDs = []wb.NormqueryItem{
		{AdvertID: 12345, NmID: 100001},
		{AdvertID: 12345, NmID: 100002},
		{AdvertID: 67890, NmID: 200001},
	}
	if _, err := NewDownloader(src2, NewDiscardWriter(), NewMockReader(), opts2).Run(context.Background()); err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if len(src2.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(src2.calls))
	}
	got := map[int]bool{}
	for _, id := range src2.calls[0] {
		got[id] = true
	}
	if len(got) != 2 || !got[12345] || !got[67890] {
		t.Errorf("batch ids = %v, want уникальные {12345, 67890} из ProductIDs", src2.calls[0])
	}
}

// TestDownloadCampaignBids_BatchingBothSources: батчирование по 50 работает
// поверх обоих источников — отдельного периметра и extract из ProductIDs.
func TestDownloadCampaignBids_BatchingBothSources(t *testing.T) {
	// Периметр: 121 ID → 3 батча 50+50+21.
	perimeter := make([]int, 121)
	for i := range perimeter {
		perimeter[i] = 200000 + i
	}
	src := &bidsRecordingSource{MockSource: NewMockSource()}
	opts := bidsOnlyOpts()
	opts.BidsAdvertIDs = perimeter
	if _, err := NewDownloader(src, NewDiscardWriter(), NewMockReader(), opts).Run(context.Background()); err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if len(src.calls) != 3 {
		t.Fatalf("calls = %d, want 3 (bids perimeter)", len(src.calls))
	}
	for i, want := range []int{50, 50, 21} {
		if got := len(src.calls[i]); got != want {
			t.Errorf("perimeter batch %d size = %d, want %d", i+1, got, want)
		}
	}

	// ProductIDs: 101 уникальный advert → 3 батча 50+50+1.
	productIDs := make([]wb.NormqueryItem, 101)
	for i := range productIDs {
		productIDs[i] = wb.NormqueryItem{AdvertID: 300000 + i, NmID: 400000 + i}
	}
	src2 := &bidsRecordingSource{MockSource: NewMockSource()}
	opts2 := bidsOnlyOpts()
	opts2.ProductIDs = productIDs
	if _, err := NewDownloader(src2, NewDiscardWriter(), NewMockReader(), opts2).Run(context.Background()); err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if len(src2.calls) != 3 {
		t.Fatalf("calls = %d, want 3 (product IDs source)", len(src2.calls))
	}
	for i, want := range []int{50, 50, 1} {
		if got := len(src2.calls[i]); got != want {
			t.Errorf("productIDs batch %d size = %d, want %d", i+1, got, want)
		}
	}
}
