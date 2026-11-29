// columns.go — набор колонок таблицы дашборда: тот же порядок и заголовки,
// что reportColumns у xlsx источника (кроме «Ссылка на фото» — в HTML клик
// по миниатюре сам открывает полноразмерное фото). В режиме slow-start-only
// вырожденные колонки прячутся по данным среза (slowStartExcludedHeaders
// источника, семаудит kb/24).
package main

// dashCol — одна колонка таблицы: key = поле DashRow (JSON), header — как в xlsx.
type dashCol struct {
	Key    string `json:"key"`
	Header string `json:"h"`
}

// masterDashCols — мастер-набор v2.1: смысловые поля (говорят о категории
// проблемы) в порядке reportColumns источника. Тех-колонки v1.x (последний
// заказ, дни воронки, контент-количества, значимость) из рендера ушли; ряд
// и поставка — периметр WB (FBO); ценовой контекст v2.1 (5 колонок после
// «Остаток ₽ розн.») — сырьевые цены без производных, без подсветки.
// Саппорт-идентификация (категория/предмет/артикул/nmID/сезон/наименование 1С)
// живёт во всплывающей подсказке при наведении на фото (tooltipFields) —
// не съедает ширину таблицы.
var masterDashCols = []dashCol{
	{"photo", "Фото"},
	{"num", "№"},
	{"title", "Наименование WB"},
	{"start", "Начало продаж"},
	{"anchor", "Якорь"},
	{"days", "Дней без заказов"},
	{"signal", "Сигнал"},
	{"orders", "Заказов всего"},
	{"cancels", "Отменённых"},
	{"opens", "Открытия 7д"},
	{"carts", "Корзины 7д"},
	{"c_oc", "Откр→Корз %"},
	{"c_co", "Корз→Зак %"},
	{"reliab", "Достоверн."},
	{"buyout", "Выкуп %"},
	{"orders14", "Заказов 14д"},
	{"shadow_txt", "Скрыта"},
	{"rating", "Рейтинг 0-10"},
	{"feedbacks", "Отзывов (группа)"},
	{"questions", "Вопросов"},
	{"stock", "Остаток WB"},
	{"swb", "Размеров WB"},
	{"stotal", "Размеров всего"},
	{"savail", "Доступно разм. %"},
	{"supply_d", "Посл. поставка"},
	{"supply_s", "Статус поставки"},
	{"avail", "Доступность"},
	{"camps", "Кампаний"},
	{"apos", "Позиция в поиске"},
	{"rate", "Темп зак/д"},
	{"daysleft", "Запас дней"},
	{"fastrisk_txt", "Риск распродажи"},
	{"sval_wb", "Держит ₽ WB"},
	{"sval", "Остаток ₽ розн."},
	{"pwb", "Цена WB"},
	{"pclub", "Цена Клуб WB"},
	{"disc", "Скидка %"},
	{"poek", "Цена ОЭК"},
	{"pchg14", "Переоценка 14д"},
	{"prio", "Приоритет"},
	{"hypo", "Главная гипотеза"},
}

// tooltipFields — саппорт-поля строки: показываются всплывающей подсказкой
// при наведении на фото (в таблице их нет). Заголовки те же, что в xlsx.
var tooltipFields = []dashCol{
	{"cat1", "Категория 1С"},
	{"subject", "Предмет WB"},
	{"article", "Артикул"},
	{"nm", "nmID"},
	{"season", "Сезон 1С"},
	{"name_1c", "Наименование 1С"},
}

// slowStartExcludedKeys — колонки, вырожденные для популяции slow start
// (дословно slowStartExcludedHeaders источника): выкуп недостижим (гард ≥50
// заказов за 14д при ≤2 за жизнь), темп/запас/риск при темпе ≈0 решений не
// несут, «Сигнал» — константа режима, вопросы пограничны.
var slowStartExcludedKeys = map[string]bool{
	"signal":       true,
	"buyout":       true,
	"orders14":     true,
	"rate":         true,
	"daysleft":     true,
	"fastrisk_txt": true,
	"questions":    true,
}

// activeDashCols — набор по режиму: полный = мастер-список, slow-only = без
// вырожденных (таблица среза при этом остаётся полной — исключение только
// слой рендера; все 6 новых колонок v2.0 в slow-only не вырождены и остаются).
func activeDashCols(slowOnly bool) []dashCol {
	if !slowOnly {
		return masterDashCols
	}
	out := make([]dashCol, 0, len(masterDashCols))
	for _, c := range masterDashCols {
		if !slowStartExcludedKeys[c.Key] {
			out = append(out, c)
		}
	}
	return out
}
