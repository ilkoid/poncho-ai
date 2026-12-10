package mpstatsozon

import (
	"context"
	"encoding/json"
	"io"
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

// TestNicheSellers_DecodeAndRaw — контракт запроса (POST, path/d1/d2, без
// fbs/currency/filters, body gridBody revenue desc) и декодер живой формы:
// лидер + строка seller_id=0 («Озон»); summary в строки не протекает.
func TestNicheSellers_DecodeAndRaw(t *testing.T) {
	var gotPath, gotCT string
	var gotBody gridBody
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotCT = r.URL.Path, r.Header.Get("Content-Type")
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		q := r.URL.Query()
		if q.Get("path") != "7530" || q.Get("d1") != "2026-11-11" || q.Get("d2") != "2026-12-08" {
			t.Errorf("query: %s", r.URL.RawQuery)
		}
		for _, forbidden := range []string{"fbs", "currency", "currency_rate", "filters"} {
			if q.Has(forbidden) {
				t.Errorf("%s НЕ должен передаваться на Ozon, query=%s", forbidden, r.URL.RawQuery)
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("body decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "data":[
		    {"position":1,"id":514254,"name":"ТОРГЛАЙН","ogrn":"1161690173534",
		     "items":1523,"items_with_sells":1390,"items_with_sells_percent":91.33,
		     "brands":3,"brands_with_sells":2,"brands_with_sells_percent":66.67,
		     "sales":45069,"sales_estimated":9000,"revenue":553853015,"revenue_estimated":100000000,
		     "sales_per_items_average":29.59,"sales_per_items_with_sells_average":32.42,
		     "revenue_per_items_average":363617.5,"revenue_per_items_with_sells_average":398455.4,
		     "balance":10000,"balance_price":38320000,"avg_price":12292.6,"rating":4.9,"comments":674.6,
		     "graph":[[1,2]],"graph_sales_estimated":[[3,4]],
		     "graph_revenue":[[5,6]],"graph_revenue_estimated":[[7,8]]},
		    {"position":17,"id":0,"name":"Озон","ogrn":"","items":4998,"sales":9285,"revenue":105969244}
		  ],
		  "summary":{"graph":[[1,2]],"graph_sales_estimated":[[3,4]],
		             "graph_revenue":[[5,6]],"graph_revenue_estimated":[[7,8]]}}`))
	})
	rows, err := src.NicheSellers(context.Background(), 7530, "2026-11-11", "2026-12-08")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotPath != "/niche/sellers" {
		t.Errorf("path = %q", gotPath)
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q, want application/json (без body WAF ответил 403)", gotCT)
	}
	if gotBody.StartRow != 0 || gotBody.EndRow != 500 {
		t.Errorf("окно AG-Grid = %d..%d, want 0..500", gotBody.StartRow, gotBody.EndRow)
	}
	if len(gotBody.SortModel) != 1 || gotBody.SortModel[0].ColID != "revenue" || gotBody.SortModel[0].Sort != "desc" {
		t.Errorf("sortModel = %+v", gotBody.SortModel)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (summary не должен протекать в строки)", len(rows))
	}

	lead := rows[0]
	if lead.Position.Int64() != 1 || lead.SellerID != 514254 || lead.Name != "ТОРГЛАЙН" ||
		lead.OGRN != "1161690173534" {
		t.Errorf("лидер: %+v", lead)
	}
	if lead.Items.Int64() != 1523 || lead.ItemsWithSellsPercent.Float() != 91.33 ||
		lead.Sales.Int64() != 45069 || lead.Revenue.Int64() != 553853015 ||
		lead.Rating.Float() != 4.9 || lead.Comments.Float() != 674.6 {
		t.Errorf("метрики лидера: %+v", lead)
	}
	if lead.NicheID != 7530 || lead.SnapshotDate != "2026-12-08" {
		t.Errorf("служебные поля: niche=%d snapshot=%q", lead.NicheID, lead.SnapshotDate)
	}
	if len(lead.Raw) == 0 || !strings.Contains(string(lead.Raw), "graph_sales_estimated") ||
		!strings.Contains(string(lead.Raw), "graph_revenue_estimated") {
		t.Errorf("Raw должен сохранять 4 графика: %q", lead.Raw)
	}

	ozon := rows[1]
	if !ozon.SellerIDPresent || ozon.SellerID != 0 ||
		ozon.Position.Int64() != 17 || ozon.Revenue.Int64() != 105969244 {
		t.Errorf("строка seller_id=0 («Озон») потеряна: %+v", ozon)
	}
}

// TestNicheSellers_StringAndMissingID — id числом и строкой парсится; id
// null/отсутствие — не «Озон», а контрактный дрейф (Source → ошибка ниши).
func TestNicheSellers_StringAndMissingID(t *testing.T) {
	var row NicheSellerRow
	if err := json.Unmarshal([]byte(`{"position":1,"id":"514254","name":"ТОРГЛАЙН"}`), &row); err != nil {
		t.Fatalf("id строкой: %v", err)
	}
	if row.SellerID != 514254 || !row.SellerIDPresent {
		t.Errorf("id строкой: seller_id=%d present=%v", row.SellerID, row.SellerIDPresent)
	}

	for _, body := range []string{
		`{"position":1,"id":null,"name":"X"}`,
		`{"position":1,"name":"X"}`,
	} {
		var r NicheSellerRow
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		if r.SellerIDPresent {
			t.Errorf("%s: SellerIDPresent=true, want false (нельзя превращать в 0)", body)
		}
	}

	// Source: строка без id — ошибка ниши, а не молчаливая запись «Озон».
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"position":1,"id":null,"name":"X"}]}`))
	})
	_, err := src.NicheSellers(context.Background(), 7530, "2026-11-11", "2026-12-08")
	if err == nil || !strings.Contains(err.Error(), "строка без id") {
		t.Errorf("err = %v, want «строка без id»", err)
	}
}

// TestNicheSellers_NullAndStringNumbers — контракт num: null → 0, строка с
// числом → число; ogrn пустой допустим.
func TestNicheSellers_NullAndStringNumbers(t *testing.T) {
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"position":null,"rating":"4.9","ogrn":"","id":514254}]}`))
	})
	rows, err := src.NicheSellers(context.Background(), 7530, "2026-11-11", "2026-12-08")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.Position.Int64() != 0 || r.Rating.Float() != 4.9 || r.OGRN != "" {
		t.Errorf("num-контракт: %+v", r)
	}
	if !r.SellerIDPresent || r.SellerID != 514254 {
		t.Errorf("id: seller_id=%d present=%v", r.SellerID, r.SellerIDPresent)
	}
}

// TestNicheKeywords_DecodeAndRaw — контракт запроса (POST, path/d1/d2, без
// fbs/currency/filters, тело {}) и декодер живой формы: efficiency числом и
// дробью через num, слова как строки-числа, words[] в строки не протекает,
// служебные поля (niche/snapshot/period) заполняет Source, Raw сохранён.
func TestNicheKeywords_DecodeAndRaw(t *testing.T) {
	var gotPath, gotBody string
	var gotMethod string
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		q := r.URL.Query()
		if q.Get("path") != "7530" || q.Get("d1") != "2026-11-11" || q.Get("d2") != "2026-12-08" {
			t.Errorf("query: %s", r.URL.RawQuery)
		}
		for _, forbidden := range []string{"fbs", "currency", "currency_rate", "filters"} {
			if q.Has(forbidden) {
				t.Errorf("%s НЕ должен передаваться на Ozon, query=%s", forbidden, r.URL.RawQuery)
			}
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("body read: %v", err)
		}
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"queries":[
		  {"word":"куртка мужская зимняя","count":193147,"wb_count":0,"items_count":12,"efficiency":16095},
		  {"word":"пуховик","count":"53305","wb_count":"120000","items_count":"8","efficiency":"311.89"}
		],"words":[{"word":"куртка","count":193147,"keys":["куртка мужская зимняя"]}]}`))
	})
	rows, err := src.NicheKeywords(context.Background(), 7530, "2026-11-11", "2026-12-08")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotPath != "/niche/keywords" || gotMethod != http.MethodPost {
		t.Errorf("path=%q method=%q, want POST /niche/keywords", gotPath, gotMethod)
	}
	if strings.TrimSpace(gotBody) != "{}" {
		t.Errorf("body = %q, want {}", gotBody)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (words[] не должен протекать в строки)", len(rows))
	}

	intEff := rows[0]
	if intEff.Word != "куртка мужская зимняя" || intEff.Count.Int64() != 193147 ||
		intEff.WBCount.Int64() != 0 || intEff.ItemsCount.Int64() != 12 ||
		intEff.Efficiency.Float() != 16095 {
		t.Errorf("строка с целым efficiency: %+v", intEff)
	}
	if intEff.NicheID != 7530 || intEff.SnapshotDate != "2026-12-08" ||
		intEff.PeriodStart != "2026-11-11" || intEff.PeriodEnd != "2026-12-08" {
		t.Errorf("служебные поля: niche=%d snapshot=%q period=%q..%q",
			intEff.NicheID, intEff.SnapshotDate, intEff.PeriodStart, intEff.PeriodEnd)
	}
	if len(intEff.Raw) == 0 || !strings.Contains(string(intEff.Raw), "куртка мужская зимняя") {
		t.Errorf("Raw должен хранить исходный объект queries[i]: %q", intEff.Raw)
	}

	fracEff := rows[1]
	if fracEff.Efficiency.Float() != 311.89 || fracEff.Count.Int64() != 53305 ||
		fracEff.WBCount.Int64() != 120000 || fracEff.ItemsCount.Int64() != 8 {
		t.Errorf("строка с дробным efficiency/строковыми числами: %+v", fracEff)
	}
}

// TestNicheKeywords_Empty — {"queries":[]} — валидная пустая выдача (0 строк,
// без ошибки); отсутствие ключа и null — контрактный дрейф (не молчаливые
// 0 строк: пустая ниша не должна затирать снапшот).
func TestNicheKeywords_Empty(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"empty array", `{"queries":[]}`, false},
		{"no key", `{}`, true},
		{"null", `{"queries":null}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(c.body))
			})
			rows, err := src.NicheKeywords(context.Background(), 7530, "2026-11-11", "2026-12-08")
			if c.wantErr {
				if err == nil || !strings.Contains(err.Error(), "ответ без queries") {
					t.Fatalf("err = %v, want «ответ без queries»", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if len(rows) != 0 {
				t.Errorf("rows = %d, want 0", len(rows))
			}
		})
	}
}
