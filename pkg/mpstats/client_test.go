package mpstats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingHandler — тестовый сервер: последовательно выдаёт заготовленные
// ответы; каждый запрос инкрементирует счётчик.
type countingHandler struct {
	calls atomic.Int64
	resps []testResp
}
type testResp struct {
	code       int
	body       string
	retryAfter string // заголовок Retry-After (секунды)
}

func (h *countingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := int(h.calls.Add(1)) - 1
	if n >= len(h.resps) {
		n = len(h.resps) - 1
	}
	resp := h.resps[n]
	if resp.retryAfter != "" {
		w.Header().Set("Retry-After", resp.retryAfter)
	}
	w.WriteHeader(resp.code)
	io.WriteString(w, resp.body)
}

func testClient(srvURL string, mutate func(*ClientOptions)) *Client {
	opts := ClientOptions{
		Token:      "test-token",
		BaseURL:    srvURL,
		Timeout:    5 * time.Second,
		Attempts:   10,
		Epsilon:    1 * time.Millisecond,
		RatePerMin: 60000, // без искусственных пауз
		QuotaAbort: 30 * time.Minute,
	}
	if mutate != nil {
		mutate(&opts)
	}
	return NewClient(opts)
}

func TestClientRetryOn429ThenSuccess(t *testing.T) {
	h := &countingHandler{resps: []testResp{
		{code: 429, retryAfter: "0"},
		{code: 429, retryAfter: "0"},
		{code: 200, body: `{"total":1,"data":[]}`},
	}}
	srv := httptest.NewServer(h)
	defer srv.Close()

	c := testClient(srv.URL, nil)
	var out map[string]any
	if err := c.postJSON(context.Background(), "/subject/list", url.Values{"fbs": {"1"}}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if h.calls.Load() != 3 {
		t.Errorf("calls = %d, want 3", h.calls.Load())
	}
	if out["total"] != float64(1) {
		t.Errorf("тело не разобрано: %v", out)
	}
}

func TestClientQuotaExhaustedOnLongRetryAfter(t *testing.T) {
	h := &countingHandler{resps: []testResp{
		{code: 429, retryAfter: "7200"}, // 2 часа — дневная квота
	}}
	srv := httptest.NewServer(h)
	defer srv.Close()

	c := testClient(srv.URL, nil)
	err := c.postJSON(context.Background(), "/subject/list", nil, nil, nil)
	if !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("хотели ErrQuotaExhausted, got %v", err)
	}
	if h.calls.Load() != 1 {
		t.Errorf("ретраи не должны жечься: calls = %d", h.calls.Load())
	}
}

func TestClientFatalOn4xx(t *testing.T) {
	h := &countingHandler{resps: []testResp{
		{code: 401, body: `{"message":"bad token"}`},
	}}
	srv := httptest.NewServer(h)
	defer srv.Close()

	c := testClient(srv.URL, nil)
	err := c.postJSON(context.Background(), "/subject/list", nil, nil, nil)
	if err == nil || errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("401 должен быть фатальным, got %v", err)
	}
	if h.calls.Load() != 1 {
		t.Errorf("401 не ретраится: calls = %d", h.calls.Load())
	}
}

func TestClientRetryOn5xx(t *testing.T) {
	h := &countingHandler{resps: []testResp{
		{code: 500, body: "boom"},
		{code: 502, body: "bad gateway"},
		{code: 200, body: `[{"period":"2026-12-01","sales":5}]`},
	}}
	srv := httptest.NewServer(h)
	defer srv.Close()

	c := testClient(srv.URL, nil)
	var rows []DailyRow
	if err := c.postJSON(context.Background(), "/subject/by_date", url.Values{"path": {"1"}}, nil, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].PeriodDate != "2026-12-01" {
		t.Errorf("rows: %+v", rows)
	}
	if h.calls.Load() != 3 {
		t.Errorf("calls = %d, want 3", h.calls.Load())
	}
}

func TestClientPacing(t *testing.T) {
	h := &countingHandler{resps: []testResp{{code: 200, body: `{}`}}}
	srv := httptest.NewServer(h)
	defer srv.Close()

	// 30/мин → интервал 2с: три запроса должны занять ≥ 4с. Чтобы не тянуть
	// тест, ускоряем часы: RatePerMin=600 → интервал 100мс, три запроса ≥ 200мс.
	c := testClient(srv.URL, func(o *ClientOptions) { o.RatePerMin = 600 })
	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := c.postJSON(context.Background(), "/x", nil, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Errorf("пейсинг не работает: 3 запроса за %v", d)
	}
}

func TestClientBodyQuerySplit(t *testing.T) {
	var gotQuery url.Values
	var gotBody map[string]any
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		gotAuth = r.Header.Get("X-Mpstats-TOKEN")
		b, _ := io.ReadAll(r.Body)
		if len(b) > 0 {
			json.Unmarshal(b, &gotBody)
		}
		io.WriteString(w, `{"total":0,"data":[]}`)
	}))
	defer srv.Close()

	c := testClient(srv.URL, nil)
	src := NewRESTSource(c)
	if _, err := src.SubjectItems(context.Background(), 42, "2026-11-07", "2026-12-04", 500); err != nil {
		t.Fatal(err)
	}
	if gotQuery.Get("path") != "42" || gotQuery.Get("d1") != "2026-11-07" ||
		gotQuery.Get("d2") != "2026-12-04" || gotQuery.Get("fbs") != "1" {
		t.Errorf("query-параметры: %v", gotQuery)
	}
	if gotBody["startRow"] != float64(0) || gotBody["endRow"] != float64(500) {
		t.Errorf("AG-Grid body: %v", gotBody)
	}
	sm, _ := gotBody["sortModel"].([]any)
	if len(sm) != 1 {
		t.Fatalf("sortModel: %v", gotBody["sortModel"])
	}
	first := sm[0].(map[string]any)
	if first["colId"] != "revenue" || first["sort"] != "desc" {
		t.Errorf("sortModel[0]: %v", first)
	}
	if gotAuth != "test-token" {
		t.Errorf("заголовок токена не установлен")
	}
}

// TestRESTSourceCategoryEndpoints — параметры категорийных ручек фазы C:
// кириллица/слэши пути через url.Values (percent-encoding, сервер видит
// исходный путь), include_promo=0 у /category/list, path=id предмета у
// /subject/categories, gridBody у /category/sellers.
func TestRESTSourceCategoryEndpoints(t *testing.T) {
	const catPath = "Женщинам/Брюки/Брюки 0+ (до 13 кг)"
	type captured struct {
		endpoint string
		query    url.Values
		rawQuery string
		body     map[string]any
		hasBody  bool
	}
	var got []captured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := captured{endpoint: r.URL.Path, query: r.URL.Query(), rawQuery: r.URL.RawQuery}
		b, _ := io.ReadAll(r.Body)
		if len(b) > 0 {
			c.hasBody = true
			json.Unmarshal(b, &c.body)
		}
		got = append(got, c)
		if r.URL.Path == "/category/sellers" {
			io.WriteString(w, `{"startRow":0,"endRow":0,"total":0,"data":[]}`) // AG-Grid конверт
		} else {
			io.WriteString(w, `[]`) // плоский массив для list/subject/categories/by_date
		}
	}))
	defer srv.Close()

	src := NewRESTSource(testClient(srv.URL, nil))
	ctx := context.Background()
	if _, err := src.CategoryList(ctx, "2026-12-04"); err != nil {
		t.Fatal(err)
	}
	if _, err := src.SubjectCategories(ctx, 42, "2026-11-07", "2026-12-04"); err != nil {
		t.Fatal(err)
	}
	if _, err := src.CategoryByDate(ctx, catPath, "2026-11-07", "2026-12-04"); err != nil {
		t.Fatal(err)
	}
	if _, err := src.CategorySellers(ctx, catPath, "2026-11-07", "2026-12-04"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("запросов %d, want 4", len(got))
	}

	// /category/list: fbs=1, include_promo=0; body присутствует (план: body {}).
	list := got[0]
	if list.endpoint != "/category/list" {
		t.Errorf("endpoint = %s", list.endpoint)
	}
	if list.query.Get("fbs") != "1" || list.query.Get("include_promo") != "0" {
		t.Errorf("category/list query: %v", list.query)
	}
	if !list.hasBody {
		t.Error("category/list должен идти с body (план: body {})")
	}

	// /subject/categories: path = ЦЕЛОЧИСЛЕННЫЙ id предмета, не имя.
	bridge := got[1]
	if bridge.endpoint != "/subject/categories" || bridge.query.Get("path") != "42" {
		t.Errorf("subject/categories: endpoint=%s path=%q", bridge.endpoint, bridge.query.Get("path"))
	}
	if bridge.query.Get("d1") != "2026-11-07" || bridge.query.Get("d2") != "2026-12-04" || bridge.query.Get("fbs") != "1" {
		t.Errorf("subject/categories query: %v", bridge.query)
	}

	// /category/by_date: кириллица и слэши пути корректно кодируются и
	// декодируются сервером (url.Values.Encode → %2F + percent-encoding),
	// groupBy=day, nil-body.
	byDate := got[2]
	if byDate.endpoint != "/category/by_date" {
		t.Errorf("endpoint = %s", byDate.endpoint)
	}
	if got := byDate.query.Get("path"); got != catPath {
		t.Errorf("path round-trip: %q, want %q", got, catPath)
	}
	if byDate.query.Get("groupBy") != "day" {
		t.Errorf("groupBy = %q, want day", byDate.query.Get("groupBy"))
	}
	if !strings.Contains(byDate.rawQuery, "%2F") || !strings.Contains(byDate.rawQuery, "%D0") {
		t.Errorf("слэши/кириллица не закодированы: %s", byDate.rawQuery)
	}
	if byDate.hasBody {
		t.Error("category/by_date должен идти с nil-body (клон SubjectByDate)")
	}

	// /category/sellers: путь тоже кодируется; gridBody 0..PageSizeMax c
	// sortModel revenue desc (клон SubjectSellers).
	sellers := got[3]
	if sellers.endpoint != "/category/sellers" {
		t.Errorf("endpoint = %s", sellers.endpoint)
	}
	if sellers.query.Get("path") != catPath {
		t.Errorf("sellers path round-trip: %q", sellers.query.Get("path"))
	}
	if sellers.body["startRow"] != float64(0) || sellers.body["endRow"] != float64(PageSizeMax) {
		t.Errorf("gridBody: %v", sellers.body)
	}
	sm, _ := sellers.body["sortModel"].([]any)
	if len(sm) != 1 || sm[0].(map[string]any)["colId"] != "revenue" || sm[0].(map[string]any)["sort"] != "desc" {
		t.Errorf("sortModel: %v", sellers.body["sortModel"])
	}
}

// TestRESTSourceCategoryListFillSnapshot — CategoryList проставляет
// SnapshotDate=d2 и Source заполняет служебные поля строк.
func TestRESTSourceCategoryListFillSnapshot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"name":"Женщинам/Джинсы","revenue":230820027905,"revenue_previous":277532812575,"sales":116867424,"sales_previous":166202441,"items":4475491,"items_previous":4983124,"items_with_sales":1981861,"brands":127813,"sellers":117876}]`)
	}))
	defer srv.Close()

	src := NewRESTSource(testClient(srv.URL, nil))
	rows, err := src.CategoryList(context.Background(), "2026-12-04")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.Path != "Женщинам/Джинсы" || r.SnapshotDate != "2026-12-04" {
		t.Errorf("path=%q snapshot=%s", r.Path, r.SnapshotDate)
	}
	if r.Revenue.Float() != 230820027905 || r.RevenuePrevious.Float() != 277532812575 || r.ItemsWithSales.Int64() != 1981861 {
		t.Errorf("поля справочника: %+v", r)
	}
	if len(r.Raw) == 0 {
		t.Error("Raw пуст")
	}
}

func TestClientListSubjectsPaginationViaSource(t *testing.T) {
	// Справочник из 3 предметов, страница по 2 — проверяем обход до total.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			StartRow int `json:"startRow"`
			EndRow   int `json:"endRow"`
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		all := []string{
			`{"id":1,"name":"A / Один"}`, `{"id":2,"name":"B / Два"}`, `{"id":3,"name":"C / Три"}`,
		}
		end := body.EndRow
		if end > len(all) {
			end = len(all)
		}
		page := all[body.StartRow:end]
		data := "[" + strings.Join(page, ",") + "]"
		io.WriteString(w, fmt.Sprintf(`{"startRow":%d,"endRow":%d,"total":3,"data":%s}`,
			body.StartRow, end, data))
	}))
	defer srv.Close()

	src := NewRESTSource(testClient(srv.URL, nil))
	var got []SubjectRow
	for start := 0; ; start += 2 {
		p, err := src.ListSubjectsPage(context.Background(), start, start+2)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, p.Rows...)
		if len(got) >= p.Total || len(p.Rows) == 0 {
			break
		}
	}
	if len(got) != 3 || got[2].ID != 3 {
		t.Errorf("пагинация: %+v", got)
	}
	if MatchKey(got[0].Name) != "ОДИН" {
		t.Errorf("basename: %q", got[0].Name)
	}
}
