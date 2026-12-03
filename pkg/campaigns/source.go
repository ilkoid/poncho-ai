package campaigns

import (
	"context"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ToolID constants for SetRateLimit — must match the ToolIDs used in wb.Client calls.
// CLI must call wbClient.SetRateLimit() for each before using the source.
const (
	ToolIDPromotionCount  = "get_promotion_count"    // 300/min, burst 5
	ToolIDAdvertDetails   = "get_advert_details"     // 300/min, burst 5 (v2)
	ToolIDAdvertDetailsV3 = "get_advert_details_v3"  // 300/min, burst 5 (v3 advertIds)
	ToolIDFullstats       = "get_campaign_fullstats" // 3/min, burst 1
)

// WBSource adapts *wb.Client to CampaignsSource interface.
// *wb.Client already has the required methods with matching signatures,
// so WBSource delegates directly — no adapter boilerplate needed.
type WBSource struct {
	client *wb.Client
	// AdvertsVersion selects the details transport:
	// "v3" (default, пустое = v3) — wb.Client.GetV3AdvertsByIDs (advertIds,
	// честная фильтрация, ≤50 ID за вызов); "v2" — wb.Client.GetAdvertDetails
	// (API игнорирует ids и возвращает всё одним ответом).
	AdvertsVersion string
}

// NewWBSource creates a CampaignsSource backed by the real WB Promotion API.
func NewWBSource(client *wb.Client) *WBSource {
	return &WBSource{client: client}
}

// GetCampaignList delegates to wb.Client.GetPromotionCount.
func (s *WBSource) GetCampaignList(ctx context.Context) (*wb.PromotionCountResponse, error) {
	return s.client.GetPromotionCount(ctx)
}

// GetAdvertDetails delegates to the selected adverts transport.
func (s *WBSource) GetAdvertDetails(ctx context.Context, ids []int) ([]wb.AdvertDetail, error) {
	if s.AdvertsVersion == "v2" {
		// Готча v2: параметр id игнорируется API — один вызов возвращает всё;
		// ids передаём как есть (в v2-режиме Downloader зовёт с nil).
		return s.client.GetAdvertDetails(ctx, ids)
	}
	// default: v3
	return s.client.GetV3AdvertsByIDs(ctx, ids)
}

// GetCampaignFullstats delegates to wb.Client.GetCampaignFullstats.
func (s *WBSource) GetCampaignFullstats(ctx context.Context, ids []int, begin, end string, rl, burst int) ([]wb.CampaignFullstatsResponse, error) {
	return s.client.GetCampaignFullstats(ctx, ids, begin, end, rl, burst)
}
