// Модели данных

package wb

import "encoding/json"

// Common Response Wrapper
type APIResponse[T any] struct {
	Data             T                `json:"data"`
	Error            bool             `json:"error"`
	ErrorText        string           `json:"errorText"`
	AdditionalErrors json.RawMessage  `json:"additionalErrors"` // WB может вернуть детали по карточкам даже при error:false
}

// 1. Parent Category
type ParentCategory struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	IsVisible bool   `json:"isVisible"`
}

// 2. Subject (Предмет)
type Subject struct {
	SubjectID   int    `json:"subjectID"`
	ParentID    int    `json:"parentID"`
	SubjectName string `json:"subjectName"`
	ParentName  string `json:"parentName"`
}

// 3. Characteristic (Характеристика)
type Characteristic struct {
	CharcID     int    `json:"charcID"`
	SubjectName string `json:"subjectName"`
	SubjectID   int    `json:"subjectID"`
	Name        string `json:"name"`
	Required    bool   `json:"required"`
	UnitName    string `json:"unitName"`
	MaxCount    int    `json:"maxCount"`
	Popular     bool   `json:"popular"`
	CharcType   int    `json:"charcType"`  // 1: string, 4: number
	HasFilter   bool   `json:"hasFilter"`  // используется в фильтрах маркетплейса
	IsVariable  bool   `json:"isVariable"` // вариативная характеристика
	// ExistNamedField — способ передачи характеристики в запрос карточки:
	// true — отдельным параметром запроса, false — внутри массива characteristics
	// (02-items.yaml:615-641). omitempty: вывод LLM-тула get_wb_characteristics
	// при false идентичен прежнему, поле появляется только при true.
	ExistNamedField bool `json:"existNamedField,omitempty"`
}

type Color struct {
    Name       string `json:"name"`       // "персиковый мелок"
    ParentName string `json:"parentName"` // "оранжевый"
}

type Country struct {
	ID       int    `json:"id"`       // ID страны (15000170)
	Name     string `json:"name"`     // "Китай"
	FullName string `json:"fullName"` // "Китайская Народная Республика"
}

// TnvedAllCode — код полного справочника ТН ВЭД (directory/tnved/all).
// Код — строка, байт-в-байт: часть кодов с ведущим нулём ('0101210000'),
// часть без ('4015900000'); длина/формат не нормализуются.
type TnvedAllCode struct {
	Tnved       string `json:"tnved"`
	Description string `json:"description"`
}

// OkpdCode — код справочника ОКПД2 (directory/okpd, directory/okpd/all).
// Код — строка, байт-в-байт: 8 или 12 символов с точками ('01.11.11',
// '01.11.11.110').
type OkpdCode struct {
	Okpd2       string `json:"okpd2"`
	Description string `json:"description"`
}

// Brand представляет бренд в справочнике WB
type Brand struct {
    ID      int    `json:"id"`      // Уникальный ID бренда
    LogoURL string `json:"logoUrl"` // URL логотипа бренда
    Name    string `json:"name"`    // Название бренда
}

// ============================================================================
// Feedbacks API Types
// ============================================================================

// FeedbacksResponse представляет ответ от API отзывов.
type FeedbacksResponse struct {
	Data struct {
		Feedbacks       []Feedback `json:"feedbacks"`
		CountUnanswered int        `json:"countUnanswered"`
		CountArchive    int        `json:"countArchive"`
	} `json:"data"`
	Error     bool   `json:"error"`
	ErrorText string `json:"errorText"`
}

// Feedback представляет отзыв на товар.
type Feedback struct {
	ID              string           `json:"id"`
	Text            string           `json:"text"`
	ProductValuation int              `json:"productValuation"`
	CreatedDate     string           `json:"createdDate"`
	Answer          *FeedbackAnswer  `json:"answer,omitempty"`
	ProductDetails  FeedbackProduct  `json:"productDetails"`
	UserName        string           `json:"userName"`
	PhotoLinks      []FeedbackPhoto  `json:"photoLinks,omitempty"`
}

// FeedbackAnswer представляет ответ продавца на отзыв.
type FeedbackAnswer struct {
	Text     string `json:"text"`
	State    string `json:"state"`
	Editable bool   `json:"editable"`
}

// FeedbackProduct представляет информацию о товаре в отзыве.
type FeedbackProduct struct {
	ImtID           int    `json:"imtId"`
	NmId            int    `json:"nmId"`
	ProductName     string `json:"productName"`
	SupplierArticle string `json:"supplierArticle"`
	BrandName       string `json:"brandName"`
}

// FeedbackPhoto представляет фото в отзыве.
type FeedbackPhoto struct {
	FullSize string `json:"fullSize"`
	MiniSize string `json:"miniSize"`
}

// QuestionsResponse представляет ответ от API вопросов.
type QuestionsResponse struct {
	Data struct {
		Questions        []Question `json:"questions"`
		CountUnanswered  int        `json:"countUnanswered"`
		CountArchive     int        `json:"countArchive"`
	} `json:"data"`
	Error     bool   `json:"error"`
	ErrorText string `json:"errorText"`
}

// Question представляет вопрос о товаре.
type Question struct {
	ID            string           `json:"id"`
	Text          string           `json:"text"`
	CreatedDate   string           `json:"createdDate"`
	State         string           `json:"state"`
	Answer        *QuestionAnswer  `json:"answer,omitempty"`
	ProductDetails QuestionProduct  `json:"productDetails"`
	WasViewed     bool             `json:"wasViewed"`
}

// QuestionAnswer представляет ответ на вопрос.
type QuestionAnswer struct {
	Text string `json:"text"`
}

// QuestionProduct представляет информацию о товаре в вопросе.
type QuestionProduct struct {
	ImtID           int    `json:"imtId"`
	NmId            int    `json:"nmId"`
	ProductName     string `json:"productName"`
	SupplierArticle string `json:"supplierArticle"`
	SupplierName    string `json:"supplierName"`
	BrandName       string `json:"brandName"`
}

// UnansweredFeedbacksCountsResponse представляет ответ с количеством неотвеченных отзывов.
type UnansweredFeedbacksCountsResponse struct {
	Data struct {
		CountUnanswered      int    `json:"countUnanswered"`
		CountUnansweredToday int    `json:"countUnansweredToday"`
		Valuation            string `json:"valuation"` // Средняя оценка (будет удалена WB после 11 декабря)
	} `json:"data"`
	Error     bool   `json:"error"`
	ErrorText string `json:"errorText"`
}

// UnansweredQuestionsCountsResponse представляет ответ с количеством неотвеченных вопросов.
type UnansweredQuestionsCountsResponse struct {
	Data struct {
		CountUnanswered      int `json:"countUnanswered"`
		CountUnansweredToday int `json:"countUnansweredToday"`
	} `json:"data"`
	Error     bool   `json:"error"`
	ErrorText string `json:"errorText"`
}

// NewFeedbacksQuestionsResponse представляет ответ о наличии новых отзывов/вопросов.
type NewFeedbacksQuestionsResponse struct {
	Data struct {
		HasNewQuestions bool `json:"hasNewQuestions"`
		HasNewFeedbacks  bool `json:"hasNewFeedbacks"`
	} `json:"data"`
	Error     bool   `json:"error"`
	ErrorText string `json:"errorText"`
}

// ============================================================================
// Product Search API Types (for supplierArticle -> nmID mapping)
// ============================================================================

// ProductsSearchRequest представляет запрос к API поиска товаров.
type ProductsSearchRequest struct {
	Filter struct {
		ArticleInList []string `json:"article_in_list"` // Артикулы поставщика (max 1000)
	} `json:"filter"`
}

// ProductsSearchResponse представляет ответ от API поиска товаров.
type ProductsSearchResponse struct {
	Data struct {
		Products []ProductInfo `json:"products"`
	} `json:"data"`
	Status struct {
		ErrorCode    *int    `json:"error_code,omitempty"`
		ErrorMessage *string `json:"error_message,omitempty"`
		Message      *string `json:"message,omitempty"`
	} `json:"status"`
}

// ProductInfo представляет информацию о товаре.
type ProductInfo struct {
	NmID          int    `json:"nmID"`
	Article       string `json:"article"`        // Артикул поставщика (vendor code)
	Name          string `json:"name"`
	Price         int    `json:"price"`
	SalePriceUfact int   `json:"salePriceUfact"`
}

// ProductSearchResult представляет результат поиска товара для LLM.
type ProductSearchResult struct {
	NmID            int    `json:"nmId"`            // WB ID товара
	SupplierArticle string `json:"supplierArticle"` // Артикул поставщика
	Name            string `json:"name"`            // Название товара
	Price           int    `json:"price"`           // Цена
	Found           bool   `json:"found"`           // Найден ли товар
}

// ============================================================================
// Content API Cards List Types (for Promotion category tokens)
// ============================================================================

// CardsListRequest представляет запрос для получения списка карточек товаров.
type CardsListRequest struct {
	Settings CardsSettings `json:"settings"`
}

// CardsSettings содержит настройки запроса карточек.
type CardsSettings struct {
	Cursor CardsCursor `json:"cursor"`
	Filter *CardsFilter `json:"filter,omitempty"`
	Sort   *CardsSort   `json:"sort,omitempty"`
}

// CardsCursor содержит параметры пагинации.
type CardsCursor struct {
	Limit    int    `json:"limit"`              // Максимум 100
	UpdatedAt string `json:"updatedAt,omitempty"` // Для пагинации
	NmID      int    `json:"nmID,omitempty"`      // Для пагинации
}

// CardsFilter содержит параметры фильтрации карточек.
type CardsFilter struct {
	WithPhoto             int      `json:"withPhoto,omitempty"`               // -1=all, 0=no photo, 1=with photo
	TextSearch            string   `json:"textSearch,omitempty"`              // Поиск по артикулу/названию
	TagIDs                []int    `json:"tagIDs,omitempty"`                  // Поиск по ID тегов
	AllowedCategoriesOnly bool     `json:"allowedCategoriesOnly,omitempty"`   // Только разрешенные категории
	ObjectIDs             []int    `json:"objectIDs,omitempty"`               // Поиск по ID предметов
	Brands                []string `json:"brands,omitempty"`                  // Поиск по брендам
	ImtID                 int      `json:"imtID,omitempty"`                   // Поиск по ID объединенной карточки
}

// CardsSort содержит параметры сортировки.
type CardsSort struct {
	Ascending bool `json:"ascending,omitempty"`
}

// CardsListResponse представляет ответ от Content API с карточками товаров.
type CardsListResponse struct {
	Cards []ProductCard `json:"cards"`
	Cursor *CardsCursorResponse `json:"cursor,omitempty"`
	Error  bool          `json:"error"`
	ErrorText string      `json:"errorText,omitempty"`
}

// CardsCursorResponse содержит информацию о пагинации в ответе.
type CardsCursorResponse struct {
	UpdatedAt string `json:"updatedAt"`
	NmID      int    `json:"nmID"`
	Total     int    `json:"total"`
}

// TrashCardsListRequest — POST /content/v2/get/cards/trash.
type TrashCardsListRequest struct {
	Settings TrashCardsSettings `json:"settings"`
}

// TrashCardsSettings — настройки запроса корзинных карточек.
type TrashCardsSettings struct {
	Cursor TrashCardsCursor `json:"cursor"`
	Filter *CardsFilter     `json:"filter,omitempty"`
	Sort   *CardsSort       `json:"sort,omitempty"`
}

// TrashCardsCursor — курсор для пагинации trash endpoint.
// Использует trashedAt вместо updatedAt — семантически другое поле.
type TrashCardsCursor struct {
	Limit     int    `json:"limit"`
	TrashedAt string `json:"trashedAt,omitempty"`
	NmID      int    `json:"nmID,omitempty"`
}

// TrashCardsListResponse — ответ trash endpoint.
type TrashCardsListResponse struct {
	Cards     []TrashCard          `json:"cards"`
	Cursor    *TrashCursorResponse `json:"cursor,omitempty"`
	Error     bool                 `json:"error"`
	ErrorText string               `json:"errorText,omitempty"`
}

// TrashCard — карточка в корзине. Embeds ProductCard для доступа ко всем полям.
type TrashCard struct {
	ProductCard            // full card fields
	TrashedAt   string     `json:"trashedAt"`
}

// TrashCursorResponse — курсор ответа trash endpoint.
type TrashCursorResponse struct {
	TrashedAt string `json:"trashedAt"`
	NmID      int    `json:"nmID"`
	Total     int    `json:"total"`
}

// ProductCard представляет карточку товара от Content API.
// GET /content/v2/get/cards/list — полный каталог с вложенными данными.
type ProductCard struct {
	NmID            int                   `json:"nmID"`
	ImtID           int                   `json:"imtID"`
	NmUUID          string                `json:"nmUUID"`
	SubjectID       int                   `json:"subjectID"`
	SubjectName     string                `json:"subjectName"`
	VendorCode      string                `json:"vendorCode"` // Артикул поставщика
	Brand           string                `json:"brand"`
	Title           string                `json:"title"`
	Description     string                `json:"description"`
	NeedKiz         bool                  `json:"needKiz"`
	KizMarked       bool                 `json:"kizMarked"` // подтверждение маркировки «Честный ЗНАК» (true = продавец подтвердил, что код нанесён)
	Photos          []ProductPhoto        `json:"photos"`
	Video           string                `json:"video"`
	Wholesale       *CardWholesale        `json:"wholesale"`
	Dimensions      *CardDimensions       `json:"dimensions"`
	Characteristics []CardCharacteristic  `json:"characteristics"`
	Sizes           []CardSize            `json:"sizes"`
	Tags            []CardTag             `json:"tags"`
	Documents       *CardDocuments        `json:"documents,omitempty"`
	CreatedAt       string                `json:"createdAt"`
	UpdatedAt       string                `json:"updatedAt"`
}

// ProductPhoto представляет фото товара.
type ProductPhoto struct {
	Big      string `json:"big"`
	C246x328 string `json:"c246x328"`
	C516x688 string `json:"c516x688"`
	Square   string `json:"square"`
	Tm       string `json:"tm"`
}

// CardWholesale — оптовая продажа карточки.
type CardWholesale struct {
	Enabled bool `json:"enabled"`
	Quantum int  `json:"quantum"`
}

// CardDimensions — габариты и вес товара с упаковкой.
type CardDimensions struct {
	Length       float64 `json:"length"`
	Width        float64 `json:"width"`
	Height       float64 `json:"height"`
	WeightBrutto float64 `json:"weightBrutto"`
	IsValid      bool    `json:"isValid"`
}

// CardDimensionsUpdate — габариты для КАРТЫ ОБНОВЛЕНИЯ (POST cards/update).
// Отдельная от CardDimensions (GET): поле isValid существует только в ответах
// чтения — в схеме cards/update его НЕТ. Отправлялось с июня 2026 и
// терпелось, но после серверного ужесточения WB в окне 27–28.10 стало
// кандидатом №1 на 400 «Invalid request format» (инцидент fill-dims: ночь
// 06.11 — 400 даже на гард-чистых карточках). НЕ добавлять сюда поля GET.
type CardDimensionsUpdate struct {
	Length       float64 `json:"length"`
	Width        float64 `json:"width"`
	Height       float64 `json:"height"`
	WeightBrutto float64 `json:"weightBrutto"`
}

// CardCharacteristic — характеристика товара.
// Value — массив значений произвольного типа (string, float64, bool).
// WB API может возвращать как массивы, так и скаляры в поле value.
type CardCharacteristic struct {
	ID       int             `json:"id"`
	Name     string          `json:"name"`
	ValueRaw json.RawMessage `json:"value"`
}

// Values parses ValueRaw into []interface{}, normalizing scalars into single-element arrays.
// WB API can return value as array ["red","blue"] or scalar (number 200, string "red").
func (c *CardCharacteristic) Values() []interface{} {
	if len(c.ValueRaw) == 0 {
		return nil
	}
	// Try array first
	var arr []interface{}
	if err := json.Unmarshal(c.ValueRaw, &arr); err == nil {
		return arr
	}
	// Scalar: wrap in single-element array
	var scalar interface{}
	if err := json.Unmarshal(c.ValueRaw, &scalar); err == nil {
		return []interface{}{scalar}
	}
	return nil
}

// CardSize — размер/вариант товара с баркодами.
type CardSize struct {
	ChrtID   int      `json:"chrtID"`
	TechSize string   `json:"techSize"`
	WBSize   string   `json:"wbSize"`
	Skus     []string `json:"skus"`
}

// CardTag — тег (метка) карточки товара.
type CardTag struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// CardDocuments — разрешительные документы карточки из ответа
// /content/v2/get/cards/list (спека 2026-10-11).
// WB генерирует документы из сертификатных характеристик (15001135-38) и проверяет
// их асинхронно (verdict/overallVerdict — read-only результаты, в payload не идут).
// При /content/v2/cards/update объект перезаписывается целиком — round-trip
// через ToUpdateItem передаёт документы с их id, что означает «без изменений».
type CardDocuments struct {
	Items            []CardDocument `json:"items"`
	ExcludeDocuments *bool          `json:"excludeDocuments,omitempty"` // true = продавец подтвердил «документы не требуются»
}

// CardDocument — один разрешительный документ в ответе cards/list.
// Type: 1=Сертификат соответствия, 2=Декларация о соответствии, 3=СГР, 4=РУ медизделия,
// 5=РУ Беларусь, 7/8=пестициды/агрохимикаты, 9=РУ лекпрепараты (02-items.yaml:2411).
type CardDocument struct {
	ID            string `json:"id"`
	Type          int    `json:"type"`
	Number        string `json:"number"`
	ProductNumber string `json:"productNumber"`
	TradeName     string `json:"tradeName"`
	Applicant     string `json:"applicant"`
	StartDate     string `json:"startDate"` // date-time, эхом в payload
	EndDate       string `json:"endDate"`
	IsEndless     bool   `json:"isEndless"`
}

// CardUpdateItem — карточка в теле запроса POST /content/v2/cards/update.
// API полностью перезаписывает карточку — все поля отправляются явно, без omitempty.
//
// Исключения (pointer + omitempty, «нет локальных данных → не отправлять»):
//   - KizMarked: 3-value logic. WB ВОЗВРАЩАЕТ kizMarked в /content/v2/get/cards/list
//     (nullable:false), поэтому cards.kiz_marked наполняется загрузчиком; nil остаётся
//     только у строк, не перезакачанных после фикса, — поле опускается, WB применяет
//     default false. Источник явного значения — cards.kiz_marked.
//   - Documents: спека 2026-10-11 — «объект documents полностью перезаписывается».
//     nil = документов в локальном снапшоте нет (старая БД без card_documents) →
//     поле опускается. Non-nil = полный round-trip: каждый документ со своим id
//     и теми же данными = «без изменений», повторная проверка не запускается.
type CardUpdateItem struct {
	NmID            int                  `json:"nmID"`
	VendorCode      string               `json:"vendorCode"`
	Brand           string               `json:"brand"`
	Title           string               `json:"title"`
	Description     string               `json:"description"`
	Dimensions      *CardDimensionsUpdate `json:"dimensions"`
	Characteristics []CardUpdateCharc    `json:"characteristics"`
	Sizes           []CardSize           `json:"sizes"`
	Documents       *CardUpdateDocuments `json:"documents,omitempty"`
	KizMarked       *bool                `json:"kizMarked,omitempty"`
}

// CardUpdateDocuments — объект documents в теле POST /content/v2/cards/update.
type CardUpdateDocuments struct {
	Items            []CardUpdateDocument `json:"items"`
	ExcludeDocuments bool                 `json:"excludeDocuments"`
}

// CardUpdateDocument — разрешительный документ в запросе обновления.
// Непустой ID = изменить существующий документ (id из cards/list); без id — добавить новый.
// Поля должны повторять значения из ответа cards/list один в один (даты — date-time эхом).
//
// Опциональные поля с omitempty: сам cards/list НЕ возвращает отсутствующие
// productNumber/tradeName/applicant/endDate — родное эхо не должно содержать
// этих ключей вовсе. Пустые строки "" в опциональных/date-полях с 27–28.10
// (запуск системы вердиктов документов, спека 29.10) режутся как 400
// «Invalid request format» на весь запрос (инцидент fill-dims 28.10–08.11,
// доказано пробами: {docs ""}=400, {docs в форме WB}=200).
type CardUpdateDocument struct {
	ID            string `json:"id,omitempty"`
	Type          int    `json:"type"`
	Number        string `json:"number"`
	ProductNumber string `json:"productNumber,omitempty"`
	TradeName     string `json:"tradeName,omitempty"`
	Applicant     string `json:"applicant,omitempty"`
	StartDate     string `json:"startDate,omitempty"`
	EndDate       string `json:"endDate,omitempty"`
	IsEndless     bool   `json:"isEndless"`
}

// CardUpdateCharc — характеристика в запросе обновления.
type CardUpdateCharc struct {
	ID    int         `json:"id"`
	Value interface{} `json:"value"`
}

// CardCreateGroup — группа карточек для POST /content/v2/cards/upload.
type CardCreateGroup struct {
	SubjectID int                 `json:"subjectID"`
	Variants  []CardCreateVariant `json:"variants"`
}

// CardCreateVariant — вариант товара внутри группы создания.
type CardCreateVariant struct {
	VendorCode      string            `json:"vendorCode"`
	Title           string            `json:"title,omitempty"`
	Description     string            `json:"description,omitempty"`
	Characteristics []CardUpdateCharc `json:"characteristics,omitempty"`
}

// ============================================================================
// Card Error List Types (POST /content/v2/cards/error/list)
// ============================================================================

// CardErrorsListRequest — запрос списка ошибок валидации карточек.
type CardErrorsListRequest struct {
	Cursor *CardErrorsCursor `json:"cursor,omitempty"`
	Order  *CardErrorsOrder  `json:"order,omitempty"`
}

// CardErrorsCursor — параметры пагинации для error list.
type CardErrorsCursor struct {
	Limit     int    `json:"limit"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	BatchUUID string `json:"batchUUID,omitempty"`
}

// CardErrorsOrder — сортировка error list.
type CardErrorsOrder struct {
	Ascending bool `json:"ascending"`
}

// CardErrorSubject — предмет или бренд в ответе error list.
type CardErrorSubject struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// CardErrorItem — батч ошибок от WB API (группировка по batchUUID).
type CardErrorItem struct {
	BatchUUID   string                      `json:"batchUUID"`
	Subjects    map[string]CardErrorSubject `json:"subjects"`
	Brands      map[string]CardErrorSubject `json:"brands"`
	VendorCodes []string                    `json:"vendorCodes"`
	Errors      map[string][]string         `json:"errors"`
}

// CardErrorsResponseCursor — курсор пагинации ответа error list.
type CardErrorsResponseCursor struct {
	Next      bool   `json:"next"`
	UpdatedAt string `json:"updatedAt"`
	BatchUUID string `json:"batchUUID"`
}

// CardErrorsListData — data-часть ответа error list.
type CardErrorsListData struct {
	Items  []CardErrorItem          `json:"items"`
	Cursor CardErrorsResponseCursor `json:"cursor"`
}

// ============================================================================
// Financial API Types (for reportDetailByPeriod)
// ============================================================================

// RealizationReportRow представляет строку из отчета реализации.
// Используется для подсчета транзакций и возвратов.
// Поля, которые могут быть null, представлены как указатели или float64.
type RealizationReportRow struct {
	RrdID              int     `json:"rrd_id"`                        // Уникальный ID записи (для пагинации)
	RealizationReportID int    `json:"realizationreport_id,omitempty"` // ID отчёта реализации
	DocTypeName        string  `json:"doc_type_name"`                 // "Продажа", "Возврат"
	SaleID             string  `json:"sale_id"`                       // ID продажи
	DateFrom           string  `json:"date_from"`                     // Начало периода
	DateTo             string  `json:"date_to"`                       // Конец периода
	SupplierArticle    string  `json:"sa_name"`                       // Артикул поставщика (API: sa_name)
	SubjectName        string  `json:"subject_name"`                  // Предмет
	NmID               int     `json:"nm_id"`                         // ID товара на WB
	BrandName          string  `json:"brand_name"`                    // Бренд
	TechSize           string  `json:"ts_name"`                       // Размер (API: ts_name)
	Barcode            string  `json:"barcode,omitempty"`             // Штрихкод
	Quantity           int     `json:"quantity"`                      // Количество (API: quantity)
	IsCancel           bool    `json:"is_cancel"`                     // Отменен
	CancelDateTime     *string `json:"cancel_date_time,omitempty"`    // Дата отмены

	// Новые поля для FBW фильтрации и более полной информации
	DeliveryMethod     string  `json:"delivery_method,omitempty"`     // Способ доставки: "FBS, (МГТ)", "FBW" и т.д.
	GiBoxTypeName      string  `json:"gi_box_type_name,omitempty"`    // Тип короба: "Монопаллета", "Короб" и т.д.
	OfficeName         string  `json:"office_name,omitempty"`         // Офис/склад
	PPVzForPay         float64 `json:"ppvz_for_pay,omitempty"`        // К выплате продавцу
	RetailPrice        float64 `json:"retail_price,omitempty"`        // Розничная цена
	RetailAmount       float64 `json:"retail_amount,omitempty"`       // Розничная сумма
	SalePercent        float64 `json:"sale_percent,omitempty"`        // Процент продажи
	CommissionPercent  float64 `json:"commission_percent,omitempty"`  // Процент комиссии
	DeliveryRub        float64 `json:"delivery_rub,omitempty"`        // Стоимость доставки
	OrderDT            string  `json:"order_dt,omitempty"`            // Дата заказа
	SaleDT             string  `json:"sale_dt,omitempty"`             // Дата продажи
	RRDT               string  `json:"rr_dt,omitempty"`               // Дата отчета

	// Поля для служебных записей (логистика, ПВЗ, удержания)
	SupplierOperName   string  `json:"supplier_oper_name,omitempty"`  // Тип операции: "Возмещение издержек...", "Удержание"
	ShkID              int64   `json:"shk_id,omitempty"`              // ID штрихкода
	Srid               string  `json:"srid,omitempty"`                // Уникальный ID
	RebillLogisticCost float64 `json:"rebill_logistic_cost,omitempty"` // Стоимость логистики
	PPVzVw             float64 `json:"ppvz_vw,omitempty"`             // Корректировка
	PPVzVwNds          float64 `json:"ppvz_vw_nds,omitempty"`         // НДС корректировки

	// Расшифровка ценообразования и затрат (из Swagger DetailReportItem)
	RetailPriceWithDiscRub    float64 `json:"retail_price_withdisc_rub,omitempty"`    // Цена со скидкой
	PPVzSppPrc               float64 `json:"ppvz_spp_prc,omitempty"`               // СПП процент
	PPVzKvwPrcBase           float64 `json:"ppvz_kvw_prc_base,omitempty"`           // Базовый % к выплате (до категорийного)
	PPVzKvwPrc               float64 `json:"ppvz_kvw_prc,omitempty"`               // % к выплате (с учетом категорийного)
	SupRatingPrcUp           float64 `json:"sup_rating_prc_up,omitempty"`           // Надбавка за рейтинг продавца
	IsKgvpV2                 float64 `json:"is_kgvp_v2,omitempty"`                 // КГВП (корпоративные goodwill)
	PPVzSalesCommission      float64 `json:"ppvz_sales_commission,omitempty"`      // Комиссия за продажу
	AcquiringFee             float64 `json:"acquiring_fee,omitempty"`              // Эквайринг (сумма)
	AcquiringPercent         float64 `json:"acquiring_percent,omitempty"`          // Эквайринг (процент)
	ProductDiscountForReport float64 `json:"product_discount_for_report,omitempty"` // Скидка на товар
	SupplierPromo            float64 `json:"supplier_promo,omitempty"`             // Промокод поставщика
	SellerPromoDiscount      float64 `json:"seller_promo_discount,omitempty"`      // Скидка продавца
	SalePricePromocodeDiscPrc float64 `json:"sale_price_promocode_discount_prc,omitempty"` // Скидка по промокоду (%)
	WibesWbDiscountPercent   float64 `json:"wibes_wb_discount_percent,omitempty"`  // Скидка WB (e-com)
	LoyaltyDiscount          float64 `json:"loyalty_discount,omitempty"`           // Скидка за лояльность
	CashbackAmount           float64 `json:"cashback_amount,omitempty"`            // Кешбэк (сумма)
	CashbackDiscount         float64 `json:"cashback_discount,omitempty"`          // Скидка кешбэка
	CashbackCommissionChange float64 `json:"cashback_commission_change,omitempty"` // Возмещение кешбэка продавцу
	Penalty                  float64 `json:"penalty,omitempty"`                   // Штраф
	Deduction                float64 `json:"deduction,omitempty"`                 // Удержание
	StorageFee               float64 `json:"storage_fee,omitempty"`               // Хранение
	Acceptance               float64 `json:"acceptance,omitempty"`                 // Приемка
	GiID                     int     `json:"gi_id,omitempty"`                     // ID товара в складе

	// Новые required-поля (swagger 13-finances.yaml, июль 2026). Без них — silent data
	// loss: json.Unmarshal без DisallowUnknownFields молча пропускал бы эти ключи.
	// Имена — из snake_case wire-схемы ответа reportDetailByPeriod (стр. 2150-2275 swagger),
	// которая совпадает со всеми существующими полями. ВАЖНО: B2B-флаг в wire называется
	// is_legal_entity (НЕ is_b2b — то camelCase-имя из параллельной референс-схемы swagger).
	B2BCustomerTin                string  `json:"b2b_customer_tin,omitempty"`                 // ИНН B2B-клиента
	OrderUID                      string  `json:"order_uid,omitempty"`                        // UID заказа (B2B)
	IsLegalEntity                 bool    `json:"is_legal_entity,omitempty"`                  // Признак B2B-сделки (wire: is_legal_entity)
	SalePriceAffiliatedDiscountPrc float64 `json:"sale_price_affiliated_discount_prc,omitempty"` // Скидка по подменному артикулу (%)
	SalePriceWholesaleDiscountPrc float64 `json:"sale_price_wholesale_discount_prc,omitempty"` // Оптовая скидка для бизнеса (%)

	// Поля под макет фин-отчёта (56 колонок, прототип export-wb-fin-report).
	// camelCase-источники — SalesReportsDetailedRes (13-finances.yaml), маппинг
	// в mapDetailedRowToRealization. В SQLite/PG sales НЕ пишутся (вне миграции).
	DeliveryAmount    int     `json:"delivery_amount,omitempty"`     // Кол-во доставок (wire: deliveryAmount)
	ReturnAmount      int     `json:"return_amount,omitempty"`       // Кол-во возвратов (wire: returnAmount)
	PPVzReward        float64 `json:"ppvz_reward,omitempty"`         // Возмещение за выдачу и возврат на ПВЗ
	PaymentProcessing string  `json:"payment_processing,omitempty"`  // Тип платежа («Комиссия за организацию платежа…»)
	AcquiringBank     string  `json:"acquiring_bank,omitempty"`      // Банк-эквайер
	UUIDPromocode     string  `json:"uuid_promocode,omitempty"`      // ID промокода
	PPVzOfficeID      int64   `json:"ppvz_office_id,omitempty"`      // Номер офиса доставки
	PPVzOfficeName    string  `json:"ppvz_office_name,omitempty"`    // Наименование офиса доставки
	PPVzSupplierName  string  `json:"ppvz_supplier_name,omitempty"`  // Партнёр
	PPVzSupplierInn   string  `json:"ppvz_supplier_inn,omitempty"`   // ИНН партнёра
	DeclarationNumber string  `json:"declaration_number,omitempty"`  // Номер таможенной декларации
	BonusTypeName     string  `json:"bonus_type_name,omitempty"`     // Обоснование штрафов и доплат
	StickerID         string  `json:"sticker_id,omitempty"`          // Стикер МП
	Country           string  `json:"country,omitempty"`             // Страна продажи
	RebillLogisticOrg string  `json:"rebill_logistic_org,omitempty"` // Организатор перевозки

	// Поля, которые salesReportDetailedRow декодирует, но маппер терял
	// (аудит 12.12): title — название карточки, orderId — ID заказа.
	Title   string `json:"title,omitempty"`
	OrderID int64  `json:"order_id,omitempty"`
}

// ReportDetailByPeriodRequest представляет запрос к API отчета реализации.
type ReportDetailByPeriodRequest struct {
	DateFrom int    `json:"dateFrom"` // YYYYMMDD
	DateTo   int    `json:"dateTo"`   // YYYYMMDD
	Limit    int    `json:"limit"`    // Макс. 100000
	RrdID    int    `json:"rrdid"`    // Для пагинации (0 при первом запросе)
}

// ReportDetailByPeriodResponse представляет ответ от API отчета реализации.
// WB API возвращает либо массив строк, либо HTTP 204 (No Content) при конце пагинации.
type ReportDetailByPeriodResponse struct {
	Rows  []RealizationReportRow `json:"rows"`  // Массив строк отчета
	Total int                    `json:"total"` // Общее количество (если есть)
	Error *string                `json:"error"` // Ошибка если есть
}

// ============================================================================
// Statistics API Types (for /api/v1/supplier/orders, /api/v1/supplier/sales)
// ============================================================================

// OrdersItem represents a single order from WB Statistics API.
// Endpoint: GET /api/v1/supplier/orders
// Response is a direct array []OrdersItem (not wrapped in an object).
// Pagination: lastChangeDate from last row → dateFrom for next page.
// End signals: HTTP 204 | empty array [].
// Retention: 90 days.
type OrdersItem struct {
	Date            string  `json:"date"`
	LastChangeDate  string  `json:"lastChangeDate"`
	WarehouseName   string  `json:"warehouseName"`
	WarehouseType   string  `json:"warehouseType"`
	CountryName     string  `json:"countryName"`
	OblastOkrugName string  `json:"oblastOkrugName"`
	RegionName      string  `json:"regionName"`
	SupplierArticle string  `json:"supplierArticle"`
	NmID            int     `json:"nmId"`
	Barcode         string  `json:"barcode"`
	Category        string  `json:"category"`
	Subject         string  `json:"subject"`
	Brand           string  `json:"brand"`
	TechSize        string  `json:"techSize"`
	IncomeID        int     `json:"incomeID"`
	IsSupply        bool    `json:"isSupply"`
	IsRealization   bool    `json:"isRealization"`
	TotalPrice      float64 `json:"totalPrice"`
	DiscountPercent int     `json:"discountPercent"`
	Spp             float64 `json:"spp"`
	FinishedPrice   float64 `json:"finishedPrice"`
	PriceWithDisc   float64 `json:"priceWithDisc"`
	IsCancel        bool    `json:"isCancel"`
	CancelDate      string  `json:"cancelDate"`
	Sticker         string  `json:"sticker"`
	GNumber         string  `json:"gNumber"`
	Srid            string  `json:"srid"`
}

// SalesItem represents a single operational sale/return from WB Statistics API.
// Endpoint: GET /api/v1/supplier/sales
// Response is a direct array []SalesItem (not wrapped in an object).
// Pagination: lastChangeDate from last row → dateFrom for next page.
// End signals: empty array [].
// Retention: 90 days. Updates every 30 minutes.
// Key difference from OrdersItem: has paymentSaleAmount + forPay, no isCancel/cancelDate.
// Primary key: saleID ("S***" = sale, "R***" = return).
type SalesItem struct {
	Date              string  `json:"date"`
	LastChangeDate    string  `json:"lastChangeDate"`
	WarehouseName     string  `json:"warehouseName"`
	WarehouseType     string  `json:"warehouseType"`
	CountryName       string  `json:"countryName"`
	OblastOkrugName   string  `json:"oblastOkrugName"`
	RegionName        string  `json:"regionName"`
	SupplierArticle   string  `json:"supplierArticle"`
	NmID              int     `json:"nmId"`
	Barcode           string  `json:"barcode"`
	Category          string  `json:"category"`
	Subject           string  `json:"subject"`
	Brand             string  `json:"brand"`
	TechSize          string  `json:"techSize"`
	IncomeID          int     `json:"incomeID"`
	IsSupply          bool    `json:"isSupply"`
	IsRealization     bool    `json:"isRealization"`
	TotalPrice        float64 `json:"totalPrice"`
	DiscountPercent   int     `json:"discountPercent"`
	Spp               float64 `json:"spp"`
	PaymentSaleAmount int     `json:"paymentSaleAmount"`
	ForPay            float64 `json:"forPay"`
	FinishedPrice     float64 `json:"finishedPrice"`
	PriceWithDisc     float64 `json:"priceWithDisc"`
	SaleID            string  `json:"saleID"`
	Sticker           string  `json:"sticker"`
	GNumber           string  `json:"gNumber"`
	Srid              string  `json:"srid"`
}

// ============================================================================
// Funnel Analytics Types (for WB Analytics API v3)
// ============================================================================

// FunnelProductMeta stores product metadata for the products table.
// Updated when funnel data is loaded from WB Analytics API v3.
type FunnelProductMeta struct {
	NmID           int     `json:"nmId"`
	VendorCode     string  `json:"vendorCode"`
	Title          string  `json:"title"`
	BrandName      string  `json:"brandName"`
	SubjectID      int     `json:"subjectId"`
	SubjectName    string  `json:"subjectName"`
	ProductRating  float64 `json:"productRating"`
	FeedbackRating float64 `json:"feedbackRating"`
	StockWB        int     `json:"stockWb"`
	StockMP        int     `json:"stockMp"`
	StockBalance   int     `json:"stockBalanceSum"`
}

// FunnelHistoryRow stores daily funnel metrics for funnel_metrics_daily table.
// One row per (nm_id, date) combination.
// Fields match /api/analytics/v3/sales-funnel/products/history response (11 fields).
type FunnelHistoryRow struct {
	NmID       int    `json:"nmId"`
	MetricDate string `json:"date"`

	// Funnel counts
	OpenCount     int `json:"openCount"`
	CartCount     int `json:"cartCount"`
	OrderCount    int `json:"orderCount"`
	BuyoutCount   int `json:"buyoutCount"`
	AddToWishlist int `json:"addToWishlistCount"`

	// Financial metrics
	OrderSum  int `json:"orderSum"`
	BuyoutSum int `json:"buyoutSum"`

	// Conversion rates
	ConversionAddToCart   float64 `json:"addToCartConversion"`
	ConversionCartToOrder float64 `json:"cartToOrderConversion"`
	ConversionBuyout      float64 `json:"buyoutPercent"`
}

// TrendingProduct represents a product with trend analysis results.
// Used in GetTrendingProducts query results.
type TrendingProduct struct {
	NmID               int     `json:"nmId"`
	Title              string  `json:"title"`
	BrandName          string  `json:"brandName"`
	Orders7d           int     `json:"orders7d"`
	OrdersPrev7d       int     `json:"ordersPrev7d"`
	OrderGrowthPercent float64 `json:"orderGrowthPercent"`
	Revenue7d          int     `json:"revenue7d"`
	RevenueGrowth      float64 `json:"revenueGrowth"`
	AvgConversion      float64 `json:"avgConversion"`
	TrendStatus        string  `json:"trendStatus"` // TRENDING_UP, TRENDING_DOWN, STABLE, NEW
}

// ============================================================================
// Aggregated Funnel Types (for /api/analytics/v3/sales-funnel/products)
// ============================================================================

// ProductTag represents a tag in product metadata.
type ProductTag struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// PeriodRange represents date range for funnel periods.
type PeriodRange struct {
	Start string `json:"start"` // YYYY-MM-DD
	End   string `json:"end"`   // YYYY-MM-DD
}

// OrderBy represents sorting parameters.
type OrderBy struct {
	Field string `json:"field"` // openCard, orders, buyouts, etc.
	Mode  string `json:"mode"`  // asc, desc
}

// FunnelAggregatedRequest represents request to /api/analytics/v3/sales-funnel/products.
type FunnelAggregatedRequest struct {
	SelectedPeriod PeriodRange `json:"selectedPeriod"`
	PastPeriod     *PeriodRange `json:"pastPeriod,omitempty"`
	NmIDs          []int        `json:"nmIds,omitempty"`
	BrandNames     []string     `json:"brandNames,omitempty"`
	SubjectIDs     []int        `json:"subjectIds,omitempty"`
	TagIDs         []int        `json:"tagIds,omitempty"`
	SkipDeletedNm  bool         `json:"skipDeletedNm,omitempty"`
	OrderBy        *OrderBy     `json:"orderBy,omitempty"`
	Limit          int          `json:"limit,omitempty"`
	Offset         int          `json:"offset,omitempty"`
}

// FunnelAggregatedResponse represents full API response from aggregated funnel endpoint.
type FunnelAggregatedResponse struct {
	Data struct {
		Products []FunnelAggregatedProduct `json:"products"`
		Currency string                   `json:"currency"`
	} `json:"data"`
}

// ProductStocks represents stock levels for a product.
// API returns this as a nested object: {"wb": 50, "mp": 20, "balanceSum": 70}
type ProductStocks struct {
	WB         int `json:"wb"`
	MP         int `json:"mp"`
	BalanceSum int `json:"balanceSum"`
}

// FunnelProductExtended extends FunnelProductMeta with tags and stocks.
type FunnelProductExtended struct {
	FunnelProductMeta
	Stocks ProductStocks `json:"stocks"`
	Tags   []ProductTag  `json:"tags"`
}

// FunnelAggregatedProduct represents one product in aggregated response.
type FunnelAggregatedProduct struct {
	Product   FunnelProductExtended     `json:"product"`
	Statistic FunnelAggregatedStatistic `json:"statistic"`
}

// FunnelAggregatedStatistic contains selected, past, and comparison periods.
type FunnelAggregatedStatistic struct {
	Selected   FunnelPeriodStats       `json:"selected"`
	Past       *FunnelPeriodStats      `json:"past,omitempty"`
	Comparison *FunnelComparisonStats  `json:"comparison,omitempty"`
}

// FunnelPeriodStats contains metrics for a single period.
type FunnelPeriodStats struct {
	Period               PeriodRange     `json:"period"`
	OpenCount            int             `json:"openCount"`
	CartCount            int             `json:"cartCount"`
	OrderCount           int             `json:"orderCount"`
	OrderSum             int             `json:"orderSum"`
	BuyoutCount          int             `json:"buyoutCount"`
	BuyoutSum            int             `json:"buyoutSum"`
	CancelCount          int             `json:"cancelCount"`
	CancelSum            int             `json:"cancelSum"`
	AvgPrice             int             `json:"avgPrice"`
	AvgOrdersCountPerDay float64         `json:"avgOrdersCountPerDay"`
	ShareOrderPercent    float64         `json:"shareOrderPercent"`
	AddToWishlist        int             `json:"addToWishlist"`
	TimeToReady          FunnelTimeToReady `json:"timeToReady"`
	LocalizationPercent  float64         `json:"localizationPercent"`
	WBClub               FunnelWBClubStats `json:"wbClub"`
	Conversions          FunnelConversionStats `json:"conversions"`
}

// FunnelTimeToReady contains order processing time metrics.
type FunnelTimeToReady struct {
	Days  int `json:"days"`
	Hours int `json:"hours"`
	Mins  int `json:"mins"`
}

// FunnelWBClubStats contains WB Club specific metrics.
type FunnelWBClubStats struct {
	OrderCount          int     `json:"orderCount"`
	OrderSum            int     `json:"orderSum"`
	BuyoutSum           int     `json:"buyoutSum"`
	BuyoutCount         int     `json:"buyoutCount"`
	CancelSum           int     `json:"cancelSum"`
	CancelCount         int     `json:"cancelCount"`
	AvgPrice            int     `json:"avgPrice"`
	BuyoutPercent       float64 `json:"buyoutPercent"`
	AvgOrderCountPerDay float64 `json:"avgOrderCountPerDay"`
}

// FunnelConversionStats contains conversion rate metrics.
type FunnelConversionStats struct {
	AddToCartPercent   float64 `json:"addToCartPercent"`
	CartToOrderPercent float64 `json:"cartToOrderPercent"`
	BuyoutPercent      float64 `json:"buyoutPercent"`
}

// FunnelComparisonStats contains comparison between periods.
type FunnelComparisonStats struct {
	OpenCountDynamic            int                      `json:"openCountDynamic"`
	CartCountDynamic            int                      `json:"cartCountDynamic"`
	OrderCountDynamic           int                      `json:"orderCountDynamic"`
	OrderSumDynamic             int                      `json:"orderSumDynamic"`
	BuyoutCountDynamic          int                      `json:"buyoutCountDynamic"`
	BuyoutSumDynamic            int                      `json:"buyoutSumDynamic"`
	CancelCountDynamic          int                      `json:"cancelCountDynamic"`
	CancelSumDynamic            int                      `json:"cancelSumDynamic"`
	AvgOrdersCountPerDayDynamic float64                  `json:"avgOrdersCountPerDayDynamic"`
	AvgPriceDynamic             int                      `json:"avgPriceDynamic"`
	ShareOrderPercentDynamic    float64                  `json:"shareOrderPercentDynamic"`
	AddToWishlistDynamic        int                      `json:"addToWishlistDynamic"`
	TimeToReadyDynamic          FunnelTimeToReady       `json:"timeToReadyDynamic"`
	LocalizationPercentDynamic  float64                  `json:"localizationPercentDynamic"`
	WBClubDynamic               FunnelWBClubDynamic    `json:"wbClubDynamic"`
	ConversionsDynamic         FunnelConversionDynamic `json:"conversions"`
}

// FunnelWBClubDynamic contains WB Club comparison metrics.
type FunnelWBClubDynamic struct {
	OrderCount          int     `json:"orderCount"`
	OrderSum            int     `json:"orderSum"`
	BuyoutSum           int     `json:"buyoutSum"`
	BuyoutCount         int     `json:"buyoutCount"`
	CancelSum           int     `json:"cancelSum"`
	CancelCount         int     `json:"cancelCount"`
	AvgPrice            int     `json:"avgPrice"`
	BuyoutPercent       float64 `json:"buyoutPercent"`
	AvgOrderCountPerDay float64 `json:"avgOrderCountPerDay"`
}

// FunnelConversionDynamic contains conversion comparison metrics.
type FunnelConversionDynamic struct {
	AddToCartPercent   float64 `json:"addToCartPercent"`
	CartToOrderPercent float64 `json:"cartToOrderPercent"`
	BuyoutPercent      float64 `json:"buyoutPercent"`
}

// FunnelAggregatedRow represents a row for funnel_metrics_aggregated table.
// Combines selected, past, and comparison data for one product.
type FunnelAggregatedRow struct {
	NmID int `json:"nmId"`

	// Period (selected)
	PeriodStart string `json:"periodStart"`
	PeriodEnd   string `json:"periodEnd"`

	// Selected period metrics
	SelectedOpenCount            int     `json:"selectedOpenCount"`
	SelectedCartCount            int     `json:"selectedCartCount"`
	SelectedOrderCount           int     `json:"selectedOrderCount"`
	SelectedOrderSum             int     `json:"selectedOrderSum"`
	SelectedBuyoutCount          int     `json:"selectedBuyoutCount"`
	SelectedBuyoutSum            int     `json:"selectedBuyoutSum"`
	SelectedCancelCount          int     `json:"selectedCancelCount"`
	SelectedCancelSum            int     `json:"selectedCancelSum"`
	SelectedAvgPrice             int     `json:"selectedAvgPrice"`
	SelectedAvgOrdersCountPerDay float64 `json:"selectedAvgOrdersCountPerDay"`
	SelectedShareOrderPercent    float64 `json:"selectedShareOrderPercent"`
	SelectedAddToWishlist        int     `json:"selectedAddToWishlist"`
	SelectedLocalizationPercent  float64 `json:"selectedLocalizationPercent"`
	SelectedTimeToReadyDays      int     `json:"selectedTimeToReadyDays"`
	SelectedTimeToReadyHours     int     `json:"selectedTimeToReadyHours"`
	SelectedTimeToReadyMins      int     `json:"selectedTimeToReadyMins"`
	// Selected WBClub
	SelectedWBClubOrderCount          int     `json:"selectedWBClubOrderCount"`
	SelectedWBClubOrderSum            int     `json:"selectedWBClubOrderSum"`
	SelectedWBClubBuyoutCount         int     `json:"selectedWBClubBuyoutCount"`
	SelectedWBClubBuyoutSum           int     `json:"selectedWBClubBuyoutSum"`
	SelectedWBClubCancelCount         int     `json:"selectedWBClubCancelCount"`
	SelectedWBClubCancelSum           int     `json:"selectedWBClubCancelSum"`
	SelectedWBClubAvgPrice            int     `json:"selectedWBClubAvgPrice"`
	SelectedWBClubBuyoutPercent       float64 `json:"selectedWBClubBuyoutPercent"`
	SelectedWBClubAvgOrderCountPerDay float64 `json:"selectedWBClubAvgOrderCountPerDay"`
	// Selected Conversions
	SelectedConversionAddToCart   float64 `json:"selectedConversionAddToCart"`
	SelectedConversionCartToOrder float64 `json:"selectedConversionCartToOrder"`
	SelectedConversionBuyout      float64 `json:"selectedConversionBuyout"`

	// Past period metrics (nullable)
	PastPeriodStart *string `json:"pastPeriodStart,omitempty"`
	PastPeriodEnd   *string `json:"pastPeriodEnd,omitempty"`
	PastOpenCount            *int     `json:"pastOpenCount,omitempty"`
	PastCartCount            *int     `json:"pastCartCount,omitempty"`
	PastOrderCount           *int     `json:"pastOrderCount,omitempty"`
	PastOrderSum             *int     `json:"pastOrderSum,omitempty"`
	PastBuyoutCount          *int     `json:"pastBuyoutCount,omitempty"`
	PastBuyoutSum            *int     `json:"pastBuyoutSum,omitempty"`
	PastCancelCount          *int     `json:"pastCancelCount,omitempty"`
	PastCancelSum            *int     `json:"pastCancelSum,omitempty"`
	PastAvgPrice             *int     `json:"pastAvgPrice,omitempty"`
	PastAvgOrdersCountPerDay *float64 `json:"pastAvgOrdersCountPerDay,omitempty"`
	PastShareOrderPercent    *float64 `json:"pastShareOrderPercent,omitempty"`
	PastAddToWishlist        *int     `json:"pastAddToWishlist,omitempty"`
	PastLocalizationPercent  *float64 `json:"pastLocalizationPercent,omitempty"`
	PastTimeToReadyDays      *int     `json:"pastTimeToReadyDays,omitempty"`
	PastTimeToReadyHours     *int     `json:"pastTimeToReadyHours,omitempty"`
	PastTimeToReadyMins      *int     `json:"pastTimeToReadyMins,omitempty"`
	// Past WBClub
	PastWBClubOrderCount          *int     `json:"pastWBClubOrderCount,omitempty"`
	PastWBClubOrderSum            *int     `json:"pastWBClubOrderSum,omitempty"`
	PastWBClubBuyoutCount         *int     `json:"pastWBClubBuyoutCount,omitempty"`
	PastWBClubBuyoutSum           *int     `json:"pastWBClubBuyoutSum,omitempty"`
	PastWBClubCancelCount         *int     `json:"pastWBClubCancelCount,omitempty"`
	PastWBClubCancelSum           *int     `json:"pastWBClubCancelSum,omitempty"`
	PastWBClubAvgPrice            *int     `json:"pastWBClubAvgPrice,omitempty"`
	PastWBClubBuyoutPercent       *float64 `json:"pastWBClubBuyoutPercent,omitempty"`
	PastWBClubAvgOrderCountPerDay *float64 `json:"pastWBClubAvgOrderCountPerDay,omitempty"`
	// Past Conversions
	PastConversionAddToCart   *float64 `json:"pastConversionAddToCart,omitempty"`
	PastConversionCartToOrder *float64 `json:"pastConversionCartToOrder,omitempty"`
	PastConversionBuyout      *float64 `json:"pastConversionBuyout,omitempty"`

	// Comparison metrics (nullable)
	ComparisonOpenCountDynamic            *int     `json:"comparisonOpenCountDynamic,omitempty"`
	ComparisonCartCountDynamic            *int     `json:"comparisonCartCountDynamic,omitempty"`
	ComparisonOrderCountDynamic           *int     `json:"comparisonOrderCountDynamic,omitempty"`
	ComparisonOrderSumDynamic             *int     `json:"comparisonOrderSumDynamic,omitempty"`
	ComparisonBuyoutCountDynamic          *int     `json:"comparisonBuyoutCountDynamic,omitempty"`
	ComparisonBuyoutSumDynamic            *int     `json:"comparisonBuyoutSumDynamic,omitempty"`
	ComparisonCancelCountDynamic          *int     `json:"comparisonCancelCountDynamic,omitempty"`
	ComparisonCancelSumDynamic            *int     `json:"comparisonCancelSumDynamic,omitempty"`
	ComparisonAvgOrdersCountPerDayDynamic *float64 `json:"comparisonAvgOrdersCountPerDayDynamic,omitempty"`
	ComparisonAvgPriceDynamic             *int     `json:"comparisonAvgPriceDynamic,omitempty"`
	ComparisonShareOrderPercentDynamic    *float64 `json:"comparisonShareOrderPercentDynamic,omitempty"`
	ComparisonAddToWishlistDynamic        *int     `json:"comparisonAddToWishlistDynamic,omitempty"`
	ComparisonLocalizationPercentDynamic  *float64 `json:"comparisonLocalizationPercentDynamic,omitempty"`
	ComparisonTimeToReadyDays             *int     `json:"comparisonTimeToReadyDays,omitempty"`
	ComparisonTimeToReadyHours            *int     `json:"comparisonTimeToReadyHours,omitempty"`
	ComparisonTimeToReadyMins             *int     `json:"comparisonTimeToReadyMins,omitempty"`
	// Comparison WBClub
	ComparisonWBClubOrderCount          *int     `json:"comparisonWBClubOrderCount,omitempty"`
	ComparisonWBClubOrderSum            *int     `json:"comparisonWBClubOrderSum,omitempty"`
	ComparisonWBClubBuyoutCount         *int     `json:"comparisonWBClubBuyoutCount,omitempty"`
	ComparisonWBClubBuyoutSum           *int     `json:"comparisonWBClubBuyoutSum,omitempty"`
	ComparisonWBClubCancelCount         *int     `json:"comparisonWBClubCancelCount,omitempty"`
	ComparisonWBClubCancelSum           *int     `json:"comparisonWBClubCancelSum,omitempty"`
	ComparisonWBClubAvgPrice            *int     `json:"comparisonWBClubAvgPrice,omitempty"`
	ComparisonWBClubBuyoutPercent       *float64 `json:"comparisonWBClubBuyoutPercent,omitempty"`
	ComparisonWBClubAvgOrderCountPerDay *float64 `json:"comparisonWBClubAvgOrderCountPerDay,omitempty"`
	// Comparison Conversions
	ComparisonConversionAddToCart   *float64 `json:"comparisonConversionAddToCart,omitempty"`
	ComparisonConversionCartToOrder *float64 `json:"comparisonConversionCartToOrder,omitempty"`
	ComparisonConversionBuyout      *float64 `json:"comparisonConversionBuyout,omitempty"`

	// Metadata
	Currency string `json:"currency"`
}

// ============================================================================
// Stock Warehouse Types (for WB Analytics API — new endpoint)
// ============================================================================

// StockWarehouseItem represents a single warehouse stock record from the new API.
// POST /api/analytics/v1/stocks-report/wb-warehouses
type StockWarehouseItem struct {
	NmID            int64  `json:"nmId"`
	ChrtID          int64  `json:"chrtId"`
	WarehouseID     int64  `json:"warehouseId"`
	WarehouseName   string `json:"warehouseName"`
	RegionName      string `json:"regionName"`
	Quantity        int64  `json:"quantity"`
	InWayToClient   int64  `json:"inWayToClient"`
	InWayFromClient int64  `json:"inWayFromClient"`
}

// StocksWarehouseAPIResponse wraps the API response for stocks warehouse endpoint.
// POST /api/analytics/v1/stocks-report/wb-warehouses
type StocksWarehouseAPIResponse struct {
	Data struct {
		Items []StockWarehouseItem `json:"items"`
	} `json:"data"`
	Error     bool   `json:"error"`
	ErrorText string `json:"errorText"`
}

// ============================================================================
// Stock History CSV Report Types (Analytics API — async reports)
// ============================================================================

// StockHistoryReportRequest creates a task to generate stock history CSV report.
// POST /api/v2/nm-report/downloads
//
// Report types:
//   - STOCK_HISTORY_REPORT_CSV: metrics with monthly columns
//   - STOCK_HISTORY_DAILY_CSV: daily stock levels
type StockHistoryReportRequest struct {
	ID             string                    `json:"id"` // UUID generated by seller
	ReportType     string                    `json:"reportType"`
	UserReportName string                    `json:"userReportName,omitempty"`
	Params         StockHistoryReportParams  `json:"params"`
}

// StockHistoryReportParams contains report generation parameters.
type StockHistoryReportParams struct {
	CurrentPeriod      StockHistoryPeriod `json:"currentPeriod"`
	StockType          string             `json:"stockType"` // "", "wb", or "mp"
	SkipDeletedNm      bool               `json:"skipDeletedNm"`
	AvailabilityFilters []string          `json:"availabilityFilters,omitempty"` // for metrics only
	OrderBy            *StockHistoryOrderBy `json:"orderBy,omitempty"`           // for metrics only
	NmIds              []int64            `json:"nmIds,omitempty"`
	SubjectIds         []int              `json:"subjectIds,omitempty"`
	BrandNames         []string           `json:"brandNames,omitempty"`
	TagIds             []int64            `json:"tagIds,omitempty"`
}

// StockHistoryPeriod defines date range for the report.
// Start date cannot be earlier than 3 months from current date.
type StockHistoryPeriod struct {
	Start string `json:"start"` // YYYY-MM-DD
	End   string `json:"end"`   // YYYY-MM-DD
}

// StockHistoryOrderBy defines sorting for metrics report.
type StockHistoryOrderBy struct {
	Field string `json:"field"` // avgOrders, stockCount, etc.
	Mode  string `json:"mode"`  // asc, desc
}

// StockHistoryReportCreateResponse is the response when creating a report.
type StockHistoryReportCreateResponse struct {
	Data string `json:"data"` // "Началось формирование файла/отчета"
}

// Stock history report statuses.
const (
	StockHistoryStatusWaiting    = "WAITING"
	StockHistoryStatusProcessing = "PROCESSING"
	StockHistoryStatusSuccess    = "SUCCESS"
	StockHistoryStatusRetry      = "RETRY"
	StockHistoryStatusFailed     = "FAILED"
)

// StockHistoryReportItem represents a report in the list.
type StockHistoryReportItem struct {
	ID        string `json:"id"`         // UUID
	Status    string `json:"status"`     // WAITING, PROCESSING, SUCCESS, RETRY, FAILED
	Name      string `json:"name"`
	Size      int64  `json:"size"`       // bytes
	StartDate string `json:"startDate"`  // YYYY-MM-DD
	EndDate   string `json:"endDate"`    // YYYY-MM-DD
	CreatedAt string `json:"createdAt"`  // "2024-06-26 20:05:32"
}

// StockHistoryReportListResponse is the response for listing reports.
type StockHistoryReportListResponse struct {
	Data []StockHistoryReportItem `json:"data"`
}

// ============================================================================
// NM Report Funnel Types (Seller Analytics API — async CSV reports)
// ============================================================================

// NmReportFunnelRequest creates a task to generate funnel CSV report.
// POST /api/v2/nm-report/downloads
//
// Report types:
//   - DETAIL_HISTORY_REPORT: funnel metrics per nmID per day
//   - GROUPED_HISTORY_REPORT: funnel metrics aggregated by subject/brand/tag per day
type NmReportFunnelRequest struct {
	ID             string               `json:"id"` // UUID generated by seller
	ReportType     string               `json:"reportType"`
	UserReportName string               `json:"userReportName,omitempty"`
	Params         NmReportFunnelParams `json:"params"`
}

// NmReportFunnelParams contains funnel report generation parameters.
// NOTE: Unlike stock-history, funnel reports use flat startDate/endDate (not currentPeriod).
type NmReportFunnelParams struct {
	StartDate        string  `json:"startDate"`                  // YYYY-MM-DD (required)
	EndDate          string  `json:"endDate"`                    // YYYY-MM-DD (required)
	AggregationLevel string  `json:"aggregationLevel,omitempty"` // day (default), week, month
	NmIds            []int64 `json:"nmIDs,omitempty"`            // up to 1000, empty = all
	SubjectIds       []int   `json:"subjectIds,omitempty"`
	BrandNames       []string `json:"brandNames,omitempty"`
	TagIds           []int64 `json:"tagIds,omitempty"`
	SkipDeletedNm    bool    `json:"skipDeletedNm,omitempty"`
}

// ============================================================================
// Region Sale Types (Seller Analytics API — /api/v1/analytics/region-sale)
// ============================================================================

// RegionSaleItem represents a single row from the region sale report.
// GET /api/v1/analytics/region-sale?dateFrom=...&dateTo=...
//
// Grain: one row per (nm_id, city_name, region_name, country_name) for the requested period.
type RegionSaleItem struct {
	CityName                 string  `json:"cityName"`
	CountryName              string  `json:"countryName"`
	FoName                   string  `json:"foName"`
	NmID                     int     `json:"nmID"`
	RegionName               string  `json:"regionName"`
	Sa                       string  `json:"sa"`
	SaleInvoiceCostPrice     float64 `json:"saleInvoiceCostPrice"`
	SaleInvoiceCostPricePerc float64 `json:"saleInvoiceCostPricePerc"`
	SaleItemInvoiceQty       int     `json:"saleItemInvoiceQty"`
}

// RegionSaleResponse wraps the API response for the region sale endpoint.
type RegionSaleResponse struct {
	Report []RegionSaleItem `json:"report"`
}

// ============================================================================
// Product Prices Types (Discounts-Prices API — /api/v2/list/goods/filter)
// ============================================================================

// ProductPrice represents price data for a single product from the Discounts-Prices API.
// Prices are extracted from sizes[0] since all sizes have the same price.
type ProductPrice struct {
	NmID                int     `json:"nmID"`
	VendorCode          string  `json:"vendorCode"`
	Price               int     `json:"price"`
	DiscountedPrice     float64 `json:"discountedPrice"`
	ClubDiscountedPrice float64 `json:"clubDiscountedPrice"`
	Discount            int     `json:"discount"`
	ClubDiscount        int     `json:"clubDiscount"`
	Currency            string  `json:"currencyIsoCode4217"`
	EditableSizePrice   bool    `json:"editableSizePrice"`
}

// PricesResponse is the API response for GET /api/v2/list/goods/filter.
type PricesResponse struct {
	Data struct {
		ListGoods []PricesResponseItem `json:"listGoods"`
	} `json:"data"`
	Error     bool   `json:"error"`
	ErrorText string `json:"errorText"`
}

// PricesResponseItem is a single product in the prices API response.
type PricesResponseItem struct {
	NmID                int          `json:"nmID"`
	VendorCode          string       `json:"vendorCode"`
	Sizes               []PriceSize  `json:"sizes"`
	Discount            int          `json:"discount"`
	ClubDiscount        int          `json:"clubDiscount"`
	CurrencyIsoCode4217 string       `json:"currencyIsoCode4217"`
	EditableSizePrice   bool         `json:"editableSizePrice"`
}

// PriceSize holds price data for a single size variant.
type PriceSize struct {
	SizeID              int     `json:"sizeID"`
	Price               int     `json:"price"`
	DiscountedPrice     float64 `json:"discountedPrice"`
	ClubDiscountedPrice float64 `json:"clubDiscountedPrice"`
	TechSizeName        string  `json:"techSizeName"`
}

// ============================================================================
// Warehouse Remains Report Types (Seller Analytics API — async report)
// ============================================================================

// WarehouseRemainsCreateResponse — GET /api/v1/warehouse_remains
// Returns task ID for the async warehouse remains report.
type WarehouseRemainsCreateResponse struct {
	Data struct {
		TaskID string `json:"taskId"`
	} `json:"data"`
}

// WarehouseRemainsStatusResponse — GET /api/v1/warehouse_remains/tasks/{id}/status
// Returns current status of the report generation task.
type WarehouseRemainsStatusResponse struct {
	Data struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"data"`
}

// WarehouseRemainsItem — one product from the download response.
// GET /api/v1/warehouse_remains/tasks/{id}/download returns bare JSON array of these.
// Each item contains nested Warehouses[] that must be flattened for storage.
type WarehouseRemainsItem struct {
	Brand       string                   `json:"brand"`
	SubjectName string                   `json:"subjectName"`
	VendorCode  string                   `json:"vendorCode"`
	NmID        int64                    `json:"nmId"`
	Barcode     string                   `json:"barcode"`
	TechSize    string                   `json:"techSize"`
	Volume      float64                  `json:"volume"`
	Warehouses  []WarehouseRemainsEntry  `json:"warehouses"`
}

// WarehouseRemainsEntry — nested warehouse entry inside WarehouseRemainsItem.
// One item may have multiple warehouses → flattened to one row per (item × warehouse).
type WarehouseRemainsEntry struct {
	WarehouseName string `json:"warehouseName"`
	Quantity      int64  `json:"quantity"`
}

// Warehouse Remains report task statuses.
const (
	WrStatusNew        = "new"
	WrStatusProcessing = "processing"
	WrStatusDone       = "done"
	WrStatusPurged     = "purged"
	WrStatusCanceled   = "canceled"
)

// ============================================================================
// Measurement Penalties Types (Seller Analytics API — /api/analytics/v1/measurement-penalties)
// ============================================================================

// MeasurementPenaltyItem — одна запись штрафа за неверные габариты упаковки.
// GET /api/analytics/v1/measurement-penalties
//
// WB физически измеряет товары на складе. Если реальные габариты больше заявленных в карточке
// (volume > volumeSup), продавец платит штраф за "занижение габаритов".
// Штраф может быть отменён (isValid=false) — тогда появляется reversalAmount.
type MeasurementPenaltyItem struct {
	NmId        int     `json:"nmId"`        // Артикул WB (товар)
	SubjectName string  `json:"subjectName"` // Категория товара ("Кроссовки")
	DimId       int     `json:"dimId"`       // ID замера — natural key
	PrcOver     float64 `json:"prcOver"`     // На сколько % реальный объём > заявленного

	// Фактические замеры (склад WB)
	Volume float64 `json:"volume"` // Объём, литры
	Width  float64 `json:"width"`  // Ширина, см (WB может вернуть дробное, напр. 39.3)
	Length float64 `json:"length"` // Длина, см
	Height float64 `json:"height"` // Высота, см

	// Заявленные габариты (карточка продавца) — Sup = Supplier
	VolumeSup float64 `json:"volumeSup"` // Объём, литры
	WidthSup  float64 `json:"widthSup"`  // Ширина, см
	LengthSup float64 `json:"lengthSup"` // Длина, см
	HeightSup float64 `json:"heightSup"` // Высота, см

	// Доказательства и дата
	PhotoUrls []string `json:"photoUrls"` // Ссылки на фото замера
	DtBonus   string   `json:"dtBonus"`   // Дата начисления штрафа (YYYY-MM-DDTHH:MM:SS)

	// Статус: confirmed / cancelled
	IsValid   bool    `json:"isValid"`     // true = штраф подтверждён, false = отменён
	IsValidDt string  `json:"isValidDt"`   // Дата подтверждения/отмены

	// Деньги
	ReversalAmount float64 `json:"reversalAmount"` // Сумма возврата (если штраф отменён)
	PenaltyAmount  float64 `json:"penaltyAmount"`  // Сумма штрафа, ₽
}

// MeasurementPenaltiesResponse — ответ API measurement-penalties.
// Offset-пагинация: limit/offset/total.
type MeasurementPenaltiesResponse struct {
	Data struct {
		Reports []MeasurementPenaltyItem `json:"reports"`
		Total   int                      `json:"total"`
	} `json:"data"`
}

// ============================================================================
// Stock Products Types (Seller Analytics API — /api/v2/stocks-report/products/products)
// ============================================================================

// DurationMetrics represents a duration with special negative values.
// -1 = infinite, -2 = zero, -3 = not calculated, -4 = absent entire period.
type DurationMetrics struct {
	Days  int `json:"days"`
	Hours int `json:"hours"`
}

// PriceRange represents current product price range.
// Swagger: type integer, format uint64 — NOT float.
type PriceRange struct {
	MinPrice int64 `json:"minPrice"`
	MaxPrice int64 `json:"maxPrice"`
}

// FloatGraphByPeriodItem represents avg orders by month data.
type FloatGraphByPeriodItem struct {
	Start string  `json:"start"` // format: date
	End   string  `json:"end"`   // format: date
	Value float64 `json:"value"`
}

// TableOrderBy specifies sort field and direction.
type TableOrderBy struct {
	Field string `json:"field"` // TableGroupField enum values
	Mode  string `json:"mode"`  // "asc" or "desc"
}

// StockProductMetrics — 22 metric fields from TableCommonMetrics + product extensions.
// Types verified against Swagger 11-analytics.yaml (Phase 1 verification).
type StockProductMetrics struct {
	// Counts and sums (Swagger: integer uint64 → Go int64, PG BIGINT)
	OrdersCount     int64 `json:"ordersCount"`
	OrdersSum       int64 `json:"ordersSum"`
	BuyoutCount     int64 `json:"buyoutCount"`
	BuyoutSum       int64 `json:"buyoutSum"`
	BuyoutPercent   int   `json:"buyoutPercent"` // Swagger: integer uint32, bounded 0-100
	StockCount      int64 `json:"stockCount"`
	StockSum        int64 `json:"stockSum"`
	ToClientCount   int64 `json:"toClientCount"`
	FromClientCount int64 `json:"fromClientCount"`

	// Float values (Swagger: number float64)
	AvgOrders float64 `json:"avgOrders"`

	// Duration metrics (Swagger: integer int32, special negatives -1..-4)
	SaleRate          DurationMetrics `json:"saleRate"`
	AvgStockTurnover  DurationMetrics `json:"avgStockTurnover"`
	OfficeMissingTime DurationMetrics `json:"officeMissingTime"`

	// Lost metrics (Swagger: number float64, special negatives: <0 ≠ -2 = not calc, -2 = zero)
	LostOrdersCount  float64 `json:"lostOrdersCount"`
	LostOrdersSum    float64 `json:"lostOrdersSum"`
	LostBuyoutsCount float64 `json:"lostBuyoutsCount"`
	LostBuyoutsSum   float64 `json:"lostBuyoutsSum"`

	// Avg orders by month
	AvgOrdersByMonth []FloatGraphByPeriodItem `json:"avgOrdersByMonth"`

	// Product-specific extensions
	CurrentPrice PriceRange `json:"currentPrice"`
	Availability string     `json:"availability"` // enum: deficient, actual, balanced, nonActual, nonLiquid, invalidData
}

// StockProductItem — one product from TableProductItemSt.
// POST /api/v2/stocks-report/products/products
type StockProductItem struct {
	NmID        int64  `json:"nmID"` // Swagger: integer int64
	IsDeleted   bool   `json:"isDeleted"`
	SubjectName string `json:"subjectName"`
	Name        string `json:"name"`
	VendorCode  string `json:"vendorCode"`
	BrandName   string `json:"brandName"`
	MainPhoto   string `json:"mainPhoto"`
	HasSizes    bool   `json:"hasSizes"`
	Metrics     StockProductMetrics `json:"metrics"`
}

// StockProductRequest — TableProductRequest (CommonProductFilters + limit/offset).
// PeriodInv: format date (YYYY-MM-DD), max 3 months back.
type StockProductRequest struct {
	// CommonProductFilters fields
	NmIDs               []int        `json:"nmIDs,omitempty"`
	SubjectID           int          `json:"subjectID,omitempty"`
	BrandName           string       `json:"brandName,omitempty"`
	TagID               int64        `json:"tagID,omitempty"`
	CurrentPeriod       PeriodInv    `json:"currentPeriod"`
	StockType           string       `json:"stockType"`            // "", "wb", "mp"
	SkipDeletedNm       bool         `json:"skipDeletedNm"`
	OrderBy             TableOrderBy `json:"orderBy"`
	AvailabilityFilters []string     `json:"availabilityFilters"`

	// Pagination (Swagger: limit max 1000 default 100, offset required)
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// PeriodInv — date range, max 3 months back.
// format: date → "2006-01-02" (NOT date-time, no T suffix).
type PeriodInv struct {
	Start string `json:"start"` // YYYY-MM-DD
	End   string `json:"end"`   // YYYY-MM-DD
}

// StockProductResponse — wraps TableProductResponse.
type StockProductResponse struct {
	Data struct {
		Items    []StockProductItem `json:"items"`
		Currency string             `json:"currency"`
	} `json:"data"`
	Error     bool   `json:"error"`
	ErrorText string `json:"errorText"`
}