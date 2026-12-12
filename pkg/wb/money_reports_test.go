package wb

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// roundTripFunc — тестовый RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// rewriteToSrv перенаправляет запросы с хардкод-хостов pkg/wb (seller-
// analytics/common/finance) на httptest-сервер, сохраняя путь и query.
func rewriteToSrv(srv *httptest.Server) *http.Client {
	target, _ := url.Parse(srv.URL)
	base := srv.Client().Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		req.URL.Scheme = target.Scheme
		req.URL.Host = target.Host
		return base.RoundTrip(req)
	})}
}

// ============================================================================
// Task-flow paid_storage: create → status → download (поток).
// ============================================================================

func TestPaidStorageTaskFlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		switch r.URL.Path {
		case paidStorageCreatePath:
			if got := r.URL.Query().Get("dateFrom"); got != "2026-12-01" {
				t.Errorf("dateFrom = %q, want 2026-12-01", got)
			}
			if got := r.URL.Query().Get("dateTo"); got != "2026-12-08" {
				t.Errorf("dateTo = %q, want 2026-12-08", got)
			}
			_, _ = io.WriteString(w, `{"data":{"taskId":"b0580686-cca1-4ac4-ade5-73c954fe717d"}}`)
		case "/api/v1/paid_storage/tasks/b0580686-cca1-4ac4-ade5-73c954fe717d/status":
			_, _ = io.WriteString(w, `{"data":{"id":"b0580686-cca1-4ac4-ade5-73c954fe717d","status":"done"}}`)
		case "/api/v1/paid_storage/tasks/b0580686-cca1-4ac4-ade5-73c954fe717d/download":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[
				{"date":"2026-12-08","logWarehouseCoef":0,"officeId":0,"warehouse":"Склад WB РФ",
				 "warehouseCoef":0,"giId":41355954,"chrtId":2267295950,"size":"128",
				 "barcode":"4630636007638","subject":"Куртки","brand":"PlayToday",
				 "vendorCode":"32611371","nmId":1502857195,"volume":84.286,
				 "calcType":"короба: товары свыше базы","warehousePrice":14.834336,
				 "barcodesCount":1,"palletPlaceCode":0,"palletCount":0,
				 "originalDate":"2026-12-08","loyaltyDiscount":0,
				 "tariffFixDate":"2026-09-15","tariffLowerDate":""},
				{"date":"2026-12-08","logWarehouseCoef":0,"officeId":0,"warehouse":"Склад WB РФ",
				 "warehouseCoef":0,"giId":41355954,"chrtId":2267295950,"size":"128",
				 "barcode":"4630636007638","subject":"Куртки","brand":"PlayToday",
				 "vendorCode":"32611371","nmId":1502857195,"volume":84.286,
				 "calcType":"скидка по спецусловиям","warehousePrice":-14.834336,
				 "barcodesCount":0,"palletPlaceCode":0,"palletCount":0,
				 "originalDate":"2026-12-08","loyaltyDiscount":0,
				 "tariffFixDate":"2026-09-15","tariffLowerDate":""}
			]`)
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New("analytics_key")
	c.SetHTTPClient(rewriteToSrv(srv))

	taskID, err := c.CreatePaidStorageReport(context.Background(), "2026-12-01", "2026-12-08", 60000, 10)
	if err != nil {
		t.Fatalf("CreatePaidStorageReport: %v", err)
	}
	if taskID != "b0580686-cca1-4ac4-ade5-73c954fe717d" {
		t.Fatalf("taskID = %q", taskID)
	}

	status, err := c.GetPaidStorageStatus(context.Background(), taskID, 60000, 10)
	if err != nil {
		t.Fatalf("GetPaidStorageStatus: %v", err)
	}
	if status != WrStatusDone {
		t.Fatalf("status = %q, want done", status)
	}

	rc, err := c.OpenPaidStorageDownload(context.Background(), taskID, 60000, 10)
	if err != nil {
		t.Fatalf("OpenPaidStorageDownload: %v", err)
	}
	body, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}

	var rows []PaidStorageRow
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("unmarshal rows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].NmID != 1502857195 || rows[0].ChrtID != 2267295950 || rows[0].GiID != 41355954 {
		t.Errorf("ids = %+v", rows[0])
	}
	if !floatEq(rows[0].WarehousePrice, 14.834336) || rows[0].BarcodesCount != 1 {
		t.Errorf("positive row = %+v", rows[0])
	}
	if !floatEq(rows[1].WarehousePrice, -14.834336) || rows[1].BarcodesCount != 0 {
		t.Errorf("discount row = %+v", rows[1])
	}
	if rows[0].TariffFixDate != "2026-09-15" || rows[0].TariffLowerDate != "" {
		t.Errorf("tariff dates = %q/%q", rows[0].TariffFixDate, rows[0].TariffLowerDate)
	}
}

// TestPaidStorageCreate_403: 403 — ошибка с кодом в тексте (не ретраится).
func TestPaidStorageCreate_403(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"title":"Forbidden","detail":"scope is not allowed for this resource"}`)
	}))
	defer srv.Close()

	c := New("bad_key")
	c.SetHTTPClient(rewriteToSrv(srv))

	_, err := c.CreatePaidStorageReport(context.Background(), "2026-12-01", "2026-12-08", 60000, 10)
	if err == nil {
		t.Fatal("want error on 403")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v, want mentions 403", err)
	}
}

// ============================================================================
// GetRawStream: 204 и 429-hint.
// ============================================================================

func TestGetRawStream_NoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(rewriteToSrv(srv))

	rc, err := c.GetRawStream(context.Background(), "test_stream", srv.URL, 60000, 10, "/x", nil)
	if rc != nil {
		_ = rc.Close()
		t.Fatalf("rc != nil on 204")
	}
	if !IsNoContent(err) {
		t.Fatalf("err = %v, want IsNoContent", err)
	}
}

func TestGetRawStream_429Hint(t *testing.T) {
	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&requests, 1) == 1 {
			w.Header().Set("X-Ratelimit-Retry", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"detail":"rate limit exceeded"}`)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(rewriteToSrv(srv))
	c.Set429RetryEpsilon(10 * time.Millisecond)

	rc, err := c.GetRawStream(context.Background(), "test_stream_429", srv.URL, 60000, 10, "/x", nil)
	if err != nil {
		t.Fatalf("GetRawStream after 429: %v", err)
	}
	_, _ = io.Copy(io.Discard, rc)
	_ = rc.Close()

	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests = %d, want 2 (429 + retry)", got)
	}
}

// TestAcceptanceDownload_NoContent: 204 при done — «нет данных», не ошибка.
// Content-Type при 204 может быть application/json; charset=utf-8 — код
// важнее заголовка (живая проба 2025).
func TestAcceptanceDownload_NoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(rewriteToSrv(srv))

	rc, err := c.OpenAcceptanceDownload(context.Background(), "4559dd84-95a1-4a3b-b870-04a32a29d5da", 60000, 10)
	if rc != nil {
		_ = rc.Close()
		t.Fatalf("rc != nil on 204")
	}
	if !IsNoContent(err) {
		t.Fatalf("err = %v, want IsNoContent", err)
	}
}

// ============================================================================
// item-returns: 204 = пустая страница (offset за пределами count).
// ============================================================================

func TestGetItemReturns_NoContentEmptyPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(rewriteToSrv(srv))

	rows, total, err := c.GetItemReturns(context.Background(), "2026-01-01", "2026-12-11",
		ItemReturnStatusArchive, 1000, 5000, 60000, 10)
	if err != nil {
		t.Fatalf("GetItemReturns: %v", err)
	}
	if len(rows) != 0 || total != 0 {
		t.Fatalf("rows=%d total=%d, want 0/0", len(rows), total)
	}
}

// ============================================================================
// Баланс: finance-ключ в Authorization.
// ============================================================================

func TestGetAccountBalance_FinanceKey(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"currency":"RUB","current":306123456.7,"for_withdraw":0}`)
	}))
	defer srv.Close()

	c := New("analytics_key")
	c.SetFinanceKey("finance_key")
	c.SetHTTPClient(rewriteToSrv(srv))

	bal, err := c.GetAccountBalance(context.Background(), srv.URL, 60000, 10)
	if err != nil {
		t.Fatalf("GetAccountBalance: %v", err)
	}
	if gotAuth != "finance_key" {
		t.Fatalf("Authorization = %q, want finance_key", gotAuth)
	}
	if bal.Currency != "RUB" || bal.Current != 306123456.7 || bal.ForWithdraw != 0 {
		t.Fatalf("balance = %+v", bal)
	}
}

// ============================================================================
// Тарифы: запятая/точка/пробел-тысячи/"-".
// ============================================================================

func TestGetTariffsBox_Parsing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"response":{"data":{
			"currency":"RUB","dtNextBox":"","dtTillMax":"2026-12-19",
			"warehouseList":[
				{"boxDeliveryBase":"78,2","boxDeliveryCoefExpr":"170","boxDeliveryLiter":"23,8",
				 "boxDeliveryMarketplaceBase":"-","boxDeliveryMarketplaceCoefExpr":"-",
				 "boxDeliveryMarketplaceLiter":"-","boxStorageBase":"0,12",
				 "boxStorageCoefExpr":"170","boxStorageLiter":"0,12",
				 "geoName":"Россия","warehouseName":"Склад ПФЦ РФ"},
				{"boxDeliveryBase":"46","boxDeliveryCoefExpr":"100","boxDeliveryLiter":"14",
				 "boxDeliveryMarketplaceBase":"46","boxDeliveryMarketplaceCoefExpr":"100",
				 "boxDeliveryMarketplaceLiter":"14","boxStorageBase":"-",
				 "boxStorageCoefExpr":"-","boxStorageLiter":"-",
				 "geoName":"СНГ","warehouseName":"Маркетплейс: Казахстан"}
			]}}}`)
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(rewriteToSrv(srv))

	out, err := c.GetTariffsBox(context.Background(), srv.URL, "2026-12-12", 60000, 10)
	if err != nil {
		t.Fatalf("GetTariffsBox: %v", err)
	}
	if out.Response.Data.Currency != "RUB" || out.Response.Data.DtTillMax != "2026-12-19" {
		t.Errorf("meta = %+v", out.Response.Data)
	}
	if len(out.Response.Data.WarehouseList) != 2 {
		t.Fatalf("warehouses = %d, want 2", len(out.Response.Data.WarehouseList))
	}
	w1 := out.Response.Data.WarehouseList[0]
	if w1.BoxDeliveryBase.Value == nil || !floatEq(*w1.BoxDeliveryBase.Value, 78.2) {
		t.Errorf("boxDeliveryBase = %+v, want 78.2", w1.BoxDeliveryBase)
	}
	if w1.BoxDeliveryBase.Raw != "78,2" {
		t.Errorf("raw = %q, want 78,2", w1.BoxDeliveryBase.Raw)
	}
	if w1.BoxDeliveryMarketplaceBase.Value != nil {
		t.Errorf("marketplaceBase = %+v, want nil (\"-\")", w1.BoxDeliveryMarketplaceBase)
	}
	w2 := out.Response.Data.WarehouseList[1]
	if w2.BoxStorageBase.Value != nil {
		t.Errorf("boxStorageBase = %+v, want nil", w2.BoxStorageBase)
	}
}

func TestGetTariffsPalletAndReturn_Parsing(t *testing.T) {
	var (
		mu    sync.Mutex
		paths []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case tariffsPalletPath:
			_, _ = io.WriteString(w, `{"response":{"data":{
				"currency":"RUB","dtNextPallet":"","dtTillMax":"2026-12-19",
				"warehouseList":[{"palletDeliveryExpr":"70","palletDeliveryValueBase":"32,2",
				"palletDeliveryValueLiter":"9,8","palletStorageExpr":"55",
				"palletStorageValueExpr":"12.65","warehouseName":"Атакент"}]}}}`)
		case tariffsReturnPath:
			_, _ = io.WriteString(w, `{"response":{"data":{
				"currency":"RUB","dtNextDeliveryDumpKgt":"","dtNextDeliveryDumpSrg":"",
				"dtNextDeliveryDumpSup":"",
				"warehouseList":[
					{"deliveryDumpKgtOfficeBase":"1 046","deliveryDumpKgtOfficeLiter":"14",
					 "deliveryDumpKgtReturnExpr":"1 050","deliveryDumpSrgOfficeExpr":"255",
					 "deliveryDumpSrgReturnExpr":"255","deliveryDumpSupCourierBase":"301",
					 "deliveryDumpSupCourierLiter":"14","deliveryDumpSupOfficeBase":"201",
					 "deliveryDumpSupOfficeLiter":"14","deliveryDumpSupReturnExpr":"250",
					 "warehouseName":"Склад WB РФ ДФО СГТ"},
					{"deliveryDumpKgtOfficeBase":"1 046","deliveryDumpKgtOfficeLiter":"14",
					 "deliveryDumpKgtReturnExpr":"1 050","deliveryDumpSrgOfficeExpr":"255",
					 "deliveryDumpSrgReturnExpr":"255","deliveryDumpSupCourierBase":"301",
					 "deliveryDumpSupCourierLiter":"14","deliveryDumpSupOfficeBase":"201",
					 "deliveryDumpSupOfficeLiter":"14","deliveryDumpSupReturnExpr":"250",
					 "warehouseName":"Базовые тарифы"}
				]}}}`)
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(rewriteToSrv(srv))

	pal, err := c.GetTariffsPallet(context.Background(), srv.URL, "2026-12-12", 60000, 10)
	if err != nil {
		t.Fatalf("GetTariffsPallet: %v", err)
	}
	p := pal.Response.Data.WarehouseList[0]
	if p.PalletDeliveryValueBase.Value == nil || !floatEq(*p.PalletDeliveryValueBase.Value, 32.2) {
		t.Errorf("palletDeliveryValueBase = %+v, want 32.2 (comma)", p.PalletDeliveryValueBase)
	}
	if p.PalletStorageValueExpr.Value == nil || !floatEq(*p.PalletStorageValueExpr.Value, 12.65) {
		t.Errorf("palletStorageValueExpr = %+v, want 12.65 (dot)", p.PalletStorageValueExpr)
	}

	ret, err := c.GetTariffsReturn(context.Background(), srv.URL, "2026-12-12", 60000, 10)
	if err != nil {
		t.Fatalf("GetTariffsReturn: %v", err)
	}
	if len(ret.Response.Data.WarehouseList) != 2 {
		t.Fatalf("return warehouses = %d, want 2", len(ret.Response.Data.WarehouseList))
	}
	r0 := ret.Response.Data.WarehouseList[0]
	if r0.DeliveryDumpKgtOfficeBase.Value == nil || !floatEq(*r0.DeliveryDumpKgtOfficeBase.Value, 1046) {
		t.Errorf("deliveryDumpKgtOfficeBase = %+v, want 1046 (space thousands)", r0.DeliveryDumpKgtOfficeBase)
	}
	if r0.DeliveryDumpSupCourierLiter.Value == nil || !floatEq(*r0.DeliveryDumpSupCourierLiter.Value, 14) {
		t.Errorf("deliveryDumpSupCourierLiter = %+v, want 14", r0.DeliveryDumpSupCourierLiter)
	}
	if ret.Response.Data.WarehouseList[1].WarehouseName != "Базовые тарифы" {
		t.Errorf("baseline row = %q", ret.Response.Data.WarehouseList[1].WarehouseName)
	}
}

// TestGetRawStream_5xxRetry — 503 ретраится, затем 200 отдаёт поток.
func TestGetRawStream_5xxRetry(t *testing.T) {
	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&requests, 1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"detail":"temporarily unavailable"}`)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(srv.Client())

	rc, err := c.GetRawStream(context.Background(), "test_stream_5xx", srv.URL, 60000, 10, "/x", nil)
	if err != nil {
		t.Fatalf("GetRawStream after 5xx: %v", err)
	}
	_, _ = io.Copy(io.Discard, rc)
	_ = rc.Close()

	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests = %d, want 2 (5xx + retry)", got)
	}
}

// TestRateValue_Invalid — нераспознанное число: Raw сохранён, Value nil,
// Invalid=true; "-"/""/null — валидное отсутствие значения (Invalid=false).
func TestRateValue_Invalid(t *testing.T) {
	var v RateValue
	if err := v.UnmarshalJSON([]byte(`"abc"`)); err != nil {
		t.Fatalf("abc: %v", err)
	}
	if v.Raw != "abc" || v.Value != nil || !v.Invalid {
		t.Fatalf("abc = %+v, want Raw=abc/Value=nil/Invalid=true", v)
	}

	if err := v.UnmarshalJSON([]byte(`"-"`)); err != nil {
		t.Fatalf("-: %v", err)
	}
	if v.Raw != "-" || v.Value != nil || v.Invalid {
		t.Fatalf("\"-\" = %+v, want Raw=-/nil/false", v)
	}

	if err := v.UnmarshalJSON([]byte(`null`)); err != nil {
		t.Fatalf("null: %v", err)
	}
	if v.Raw != "" || v.Value != nil || v.Invalid {
		t.Fatalf("null = %+v, want empty/nil/false", v)
	}
}

// TestMoneyReports_DateToFormats — dateTo у WHM/deductions передаётся как
// RFC3339 date-time (иначе 400 "invalid parameter: dateTo"), у item-returns —
// остаётся DATE.
func TestMoneyReports_DateToFormats(t *testing.T) {
	queries := make(map[string]string) // path → raw query
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries[r.URL.Path] = r.URL.RawQuery
		switch r.URL.Path {
		case warehouseMeasurementsPath:
			_, _ = io.WriteString(w, `{"data":{"reports":[],"total":0}}`)
		case deductionsPath:
			_, _ = io.WriteString(w, `{"data":{"reports":[],"total":0}}`)
		case itemReturnsPath:
			_, _ = io.WriteString(w, `{"count":0,"report":[]}`)
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(rewriteToSrv(srv))

	dateToTime := "2026-12-11T23:59:59Z"
	if _, _, err := c.GetWarehouseMeasurements(context.Background(),
		"2026-12-01", dateToTime, 1000, 0, 60000, 10); err != nil {
		t.Fatalf("GetWarehouseMeasurements: %v", err)
	}
	if _, _, err := c.GetDeductions(context.Background(),
		"2026-12-01", dateToTime, 1000, 0, 60000, 10); err != nil {
		t.Fatalf("GetDeductions: %v", err)
	}
	if _, _, err := c.GetItemReturns(context.Background(),
		"2026-12-01", "2026-12-11", ItemReturnStatusArchive, 1000, 0, 60000, 10); err != nil {
		t.Fatalf("GetItemReturns: %v", err)
	}

	check := func(path, wantKey, wantValue string) {
		t.Helper()
		q, err := url.ParseQuery(queries[path])
		if err != nil {
			t.Fatalf("%s query: %v", path, err)
		}
		if got := q.Get(wantKey); got != wantValue {
			t.Fatalf("%s %s = %q, want %q", path, wantKey, got, wantValue)
		}
	}
	check(warehouseMeasurementsPath, "dateTo", dateToTime)
	check(deductionsPath, "dateTo", dateToTime)
	check(itemReturnsPath, "dateTo", "2026-12-11")
}

// TestGetWarehouseMeasurements_FractionalDimensions — width/length/height в
// живых данных бывают дробными (28.5 см), поля декодируются как float64.
func TestGetWarehouseMeasurements_FractionalDimensions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":{"reports":[
			{"nmId":200289474,"subjectName":"Куртки","dimId":37436150,"volume":24.924,
			 "width":28.5,"length":30.25,"height":12.75,
			 "photoUrls":["https://example.invalid/a.jpg"],"dt":"2024-03-23T10:30:52Z"}
		],"total":1}}`)
	}))
	defer srv.Close()

	c := New("key")
	c.SetHTTPClient(rewriteToSrv(srv))

	rows, total, err := c.GetWarehouseMeasurements(context.Background(),
		"2024-01-01", "2024-12-31T23:59:59Z", 1000, 0, 60000, 10)
	if err != nil {
		t.Fatalf("GetWarehouseMeasurements: %v", err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("rows/total = %d/%d, want 1/1", len(rows), total)
	}
	row := rows[0]
	if !floatEq(row.Width, 28.5) || !floatEq(row.Length, 30.25) || !floatEq(row.Height, 12.75) {
		t.Fatalf("dimensions = %v/%v/%v, want 28.5/30.25/12.75", row.Width, row.Length, row.Height)
	}
}
