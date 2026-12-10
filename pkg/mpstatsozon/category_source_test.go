package mpstatsozon

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestCategoryList_FlatArrayNoParams — контракт запроса (POST /category/list,
// query пуст: fbs/date/currency/currency_rate не передаём, тело {}) и декодер
// плоского массива; Raw сохранён.
func TestCategoryList_FlatArrayNoParams(t *testing.T) {
	var gotPath, gotMethod, gotBody string
	var gotQuery url.Values
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod, gotQuery = r.URL.Path, r.Method, r.URL.Query()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
		  {"name":"Одежда","revenue":43472956505,"revenue_previous":42000000000,
		   "sales":36555184,"sales_previous":37279487,"items":30097617,
		   "items_previous":27535366,"items_with_sales":3046738,
		   "brands":41681,"sellers":218324},
		  {"name":"Одежда / Женская одежда","revenue":27323941976,"items":17112784}
		]`))
	})
	rows, err := src.CategoryList(context.Background())
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotPath != "/category/list" || gotMethod != http.MethodPost {
		t.Errorf("path=%q method=%q, want POST /category/list", gotPath, gotMethod)
	}
	for _, forbidden := range []string{"fbs", "date", "currency", "currency_rate", "include_promo"} {
		if gotQuery.Has(forbidden) {
			t.Errorf("%s НЕ должен передаваться, query=%s", forbidden, gotQuery.Encode())
		}
	}
	if strings.TrimSpace(gotBody) != "{}" {
		t.Errorf("body = %q, want {}", gotBody)
	}
	if len(rows) != 2 {
		t.Fatalf("rows=%d, want 2", len(rows))
	}
	first := rows[0]
	if first.Path != "Одежда" || first.Revenue.Int64() != 43472956505 ||
		first.RevenuePrevious.Int64() != 42000000000 || first.SalesPrevious.Int64() != 37279487 ||
		first.ItemsWithSales.Int64() != 3046738 || first.Sellers.Int64() != 218324 {
		t.Errorf("первая строка: %+v", first)
	}
	if len(first.Raw) == 0 || !strings.Contains(string(first.Raw), "Одежда") {
		t.Errorf("Raw первой строки: %q", first.Raw)
	}
	// Путь как есть (нормализация справочника — забота Downloader'а).
	if rows[1].Path != "Одежда / Женская одежда" {
		t.Errorf("path=%q, want как в ответе", rows[1].Path)
	}
}

// TestCategoryList_NullIsContractDrift — null — ошибка «ответ не массив» (не
// молчаливые 0 строк: справочник не должен «исчезнуть» из прогона); объект
// вместо массива — тоже ошибка (parse).
func TestCategoryList_NullIsContractDrift(t *testing.T) {
	nullSrc := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`null`))
	})
	if _, err := nullSrc.CategoryList(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "ответ не массив") {
		t.Errorf("null: err=%v, want «ответ не массив»", err)
	}
	objSrc := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"Одежда"}`))
	})
	if _, err := objSrc.CategoryList(context.Background()); err == nil {
		t.Error("объект вместо массива должен быть ошибкой")
	}
}

// TestCategoryNiches_DecodeServiceFields — path нормализуется до запроса; Source
// сам заполняет CategoryPath/PeriodStart/PeriodEnd; id числом и строкой; null в
// nullable-полях остаётся NULL; graph сохраняется в Raw.
func TestCategoryNiches_DecodeServiceFields(t *testing.T) {
	var gotQuery url.Values
	var gotBody string
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/category/niches" || r.Method != http.MethodPost {
			t.Errorf("path=%q method=%q", r.URL.Path, r.Method)
		}
		gotQuery = r.URL.Query()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`[
		  {"id":7530,"name":"Куртки и пуховики женские","revenue_percent":97.49,
		   "revenue":10533245184,"sales":308204,"avg_price":7851.17,
		   "avg_price_with_sells":null,"median_price_with_sells":null,
		   "rating":null,"rating_with_sells":null,"comments":null,
		   "turnover_in_days":82.17,"graph":[11107,9875],"graph_sales_estimated":[1,2]},
		  {"id":"7545","name":"Куртки и пуховики мужские","revenue_percent":0.09,
		   "revenue":10136860,"rating":4.9}
		]`))
	})
	rows, err := src.CategoryNiches(context.Background(), "Одежда / Женская одежда / ", "2026-11-11", "2026-12-08")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotQuery.Get("path") != "Одежда/Женская одежда" {
		t.Errorf("query path = %q, want нормализованный", gotQuery.Get("path"))
	}
	if gotQuery.Get("d1") != "2026-11-11" || gotQuery.Get("d2") != "2026-12-08" {
		t.Errorf("query d1/d2: %s", gotQuery.Encode())
	}
	for _, forbidden := range []string{"fbs", "currency", "currency_rate", "filters"} {
		if gotQuery.Has(forbidden) {
			t.Errorf("%s НЕ должен передаваться, query=%s", forbidden, gotQuery.Encode())
		}
	}
	if strings.TrimSpace(gotBody) != "{}" {
		t.Errorf("body = %q, want {}", gotBody)
	}
	if len(rows) != 2 {
		t.Fatalf("rows=%d, want 2", len(rows))
	}
	lead := rows[0]
	if lead.NicheID != 7530 || lead.RevenuePercent.Float() != 97.49 ||
		lead.Revenue.Int64() != 10533245184 || lead.Sales.Int64() != 308204 ||
		lead.AvgPrice.Float() != 7851.17 || lead.TurnoverInDays.Float() != 82.17 {
		t.Errorf("лидер: %+v", lead)
	}
	if lead.AvgPriceWithSells.IsSet() || lead.Rating.IsSet() || lead.Comments.IsSet() {
		t.Errorf("null-поля не должны стать 0: %+v", lead)
	}
	if lead.CategoryPath != "Одежда/Женская одежда" || lead.PeriodStart != "2026-11-11" ||
		lead.PeriodEnd != "2026-12-08" || lead.SnapshotDate != "2026-12-08" {
		t.Errorf("служебные поля: %+v", lead)
	}
	if len(lead.Raw) == 0 || !strings.Contains(string(lead.Raw), "graph_sales_estimated") {
		t.Errorf("Raw должен сохранять graph-серии: %q", lead.Raw)
	}
	if rows[1].NicheID != 7545 {
		t.Errorf("id строкой: NicheID=%d, want 7545", rows[1].NicheID)
	}
}

// TestCategoryNiches_EmptyPathNoHTTP — пустой path — ошибка до HTTP.
func TestCategoryNiches_EmptyPathNoHTTP(t *testing.T) {
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("HTTP не должен вызываться при пустом path, path=%s", r.URL.Path)
	})
	if _, err := src.CategoryNiches(context.Background(), " / ", "2026-11-11", "2026-12-08"); err == nil {
		t.Fatal("пустой path должен быть ошибкой")
	}
}

// TestCategoryNiches_MissingID — строка без id (null/0) — контрактный дрейф.
func TestCategoryNiches_MissingID(t *testing.T) {
	for _, body := range []string{
		`[{"id":null,"name":"X"}]`,
		`[{"id":0,"name":"X"}]`,
		`[{"name":"X"}]`,
	} {
		src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		})
		_, err := src.CategoryNiches(context.Background(), "Одежда", "2026-11-11", "2026-12-08")
		if err == nil || !strings.Contains(err.Error(), "строка без id") {
			t.Errorf("body=%s: err=%v, want «строка без id»", body, err)
		}
	}
}

// TestCategoryByDate_CoverageDays — groupBy=week жёстко; Source сам считает
// покрытие = |[period, period+6] ∩ [d1,d2]| и заполняет окно. Окно
// 2026-11-11…2026-12-08: 12-07 → 2 дня, 11-09 → 5, 11-16 → 7, 11-02 → 0.
func TestCategoryByDate_CoverageDays(t *testing.T) {
	var gotQuery url.Values
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/category/by_date" || r.Method != http.MethodPost {
			t.Errorf("path=%q method=%q", r.URL.Path, r.Method)
		}
		gotQuery = r.URL.Query()
		_, _ = w.Write([]byte(`[
		  {"period":"2026-12-07","revenue":206747485,"rating":468.28,"avg_sale_price":1430.08},
		  {"period":"2026-11-09","revenue":7635520178},
		  {"period":"2026-11-16","revenue":10980000000},
		  {"period":"2026-11-02","revenue":1000}
		]`))
	})
	rows, err := src.CategoryByDate(context.Background(), "Одежда/Женская одежда", "2026-11-11", "2026-12-08", CategoryGroupByWeek)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotQuery.Get("groupBy") != "week" {
		t.Errorf("groupBy = %q, want week", gotQuery.Get("groupBy"))
	}
	if gotQuery.Get("path") != "Одежда/Женская одежда" ||
		gotQuery.Get("d1") != "2026-11-11" || gotQuery.Get("d2") != "2026-12-08" {
		t.Errorf("query: %s", gotQuery.Encode())
	}
	if len(rows) != 4 {
		t.Fatalf("rows=%d, want 4", len(rows))
	}
	want := []int{2, 5, 7, 0}
	for i, r := range rows {
		if r.CoverageDays != want[i] {
			t.Errorf("строка %d (%s): coverage=%d, want %d", i, r.PeriodDate, r.CoverageDays, want[i])
		}
		if r.CategoryPath != "Одежда/Женская одежда" || r.WindowD1 != "2026-11-11" || r.WindowD2 != "2026-12-08" {
			t.Errorf("служебные поля строки %d: %+v", i, r)
		}
		if r.PeriodDate == "" || len(r.Raw) == 0 {
			t.Errorf("ключ/Raw строки %d пусты: %+v", i, r)
		}
	}
	if rows[0].Revenue.Int64() != 206747485 || rows[0].Rating.Float() != 468.28 ||
		rows[0].AvgSalePrice.Float() != 1430.08 {
		t.Errorf("метрики: %+v", rows[0])
	}
}

// TestCategoryByDate_RejectsNonWeek — groupBy не week — ошибка до HTTP (значение
// mpstats.group_by не протекает в категорийную фазу).
func TestCategoryByDate_RejectsNonWeek(t *testing.T) {
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("HTTP не должен вызываться при groupBy=day, path=%s", r.URL.Path)
	})
	for _, g := range []string{"day", "month", ""} {
		_, err := src.CategoryByDate(context.Background(), "Одежда", "2026-11-11", "2026-12-08", g)
		if err == nil || !strings.Contains(err.Error(), "только") {
			t.Errorf("groupBy=%q: err=%v, want отказ", g, err)
		}
	}
}

// TestCategoryCoverageDays_Formula — формула покрытия пиннится отдельно:
// недельный бакет [period, period+6], пересечение с [d1, d2] включительно.
func TestCategoryCoverageDays_Formula(t *testing.T) {
	cases := []struct {
		period, d1, d2 string
		want           int
	}{
		{"2026-11-09", "2026-11-11", "2026-12-08", 5}, // ведущий бакет клипнут слева
		{"2026-12-07", "2026-11-11", "2026-12-08", 2}, // хвостовой клипнут справа
		{"2026-11-16", "2026-11-11", "2026-12-08", 7}, // полная неделя внутри окна
		{"2026-11-02", "2026-11-11", "2026-12-08", 0}, // до окна
		{"2026-12-14", "2026-11-11", "2026-12-08", 0}, // после окна
		{"2026-11-09", "2026-11-09", "2026-11-15", 7}, // окно == неделе
	}
	for _, c := range cases {
		got, err := categoryCoverageDays(c.period, c.d1, c.d2)
		if err != nil {
			t.Fatalf("%s: %v", c.period, err)
		}
		if got != c.want {
			t.Errorf("coverage(%s, %s..%s) = %d, want %d", c.period, c.d1, c.d2, got, c.want)
		}
	}
	if _, err := categoryCoverageDays("", "2026-11-11", "2026-12-08"); err == nil {
		t.Error("пустой период должен быть ошибкой")
	}
}

// TestCategorySellers_EnvelopeCapAndFields — конверт {data, summary}: summary не
// протекает в строки; ровно 200 строк — ок; id числом и строкой; Source
// заполняет CategoryPath/SnapshotDate; graph в Raw.
func TestCategorySellers_EnvelopeCapAndFields(t *testing.T) {
	var gotQuery url.Values
	var gotBody string
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/category/sellers" || r.Method != http.MethodPost {
			t.Errorf("path=%q method=%q", r.URL.Path, r.Method)
		}
		gotQuery = r.URL.Query()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		var sb strings.Builder
		sb.WriteString(`{"data":[`)
		for i := 1; i <= 200; i++ {
			if i > 1 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, `{"position":%d,"id":%d,"name":"S%d","ogrn":"",`+
				`"items":280,"items_with_sells":229,"items_with_sells_percent":81.79,`+
				`"sales":5324,"revenue":%d,"balance":4049,"avg_price":14268.06,`+
				`"rating":485.27,"comments":399.69,"graph":[182,147]}`,
				i, 7000+i, i, 72671285+i)
		}
		sb.WriteString(`],"summary":{"graph":[152,128],"graph_revenue":[19731719]}}`)
		_, _ = w.Write([]byte(sb.String()))
	})
	rows, err := src.CategorySellers(context.Background(), "Одежда/Женская одежда", "2026-11-11", "2026-12-08")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotQuery.Get("path") != "Одежда/Женская одежда" ||
		gotQuery.Get("d1") != "2026-11-11" || gotQuery.Get("d2") != "2026-12-08" {
		t.Errorf("query: %s", gotQuery.Encode())
	}
	if strings.TrimSpace(gotBody) != "{}" {
		t.Errorf("body = %q, want {}", gotBody)
	}
	if len(rows) != 200 {
		t.Fatalf("rows=%d, want 200 (summary не должен протекать)", len(rows))
	}
	lead := rows[0]
	if lead.SellerID != 7001 || !lead.SellerIDPresent || lead.Position.Int64() != 1 ||
		lead.OGRN != "" || lead.Items.Int64() != 280 || lead.ItemsWithSellsPercent.Float() != 81.79 ||
		lead.Revenue.Int64() != 72671286 || lead.Balance.Int64() != 4049 ||
		lead.Rating.Float() != 485.27 || lead.Comments.Float() != 399.69 {
		t.Errorf("лидер: %+v", lead)
	}
	if lead.CategoryPath != "Одежда/Женская одежда" || lead.SnapshotDate != "2026-12-08" {
		t.Errorf("служебные поля: path=%q snapshot=%q", lead.CategoryPath, lead.SnapshotDate)
	}
	if len(lead.Raw) == 0 || !strings.Contains(string(lead.Raw), "graph") {
		t.Errorf("Raw должен сохранять graph: %q", lead.Raw)
	}
}

// TestCategorySellers_Errors — data==nil/отсутствие, >200 строк, строка без id —
// ошибки Source (201..500 не должны молча отбрасываться Downloader'ом).
func TestCategorySellers_Errors(t *testing.T) {
	t.Run("no data", func(t *testing.T) {
		for _, body := range []string{`{}`, `{"data":null}`, `{"summary":{}}`} {
			src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			})
			_, err := src.CategorySellers(context.Background(), "Одежда", "2026-11-11", "2026-12-08")
			if err == nil || !strings.Contains(err.Error(), "без data") {
				t.Errorf("body=%s: err=%v, want «без data»", body, err)
			}
		}
	})
	t.Run("over cap", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`{"data":[`)
		for i := 1; i <= CategorySellersCap+1; i++ {
			if i > 1 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, `{"position":%d,"id":%d,"name":"S"}`, i, 7000+i)
		}
		sb.WriteString(`]}`)
		src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(sb.String()))
		})
		_, err := src.CategorySellers(context.Background(), "Одежда", "2026-11-11", "2026-12-08")
		if err == nil || !strings.Contains(err.Error(), "при капе") {
			t.Errorf("err=%v, want «при капе»", err)
		}
	})
	t.Run("missing id", func(t *testing.T) {
		for _, body := range []string{
			`{"data":[{"position":1,"id":null}]}`,
			`{"data":[{"position":1}]}`,
			`{"data":[{"position":1,"id":-1}]}`,
		} {
			src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			})
			_, err := src.CategorySellers(context.Background(), "Одежда", "2026-11-11", "2026-12-08")
			if err == nil || !strings.Contains(err.Error(), "строка без id") {
				t.Errorf("body=%s: err=%v, want «строка без id»", body, err)
			}
		}
	})
	t.Run("null array", func(t *testing.T) {
		src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`null`))
		})
		_, err := src.CategorySellers(context.Background(), "Одежда", "2026-11-11", "2026-12-08")
		if err == nil || !strings.Contains(err.Error(), "без data") {
			t.Errorf("err=%v, want «без data»", err)
		}
	})
}

// TestCategoryList_RequestContractJSON — запрос действительно уходит как JSON
// (Content-Type), как у остальных ручек Ozon.
func TestCategoryList_RequestContractJSON(t *testing.T) {
	var gotCT string
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		_, _ = w.Write([]byte(`[]`))
	})
	if _, err := src.CategoryList(context.Background()); err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotCT)
	}
}
