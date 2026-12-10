package mpstatsozon

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestNullableNum_NullVsZero — ключевой контракт O4: null (нет данных) ≠ 0.
// Число, строка с числом, пустая строка, "null" и отсутствие ключа различаются;
// Ptr() отдаёт nil → SQL NULL.
func TestNullableNum_NullVsZero(t *testing.T) {
	var row struct {
		A nullableNum `json:"a"` // null → не задано
		B nullableNum `json:"b"` // 0 → задано нулём
		C nullableNum `json:"c"` // "4.17" → строка с числом
		D nullableNum `json:"d"` // "" → не задано
		E nullableNum `json:"e"` // "null" строкой → не задано
		F nullableNum `json:"f"` // 4.9 → задано
		G nullableNum `json:"g"` // отсутствует → не задано
	}
	body := `{"a":null,"b":0,"c":"4.17","d":"","e":"null","f":4.9}`
	if err := json.Unmarshal([]byte(body), &row); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if row.A.IsSet() || row.A.Ptr() != nil {
		t.Errorf("a=null: IsSet=%v Ptr=%v, want false/nil", row.A.IsSet(), row.A.Ptr())
	}
	if !row.B.IsSet() || row.B.Float() != 0 || row.B.Ptr() == nil || *row.B.Ptr() != 0 {
		t.Errorf("b=0: IsSet=%v Float=%v Ptr=%v, want true/0/&0", row.B.IsSet(), row.B.Float(), row.B.Ptr())
	}
	if !row.C.IsSet() || row.C.Float() != 4.17 {
		t.Errorf("c=\"4.17\": IsSet=%v Float=%v, want true/4.17", row.C.IsSet(), row.C.Float())
	}
	if row.D.IsSet() || row.E.IsSet() || row.G.IsSet() {
		t.Errorf("d/e/g (\"\", \"null\", отсутствие): IsSet=%v/%v/%v, want все false",
			row.D.IsSet(), row.E.IsSet(), row.G.IsSet())
	}
	if !row.F.IsSet() || row.F.Float() != 4.9 {
		t.Errorf("f=4.9: IsSet=%v Float=%v", row.F.IsSet(), row.F.Float())
	}

	// Ошибка парсинга — ошибка всей строки, как у num.
	var bad struct {
		A nullableNum `json:"a"`
	}
	if err := json.Unmarshal([]byte(`{"a":"не число"}`), &bad); err == nil {
		t.Error("нечисловая строка должна быть ошибкой декода")
	}
	if NullableNumOf(0).Ptr() == nil {
		t.Error("NullableNumOf(0) должен быть задан (0 ≠ null)")
	}
}

// TestCategoryRow_UnmarshalRaw — плоский справочник: name → Path, Raw хранит
// исходный объект (raw JSONB NOT NULL — nil уронил бы INSERT).
func TestCategoryRow_UnmarshalRaw(t *testing.T) {
	body := `{"name":"Одежда/Женская одежда","revenue":27323941976,"revenue_previous":26000000000,
	  "sales":21275919,"sales_previous":21464731,"items":17112784,"items_previous":15544349,
	  "items_with_sales":1724972,"brands":29062,"sellers":170541}`
	var row CategoryRow
	if err := json.Unmarshal([]byte(body), &row); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if row.Path != "Одежда/Женская одежда" || row.Revenue.Int64() != 27323941976 ||
		row.RevenuePrevious.Int64() != 26000000000 || row.Sales.Int64() != 21275919 ||
		row.SalesPrevious.Int64() != 21464731 || row.Items.Int64() != 17112784 ||
		row.ItemsPrevious.Int64() != 15544349 || row.ItemsWithSales.Int64() != 1724972 ||
		row.Brands.Int64() != 29062 || row.Sellers.Int64() != 170541 {
		t.Errorf("поля справочника: %+v", row)
	}
	if len(row.Raw) == 0 || !strings.Contains(string(row.Raw), "Одежда/Женская одежда") {
		t.Errorf("Raw должен хранить исходный объект: %q", row.Raw)
	}
}

// TestCategoryNicheRow_IDAndNullables — id числом И строкой; null/отсутствие →
// NicheID=0 (Source отвергает, но декод не паникует); nullable-метрики null ≠ 0;
// graph остаётся только в Raw.
func TestCategoryNicheRow_IDAndNullables(t *testing.T) {
	numBody := `{"id":7530,"name":"Куртки","revenue_percent":97.49,"revenue":10533245184,
	  "avg_price_with_sells":null,"median_price_with_sells":null,"rating":null,
	  "rating_with_sells":null,"comments":null,"turnover_in_days":82.17,
	  "graph":[11107,9875],"graph_sales_estimated":[1,2]}`
	var row CategoryNicheRow
	if err := json.Unmarshal([]byte(numBody), &row); err != nil {
		t.Fatalf("decode num: %v", err)
	}
	if row.NicheID != 7530 || row.RevenuePercent.Float() != 97.49 ||
		row.Revenue.Int64() != 10533245184 || row.TurnoverInDays.Float() != 82.17 {
		t.Errorf("поля: %+v", row)
	}
	for name, n := range map[string]nullableNum{
		"avg_price_with_sells":    row.AvgPriceWithSells,
		"median_price_with_sells": row.MedianPriceWithSells,
		"rating":                  row.Rating,
		"rating_with_sells":       row.RatingWithSells,
		"comments":                row.Comments,
	} {
		if n.IsSet() || n.Ptr() != nil {
			t.Errorf("%s: null должен остаться NULL, got Float=%v", name, n.Float())
		}
	}
	if !strings.Contains(string(row.Raw), "graph") {
		t.Errorf("Raw должен сохранять graph-серии: %q", row.Raw)
	}

	var strRow CategoryNicheRow
	if err := json.Unmarshal([]byte(`{"id":"7545","name":"Мужские"}`), &strRow); err != nil {
		t.Fatalf("id строкой: %v", err)
	}
	if strRow.NicheID != 7545 {
		t.Errorf("id строкой: NicheID=%d, want 7545", strRow.NicheID)
	}
	for _, body := range []string{`{"id":null,"name":"X"}`, `{"name":"X"}`} {
		var r CategoryNicheRow
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		if r.NicheID != 0 {
			t.Errorf("%s: NicheID=%d, want 0 (Source обязан отвергнуть)", body, r.NicheID)
		}
	}
}

// TestCategorySellerRow_IDStringNull — id числом/строкой парсится; null и
// отсутствие id → SellerIDPresent=false (не «0»); Raw сохранён.
func TestCategorySellerRow_IDStringNull(t *testing.T) {
	var row CategorySellerRow
	body := `{"position":1,"id":"7984","name":"ELECTRONIC ECOSYSTEMS","ogrn":"1177746271196",
	  "revenue":72671285,"rating":485.27,"comments":399.69,"graph":[182,147]}`
	if err := json.Unmarshal([]byte(body), &row); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if row.SellerID != 7984 || !row.SellerIDPresent || row.Position.Int64() != 1 ||
		row.OGRN != "1177746271196" || row.Revenue.Int64() != 72671285 ||
		row.Rating.Float() != 485.27 || row.Comments.Float() != 399.69 {
		t.Errorf("поля продавца: %+v", row)
	}
	if len(row.Raw) == 0 || !strings.Contains(string(row.Raw), "graph") {
		t.Errorf("Raw должен сохранять graph: %q", row.Raw)
	}
	for _, body := range []string{
		`{"position":1,"id":null,"name":"X"}`,
		`{"position":1,"name":"X"}`,
	} {
		var r CategorySellerRow
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		if r.SellerIDPresent {
			t.Errorf("%s: SellerIDPresent=true, want false", body)
		}
	}
}

// TestCategoryDailyRow_PeriodAndRaw — period → PeriodDate (не Period), метрики
// декодируются, Raw сохранён (coverage_days/window_* заполняет Source).
func TestCategoryDailyRow_PeriodAndRaw(t *testing.T) {
	body := `{"period":"2026-12-07","balance":166526401,"balance_price":500000000,
	  "avg_price":2888.05,"avg_sale_price":1430.08,"items":1385765,"items_with_sells":47120,
	  "brands":27000,"brands_with_sells":11000,"sellers":118052,"sellers_with_sells":15508,
	  "sales":1434482,"sales_estimated":1147586,"revenue":206747485,
	  "revenue_estimated":168560678,"comments":511.75,"rating":468.28}`
	var row CategoryDailyRow
	if err := json.Unmarshal([]byte(body), &row); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if row.PeriodDate != "2026-12-07" || row.Balance.Int64() != 166526401 ||
		row.AvgSalePrice.Float() != 1430.08 || row.Revenue.Int64() != 206747485 ||
		row.Rating.Float() != 468.28 || row.Comments.Float() != 511.75 {
		t.Errorf("поля бакета: %+v", row)
	}
	if len(row.Raw) == 0 || !strings.Contains(string(row.Raw), "2026-12-07") {
		t.Errorf("Raw пуст: %q", row.Raw)
	}
	if row.CoverageDays != 0 || row.WindowD1 != "" {
		t.Errorf("CoverageDays/Window* не из JSON: %+v", row)
	}
}

// TestNormalizeCategoryPath — дрейф « / » vs «/»: пробелы сегментов схлопнуты,
// пустые сегменты убраны, регистр НЕ меняется.
func TestNormalizeCategoryPath(t *testing.T) {
	cases := map[string]string{
		"Одежда / Женская одежда / Куртки": "Одежда/Женская одежда/Куртки",
		"  Одежда/Женская одежда  ":        "Одежда/Женская одежда",
		"Одежда//Женская одежда/":          "Одежда/Женская одежда",
		"":             "",
		" / ":          "",
		"Одежда/Брюки": "Одежда/Брюки",
	}
	for in, want := range cases {
		if got := NormalizeCategoryPath(in); got != want {
			t.Errorf("NormalizeCategoryPath(%q) = %q, want %q", in, got, want)
		}
	}
}
