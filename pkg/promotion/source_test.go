package promotion

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// redirectDoer перенаправляет любые запросы на httptest-сервер:
// promotion-методы wb.Client захардкодили endpoint
// https://advert-api.wildberries.ru, поэтому подменяем Do целиком
// (wb.HTTPClient — интерфейс с одним методом Do).
type redirectDoer struct {
	base *url.URL
	hc   *http.Client
}

func (d *redirectDoer) Do(req *http.Request) (*http.Response, error) {
	u := *req.URL
	u.Scheme = d.base.Scheme
	u.Host = d.base.Host
	clone := req.Clone(req.Context())
	clone.URL = &u
	return d.hc.Do(clone)
}

// TestWBSourceAdvertsVersionSwitch — переключатель транспорта деталей:
// AdvertsVersion "v3" (default и явный) → GET /api/advert/v3/adverts с
// advertIds-CSV; "v2" → GET /api/advert/v2/adverts с id-CSV (параметр
// API игнорирует, но передаётся).
func TestWBSourceAdvertsVersionSwitch(t *testing.T) {
	const v3Body = `{"adverts":[{"advertId":7,"status":9,
		"timestamps":{"created":"2026-12-03T10:00:00.1+03:00","updated":"2026-12-03T10:00:00.1+03:00","started":null,"ended":null},
		"settings":{"name":"тест","paymentType":"cpm","placements":["search"]},
		"nms":[{"nmId":100,"subject":{"id":1,"name":"сапоги"},"bids":[{"type":"search","value":33600}]}],
		"currency":"RUB","restrictions":{"canChangeNms":true}}],"next":""}`
	const v2Body = `{"adverts":[{"id":7,"bid_type":"manual","status":9,
		"nm_settings":[{"nm_id":100,"subject":{"id":1,"name":"сапоги"},"bids_kopecks":{"search":33600,"recommendations":0}}]}]}`

	tests := []struct {
		version   string
		wantPath  string
		wantParam string // имя query-параметра с CSV id
		body      string
	}{
		{"", "/api/advert/v3/adverts", "advertIds", v3Body},
		{"v3", "/api/advert/v3/adverts", "advertIds", v3Body},
		{"v2", "/api/advert/v2/adverts", "id", v2Body},
	}
	for _, tc := range tests {
		t.Run("version="+tc.version, func(t *testing.T) {
			var (
				mu   sync.Mutex
				gotP string
				gotV string
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				gotP = r.URL.Path
				gotV = r.URL.Query().Get(tc.wantParam)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			base, _ := url.Parse(srv.URL)
			client := wb.New("test-key")
			client.SetHTTPClient(&redirectDoer{base: base, hc: srv.Client()})

			src := NewWBSource(client)
			src.AdvertsVersion = tc.version

			details, err := src.GetAdvertDetails(context.Background(), []int{7})
			if err != nil {
				t.Fatalf("GetAdvertDetails: %v", err)
			}
			if gotP != tc.wantPath {
				t.Errorf("path = %s, want %s", gotP, tc.wantPath)
			}
			if gotV != "7" {
				t.Errorf("%s = %q, want 7", tc.wantParam, gotV)
			}
			if len(details) != 1 || details[0].ID != 7 {
				t.Fatalf("details = %+v, want одну запись с ID=7", details)
			}
			// Маппинг работает: search-ставка 33600 в обоих транспортах.
			if b := details[0].NmSettings[0].BidsKopecks; b.Search != 33600 {
				t.Errorf("bids = %+v, want search=33600", b)
			}
		})
	}
}
