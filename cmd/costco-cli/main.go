package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/eshaffer321/costco-go/pkg/costco"
)

const (
	dateLayout        = "2006-01-02"
	receiptDateLayout = "1/02/2006"
	separatorWidth    = 80
)

var (
	separatorLine    = strings.Repeat("=", separatorWidth)
	validAccountName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	safePOSIXArg     = regexp.MustCompile(`^[a-zA-Z0-9_./:@+-]+$`)
	safeWindowsArg   = regexp.MustCompile(`^[a-zA-Z0-9_./:\\@+-]+$`)
)

type cliTarget struct {
	configDir string
	account   string
	customDir string
}

func quoteCLIArg(arg string) string {
	return quoteCLIArgForOS(arg, runtime.GOOS)
}

func quoteCLIArgForOS(arg, goos string) string {
	if goos == "windows" {
		if safeWindowsArg.MatchString(arg) {
			return arg
		}
		var b strings.Builder
		b.WriteByte('"')
		backslashes := 0
		for i := 0; i < len(arg); i++ {
			switch arg[i] {
			case '\\':
				backslashes++
			case '"':
				for range backslashes*2 + 1 {
					b.WriteByte('\\')
				}
				b.WriteByte('"')
				backslashes = 0
			default:
				for range backslashes {
					b.WriteByte('\\')
				}
				backslashes = 0
				b.WriteByte(arg[i])
			}
		}
		for range backslashes * 2 {
			b.WriteByte('\\')
		}
		b.WriteByte('"')
		return b.String()
	}

	if safePOSIXArg.MatchString(arg) {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func (t cliTarget) commandHint(cmd string) string {
	switch {
	case t.account != "":
		return fmt.Sprintf("costco-cli -account %s -cmd %s", t.account, cmd)
	case t.customDir != "":
		return fmt.Sprintf("costco-cli -config-dir %s -cmd %s", quoteCLIArg(t.customDir), cmd)
	default:
		return fmt.Sprintf("costco-cli -cmd %s", cmd)
	}
}

func resolveCLIConfigDir(account string, accountSet bool, configDir string, configDirSet bool) (cliTarget, error) {
	if accountSet && configDirSet {
		return cliTarget{}, fmt.Errorf("-account and -config-dir cannot be used together")
	}
	if accountSet {
		if !validAccountName.MatchString(account) {
			return cliTarget{}, fmt.Errorf("invalid -account %q (must match ^[a-zA-Z0-9_-]+$)", account)
		}
		baseDir, err := costco.DefaultConfigDir()
		if err != nil {
			return cliTarget{}, fmt.Errorf("resolving default config directory: %w", err)
		}
		return cliTarget{
			configDir: filepath.Join(baseDir, "accounts", account),
			account:   account,
		}, nil
	}
	if configDirSet {
		if strings.TrimSpace(configDir) == "" {
			return cliTarget{}, fmt.Errorf("invalid -config-dir %q (must not be empty)", configDir)
		}
		cleaned := filepath.Clean(configDir)
		return cliTarget{
			configDir: cleaned,
			customDir: cleaned,
		}, nil
	}

	baseDir, err := costco.DefaultConfigDir()
	if err != nil {
		return cliTarget{}, fmt.Errorf("resolving default config directory: %w", err)
	}
	return cliTarget{
		configDir: baseDir,
	}, nil
}

type flagParseError struct {
	err error
}

func (e flagParseError) Error() string { return e.err.Error() }
func (e flagParseError) Unwrap() error { return e.err }

func main() {
	if err := runCLI(os.Args[0], os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		var parseErr flagParseError
		if errors.As(err, &parseErr) {
			os.Exit(2)
		}
		log.Fatal(err)
	}
}

func runCLI(progName string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet(progName, flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		command    = fs.String("cmd", "", "Command: setup, import-token, info, orders, receipts, receipt-detail")
		account    = fs.String("account", "", "Named account (stores config/tokens in ~/.costco/accounts/<name>)")
		configDir  = fs.String("config-dir", "", "Custom directory for config.json and tokens.json (cannot be used with -account)")
		startDate  = fs.String("start", "", "Start date (YYYY-MM-DD)")
		endDate    = fs.String("end", "", "End date (YYYY-MM-DD)")
		barcode    = fs.String("barcode", "", "Receipt barcode (for receipt-detail)")
		pageNumber = fs.Int("page", 1, "Page number for orders")
		pageSize   = fs.Int("size", 10, "Page size for orders")
		outputJSON = fs.Bool("json", false, "Output as JSON")
		tokenFile  = fs.String("token-file", "", "Path to a file containing the token JSON (for import-token)")
	)

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return flagParseError{err: err}
	}

	var startSet, endSet, accountSet, configDirSet bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "start":
			startSet = true
		case "end":
			endSet = true
		case "account":
			accountSet = true
		case "config-dir":
			configDirSet = true
		}
	})

	target, targetErr := resolveCLIConfigDir(*account, accountSet, *configDir, configDirSet)
	if targetErr != nil {
		return targetErr
	}

	startTime, endTime, dateErr := parseDateRange(*startDate, startSet, *endDate, endSet, time.Now())
	if dateErr != nil {
		return dateErr
	}

	// Handle setup, import-token, and info commands first
	switch *command {
	case "setup":
		return setupCredentialsWithIO(target, stdin, stdout)
	case "import-token":
		if *tokenFile != "" {
			return runImportTokensFromFile(*tokenFile, target.configDir, stdout)
		}
		return runImportTokens(target.configDir, stdin, stdout)
	case "info":
		fmt.Fprintln(stdout, costco.GetConfigInfoForDir(target.configDir))
		return nil
	}

	// Load stored config
	storedConfig, err := costco.LoadConfigFromDir(target.configDir)
	if err != nil {
		return fmt.Errorf("error loading config: %w", err)
	}

	if storedConfig == nil {
		return fmt.Errorf("no configuration found in %s; run '%s' first", target.configDir, target.commandHint("setup"))
	}

	// Check if we have valid tokens
	tokens, err := costco.LoadTokensFromDir(target.configDir)
	if err != nil {
		return fmt.Errorf("error loading tokens: %w", err)
	}
	if tokens == nil || time.Now().After(tokens.RefreshTokenExpiresAt) {
		return fmt.Errorf("no valid tokens found in %s; run '%s' to import tokens from your browser", target.configDir, target.commandHint("import-token"))
	}

	config := costco.Config{
		WarehouseNumber:    storedConfig.WarehouseNumber,
		ConfigDir:          target.configDir,
		TokenRefreshBuffer: 5 * time.Minute,
	}

	client := costco.NewClient(config)
	ctx := context.Background()

	switch *command {
	case "orders":
		return getOrders(ctx, client, target, stdout, startTime.Format(dateLayout), endTime.Format(dateLayout), *pageNumber, *pageSize, *outputJSON)
	case "receipts":
		return getReceipts(ctx, client, target, stdout, startTime, endTime, *outputJSON)
	case "receipt-detail":
		if *barcode == "" {
			return errors.New("barcode is required for receipt-detail command")
		}
		return getReceiptDetail(ctx, client, target, stdout, *barcode, *outputJSON)
	default:
		return fmt.Errorf("unknown command: %s", *command)
	}
}

func parseDateRange(startRaw string, startSet bool, endRaw string, endSet bool, now time.Time) (time.Time, time.Time, error) {
	startTime, err := parseDateFlag("-start", startRaw, startSet, now.AddDate(0, -3, 0))
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	endTime, err := parseDateFlag("-end", endRaw, endSet, now)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return startTime, endTime, nil
}

func parseDateFlag(flagName, value string, set bool, fallback time.Time) (time.Time, error) {
	if !set {
		return time.Date(fallback.Year(), fallback.Month(), fallback.Day(), 0, 0, 0, 0, time.UTC), nil
	}
	parsed, err := time.Parse(dateLayout, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid %s date %q (expected YYYY-MM-DD): %w", flagName, value, err)
	}
	return parsed, nil
}

func formatCommandError(action string, err error, target cliTarget) string {
	msg := fmt.Sprintf("Error %s: %v", action, err)
	if errors.Is(err, costco.ErrAuth) {
		return msg + fmt.Sprintf("\nRun '%s' to re-import tokens from your browser.", target.commandHint("import-token"))
	}
	return msg
}

func getOrders(ctx context.Context, client *costco.Client, target cliTarget, out io.Writer, startDate, endDate string, pageNumber, pageSize int, outputJSON bool) error {
	orders, err := client.GetOnlineOrders(ctx, startDate, endDate, pageNumber, pageSize)
	if err != nil {
		return errors.New(formatCommandError("getting orders", err, target))
	}

	if outputJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err = encoder.Encode(orders); err != nil {
			return fmt.Errorf("error encoding JSON: %w", err)
		}
		return nil
	}

	printOrders(out, orders, startDate, endDate, pageNumber)
	return nil
}

func printOrders(w io.Writer, orders *costco.OnlineOrdersResponse, startDate, endDate string, pageNumber int) {
	fmt.Fprintf(w, "Online Orders (%s to %s)\n", startDate, endDate)
	fmt.Fprintf(w, "Page %d of %d total records\n", pageNumber, orders.TotalNumberOfRecords)
	fmt.Fprintln(w, separatorLine)

	for _, order := range orders.BCOrders {
		fmt.Fprintf(w, "\nOrder #%s\n", order.OrderNumber)
		fmt.Fprintf(w, "  Date: %s\n", order.OrderPlacedDate)
		fmt.Fprintf(w, "  Status: %s\n", order.Status)
		fmt.Fprintf(w, "  Total: $%.2f\n", order.OrderTotal)
		fmt.Fprintf(w, "  Warehouse: %s\n", order.WarehouseNumber)

		if len(order.OrderLineItems) > 0 {
			fmt.Fprintf(w, "  Items: %d\n", len(order.OrderLineItems))
			for i, item := range order.OrderLineItems {
				if i < 3 {
					fmt.Fprintf(w, "    - %s (Status: %s)\n", item.ItemDescription, item.Status)
				}
			}
			if len(order.OrderLineItems) > 3 {
				fmt.Fprintf(w, "    ... and %d more items\n", len(order.OrderLineItems)-3)
			}
		}
	}
}

func getReceipts(ctx context.Context, client *costco.Client, target cliTarget, out io.Writer, startTime, endTime time.Time, outputJSON bool) error {
	// Convert date format for receipts API (M/DD/YYYY)
	startDateFormatted := startTime.Format(receiptDateLayout)
	endDateFormatted := endTime.Format(receiptDateLayout)

	receipts, err := client.GetReceipts(ctx, startDateFormatted, endDateFormatted, "all", "all")
	if err != nil {
		return errors.New(formatCommandError("getting receipts", err, target))
	}

	if outputJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err = encoder.Encode(receipts); err != nil {
			return fmt.Errorf("error encoding JSON: %w", err)
		}
		return nil
	}

	printReceipts(out, receipts, startTime.Format(dateLayout), endTime.Format(dateLayout))
	return nil
}

func printReceipts(w io.Writer, receipts *costco.ReceiptsWithCountsResponse, startDate, endDate string) {
	fmt.Fprintf(w, "Receipts (%s to %s)\n", startDate, endDate)
	fmt.Fprintf(w, "In-Warehouse: %d, Gas Station: %d, Car Wash: %d\n",
		receipts.InWarehouse, receipts.GasStation, receipts.CarWash)
	fmt.Fprintln(w, separatorLine)

	for _, receipt := range receipts.Receipts {
		fmt.Fprintf(w, "\n%s - %s\n", receipt.TransactionDateTime, receipt.ReceiptType)
		fmt.Fprintf(w, "  Warehouse: %s\n", receipt.WarehouseName)
		fmt.Fprintf(w, "  Barcode: %s\n", receipt.TransactionBarcode)
		fmt.Fprintf(w, "  Total: $%.2f\n", receipt.Total)
		fmt.Fprintf(w, "  Items: %d\n", receipt.TotalItemCount)
	}
}

func getReceiptDetail(ctx context.Context, client *costco.Client, target cliTarget, out io.Writer, barcode string, outputJSON bool) error {
	receipt, err := client.GetReceiptDetail(ctx, barcode, "warehouse")
	if err != nil {
		return errors.New(formatCommandError("getting receipt detail", err, target))
	}

	if outputJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err = encoder.Encode(receipt); err != nil {
			return fmt.Errorf("error encoding JSON: %w", err)
		}
		return nil
	}

	printReceiptDetail(out, receipt)
	return nil
}

func printReceiptDetail(w io.Writer, receipt *costco.Receipt) {
	fmt.Fprintf(w, "Receipt Detail\n")
	fmt.Fprintln(w, separatorLine)
	fmt.Fprintf(w, "Date: %s\n", receipt.TransactionDateTime)
	fmt.Fprintf(w, "Warehouse: %s (#%d)\n", receipt.WarehouseName, receipt.WarehouseNumber)
	fmt.Fprintf(w, "Address: %s, %s, %s %s\n",
		receipt.WarehouseAddress1, receipt.WarehouseCity,
		receipt.WarehouseState, receipt.WarehousePostalCode)
	fmt.Fprintf(w, "Barcode: %s\n", receipt.TransactionBarcode)
	fmt.Fprintf(w, "Member: %s\n", receipt.MembershipNumber)
	fmt.Fprintln(w)

	fmt.Fprintln(w, "Items:")
	for _, item := range receipt.ItemArray {
		fmt.Fprintf(w, "  %s - %s %s\n", item.ItemNumber, item.ItemDescription01, item.ItemDescription02)
		if item.Unit > 1 {
			fmt.Fprintf(w, "    Qty: %d @ $%.2f = $%.2f\n", item.Unit, item.ItemUnitPriceAmount, item.Amount)
		} else {
			fmt.Fprintf(w, "    $%.2f\n", item.Amount)
		}
	}

	fmt.Fprintln(w)
	fmt.Fprintf(w, "Subtotal: $%.2f\n", receipt.SubTotal)
	fmt.Fprintf(w, "Tax: $%.2f\n", receipt.Taxes)
	fmt.Fprintf(w, "Total: $%.2f\n", receipt.Total)

	if len(receipt.TenderArray) > 0 {
		fmt.Fprintln(w, "\nPayment:")
		for _, tender := range receipt.TenderArray {
			fmt.Fprintf(w, "  %s (%s): $%.2f\n",
				tender.TenderDescription, tender.DisplayAccountNumber, tender.AmountTender)
		}
	}
}
