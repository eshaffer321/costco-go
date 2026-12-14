package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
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
			got := formatCommandError(tc.action, tc.err, cliTarget{})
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

	t.Run("auth error hint preserves -account flag", func(t *testing.T) {
		got := formatCommandError("getting orders", costco.ErrAuth, cliTarget{account: "spouse"})
		assert.Contains(t, got, "costco-cli -account spouse -cmd import-token")
	})

	t.Run("auth error hint preserves -config-dir flag", func(t *testing.T) {
		got := formatCommandError("getting orders", costco.ErrAuth, cliTarget{customDir: "/tmp/my costco"})
		assert.Contains(t, got, fmt.Sprintf("costco-cli -config-dir %s -cmd import-token", quoteCLIArg("/tmp/my costco")))
	})

	t.Run("auth error hint quotes shell metacharacters in -config-dir", func(t *testing.T) {
		for _, dir := range []string{"/tmp/costco$USER", "/tmp/$(whoami)", "/tmp/it's"} {
			got := formatCommandError("getting orders", costco.ErrAuth, cliTarget{customDir: dir})
			assert.Contains(t, got, fmt.Sprintf("costco-cli -config-dir %s -cmd import-token", quoteCLIArg(dir)))
		}
	})
}

func TestFormatCommandError_RealClientAuthError(t *testing.T) {
	withTempConfig(t)

	client := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
	})

	_, ordersErr := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
	require.Error(t, ordersErr)
	assert.Contains(t, formatCommandError("getting orders", ordersErr, cliTarget{}), "costco-cli -cmd import-token")

	_, receiptsErr := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	require.Error(t, receiptsErr)
	assert.Contains(t, formatCommandError("getting receipts", receiptsErr, cliTarget{}), "costco-cli -cmd import-token")

	_, detailErr := client.GetReceiptDetail(context.Background(), "12345", "warehouse")
	require.Error(t, detailErr)
	assert.Contains(t, formatCommandError("getting receipt detail", detailErr, cliTarget{}), "costco-cli -cmd import-token")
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

func TestResolveCLIConfigDir(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), ".costco")
	t.Setenv("COSTCO_TEST_CONFIG_PATH", baseDir)

	t.Run("default resolves to base config dir", func(t *testing.T) {
		target, err := resolveCLIConfigDir("", false, "", false)
		require.NoError(t, err)
		assert.Equal(t, baseDir, target.configDir)
		assert.Empty(t, target.account)
		assert.Empty(t, target.customDir)
		assert.Equal(t, "costco-cli -cmd import-token", target.commandHint("import-token"))
	})

	t.Run("valid named account resolves under accounts subdir", func(t *testing.T) {
		for _, acct := range []string{"spouse", "Primary_Member-2", "acct01"} {
			target, err := resolveCLIConfigDir(acct, true, "", false)
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(baseDir, "accounts", acct), target.configDir)
			assert.Equal(t, acct, target.account)
			assert.Equal(t, fmt.Sprintf("costco-cli -account %s -cmd setup", acct), target.commandHint("setup"))
		}
	})

	t.Run("invalid account names are rejected", func(t *testing.T) {
		invalid := []string{
			"",
			"   ",
			"../evil",
			"..",
			".",
			"a/b",
			`a\b`,
			"a.b",
			"my account",
			" spouse",
			"spouse ",
			"spouse\x00evil",
		}
		for _, acct := range invalid {
			_, err := resolveCLIConfigDir(acct, true, "", false)
			require.Error(t, err, "expected error for account %q", acct)
			assert.Contains(t, err.Error(), "-account")
		}
	})

	t.Run("explicit config-dir resolves cleaned path and preserves meaningful whitespace", func(t *testing.T) {
		rawDir := filepath.Join(t.TempDir(), "custom", "..", "acct-dir")
		target, err := resolveCLIConfigDir("", false, rawDir, true)
		require.NoError(t, err)
		wantDir := filepath.Clean(rawDir)
		assert.Equal(t, wantDir, target.configDir)
		assert.Equal(t, wantDir, target.customDir)
		assert.Equal(t, fmt.Sprintf("costco-cli -config-dir %s -cmd import-token", quoteCLIArg(wantDir)), target.commandHint("import-token"))

		// Cleaning "account /." preserves the trailing space consistently with pkg/costco.
		spacedRaw := filepath.Join(t.TempDir(), "account ") + string(os.PathSeparator) + "."
		spacedTarget, err := resolveCLIConfigDir("", false, spacedRaw, true)
		require.NoError(t, err)
		assert.Equal(t, filepath.Clean(spacedRaw), spacedTarget.configDir)
		assert.True(t, strings.HasSuffix(spacedTarget.configDir, "account "))
	})

	t.Run("empty or whitespace config-dir is rejected", func(t *testing.T) {
		for _, dir := range []string{"", "   "} {
			_, err := resolveCLIConfigDir("", false, dir, true)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "-config-dir")
		}
	})

	t.Run("specifying both -account and -config-dir is rejected", func(t *testing.T) {
		_, err := resolveCLIConfigDir("spouse", true, "/tmp/custom", true)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "-account")
		assert.Contains(t, err.Error(), "-config-dir")

		_, err = resolveCLIConfigDir("", true, "", true)
		require.Error(t, err)
	})
}

func TestQuoteCLIArgForOS(t *testing.T) {
	tests := []struct {
		name string
		goos string
		arg  string
		want string
	}{
		{
			name: "posix plain path stays unquoted",
			goos: "linux",
			arg:  "/tmp/costco/acct-1",
			want: "/tmp/costco/acct-1",
		},
		{
			name: "posix spaces use single quotes",
			goos: "darwin",
			arg:  "/tmp/my costco",
			want: "'/tmp/my costco'",
		},
		{
			name: "posix dollar variable is literal",
			goos: "linux",
			arg:  "/tmp/costco$USER",
			want: "'/tmp/costco$USER'",
		},
		{
			name: "posix command substitution is literal",
			goos: "linux",
			arg:  "/tmp/$(whoami)",
			want: "'/tmp/$(whoami)'",
		},
		{
			name: "posix backticks are literal",
			goos: "linux",
			arg:  "/tmp/`id`",
			want: "'/tmp/`id`'",
		},
		{
			name: "posix embedded single quote is escaped",
			goos: "linux",
			arg:  "/tmp/it's",
			want: `'/tmp/it'\''s'`,
		},
		{
			name: "posix embedded double quote stays literal inside single quotes",
			goos: "linux",
			arg:  `/tmp/a"b`,
			want: `'/tmp/a"b'`,
		},
		{
			name: "windows drive path stays unquoted without doubling backslashes",
			goos: "windows",
			arg:  `C:\Users\alice\costco`,
			want: `C:\Users\alice\costco`,
		},
		{
			name: "windows UNC path stays unquoted",
			goos: "windows",
			arg:  `\\server\share\costco`,
			want: `\\server\share\costco`,
		},
		{
			name: "windows path with spaces uses double quotes preserving backslashes",
			goos: "windows",
			arg:  `C:\Users\my costco`,
			want: `"C:\Users\my costco"`,
		},
		{
			name: "windows path with trailing backslash escapes closing quote",
			goos: "windows",
			arg:  `C:\Users\my costco\`,
			want: `"C:\Users\my costco\\"`,
		},
		{
			name: "windows embedded double quote is escaped",
			goos: "windows",
			arg:  `C:\Users\a\"b`,
			want: `"C:\Users\a\\\"b"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, quoteCLIArgForOS(tc.arg, tc.goos))
		})
	}
}

func TestCLI_AccountAndConfigDir(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "costco-cli")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}

	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	buildOut, err := buildCmd.CombinedOutput()
	require.NoError(t, err, "go build failed: %s", string(buildOut))

	baseDir := filepath.Join(t.TempDir(), ".costco")
	env := append(os.Environ(), "COSTCO_TEST_CONFIG_PATH="+baseDir)

	t.Run("rejects path traversal and invalid flag combinations", func(t *testing.T) {
		// Provide a valid token file so only -account validation prevents writing tokens.
		validTokenFile := filepath.Join(t.TempDir(), "valid-token.json")
		exp := time.Now().Add(1 * time.Hour).Unix()
		require.NoError(t, os.WriteFile(validTokenFile, []byte(tokenJSON(t, exp)), 0600))

		badCases := []struct {
			args    []string
			wantErr string
		}{
			{
				args:    []string{"-account", "../evil", "-cmd", "import-token", "-token-file", validTokenFile},
				wantErr: "invalid -account",
			},
			{
				args:    []string{"-account", "../../evil", "-cmd", "import-token", "-token-file", validTokenFile},
				wantErr: "invalid -account",
			},
			{
				args:    []string{"-account", "a/b", "-cmd", "info"},
				wantErr: "invalid -account",
			},
			{
				args:    []string{"-account=", "-cmd", "info"},
				wantErr: "invalid -account",
			},
			{
				args:    []string{"-config-dir=", "-cmd", "info"},
				wantErr: "invalid -config-dir",
			},
			{
				args:    []string{"-account", "spouse", "-config-dir", filepath.Join(t.TempDir(), "other"), "-cmd", "info"},
				wantErr: "-account and -config-dir cannot be used together",
			},
		}
		for _, tc := range badCases {
			cmd := exec.Command(binPath, tc.args...)
			cmd.Env = env
			out, runErr := cmd.CombinedOutput()
			require.Error(t, runErr, "expected non-zero exit for args %v, output: %s", tc.args, string(out))
			assert.Contains(t, string(out), tc.wantErr)
		}

		// Ensure neither ../evil (baseDir/evil) nor ../../evil (parent(baseDir)/evil) was created.
		_, statErr := os.Stat(filepath.Join(baseDir, "evil"))
		assert.True(t, os.IsNotExist(statErr))
		_, statErr = os.Stat(filepath.Join(filepath.Dir(baseDir), "evil"))
		assert.True(t, os.IsNotExist(statErr))
	})

	t.Run("setup, import-token, and info operate on named account and print actual path", func(t *testing.T) {
		accountDir := filepath.Join(baseDir, "accounts", "spouse")

		// 1. Setup
		setupCmd := exec.Command(binPath, "-account", "spouse", "-cmd", "setup")
		setupCmd.Env = env
		setupCmd.Stdin = strings.NewReader("555\n")
		setupOut, err := setupCmd.CombinedOutput()
		require.NoError(t, err, "setup failed: %s", string(setupOut))
		assert.Contains(t, string(setupOut), accountDir)
		assert.Contains(t, string(setupOut), filepath.Join(accountDir, "config.json"))
		assert.Contains(t, string(setupOut), "costco-cli -account spouse -cmd import-token")
		assert.NotContains(t, string(setupOut), "~/.costco/")

		// Default config must remain absent
		_, statErr := os.Stat(filepath.Join(baseDir, "config.json"))
		assert.True(t, os.IsNotExist(statErr))

		// 2. Import token from file
		tokenFile := filepath.Join(t.TempDir(), "token.json")
		exp := time.Now().Add(1 * time.Hour).Unix()
		require.NoError(t, os.WriteFile(tokenFile, []byte(tokenJSON(t, exp)), 0600))

		importCmd := exec.Command(binPath, "-account", "spouse", "-cmd", "import-token", "-token-file", tokenFile)
		importCmd.Env = env
		importOut, err := importCmd.CombinedOutput()
		require.NoError(t, err, "import-token failed: %s", string(importOut))
		assert.Contains(t, string(importOut), filepath.Join(accountDir, "tokens.json"))
		assert.NotContains(t, string(importOut), "~/.costco/")

		// Default tokens must remain absent
		_, statErr = os.Stat(filepath.Join(baseDir, "tokens.json"))
		assert.True(t, os.IsNotExist(statErr))

		// 3. Info
		infoCmd := exec.Command(binPath, "-account", "spouse", "-cmd", "info")
		infoCmd.Env = env
		infoOut, err := infoCmd.CombinedOutput()
		require.NoError(t, err, "info failed: %s", string(infoOut))
		assert.Contains(t, string(infoOut), "Config directory: "+accountDir)
		assert.Contains(t, string(infoOut), filepath.Join(accountDir, "config.json")+" (exists)")
		assert.Contains(t, string(infoOut), filepath.Join(accountDir, "tokens.json")+" (exists)")
		assert.Contains(t, string(infoOut), "Token valid until:")
	})

	t.Run("custom -config-dir isolates setup, import-token, and info", func(t *testing.T) {
		customDir := filepath.Join(t.TempDir(), "custom-costco")

		setupCmd := exec.Command(binPath, "-config-dir", customDir, "-cmd", "setup")
		setupCmd.Env = env
		setupCmd.Stdin = strings.NewReader("777\n")
		setupOut, err := setupCmd.CombinedOutput()
		require.NoError(t, err, "setup failed: %s", string(setupOut))
		assert.Contains(t, string(setupOut), filepath.Join(customDir, "config.json"))
		assert.Contains(t, string(setupOut), fmt.Sprintf("costco-cli -config-dir %s -cmd import-token", quoteCLIArg(customDir)))

		tokenFile := filepath.Join(t.TempDir(), "token.json")
		exp := time.Now().Add(1 * time.Hour).Unix()
		require.NoError(t, os.WriteFile(tokenFile, []byte(tokenJSON(t, exp)), 0600))

		importCmd := exec.Command(binPath, "-config-dir", customDir, "-cmd", "import-token", "-token-file", tokenFile)
		importCmd.Env = env
		importOut, err := importCmd.CombinedOutput()
		require.NoError(t, err, "import-token failed: %s", string(importOut))
		assert.Contains(t, string(importOut), filepath.Join(customDir, "tokens.json"))

		infoCmd := exec.Command(binPath, "-config-dir", customDir, "-cmd", "info")
		infoCmd.Env = env
		infoOut, err := infoCmd.CombinedOutput()
		require.NoError(t, err, "info failed: %s", string(infoOut))
		assert.Contains(t, string(infoOut), "Config directory: "+customDir)
		assert.Contains(t, string(infoOut), "config.json (exists)")
		assert.Contains(t, string(infoOut), "tokens.json (exists)")
	})

	t.Run("API commands do not fall back to default dir for unconfigured named account", func(t *testing.T) {
		// Seed default baseDir with valid config and tokens.
		require.NoError(t, costco.SaveConfigToDir(baseDir, &costco.StoredConfig{WarehouseNumber: "847"}))
		require.NoError(t, costco.SaveTokensToDir(baseDir, &costco.StoredTokens{
			IDToken:               buildImportTestJWT(time.Now().Add(1 * time.Hour).Unix()),
			RefreshToken:          "default-refresh",
			TokenExpiry:           time.Now().Add(1 * time.Hour),
			RefreshTokenExpiresAt: time.Now().Add(30 * 24 * time.Hour),
		}))

		// Unconfigured named account must fail asking for setup of that account.
		ordersCmd := exec.Command(binPath, "-account", "unconfigured", "-cmd", "orders")
		ordersCmd.Env = env
		ordersOut, err := ordersCmd.CombinedOutput()
		require.Error(t, err)
		assert.Contains(t, string(ordersOut), "costco-cli -account unconfigured -cmd setup")

		// Named account with config but no tokens must fail asking for import-token of that account.
		otherDir := filepath.Join(baseDir, "accounts", "notokens")
		require.NoError(t, costco.SaveConfigToDir(otherDir, &costco.StoredConfig{WarehouseNumber: "847"}))

		ordersCmd2 := exec.Command(binPath, "-account", "notokens", "-cmd", "orders")
		ordersCmd2.Env = env
		ordersOut2, err := ordersCmd2.CombinedOutput()
		require.Error(t, err)
		assert.Contains(t, string(ordersOut2), "costco-cli -account notokens -cmd import-token")
	})
}

func TestRunCLI(t *testing.T) {
	baseDir := withTempConfig(t)

	t.Run("help prints usage and returns flag.ErrHelp", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		err := runCLI("costco-cli", []string{"-help"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorIs(t, err, flag.ErrHelp)
		assert.Contains(t, stderr.String(), "Usage of costco-cli")
		assert.Contains(t, stderr.String(), "-account")
		assert.Contains(t, stderr.String(), "-config-dir")
	})

	t.Run("invalid flag syntax returns wrapped flagParseError", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		err := runCLI("costco-cli", []string{"-unknown"}, strings.NewReader(""), &stdout, &stderr)
		require.Error(t, err)
		var parseErr flagParseError
		require.ErrorAs(t, err, &parseErr)
		assert.Contains(t, parseErr.Error(), "flag provided but not defined: -unknown")
		assert.NotNil(t, errors.Unwrap(parseErr))
	})

	t.Run("rejects invalid account and conflicting flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		err := runCLI("costco-cli", []string{"-account", "../evil", "-cmd", "info"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "invalid -account")

		err = runCLI("costco-cli", []string{"-account", "spouse", "-config-dir", t.TempDir(), "-cmd", "info"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "-account and -config-dir cannot be used together")
	})

	t.Run("rejects invalid date flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		err := runCLI("costco-cli", []string{"-cmd", "orders", "-start", "2025-1-5", "-end", "2025-01-31"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "-start")
	})

	t.Run("setup, import-token (stdin and file), and info for named account", func(t *testing.T) {
		accountDir := filepath.Join(baseDir, "accounts", "partner")
		var stdout, stderr bytes.Buffer

		require.NoError(t, runCLI("costco-cli", []string{"-account", "partner", "-cmd", "setup"}, strings.NewReader("444\n"), &stdout, &stderr))
		assert.Contains(t, stdout.String(), filepath.Join(accountDir, "config.json"))
		assert.Contains(t, stdout.String(), "costco-cli -account partner -cmd import-token")

		exp := time.Now().Add(1 * time.Hour).Unix()
		stdout.Reset()
		require.NoError(t, runCLI("costco-cli", []string{"-account", "partner", "-cmd", "import-token"}, strings.NewReader(tokenJSON(t, exp)), &stdout, &stderr))
		assert.Contains(t, stdout.String(), filepath.Join(accountDir, "tokens.json"))

		tokenFile := filepath.Join(t.TempDir(), "tok.json")
		require.NoError(t, os.WriteFile(tokenFile, []byte(tokenJSON(t, exp)), 0600))
		stdout.Reset()
		require.NoError(t, runCLI("costco-cli", []string{"-account", "partner", "-cmd", "import-token", "-token-file", tokenFile}, strings.NewReader(""), &stdout, &stderr))
		assert.Contains(t, stdout.String(), filepath.Join(accountDir, "tokens.json"))

		stdout.Reset()
		require.NoError(t, runCLI("costco-cli", []string{"-account", "partner", "-cmd", "info"}, strings.NewReader(""), &stdout, &stderr))
		assert.Contains(t, stdout.String(), "Config directory: "+accountDir)
		assert.Contains(t, stdout.String(), "config.json (exists)")
		assert.Contains(t, stdout.String(), "tokens.json (exists)")
	})

	t.Run("API command prechecks: missing config, corrupt config, missing/corrupt tokens, missing barcode, unknown command", func(t *testing.T) {
		var stdout, stderr bytes.Buffer

		// Missing config
		err := runCLI("costco-cli", []string{"-account", "missing", "-cmd", "orders"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "costco-cli -account missing -cmd setup")

		// Corrupt config
		corruptDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(corruptDir, "config.json"), []byte("{"), 0600))
		err = runCLI("costco-cli", []string{"-config-dir", corruptDir, "-cmd", "orders"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "error loading config")

		// Valid config, missing tokens
		validDir := t.TempDir()
		require.NoError(t, costco.SaveConfigToDir(validDir, &costco.StoredConfig{WarehouseNumber: "847"}))
		err = runCLI("costco-cli", []string{"-config-dir", validDir, "-cmd", "orders"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "no valid tokens found")

		// Corrupt tokens
		require.NoError(t, os.WriteFile(filepath.Join(validDir, "tokens.json"), []byte("{"), 0600))
		err = runCLI("costco-cli", []string{"-config-dir", validDir, "-cmd", "orders"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "error loading tokens")

		// Valid config + valid tokens -> receipt-detail missing barcode & unknown command
		require.NoError(t, costco.SaveTokensToDir(validDir, &costco.StoredTokens{
			IDToken:               buildImportTestJWT(time.Now().Add(1 * time.Hour).Unix()),
			RefreshToken:          "valid-refresh",
			TokenExpiry:           time.Now().Add(1 * time.Hour),
			RefreshTokenExpiresAt: time.Now().Add(30 * 24 * time.Hour),
		}))

		err = runCLI("costco-cli", []string{"-config-dir", validDir, "-cmd", "receipt-detail"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "barcode is required")

		err = runCLI("costco-cli", []string{"-config-dir", validDir, "-cmd", "bogus"}, strings.NewReader(""), &stdout, &stderr)
		assert.ErrorContains(t, err, "unknown command: bogus")
	})
}

func TestCommandWrappers_PropagateTargetHintOnAuthError(t *testing.T) {
	emptyDir := t.TempDir()
	client := costco.NewClient(costco.Config{
		WarehouseNumber: "847",
		ConfigDir:       emptyDir,
	})
	target := cliTarget{configDir: emptyDir, account: "spouse"}
	now := time.Date(2025, 4, 15, 0, 0, 0, 0, time.UTC)

	var out bytes.Buffer
	err := getOrders(context.Background(), client, target, &out, "2025-01-01", "2025-01-31", 1, 10, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "costco-cli -account spouse -cmd import-token")

	err = getReceipts(context.Background(), client, target, &out, now.AddDate(0, -1, 0), now, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "costco-cli -account spouse -cmd import-token")

	err = getReceiptDetail(context.Background(), client, target, &out, "12345", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "costco-cli -account spouse -cmd import-token")
}

func TestCLI_FlagParseErrorsExit2WithoutDuplicateStderr(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "costco-cli")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}

	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	buildOut, err := buildCmd.CombinedOutput()
	require.NoError(t, err, "go build failed: %s", string(buildOut))

	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "unknown flag",
			args:    []string{"-unknown"},
			wantErr: "flag provided but not defined: -unknown",
		},
		{
			name:    "invalid integer flag",
			args:    []string{"-page", "abc"},
			wantErr: `invalid value "abc" for flag -page`,
		},
		{
			name:    "missing flag value",
			args:    []string{"-account"},
			wantErr: "flag needs an argument: -account",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			cmd := exec.Command(binPath, tc.args...)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			runErr := cmd.Run()

			var exitErr *exec.ExitError
			require.ErrorAs(t, runErr, &exitErr, "expected exit error for %v, stderr: %s", tc.args, stderr.String())
			assert.Equal(t, 2, exitErr.ExitCode())
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), "Usage of ")
			assert.Equal(t, 1, strings.Count(stderr.String(), tc.wantErr), "parse error must be printed once, got stderr:\n%s", stderr.String())
		})
	}
}
