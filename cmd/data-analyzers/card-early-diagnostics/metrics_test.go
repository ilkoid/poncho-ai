// metrics_test.go — таблицы кейсов чистых расчётов v1.1 (семаудит kb/22).
// Контракт: «нет данных» = nil, ноль — только фактический.
package main

import "testing"

func testThresholds() ThresholdsConfig {
	return ThresholdsConfig{
		ConvMinOpens:            50,
		ConvLowReliabilityOpens: 150,
		ConvOpenCartPct:         9.0,
		ConvCartOrderPct:        25.0,
		BuyoutMinOrders:         50,
		BuyoutMinPct:            35.0,
		FastSellHorizonDays:     14,
		P1StockValueRub:         1000000,
	}
}

func floatPtrEq(a, b *float64) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return a == nil || *a == *b
}

func TestConversions(t *testing.T) {
	th := testThresholds()
	d7 := intPtr(7)

	cases := []struct {
		name       string
		opens      int64
		carts      int64
		orders     int64
		funnelDays *int
		wantOC     *float64
		wantCO     *float64
		wantRel    *string
	}{
		{"нет строк воронки — всё н/д", 0, 0, 0, nil, nil, nil, nil},
		{"открытий 0 — конверсии н/д (делить не на что)", 0, 0, 0, d7, nil, nil, nil},
		{"открытий <50 — достоверности нет", 30, 3, 1, d7, ptr(10.0), ptr(100.0 / 3), nil},
		{"низкая достоверность 50–149 (кейс гендира 98)", 98, 0, 0, d7, ptr(0.0), nil, strPtr(ReliabilityLow)},
		{"ок при ≥150, корзин нет", 300, 0, 0, d7, ptr(0.0), nil, strPtr(ReliabilityOK)},
		{"ок, обе конверсии (300/40/12)", 300, 40, 12, d7, ptr(100.0 * 40 / 300), ptr(100.0 * 12 / 40), strPtr(ReliabilityOK)},
	}
	for _, c := range cases {
		oc, co, rel := Conversions(c.opens, c.carts, c.orders, c.funnelDays, &th)
		if !floatPtrEq(oc, c.wantOC) {
			t.Errorf("%s: откр→корз got %v, want %v", c.name, oc, c.wantOC)
		}
		if !floatPtrEq(co, c.wantCO) {
			t.Errorf("%s: корз→заказ got %v, want %v", c.name, co, c.wantCO)
		}
		if (rel == nil) != (c.wantRel == nil) || (rel != nil && *rel != *c.wantRel) {
			t.Errorf("%s: reliability got %v, want %v", c.name, rel, c.wantRel)
		}
	}
}

func TestBuyout(t *testing.T) {
	// Живая сверка SA-10: order=164, buyout=6, cancel=18 → 25%.
	got := Buyout(int64Ptr(164), int64Ptr(6), int64Ptr(18), 50)
	if got == nil || *got != 25.0 {
		t.Errorf("Buyout(164,6,18) = %v, want 25", got)
	}
	if got := Buyout(int64Ptr(49), int64Ptr(10), int64Ptr(10), 50); got != nil {
		t.Errorf("гард заказов <50 → н/д, got %v", got)
	}
	if got := Buyout(int64Ptr(100), int64Ptr(0), int64Ptr(0), 50); got != nil {
		t.Errorf("нет завершённых (0+0) → н/д, got %v", got)
	}
	if got := Buyout(nil, int64Ptr(1), int64Ptr(1), 50); got != nil {
		t.Errorf("окно не покрывает → н/д, got %v", got)
	}
}

func TestOrdersRateAndDaysLeft(t *testing.T) {
	rate := OrdersRate(int64Ptr(14), intPtr(7), 7)
	if rate == nil || *rate != 2.0 {
		t.Errorf("OrdersRate(14/7д) = %v, want 2.0", rate)
	}
	if got := OrdersRate(nil, intPtr(7), 7); got != nil {
		t.Errorf("нет данных окна → н/д, got %v", got)
	}
	if got := OrdersRate(int64Ptr(14), nil, 7); got != nil {
		t.Errorf("нет строк воронки → н/д, got %v", got)
	}

	left := StockDaysLeft(int64Ptr(90), ptr(2.0))
	if left == nil || *left != 45.0 {
		t.Errorf("StockDaysLeft(90, 2.0) = %v, want 45", left)
	}
	if got := StockDaysLeft(int64Ptr(90), ptr(0.0)); got != nil {
		t.Errorf("темп 0 → н/д (не 0 и не ∞), got %v", got)
	}
	if got := StockDaysLeft(nil, ptr(2.0)); got != nil {
		t.Errorf("нет остатка → н/д, got %v", got)
	}
}

func TestPriority(t *testing.T) {
	yes := true
	if got := Priority(&yes, false, intPtr(7)); got != "P1" {
		t.Errorf("значимый остаток → P1, got %q", got)
	}
	if got := Priority(nil, true, intPtr(7)); got != "P1" {
		t.Errorf("критическая ошибка без денег → P1, got %q", got)
	}
	if got := Priority(nil, false, intPtr(7)); got != "P2" {
		t.Errorf("стандарт → P2, got %q", got)
	}
	if got := Priority(nil, false, nil); got != "P3" {
		t.Errorf("нет данных воронки → P3, got %q", got)
	}
}

func ptr(v float64) *float64 { return &v }
