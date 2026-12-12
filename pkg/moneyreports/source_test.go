package moneyreports

import (
	"context"
	"strings"
	"testing"
)

// TestPaginateMultiPage — W6: 2+ страницы, стык offset'ов, батчи по страницам.
func TestPaginateMultiPage(t *testing.T) {
	all := []int{10, 20, 30, 40, 50}
	pages := map[int][]int{
		0: {10, 20},
		2: {30, 40},
		4: {50},
	}
	var offsets []int
	var batches [][]int

	collected, total, err := paginate(context.Background(),
		func(batch []int) error {
			batches = append(batches, append([]int(nil), batch...))
			return nil
		},
		func(offset int) ([]int, int, error) {
			offsets = append(offsets, offset)
			return pages[offset], len(all), nil
		})
	if err != nil {
		t.Fatalf("paginate: %v", err)
	}
	if collected != 5 || total != 5 {
		t.Fatalf("collected/total = %d/%d, want 5/5", collected, total)
	}
	wantOffsets := []int{0, 2, 4}
	if len(offsets) != len(wantOffsets) {
		t.Fatalf("offsets = %v, want %v", offsets, wantOffsets)
	}
	for i := range wantOffsets {
		if offsets[i] != wantOffsets[i] {
			t.Fatalf("offset[%d] = %d, want %d", i, offsets[i], wantOffsets[i])
		}
	}
	if len(batches) != 3 || len(batches[0]) != 2 || len(batches[1]) != 2 || len(batches[2]) != 1 {
		t.Fatalf("batches = %v, want 2/2/1", batches)
	}
}

// TestPaginateStopsOnEmptyPage — пустая страница завершает цикл (204/offset за
// пределами count), даже если total ещё не достигнут.
func TestPaginateStopsOnEmptyPage(t *testing.T) {
	collected, total, err := paginate(context.Background(),
		func([]int) error { return nil },
		func(offset int) ([]int, int, error) {
			if offset == 0 {
				return []int{1, 2}, 10, nil
			}
			return nil, 10, nil
		})
	if err != nil {
		t.Fatalf("paginate: %v", err)
	}
	if collected != 2 || total != 10 {
		t.Fatalf("collected/total = %d/%d, want 2/10", collected, total)
	}
}

// TestStreamJSONArrayValidEmpty — 200 [] — легитимно пустой отчёт.
func TestStreamJSONArrayValidEmpty(t *testing.T) {
	n, err := streamJSONArray[int](strings.NewReader("[]"), 2, func([]int) error { return nil })
	if err != nil {
		t.Fatalf("[]: %v", err)
	}
	if n != 0 {
		t.Fatalf("n = %d, want 0", n)
	}
}

// TestStreamJSONArrayEmptyBodyError — W5: 200 с пустым телом — ошибка.
func TestStreamJSONArrayEmptyBodyError(t *testing.T) {
	if _, err := streamJSONArray[int](strings.NewReader(""), 2, func([]int) error { return nil }); err == nil {
		t.Fatalf("пустое тело: want error")
	}
	if _, err := streamJSONArray[int](strings.NewReader("   "), 2, func([]int) error { return nil }); err == nil {
		t.Fatalf("пробельное тело: want error")
	}
}

// TestStreamJSONArrayTruncatedError — обрезанный массив — ошибка.
func TestStreamJSONArrayTruncatedError(t *testing.T) {
	if _, err := streamJSONArray[map[string]int](strings.NewReader(`[{"a":1}`), 2, func([]map[string]int) error { return nil }); err == nil {
		t.Fatalf("обрезанный массив: want error")
	}
}

// TestStreamJSONArrayBatches — батчи по batchSize, сумма строк.
func TestStreamJSONArrayBatches(t *testing.T) {
	var sizes []int
	n, err := streamJSONArray[int](strings.NewReader(`[1,2,3,4,5]`), 2,
		func(batch []int) error {
			sizes = append(sizes, len(batch))
			return nil
		})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if n != 5 {
		t.Fatalf("n = %d, want 5", n)
	}
	if len(sizes) != 3 || sizes[0] != 2 || sizes[1] != 2 || sizes[2] != 1 {
		t.Fatalf("batch sizes = %v, want 2/2/1", sizes)
	}
}
