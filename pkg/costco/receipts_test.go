package costco

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReceiptItem_IsDiscount(t *testing.T) {
	tests := []struct {
		name     string
		item     ReceiptItem
		expected bool
	}{
		{
			name: "discount item with slash prefix",
			item: ReceiptItem{
				ItemNumber:        "363064",
				ItemDescription01: "/1553261",
				Amount:            -4.00,
				Unit:              -1,
			},
			expected: true,
		},
		{
			name: "regular item with positive amount",
			item: ReceiptItem{
				ItemNumber:        "1553261",
				ItemDescription01: "GUAC BOWL",
				Amount:            13.99,
				Unit:              1,
			},
			expected: false,
		},
		{
			name: "return item with negative amount but no slash",
			item: ReceiptItem{
				ItemNumber:        "1469292",
				ItemDescription01: "RED GRAPE",
				Amount:            -7.49,
				Unit:              -1,
			},
			expected: false,
		},
		{
			name: "negative amount but positive unit",
			item: ReceiptItem{
				ItemNumber:        "123456",
				ItemDescription01: "/1111111",
				Amount:            -5.00,
				Unit:              1, // Positive unit, shouldn't be a discount
			},
			expected: false,
		},
		{
			name: "slash prefix but positive amount",
			item: ReceiptItem{
				ItemNumber:        "123456",
				ItemDescription01: "/1111111",
				Amount:            5.00, // Positive amount
				Unit:              -1,
			},
			expected: false,
		},
		{
			name: "empty description",
			item: ReceiptItem{
				ItemNumber:        "123456",
				ItemDescription01: "",
				Amount:            -5.00,
				Unit:              -1,
			},
			expected: false,
		},
		{
			name: "description with slash but not at start",
			item: ReceiptItem{
				ItemNumber:        "123456",
				ItemDescription01: "ITEM/1111111",
				Amount:            -5.00,
				Unit:              -1,
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.item.IsDiscount()
			assert.Equal(t, tt.expected, result, "IsDiscount() should return %v for %s", tt.expected, tt.name)
		})
	}
}

func TestReceiptItem_GetParentItemNumber(t *testing.T) {
	tests := []struct {
		name     string
		item     ReceiptItem
		expected string
	}{
		{
			name: "discount item returns parent item number",
			item: ReceiptItem{
				ItemNumber:        "363064",
				ItemDescription01: "/1553261",
				Amount:            -4.00,
				Unit:              -1,
			},
			expected: "1553261",
		},
		{
			name: "regular item returns empty string",
			item: ReceiptItem{
				ItemNumber:        "1553261",
				ItemDescription01: "GUAC BOWL",
				Amount:            13.99,
				Unit:              1,
			},
			expected: "",
		},
		{
			name: "return item returns empty string",
			item: ReceiptItem{
				ItemNumber:        "1469292",
				ItemDescription01: "RED GRAPE",
				Amount:            -7.49,
				Unit:              -1,
			},
			expected: "",
		},
		{
			name: "discount with different item number format",
			item: ReceiptItem{
				ItemNumber:        "999999",
				ItemDescription01: "/12345",
				Amount:            -2.50,
				Unit:              -1,
			},
			expected: "12345",
		},
		{
			name: "item with slash in middle of description",
			item: ReceiptItem{
				ItemNumber:        "123456",
				ItemDescription01: "ITEM/CODE",
				Amount:            -5.00,
				Unit:              -1,
			},
			expected: "",
		},
		{
			name: "discount with whitespace after slash (real-world data)",
			item: ReceiptItem{
				ItemNumber:        "363581",
				ItemDescription01: "/ 1857091", // Space after slash - real Costco data
				Amount:            -2.90,
				Unit:              -1,
			},
			expected: "1857091", // Should trim whitespace
		},
		{
			name: "discount with multiple spaces after slash",
			item: ReceiptItem{
				ItemNumber:        "363582",
				ItemDescription01: "/  1569515", // Multiple spaces
				Amount:            -3.50,
				Unit:              -1,
			},
			expected: "1569515", // Should trim all whitespace
		},
		{
			name: "/ MULTIPLE falls back to numeric FrenchItemDescription1",
			item: ReceiptItem{
				ItemNumber:             "401402",
				ItemDescription01:      "/ MULTIPLE",
				FrenchItemDescription1: "/2054962",
				Amount:                 -2.00,
				Unit:                   -1,
			},
			expected: "2054962",
		},
		{
			name: "description discount falls back to numeric FrenchItemDescription1",
			item: ReceiptItem{
				ItemNumber:             "391675",
				ItemDescription01:      "/STEELHEAD",
				FrenchItemDescription1: "/17313",
				Amount:                 -5.00,
				Unit:                   -1,
			},
			expected: "17313",
		},
		{
			name: "non-numeric FrenchItemDescription1 does not override ItemDescription01",
			item: ReceiptItem{
				ItemNumber:             "999001",
				ItemDescription01:      "/AAA BATTERY",
				FrenchItemDescription1: "/PILE AAA",
				Amount:                 -2.50,
				Unit:                   -1,
			},
			expected: "AAA BATTERY",
		},
		{
			name: "spaced item number in ItemDescription01 with matching FrenchItemDescription1",
			item: ReceiptItem{
				ItemNumber:             "363581",
				ItemDescription01:      "/ 1857091",
				FrenchItemDescription1: "/1857091",
				Amount:                 -2.90,
				Unit:                   -1,
			},
			expected: "1857091",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.item.GetParentItemNumber()
			assert.Equal(t, tt.expected, result, "GetParentItemNumber() should return '%s' for %s", tt.expected, tt.name)
		})
	}
}

func TestReceiptItem_RealWorldDiscountExample(t *testing.T) {
	// Real data from user's Costco receipt
	guacItem := ReceiptItem{
		ItemNumber:        "1553261",
		ItemDescription01: "GUAC BOWL",
		Amount:            13.99,
		Unit:              1,
	}

	discountItem := ReceiptItem{
		ItemNumber:        "363064",
		ItemDescription01: "/1553261",
		Amount:            -4.00,
		Unit:              -1,
	}

	// Guac item should not be identified as a discount
	assert.False(t, guacItem.IsDiscount(), "Regular guac item should not be a discount")
	assert.Equal(t, "", guacItem.GetParentItemNumber(), "Regular item should have empty parent number")

	// Discount item should be identified correctly
	assert.True(t, discountItem.IsDiscount(), "Discount item should be identified as a discount")
	assert.Equal(t, "1553261", discountItem.GetParentItemNumber(), "Discount should reference guac item number")

	// Verify NetDiscounts applies the discount to the parent item
	netted, orphaned := NetDiscounts([]ReceiptItem{guacItem, discountItem})
	require.Len(t, netted, 1, "Should have 1 netted item after applying discount")
	assert.Empty(t, orphaned, "Discount should be matched, not orphaned")
	assert.Equal(t, "1553261", netted[0].ItemNumber)
	assert.Equal(t, "GUAC BOWL", netted[0].ItemDescription01)
	assert.InDelta(t, 9.99, netted[0].Amount, 0.001, "Net amount should be 9.99")
}

func TestReceiptItem_RealWorldReturnExample(t *testing.T) {
	// Real data from user's Costco return receipt
	returnItem := ReceiptItem{
		ItemNumber:        "1469292",
		ItemDescription01: "RED GRAPE",
		Amount:            -7.49,
		Unit:              -1,
	}

	// Return items should NOT be identified as discounts
	assert.False(t, returnItem.IsDiscount(), "Return item should not be identified as a discount")
	assert.Equal(t, "", returnItem.GetParentItemNumber(), "Return item should have empty parent number")
}

func TestReceiptItem_ProcessingWorkflow(t *testing.T) {
	// Simulate a receipt with multiple items including a discount
	// SubTotal should be: 13.99 (guac) + -4.00 (discount) + 6.99 (broccoli) = 16.98
	receipt := Receipt{
		SubTotal:       16.98,
		InstantSavings: 4.00,
		ItemArray: []ReceiptItem{
			{
				ItemNumber:        "1553261",
				ItemDescription01: "GUAC BOWL",
				Amount:            13.99,
				Unit:              1,
			},
			{
				ItemNumber:        "363064",
				ItemDescription01: "/1553261",
				Amount:            -4.00,
				Unit:              -1,
			},
			{
				ItemNumber:        "5623",
				ItemDescription01: "BROCCOLI",
				Amount:            6.99,
				Unit:              1,
			},
		},
	}

	netted, orphaned := NetDiscounts(receipt.ItemArray)

	require.Len(t, netted, 2, "Should have 2 regular items after netting discounts")
	assert.Empty(t, orphaned, "All discounts should be matched to parent items")

	assert.Equal(t, "1553261", netted[0].ItemNumber)
	assert.Equal(t, "GUAC BOWL", netted[0].ItemDescription01)
	assert.InDelta(t, 9.99, netted[0].Amount, 0.001, "Guac should have net amount of 9.99")

	assert.Equal(t, "5623", netted[1].ItemNumber)
	assert.Equal(t, "BROCCOLI", netted[1].ItemDescription01)
	assert.InDelta(t, 6.99, netted[1].Amount, 0.001, "Broccoli should have original amount of 6.99")

	var total float64
	for _, item := range netted {
		total += item.Amount
	}
	assert.InDelta(t, 16.98, total, 0.001, "Sum of netted item amounts should equal 16.98")
}

func TestNetDiscounts(t *testing.T) {
	t.Run("applies discount via item number match", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "1553261", ItemDescription01: "GUAC BOWL", Amount: 13.99, Unit: 1},
			{ItemNumber: "363064", ItemDescription01: "/1553261", Amount: -4.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 0)
		assert.Equal(t, 9.99, netted[0].Amount)
		assert.Equal(t, "GUAC BOWL", netted[0].ItemDescription01)
	})

	t.Run("applies discount via exact description match", func(t *testing.T) {
		// discount's ItemDescription01 is "/AAA BATTERY" → ref is "AAA BATTERY"
		// parent item description is exactly "AAA BATTERY"
		items := []ReceiptItem{
			{ItemNumber: "379938", ItemDescription01: "AAA BATTERY", Amount: 14.99, Unit: 1},
			{ItemNumber: "999001", ItemDescription01: "/AAA BATTERY", Amount: -2.50, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 0)
		assert.Equal(t, 12.49, netted[0].Amount)
	})

	t.Run("applies discount via partial description match", func(t *testing.T) {
		// Real receipts: parent item is "AA/AAA BATTERY" but coupon references "/AAA BATTERY".
		// Neither item-number nor exact-description lookup succeeds; substring fallback must fire.
		items := []ReceiptItem{
			{ItemNumber: "379938", ItemDescription01: "AA/AAA BATTERY", Amount: 14.99, Unit: 1},
			{ItemNumber: "999001", ItemDescription01: "/AAA BATTERY", Amount: -2.50, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1, "should have 1 item after netting partial-description-referenced discount")
		assert.Len(t, orphaned, 0, "discount should be matched, not orphaned")
		assert.Equal(t, 12.49, netted[0].Amount, "discount should reduce price")
		assert.Equal(t, "AA/AAA BATTERY", netted[0].ItemDescription01)
	})

	t.Run("returns orphaned discount when no parent found", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "111", ItemDescription01: "CHICKEN", Amount: 10.00, Unit: 1},
			{ItemNumber: "999", ItemDescription01: "/UNKNOWN ITEM", Amount: -2.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 1)
		assert.Equal(t, 10.00, netted[0].Amount, "unmatched discount must not affect other items")
		assert.Equal(t, "/UNKNOWN ITEM", orphaned[0].ItemDescription01)
	})

	t.Run("multiple discounts on same item", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "1000", ItemDescription01: "TOILET PAPER", Amount: 25.99, Unit: 1},
			{ItemNumber: "2001", ItemDescription01: "/1000", Amount: -2.00, Unit: -1},
			{ItemNumber: "2002", ItemDescription01: "/1000", Amount: -1.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 0)
		assert.Equal(t, 22.99, netted[0].Amount)
	})

	t.Run("empty input returns empty slices", func(t *testing.T) {
		netted, orphaned := NetDiscounts(nil)
		assert.Empty(t, netted)
		assert.Empty(t, orphaned)
	})

	t.Run("no discounts returns all items unchanged", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "1", ItemDescription01: "MILK", Amount: 4.99, Unit: 1},
			{ItemNumber: "2", ItemDescription01: "EGGS", Amount: 6.99, Unit: 1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 2)
		assert.Len(t, orphaned, 0)
	})

	t.Run("applies discount via word overlap when item brand differs from coupon category", func(t *testing.T) {
		// Real receipt (barcode 21134301000462605131128):
		//   item_number=1627198  desc01="DURACELL AAA"   (the actual product)
		//   item_number=379938   desc01="/AAA BATTERY"   (the coupon)
		//
		// "DURACELL AAA" does not contain "AAA BATTERY", and "AAA BATTERY" does not
		// contain "DURACELL AAA", so neither the substring fallback nor exact match
		// works. The shared word "AAA" must be used to identify the parent.
		items := []ReceiptItem{
			{ItemNumber: "1627198", ItemDescription01: "DURACELL AAA", ItemDescription02: "40PK BATTERIES P432", Amount: 20.99, Unit: 1},
			{ItemNumber: "379938", ItemDescription01: "/AAA BATTERY", Amount: -2.50, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1, "should have 1 item after netting word-overlap-matched discount")
		assert.Len(t, orphaned, 0, "discount should be matched via word overlap, not orphaned")
		assert.InDelta(t, 18.49, netted[0].Amount, 0.001, "discount should be applied to DURACELL AAA")
		assert.Equal(t, "DURACELL AAA", netted[0].ItemDescription01)
	})

	t.Run("word overlap picks best match when multiple candidates share words", func(t *testing.T) {
		// Two items where only word-overlap can distinguish which is the right parent.
		// "DURACELL AA"  → word "AA" is 2 chars, below the 3-char floor → score 0
		// "DURACELL AAA" → word "AAA" is 3 chars and appears in "AAA BATTERY" → score 1
		// Neither candidate is a substring of the ref or vice versa, so no ambiguity
		// from map-iteration order in the substring step.
		items := []ReceiptItem{
			{ItemNumber: "100", ItemDescription01: "DURACELL AA", Amount: 15.99, Unit: 1},  // score 0: "AA" < 3 chars
			{ItemNumber: "200", ItemDescription01: "DURACELL AAA", Amount: 20.99, Unit: 1}, // score 1: "AAA" matches
			{ItemNumber: "379938", ItemDescription01: "/AAA BATTERY", Amount: -2.50, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 2)
		assert.Len(t, orphaned, 0, "discount should be matched to best candidate")
		for _, item := range netted {
			if item.ItemDescription01 == "DURACELL AAA" {
				assert.InDelta(t, 18.49, item.Amount, 0.001, "discount should go to the higher word-overlap match")
			} else {
				assert.InDelta(t, 15.99, item.Amount, 0.001, "DURACELL AA should be unaffected (no word overlap)")
			}
		}
	})

	t.Run("applies / MULTIPLE discount via FrenchItemDescription1 item number", func(t *testing.T) {
		// Real receipt (barcode 21134300800682611201014):
		//   item_number=2054962  dept=34  desc01="HOLIDAY DECO"
		//   item_number=401402   dept=34  desc01="/ MULTIPLE"  frenchItemDescription1="/2054962"
		items := []ReceiptItem{
			{ItemNumber: "2054962", ItemDescription01: "HOLIDAY DECO", ItemDepartmentNumber: 34, Amount: 9.99, Unit: 1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "/2054962", ItemDepartmentNumber: 34, Amount: -2.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 0)
		assert.InDelta(t, 7.99, netted[0].Amount, 0.001)
		assert.Equal(t, "HOLIDAY DECO", netted[0].ItemDescription01)
	})

	t.Run("disambiguates description coupon via FrenchItemDescription1 item number", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "18978", ItemDescription01: "KS SALMON", ItemDepartmentNumber: 19, Amount: 16.74, Unit: 1},
			{ItemNumber: "10579", ItemDescription01: "WILD SALMON", ItemDepartmentNumber: 61, Amount: 34.28, Unit: 1},
			{ItemNumber: "394634", ItemDescription01: "/SALMON", FrenchItemDescription1: "/10579", ItemDepartmentNumber: 61, Amount: -6.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 2)
		assert.Len(t, orphaned, 0)
		assert.InDelta(t, 16.74, netted[0].Amount, 0.001)
		assert.InDelta(t, 28.28, netted[1].Amount, 0.001)
	})

	t.Run("/ MULTIPLE without FrenchItemDescription1 falls back to preceding same-department item", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "1063232", ItemDescription01: "KS EGG WHITE", ItemDepartmentNumber: 17, Amount: 10.99, Unit: 1},
			{ItemNumber: "2054962", ItemDescription01: "HOLIDAY DECO", ItemDepartmentNumber: 34, Amount: 9.99, Unit: 1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "", ItemDepartmentNumber: 34, Amount: -2.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 2)
		assert.Len(t, orphaned, 0)
		assert.InDelta(t, 10.99, netted[0].Amount, 0.001)
		assert.InDelta(t, 7.99, netted[1].Amount, 0.001)
	})

	t.Run("/ MULTIPLE without FrenchItemDescription1 after stacked discount skips discount line", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "2054962", ItemDescription01: "HOLIDAY DECO", ItemDepartmentNumber: 34, Amount: 15.00, Unit: 1},
			{ItemNumber: "401000", ItemDescription01: "/2054962", ItemDepartmentNumber: 34, Amount: -2.00, Unit: -1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "", ItemDepartmentNumber: 34, Amount: -3.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 0)
		assert.InDelta(t, 10.00, netted[0].Amount, 0.001)
	})

	t.Run("/ MULTIPLE consecutive discounts summing to item price handle float precision at zero", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "2054962", ItemDescription01: "HOLIDAY DECO", ItemDepartmentNumber: 34, Amount: 10.00, Unit: 1},
			{ItemNumber: "401401", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "", ItemDepartmentNumber: 34, Amount: -7.90, Unit: -1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "", ItemDepartmentNumber: 34, Amount: -2.10, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 0)
		assert.Equal(t, 0.0, netted[0].Amount)
	})

	t.Run("/ MULTIPLE with unresolved explicit FrenchItemDescription1 stays orphaned instead of matching preceding item", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "222", ItemDescription01: "OTHER ITEM", ItemDepartmentNumber: 34, Amount: 20.00, Unit: 1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "/111", ItemDepartmentNumber: 34, Amount: -2.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 1)
		assert.InDelta(t, 20.00, netted[0].Amount, 0.001)
	})

	t.Run("/ MULTIPLE without FrenchItemDescription1 does not match different department", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "1063232", ItemDescription01: "KS EGG WHITE", ItemDepartmentNumber: 17, Amount: 10.99, Unit: 1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "", ItemDepartmentNumber: 34, Amount: -2.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 1)
		assert.InDelta(t, 10.99, netted[0].Amount, 0.001)
	})

	t.Run("/ MULTIPLE without FrenchItemDescription1 does not drive preceding item negative", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "2054962", ItemDescription01: "HOLIDAY DECO", ItemDepartmentNumber: 34, Amount: 1.50, Unit: 1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "", ItemDepartmentNumber: 34, Amount: -2.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 1)
		assert.InDelta(t, 1.50, netted[0].Amount, 0.001)
	})

	t.Run("/ MULTIPLE positional fallback accounts for later explicit discount on same item", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "2054962", ItemDescription01: "HOLIDAY DECO", ItemDepartmentNumber: 34, Amount: 10.00, Unit: 1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "", ItemDepartmentNumber: 34, Amount: -8.00, Unit: -1},
			{ItemNumber: "401403", ItemDescription01: "/2054962", ItemDepartmentNumber: 34, Amount: -5.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 1)
		assert.Len(t, orphaned, 1)
		assert.InDelta(t, 5.00, netted[0].Amount, 0.001)
		assert.Equal(t, "401402", orphaned[0].ItemNumber)
	})

	t.Run("/ MULTIPLE without FrenchItemDescription1 does not fuzzy-match MULTIPLE VITAMIN", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "900001", ItemDescription01: "MULTIPLE VITAMIN", ItemDepartmentNumber: 20, Amount: 19.99, Unit: 1},
			{ItemNumber: "1063232", ItemDescription01: "KS EGG WHITE", ItemDepartmentNumber: 17, Amount: 10.99, Unit: 1},
			{ItemNumber: "401402", ItemDescription01: "/ MULTIPLE", FrenchItemDescription1: "", ItemDepartmentNumber: 34, Amount: -2.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 2)
		assert.Len(t, orphaned, 1)
		assert.InDelta(t, 19.99, netted[0].Amount, 0.001)
		assert.InDelta(t, 10.99, netted[1].Amount, 0.001)
	})

	t.Run("substring fallback picks first matching item in receipt order", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "18978", ItemDescription01: "KS SALMON", Amount: 16.74, Unit: 1},
			{ItemNumber: "10579", ItemDescription01: "WILD SALMON", Amount: 34.28, Unit: 1},
			{ItemNumber: "394634", ItemDescription01: "/SALMON", Amount: -6.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 2)
		assert.Len(t, orphaned, 0)
		assert.InDelta(t, 10.74, netted[0].Amount, 0.001, "first matching item in receipt order should receive the discount")
		assert.InDelta(t, 34.28, netted[1].Amount, 0.001, "later matching item should be unchanged")
	})

	t.Run("word overlap tie-break picks first matching item in receipt order", func(t *testing.T) {
		// Both items share only the single >=3-char token "AAA" with "/AAA BATTERY"
		// (score 1 each) and neither matches via item number, exact description, or substring.
		items := []ReceiptItem{
			{ItemNumber: "101", ItemDescription01: "DURACELL AAA", Amount: 20.99, Unit: 1},
			{ItemNumber: "102", ItemDescription01: "KIRKLAND AAA", Amount: 14.99, Unit: 1},
			{ItemNumber: "379938", ItemDescription01: "/AAA BATTERY", Amount: -2.50, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 2)
		assert.Len(t, orphaned, 0)
		assert.InDelta(t, 18.49, netted[0].Amount, 0.001, "first tied candidate in receipt order should win")
		assert.InDelta(t, 14.99, netted[1].Amount, 0.001, "second tied candidate should be unchanged")
	})

	t.Run("duplicate regular items match first occurrence in receipt order", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "1553261", ItemDescription01: "GUAC BOWL", Amount: 13.99, Unit: 1},
			{ItemNumber: "1553261", ItemDescription01: "GUAC BOWL", Amount: 13.99, Unit: 1},
			{ItemNumber: "363064", ItemDescription01: "/1553261", Amount: -4.00, Unit: -1},
			{ItemNumber: "999001", ItemDescription01: "/GUAC BOWL", Amount: -2.00, Unit: -1},
		}
		netted, orphaned := NetDiscounts(items)
		assert.Len(t, netted, 2)
		assert.Len(t, orphaned, 0)
		assert.InDelta(t, 7.99, netted[0].Amount, 0.001, "first occurrence should receive exact item-number and exact description discounts")
		assert.InDelta(t, 13.99, netted[1].Amount, 0.001, "second occurrence should be unchanged")
	})

	t.Run("ambiguous receipt produces deterministic outcome across 100 calls", func(t *testing.T) {
		items := []ReceiptItem{
			{ItemNumber: "18978", ItemDescription01: "KS SALMON", Amount: 16.74, Unit: 1},
			{ItemNumber: "10579", ItemDescription01: "WILD SALMON", Amount: 34.28, Unit: 1},
			{ItemNumber: "101", ItemDescription01: "DURACELL AAA", Amount: 20.99, Unit: 1},
			{ItemNumber: "102", ItemDescription01: "KIRKLAND AAA", Amount: 14.99, Unit: 1},
			{ItemNumber: "394634", ItemDescription01: "/SALMON", Amount: -6.00, Unit: -1},
			{ItemNumber: "379938", ItemDescription01: "/AAA BATTERY", Amount: -2.50, Unit: -1},
		}
		for i := 0; i < 100; i++ {
			netted, orphaned := NetDiscounts(items)
			if !assert.Len(t, netted, 4, "call %d", i) || !assert.Empty(t, orphaned, "call %d", i) {
				t.FailNow()
			}
			if !assert.InDelta(t, 10.74, netted[0].Amount, 0.001, "call %d: KS SALMON", i) ||
				!assert.InDelta(t, 34.28, netted[1].Amount, 0.001, "call %d: WILD SALMON", i) ||
				!assert.InDelta(t, 18.49, netted[2].Amount, 0.001, "call %d: DURACELL AAA", i) ||
				!assert.InDelta(t, 14.99, netted[3].Amount, 0.001, "call %d: KIRKLAND AAA", i) {
				t.FailNow()
			}
		}
	})
}
