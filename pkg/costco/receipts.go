package costco

import (
	"math"
	"strings"
)

// Receipt-related types for Costco warehouse and online receipts

// Receipt represents a single receipt from a Costco transaction
type Receipt struct {
	WarehouseName       string        `json:"warehouseName"`
	ReceiptType         string        `json:"receiptType"`
	DocumentType        string        `json:"documentType"`
	TransactionDateTime string        `json:"transactionDateTime"`
	TransactionDate     string        `json:"transactionDate"`
	CompanyNumber       int           `json:"companyNumber"`
	WarehouseNumber     int           `json:"warehouseNumber"`
	OperatorNumber      int           `json:"operatorNumber"`
	WarehouseShortName  string        `json:"warehouseShortName"`
	RegisterNumber      int           `json:"registerNumber"`
	TransactionNumber   int           `json:"transactionNumber"`
	TransactionType     string        `json:"transactionType"`
	TransactionBarcode  string        `json:"transactionBarcode"`
	Total               float64       `json:"total"`
	WarehouseAddress1   string        `json:"warehouseAddress1"`
	WarehouseAddress2   string        `json:"warehouseAddress2"`
	WarehouseCity       string        `json:"warehouseCity"`
	WarehouseState      string        `json:"warehouseState"`
	WarehouseCountry    string        `json:"warehouseCountry"`
	WarehousePostalCode string        `json:"warehousePostalCode"`
	TotalItemCount      int           `json:"totalItemCount"`
	SubTotal            float64       `json:"subTotal"`
	Taxes               float64       `json:"taxes"`
	InvoiceNumber       interface{}   `json:"invoiceNumber"`  // Can be string or number for fuel receipts
	SequenceNumber      interface{}   `json:"sequenceNumber"` // Can be string or number for fuel receipts
	ItemArray           []ReceiptItem `json:"itemArray"`
	TenderArray         []Tender      `json:"tenderArray"`
	SubTaxes            *SubTaxes     `json:"subTaxes"`
	InstantSavings      float64       `json:"instantSavings"`
	MembershipNumber    string        `json:"membershipNumber"`
}

// ReceiptItem represents a single line item on a receipt
type ReceiptItem struct {
	ItemNumber             string  `json:"itemNumber"`
	ItemDescription01      string  `json:"itemDescription01"`
	FrenchItemDescription1 string  `json:"frenchItemDescription1"`
	ItemDescription02      string  `json:"itemDescription02"`
	FrenchItemDescription2 string  `json:"frenchItemDescription2"`
	ItemIdentifier         string  `json:"itemIdentifier"`
	ItemDepartmentNumber   int     `json:"itemDepartmentNumber"`
	Unit                   int     `json:"unit"`
	Amount                 float64 `json:"amount"`
	TaxFlag                string  `json:"taxFlag"`
	MerchantID             string  `json:"merchantID"`
	EntryMethod            string  `json:"entryMethod"`
	TransDepartmentNumber  int     `json:"transDepartmentNumber"`
	FuelUnitQuantity       float64 `json:"fuelUnitQuantity"`
	FuelGradeCode          string  `json:"fuelGradeCode"`
	ItemUnitPriceAmount    float64 `json:"itemUnitPriceAmount"`
	FuelUomCode            string  `json:"fuelUomCode"`
	FuelUomDescription     string  `json:"fuelUomDescription"`
	FuelUomDescriptionFr   string  `json:"fuelUomDescriptionFr"`
	FuelGradeDescription   string  `json:"fuelGradeDescription"`
	FuelGradeDescriptionFr string  `json:"fuelGradeDescriptionFr"`
}

// IsDiscount returns true if this line item represents a discount applied to another item.
// Discount items have:
//   - Negative amount and negative unit
//   - Description starting with "/" followed by the parent item number (e.g., "/1553261")
//
// Note: Returns (refunds) also have negative amounts but have normal descriptions
// and appear in receipts with TransactionType: "Refund". This method will return
// false for return items since they don't have the "/" prefix.
//
// Example:
//
//	for _, item := range receipt.ItemArray {
//	    if item.IsDiscount() {
//	        fmt.Printf("Discount of $%.2f on item %s\n",
//	            math.Abs(item.Amount),
//	            item.GetParentItemNumber())
//	        continue
//	    }
//	    // Process regular items...
//	}
func (item *ReceiptItem) IsDiscount() bool {
	return item.Amount < 0 &&
		item.Unit < 0 &&
		strings.HasPrefix(item.ItemDescription01, "/")
}

func stripSlashRef(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "/") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(trimmed, "/"))
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// GetParentItemNumber returns the item number this discount applies to.
// For discount items with descriptions like "/1553261" or "/ 1857091" (with spaces),
// this returns "1553261" or "1857091" respectively. When ItemDescription01 is a
// non-numeric token (e.g. "/ MULTIPLE" or "/STEELHEAD") and FrenchItemDescription1
// holds a numeric item reference (e.g. "/2054962"), that item number is returned.
// Returns empty string if this is not a discount item.
//
// Example:
//
//	if item.IsDiscount() {
//	    parentItemNum := item.GetParentItemNumber()
//	    // Use parentItemNum to find the item this discount applies to
//	}
func (item *ReceiptItem) GetParentItemNumber() string {
	if !item.IsDiscount() {
		return ""
	}
	primary := stripSlashRef(item.ItemDescription01)
	if !isDigits(primary) {
		if alt := stripSlashRef(item.FrenchItemDescription1); isDigits(alt) {
			return alt
		}
	}
	return primary
}

// NetDiscounts applies discount line items to their parent items and returns the result.
//
// Costco receipts contain discount items whose ItemDescription01 starts with "/".
// The part after "/" is either an item number (e.g. "/1553261"), a description
// token (e.g. "/AAA BATTERY"), or "/ MULTIPLE" for multi-SKU instant savings promos
// (where FrenchItemDescription1 often carries the purchased parent item number).
// NetDiscounts matches each discount to its parent using these strategies in order:
//
//  1. Exact item-number match — ItemDescription01 (e.g. "/1553261") or
//     FrenchItemDescription1 (e.g. "/2054962") → item number (first in receipt order)
//  2. Positional fallback for "/ MULTIPLE" when no item number matched —
//     immediately preceding non-discount item in the same department when
//     applying the discount keeps its amount non-negative
//  3. Exact description match (case-insensitive) — "/AAA BATTERY" → item "AAA BATTERY"
//     (first in receipt order)
//  4. Substring/contains match (case-insensitive) — "/AAA BATTERY" → "AA/AAA BATTERY"
//     (first matching item in receipt order)
//  5. Word-overlap match — picks the item whose description shares the most words
//     (≥3 chars) with the coupon reference (ties go to the first matching item in
//     receipt order). Handles cases like "/AAA BATTERY" matching "DURACELL AAA"
//     via the shared token "AAA".
//
// Returns:
//   - netted: regular (non-discount) items with prices adjusted
//   - orphaned: discount items that could not be matched to any parent
func NetDiscounts(items []ReceiptItem) (netted []ReceiptItem, orphaned []ReceiptItem) {
	// Index non-discount items by item number and by upper-cased description, keeping
	// the first occurrence in receipt order. nettedDescs mirrors netted in receipt
	// order so fallback scans are deterministic.
	byNumber := make(map[string]int)
	byDesc := make(map[string]int)
	nettedDescs := make([]string, 0, len(items))
	prevNettedIdx := make([]int, len(items))
	lastRegular := -1

	for i, item := range items {
		prevNettedIdx[i] = lastRegular
		if !item.IsDiscount() {
			upperDesc := strings.ToUpper(strings.TrimSpace(item.ItemDescription01))
			netted = append(netted, item)
			nettedDescs = append(nettedDescs, upperDesc)
			lastRegular = len(netted) - 1
			if _, exists := byNumber[item.ItemNumber]; !exists {
				byNumber[item.ItemNumber] = lastRegular
			}
			if _, exists := byDesc[upperDesc]; !exists {
				byDesc[upperDesc] = lastRegular
			}
		}
	}

	// Apply explicit and description-matched discounts first; defer unreferenced
	// "/ MULTIPLE" positional discounts until after all explicit allocations so
	// positional safety checks reflect the remaining item balance.
	var deferredPositional []int
	for i, item := range items {
		if !item.IsDiscount() {
			continue
		}
		primary := stripSlashRef(item.ItemDescription01)
		upperPrimary := strings.ToUpper(primary)
		alt := stripSlashRef(item.FrenchItemDescription1)

		// 1a. Item number match on ItemDescription01.
		if idx, ok := byNumber[primary]; ok {
			netted[idx].Amount += item.Amount
			continue
		}
		// 1b. Item number match on FrenchItemDescription1.
		if alt != "" {
			if idx, ok := byNumber[alt]; ok {
				netted[idx].Amount += item.Amount
				continue
			}
		}
		// 2. Guard "/ MULTIPLE" from fuzzy description matching.
		if upperPrimary == "MULTIPLE" {
			if isDigits(alt) {
				orphaned = append(orphaned, item)
			} else {
				deferredPositional = append(deferredPositional, i)
			}
			continue
		}
		// 3. Exact description match.
		if idx, ok := byDesc[upperPrimary]; ok {
			netted[idx].Amount += item.Amount
			continue
		}
		// 4. Substring/contains match in receipt order.
		// Forward direction (desc contains ref) is preferred and unambiguous.
		// Reverse direction (ref contains desc) is also accepted but only when the
		// description is at least half the length of the reference, so a very short
		// item description can't vacuously match a long coupon token.
		matched := false
		for idx, desc := range nettedDescs {
			forward := strings.Contains(desc, upperPrimary)
			reverse := strings.Contains(upperPrimary, desc) && len(desc) >= len(upperPrimary)/2
			if forward || reverse {
				netted[idx].Amount += item.Amount
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		// 5. Word-overlap match in receipt order: score each candidate by how many
		// significant words (≥3 chars) from the coupon reference appear in the item
		// description. Pick the highest-scoring candidate; ties keep the first
		// encountered in receipt order.
		refWords := strings.Fields(upperPrimary)
		bestIdx := -1
		bestScore := 0
		for idx, desc := range nettedDescs {
			score := 0
			for _, word := range refWords {
				if len(word) >= 3 && strings.Contains(desc, word) {
					score++
				}
			}
			if score > bestScore {
				bestScore = score
				bestIdx = idx
			}
		}
		if bestScore > 0 {
			netted[bestIdx].Amount += item.Amount
		} else {
			orphaned = append(orphaned, item)
		}
	}

	// Evaluate deferred "/ MULTIPLE" positional fallbacks against remaining item amounts.
	for _, idx := range deferredPositional {
		disc := items[idx]
		if prevIdx := prevNettedIdx[idx]; prevIdx >= 0 {
			prev := &netted[prevIdx]
			deptOK := disc.ItemDepartmentNumber == 0 || prev.ItemDepartmentNumber == 0 || disc.ItemDepartmentNumber == prev.ItemDepartmentNumber
			remainderCents := math.Round((prev.Amount + disc.Amount) * 100)
			if deptOK && remainderCents >= 0 {
				if remainderCents == 0 {
					prev.Amount = 0
				} else {
					prev.Amount += disc.Amount
				}
				continue
			}
		}
		orphaned = append(orphaned, disc)
	}
	return
}

// Tender represents payment information on a receipt
type Tender struct {
	TenderTypeCode               string  `json:"tenderTypeCode"`
	TenderSubTypeCode            string  `json:"tenderSubTypeCode"`
	TenderDescription            string  `json:"tenderDescription"`
	AmountTender                 float64 `json:"amountTender"`
	DisplayAccountNumber         string  `json:"displayAccountNumber"`
	SequenceNumber               string  `json:"sequenceNumber"`
	ApprovalNumber               string  `json:"approvalNumber"`
	ResponseCode                 string  `json:"responseCode"`
	TenderTypeName               string  `json:"tenderTypeName"`
	TransactionID                string  `json:"transactionID"`
	MerchantID                   string  `json:"merchantID"`
	EntryMethod                  string  `json:"entryMethod"`
	TenderAcctTxnNumber          string  `json:"tenderAcctTxnNumber"`
	TenderAuthorizationCode      string  `json:"tenderAuthorizationCode"`
	TenderTypeNameFr             string  `json:"tenderTypeNameFr"`
	TenderEntryMethodDescription string  `json:"tenderEntryMethodDescription"`
	WalletType                   string  `json:"walletType"`
	WalletID                     string  `json:"walletId"`
	StoredValueBucket            string  `json:"storedValueBucket"`
}

// SubTaxes represents detailed tax breakdown on a receipt
type SubTaxes struct {
	Tax1               float64 `json:"tax1"`
	Tax2               float64 `json:"tax2"`
	Tax3               float64 `json:"tax3"`
	Tax4               float64 `json:"tax4"`
	ATaxPercent        float64 `json:"aTaxPercent"`
	ATaxLegend         string  `json:"aTaxLegend"`
	ATaxAmount         float64 `json:"aTaxAmount"`
	ATaxPrintCode      string  `json:"aTaxPrintCode"`
	ATaxPrintCodeFR    string  `json:"aTaxPrintCodeFR"`
	ATaxIdentifierCode string  `json:"aTaxIdentifierCode"`
	BTaxPercent        float64 `json:"bTaxPercent"`
	BTaxLegend         string  `json:"bTaxLegend"`
	BTaxAmount         float64 `json:"bTaxAmount"`
	BTaxPrintCode      string  `json:"bTaxPrintCode"`
	BTaxPrintCodeFR    string  `json:"bTaxPrintCodeFR"`
	BTaxIdentifierCode string  `json:"bTaxIdentifierCode"`
	CTaxPercent        float64 `json:"cTaxPercent"`
	CTaxLegend         string  `json:"cTaxLegend"`
	CTaxAmount         float64 `json:"cTaxAmount"`
	CTaxIdentifierCode string  `json:"cTaxIdentifierCode"`
	DTaxPercent        float64 `json:"dTaxPercent"`
	DTaxLegend         string  `json:"dTaxLegend"`
	DTaxAmount         float64 `json:"dTaxAmount"`
	DTaxPrintCode      string  `json:"dTaxPrintCode"`
	DTaxPrintCodeFR    string  `json:"dTaxPrintCodeFR"`
	DTaxIdentifierCode string  `json:"dTaxIdentifierCode"`
	UTaxLegend         string  `json:"uTaxLegend"`
	UTaxAmount         float64 `json:"uTaxAmount"`
	UTaxableAmount     float64 `json:"uTaxableAmount"`
}

// ReceiptsWithCountsResponse represents the response from the receipts query
type ReceiptsWithCountsResponse struct {
	InWarehouse   int       `json:"inWarehouse"`
	GasStation    int       `json:"gasStation"`
	CarWash       int       `json:"carWash"`
	GasAndCarWash int       `json:"gasAndCarWash"`
	Receipts      []Receipt `json:"receipts"`
}
