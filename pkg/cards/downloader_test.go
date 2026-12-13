package cards

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// mockWriter implements CardsWriter in-memory for testing.
// It records the save time per nm_id, so stale-card queries behave like the
// real adapters (downloaded_at cutoff).
type mockWriter struct {
	mu        sync.Mutex
	saved     map[int]time.Time
	pruneRuns int // number of PruneCards calls
	countRuns int // number of CountStaleCards calls
	failCount error
	failPrune error
}

func newMockWriter() *mockWriter {
	return &mockWriter{saved: make(map[int]time.Time)}
}

func (w *mockWriter) SaveCards(_ context.Context, cards []wb.ProductCard) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now().UTC()
	for _, c := range cards {
		w.saved[c.NmID] = now
	}
	return len(cards), nil
}

func (w *mockWriter) CountCards(_ context.Context) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.saved), nil
}

func (w *mockWriter) CountStaleCards(_ context.Context, cutoff time.Time) (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.countRuns++
	if w.failCount != nil {
		return 0, w.failCount
	}
	var n int64
	for _, savedAt := range w.saved {
		if savedAt.Before(cutoff) {
			n++
		}
	}
	return n, nil
}

func (w *mockWriter) PruneCards(_ context.Context, cutoff time.Time) (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pruneRuns++
	if w.failPrune != nil {
		return 0, w.failPrune
	}
	var n int64
	for nmID, savedAt := range w.saved {
		if savedAt.Before(cutoff) {
			delete(w.saved, nmID)
			n++
		}
	}
	return n, nil
}

// ageCard rewinds the recorded save time of nmID (test helper).
func (w *mockWriter) ageCard(nmID int, t time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.saved[nmID] = t
}

func (w *mockWriter) hasCard(nmID int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.saved[nmID]
	return ok
}

func TestDownloader_Basic(t *testing.T) {
	source := NewMockCardsSource(250) // 3 pages (100 + 100 + 50)
	writer := newMockWriter()

	dl := NewDownloader(source, writer, DownloadOptions{})
	result, err := dl.Run(context.Background())

	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if result.TotalCards != 250 {
		t.Errorf("TotalCards = %d, want 250", result.TotalCards)
	}
	if result.Requests != 3 {
		t.Errorf("Requests = %d, want 3", result.Requests)
	}

	count, _ := writer.CountCards(context.Background())
	if count != 250 {
		t.Errorf("saved count = %d, want 250", count)
	}
}

func TestDownloader_DryRun(t *testing.T) {
	source := NewMockCardsSource(50)
	writer := newMockWriter()

	dl := NewDownloader(source, writer, DownloadOptions{DryRun: true})
	result, err := dl.Run(context.Background())

	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if result.TotalCards != 50 {
		t.Errorf("TotalCards = %d, want 50", result.TotalCards)
	}

	// Writer should have NO cards (dry-run skips SaveCards)
	count, _ := writer.CountCards(context.Background())
	if count != 0 {
		t.Errorf("saved count = %d, want 0 (dry-run)", count)
	}
}

func TestDownloader_Limit(t *testing.T) {
	source := NewMockCardsSource(250)
	writer := newMockWriter()

	dl := NewDownloader(source, writer, DownloadOptions{Limit: 42})
	result, err := dl.Run(context.Background())

	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if result.TotalCards != 42 {
		t.Errorf("TotalCards = %d, want 42 (limit)", result.TotalCards)
	}

	count, _ := writer.CountCards(context.Background())
	if count != 42 {
		t.Errorf("saved count = %d, want 42", count)
	}
}

func TestDownloader_ContextCancel(t *testing.T) {
	source := NewMockCardsSource(250)
	writer := newMockWriter()

	// Use a context that's already past deadline — guarantees immediate cancellation
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	dl := NewDownloader(source, writer, DownloadOptions{})
	_, err := dl.Run(ctx)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got: %v", err)
	}
}

// TestDownloader_Prune: after a complete pass, a card not refreshed in this run
// is deleted; the freshly saved card survives.
func TestDownloader_Prune(t *testing.T) {
	ctx := context.Background()
	writer := newMockWriter()

	// First run: two cards, default options (no prune).
	if _, err := NewDownloader(NewMockCardsSource(2), writer, DownloadOptions{}).Run(ctx); err != nil {
		t.Fatalf("first Run() error: %v", err)
	}
	if writer.pruneRuns != 0 {
		t.Fatalf("pruneRuns after default run = %d, want 0 (PruneMissing off)", writer.pruneRuns)
	}

	// nm_id=100001 drops out of the catalog and keeps an old downloaded_at.
	// Only 2s in the past: a regression that uses "now - 1h" as the cutoff
	// (instead of the run start) would not treat this card as stale.
	writer.ageCard(100001, time.Now().UTC().Add(-2*time.Second))

	// Second run: only nm_id=100000 is returned, prune enabled.
	result, err := NewDownloader(NewMockCardsSource(1), writer, DownloadOptions{PruneMissing: true}).Run(ctx)
	if err != nil {
		t.Fatalf("second Run() error: %v", err)
	}

	if result.Pruned != 1 {
		t.Errorf("Pruned = %d, want 1", result.Pruned)
	}
	if result.Partial {
		t.Errorf("Partial = true, want false")
	}
	if writer.hasCard(100001) {
		t.Errorf("nm_id=100001 still present, want pruned")
	}
	if !writer.hasCard(100000) {
		t.Errorf("nm_id=100000 missing, want kept (refreshed this run)")
	}
	count, _ := writer.CountCards(ctx)
	if count != 1 {
		t.Errorf("remaining cards = %d, want 1", count)
	}
}

// TestDownloader_PruneCountOnly: stale candidates are reported, nothing is deleted.
func TestDownloader_PruneCountOnly(t *testing.T) {
	ctx := context.Background()
	writer := newMockWriter()

	if _, err := NewDownloader(NewMockCardsSource(2), writer, DownloadOptions{}).Run(ctx); err != nil {
		t.Fatalf("first Run() error: %v", err)
	}
	writer.ageCard(100001, time.Now().UTC().Add(-2*time.Second))

	result, err := NewDownloader(NewMockCardsSource(1), writer, DownloadOptions{
		PruneMissing:   true,
		PruneCountOnly: true,
	}).Run(ctx)
	if err != nil {
		t.Fatalf("second Run() error: %v", err)
	}

	if result.StaleCandidates != 1 {
		t.Errorf("StaleCandidates = %d, want 1", result.StaleCandidates)
	}
	if result.Pruned != 0 {
		t.Errorf("Pruned = %d, want 0 (count-only)", result.Pruned)
	}
	if writer.pruneRuns != 0 {
		t.Errorf("pruneRuns = %d, want 0 (count-only)", writer.pruneRuns)
	}
	if !writer.hasCard(100001) {
		t.Errorf("nm_id=100001 deleted in count-only mode, want kept")
	}
	count, _ := writer.CountCards(ctx)
	if count != 2 {
		t.Errorf("remaining cards = %d, want 2 (count-only)", count)
	}
}

// partialErrSource returns a full first page, then a second page with cards
// alongside an error — the CardsSource contract allows both.
type partialErrSource struct {
	calls int
}

func (s *partialErrSource) GetCardsPage(_ context.Context, _ wb.CardsSettings) ([]wb.ProductCard, *wb.CardsCursorResponse, error) {
	s.calls++
	card := wb.ProductCard{NmID: 100000 + s.calls - 1, UpdatedAt: "2026-01-01T00:00:00Z"}
	if s.calls == 1 {
		// Total == PageSize (1) so the downloader requests the next page.
		return []wb.ProductCard{card}, &wb.CardsCursorResponse{
			UpdatedAt: card.UpdatedAt, NmID: card.NmID, Total: 1,
		}, nil
	}
	return []wb.ProductCard{card}, nil, errors.New("page 2 timeout")
}

// TestDownloader_NoPruneOnPartial: prune is skipped when a page failed partially.
func TestDownloader_NoPruneOnPartial(t *testing.T) {
	writer := newMockWriter()

	result, err := NewDownloader(&partialErrSource{}, writer, DownloadOptions{
		PageSize:     1,
		PruneMissing: true,
	}).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	if !result.Partial {
		t.Errorf("Partial = false, want true")
	}
	if writer.pruneRuns != 0 {
		t.Errorf("pruneRuns = %d, want 0 (partial run)", writer.pruneRuns)
	}
	if writer.countRuns != 0 {
		t.Errorf("countRuns = %d, want 0 (partial run)", writer.countRuns)
	}
}

// TestDownloader_NoPruneOnLimit: prune is skipped when opts.Limit stopped the pass.
func TestDownloader_NoPruneOnLimit(t *testing.T) {
	writer := newMockWriter()

	result, err := NewDownloader(NewMockCardsSource(250), writer, DownloadOptions{
		Limit:        5,
		PruneMissing: true,
	}).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	if result.TotalCards != 5 {
		t.Errorf("TotalCards = %d, want 5", result.TotalCards)
	}
	if writer.pruneRuns != 0 {
		t.Errorf("pruneRuns = %d, want 0 (limit set)", writer.pruneRuns)
	}
}

// TestDownloader_NoPruneOnDryRun: prune is skipped in dry-run mode.
func TestDownloader_NoPruneOnDryRun(t *testing.T) {
	writer := newMockWriter()

	result, err := NewDownloader(NewMockCardsSource(50), writer, DownloadOptions{
		DryRun:       true,
		PruneMissing: true,
	}).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	if result.Pruned != 0 {
		t.Errorf("Pruned = %d, want 0 (dry-run)", result.Pruned)
	}
	if writer.pruneRuns != 0 {
		t.Errorf("pruneRuns = %d, want 0 (dry-run)", writer.pruneRuns)
	}
}

// TestDownloader_NoPruneOnEmptyCatalog: an empty API response must never be
// treated as "the catalog is empty, delete everything".
func TestDownloader_NoPruneOnEmptyCatalog(t *testing.T) {
	writer := newMockWriter()

	result, err := NewDownloader(NewMockCardsSource(0), writer, DownloadOptions{
		PruneMissing: true,
	}).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	if result.TotalCards != 0 {
		t.Errorf("TotalCards = %d, want 0", result.TotalCards)
	}
	if writer.pruneRuns != 0 {
		t.Errorf("pruneRuns = %d, want 0 (empty catalog)", writer.pruneRuns)
	}
	if writer.countRuns != 0 {
		t.Errorf("countRuns = %d, want 0 (empty catalog)", writer.countRuns)
	}
}

// TestDownloader_PruneCountError: a CountStaleCards failure is returned to the
// caller, the run's Duration is set, and nothing is deleted.
func TestDownloader_PruneCountError(t *testing.T) {
	ctx := context.Background()
	writer := newMockWriter()

	if _, err := NewDownloader(NewMockCardsSource(2), writer, DownloadOptions{}).Run(ctx); err != nil {
		t.Fatalf("first Run() error: %v", err)
	}
	writer.ageCard(100001, time.Now().UTC().Add(-2*time.Second))

	injected := errors.New("count failed")
	writer.failCount = injected
	result, err := NewDownloader(NewMockCardsSource(1), writer, DownloadOptions{
		PruneMissing:   true,
		PruneCountOnly: true,
	}).Run(ctx)
	if !errors.Is(err, injected) {
		t.Fatalf("Run() error = %v, want wrapped %v", err, injected)
	}
	if result.Duration <= 0 {
		t.Errorf("Duration = %v, want > 0", result.Duration)
	}
	if result.Pruned != 0 {
		t.Errorf("Pruned = %d, want 0", result.Pruned)
	}
	if !writer.hasCard(100001) {
		t.Errorf("nm_id=100001 deleted on count error, want kept")
	}
	count, _ := writer.CountCards(ctx)
	if count != 2 {
		t.Errorf("cards after count error = %d, want 2", count)
	}
}

// TestDownloader_PruneDeleteError: a PruneCards failure is returned to the
// caller, the run's Duration is set, and nothing is deleted.
func TestDownloader_PruneDeleteError(t *testing.T) {
	ctx := context.Background()
	writer := newMockWriter()

	if _, err := NewDownloader(NewMockCardsSource(2), writer, DownloadOptions{}).Run(ctx); err != nil {
		t.Fatalf("first Run() error: %v", err)
	}
	writer.ageCard(100001, time.Now().UTC().Add(-2*time.Second))

	injected := errors.New("prune failed")
	writer.failPrune = injected
	result, err := NewDownloader(NewMockCardsSource(1), writer, DownloadOptions{
		PruneMissing: true,
	}).Run(ctx)
	if !errors.Is(err, injected) {
		t.Fatalf("Run() error = %v, want wrapped %v", err, injected)
	}
	if result.Duration <= 0 {
		t.Errorf("Duration = %v, want > 0", result.Duration)
	}
	if result.Pruned != 0 {
		t.Errorf("Pruned = %d, want 0", result.Pruned)
	}
	if !writer.hasCard(100001) {
		t.Errorf("nm_id=100001 deleted on prune error, want kept")
	}
	count, _ := writer.CountCards(ctx)
	if count != 2 {
		t.Errorf("cards after prune error = %d, want 2", count)
	}
}
