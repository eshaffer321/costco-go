package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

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
