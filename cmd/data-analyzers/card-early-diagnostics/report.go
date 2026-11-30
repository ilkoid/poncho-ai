// report.go — экспорт вотчлиста в XLSX (excelize/v2), стилевая машина collection-readiness.
//
// Лист «Вотчлист»: только карточки по критериям гендира (нет заказов N полных дней).
// Подсветка: дней без заказов 3-4 янтарь / 5-6 оранж / 7+ красный; сработавшие триггеры
// (наименование, фото, размерный ряд, скрытость) — точечно. Лист «7+ дней» — кандидаты
// на эскалацию. Лист «Сводка» — raw counts. Лист «Легенда» — свотчи теми же стилями.
//
// Политика ошибок рендера: вызовы excelize с аргументами, валидными по построению
// (имена листов/ячеек — константы или CoordinatesToCellName), ошибок не дают —
// возврат сознательно погашен присваиванием в «_» (явное игнорирование, errcheck).
// Проверяются SaveAs, AutoFilter и вызовы с внешними данными (гиперссылка, картинка).
package main

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/xuri/excelize/v2"
)

// column описывает одну колонку отчёта.
type column struct {
	header string
	width  float64
	value  func(r *Row) interface{}
}

// reportColumns — порядок и содержание колонок: сначала идентификация (фильтры
// xlsx: категория 1С, предмет WB, артикул, nmID, наименование, сезон), затем
// параметры продаж, затем влияющие факторы. Порядок — в коде (смена = правка здесь).
// v2.0 (бэклог kb/26, Б5): из рендера ушли тех-колонки (последний заказ, дни
// воронки, контент-количества, значимость) — они остаются в таблице среза;
// ряд и поставка — периметр WB (FBO).
var reportColumns = []column{
	{"Фото", 14.3, func(r *Row) interface{} { return "" }}, // миниатюра встраивается отдельно
	{"№", 5, func(r *Row) interface{} { return 0 }},        // заполняется номером строки
	{"Категория 1С", 22, func(r *Row) interface{} { return r.Category1C }},
	{"Предмет WB", 16, func(r *Row) interface{} { return r.SubjectWB }},
	{"Артикул", 12, func(r *Row) interface{} { return r.Article1C }},
	{"nmID", 14, func(r *Row) interface{} { return r.NmID }},
	{"Наименование WB", 30, func(r *Row) interface{} { return r.TitleWB }},
	{"Сезон 1С", 14, func(r *Row) interface{} { return r.Season1C }},
	{"Начало продаж", 13, func(r *Row) interface{} { return r.SalesStart }},
	{"Якорь", 15, func(r *Row) interface{} { return r.AnchorSourceRu() }},
	{"Дней без заказов", 10, func(r *Row) interface{} { return r.FullDays }},
	{"Сигнал", 20, func(r *Row) interface{} { return r.SignalRu() }},
	{"Заказов всего", 9, func(r *Row) interface{} { return r.OrdersTotal }},
	{"Отменённых", 9, func(r *Row) interface{} { return r.CancelsTotal }},
	{"Открытия 7д", 9, func(r *Row) interface{} { return r.Opens7d }},
	{"Корзины 7д", 9, func(r *Row) interface{} { return r.Carts7d }},
	{"Откр→Корз %", 9, func(r *Row) interface{} { return pctCell(r.ConvOpenCart) }},
	{"Корз→Зак %", 9, func(r *Row) interface{} { return pctCell(r.ConvCartOrder) }},
	{"Достоверн.", 10, func(r *Row) interface{} { return reliabilityRu(r.ConvReliability) }},
	{"Выкуп %", 8, func(r *Row) interface{} { return pctCell(r.BuyoutPct) }},
	{"Заказов 14д", 8, func(r *Row) interface{} { return int64Cell(r.BuyoutOrders) }},
	{"Скрыта", 8, func(r *Row) interface{} { return shadowCell(r) }},
	{"Рейтинг 0-10", 9, func(r *Row) interface{} { return ratingCell(r) }},
	{"Отзывов (группа)", 9, func(r *Row) interface{} { return r.Feedbacks }},
	{"Вопросов", 8, func(r *Row) interface{} { return r.Questions }},
	{"Наименование 1С", 30, func(r *Row) interface{} { return r.NameIM1C }},
	{"Остаток WB", 9, func(r *Row) interface{} { return int64Cell(r.WBStockTotal) }},
	{"Размеров WB", 9, func(r *Row) interface{} { return intCell(r.SizesWB) }},
	{"Размеров всего", 9, func(r *Row) interface{} { return intCell(r.SizesTotal) }},
	{"Доступно разм. %", 9, func(r *Row) interface{} { return pctCell(r.SizesAvailPct) }},
	{"Посл. поставка", 10, func(r *Row) interface{} { return dateCell(r.LastSupplyDate) }},
	{"Статус поставки", 12, func(r *Row) interface{} { return supplyStatusRu(r.LastSupplyStatus) }},
	{"Доступность", 18, func(r *Row) interface{} { return availabilityRu(r.StockAvail) }},
	{"Кампаний", 8, func(r *Row) interface{} { return r.Campaigns }},
	{"Позиция в поиске", 9, func(r *Row) interface{} { return pctCell(r.SearchAvgPos) }},
	{"Темп зак/д", 8, func(r *Row) interface{} { return pctCell(r.OrdersRate) }},
	{"Запас дней", 8, func(r *Row) interface{} { return pctCell(r.DaysLeft) }},
	{"Риск распродажи", 9, func(r *Row) interface{} { return triCell(r.FastSellRisk) }},
	{"Держит ₽ WB", 12, func(r *Row) interface{} { return int64Cell(r.StockValueWB) }},
	{"Остаток ₽ розн.", 11, func(r *Row) interface{} { return int64Cell(r.StockValue) }},
	{"Цена WB", 10, func(r *Row) interface{} { return priceCell(r.PriceWB) }},
	{"Цена Клуб WB", 11, func(r *Row) interface{} { return priceCell(r.PriceClubWB) }},
	{"Скидка %", 8, func(r *Row) interface{} { return intCell(r.DiscountPct) }},
	{"Цена ОЭК", 10, func(r *Row) interface{} { return priceCell(r.PriceOEK) }},
	{"Цена WB менялась 14д", 11, func(r *Row) interface{} { return triCell(r.PriceChanged14d) }},
	{"Переоценка ОЭК 14д", 11, func(r *Row) interface{} { return triCell(r.OekReval14d) }},
	{"Приоритет", 8, func(r *Row) interface{} { return r.Priority }},
	{"Главная гипотеза", 44, func(r *Row) interface{} { return r.TopHypothesis }},
	{"Ссылка на фото", 10, func(r *Row) interface{} { return "" }}, // hyperlink ставится отдельно
}

// slowStartExcludedHeaders — колонки, вырожденные для популяции slow start
// (семаудит kb/24, вердикт С1-С3, живой срез 29.11): «Сигнал» — константа режима;
// выкуп недостижим (гард ≥50 заказов за 14д при ≤2 за жизнь; max buyout_orders
// в срезе = 7); темп/запас/риск-распродажи при темпе ≈0 решений не несут
// (fast_sell у 0,6% — артефакты микро-остатка); вопросы пограничны (1,9% строк).
// «Отзывов (группа)» остаётся: 43% строк с историей работающих сестёр imt-группы.
var slowStartExcludedHeaders = map[string]bool{
	"Сигнал":          true,
	"Выкуп %":         true,
	"Заказов 14д":     true,
	"Темп зак/д":      true,
	"Запас дней":      true,
	"Риск распродажи": true,
	"Вопросов":        true,
}

// activeReportColumns — набор колонок по режиму: полный = мастер-список,
// slow-start-only = без вырожденных. Таблица среза при этом остаётся
// 47-колоночной (исключение — только слой xlsx).
func activeReportColumns(cfg *Config) []column {
	if !cfg.Watch.SlowStartOnly() {
		return reportColumns
	}
	out := make([]column, 0, len(reportColumns))
	for _, c := range reportColumns {
		if !slowStartExcludedHeaders[c.header] {
			out = append(out, c)
		}
	}
	return out
}

func shadowCell(r *Row) string {
	if r.IsShadowed == nil {
		return "н/д"
	}
	if *r.IsShadowed {
		return "ДА"
	}
	return ""
}

func ratingCell(r *Row) interface{} {
	if r.CardRating == nil {
		return "н/д"
	}
	return *r.CardRating
}

func int64Cell(v *int64) interface{} {
	if v == nil {
		return "н/д"
	}
	return *v
}

func intCell(v *int) interface{} {
	if v == nil {
		return "н/д"
	}
	return *v
}

// dateCell — TEXT-дата ('YYYY-MM-DD'); nil = «н/д».
func dateCell(v *string) interface{} {
	if v == nil {
		return "н/д"
	}
	return *v
}

// supplyStatusRu — официальные названия статусов поставки WB ДОСЛОВНО
// (07-orders-fbw.yaml:1663, enum HandySupplyStatus; curl-проверено 29.11:
// в данных встречаются 1/2/3/5). Неизвестный код показывается как есть,
// не маскируется (та же политика, что availabilityRu).
func supplyStatusRu(v *int) string {
	if v == nil {
		return "н/д"
	}
	switch *v {
	case 1:
		return "не запланировано"
	case 2:
		return "запланировано"
	case 3:
		return "отгрузка разрешена"
	case 4:
		return "идёт приёмка"
	case 5:
		return "принято"
	case 6:
		return "отгружено на воротах"
	default:
		return strconv.Itoa(*v)
	}
}

// pctCell — процентная метрика v1.1 с одним знаком; nil = «н/д» (не 0!).
func pctCell(v *float64) interface{} {
	if v == nil {
		return "н/д"
	}
	return strconv.FormatFloat(*v, 'f', 1, 64)
}

// priceCell — цена числом (₽ с дробью как отдал WB); nil = «н/д».
func priceCell(v *float64) interface{} {
	if v == nil {
		return "н/д"
	}
	return *v
}

// triCell — трёхзначный bool: да / пусто / н/д (nil — нет данных, не «нет»).
func triCell(v *bool) interface{} {
	if v == nil {
		return "н/д"
	}
	if *v {
		return "да"
	}
	return ""
}

// reliabilityRu — достоверность конверсий по-русски.
func reliabilityRu(v *string) string {
	if v == nil {
		return "н/д"
	}
	switch *v {
	case ReliabilityOK:
		return "ок"
	case ReliabilityLow:
		return "низкая"
	default:
		return *v
	}
}

// availabilityRu — «Доступность товара» (оценка оборачиваемости WB, товарный отчёт;
// русские ярлыки — сваггер 11-analytics.yaml availabilityFilters) человеческим
// языком для xlsx; в БД остаются сырые коды WB.
func availabilityRu(code string) string {
	switch code {
	case "nonLiquid":
		return "залежался (неликвид)"
	case "balanced":
		return "баланс (норма)"
	case "deficient":
		return "дефицит (мало товара)"
	case "nonActual":
		return "неактуальный (не сезон)"
	case "actual":
		return "актуальный (продаётся)"
	case "invalidData":
		return "не рассчитано"
	default:
		return code
	}
}

// reportStyles — стили листа. Единый источник цветов: те же ID красят свотчи
// «Легенды», поэтому легенда физически не может разойтись с подсветкой.
type reportStyles struct {
	header int
	// Ярусность дней без заказов (письмо гендира: повторная оценка на 5-й, эскалация на 7-й).
	days3 int // янтарь
	days5 int // оранж
	days7 int // красный bold
	bad   int // триггер-красный (точечный)
	warn  int // триггер-янтарный (точечный)
	gray  int // нет данных
	muted int // серая строка (pre_sales)
	link  int
}

func newReportStyles(f *excelize.File) *reportStyles {
	st := &reportStyles{}
	st.header, _ = f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"4472C4"}},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
	})
	st.days3, _ = f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFEB9C"}},
		Font: &excelize.Font{Color: "9C6500", Bold: true},
	})
	st.days5, _ = f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFD966"}},
		Font: &excelize.Font{Color: "7F6000", Bold: true},
	})
	st.days7, _ = f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFC7CE"}},
		Font: &excelize.Font{Color: "9C0006", Bold: true},
	})
	st.bad, _ = f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFC7CE"}},
		Font: &excelize.Font{Color: "9C0006"},
	})
	st.warn, _ = f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFEB9C"}},
		Font: &excelize.Font{Color: "9C6500"},
	})
	st.gray, _ = f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F2F2F2"}},
		Font: &excelize.Font{Color: "808080", Italic: true},
	})
	st.muted, _ = f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F2F2F2"}},
		Font: &excelize.Font{Color: "595959"},
	})
	st.link, _ = f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Color: "0563C1", Underline: "single"},
	})
	return st
}

// exportXLSX строит xlsx-отчёт и сохраняет по path. rows должны быть отсортированы
// заранее (плавающие миниатюры не следуют за Sort в Excel — файл выходит пресортированным).
func exportXLSX(rows []Row, path string, cfg *Config, photos map[int64][]byte, embed bool, snapshotDate, revision string) error {
	f := excelize.NewFile()
	sheet := "Вотчлист"
	_ = f.SetSheetName("Sheet1", sheet)

	st := newReportStyles(f)
	cols := activeReportColumns(cfg)
	ncol := len(cols)
	slowOnly := cfg.Watch.SlowStartOnly()

	// ── Шапка и ширины ──
	for i, c := range cols {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = f.SetCellValue(sheet, cell, c.header)
		_ = f.SetCellStyle(sheet, cell, cell, st.header)
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetColWidth(sheet, col, col, c.width)
	}

	// ── Данные ──
	for i := range rows {
		r := &rows[i]
		row := i + 2
		for ci, c := range cols {
			val := c.value(r)
			if c.header == "№" {
				val = i + 1
			}
			xSet(f, sheet, row, ci+1, val)
		}

		if embed {
			_ = f.SetRowHeight(sheet, row, 56.4)
		}

		// Миниатюра в колонке «Фото» (клик → полноразмерное фото). Плавающее
		// изображение не следует за Sort (ограничение Excel/excelize, см. readiness).
		if embed {
			if photoBytes, ok := photos[r.NmID]; ok && len(photoBytes) > 0 {
				photoCell, _ := excelize.CoordinatesToCellName(colIndexByHeader(cols, "Фото"), row)
				if err := f.AddPictureFromBytes(sheet, photoCell, &excelize.Picture{
					Extension: ".jpg",
					File:      photoBytes,
					Format: &excelize.GraphicOptions{
						AltText:             fmt.Sprintf("nm_%d", r.NmID),
						AutoFit:             true,
						AutoFitIgnoreAspect: true,
						Hyperlink:           r.PhotoBig,
						HyperlinkType:       "External",
					},
				}); err != nil {
					fmt.Printf("WARN: embed photo nm_id=%d: %v\n", r.NmID, err)
				}
			}
		}

		// Ссылка на полноразмерное фото.
		if r.PhotoBig != "" {
			linkCell, _ := excelize.CoordinatesToCellName(colIndexByHeader(cols, "Ссылка на фото"), row)
			_ = f.SetCellValue(sheet, linkCell, "фото")
			if err := f.SetCellHyperLink(sheet, linkCell, r.PhotoBig, "External"); err != nil {
				fmt.Printf("WARN: hyperlink nm_id=%d: %v\n", r.NmID, err)
			}
			_ = f.SetCellStyle(sheet, linkCell, linkCell, st.link)
		}

		// pre_sales — серая строка целиком (info-категория, вне процесса 3/5/7).
		if r.Signal == SignalPreSales {
			start, _ := excelize.CoordinatesToCellName(1, row)
			end, _ := excelize.CoordinatesToCellName(ncol, row)
			_ = f.SetCellStyle(sheet, start, end, st.muted)
		}

		// Подсветка: дни без заказов (3-4 / 5-6 / 7+).
		if r.FullDays >= 3 {
			dCell, _ := excelize.CoordinatesToCellName(colIndexByHeader(cols, "Дней без заказов"), row)
			style := st.days3
			if r.FullDays >= 7 {
				style = st.days7
			} else if r.FullDays >= 5 {
				style = st.days5
			}
			_ = f.SetCellStyle(sheet, dCell, dCell, style)
		}

		// Триггеры факторов.
		highlightCell(f, sheet, cols, row, "Наименование WB", TitleBad(r.TitleWB, r.SubjectWB, &cfg.Thresholds),
			TitleShort(r.TitleWB, &cfg.Thresholds), st)
		if r.SizesAvailPct != nil && *r.SizesAvailPct < cfg.Thresholds.SizesRatioMin*100 {
			highlightCell(f, sheet, cols, row, "Доступно разм. %", false, true, st)
		}
		if r.IsShadowed != nil && *r.IsShadowed {
			highlightCell(f, sheet, cols, row, "Скрыта", true, false, st)
		}
		if r.StockAvail == "nonLiquid" {
			highlightCell(f, sheet, cols, row, "Доступность", false, true, st)
		}
		if r.Opens7d == 0 && r.Campaigns == 0 && r.Signal != SignalPreSales {
			highlightCell(f, sheet, cols, row, "Кампаний", false, true, st)
		}

		// Триггеры v1.1: конверсии ниже нормы — только при достоверности «ок»
		// (на «низкой» вердиктов не даём, П5 семаудита); выкуп ниже нормы — при
		// исполненном гарде заказов; риск распродажи; приоритет P1. Выкуп и риск —
		// только в полном режиме: колонок нет, а fast_sell в slow start — артефакт
		// микро-остатка (семаудит kb/24, С2).
		if r.ConvReliability != nil && *r.ConvReliability == ReliabilityOK {
			if r.ConvOpenCart != nil && *r.ConvOpenCart < cfg.Thresholds.ConvOpenCartPct {
				highlightCell(f, sheet, cols, row, "Откр→Корз %", false, true, st)
			}
			if r.ConvCartOrder != nil && *r.ConvCartOrder < cfg.Thresholds.ConvCartOrderPct {
				highlightCell(f, sheet, cols, row, "Корз→Зак %", false, true, st)
			}
		}
		if !slowOnly {
			if r.BuyoutPct != nil && *r.BuyoutPct < cfg.Thresholds.BuyoutMinPct {
				highlightCell(f, sheet, cols, row, "Выкуп %", false, true, st)
			}
			if r.FastSellRisk != nil && *r.FastSellRisk {
				highlightCell(f, sheet, cols, row, "Риск распродажи", true, false, st)
			}
		}
		switch r.Priority {
		case "P1":
			highlightCell(f, sheet, cols, row, "Приоритет", true, false, st)
		case "P3":
			pCell, _ := excelize.CoordinatesToCellName(colIndexByHeader(cols, "Приоритет"), row)
			_ = f.SetCellStyle(sheet, pCell, pCell, st.gray)
		}
	}

	// Закрепить шапку (строка 1) и колонку «Фото» (A).
	_ = f.SetPanes(sheet, &excelize.Panes{
		Freeze:      true,
		XSplit:      1,
		YSplit:      1,
		TopLeftCell: "B2",
		ActivePane:  "bottomRight",
	})

	if len(rows) > 0 {
		lastCol, _ := excelize.ColumnNumberToName(ncol)
		if err := f.AutoFilter(sheet, fmt.Sprintf("A1:%s%d", lastCol, len(rows)+1), nil); err != nil {
			return err
		}
	}

	// NB: ревизию НЕ пишем в docProps (SetDocProps) — панели Spreadsheets
	// не переваривает сгенерированный excelize пустой узел lastModifiedBy;
	// штамп живёт на листе «Сводка» (A3) и в консоли.
	addEscalationSheet(f, cols, rows, st, snapshotDate)
	addSummarySheet(f, rows, cfg, snapshotDate, revision)
	addLegendSheet(f, st, cfg)
	addGlossarySheet(f, cols)
	addAvailabilitySheet(f)
	return f.SaveAs(path)
}

// highlightCell — точечная подсветка ячейки колонки: красная (bad) или янтарная (warn).
func highlightCell(f *excelize.File, sheet string, cols []column, row int, header string, bad, warn bool, st *reportStyles) {
	if !bad && !warn {
		return
	}
	cell, _ := excelize.CoordinatesToCellName(colIndexByHeader(cols, header), row)
	if bad {
		_ = f.SetCellStyle(sheet, cell, cell, st.bad)
		return
	}
	_ = f.SetCellStyle(sheet, cell, cell, st.warn)
}

// addEscalationSheet — лист «7+ дней»: кандидаты на эскалацию руководителю ОЭК
// (письмо гендира, п.5). Вычисляется на лету из счётчика дней — состояния нет.
func addEscalationSheet(f *excelize.File, cols []column, rows []Row, st *reportStyles, snapshotDate string) {
	sheet := "7+ дней"
	_, _ = f.NewSheet(sheet)

	esc := make([]Row, 0)
	for _, r := range rows {
		if r.FullDays >= 7 {
			esc = append(esc, r)
		}
	}

	title, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 14}})
	_ = f.SetCellValue(sheet, "A1", "ЭСКАЛАЦИЯ: 7+ ДНЕЙ БЕЗ ЗАКАЗОВ")
	_ = f.SetCellStyle(sheet, "A1", "A1", title)
	_ = f.SetCellValue(sheet, "A2", fmt.Sprintf("Карточек: %d — передаются руководителю ОЭК (процесс гендира, п.5). Дата среза: %s",
		len(esc), snapshotDate))

	// Те же колонки, что в «Вотчлисте» (кроме фото), начиная со строки 4.
	// Шапка и данные идут по одному плотному счётчику: пропущенные колонки
	// (Фото) НЕ оставляют дыр — иначе значения уезжают от своих заголовков
	// (находка аудита 09.11, P1).
	ci := 0
	for _, c := range cols {
		if c.header == "Фото" || c.header == "Ссылка на фото" {
			continue
		}
		ci++
		cell, _ := excelize.CoordinatesToCellName(ci, 4)
		_ = f.SetCellValue(sheet, cell, c.header)
		_ = f.SetCellStyle(sheet, cell, cell, st.header)
		col, _ := excelize.ColumnNumberToName(ci)
		_ = f.SetColWidth(sheet, col, col, c.width)
	}
	for i := range esc {
		r := &esc[i]
		row := i + 5
		cj := 0
		for _, c := range cols {
			if c.header == "Фото" || c.header == "Ссылка на фото" {
				continue
			}
			cj++
			val := c.value(r)
			if c.header == "№" {
				val = i + 1
			}
			xSet(f, sheet, row, cj, val)
		}
	}
}

// addSummarySheet — лист «Сводка»: raw counts без скора.
func addSummarySheet(f *excelize.File, rows []Row, cfg *Config, snapshotDate, revision string) {
	sheet := "Сводка"
	_, _ = f.NewSheet(sheet)

	titleStyle, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 14}})
	labelStyle, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	slowOnly := cfg.Watch.SlowStartOnly()

	var slow, stall, pre, d34, d56, d7, shadowed, noVis, p1, p2, p3, fastSell int
	hypo := map[string]int{}
	stockValues := make([]float64, 0, len(rows))
	for _, r := range rows {
		switch r.Signal {
		case SignalSlowStart:
			slow++
		case SignalStall:
			stall++
		case SignalPreSales:
			pre++
		}
		switch {
		case r.FullDays >= 7:
			d7++
		case r.FullDays >= 5:
			d56++
		case r.FullDays >= 3:
			d34++
		}
		if r.IsShadowed != nil && *r.IsShadowed {
			shadowed++
		}
		if r.Opens7d == 0 {
			noVis++
		}
		switch r.Priority {
		case "P1":
			p1++
		case "P2":
			p2++
		case "P3":
			p3++
		}
		if r.FastSellRisk != nil && *r.FastSellRisk {
			fastSell++
		}
		if r.StockValueWB != nil {
			stockValues = append(stockValues, float64(*r.StockValueWB))
		}
		hypo[r.HypoCode]++
	}

	_ = f.SetCellValue(sheet, "A1", "РАННЯЯ ДИАГНОСТИКА: КАРТОЧКИ БЕЗ ЗАКАЗОВ")
	_ = f.SetCellStyle(sheet, "A1", "A1", titleStyle)
	subtitle := "Срез " + snapshotDate + " — только карточки по критериям гендира (нет заказов N полных дней с начала продаж)"
	if slowOnly {
		// Семаудит kb/24, С4(ii): режим виден на листе — пустые stall-счётчики
		// не читаются как «stall нет», а как «не собирается».
		subtitle += " — режим slow-start-only (stall не собирается)"
	}
	_ = f.SetCellValue(sheet, "A2", subtitle)
	_ = f.SetCellValue(sheet, "A3", "Собрано утилитой card-early-diagnostics, ревизия кода: "+revision)

	type statRow struct {
		label string
		value int
	}
	stats := []statRow{
		{"Всего в вотчлисте", len(rows)},
		{"Медленный старт: не разогналась, заказов ≤2 за жизнь", slow},
		{"Дней без заказов 3–4", d34},
		{"Дней без заказов 5–6 (повторная оценка)", d56},
		{"Дней без заказов 7+ (эскалация)", d7},
		{"Скрыты из каталога WB (isShadowed)", shadowed},
		{"Без открытий за 7 дней (не видны)", noVis},
		{"Приоритет P1 (значимый остаток / критическая ошибка)", p1},
		{"Приоритет P2 (стандартная диагностика)", p2},
		{"Приоритет P3 (данных воронки нет — наблюдение)", p3},
	}
	if !slowOnly {
		// Счётчики полного режима: в slow-start-only вырождены (семаудит kb/24, С4ii).
		stats = append(stats,
			statRow{"Остановка продаж: разгонялась, тишина ≥3 дней (stall)", stall},
			statRow{"Продажи не начались (pre_sales, info)", pre},
			statRow{"Риск ранней распродажи (запас меньше горизонта)", fastSell},
		)
	}
	row := 4
	_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), "Показатель")
	_ = f.SetCellValue(sheet, fmt.Sprintf("B%d", row), "Кол-во")
	_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("B%d", row), labelStyle)
	row++
	for _, s := range stats {
		_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), s.label)
		_ = f.SetCellValue(sheet, fmt.Sprintf("B%d", row), s.value)
		row++
	}

	// Распределение гипотез (отсортировано по частоте).
	row++
	_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), "ГЛАВНЫЕ ГИПОТЕЗЫ")
	_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), labelStyle)
	row++
	type hc struct {
		code string
		n    int
	}
	var list []hc
	for code, n := range hypo {
		list = append(list, hc{code, n})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n })
	for _, h := range list {
		_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), h.code)
		_ = f.SetCellValue(sheet, fmt.Sprintf("B%d", row), h.n)
		row++
	}

	// «Держит ₽ WB» вотчлиста (главный денежной показатель, решение 29.11) —
	// для калибровки порога P1 «значимый остаток» (утверждают ОЭК+ДУА).
	row++
	_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), "ДЕРЖИТ НА WB: ПОТЕНЦИАЛЬНАЯ ВЫРУЧКА МАРКЕТПЛЕЙСА, ₽")
	_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), labelStyle)
	row++
	sort.Float64s(stockValues)
	writeVal := func(label string, v float64) {
		_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), label)
		_ = f.SetCellValue(sheet, fmt.Sprintf("B%d", row), int64(v))
		row++
	}
	if len(stockValues) > 0 {
		writeVal("Медиана (P50), ₽", stockValues[len(stockValues)/2])
		writeVal("P75, ₽", stockValues[len(stockValues)*3/4])
		writeVal("P90, ₽", stockValues[len(stockValues)*9/10])
		writeVal("Максимум, ₽", stockValues[len(stockValues)-1])
	} else {
		_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), "стоимости остатков нет (н/д)")
		row++
	}
	writeVal("Сумма вотчлиста, ₽", sumFloat64(stockValues))

	_ = f.SetColWidth(sheet, "A", "A", 48)
	_ = f.SetColWidth(sheet, "B", "B", 14)
}

// sumFloat64 — сумма слайса (для свода стоимости остатков).
func sumFloat64(v []float64) float64 {
	var s float64
	for _, x := range v {
		s += x
	}
	return s
}

// addLegendSheet — лист «Легенда»: свотчи теми же ID стилей, что и подсветка.
func addLegendSheet(f *excelize.File, st *reportStyles, cfg *Config) {
	sheet := "Легенда"
	_, _ = f.NewSheet(sheet)

	titleStyle, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 14}})
	blockStyle, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 12}})
	wrapStyle, _ := f.NewStyle(&excelize.Style{Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})

	_ = f.SetCellValue(sheet, "A1", "ЛЕГЕНДА ОТЧЁТА")
	_ = f.SetCellStyle(sheet, "A1", "A1", titleStyle)

	row := 3
	_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), "ДНИ БЕЗ ЗАКАЗОВ (ПИСЬМО ГЕНДИРА: ОЦЕНКА НА 5-Й, ЭСКАЛАЦИЯ НА 7-Й)")
	_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), blockStyle)
	row++
	for _, h := range []struct {
		style int
		label string
		text  string
	}{
		{st.days3, "3–4 дня", "попадает в ежедневный мониторинг (порог no_orders_days)"},
		{st.days5, "5–6 дней", "повторная оценка (п.4 процесса) — задача должна быть в работе"},
		{st.days7, "7+ дней", "эскалация руководителю ОЭК (п.5); лист «7+ дней»"},
	} {
		cell := fmt.Sprintf("A%d", row)
		_ = f.SetCellValue(sheet, cell, h.label)
		_ = f.SetCellStyle(sheet, cell, cell, h.style)
		_ = f.SetCellValue(sheet, fmt.Sprintf("B%d", row), h.text)
		_ = f.SetCellStyle(sheet, fmt.Sprintf("B%d", row), fmt.Sprintf("B%d", row), wrapStyle)
		row++
	}
	row++

	_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), "ТРИГГЕРЫ ФАКТОРОВ")
	_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), blockStyle)
	row++
	type legendRow struct {
		style int
		label string
		text  string
	}
	triggers := []legendRow{
		{st.bad, "красный", "«Скрыта»: WB скрыл карточку из каталога (isShadowed) — показов не будет."},
		{st.bad, "красный", "«Наименование WB»: совсем короткое (<20 симв), однословное или совпадает с предметом (кейс «Ботинки»)."},
		{st.warn, "янтарный", "«Наименование WB»: коротковатое (<25 симв)."},
		{st.warn, "янтарный", fmt.Sprintf("«Доступно разм. %%»: ниже %.0f%% — размерный ряд выбит (недопоставка; сверить с «Посл. поставкой»).", cfg.Thresholds.SizesRatioMin*100)},
		{st.warn, "янтарный", "«Доступность»: nonLiquid — WB сам пометил неликвидом."},
		{st.warn, "янтарный", "«Кампаний»: нет кампаний и нет открытий — карточку не находят."},
		{st.warn, "янтарный", fmt.Sprintf("«Откр→Корз %%»: конверсия ниже %.0f%% при достоверности «ок» (открытий ≥150 за 7д).", cfg.Thresholds.ConvOpenCartPct)},
		{st.warn, "янтарный", fmt.Sprintf("«Корз→Зак %%»: конверсия ниже %.0f%% при достоверности «ок».", cfg.Thresholds.ConvCartOrderPct)},
		{st.bad, "красный", "«Приоритет P1»: значимый остаток («Держит ₽ WB» ≥ порога) ИЛИ критическая ошибка карточки — ускоренная эскалация (презентация ОЭК)."},
		{st.gray, "н/д", "серым: данных нет (воронка/оценки/поставки не покрыли карточку) — не вердикт; «н/д ≠ 0» — ноль всегда фактический."},
	}
	if !cfg.Watch.SlowStartOnly() {
		// Колонки полного режима: в slow-start-only их в отчёте нет (семаудит kb/24).
		triggers = append(triggers,
			legendRow{st.warn, "янтарный", fmt.Sprintf("«Выкуп %%»: ниже %.0f%% (порог ОЗ26; считается только при ≥%d заказах за 14д).", cfg.Thresholds.BuyoutMinPct, cfg.Thresholds.BuyoutMinOrders)},
			legendRow{st.bad, "красный", "«Риск распродажи»: запас в днях меньше горизонта — товар может распродаться до конца сезона; вопрос цены (решение ДУА), не сигнал «нет продаж»."},
			legendRow{st.muted, "серая строка", "pre_sales: одобрено в 1С, карточка есть, но остатка не было — вне процесса 3/5/7."},
		)
	}
	for _, h := range triggers {
		cell := fmt.Sprintf("A%d", row)
		_ = f.SetCellValue(sheet, cell, h.label)
		_ = f.SetCellStyle(sheet, cell, cell, h.style)
		_ = f.SetCellValue(sheet, fmt.Sprintf("B%d", row), h.text)
		_ = f.SetCellStyle(sheet, fmt.Sprintf("B%d", row), fmt.Sprintf("B%d", row), wrapStyle)
		_ = f.SetRowHeight(sheet, row, 26)
		row++
	}
	row++

	// Пояснения колонок живут отдельным листом «Глоссарий» (полный словарь:
	// смысл + сырьё + нюансы); здесь — только подсветка.
	_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", row), "Расшифровка всех колонок — лист «Глоссарий»")
	_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), wrapStyle)
	_ = f.SetRowHeight(sheet, row, 26)

	_ = f.SetColWidth(sheet, "A", "A", 22)
	_ = f.SetColWidth(sheet, "B", "B", 96)
}

// colIndexByHeader — 1-based индекс колонки по заголовку в АКТИВНОМ наборе
// (режим slow-start-only исключает колонки — индекс мастера не совпадает).
func colIndexByHeader(cols []column, header string) int {
	for i, c := range cols {
		if c.header == header {
			return i + 1
		}
	}
	return 1
}

// sortRows — предсортированный вывод (плавающие миниатюры не следуют за Sort):
// сначала худшие (больше дней без заказов), внутри — по категории/артикулу.
func sortRows(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].FullDays != rows[j].FullDays {
			return rows[i].FullDays > rows[j].FullDays
		}
		if rows[i].Category1C != rows[j].Category1C {
			return rows[i].Category1C < rows[j].Category1C
		}
		return rows[i].Article1C < rows[j].Article1C
	})
}

// xSet — хелпер установки значения ячейки.
func xSet(f *excelize.File, sheet string, row, col int, value interface{}) {
	cell, _ := excelize.CoordinatesToCellName(col, row)
	_ = f.SetCellValue(sheet, cell, value)
}
