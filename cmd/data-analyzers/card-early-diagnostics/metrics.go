// metrics.go — чистые расчёты v1.1 (факторы ОЭК, семаудит kb/business-logic/22).
//
// Контракт всех функций: «нет данных» = nil, никогда 0 и никогда ∞ (правка П1
// вердикта: ноль — только фактический ноль). Пороги приходят из Thresholds,
// дефолты — в config.go; здесь только арифметика, без БД и без IO.
package main

// Надёжность конверсии: пороги достаточности выборки (П5 вердикта).
const (
	ReliabilityOK  = "ok"  // открытий достаточно (≥ conv_low_reliability_opens)
	ReliabilityLow = "low" // «низкая достоверность»: min ≤ открытий < high — вердиктов не даём
)

// Conversions — конверсии воронки за окно 7д из сумм (не из готовых дневных полей:
// окно консолидируется на нашей стороне, чтобы н/д-логика была нашей).
//
// funnelDays == nil → воронка карточку в окне не покрывает — все значения nil.
// Знаменатели — суммы воронки: заказы = ВСЕ заказанные шт. (вкл. отменённые),
// что ≠ orders_total (is_cancel=false) — семантики не смешивать (вердикт С1-ii).
// Достоверность: открытий мало → «низкая достоверность», вердикты по конверсиям
// на такой выборке не выдаются (дерево гипотез это учитывает).
func Conversions(opens, carts, orders int64, funnelDays *int, th *ThresholdsConfig) (openCart, cartOrder *float64, reliability *string) {
	if funnelDays == nil {
		return nil, nil, nil
	}
	if opens > 0 {
		v := 100 * float64(carts) / float64(opens)
		openCart = &v
	}
	if carts > 0 {
		v := 100 * float64(orders) / float64(carts)
		cartOrder = &v
	}
	switch {
	case opens >= int64(th.ConvLowReliabilityOpens):
		reliability = strPtr(ReliabilityOK)
	case opens >= int64(th.ConvMinOpens):
		reliability = strPtr(ReliabilityLow)
	}
	return openCart, cartOrder, reliability
}

// Buyout — доля выкупа среди ЗАВЕРШЁННЫХ заказов за окно 14д:
// 100 × buyout / (buyout + cancel) — семантика WB buyoutPercent «без учёта
// доставляемых» (живая сверка 5/5 строк; НЕ buyout/order — та даёт 3,7% против 25%).
//
// Гард orderCount ≥ minOrders (презентация ОЭК: «от 50 заказов»); без завершённых
// (buyout+cancel = 0) — тоже nil. Любой nil → окно не покрывает.
func Buyout(orders, buyouts, cancels *int64, minOrders int) *float64 {
	if orders == nil || buyouts == nil || cancels == nil || *orders < int64(minOrders) {
		return nil
	}
	done := *buyouts + *cancels
	if done <= 0 {
		return nil
	}
	v := 100 * float64(*buyouts) / float64(done)
	return &v
}

// OrdersRate — темп заказов/день за окно 7д (воронка = спрос, вкл. отменённые —
// вердикт С6: источник ОДИН, это воронка). Деление на полное окно 7д: для карточек
// младше окна темп занижается → days_left завышается → fast_sell консервативнее.
func OrdersRate(orders7d *int64, funnelDays *int, windowDays int) *float64 {
	if orders7d == nil || funnelDays == nil || windowDays <= 0 {
		return nil
	}
	v := float64(*orders7d) / float64(windowDays)
	return &v
}

// StockDaysLeft — запас в днях: остаток/темп. Темп 0 или нет данных → nil
// (не 0 и не ∞ — вердикт С6). Производная снапшота: помечается «as-of» в отчёте.
func StockDaysLeft(stock *int64, rate *float64) *float64 {
	if stock == nil || rate == nil || *rate <= 0 {
		return nil
	}
	v := float64(*stock) / *rate
	return &v
}

// Priority — динамический приоритет презентации ОЭК:
//
//	P1 — нет заказов при значимом остатке ИЛИ критическая ошибка карточки
//	     (скрыта из каталога / критичное наименование); ускоренная эскалация;
//	P2 — стандартная диагностика 3+ дней;
//	P3 — данных воронки нет (funnelDays == nil): наблюдение и пересчёт.
//
// p1Significant == nil (нет оценки стоимости остатка) не блокирует P1:
// критическая ошибка остаётся P1 и без денег.
func Priority(p1Significant *bool, criticalCardErr bool, funnelDays *int) string {
	if criticalCardErr || (p1Significant != nil && *p1Significant) {
		return "P1"
	}
	if funnelDays == nil {
		return "P3"
	}
	return "P2"
}
