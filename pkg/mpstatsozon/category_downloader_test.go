package mpstatsozon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"
)

// categoryCapture — Writer, перехватывающий категорийные записи O4; остальное
// (нишевые фазы) — no-op из DiscardWriter. Позволяет проверять область моста,
// фокус, TTL-гард и shrink-гард без БД.
type categoryCapture struct {
	DiscardWriter

	nicheSaves   []string // пути SaveCategoryNiches в порядке вызовов
	nicheRows    int
	dailyPaths   []string
	sellerPaths  []string
	categoryRows int

	freshCategories bool            // ответ CategoriesFreshSince
	prevCategories  int             // ответ CountCategories
	dictPaths       []string        // ответ LoadCategoryPaths
	focus           []CategoryFocus // ответ LoadFocusCategories
	nichePaths      map[int64]string
}

var _ Writer = (*categoryCapture)(nil)

func (w *categoryCapture) SaveCategories(_ context.Context, rows []CategoryRow) (int, error) {
	w.categoryRows += len(rows)
	return len(rows), nil
}

func (w *categoryCapture) CategoriesFreshSince(_ context.Context, _ time.Time) (bool, error) {
	return w.freshCategories, nil
}

func (w *categoryCapture) CountCategories(_ context.Context) (int, error) {
	return w.prevCategories, nil
}

func (w *categoryCapture) LoadCategoryPaths(_ context.Context) ([]string, error) {
	return w.dictPaths, nil
}

func (w *categoryCapture) LoadNichePaths(_ context.Context, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	for _, id := range ids {
		out[id] = w.nichePaths[id]
	}
	return out, nil
}

func (w *categoryCapture) LoadFocusCategories(_ context.Context, _ int) ([]CategoryFocus, error) {
	return w.focus, nil
}

func (w *categoryCapture) SaveCategoryNiches(_ context.Context, path, _ string, rows []CategoryNicheRow) (int, error) {
	w.nicheSaves = append(w.nicheSaves, path)
	w.nicheRows += len(rows)
	return len(rows), nil
}

func (w *categoryCapture) SaveCategoryDaily(_ context.Context, rows []CategoryDailyRow) (int, error) {
	if len(rows) > 0 {
		w.dailyPaths = append(w.dailyPaths, rows[0].CategoryPath)
	}
	return len(rows), nil
}

func (w *categoryCapture) SaveCategorySellers(_ context.Context, rows []CategorySellerRow) (int, error) {
	if len(rows) > 0 {
		w.sellerPaths = append(w.sellerPaths, rows[0].CategoryPath)
	}
	return len(rows), nil
}

// categorySource — MockSource со счётчиками вызовов категорийных ручек и
// управляемыми сбоями (honest-errors, дубли, пустой мост).
type categorySource struct {
	*MockSource

	listCalls   int
	nicheCalls  []string
	dailyCalls  []string
	sellerCalls []string

	nicheErr    bool // CategoryNiches всегда ошибается
	dailyErr    bool // CategoryByDate всегда ошибается
	nicheDup    bool // ответ моста содержит дубль niche_id
	emptyNiches bool // ответ моста пуст
}

var _ Source = (*categorySource)(nil)

func (s *categorySource) CategoryList(ctx context.Context) ([]CategoryRow, error) {
	s.listCalls++
	return s.MockSource.CategoryList(ctx)
}

func (s *categorySource) CategoryNiches(ctx context.Context, path, d1, d2 string) ([]CategoryNicheRow, error) {
	s.nicheCalls = append(s.nicheCalls, path)
	if s.nicheErr {
		return nil, errors.New("мост недоступен")
	}
	if s.emptyNiches {
		return nil, nil
	}
	rows, err := s.MockSource.CategoryNiches(ctx, path, d1, d2)
	if err != nil {
		return nil, err
	}
	if s.nicheDup && len(rows) > 0 {
		rows = append(rows, rows[0])
	}
	return rows, nil
}

func (s *categorySource) CategoryByDate(ctx context.Context, path, d1, d2, groupBy string) ([]CategoryDailyRow, error) {
	s.dailyCalls = append(s.dailyCalls, path)
	if s.dailyErr {
		return nil, errors.New("by_date недоступен")
	}
	return s.MockSource.CategoryByDate(ctx, path, d1, d2, groupBy)
}

func (s *categorySource) CategorySellers(ctx context.Context, path, d1, d2 string) ([]CategorySellerRow, error) {
	s.sellerCalls = append(s.sellerCalls, path)
	return s.MockSource.CategorySellers(ctx, path, d1, d2)
}

// wantBridgePaths — 7 путей области моста для фокуса {7530, 7545} (проба
// 10.12: предки ниш ∩ словарь; «Одежда» общая для обеих ниш).
var wantBridgePaths = []string{
	"Одежда",
	"Одежда/Женская одежда",
	"Одежда/Женская одежда/Верхняя одежда женская",
	"Одежда/Женская одежда/Верхняя одежда женская/Куртки и пуховики женские",
	"Одежда/Мужская одежда",
	"Одежда/Мужская одежда/Верхняя одежда мужская",
	"Одежда/Мужская одежда/Верхняя одежда мужская/Куртки и пуховики мужские",
}

func assertSamePaths(t *testing.T, got, want []string) {
	t.Helper()
	g := append([]string(nil), got...)
	w := append([]string(nil), want...)
	sort.Strings(g)
	sort.Strings(w)
	if strings.Join(g, "|") != strings.Join(w, "|") {
		t.Errorf("пути = %v, want %v", got, want)
	}
}

func newCategoryDownloader(t *testing.T, src Source, w Writer, opts DownloadOptions) *Downloader {
	t.Helper()
	if opts.Date == "" {
		opts.Date = "2026-12-08"
	}
	dl, err := NewDownloader(src, w, opts)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return dl
}

// TestCategoryPhase_FullMock — полный набор: справочник 8 путей, мост ровно по
// 7 путям (предки двух ниш), 3 связи на путь (21), daily 7×4=28, sellers 7×3=21.
func TestCategoryPhase_FullMock(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource()}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530, 7545},
		Phases: PhaseSet{Name: PhaseSetFull},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("errors=%d: %v", res.Errors, res.ErrMessages)
	}
	if res.CategoryRows != 8 || w.categoryRows != 8 {
		t.Errorf("справочник: rows=%d saved=%d, want 8/8", res.CategoryRows, w.categoryRows)
	}
	if res.CategoriesFresh {
		t.Error("CategoriesFresh=true при перекачке справочника")
	}
	if src.listCalls != 1 {
		t.Errorf("CategoryList вызовов=%d, want 1", src.listCalls)
	}
	if len(src.nicheCalls) != 7 {
		t.Fatalf("мост путей=%d, want 7: %v", len(src.nicheCalls), src.nicheCalls)
	}
	assertSamePaths(t, src.nicheCalls, wantBridgePaths)
	if len(w.nicheSaves) != 7 || res.CategoryNicheRows != 21 {
		t.Errorf("мост: saves=%d rows=%d, want 7/21", len(w.nicheSaves), res.CategoryNicheRows)
	}
	if res.CategoryDailyRows != 28 || len(src.dailyCalls) != 7 {
		t.Errorf("daily: rows=%d calls=%d, want 28/7", res.CategoryDailyRows, len(src.dailyCalls))
	}
	if res.CategorySellerRows != 21 || len(src.sellerCalls) != 7 {
		t.Errorf("sellers: rows=%d calls=%d, want 21/7", res.CategorySellerRows, len(src.sellerCalls))
	}
	assertSamePaths(t, src.dailyCalls, wantBridgePaths)
	assertSamePaths(t, src.sellerCalls, wantBridgePaths)
}

// TestCategoryPhase_DedupCounted — дубль niche_id в ответе моста: honest FAIL
// (Errors++), но уникальные строки сохраняются (first-wins).
func TestCategoryPhase_DedupCounted(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource(), nicheDup: true}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors == 0 {
		t.Fatal("дубли niche_id должны давать ошибку")
	}
	found := false
	for _, m := range res.ErrMessages {
		if strings.Contains(m, "дубликатов niche_id") {
			found = true
		}
	}
	if !found {
		t.Errorf("нет сообщения о дублях: %v", res.ErrMessages)
	}
	// 4 пути × 3 уникальных (дубль отброшен) — мост не потерял строки.
	if res.CategoryNicheRows != 12 || w.nicheRows != 12 {
		t.Errorf("мост: rows=%d saved=%d, want 12/12", res.CategoryNicheRows, w.nicheRows)
	}
}

// TestCategoryPhase_ShrinkGuard — сокращение справочника >50% против прошлого
// среза: ошибка, справочник НЕ перезаписывается (старый остаётся), exit 1.
func TestCategoryPhase_ShrinkGuard(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource()}
	w := &categoryCapture{prevCategories: 1000}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.CategoryRows != 0 || w.categoryRows != 0 {
		t.Errorf("справочник записан при shrink-гарде: rows=%d saved=%d", res.CategoryRows, w.categoryRows)
	}
	if res.Errors == 0 {
		t.Fatal("shrink-гард должен давать ошибку")
	}
	if !strings.Contains(strings.Join(res.ErrMessages, "; "), "сокращение >50%") {
		t.Errorf("нет сообщения shrink-гарда: %v", res.ErrMessages)
	}
}

// TestCategoryPhase_TTL — свежий по TTL справочник не перекачивается (словарь
// из БД), --refresh-categories перекачивает принудительно.
func TestCategoryPhase_TTL(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource()}
	w := &categoryCapture{freshCategories: true, dictPaths: append([]string(nil), wantBridgePaths...)}
	w.dictPaths = append(w.dictPaths, "Одежда/Брюки")
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530, 7545}, CategoriesTTLDays: 7,
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !res.CategoriesFresh || res.CategoryRows != 0 || src.listCalls != 0 {
		t.Errorf("TTL-пропуск: fresh=%v rows=%d listCalls=%d", res.CategoriesFresh, res.CategoryRows, src.listCalls)
	}
	if len(src.nicheCalls) != 7 {
		t.Errorf("словарь из БД не применился: мост путей=%d, want 7", len(src.nicheCalls))
	}

	src2 := &categorySource{MockSource: NewMockSource()}
	w2 := &categoryCapture{freshCategories: true}
	dl2 := newCategoryDownloader(t, src2, w2, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530},
		CategoriesTTLDays: 7, RefreshCategories: true,
	})
	res2, err := dl2.Run(context.Background())
	if err != nil {
		t.Fatalf("run refresh: %v", err)
	}
	if res2.CategoriesFresh || res2.CategoryRows != 8 || src2.listCalls != 1 {
		t.Errorf("refresh: fresh=%v rows=%d listCalls=%d, want false/8/1",
			res2.CategoriesFresh, res2.CategoryRows, src2.listCalls)
	}
}

// TestCategoryPhase_EmptyFocus — ни фокуса ниш, ни allowlist: мост и C3
// пропущены (0 запросов), прогон без ошибок.
func TestCategoryPhase_EmptyFocus(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource()}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{WindowDays: 28, TopItems: 10})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(src.nicheCalls) != 0 || len(src.dailyCalls) != 0 || len(src.sellerCalls) != 0 {
		t.Errorf("пустой фокус: niches=%v daily=%v sellers=%v", src.nicheCalls, src.dailyCalls, src.sellerCalls)
	}
	if res.Errors != 0 || res.CategoryRows != 8 {
		t.Errorf("errors=%d categoryRows=%d, want 0/8 (справочник качается всегда)",
			res.Errors, res.CategoryRows)
	}
}

// TestCategoryPhase_AllowlistAndCap — фокус = топ max_categories по Σrevenue
// моста, allowlist добавляется В КОНЕЦ с Weight=0; allowlist входит в область
// моста (иначе нет знаменателя доли).
func TestCategoryPhase_AllowlistAndCap(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource()}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530, 7545},
		MaxCategories: 1, CategoryAllowlist: []string{"Одежда/Брюки"},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("errors=%d: %v", res.Errors, res.ErrMessages)
	}
	// Область моста: 7 предков + allowlist-путь.
	if len(src.nicheCalls) != 8 {
		t.Fatalf("мост путей=%d, want 8 (7 предков + allowlist)", len(src.nicheCalls))
	}
	if !containsString(src.nicheCalls, "Одежда/Брюки") {
		t.Errorf("allowlist-путь не попал в мост: %v", src.nicheCalls)
	}
	// Фокус: 1 топ (все веса равны → tie по path → «Одежда») + allowlist в конце.
	if len(src.dailyCalls) != 2 || len(src.sellerCalls) != 2 {
		t.Fatalf("фокус: daily=%v sellers=%v, want 2/2", src.dailyCalls, src.sellerCalls)
	}
	if src.dailyCalls[0] != "Одежда" || src.dailyCalls[1] != "Одежда/Брюки" {
		t.Errorf("фокус C3 = %v, want [Одежда Одежда/Брюки]", src.dailyCalls)
	}
	if res.CategoryDailyRows != 8 || res.CategorySellerRows != 6 {
		t.Errorf("строки: daily=%d sellers=%d, want 8/6", res.CategoryDailyRows, res.CategorySellerRows)
	}
}

// TestCategoryPhase_LimitCategories — смоук-кап обрезает и область моста, и
// фокус до первых N путей.
func TestCategoryPhase_LimitCategories(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource()}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530, 7545},
		LimitCategories: 2,
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(src.nicheCalls) != 2 || len(src.dailyCalls) != 2 || len(src.sellerCalls) != 2 {
		t.Errorf("смоук: niches=%v daily=%v sellers=%v", src.nicheCalls, src.dailyCalls, src.sellerCalls)
	}
	if res.Errors != 0 {
		t.Errorf("errors=%d: %v", res.Errors, res.ErrMessages)
	}
}

// TestCategoryPhase_Skips — niches_only (прод-дефолт): 4 категорийные фазы
// скипнуты, ни одного категорийного HTTP-запроса и ни одной записи.
func TestCategoryPhase_Skips(t *testing.T) {
	ps, err := ResolvePhases("niches_only", "", map[string][]string{
		"niches_only": {"categories_list", "niche_categories", "category_daily",
			"category_sellers", "keyword_frequency", "item_keywords"},
	})
	if err != nil {
		t.Fatalf("phases: %v", err)
	}
	src := &categorySource{MockSource: NewMockSource()}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530}, Phases: ps,
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if src.listCalls != 0 || len(src.nicheCalls) != 0 || len(src.dailyCalls) != 0 || len(src.sellerCalls) != 0 {
		t.Errorf("скипнутые фазы сделали запросы: list=%d niches=%v daily=%v sellers=%v",
			src.listCalls, src.nicheCalls, src.dailyCalls, src.sellerCalls)
	}
	if res.CategoryRows != 0 || res.CategoryNicheRows != 0 || res.CategoryDailyRows != 0 || res.CategorySellerRows != 0 {
		t.Errorf("скипнутые фазы дали строки: %+v", res)
	}
	if res.Errors != 0 {
		t.Errorf("errors=%d: %v", res.Errors, res.ErrMessages)
	}
}

// TestCategoryPhase_BridgeErrorsHonest — ошибки моста по всем путям: Errors++,
// срезы не пишутся; C3 без моста падает на LoadFocusCategories (пусто) — daily
// и sellers не качаются.
func TestCategoryPhase_BridgeErrorsHonest(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource(), nicheErr: true}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530, 7545},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("ошибки моста не должны валить прогон: %v", err)
	}
	if res.Errors != 7 {
		t.Errorf("errors=%d, want 7 (по пути области): %v", res.Errors, res.ErrMessages)
	}
	if res.CategoryNicheRows != 0 || len(w.nicheSaves) != 0 {
		t.Errorf("ошибочный мост записал срезы: rows=%d saves=%v", res.CategoryNicheRows, w.nicheSaves)
	}
	if len(src.dailyCalls) != 0 || len(src.sellerCalls) != 0 {
		t.Errorf("C3 без моста и фокуса качал: daily=%v sellers=%v", src.dailyCalls, src.sellerCalls)
	}
}

// TestCategoryPhase_DailyErrorsSkipCategory — ошибка by_date категории:
// Errors++, остальные ручки ЭТОЙ категории не качаются (план §1.5: «ошибка
// категории → Errors++, continue»); следующая категория обрабатывается.
func TestCategoryPhase_DailyErrorsSkipCategory(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource(), dailyErr: true}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors == 0 || !strings.Contains(strings.Join(res.ErrMessages, "; "), "by_date") {
		t.Errorf("errors=%d msgs=%v, want ошибки by_date", res.Errors, res.ErrMessages)
	}
	if res.CategoryDailyRows != 0 {
		t.Errorf("daily=%d, want 0", res.CategoryDailyRows)
	}
	if res.CategorySellerRows != 0 || len(src.sellerCalls) != 0 {
		t.Errorf("sellers той же категории качались после ошибки daily: rows=%d calls=%d",
			res.CategorySellerRows, len(src.sellerCalls))
	}
	// Ниша 7530: предки = 4 пути — по ошибке на каждый.
	if res.Errors != 4 {
		t.Errorf("errors=%d, want 4 (по пути области)", res.Errors)
	}
}

// TestCategoryPhase_EmptyBridgeSlice — пустой ответ моста: Errors++, срез не
// заменяется (writer не вызывается).
func TestCategoryPhase_EmptyBridgeSlice(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource(), emptyNiches: true}
	w := &categoryCapture{}
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530},
	})
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Errors == 0 || !strings.Contains(strings.Join(res.ErrMessages, "; "), "пустой ответ") {
		t.Errorf("errors=%d msgs=%v, want «пустой ответ»", res.Errors, res.ErrMessages)
	}
	if len(w.nicheSaves) != 0 {
		t.Errorf("пустой ответ вызвал SaveCategoryNiches: %v", w.nicheSaves)
	}
}

// TestCategoryPhase_JournalCounters — счётчики O4 доходят до журнала прогона.
func TestCategoryPhase_JournalCounters(t *testing.T) {
	src := &categorySource{MockSource: NewMockSource()}
	w := &runCapture{}
	// runCapture встраивает DiscardWriter — категорийные записи считаются там.
	dl := newCategoryDownloader(t, src, w, DownloadOptions{
		WindowDays: 28, TopItems: 10, NicheAllowlist: []int64{7530, 7545},
	})
	if _, err := dl.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if w.lastRun == nil {
		t.Fatal("журнал не записан")
	}
	if w.lastRun.CategoryRows != 8 || w.lastRun.CategoryNicheRows != 21 ||
		w.lastRun.CategoryDailyRows != 28 || w.lastRun.CategorySellerRows != 21 {
		t.Errorf("счётчики журнала: %+v", w.lastRun)
	}
}

// TestAppendCategoryAllowlist — дедуп внутри allow-list'а и против топа, пути
// нормализуются, пустые игнорируются.
func TestAppendCategoryAllowlist(t *testing.T) {
	focus := []CategoryFocus{{Path: "Одежда", Weight: 100}}
	got, added := appendCategoryAllowlist(focus, []string{"Одежда", " Одежда / Брюки ", "", "Одежда/Брюки"})
	if added != 1 || len(got) != 2 {
		t.Fatalf("added=%d focus=%v, want 1/2", added, got)
	}
	if got[1].Path != "Одежда/Брюки" || !got[1].FromAllowlist || got[1].Weight != 0 {
		t.Errorf("allowlist-категория: %+v", got[1])
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// scopeWriter — Writer, повторяющий контракт области замены репозитория:
// SaveCategoryNiches отвергает строки вне (categoryPath, snapshotDate).
// DiscardWriter/categoryCapture такой рассинхрон Source→Writer НЕ видят,
// поэтому это единственный тест, который ловит забытые служебные поля Source.
type scopeWriter struct {
	DiscardWriter
	nicheCalls int
	nicheRows  int
}

var _ Writer = (*scopeWriter)(nil)

func (w *scopeWriter) SaveCategoryNiches(_ context.Context, categoryPath, snapshotDate string, rows []CategoryNicheRow) (int, error) {
	for _, row := range rows {
		if row.CategoryPath != categoryPath || row.SnapshotDate != snapshotDate {
			return 0, fmt.Errorf("строка (%q, %q) вне области замены (%q, %q)",
				row.CategoryPath, row.SnapshotDate, categoryPath, snapshotDate)
		}
		if row.PeriodStart == "" || row.PeriodEnd == "" {
			return 0, fmt.Errorf("строка моста без окна периода (%q..%q)", row.PeriodStart, row.PeriodEnd)
		}
	}
	w.nicheCalls++
	w.nicheRows += len(rows)
	return len(rows), nil
}

// TestCategoryPhase_HTTPSourceMatchesWriterScope — реальный RESTSource →
// Downloader → Writer с валидацией области замены: Source обязан заполнить
// CategoryPath/SnapshotDate/PeriodStart/PeriodEnd каждой строки моста. Регресс:
// без SnapshotDate=d2 репозиторий отвергает всю пачку (mpstats_ozon_repo.go
// SaveCategoryNiches), и мост на живом прогоне не пишется.
func TestCategoryPhase_HTTPSourceMatchesWriterScope(t *testing.T) {
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/niche/list":
			_, _ = w.Write([]byte(`{"startRow":0,"endRow":1,"total":1,"data":[{"id":7530,"category":"Одежда"}]}`))
		case "/niche/7530":
			_, _ = w.Write([]byte(`{"id":7530,"name":"Куртки","wb_subjects":[]}`))
		case "/category/list":
			_, _ = w.Write([]byte(`[{"name":"Одежда","revenue":1000000}]`))
		case "/category/niches":
			_, _ = w.Write([]byte(`[{"id":7530,"name":"Куртки","revenue":600000,"revenue_percent":99.9}]`))
		default:
			t.Errorf("неожиданный путь %s (фазы bridge_only)", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	ps, err := ResolvePhases("bridge_only", "", map[string][]string{
		"bridge_only": {"niches_by_date", "niche_items", "niche_sellers", "niche_keywords",
			"category_daily", "category_sellers", "keyword_frequency", "item_keywords"},
	})
	if err != nil {
		t.Fatalf("phases: %v", err)
	}
	w := &scopeWriter{}
	dl, err := NewDownloader(src, w, DownloadOptions{
		Date: "2026-12-08", WindowDays: 28, TopItems: 10,
		NicheAllowlist: []int64{7530}, Phases: ps,
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	res, err := dl.Run(context.Background())
	if err != nil {
		t.Fatalf("run (контракт Source→Writer области моста нарушен): %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("errors=%d: %v", res.Errors, res.ErrMessages)
	}
	if res.CategoryRows != 1 || w.nicheCalls != 1 || w.nicheRows != 1 || res.CategoryNicheRows != 1 {
		t.Errorf("справочник/мост: cat=%d calls=%d rows=%d res=%d, want 1/1/1/1",
			res.CategoryRows, w.nicheCalls, w.nicheRows, res.CategoryNicheRows)
	}
}

// TestBridgeArea_CaseInsensitiveDict — словарь сравнивается без регистра, а в
// запрос уходит КАНОНИЧЕСКОЕ (справочное) написание: дрейф регистра между
// /niche/list и /category/list не должен молча выбрасывать предков из области
// моста (иначе у категории нет знаменателя доли), а путь allow-list'а
// нормализуется до справочного.
func TestBridgeArea_CaseInsensitiveDict(t *testing.T) {
	d := &Downloader{opts: DownloadOptions{
		NicheAllowlist:    []int64{7530},
		CategoryAllowlist: []string{"одежда / БРЮКИ"},
	}}
	state := &categoryState{
		nichePaths: map[int64]string{7530: "ОДЕЖДА/ЖЕНСКАЯ ОДЕЖДА/Куртки"},
		dict: map[string]string{
			categoryDictKey("Одежда"):                "Одежда",
			categoryDictKey("Одежда/Женская одежда"): "Одежда/Женская одежда",
			categoryDictKey("Одежда/Брюки"):          "Одежда/Брюки",
		},
	}
	area, err := d.bridgeArea(context.Background(), state, &DownloadResult{})
	if err != nil {
		t.Fatalf("bridgeArea: %v", err)
	}
	want := []string{
		"Одежда",
		"Одежда/Женская одежда",
		"ОДЕЖДА/ЖЕНСКАЯ ОДЕЖДА/Куртки", // листа нет в словаре — путь ниши как есть
		"Одежда/Брюки",                 // allow-list приведён к справочному написанию
	}
	assertSamePaths(t, area, want)
}
