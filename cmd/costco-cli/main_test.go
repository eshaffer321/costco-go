package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eshaffer321/costco-go/pkg/costco"
)

func TestFormatCommandError(t *testing.T) {
	tests := []struct {
		name     string
		action   string
		err      error
		wantHint bool
	}{
		{
			name:     "direct ErrAuth sentinel includes import-token hint",
			action:   "getting orders",
			err:      costco.ErrAuth,
			wantHint: true,
		},
		{
			name:   "wrapped AuthError includes import-token hint",
			action: "getting receipts",
			err: fmt.Errorf("token refresh: %w", &costco.AuthError{
				StatusCode:  http.StatusBadRequest,
				Code:        "invalid_grant",
				Description: "AADB2C90090: The specified token is not valid.",
			}),
			wantHint: true,
		},
		{
			name:     "non-auth error omits import-token hint",
			action:   "getting receipt detail",
			err:      errors.New("request failed (status 500): Internal Server Error"),
			wantHint: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatCommandError(tc.action, tc.err)
			assert.Contains(t, got, "Error "+tc.action+": ")
			assert.Contains(t, got, tc.err.Error())
			if tc.wantHint {
				assert.Contains(t, got, "costco-cli -cmd import-token")
			} else {
				assert.NotContains(t, got, "costco-cli")
				assert.NotContains(t, got, "import-token")
			}
		})
	}
}

func TestFormatCommandError_RealClientAuthError(t *testing.T) {
	withTempConfig(t)

	client := costco.NewClient(costco.Config{
		Email:           "test@example.com",
		WarehouseNumber: "847",
	})

	_, ordersErr := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
	require.Error(t, ordersErr)
	assert.Contains(t, formatCommandError("getting orders", ordersErr), "costco-cli -cmd import-token")

	_, receiptsErr := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	require.Error(t, receiptsErr)
	assert.Contains(t, formatCommandError("getting receipts", receiptsErr), "costco-cli -cmd import-token")

	_, detailErr := client.GetReceiptDetail(context.Background(), "12345", "warehouse")
	require.Error(t, detailErr)
	assert.Contains(t, formatCommandError("getting receipt detail", detailErr), "costco-cli -cmd import-token")
}

func TestPrintOrders_SeparatorHasNoNulBytes(t *testing.T) {
	orders := &costco.OnlineOrdersResponse{
		TotalNumberOfRecords: 1,
		BCOrders: []costco.OnlineOrder{
			{
				OrderNumber:     "1001",
				OrderPlacedDate: "2025-01-15",
				Status:          "Delivered",
				OrderTotal:      42.50,
				WarehouseNumber: "847",
				OrderLineItems: []costco.OrderLineItem{
					{ItemDescription: "Item 1", Status: "Delivered"},
					{ItemDescription: "Item 2", Status: "Delivered"},
					{ItemDescription: "Item 3", Status: "Delivered"},
					{ItemDescription: "Item 4", Status: "Delivered"},
				},
			},
		},
	}

	var buf bytes.Buffer
	printOrders(&buf, orders, "2025-01-01", "2025-01-31", 1)
	out := buf.String()

	assert.NotContains(t, out, "\x00")
	assert.Contains(t, out, "\n"+strings.Repeat("=", 80)+"\n")
	assert.Contains(t, out, "Order #1001")
	assert.Contains(t, out, "... and 1 more items")
}

func TestPrintReceipts_SeparatorHasNoNulBytes(t *testing.T) {
	receipts := &costco.ReceiptsWithCountsResponse{
		InWarehouse: 1,
		GasStation:  2,
		CarWash:     0,
		Receipts: []costco.Receipt{
			{
				TransactionDateTime: "2025-01-10T12:34:56",
				ReceiptType:         "In-Warehouse",
				WarehouseName:       "SEATTLE",
				TransactionBarcode:  "211084700001",
				Total:               99.95,
				TotalItemCount:      4,
			},
		},
	}

	var buf bytes.Buffer
	printReceipts(&buf, receipts, "2025-01-01", "2025-01-31")
	out := buf.String()

	assert.NotContains(t, out, "\x00")
	assert.Contains(t, out, "\n"+strings.Repeat("=", 80)+"\n")
	assert.Contains(t, out, "Receipts (2025-01-01 to 2025-01-31)")
	assert.Contains(t, out, "Barcode: 211084700001")
}

func TestPrintReceiptDetail_SeparatorHasNoNulBytes(t *testing.T) {
	receipt := &costco.Receipt{
		TransactionDateTime: "2025-01-10T12:34:56",
		WarehouseName:       "SEATTLE",
		WarehouseNumber:     847,
		WarehouseAddress1:   "4401 4TH AVE S",
		WarehouseCity:       "SEATTLE",
		WarehouseState:      "WA",
		WarehousePostalCode: "98134",
		TransactionBarcode:  "211084700001",
		MembershipNumber:    "111222333",
		SubTotal:            24.98,
		Taxes:               2.50,
		Total:               27.48,
		ItemArray: []costco.ReceiptItem{
			{
				ItemNumber:          "12345",
				ItemDescription01:   "KS PAPER TOWELS",
				ItemDescription02:   "12PK",
				Unit:                1,
				ItemUnitPriceAmount: 19.99,
				Amount:              19.99,
			},
			{
				ItemNumber:          "67890",
				ItemDescription01:   "BANANAS",
				Unit:                2,
				ItemUnitPriceAmount: 2.50,
				Amount:              4.99,
			},
		},
		TenderArray: []costco.Tender{
			{
				TenderDescription:    "VISA",
				DisplayAccountNumber: "1234",
				AmountTender:         27.48,
			},
		},
	}

	var buf bytes.Buffer
	printReceiptDetail(&buf, receipt)
	out := buf.String()

	assert.NotContains(t, out, "\x00")
	assert.Contains(t, out, "\n"+strings.Repeat("=", 80)+"\n")
	assert.Contains(t, out, "KS PAPER TOWELS")
	assert.Contains(t, out, "Qty: 2 @ $2.50 = $4.99")
	assert.Contains(t, out, "VISA (1234): $27.48")
}

func TestParseDateRange(t *testing.T) {
	now := time.Date(2025, 4, 15, 14, 30, 0, 0, time.UTC)

	tests := []struct {
		name               string
		startRaw           string
		startSet           bool
		endRaw             string
		endSet             bool
		wantStart          string
		wantEnd            string
		wantReceiptStart   string
		wantReceiptEnd     string
		wantErrFlag        string
		wantErrNotContains string
	}{
		{
			name:             "explicit valid dates",
			startRaw:         "2025-01-05",
			startSet:         true,
			endRaw:           "2025-12-31",
			endSet:           true,
			wantStart:        "2025-01-05",
			wantEnd:          "2025-12-31",
			wantReceiptStart: "1/05/2025",
			wantReceiptEnd:   "12/31/2025",
		},
		{
			name:             "omitted flags default to 3 months ago and today",
			wantStart:        "2025-01-15",
			wantEnd:          "2025-04-15",
			wantReceiptStart: "1/15/2025",
			wantReceiptEnd:   "4/15/2025",
		},
		{
			name:               "explicitly empty -start is rejected",
			startRaw:           "",
			startSet:           true,
			wantErrFlag:        "-start",
			wantErrNotContains: "-end",
		},
		{
			name:               "explicitly empty -end is rejected",
			endRaw:             "",
			endSet:             true,
			wantErrFlag:        "-end",
			wantErrNotContains: "-start",
		},
		{
			name:               "invalid -start single digit month and day",
			startRaw:           "2025-1-5",
			startSet:           true,
			endRaw:             "2025-01-31",
			endSet:             true,
			wantErrFlag:        "-start",
			wantErrNotContains: "-end",
		},
		{
			name:               "invalid -end single digit month and day",
			startRaw:           "2025-01-05",
			startSet:           true,
			endRaw:             "2025-1-5",
			endSet:             true,
			wantErrFlag:        "-end",
			wantErrNotContains: "-start",
		},
		{
			name:               "invalid -start calendar date",
			startRaw:           "2025-02-30",
			startSet:           true,
			wantErrFlag:        "-start",
			wantErrNotContains: "-end",
		},
		{
			name:               "invalid -end format with slashes",
			endRaw:             "01/31/2025",
			endSet:             true,
			wantErrFlag:        "-end",
			wantErrNotContains: "-start",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			startTime, endTime, err := parseDateRange(tc.startRaw, tc.startSet, tc.endRaw, tc.endSet, now)
			if tc.wantErrFlag != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErrFlag)
				if tc.wantErrNotContains != "" {
					assert.NotContains(t, err.Error(), tc.wantErrNotContains)
				}
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantStart, startTime.Format(dateLayout))
			assert.Equal(t, tc.wantEnd, endTime.Format(dateLayout))
			assert.Equal(t, tc.wantReceiptStart, startTime.Format(receiptDateLayout))
			assert.Equal(t, tc.wantReceiptEnd, endTime.Format(receiptDateLayout))
		})
	}
}

func TestCLI_InvalidDateFlagsExitNonZero(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "costco-cli")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}

	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	buildOut, err := buildCmd.CombinedOutput()
	require.NoError(t, err, "go build failed: %s", string(buildOut))

	tests := []struct {
		name     string
		args     []string
		wantFlag string
	}{
		{
			name:     "receipts invalid -start",
			args:     []string{"-cmd", "receipts", "-start", "2025-1-5"},
			wantFlag: "-start",
		},
		{
			name:     "receipts invalid -end",
			args:     []string{"-cmd", "receipts", "-end", "2025-1-5"},
			wantFlag: "-end",
		},
		{
			name:     "receipts explicitly empty -start",
			args:     []string{"-cmd", "receipts", "-start="},
			wantFlag: "-start",
		},
		{
			name:     "receipts explicitly empty -end",
			args:     []string{"-cmd", "receipts", "-end="},
			wantFlag: "-end",
		},
		{
			name:     "orders invalid -start",
			args:     []string{"-cmd", "orders", "-start", "2025-1-5"},
			wantFlag: "-start",
		},
		{
			name:     "orders invalid -end",
			args:     []string{"-cmd", "orders", "-end", "2025-1-5"},
			wantFlag: "-end",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(binPath, tc.args...)
			cmd.Env = append(os.Environ(), "COSTCO_TEST_CONFIG_PATH="+filepath.Join(t.TempDir(), ".costco"))
			out, runErr := cmd.CombinedOutput()
			require.Error(t, runErr, "expected non-zero exit for args %v, output: %s", tc.args, string(out))
			assert.NotContains(t, string(out), "\x00")
			assert.Contains(t, string(out), tc.wantFlag)
		})
	}
}
