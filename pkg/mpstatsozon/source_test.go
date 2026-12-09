package mpstatsozon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/mpstats"
)

// newTestSource поднимает httptest-сервер и клиент на его базе.
func newTestSource(t *testing.T, handler http.HandlerFunc) *RESTSource {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := mpstats.NewClient(mpstats.ClientOptions{
		Token:      "test-token",
		BaseURL:    srv.URL,
		Timeout:    5 * time.Second,
		RatePerMin: 60000, // без реальных пауз в тестах
	})
	return NewRESTSource(c)
}

func TestListNichesPage_DecodeAndRaw(t *testing.T) {
	var gotPath, gotToken string
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotToken = r.URL.Path, r.Header.Get("X-Mpstats-TOKEN")
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if strings.Contains(r.URL.RawQuery, "fbs=") {
			t.Errorf("fbs НЕ должен передаваться на Ozon, query=%s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"startRow":0,"endRow":1,"total":1,"data":[
		  {"id":7530,"category":"Одежда/Куртки","items":1679865,"sales":1895843,
		   "revenue":11174939878,"avg_price_final":4710.97,"turnover_in_days":22.72,
		   "seasonality_level":3,"favorite":false}]}`))
	})
	page, err := src.ListNichesPage(context.Background(), "2026-12-08", 0, 500)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotPath != "/niche/list" {
		t.Errorf("path = %q", gotPath)
	}
	if gotToken != "test-token" {
		t.Errorf("token header = %q", gotToken)
	}
	if page.Total != 1 || len(page.Rows) != 1 {
		t.Fatalf("total=%d rows=%d", page.Total, len(page.Rows))
	}
	r := page.Rows[0]
	if r.ID != 7530 || r.Revenue.Int64() != 11174939878 || r.AvgPriceFinal.Float() != 4710.97 {
		t.Errorf("row decode: %+v", r)
	}
	if len(r.Raw) == 0 || !strings.Contains(string(r.Raw), "7530") {
		t.Errorf("Raw должен содержать исходный JSON: %q", r.Raw)
	}
}

func TestNicheInfo_BridgeSubjects(t *testing.T) {
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/niche/7530" || r.Method != http.MethodGet {
			t.Errorf("path=%s method=%s", r.URL.Path, r.Method)
		}
		_, _ = w.Write([]byte(`{"id":7530,"name":"Куртки ж","wb_subjects":[
		  {"subject_id":168,"subject_group":"Одежда","subject_name":"Куртки и пуховики женские"},
		  {"subject_id":174,"subject_group":"Одежда","subject_name":"Пуховики"}]}`))
	})
	info, err := src.NicheInfo(context.Background(), 7530)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if info.ID != 7530 || len(info.WBSubjects) != 2 {
		t.Fatalf("info: %+v", info)
	}
	if info.WBSubjects[0].SubjectID != 168 || info.WBSubjects[1].SubjectID != 174 {
		t.Errorf("мост: %+v", info.WBSubjects)
	}
}

func TestNicheByDate_DecodeRaw(t *testing.T) {
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/niche/by_date" {
			t.Errorf("path=%s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("path") != "7530" || q.Get("groupBy") != "week" {
			t.Errorf("query: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`[{"period":"2026-12-07","sales":29832,"revenue":206747485,
		  "items":1385765,"rating":4.67,"balance":166526401}]`))
	})
	rows, err := src.NicheByDate(context.Background(), 7530, "2026-11-11", "2026-12-08", "week")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows=%d", len(rows))
	}
	r := rows[0]
	if r.NicheID != 7530 || r.PeriodDate != "2026-12-07" || r.Sales.Int64() != 29832 {
		t.Errorf("row: %+v", r)
	}
	if len(r.Raw) == 0 {
		t.Error("Raw пуст")
	}
}

// TestNicheByDate_GroupByFromParam — groupBy конфига доходит до API
// (раньше был захардкожен week); пусто → week.
func TestNicheByDate_GroupByFromParam(t *testing.T) {
	var gotGroup string
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		gotGroup = r.URL.Query().Get("groupBy")
		_, _ = w.Write([]byte(`[]`))
	})
	if _, err := src.NicheByDate(context.Background(), 7530, "2026-11-11", "2026-12-08", "day"); err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotGroup != "day" {
		t.Errorf("groupBy = %q, want day", gotGroup)
	}
	if _, err := src.NicheByDate(context.Background(), 7530, "2026-11-11", "2026-12-08", ""); err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotGroup != "week" {
		t.Errorf("groupBy пустой = %q, want week", gotGroup)
	}
}

func TestNicheItems_DecodeRawAndNicheID(t *testing.T) {
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/niche/items" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"startRow":0,"endRow":1,"total":1663663,"data":[
		  {"id":5421314738,"name":"Куртка","seller":"Dongyuan06","seller_id":3706789,
		   "niche_id":7530,"final_price":3832,"sales":2516,"revenue":9339441,
		   "rating":4.9,"graph":[[1,2],[3,4]]}]}`))
	})
	page, err := src.NicheItems(context.Background(), 7530, "2026-11-11", "2026-12-08", 0, 500)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if page.Total != 1663663 || len(page.Rows) != 1 {
		t.Fatalf("total=%d rows=%d", page.Total, len(page.Rows))
	}
	r := page.Rows[0]
	if r.NMID != 5421314738 || r.NicheID != 7530 || r.Revenue.Int64() != 9339441 {
		t.Errorf("row: %+v", r)
	}
	if len(r.Raw) == 0 || !strings.Contains(string(r.Raw), "graph") {
		t.Errorf("Raw должен сохранять графы: %q", r.Raw)
	}
	_ = context.Background()
}
