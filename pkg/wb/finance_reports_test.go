package wb

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// TestMapDetailedRow_Parity проверяет, что все ключевые поля
// RealizationReportRow корректно восстанавливаются из camelCase ответа
// нового finance endpoint. WB inconsistent: числовые поля могут прийти
// строкой ("retailPrice":"1249") или числом ("sellerPromo":0). Образец
// смешан намеренно; основан на реальном ответе finance-api от 2026-07-16.
func TestMapDetailedRow_Parity(t *testing.T) {
	// Числовые поля — вперемешку string/number (как реально отдаёт finance API).
	raw := `[{
		"reportId": 1234567,
		"dateFrom": "2026-03-16",
		"dateTo": "2026-03-22",
		"createDate": "2026-03-23",
		"currency": "RUB",
		"reportType": 1,
		"rrdId": 1232610467,
		"giId": 123456,
		"subjectName": "Мини-печи",
		"nmId": 1234567,
		"brandName": "BlahBlah",
		"vendorCode": "MAB123",
		"title": "ДС тарелка",
		"techSize": "0",
		"sku": "1231312352310",
		"docTypeName": "Продажа",
		"quantity": 1,
		"retailPrice": "1249",
		"retailAmount": "367",
		"salePercent": 0,
		"commissionPercent": 24,
		"officeName": "Коледино",
		"sellerOperName": "Продажа",
		"orderDt": "2026-03-14T00:00:00Z",
		"saleDt": "2026-03-21T00:00:00Z",
		"rrDate": "2026-03-21",
		"shkId": 1239159661,
		"retailPriceWithDisc": "399.68",
		"giBoxTypeName": "Монопаллета",
		"deliveryMethod": "FBS, (МГТ)",
		"srid": "0f1c3999172603062979867564654dac5b702849",
		"orderId": 2816993144,
		"isB2b": false,
		"ppvzSalesCommission": "23.74",
		"forPay": "376.99",
		"acquiringFee": "14.89",
		"acquiringPercent": 4.06,
		"vw": "22.25",
		"vwNds": "4.45",
		"penalty": "231.35",
		"deduction": "6354",
		"paidStorage": "12647.29",
		"paidAcceptance": "865",
		"deliveryService": "55.5",
		"spp": 25.31,
		"kvwBase": 24.15,
		"kvw": 1.81,
		"supRatingUp": 0.5,
		"isKgvpV2": 0,
		"productDiscountForReport": 10,
		"sellerPromo": 0,
		"sellerPromoDiscount": 3,
		"wibesDiscountPercent": 1,
		"cashbackAmount": "2",
		"cashbackDiscount": "19",
		"cashbackCommissionChange": "0.2",
		"loyaltyDiscount": 5,
		"salePricePromocodeDiscountPrc": 0,
		"salePriceAffiliatedDiscountPrc": 0,
		"salePriceWholesaleDiscountPrc": 0,
		"b2bCustomerTin": "010101010101",
		"orderUid": "id375f16c4bec295d9995393af803ff7b",
		"deliveryAmount": 1,
		"returnAmount": 0,
		"ppvzReward": "12.3",
		"paymentProcessing": "Комиссия за организацию платежа с НДС",
		"acquiringBank": "Тинькофф",
		"uuidPromocode": "promo-abc-123",
		"ppvzOfficeId": 105383,
		"ppvzOfficeName": "Москва Москва Очаковское шоссе 6к2",
		"ppvzSupplierName": "ИП Жасмин",
		"ppvzSupplierInn": "010101010101",
		"declarationNumber": "10702020/120826/0001234",
		"bonusTypeName": "Штраф МП. Невыполненный заказ (отмена клиентом после недовоза)",
		"stickerId": "1964038895",
		"country": "Россия",
		"rebillLogisticOrg": "ИП Иванов Иван Иванович(123456789012)"
	}]`

	var rows []salesReportDetailedRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("want 1 row, got %d", len(rows))
	}

	got := mapDetailedRowToRealization(rows[0])

	// Проверка всех групп полей.
	checks := []struct {
		name string
		got  float64
		want float64
	}{
		{"PPVzForPay (forPay)", got.PPVzForPay, 376.99},
		{"RetailPrice", got.RetailPrice, 1249},
		{"RetailAmount", got.RetailAmount, 367},
		{"CommissionPercent", got.CommissionPercent, 24},
		{"DeliveryRub (deliveryService)", got.DeliveryRub, 55.5},
		{"RetailPriceWithDiscRub", got.RetailPriceWithDiscRub, 399.68},
		{"PPVzSppPrc (spp)", got.PPVzSppPrc, 25.31},
		{"PPVzKvwPrcBase (kvwBase)", got.PPVzKvwPrcBase, 24.15},
		{"PPVzKvwPrc (kvw)", got.PPVzKvwPrc, 1.81},
		{"SupRatingPrcUp", got.SupRatingPrcUp, 0.5},
		{"PPVzSalesCommission", got.PPVzSalesCommission, 23.74},
		{"AcquiringFee", got.AcquiringFee, 14.89},
		{"AcquiringPercent", got.AcquiringPercent, 4.06},
		{"PPVzVw (vw)", got.PPVzVw, 22.25},
		{"PPVzVwNds (vwNds)", got.PPVzVwNds, 4.45},
		{"Penalty", got.Penalty, 231.35},
		{"Deduction", got.Deduction, 6354},
		{"StorageFee (paidStorage)", got.StorageFee, 12647.29},
		{"Acceptance (paidAcceptance)", got.Acceptance, 865},
		{"CashbackAmount", got.CashbackAmount, 2},
		{"CashbackDiscount", got.CashbackDiscount, 19},
		{"CashbackCommissionChange", got.CashbackCommissionChange, 0.2},
	}
	for _, c := range checks {
		if !floatEq(c.got, c.want) {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}

	// ID / строковые поля.
	if got.RrdID != 1232610467 {
		t.Errorf("RrdID = %d, want 1232610467", got.RrdID)
	}
	if got.RealizationReportID != 1234567 {
		t.Errorf("RealizationReportID = %d, want 1234567", got.RealizationReportID)
	}
	if got.NmID != 1234567 {
		t.Errorf("NmID = %d, want 1234567", got.NmID)
	}
	if got.SupplierArticle != "MAB123" {
		t.Errorf("SupplierArticle = %q (vendorCode mapping), want MAB123", got.SupplierArticle)
	}
	if got.TechSize != "0" {
		t.Errorf("TechSize = %q (techSize mapping), want 0", got.TechSize)
	}
	if got.Barcode != "1231312352310" {
		t.Errorf("Barcode = %q (sku mapping), want 1231312352310", got.Barcode)
	}
	if got.RRDT != "2026-03-21" {
		t.Errorf("RRDT = %q (rrDate mapping), want 2026-03-21", got.RRDT)
	}
	if got.Srid != "0f1c3999172603062979867564654dac5b702849" {
		t.Errorf("Srid = %q, want hex id", got.Srid)
	}
	if got.B2BCustomerTin != "010101010101" {
		t.Errorf("B2BCustomerTin = %q, want 010101010101", got.B2BCustomerTin)
	}
	if got.OrderUID != "id375f16c4bec295d9995393af803ff7b" {
		t.Errorf("OrderUID = %q (orderUid mapping), want basket id", got.OrderUID)
	}
	if got.IsLegalEntity != false {
		t.Errorf("IsLegalEntity = %v (isB2b mapping), want false", got.IsLegalEntity)
	}

	// Поля макета фин-отчёта (export-wb-fin-report): серые колонки AM–AP и
	// синие, добранные из SalesReportsDetailedRes в 2026-08.
	if got.DeliveryAmount != 1 {
		t.Errorf("DeliveryAmount = %d, want 1", got.DeliveryAmount)
	}
	if got.ReturnAmount != 0 {
		t.Errorf("ReturnAmount = %d, want 0", got.ReturnAmount)
	}
	if !floatEq(got.PPVzReward, 12.3) {
		t.Errorf("PPVzReward = %v (ppvzReward mapping), want 12.3", got.PPVzReward)
	}
	if got.PaymentProcessing != "Комиссия за организацию платежа с НДС" {
		t.Errorf("PaymentProcessing = %q («Тип платежа»), wrong", got.PaymentProcessing)
	}
	if got.AcquiringBank != "Тинькофф" {
		t.Errorf("AcquiringBank = %q, want Тинькофф", got.AcquiringBank)
	}
	if got.UUIDPromocode != "promo-abc-123" {
		t.Errorf("UUIDPromocode = %q, want promo-abc-123", got.UUIDPromocode)
	}
	if got.PPVzOfficeID != 105383 {
		t.Errorf("PPVzOfficeID = %d, want 105383", got.PPVzOfficeID)
	}
	if got.PPVzOfficeName != "Москва Москва Очаковское шоссе 6к2" {
		t.Errorf("PPVzOfficeName = %q, wrong", got.PPVzOfficeName)
	}
	if got.PPVzSupplierName != "ИП Жасмин" {
		t.Errorf("PPVzSupplierName = %q, want ИП Жасмин", got.PPVzSupplierName)
	}
	if got.PPVzSupplierInn != "010101010101" {
		t.Errorf("PPVzSupplierInn = %q, want 010101010101", got.PPVzSupplierInn)
	}
	if got.DeclarationNumber == "" {
		t.Errorf("DeclarationNumber пуст — потеряно поле declarationNumber")
	}
	if got.BonusTypeName == "" {
		t.Errorf("BonusTypeName пуст — потеряно поле bonusTypeName")
	}
	if got.StickerID != "1964038895" {
		t.Errorf("StickerID = %q, want 1964038895", got.StickerID)
	}
	if got.Country != "Россия" {
		t.Errorf("Country = %q, want Россия", got.Country)
	}
	if got.RebillLogisticOrg == "" {
		t.Errorf("RebillLogisticOrg пуст — потеряно поле rebillLogisticOrg")
	}
	// audit 12.12: title/orderId декодировались, но терялись в маппере.
	if got.Title != "ДС тарелка" {
		t.Errorf("Title = %q, want \"ДС тарелка\"", got.Title)
	}
	if got.OrderID != 2816993144 {
		t.Errorf("OrderID = %d, want 2816993144", got.OrderID)
	}
}

// TestFlexFloat_NumberAndString покрывает, что flexFloat принимает оба формата
// finance API — число и строку в кавычках — и не падает на невалидных/пустых.
func TestFlexFloat_NumberAndString(t *testing.T) {
	cases := []struct {
		json string
		want float64
	}{
		{`1249`, 1249},
		{`"1249"`, 1249},
		{`14.89`, 14.89},
		{`"14.89"`, 14.89},
		{`""`, 0},
		{`"not-a-number"`, 0},
		{`0`, 0},
		{`null`, 0},
		{`-5.5`, -5.5},
		{`"-5.5"`, -5.5},
	}
	for _, c := range cases {
		var f flexFloat
		if err := json.Unmarshal([]byte(c.json), &f); err != nil {
			t.Errorf("Unmarshal(%s) unexpected error: %v", c.json, err)
			continue
		}
		if !floatEq(float64(f), c.want) {
			t.Errorf("Unmarshal(%s) = %v, want %v", c.json, float64(f), c.want)
		}
	}
}

func floatEq(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

// TestSalesReportDetailedPage_FinanceKeyUsedImmediately проверяет, что при
// заданном SetFinanceKey запрос уходит СРАЗУ с этим ключом — без
// предварительной попытки с apiKey. Это критично: каждый лишний запрос под
// тем же seller-UUID насыщает глобальный лимит продавца (429
// "Limited by global limiter, per seller").
func TestSalesReportDetailedPage_FinanceKeyUsedImmediately(t *testing.T) {
	var (
		mu       sync.Mutex
		auths    []string
		reqCount int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		reqCount++
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"rrdId":42,"nmId":1,"vendorCode":"X1"}]`)
	}))
	defer srv.Close()

	c := New("WB_STAT")
	c.SetFinanceKey("WB_API_KEY_value")
	c.SetHTTPClient(srv.Client())

	page, err := c.SalesReportDetailedPage(context.Background(), srv.URL, 1, 1,
		SalesReportsDetailedReq{DateFrom: "2026-07-18", DateTo: "2026-07-18"})
	if err != nil {
		t.Fatalf("SalesReportDetailedPage: %v", err)
	}

	// Ровно один запрос — никаких двойных попыток.
	if got, want := reqCount, 1; got != want {
		t.Errorf("request count = %d, want %d (no double-request)", got, want)
	}
	if len(auths) != 1 {
		t.Fatalf("auths recorded = %d, want 1", len(auths))
	}
	if auths[0] != "WB_API_KEY_value" {
		t.Errorf("Authorization = %q, want WB_API_KEY_value (financeKey first)", auths[0])
	}
	if len(page.Rows) != 1 || page.Rows[0].RrdID != 42 {
		t.Errorf("unexpected page rows: %+v", page.Rows)
	}
}

// TestSalesReportDetailedPage_NoFinanceKeyUsesApiKey проверяет откат к apiKey,
// когда financeKey не задан. Это поведение для вызывающих, которые не знают о
// finance endpoint (никаких регрессий для остальных потребителей *wb.Client).
func TestSalesReportDetailedPage_NoFinanceKeyUsesApiKey(t *testing.T) {
	var (
		mu    sync.Mutex
		auths []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"rrdId":1,"nmId":1}]`)
	}))
	defer srv.Close()

	c := New("WB_STAT") // без SetFinanceKey
	c.SetHTTPClient(srv.Client())

	_, err := c.SalesReportDetailedPage(context.Background(), srv.URL, 1, 1,
		SalesReportsDetailedReq{DateFrom: "2026-07-18", DateTo: "2026-07-18"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(auths) != 1 || auths[0] != "WB_STAT" {
		t.Errorf("Authorization = %v, want [WB_STAT] (apiKey fallback)", auths)
	}
}
