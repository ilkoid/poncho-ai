package cards

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// MockCardsSource returns deterministic fake card data.
// Implements CardsSource for --mock mode and testing.
type MockCardsSource struct {
	mu    sync.RWMutex
	cards []wb.ProductCard
}

// NewMockCardsSource creates a mock source pre-populated with cardCount cards.
func NewMockCardsSource(cardCount int) *MockCardsSource {
	m := &MockCardsSource{}
	m.populate(cardCount)
	return m
}

// GetCardsPage returns a page of mock cards.
// Simulates cursor-based pagination per WB Content API spec.
func (m *MockCardsSource) GetCardsPage(_ context.Context, settings wb.CardsSettings) ([]wb.ProductCard, *wb.CardsCursorResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Find starting position based on cursor
	startIdx := 0
	if settings.Cursor.UpdatedAt != "" || settings.Cursor.NmID != 0 {
		for i, card := range m.cards {
			if card.UpdatedAt == settings.Cursor.UpdatedAt && card.NmID == settings.Cursor.NmID {
				startIdx = i + 1 // Start AFTER the cursor position
				break
			}
		}
	}

	// Calculate end position based on limit
	limit := settings.Cursor.Limit
	if limit <= 0 {
		limit = defaultPageSize
	}
	endIdx := startIdx + limit
	if endIdx > len(m.cards) {
		endIdx = len(m.cards)
	}

	// Extract page
	page := m.cards[startIdx:endIdx]

	// Build cursor response
	var cursorResp *wb.CardsCursorResponse
	if len(page) > 0 && endIdx < len(m.cards) {
		lastCard := page[len(page)-1]
		cursorResp = &wb.CardsCursorResponse{
			UpdatedAt: lastCard.UpdatedAt,
			NmID:      lastCard.NmID,
			Total:     len(page),
		}
	} else if len(page) > 0 {
		cursorResp = &wb.CardsCursorResponse{
			UpdatedAt: "",
			NmID:      0,
			Total:     len(page),
		}
	}

	return page, cursorResp, nil
}

// populate fills mock with deterministic card data.
func (m *MockCardsSource) populate(cardCount int) {
	brands := []string{"Nike", "Adidas", "Puma", "Reebok", "New Balance"}
	subjects := []string{"Кроссовки", "Футболка", "Джинсы", "Куртка", "Шорты"}
	colors := []string{"Черный", "Белый", "Красный", "Синий", "Зеленый"}

	cards := make([]wb.ProductCard, cardCount)
	baseTime := time.Now().Add(-30 * 24 * time.Hour)

	for i := 0; i < cardCount; i++ {
		brand := brands[i%len(brands)]
		subject := subjects[i%len(subjects)]
		color := colors[i%len(colors)]

		cards[i] = wb.ProductCard{
			NmID:        100000 + i,
			ImtID:       1000 + i%10,
			NmUUID:      fmt.Sprintf("uuid-%d", i),
			SubjectID:   100 + i%5,
			SubjectName: subject,
			VendorCode:  fmt.Sprintf("%s-%s-%d", brand, subject, i),
			Brand:       brand,
			Title:       fmt.Sprintf("%s %s %s", brand, subject, color),
			Description: fmt.Sprintf("Описание товара %d. Качественный материал.", i),
			NeedKiz:     i%3 == 0,
			KizMarked:   i%5 == 0,

			Photos: []wb.ProductPhoto{
				{
					Big:      fmt.Sprintf("https://photo.wb.net/big/%d.jpg", i),
					C246x328: fmt.Sprintf("https://photo.wb.net/c246x328/%d.jpg", i),
					C516x688: fmt.Sprintf("https://photo.wb.net/c516x688/%d.jpg", i),
					Square:   fmt.Sprintf("https://photo.wb.net/square/%d.jpg", i),
					Tm:       fmt.Sprintf("https://photo.wb.net/tm/%d.jpg", i),
				},
			},

			Video: func() string {
				if i%5 == 0 {
					return fmt.Sprintf("https://video.wb.net/%d.mp4", i)
				}
				return ""
			}(),

			Wholesale: func() *wb.CardWholesale {
				if i%4 == 0 {
					return &wb.CardWholesale{Enabled: true, Quantum: 10 + i%5}
				}
				return nil
			}(),

			Dimensions: &wb.CardDimensions{
				Length:       20.0 + float64(i%10)*2,
				Width:        10.0 + float64(i%5)*2,
				Height:       5.0 + float64(i%3)*2,
				WeightBrutto: 0.5 + float64(i%10)*0.1,
				IsValid:      i%10 != 0,
			},

			Characteristics: []wb.CardCharacteristic{
				{ID: 1, Name: "Цвет", ValueRaw: rawJSON("[\"" + color + "\"]")},
				{ID: 2, Name: "Материал", ValueRaw: rawJSON("[\"" + []string{"Хлопок 100%", "Полиэстер"}[i%2] + "\"]")},
			},

			Sizes: makeMockSizes(i),

			Tags: makeMockTags(i),

			CreatedAt: baseTime.Add(time.Duration(i) * time.Hour).Format(time.RFC3339),
			UpdatedAt: baseTime.Add(time.Duration(i) * time.Hour).Format(time.RFC3339),
		}
	}

	m.mu.Lock()
	m.cards = cards
	m.mu.Unlock()
}

func makeMockSizes(cardIdx int) []wb.CardSize {
	baseChrtID := 50000 + cardIdx*10
	if cardIdx%3 == 0 {
		return []wb.CardSize{
			{ChrtID: baseChrtID, TechSize: "42", WBSize: "42", Skus: []string{fmt.Sprintf("SKU-%d", baseChrtID)}},
		}
	}
	return []wb.CardSize{
		{ChrtID: baseChrtID, TechSize: "42", WBSize: "42", Skus: []string{fmt.Sprintf("SKU-%d", baseChrtID)}},
		{ChrtID: baseChrtID + 1, TechSize: "44", WBSize: "44", Skus: []string{fmt.Sprintf("SKU-%d", baseChrtID+1)}},
	}
}

func makeMockTags(cardIdx int) []wb.CardTag {
	if cardIdx%4 == 0 {
		return nil
	}
	tags := []wb.CardTag{{ID: 1, Name: "Новинка", Color: "#FF0000"}}
	if cardIdx%3 == 0 {
		tags = append(tags, wb.CardTag{ID: 2, Name: "Хит продаж", Color: "#00FF00"})
	}
	return tags
}

func rawJSON(s string) json.RawMessage {
	return json.RawMessage(s)
}

// DiscardWriter is a no-op CardsWriter for --mock mode.
// Counts saved cards but never writes to any database.
type DiscardWriter struct {
	mu    sync.Mutex
	saved int
}

// NewDiscardWriter creates a DiscardWriter for safe mock mode.
func NewDiscardWriter() *DiscardWriter {
	return &DiscardWriter{}
}

// SaveCards counts cards without any DB interaction.
func (w *DiscardWriter) SaveCards(_ context.Context, cards []wb.ProductCard) (int, error) {
	w.mu.Lock()
	w.saved += len(cards)
	w.mu.Unlock()
	return len(cards), nil
}

// CountCards returns the number of cards "saved" by this writer.
func (w *DiscardWriter) CountCards(_ context.Context) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.saved, nil
}

// CountStaleCards is a no-op: mock mode knows no catalog timestamps.
func (w *DiscardWriter) CountStaleCards(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

// PruneCards is a no-op: mock mode never touches any database.
func (w *DiscardWriter) PruneCards(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

// Saved returns the total number of cards counted by SaveCards (test helper).
func (w *DiscardWriter) Saved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.saved
}
