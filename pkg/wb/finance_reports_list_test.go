package wb

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestSalesReportList_Pagination: offset-пагинация limit 1000 — первая
// страница 1000 отчётов, вторая 1, дальше stop; тело второго запроса несёт
// offset=1000 и period=daily.
func TestSalesReportList_Pagination(t *testing.T) {
	var (
		mu     sync.Mutex
		bodies []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != salesReportsListPath {
			t.Errorf("path = %s, want %s", r.URL.Path, salesReportsListPath)
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		page := len(bodies)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if page == 1 {
			// Полная страница — клиент обязан запросить следующую.
			items := make([]SalesReportListItem, 1000)
			for i := range items {
				items[i] = SalesReportListItem{ReportID: int64(1000 + i), ReportType: 1, Currency: "RUB"}
			}
			_ = json.NewEncoder(w).Encode(items)
			return
		}
		_, _ = io.WriteString(w, `[{
			"reportId": 799202612011,
			"sellerFinanceName": "АО \"ПЛЭЙТУДЭЙ СНГ\"",
			"dateFrom": "2026-12-01",
			"dateTo": "2026-12-01",
			"createDate": "2026-12-02",
			"currency": "RUB",
			"reportType": 2,
			"retailAmountSum": "568789.60",
			"forPaySum": "421224.00",
			"avgSalePercent": 0,
			"deliveryServiceSum": "180",
			"paidStorageSum": "0",
			"paidAcceptanceSum": "0",
			"deductionSum": "3715781",
			"penaltySum": "33108.4",
			"additionalPaymentSum": "0",
			"cashbackAmountSum": "76150",
			"cashbackDiscountSum": "197204",
			"cashbackCommissionChangeSum": "17313.02",
			"paymentSchedule": "0",
			"bankPaymentSum": "14103452.46"
		}]`)
	}))
	defer srv.Close()

	c := New("WB_STAT")
	c.SetHTTPClient(srv.Client())

	// Высокий rateLimit — тест не должен ждать минутный min-interval.
	items, err := c.SalesReportList(context.Background(), srv.URL, 60000, 1000,
		SalesReportListReq{DateFrom: "2026-12-01", DateTo: "2026-12-01", Period: "daily"})
	if err != nil {
		t.Fatalf("SalesReportList: %v", err)
	}
	if len(items) != 1001 {
		t.Fatalf("items = %d, want 1001", len(items))
	}

	last := items[len(items)-1]
	if last.ReportID != 799202612011 || last.ReportType != 2 {
		t.Errorf("last item = %+v", last)
	}
	// flexFloat: строка и число.
	if !floatEq(float64(last.RetailAmountSum), 568789.60) ||
		!floatEq(float64(last.ForPaySum), 421224.00) ||
		!floatEq(float64(last.PenaltySum), 33108.4) ||
		!floatEq(float64(last.AvgSalePercent), 0) {
		t.Errorf("sums = retail %v forpay %v penalty %v avg %v",
			last.RetailAmountSum, last.ForPaySum, last.PenaltySum, last.AvgSalePercent)
	}

	if len(bodies) != 2 {
		t.Fatalf("requests = %d, want 2", len(bodies))
	}
	var reqBody struct {
		Offset int    `json:"offset"`
		Period string `json:"period"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(bodies[1]), &reqBody); err != nil {
		t.Fatalf("decode second request body: %v", err)
	}
	if reqBody.Offset != 1000 || reqBody.Period != "daily" || reqBody.Limit != 1000 {
		t.Errorf("second request = %+v, want offset=1000 period=daily limit=1000", reqBody)
	}
}

// TestSalesReportList_NoContent: 204 — пустой результат без ошибки.
func TestSalesReportList_NoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New("WB_STAT")
	c.SetHTTPClient(srv.Client())

	items, err := c.SalesReportList(context.Background(), srv.URL, 60000, 1000,
		SalesReportListReq{DateFrom: "2026-12-01", DateTo: "2026-12-01", Period: "daily"})
	if err != nil {
		t.Fatalf("SalesReportList: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("items = %d, want 0", len(items))
	}
}

// TestSalesReportList_ErrorStatus: не-200/204 — ошибка с телом.
func TestSalesReportList_ErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"title":"forbidden"}`)
	}))
	defer srv.Close()

	c := New("WB_STAT")
	c.SetHTTPClient(srv.Client())

	_, err := c.SalesReportList(context.Background(), srv.URL, 60000, 1000,
		SalesReportListReq{DateFrom: "2026-12-01", DateTo: "2026-12-01", Period: "daily"})
	if err == nil || !strings.Contains(err.Error(), "status 403") {
		t.Fatalf("err = %v, want status 403", err)
	}
}
