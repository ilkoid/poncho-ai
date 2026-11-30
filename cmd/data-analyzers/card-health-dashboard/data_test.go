// data_test.go — сборка payload: режим slow-only по данным, сводка,
// перцентили (тот же метод, что лист «Сводка» xlsx), триггеры подсветки.
package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

func sp(s string) *string   { return &s }
func sf(v float64) *float64 { return &v }
func sb(v bool) *bool       { return &v }
func si64(v int64) *int64   { return &v }
func ip(v int) *int         { return &v }

func testCfg() *Config {
	cfg := defaultConfig()
	return cfg
}

func slowRow(nm int64, days int) SnapshotRow {
	return SnapshotRow{
		NmID: nm, Category1C: "Обувь", SubjectWB: "Ботинки", Article1C: fmt.Sprintf("126%04d", nm),
		TitleWB: "Ботинки зимние детские на мембране", Season1C: "Зима",
		Signal: signalSlowStart, FullDays: days, Priority: "P2",
		TopHypothesis: "контент: открывают, но в корзину не кладут — фото/описание/восприятие цены",
	}
}

func TestBuildPayloadSlowOnlyMode(t *testing.T) {
	rows := []SnapshotRow{slowRow(1, 3), slowRow(2, 5), slowRow(3, 7)}
	p := buildPayload(rows, "2026-11-29", "wb_data_test", testCfg())
	if !p.Meta.SlowOnly {
		t.Fatal("срез только из slow_start должен включать режим slow-only")
	}
	if n := len(p.Cols); n != len(masterDashCols)-7 {
		t.Fatalf("колонок %d, ожидалось мастер-%d", n, len(masterDashCols)-7)
	}
	c := p.Meta.Counts
	if c.Total != 3 || c.Slow != 3 || c.Days34 != 1 || c.Days56 != 1 || c.Days7 != 1 {
		t.Fatalf("счётчики: %+v", c)
	}
	if c.Stall != 0 || c.Pre != 0 {
		t.Fatalf("stall/pre должны быть 0: %+v", c)
	}
}

func TestBuildPayloadFullMode(t *testing.T) {
	rows := []SnapshotRow{slowRow(1, 3)}
	stall := slowRow(2, 5)
	stall.Signal = signalStall
	stall.OrdersTotal = 10
	rows = append(rows, stall)
	p := buildPayload(rows, "2026-11-29", "wb_data_test", testCfg())
	if p.Meta.SlowOnly {
		t.Fatal("наличие stall отключает slow-only")
	}
	if n := len(p.Cols); n != len(masterDashCols) {
		t.Fatalf("колонок %d, ожидался полный набор %d", n, len(masterDashCols))
	}
	if p.Meta.Counts.Stall != 1 {
		t.Fatalf("stall не посчитан: %+v", p.Meta.Counts)
	}
}

// TestPercentiles — метод листа «Сводка» xlsx: сортировка, индексы n/2 · 3n/4 · 9n/10.
// Перцентили — по «Держит ₽ WB» (v1.2: главный денежной показатель).
func TestPercentiles(t *testing.T) {
	rows := make([]SnapshotRow, 0, 10)
	for i := 1; i <= 10; i++ {
		r := slowRow(int64(i), 3)
		v := int64(i * 100)
		r.StockValueWB = &v
		rows = append(rows, r)
	}
	p := buildPayload(rows, "2026-11-29", "wb_data_test", testCfg())
	sv := p.Meta.StockValue
	want := stockValueSummary{N: 10, P50: 600, P75: 800, P90: 1000, Max: 1000, Sum: 5500}
	if sv != want {
		t.Fatalf("перцентили: %+v, ожидалось %+v", sv, want)
	}
}

// TestPercentilesIgnoreAllStockValue — «Остаток ₽ розн.» (весь товар артикула,
// диагностическая) в перцентили НЕ попадает: периметры не смешиваются.
func TestPercentilesIgnoreAllStockValue(t *testing.T) {
	rows := []SnapshotRow{slowRow(1, 3), slowRow(2, 4)}
	v := int64(999999)
	rows[0].StockValue = &v // только старый периметр — игнорируется
	p := buildPayload(rows, "2026-11-29", "wb_data_test", testCfg())
	if p.Meta.StockValue.N != 0 {
		t.Fatalf("без «Держит ₽ WB» перцентилей быть не должно: %+v", p.Meta.StockValue)
	}
}

func TestBuildPayloadNoStockValue(t *testing.T) {
	p := buildPayload([]SnapshotRow{slowRow(1, 3)}, "2026-11-29", "wb_data_test", testCfg())
	if p.Meta.StockValue.N != 0 || p.Meta.StockValue.Sum != 0 {
		t.Fatalf("пустая стоимость: %+v", p.Meta.StockValue)
	}
}

// TestHighlightDays — ярусность дней 3-4 / 5-6 / 7+.
func TestHighlightDays(t *testing.T) {
	for days, want := range map[int]int{2: 0, 3: 3, 4: 3, 5: 5, 6: 5, 7: 7, 30: 7} {
		r := slowRow(1, days)
		d := toDashRow(&r, testCfg())
		if d.HL.Days != want {
			t.Fatalf("days=%d: подсветка %d, ожидалось %d", days, d.HL.Days, want)
		}
	}
}

// TestHighlightTitle — триггеры наименования (перенос detect.go источника).
func TestHighlightTitle(t *testing.T) {
	cfg := testCfg()
	cases := []struct {
		title, subject string
		want           string
	}{
		{"Ботинки", "Ботинки", "bad"},                         // = предмет, однословное
		{"Ботинки зимние", "Ботинки", "bad"},                  // <20 симв
		{"Ботинки зимние Membrana", "Ботинки", "warn"},        // 23 симв — коротковатое
		{"Ботинок для мальчика модель Лиса", "Ботинки", ""},   // 32 симв — норма
		{"Ботинки зимние детские на мембране", "Ботинки", ""}, // 36 симв — норма
	}
	// Подправка: третий кейс — посчитаем точно.
	if n := len([]rune("Ботинок для мальчика модель Лиса")); n != 32 {
		t.Fatalf("длина тестового наименования %d, тест написан под 32", n)
	}
	for _, c := range cases {
		r := slowRow(1, 3)
		r.TitleWB, r.SubjectWB = c.title, c.subject
		d := toDashRow(&r, cfg)
		if d.HL.Title != c.want {
			t.Fatalf("title=%q subject=%q: подсветка %q, ожидалось %q", c.title, c.subject, d.HL.Title, c.want)
		}
	}
}

// TestHighlightConvReliabilityGate — конверсии триггерятся только при
// достоверности «ок» (на «низкой» вердиктов не даём — П5 семаудита kb/22).
func TestHighlightConvReliabilityGate(t *testing.T) {
	cfg := testCfg()
	mk := func(reliab *string) DashRow {
		r := slowRow(1, 3)
		r.ConvOpenCart = sf(3.0)
		r.ConvCartOrder = sf(5.0)
		r.ConvReliability = reliab
		return toDashRow(&r, cfg)
	}
	if d := mk(sp("ok")); !d.HL.ConvOC || !d.HL.ConvCO {
		t.Fatalf("при «ок» обе конверсии должны триггериться: %+v", d.HL)
	}
	if d := mk(sp("low")); d.HL.ConvOC || d.HL.ConvCO {
		t.Fatalf("при «низкой» вердиктов не даём: %+v", d.HL)
	}
	if d := mk(nil); d.HL.ConvOC || d.HL.ConvCO {
		t.Fatalf("при н/д вердиктов не даём: %+v", d.HL)
	}
}

// TestHighlightBuyoutGuard — выкуп триггерится при исполненном гарде заказов.
func TestHighlightBuyoutGuard(t *testing.T) {
	cfg := testCfg()
	r := slowRow(1, 3)
	r.BuyoutPct = sf(20.0) // ниже нормы 35%
	r.BuyoutOrders = si64(49)
	if d := toDashRow(&r, cfg); d.HL.Buyout {
		t.Fatal("гард не исполнен (49 < 50) — триггера быть не должно")
	}
	r.BuyoutOrders = si64(50)
	if d := toDashRow(&r, cfg); !d.HL.Buyout {
		t.Fatal("гард исполнен (50 ≥ 50), выкуп ниже нормы — триггер")
	}
}

// TestHighlightFullOnly — триггеры, живущие только в полном режиме, в payload
// всё равно считаются (колонок нет — красить некуда; поведение JS).
func TestHighlightFullOnly(t *testing.T) {
	cfg := testCfg()
	r := slowRow(1, 3)
	r.FastSellRisk = sb(true)
	if d := toDashRow(&r, cfg); !d.HL.FastSell {
		t.Fatal("fast_sell должен попадать в hl")
	}
}

// TestRuLabels — русские ярлыки (дословный перенос report.go источника).
func TestRuLabels(t *testing.T) {
	if got := availabilityRu("nonLiquid"); got != "залежался (неликвид)" {
		t.Fatalf("availabilityRu: %q", got)
	}
	if got := signalRu(signalStall); got != "остановка продаж" {
		t.Fatalf("signalRu: %q", got)
	}
	if got := anchorSourceRu("cards_created"); got != "создание карточки" {
		t.Fatalf("anchorSourceRu: %q", got)
	}
	if got := anchorSourceRu("stock_products"); got != "—" {
		t.Fatalf("v2.0: якорь stock_products больше не пишется — «—», получено %q", got)
	}
	if got := reliabilityRu(sp("low")); got != "низкая" {
		t.Fatalf("reliabilityRu: %q", got)
	}
	if got := reliabilityRu(nil); got != "н/д" {
		t.Fatalf("reliabilityRu(nil): %q", got)
	}
}

// TestSupplyStatusRu — статусы поставки: официальные названия WB дословно
// (07-orders-fbw.yaml:1663), неизвестный код — как есть, nil = «» (н/д в JS).
func TestSupplyStatusRu(t *testing.T) {
	cases := []struct {
		in   *int
		want string
	}{
		{nil, ""},
		{ip(1), "не запланировано"},
		{ip(2), "запланировано"},
		{ip(3), "отгрузка разрешена"},
		{ip(4), "идёт приёмка"},
		{ip(5), "принято"},
		{ip(6), "отгружено на воротах"},
		{ip(9), "9"},
	}
	for _, c := range cases {
		if got := supplyStatusRu(c.in); got != c.want {
			t.Fatalf("supplyStatusRu(%v) = %q, ожидалось %q", c.in, got, c.want)
		}
	}
}

// TestHighlightSizesAvail — выбитый ряд v2.0: янтарь при доле доступных
// размеров карточки WB ниже sizes_ratio_min × 100; н/д — не триггер.
func TestHighlightSizesAvail(t *testing.T) {
	cfg := testCfg()
	r := slowRow(1, 3)
	r.SizesAvailPct = sf(49.9)
	if d := toDashRow(&r, cfg); !d.HL.SizesAvail {
		t.Fatal("49.9% < 50% — выбитый ряд, триггер должен сработать")
	}
	r.SizesAvailPct = sf(50.0)
	if d := toDashRow(&r, cfg); d.HL.SizesAvail {
		t.Fatal("50.0% = норма — триггера быть не должно")
	}
	r.SizesAvailPct = nil
	if d := toDashRow(&r, cfg); d.HL.SizesAvail {
		t.Fatal("н/д (нет знаменателя) — не триггер")
	}
}

// TestDashRowNullSemantics — «н/д ≠ 0»: NULL-колонки остаются null в JSON-структуре.
func TestDashRowNullSemantics(t *testing.T) {
	r := slowRow(1, 3)
	d := toDashRow(&r, testCfg())
	if d.BuyoutPct != nil || d.OrdersRate != nil || d.DaysLeft != nil || d.StockValue != nil {
		t.Fatal("NULL-метрики должны оставаться nil (н/д), не 0")
	}
	if d.ConvOpenCart != nil || d.ConvCartOrder != nil {
		t.Fatal("воронка не покрыта — nil")
	}
	if d.Feedbacks != nil || d.Questions != nil {
		t.Fatal("без данных отзывов/вопросов — nil")
	}
	if d.SizesTotal != nil || d.SizesAvailPct != nil || d.SupplyDate != nil || d.SearchAvgPosDB != nil {
		t.Fatal("размеры/поставка/поиск не покрыты — nil (н/д ≠ 0)")
	}
	if d.SupplyStatus != "" {
		t.Fatalf("статус поставки без строки — «», получено %q", d.SupplyStatus)
	}
	if d.PriceWB != nil || d.PriceClubWB != nil || d.DiscountPct != nil || d.PriceOEK != nil || d.PriceChanged14d != nil || d.OekReval14d != nil {
		t.Fatal("ценовой контекст v2.1/v2.2 без строк цен — nil (н/д ≠ 0)")
	}
}

// TestThresholdsJSONKeys — пороги уезжают в payload под yaml-именами
// (json-теги = yaml-теги): app.js читает p1_stock_value_rub и др.
// Регресс: без json-тегов marshal даёт Go-имена и renderHeader падает
// на undefined.toLocaleString.
func TestThresholdsJSONKeys(t *testing.T) {
	b, err := json.Marshal(defaultConfig().Thresholds)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{
		"title_len_critical", "title_len_warning", "sizes_ratio_min",
		"conv_open_cart_pct", "conv_cart_order_pct", "buyout_min_orders",
		"buyout_min_pct", "p1_stock_value_rub",
	} {
		if _, ok := m[key]; !ok {
			t.Fatalf("в payload-JSON порогов нет ключа %q (было %v)", key, m)
		}
	}
}

// TestAvailabilityCounts — счётчик «В срезе» по кодам WB.
func TestAvailabilityCounts(t *testing.T) {
	rows := []SnapshotRow{slowRow(1, 3), slowRow(2, 4), slowRow(3, 5)}
	rows[0].StockAvail = "nonLiquid"
	rows[1].StockAvail = "nonLiquid"
	rows[2].StockAvail = "balanced"
	p := buildPayload(rows, "2026-11-29", "wb_data_test", testCfg())
	if p.Meta.Availability["nonLiquid"] != 2 || p.Meta.Availability["balanced"] != 1 {
		t.Fatalf("availability: %v", p.Meta.Availability)
	}
}
