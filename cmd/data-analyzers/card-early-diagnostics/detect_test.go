// detect_test.go — тесты чистых функций детекции и дерева гипотез (без БД).
package main

import "testing"

func TestParseDate(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"2026-10-28", "2026-10-28", true},
		{"2026-10-28T18:08:11+03:00", "2026-10-28", true},
		{"2026-10-28 18:08:11", "2026-10-28", true},
		{"0001-01-01T00:00:00", "", false}, // фантом 1С
		{"1999-12-31", "", false},          // до 2000 — мусор
		{"", "", false},                    // пусто
		{"2026-1-1", "", false},            // не канонический формат
	}
	for _, c := range cases {
		got, ok := parseDate(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("parseDate(%q) = (%q,%v), want (%q,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSalesStartCascade(t *testing.T) {
	// Остаток WB (FBO) — первый и единственный остаточный источник (v2.0:
	// товарный отчёт вырезан — считает весь товар вкл. склад продавца, правило FBO).
	got, src := SalesStartCascade("2026-10-12", "2026-10-15", "2026-09-01")
	if got != "2026-10-12" || src != "stocks" {
		t.Errorf("stocks первый: %q/%q", got, src)
	}
	got, src = SalesStartCascade("2026-10-15", "", "2026-09-01")
	if got != "2026-10-15" || src != "stocks" {
		t.Errorf("stocks один: %q/%q", got, src)
	}
	// Остатков нет → деградация к первому показу, затем созданию.
	got, src = SalesStartCascade("0001-01-01", "2026-10-10", "2026-09-01")
	if got != "2026-10-10" || src != "funnel_open" {
		t.Errorf("фантом stocks должен быть пропущен: %q/%q", got, src)
	}
	// Показ раньше остатков НЕ перетягивает якорь (открытие ≠ доступность).
	got, src = SalesStartCascade("", "2026-10-01", "2026-09-07T14:26:05Z")
	if got != "2026-10-01" || src != "funnel_open" {
		t.Errorf("funnel без остатков — якорь: %q/%q", got, src)
	}
	got, src = SalesStartCascade("", "", "2026-09-07T14:26:05Z")
	if got != "2026-09-07" || src != "cards_created" {
		t.Errorf("created_at не последний: %q/%q", got, src)
	}
	if got, _ := SalesStartCascade("", "", ""); got != "" {
		t.Errorf("пустой каскад должен давать пустой якорь, got %q", got)
	}
}

func TestFullDaysNoOrders(t *testing.T) {
	const today = "2026-11-09"
	cases := []struct {
		name       string
		lastOrder  string
		salesStart string
		want       int
	}{
		{"заказ сегодня", today, "2026-10-28", 0},
		{"заказ вчера", "2026-11-08", "2026-10-28", 0},
		{"заказ позавчера", "2026-11-07", "2026-10-28", 1},
		{"заказ 4 дня назад", "2026-11-05", "2026-10-28", 3},
		{"нет заказов, старт вчера", "", "2026-11-08", 0},
		{"нет заказов, старт позавчера", "", "2026-11-07", 1},
		{"нет заказов, старт 4 дня назад", "", "2026-11-05", 3},
		{"нет заказов и старта", "", "", 0},
		{"заказ позже старта — якорь заказ", "2026-11-01", "2026-10-01", 7},
	}
	for _, c := range cases {
		if got := FullDaysNoOrders(today, c.lastOrder, c.salesStart); got != c.want {
			t.Errorf("%s: FullDaysNoOrders(%q,%q) = %d, want %d", c.name, c.lastOrder, c.salesStart, got, c.want)
		}
	}
}

func testWatch() WatchConfig {
	return WatchConfig{
		NoOrdersDays:       3,
		SlowStartMaxOrders: 2,
		StallDays:          3,
		IncludePreSales:    false,
	}
}

func TestClassifySignal(t *testing.T) {
	w := testWatch()

	// Новая без заказов: старт 5 дней назад → 3 полных дня → сигнал.
	if got := ClassifySignal("2026-11-04", 3, 50, 0, &w); got != SignalSlowStart {
		t.Errorf("newcard_zero: got %q", got)
	}
	// Меньше порога — не флагуем.
	if got := ClassifySignal("2026-11-05", 2, 50, 0, &w); got != "" {
		t.Errorf("ниже порога: got %q", got)
	}
	// Стоп: 12 заказов за жизнь (разгон была), тишина 5 дней → stall.
	if got := ClassifySignal("2026-10-01", 5, 50, 12, &w); got != SignalStall {
		t.Errorf("stall: got %q", got)
	}
	// Товара нет в наличии — отсутствие заказов не контент-проблема.
	if got := ClassifySignal("2026-11-01", 5, 0, 0, &w); got != "" {
		t.Errorf("stock=0: got %q", got)
	}
	// 1-2 заказа за жизнь — тоже slow_start («продалось чуть-чуть и умерло»).
	if got := ClassifySignal("2026-11-01", 5, 50, 2, &w); got != SignalSlowStart {
		t.Errorf("лёгкий старт: got %q", got)
	}
	// Свежесть коллекции ограничивается allowed_years на уровне популяции (SQL),
	// не здесь: старый старт с живым остатком флагуется как есть.
	if got := ClassifySignal("2026-05-01", 100, 50, 0, &w); got != SignalSlowStart {
		t.Errorf("старый старт без возрастного фильтра: got %q, want newcard_zero", got)
	}
	// Якоря нет: pre_sales только при IncludePreSales.
	if got := ClassifySignal("", 0, 0, 0, &w); got != "" {
		t.Errorf("pre_sales выключен: got %q", got)
	}
	wPre := w
	wPre.IncludePreSales = true
	if got := ClassifySignal("", 0, 0, 0, &wPre); got != SignalPreSales {
		t.Errorf("pre_sales включён: got %q", got)
	}
}

func TestAllowedYearsNormalization(t *testing.T) {
	cfg := defaultConfig()
	cfg.Watch.AllowedYears = []int{2026, 25, 2027}
	cfg.applyDefaults()
	got := cfg.Watch.AllowedYears
	want := []int{26, 25, 27}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("нормализация годов: got %v, want %v", got, want)
		}
	}
}

func TestTitleChecks(t *testing.T) {
	th := ThresholdsConfig{TitleLenCritical: 20, TitleLenWarning: 25}

	// Кейс гендира: «Ботинки» == предмет, однословное, 7 символов.
	if !TitleBad("Ботинки", "Ботинки", &th) {
		t.Error("«Ботинки» должен быть критичным")
	}
	if !TitleBad("Кроссовки", "Кроссовки", &th) {
		t.Error("совпадение с предметом — критично независимо от длины")
	}
	if !TitleBad("Сапоги зимние", "Сапоги", &th) {
		t.Error("двухсловное короче 20 — критично")
	}
	if TitleBad("Ботинки зимние для мальчика Memo", "Ботинки", &th) {
		t.Error("нормальное наименование не должно быть критичным")
	}
	if !TitleShort("Ботинки зимние kid", &th) {
		t.Error("20-24 символа — short")
	}
	if TitleShort("Ботинки зимние для мальчика", &th) {
		t.Error(">=25 символов — не short")
	}
	if got := titleWordCount("  Ботинки  зимние "); got != 2 {
		t.Errorf("titleWordCount = %d, want 2", got)
	}
	if !titleEqSubject("Ботинки ", "Ботинки") {
		t.Error("eqSubject должен триммить пробелы")
	}
}

func TestTopHypothesis(t *testing.T) {
	yes, no := true, false
	low, ok := 0.3, 0.9
	cases := []struct {
		name string
		h    Hypothesis
		want string
	}{
		{"pre_sales", Hypothesis{Signal: SignalPreSales}, HypoPresales},
		{"скрыта", Hypothesis{Signal: SignalSlowStart, IsShadowed: &yes}, HypoShadowed},
		{"нет видимости", Hypothesis{Signal: SignalSlowStart, Opens7d: 0, Campaigns: 0}, HypoNoVisibility},
		{"кампания без показов", Hypothesis{Signal: SignalStall, Opens7d: 0, Campaigns: 2}, HypoPromoBroken},
		{"наименование", Hypothesis{Signal: SignalSlowStart, Opens7d: 98, Carts7d: 0, TitleBad: true}, HypoNaming},
		{"контент", Hypothesis{Signal: SignalSlowStart, Opens7d: 50, Carts7d: 0, TitleBad: false}, HypoContent},
		{"конверсия корзина→заказ ниже нормы", Hypothesis{Signal: SignalStall, Opens7d: 300, Carts7d: 40, ConvCartOrderLow: true}, HypoConvCartOrder},
		{"конверсия открытие→корзина ниже нормы", Hypothesis{Signal: SignalStall, Opens7d: 300, Carts7d: 20, ConvOpenCartLow: true}, HypoConvOpenCart},
		{"размерный ряд", Hypothesis{Signal: SignalStall, Opens7d: 30, Carts7d: 4, SizesAvailLow: true}, HypoSizes},
		{"конверсия", Hypothesis{Signal: SignalStall, Opens7d: 30, Carts7d: 4}, HypoConversion},
	}
	for _, c := range cases {
		if code, _ := TopHypothesis(c.h); code != c.want {
			t.Errorf("%s: got %q, want %q", c.name, code, c.want)
		}
	}
	// Скрытость приоритетнее видимости; nodata по тени не мешает остальным веткам.
	if code, _ := TopHypothesis(Hypothesis{Signal: SignalSlowStart, IsShadowed: &no, Opens7d: 0}); code != HypoNoVisibility {
		t.Errorf("is_shadowed=false не должен блокировать видимость: %q", code)
	}
	_ = low
	_ = ok
}

func TestEnrichRowGeneralDirectorCase(t *testing.T) {
	// Контрольный кейс гендира: карточка 1536932431 «Ботинки», показы с 28.10
	// (98 открытий), 0 корзин, 61 шт на складах WB (FBO), ряд 5/6.
	cfg := defaultConfig()
	const today = "2026-11-09"
	start := "2026-10-28"
	supply := "2026-10-23"
	statusAccepted := 5
	raw := rawRow{
		NmID: 1536932431, Article: "32616702", Title: "Ботинки", Subject: "Ботинки",
		Category1C: "Обувь", Season1C: "Осень-Зима", NameIM: "Ботинки зимние детские",
		CardCreated: "2026-09-07T14:26:05Z",
		FirstStock:  &start, Opens7d: 98, Carts7d: 0, PhotoCount: 8, CharCount: 10,
		Orders7d: int64Ptr(0), FunnelDays: intPtr(7), CancelsTotal: 3,
		StockQty: int64Ptr(61), StockSizes: intPtr(5), SizesTotal: intPtr(6),
		// Товарный отчёт живее и шире (90 шт) — с v2.0 НЕ влияет на остаток
		// (периметр продавца, диагностика только).
		PortalQty: int64Ptr(90), StockValue: int64Ptr(300000), PortalAvail: "nonLiquid",
		LastSupplyDate: &supply, LastSupplyStatus: &statusAccepted,
		Campaigns: 0,
	}
	r := EnrichRow(raw, cfg, today)
	if r == nil {
		t.Fatal("кейс гендира обязан попадать в вотчлист")
	}
	if r.Signal != SignalSlowStart {
		t.Errorf("signal = %q, want slow_start", r.Signal)
	}
	if r.SalesStart != "2026-10-28" || r.AnchorSource != "stocks" {
		t.Errorf("якорь = %q/%q, want 2026-10-28/stocks", r.SalesStart, r.AnchorSource)
	}
	if r.WBStockTotal == nil || *r.WBStockTotal != 61 {
		t.Errorf("остаток = склады WB (61), товарный отчёт (90) игнорируется, got %v", r.WBStockTotal)
	}
	if r.SizesAvailPct == nil || *r.SizesAvailPct < 83.3 || *r.SizesAvailPct > 83.4 {
		t.Errorf("доступно размеров = 5/6 ≈ 83.3%%, got %v", r.SizesAvailPct)
	}
	if r.CancelsTotal != 3 {
		t.Errorf("отменённых = 3, got %d", r.CancelsTotal)
	}
	if r.LastSupplyDate == nil || *r.LastSupplyDate != "2026-10-23" || r.LastSupplyStatus == nil || *r.LastSupplyStatus != 5 {
		t.Errorf("последняя поставка = 2026-10-23/принято(5), got %v/%v", r.LastSupplyDate, r.LastSupplyStatus)
	}
	if r.HypoCode != HypoNaming {
		t.Errorf("гипотеза = %q (%s), want naming — цена не первая!", r.HypoCode, r.TopHypothesis)
	}
	// v1.1: воронка есть (98 открытий — «низкая достоверность»), корзин 0 →
	// конверсия 0% показывается, но вердиктом не становится; выкуп — н/д (гард 50);
	// критичное наименование → приоритет P1.
	if r.ConvOpenCart == nil || *r.ConvOpenCart != 0 {
		t.Errorf("конверсия откр→корз должна быть 0.0 (не н/д), got %v", r.ConvOpenCart)
	}
	if r.ConvReliability == nil || *r.ConvReliability != ReliabilityLow {
		t.Errorf("98 открытий = низкая достоверность, got %v", r.ConvReliability)
	}
	if r.BuyoutPct != nil {
		t.Errorf("выкуп при 0 заказов окна — н/д, got %v", r.BuyoutPct)
	}
	if r.Priority != "P1" {
		t.Errorf("критичная ошибка наименования → P1, got %q", r.Priority)
	}
}

func TestEnrichRowStockCascade(t *testing.T) {
	cfg := defaultConfig()
	const today = "2026-11-09"
	start := "2026-11-05" // стартовый день 05 → тишина 06,07,08 = ровно 3 полных дня
	// 12 заказов за жизнь (разгон была) → stall, не slow_start. Ряд 4/6 (67% ≥ 51%
	// — проходит критерий входа v2.0 по карточке WB).
	raw := rawRow{
		NmID: 1, Article: "32600001", Title: "Кроссовки детские PLAYToday", Subject: "Кроссовки",
		FirstStock: &start, StockQty: int64Ptr(120), StockSizes: intPtr(4), SizesTotal: intPtr(6), OrdersTotal: 12,
		FunnelDays: intPtr(7), Orders7d: int64Ptr(0),
	}
	r := EnrichRow(raw, cfg, today)
	if r == nil {
		t.Fatal("3 полных дня без заказов при остатке — должен флаговаться")
	}
	if r.Signal != SignalStall {
		t.Errorf("signal = %q, want stall (12 заказов за жизнь)", r.Signal)
	}
	if r.AnchorSource != "stocks" || r.SalesStart != "2026-11-05" {
		t.Errorf("якорь = %q/%q, want stocks/2026-11-05", r.AnchorSource, r.SalesStart)
	}
	if r.FullDays != 3 {
		t.Errorf("fullDays = %d, want 3", r.FullDays)
	}
	if r.SizesAvailPct == nil || *r.SizesAvailPct < 66.6 || *r.SizesAvailPct > 66.7 {
		t.Errorf("доступно размеров = %v, want 66.7", r.SizesAvailPct)
	}
	if r.HypoCode != HypoNoVisibility {
		t.Errorf("opens=0 и кампаний нет → no_visibility, got %q", r.HypoCode)
	}
	if r.Priority != "P2" {
		t.Errorf("стандартная диагностика без ошибок → P2, got %q", r.Priority)
	}
}

// TestEnrichRowStockValueWB — «Держит ₽ WB» и приоритет P1 по нему (правки 29.11):
// произведение двух сырьёв одного WB-периметра; P1 больше не считается по оценке
// товарного отчёта (invalidData-строки слепы на половину денег среза).
func TestEnrichRowStockValueWB(t *testing.T) {
	cfg := defaultConfig()
	const today = "2026-11-09"
	start := "2026-11-05" // 3 полных дня тишины → slow_start

	withPrice := rawRow{
		NmID: 1, Article: "32600010", Title: "Куртка детская тёплая", Subject: "Куртки",
		FirstStock: &start, StockQty: int64Ptr(61), FunnelDays: intPtr(7),
		PriceWB: floatPtr(25000),
	}
	r := EnrichRow(withPrice, cfg, today)
	if r == nil {
		t.Fatal("тишина 3 дня при остатке — slow_start, строка обязана быть")
	}
	if r.StockValueWB == nil || *r.StockValueWB != 1525000 {
		t.Errorf("Держит ₽ WB = %v, want 1525000 (61 × 25000)", r.StockValueWB)
	}
	if r.P1Significant == nil || !*r.P1Significant {
		t.Errorf("1,5 млн ≥ порога 1 млн → значимый остаток, got %v", r.P1Significant)
	}
	if r.Priority != "P1" {
		t.Errorf("значимый остаток → P1, got %q", r.Priority)
	}

	// Нет цены → н/д: значимость не назначается даже при большой оценке
	// товарного отчёта — P1 считается только по «Держит ₽ WB».
	noPrice := withPrice
	noPrice.NmID = 2
	noPrice.PriceWB = nil
	noPrice.StockValue = int64Ptr(5000000)
	r2 := EnrichRow(noPrice, cfg, today)
	if r2 == nil {
		t.Fatal("строка без цены остаётся в вотчлисте")
	}
	if r2.StockValueWB != nil {
		t.Errorf("нет цены → Держит ₽ WB = н/д, got %v", *r2.StockValueWB)
	}
	if r2.P1Significant != nil {
		t.Errorf("нет цены → значимость н/д, got %v", *r2.P1Significant)
	}
	if r2.Priority != "P2" {
		t.Errorf("без значимого остатка и критичных ошибок → P2, got %q", r2.Priority)
	}
}

// TestEnrichRowMinSizesRatioGate — критерий входа презентации ОЭК (≥51% размеров
// карточки WB): выбитый ряд не мониторим как «нет заказов»; н/д-ряд входа не блокирует.
func TestEnrichRowMinSizesRatioGate(t *testing.T) {
	cfg := defaultConfig()
	const today = "2026-11-09"
	start := "2026-11-05"
	mk := func(sizesWB *int) *Row {
		return EnrichRow(rawRow{
			NmID: 9, Article: "32600009", Title: "Ботинки зимние для мальчика", Subject: "Ботинки",
			FirstStock: &start, StockQty: int64Ptr(30), StockSizes: sizesWB,
			SizesTotal: intPtr(6),
		}, cfg, today)
	}
	if r := mk(intPtr(3)); r != nil { // 3/6 = 50% < 51%
		t.Errorf("ряд 3/6 ниже критерия входа 51%% — не должен попасть в срез, got %+v", r.NmID)
	}
	if r := mk(intPtr(4)); r == nil { // 4/6 = 67% ≥ 51%
		t.Error("ряд 4/6 проходит критерий входа")
	}
	if r := mk(nil); r == nil { // н/д-ряд — не вина товара
		t.Error("н/д-ряд не должен блокировать вход")
	}
}

// TestEnrichRowSignalFilter — режим популяции (семаудит kb/24, С4): signals=[slow_start]
// отсекает stall/pre_sales до любых расчётов; пустой Signals = все (совместимость).
func TestEnrichRowSignalFilter(t *testing.T) {
	cfg := defaultConfig()
	const today = "2026-11-09"
	start := "2026-11-05"
	mk := func(ordersTotal int64) *Row {
		return EnrichRow(rawRow{
			NmID: 7, Article: "32600007", Title: "Ботинки зимние для мальчика", Subject: "Ботинки",
			FirstStock: &start, StockQty: int64Ptr(30), OrdersTotal: ordersTotal,
			StockSizes: intPtr(4), SizesTotal: intPtr(6),
		}, cfg, today)
	}

	// Дефолт (Signals пуст) — оба сигнала проходят: регресс совместимости.
	if r := mk(0); r == nil || r.Signal != SignalSlowStart {
		t.Errorf("дефолт: slow_start должен проходить, got %v", r)
	}
	if r := mk(12); r == nil || r.Signal != SignalStall {
		t.Errorf("дефолт: stall должен проходить, got %v", r)
	}

	// slow-start-only: stall отсекается до расчётов.
	cfg.Watch.Signals = []string{SignalSlowStart}
	if r := mk(0); r == nil || r.Signal != SignalSlowStart {
		t.Errorf("slow-only: slow_start должен проходить, got %v", r)
	}
	if r := mk(12); r != nil {
		t.Errorf("slow-only: stall не должен попадать в срез, got %+v", r.NmID)
	}

	// pre_sales тоже фильтруется: якоря нет, IncludePreSales включён.
	cfg.Watch.IncludePreSales = true
	if r := EnrichRow(rawRow{NmID: 8, Article: "32600008"}, cfg, today); r != nil {
		t.Errorf("slow-only: pre_sales не должен попадать в срез, got %+v", r.NmID)
	}
}

// TestEnrichRowFBOOnly — правило FBO 29.11 22:10 (регресс кейса 739089127):
// остаток склада продавца не учитывается НИ ПРИ КАКИХ обстоятельствах —
// карточка с FBO=0 выпадает из мониторинга, даже если товарный отчёт живой
// (раньше каскад stocks→whr→портал вытягивал такие строки в срез:
// 290 из 450 карточек среза 29.11 были ФБС-хвостами).
func TestEnrichRowFBOOnly(t *testing.T) {
	cfg := defaultConfig()
	const today = "2026-11-09"
	start := "2026-11-02"
	base := rawRow{
		NmID: 739089127, Article: "32600002", Title: "Сандалии детские", Subject: "Сандалии",
		FirstStock: &start, OrdersTotal: 1,
		StockSizes: intPtr(2), SizesTotal: intPtr(3), // 2/3 = 67% ≥ 51% — гард ряда проходит
	}
	// FBO=0 при живом товарном отчёте (45 шт, весь товар) — НЕ мониторим.
	fboZero := base
	fboZero.StockQty = int64Ptr(0)
	if r := EnrichRow(fboZero, cfg, today); r != nil {
		t.Errorf("FBO=0: карточка вне мониторинга (правило FBO), got %+v", r.NmID)
	}
	// Строк stocks нет вовсе — тоже вне мониторинга.
	fboNil := base
	fboNil.StockQty = nil
	if r := EnrichRow(fboNil, cfg, today); r != nil {
		t.Errorf("FBO н/д: карточка вне мониторинга, got %+v", r.NmID)
	}
	// Живой FBO — мониторим (контроль направления правила).
	fboAlive := base
	fboAlive.StockQty = int64Ptr(45)
	r := EnrichRow(fboAlive, cfg, today)
	if r == nil {
		t.Fatal("живой FBO при тишине 3+ дней — обязан флаговаться")
	}
	if r.WBStockTotal == nil || *r.WBStockTotal != 45 {
		t.Errorf("остаток = %v, want 45 (склады WB)", r.WBStockTotal)
	}
}

// TestEnrichRowPriceBlock — ценовой контекст v2.1/v2.2 (kb/27 + терминология
// 30.11): колонки только сырьевые; «Цена WB менялась 14д» и «Переоценка ОЭК
// 14д» = факты сравнения срезов, «нет точки −14д» = н/д (не «нет»); отсутствие
// цены ОЭК не влияет на вход в срез.
func TestEnrichRowPriceBlock(t *testing.T) {
	cfg := defaultConfig()
	const today = "2026-11-29"
	start := "2026-11-18"
	base := rawRow{
		NmID: 749626137, Article: "12614032", Title: "Набор для новорожденных", Subject: "Комплекты",
		FirstStock: &start, OrdersTotal: 0,
		StockQty: int64Ptr(580), StockSizes: intPtr(2), SizesTotal: intPtr(2),
		// Живой curl-пример 29.11 (сверка ручки «Цены и скидки» с витриной):
		PriceWB: floatPtr(5817.57), PriceClubWB: floatPtr(5643.04),
		DiscountPct: intPtr(39), PriceOEK: floatPtr(5817),
		PricePrev: floatPtr(5817.57), PriceOEKPrev: floatPtr(5817),
	}
	r := EnrichRow(base, cfg, today)
	if r == nil {
		t.Fatal("карточка обязана попасть в срез")
	}
	if r.PriceWB == nil || *r.PriceWB != 5817.57 {
		t.Errorf("Цена WB = %v, want 5817.57", r.PriceWB)
	}
	if r.PriceClubWB == nil || *r.PriceClubWB != 5643.04 {
		t.Errorf("Цена Клуб WB = %v, want 5643.04", r.PriceClubWB)
	}
	if r.DiscountPct == nil || *r.DiscountPct != 39 {
		t.Errorf("Скидка %% = %v, want 39", r.DiscountPct)
	}
	if r.PriceOEK == nil || *r.PriceOEK != 5817 {
		t.Errorf("Цена ОЭК = %v, want 5817", r.PriceOEK)
	}
	if r.PriceChanged14d == nil || *r.PriceChanged14d {
		t.Errorf("Цена WB менялась 14д = %v, want false (цена не менялась)", r.PriceChanged14d)
	}
	if r.OekReval14d == nil || *r.OekReval14d {
		t.Errorf("Переоценка ОЭК 14д = %v, want false (цена ОЭК не менялась)", r.OekReval14d)
	}

	// Цена WB менялась: срез −14д отличается.
	reraised := base
	reraised.PricePrev = floatPtr(6200)
	if r := EnrichRow(reraised, cfg, today); r.PriceChanged14d == nil || !*r.PriceChanged14d {
		t.Errorf("Цена WB менялась 14д = %v, want true (цена менялась)", r.PriceChanged14d)
	}

	// Переоценка 1С: базовая цена ОЭК в срезе −14д отличается (термин 30.11 —
	// независимо от витринной цены WB).
	oekReval := base
	oekReval.PriceOEKPrev = floatPtr(6200)
	if r := EnrichRow(oekReval, cfg, today); r.OekReval14d == nil || !*r.OekReval14d {
		t.Errorf("Переоценка ОЭК 14д = %v, want true (базовая цена менялась)", r.OekReval14d)
	}

	// Нет точки −14д (молодая цена) — н/д, а не «нет» (обе колонки).
	noPrev := base
	noPrev.PricePrev = nil
	noPrev.PriceOEKPrev = nil
	r = EnrichRow(noPrev, cfg, today)
	if r.PriceChanged14d != nil {
		t.Errorf("Цена WB менялась 14д = %v, want nil (н/д)", r.PriceChanged14d)
	}
	if r.OekReval14d != nil {
		t.Errorf("Переоценка ОЭК 14д = %v, want nil (н/д)", r.OekReval14d)
	}

	// Нет цены ОЭК — обе колонки ОЭК н/д, карточка в срезе.
	noOek := base
	noOek.PriceOEK = nil
	r = EnrichRow(noOek, cfg, today)
	if r == nil || r.PriceOEK != nil {
		t.Errorf("нет типа ОЭК: карточка в срезе, Цена ОЭК = н/д; got %+v", r)
	}
	if r.OekReval14d != nil {
		t.Errorf("Переоценка ОЭК 14д = %v, want nil (нет цены ОЭК)", r.OekReval14d)
	}

	// «Держит ₽ WB» по-прежнему от той же цены: 580 × 5817.57 = 3 374 190.
	if r.StockValueWB == nil || *r.StockValueWB != 3374191 {
		t.Errorf("Держит ₽ WB = %v, want 3374191 (580×5817,57 → Round)", derefI64(r.StockValueWB))
	}
}

func derefI64(v *int64) int64 {
	if v == nil {
		return -1
	}
	return *v
}
