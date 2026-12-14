# Costco Go Client

[![Version](https://img.shields.io/badge/version-0.6.0-blue.svg)](https://github.com/eshaffer321/costco-go/releases/tag/v0.6.0)

A Go client library and CLI for accessing Costco order history and receipt data via their GraphQL API.

## Features

- OAuth2 authentication with automatic token refresh
- Get online order history
- Get warehouse receipts
- Get detailed receipt information with line items
- Command-line interface
- JSON output support
- Test-driven development with comprehensive test coverage

## Installation

Install the latest version:

```bash
go get github.com/eshaffer321/costco-go/pkg/costco
```

Or install a specific version:

```bash
go get github.com/eshaffer321/costco-go/pkg/costco@v0.6.0
```

## Library Usage

Tokens are loaded automatically from `~/.costco/tokens.json` — bootstrap them once with `costco-cli -cmd import-token` (see [Authentication Setup](#authentication-setup)).

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/eshaffer321/costco-go/pkg/costco"
)

func main() {
	config := costco.Config{
		WarehouseNumber:    "847", // Your local warehouse number
		TokenRefreshBuffer: 5 * time.Minute,
	}

	client := costco.NewClient(config)
	ctx := context.Background()

	// Get online orders
	orders, err := client.GetOnlineOrders(ctx, "2025-01-01", "2025-01-31", 1, 10)
	if err != nil {
		log.Fatal(err)
	}

	for _, order := range orders.BCOrders {
		fmt.Printf("Order %s: $%.2f\n", order.OrderNumber, order.OrderTotal)
	}

	// Get receipts
	receipts, err := client.GetReceipts(ctx, "1/01/2025", "1/31/2025", "all", "all")
	if err != nil {
		log.Fatal(err)
	}

	for _, receipt := range receipts.Receipts {
		fmt.Printf("Receipt from %s: $%.2f\n", receipt.TransactionDateTime, receipt.Total)
	}

	// Get detailed receipt
	receipt, err := client.GetReceiptDetail(ctx, "21134300501862509051323", "warehouse")
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Receipt total: $%.2f with %d items\n", receipt.Total, receipt.TotalItemCount)
}
```

### Multiple Accounts / Custom Config Directory

To manage multiple Costco logins concurrently (for example, primary and secondary household members), pass a distinct `ConfigDir` per `costco.Client` and use the directory-scoped persistence helpers (`LoadConfigFromDir`, `SaveConfigToDir`, `LoadTokensFromDir`, `SaveTokensToDir`, `ClearTokensInDir`, `GetConfigInfoForDir`):

```go
primaryClient := costco.NewClient(costco.Config{
	WarehouseNumber: "847",
	ConfigDir:       "/path/to/.costco/accounts/primary",
})
secondaryClient := costco.NewClient(costco.Config{
	WarehouseNumber: "847",
	ConfigDir:       "/path/to/.costco/accounts/secondary",
})
```

Each client loads and refreshes tokens exclusively in its own `ConfigDir` without touching `~/.costco/tokens.json`. Leave `ConfigDir` empty to keep the default `~/.costco` directory.

### Handling Authentication Errors

Missing tokens, rejected token refreshes (`4xx` except `429`), and GraphQL HTTP `401`/`403` responses return a `*costco.AuthError` wrapping `costco.ErrAuth`:

```go
_, err := client.GetOnlineOrders(ctx, "2025-01-01", "2025-01-31", 1, 10)
if errors.Is(err, costco.ErrAuth) {
	var authErr *costco.AuthError
	if errors.As(err, &authErr) {
		log.Printf("re-authentication required (status=%d code=%s): %s",
			authErr.StatusCode, authErr.Code, authErr.Description)
	}
}
```

## Logging

The client supports optional logger injection using Go's standard `log/slog` package. By default, if no logger is provided, all logs are silently discarded.

### Basic Usage (Silent Mode)

```go
// Logs are silently discarded (default behavior)
config := costco.Config{
	WarehouseNumber: "847",
}
client := costco.NewClient(config)
```

### With Custom Logger

```go
package main

import (
	"context"
	"log"
	"log/slog"
	"os"

	"github.com/eshaffer321/costco-go/pkg/costco"
)

func main() {
	// Create a text logger that outputs to stdout
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	config := costco.Config{
		WarehouseNumber: "847",
		Logger:          logger,
	}

	client := costco.NewClient(config)
	if _, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10); err != nil {
		log.Fatal(err)
	}
}
```

### JSON Logging

For structured JSON logs, use `slog.NewJSONHandler`:

```go
logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
	Level: slog.LevelDebug, // Include debug logs
}))

config := costco.Config{
	WarehouseNumber: "847",
	Logger:          logger,
}

client := costco.NewClient(config)
```

### Log Levels

The client uses the following log levels:

- `Info`: High-level operations (fetching orders, receipts, authentication success)
- `Debug`: Detailed diagnostics, including API requests, token refresh, pre-expiry checks, and returned request/refresh failure details (including bounded HTTP status/body diagnostics)
- `Warn`: Actionable non-fatal issues that do not abort the call or are surfaced alongside partial results (failed token persistence, GraphQL response errors, skipped receipt detail fetches)

Returned errors are logged at `Debug` rather than `Error` so callers running with `WARN`-level loggers control how errors are formatted and logged.

### Structured Logging

All logs use structured key-value pairs for easy parsing and filtering:

```json
{
  "time": "2025-01-15T10:30:00Z",
  "level": "INFO",
  "msg": "fetching online orders",
  "start_date": "2025-01-01",
  "end_date": "2025-01-31",
  "page_number": 1,
  "page_size": 10
}
```

To identify logs in multi-client applications, attach scoping attributes to your logger before passing it in (for example, `logger.With("system", "costco")`).

## CLI Usage

### Build the CLI

```bash
go build -o costco-cli ./cmd/costco-cli
```

### Authentication Setup

Authentication requires a valid token from Costco's OAuth2 endpoint. Tokens are stored in `~/.costco/tokens.json` and automatically refreshed (refresh tokens are valid for ~90 days).

**Step 1 — Configure your default warehouse number:**

```bash
./costco-cli -cmd setup
```

**Step 2 — Import a token from your browser:**

```bash
./costco-cli -cmd import-token
```

This prints instructions and waits for you to press Enter, then opens your `$EDITOR` (falling back to `vi`) with a scratch file — paste the JSON response body there, save, and quit. To get it:

1. Log in to [costco.com](https://www.costco.com) in your browser
2. Open DevTools → Network tab → filter by **Fetch/XHR**
3. Search for **"token"** and select the request to the token endpoint
4. Click the **Response** tab and copy the full JSON body
5. Paste it into the editor, save, and close it

If you'd rather not use the editor, save the response body to a file and pass it directly:

```bash
./costco-cli -cmd import-token -token-file token.json
```

You can also pipe it in non-interactively:

```bash
cat token.json | ./costco-cli -cmd import-token
```

The command will confirm the token was saved to the resolved target path and show the expiry times:

```
✓ Tokens saved to /Users/you/.costco/tokens.json
  ID token valid until:      2026-04-23 14:53:00 MDT
  Refresh token valid until: 2026-07-22 14:38:00 MDT
```

Once tokens are saved, all CLI commands work without any further authentication steps. When the refresh token expires (~90 days), repeat Step 2.

#### Managing Multiple Accounts in the CLI

Use `-account <name>` (alphanumeric, `-`, and `_` only) to store and use credentials under `~/.costco/accounts/<name>`, or pass `-config-dir <dir>` for an arbitrary directory (the two flags cannot be combined):

```bash
./costco-cli -account spouse -cmd setup
./costco-cli -account spouse -cmd import-token
./costco-cli -account spouse -cmd info
./costco-cli -account spouse -cmd receipts
```

### Get online orders

```bash
# Get orders from last 3 months (default)
./costco-cli -cmd orders

# Get orders for specific date range
./costco-cli -cmd orders -start 2025-01-01 -end 2025-01-31

# Get orders with pagination
./costco-cli -cmd orders -page 2 -size 20

# Output as JSON
./costco-cli -cmd orders -json
```

### Get receipts

```bash
# Get all receipts from last 3 months
./costco-cli -cmd receipts

# Get receipts for specific date range
./costco-cli -cmd receipts -start 2025-01-01 -end 2025-01-31

# Output as JSON
./costco-cli -cmd receipts -json
```

### Get receipt details

```bash
# Get detailed receipt with all line items
./costco-cli -cmd receipt-detail -barcode 21134300501862509051323

# Output as JSON
./costco-cli -cmd receipt-detail -barcode 21134300501862509051323 -json
```

### CLI Flags

- `-cmd`: Command to run: `setup`, `import-token`, `info`, `orders`, `receipts`, `receipt-detail`
- `-account`: Named account storing credentials in `~/.costco/accounts/<name>` (must match `^[a-zA-Z0-9_-]+$`; mutually exclusive with `-config-dir`)
- `-config-dir`: Custom directory for `config.json` and `tokens.json` (mutually exclusive with `-account`)
- `-start`: Start date in YYYY-MM-DD format
- `-end`: End date in YYYY-MM-DD format
- `-barcode`: Receipt barcode (required for `receipt-detail`)
- `-page`: Page number for orders (default: 1)
- `-size`: Page size for orders (default: 10)
- `-json`: Output results as JSON
- `-token-file`: Path to a file containing the token JSON (for `import-token`)

## Running Tests

```bash
go test ./pkg/costco -v
```

## API Details

The client uses Costco's OAuth2 authentication flow and GraphQL API:

- **Auth endpoint**: `https://signin.costco.com/.../oauth2/v2.0/token`
- **GraphQL endpoint**: `https://ecom-api.costco.com/ebusiness/order/v1/orders/graphql`
- **Auth header**: `costco-x-authorization: Bearer {id_token}`

The client handles:
- Automatic token refresh before expiry (tokens stored in `~/.costco/tokens.json`)
- Thread-safe token management
- GraphQL query construction and response parsing

Bootstrap tokens using `costco-cli -cmd import-token` — see [Authentication Setup](#authentication-setup) above.

## Data Structures

### Online Orders
- Order header information (date, total, status)
- Line items with shipping details
- Shipment tracking information

### Receipts
- Transaction details (date, warehouse, total)
- Complete line item details with prices
- Tax breakdown
- Payment information
- Membership number

## Handling Discount Line Items

Costco's API returns discounts as separate line items in receipts. These discount items have special characteristics that allow you to identify and process them differently from regular items.

### Discount Item Characteristics

Discount line items have:
- **Negative amount** (e.g., `-4.00`)
- **Negative unit** (e.g., `-1`)
- **Description starting with "/"** followed by the parent item number (e.g., `"/1553261"`)

**Important:** The discount amount is already factored into the receipt's `SubTotal`. You should not double-count discounts when calculating totals.

### Distinguishing Discounts from Returns

Return items also have negative amounts, but they differ from discounts:
- Returns have **normal descriptions** (e.g., "RED GRAPE")
- Returns appear in receipts with **`TransactionType: "Refund"`**
- Returns do **NOT** have the "/" prefix in their description

### Helper Methods

The library provides helper methods to identify and net discount items:

#### IsDiscount()

Returns `true` if a line item is a discount:

```go
for _, item := range receipt.ItemArray {
	if item.IsDiscount() {
		fmt.Printf("Found discount: $%.2f\n", math.Abs(item.Amount))
		continue
	}
	// Process regular items...
}
```

#### GetParentItemNumber()

Returns the item number that the discount applies to:

```go
for _, item := range receipt.ItemArray {
	if item.IsDiscount() {
		parentItemNum := item.GetParentItemNumber()
		fmt.Printf("Discount of $%.2f applies to item %s\n",
			math.Abs(item.Amount),
			parentItemNum)
	}
}
```

#### NetDiscounts()

Applies discount line items to their parent items automatically and returns the netted regular items along with any unmatched discounts:

```go
netted, orphaned := costco.NetDiscounts(receipt.ItemArray)
for _, item := range netted {
	fmt.Printf("%s: $%.2f\n", item.ItemDescription01, item.Amount)
}
fmt.Printf("Unmatched discounts: %d\n", len(orphaned))
```

### Example: Calculating Net Item Amounts

If you prefer to aggregate net amounts by item number directly:

```go
// Build net amounts map
itemAmounts := make(map[string]float64)
itemDescs := make(map[string]string)

for _, item := range receipt.ItemArray {
	if item.IsDiscount() {
		// Apply discount to parent item
		parentNum := item.GetParentItemNumber()
		itemAmounts[parentNum] += item.Amount
	} else {
		// Add regular item
		itemAmounts[item.ItemNumber] += item.Amount
		itemDescs[item.ItemNumber] = item.ItemDescription01
	}
}

// Now process items with net amounts
for itemNum, netAmount := range itemAmounts {
	fmt.Printf("%s: $%.2f\n", itemDescs[itemNum], netAmount)
}
```

### Real-World Example

Given this receipt data:

```json
{
  "itemArray": [
    {
      "itemNumber": "1553261",
      "itemDescription01": "GUAC BOWL",
      "amount": 13.99,
      "unit": 1
    },
    {
      "itemNumber": "363064",
      "itemDescription01": "/1553261",
      "amount": -4.00,
      "unit": -1
    }
  ],
  "subTotal": 9.99,
  "instantSavings": 4.00
}
```

Processing with helpers:

```go
// Item 1: Regular item
item1.IsDiscount() // Returns: false

// Item 2: Discount item
item2.IsDiscount()           // Returns: true
item2.GetParentItemNumber()  // Returns: "1553261"

// Net amount: 13.99 + (-4.00) = 9.99 (matches subTotal)
```

### Use Cases

**Budgeting Applications:** Calculate net amounts per item to accurately categorize spending.

**Price Tracking:** Track both original and discounted prices to analyze savings over time.

**Receipt Processing:** Filter out discount line items to avoid confusion when presenting items to users.

**Analytics:** Aggregate `instantSavings` data across receipts to measure total savings.

## License

MIT
