package promotion

import (
	"context"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ToolIDAdvertDetailsV3 — ToolID v3 adverts-метода wb.Client (см. готчу
// ToolID-mismatch: строка должна совпадать с вызовом в GetV3AdvertsByIDs
// и жить в одном месте — не дублировать литералом).
const ToolIDAdvertDetailsV3 = "get_advert_details_v3"

// WBSource implements Source by delegating to *wb.Client.
// Thin adapter — all 14 methods are direct delegation, no transformation.
//
// *wb.Client already has matching method signatures through structural typing.
// WBSource exists to make the dependency on Source interface explicit,
// following the established v2 downloader pattern.
type WBSource struct {
	client *wb.Client
	// AdvertsVersion выбирает транспорт деталей кампаний (фаза bids):
	// "v3" (default, пустое = v3) — wb.Client.GetV3AdvertsByIDs
	// (advertIds, честная фильтрация, ≤50 ID за вызов; батчи по 50 уже
	// есть в Downloader.downloadCampaignBids);
	// "v2" — wb.Client.GetAdvertDetails (API игнорирует ids, один ответ).
	AdvertsVersion string
}

// NewWBSource creates a new WBSource wrapping *wb.Client.
func NewWBSource(client *wb.Client) *WBSource {
	return &WBSource{client: client}
}

func (s *WBSource) GetAdvertDetails(ctx context.Context, ids []int) ([]wb.AdvertDetail, error) {
	if s.AdvertsVersion == "v2" {
		// Готча v2: параметр id игнорируется API — ids передаём как есть,
		// Downloader зовёт батчами по 50, но фильтрует сам API «никак».
		return s.client.GetAdvertDetails(ctx, ids)
	}
	// default: v3
	return s.client.GetV3AdvertsByIDs(ctx, ids)
}

func (s *WBSource) GetNormqueryStats(ctx context.Context, req wb.NormqueryStatsRequest, rateLimit, burst int) (*wb.NormqueryStatsResponse, error) {
	return s.client.GetNormqueryStats(ctx, req, rateLimit, burst)
}

func (s *WBSource) GetNormqueryList(ctx context.Context, req wb.NormqueryListRequest, rateLimit, burst int) (*wb.NormqueryListResponse, error) {
	return s.client.GetNormqueryList(ctx, req, rateLimit, burst)
}

func (s *WBSource) GetNormqueryBids(ctx context.Context, req wb.NormqueryBidsRequest, rateLimit, burst int) (*wb.NormqueryBidsResponse, error) {
	return s.client.GetNormqueryBids(ctx, req, rateLimit, burst)
}

func (s *WBSource) GetNormqueryMinus(ctx context.Context, req wb.NormqueryMinusRequest, rateLimit, burst int) (*wb.NormqueryMinusResponse, error) {
	return s.client.GetNormqueryMinus(ctx, req, rateLimit, burst)
}

func (s *WBSource) GetBidRecommendations(ctx context.Context, nmID, advertID int, rateLimit, burst int) (*wb.BidRecommendationsResponse, error) {
	return s.client.GetBidRecommendations(ctx, nmID, advertID, rateLimit, burst)
}

func (s *WBSource) GetExpenses(ctx context.Context, from, to string, rateLimit, burst int) (wb.ExpensesResponse, error) {
	return s.client.GetExpenses(ctx, from, to, rateLimit, burst)
}

func (s *WBSource) GetBalance(ctx context.Context, rateLimit, burst int) (*wb.BalanceResponse, error) {
	return s.client.GetBalance(ctx, rateLimit, burst)
}

func (s *WBSource) GetPayments(ctx context.Context, from, to string, rateLimit, burst int) (wb.PaymentsResponse, error) {
	return s.client.GetPayments(ctx, from, to, rateLimit, burst)
}

func (s *WBSource) GetCalendarPromotions(ctx context.Context, start, end string, allPromo bool, rateLimit, burst int) (*wb.CalendarPromotionsResponse, error) {
	return s.client.GetCalendarPromotions(ctx, start, end, allPromo, rateLimit, burst)
}

func (s *WBSource) GetCalendarPromotionDetails(ctx context.Context, ids []int, rateLimit, burst int) (*wb.CalendarPromotionDetailsResponse, error) {
	return s.client.GetCalendarPromotionDetails(ctx, ids, rateLimit, burst)
}

func (s *WBSource) GetCalendarPromotionNomenclatures(ctx context.Context, promotionID int, inAction bool, limit, offset, rateLimit, burst int) (*wb.CalendarPromotionNomsResponse, error) {
	return s.client.GetCalendarPromotionNomenclatures(ctx, promotionID, inAction, limit, offset, rateLimit, burst)
}

func (s *WBSource) GetCampaignBudgets(ctx context.Context, advertIDs []int, rateLimit, burst int) ([]wb.AdvertBudget, error) {
	resp, err := s.client.GetCampaignBudgets(ctx, advertIDs, rateLimit, burst)
	if err != nil {
		return nil, err
	}
	return resp.Adverts, nil
}

func (s *WBSource) GetMinBids(ctx context.Context, req wb.MinBidsRequest, rateLimit, burst int) (*wb.MinBidsResponse, error) {
	return s.client.GetMinBids(ctx, req, rateLimit, burst)
}
