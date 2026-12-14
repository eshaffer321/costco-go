package costco_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"time"

	"github.com/eshaffer321/costco-go/pkg/costco"
)

func ExampleNewClient() {
	// Logs are silently discarded by default.
	// Existing tokens in ~/.costco/tokens.json are loaded automatically.
	client := costco.NewClient(costco.Config{
		WarehouseNumber:    "847",
		TokenRefreshBuffer: 5 * time.Minute,
	})
	_ = client
}

func ExampleNewClient_customConfigDir() {
	// Point separate clients at distinct directories for concurrent multi-login usage.
	primary := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
		ConfigDir:       "/path/to/.costco/accounts/primary",
	})
	secondary := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
		ConfigDir:       "/path/to/.costco/accounts/secondary",
	})
	_, _ = primary, secondary
}

func ExampleNewClient_withLogger() {
	// Text logger writing to stdout with caller-defined scoping attributes.
	textLogger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})).With("system", "costco")

	textClient := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
		Logger:          textLogger,
	})

	// JSON logger at Debug level for detailed diagnostics.
	jsonLogger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))

	jsonClient := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
		Logger:          jsonLogger,
	})

	_, _ = textClient, jsonClient
}

func ExampleClient_GetOnlineOrders() {
	client := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
	})

	orders, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
	if err != nil {
		log.Fatal(err)
	}

	for _, order := range orders.BCOrders {
		fmt.Printf("Order %s: $%.2f\n", order.OrderNumber, order.OrderTotal)
	}
}

func ExampleClient_GetReceipts() {
	client := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
	})

	receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	if err != nil {
		log.Fatal(err)
	}

	for _, receipt := range receipts.Receipts {
		fmt.Printf("Receipt from %s: $%.2f\n", receipt.TransactionDateTime, receipt.Total)
	}
}

func ExampleClient_GetReceiptDetail() {
	client := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
	})

	receipt, err := client.GetReceiptDetail(context.Background(), "21134300501862509051323", "warehouse")
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Receipt total: $%.2f with %d items\n", receipt.Total, receipt.TotalItemCount)
}

func ExampleClient_errorHandling() {
	client := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
	})

	_, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
	if errors.Is(err, costco.ErrAuth) {
		var authErr *costco.AuthError
		if errors.As(err, &authErr) {
			log.Printf("re-authentication required (status=%d code=%s): %s",
				authErr.StatusCode, authErr.Code, authErr.Description)
		}
	}
}

func ExampleNetDiscounts() {
	items := []costco.ReceiptItem{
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
	}

	netted, orphaned := costco.NetDiscounts(items)
	for _, item := range netted {
		fmt.Printf("%s: $%.2f\n", item.ItemDescription01, item.Amount)
	}
	fmt.Printf("Unmatched discounts: %d\n", len(orphaned))
	// Output:
	// GUAC BOWL: $9.99
	// Unmatched discounts: 0
}
