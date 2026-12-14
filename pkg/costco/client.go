package costco

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Constants moved to constants.go for better organization

type refreshCall struct {
	done     chan struct{}
	err      error
	panicVal any
	panicked bool
	cancel   context.CancelFunc
	waiters  int // protected by Client.mu
}

type Client struct {
	httpClient      *http.Client
	config          Config
	configDir       string
	configDirErr    error
	token           *TokenResponse
	tokenExpiry     time.Time
	tokenGen        uint64 // monotonic counter incremented on each committed token update; protected by mu
	mu              sync.RWMutex
	saveMu          sync.Mutex
	refreshInFlight *refreshCall
	logger          *slog.Logger
}

// getLogger returns the client's logger or a no-op logger if none is set
func (c *Client) getLogger() *slog.Logger {
	if c.logger != nil {
		return c.logger
	}
	// Return a no-op logger that discards all output
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// NewClient creates a new Costco API client with the given configuration.
// The client manages token refresh and GraphQL API operations.
// If tokens exist in Config.ConfigDir (or ~/.costco/tokens.json when ConfigDir is empty,
// imported via `costco-cli -cmd import-token`), they are automatically loaded and refreshed
// before expiry.
//
// Configuration options:
//   - WarehouseNumber: Warehouse number sent with online order queries (default: "847")
//   - ConfigDir: Optional directory for loading and saving tokens.json (default: ~/.costco)
//   - TokenRefreshBuffer: How early to refresh tokens before expiry (default: 5 minutes)
//   - Logger: Optional slog.Logger for structured logging (default: silent mode)
//
// Example:
//
//	config := costco.Config{
//		WarehouseNumber:    "847",
//		TokenRefreshBuffer: 5 * time.Minute,
//		Logger:             slog.Default(),
//	}
//	client := costco.NewClient(config)
func NewClient(config Config) *Client {
	config.WarehouseNumber = strings.TrimSpace(config.WarehouseNumber)
	if config.WarehouseNumber == "" {
		config.WarehouseNumber = DefaultWarehouse
	}

	var resolvedConfigDir string
	var configDirErr error
	if strings.TrimSpace(config.ConfigDir) != "" {
		if absDir, err := filepath.Abs(config.ConfigDir); err != nil {
			configDirErr = fmt.Errorf("resolving config directory %q: %w", config.ConfigDir, err)
		} else {
			resolvedConfigDir = absDir
			config.ConfigDir = absDir
		}
	} else {
		config.ConfigDir = ""
		if defaultDir, err := getConfigPath(); err != nil {
			configDirErr = err
		} else if absDir, err := filepath.Abs(defaultDir); err != nil {
			configDirErr = fmt.Errorf("resolving default config directory %q: %w", defaultDir, err)
		} else {
			resolvedConfigDir = absDir
		}
	}

	if config.TokenRefreshBuffer == 0 {
		config.TokenRefreshBuffer = 5 * time.Minute
	}

	// Use provided logger or no-op logger if none provided
	// Note: Caller is responsible for adding any scoping attributes (e.g., system="costco")
	logger := config.Logger
	if logger == nil {
		// Use a no-op logger that discards all output
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	client := &Client{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		config:       config,
		configDir:    resolvedConfigDir,
		configDirErr: configDirErr,
		logger:       logger,
	}

	// Try to load existing tokens from the resolved config directory
	if configDirErr == nil && resolvedConfigDir != "" {
		if tokens, err := LoadTokensFromDir(resolvedConfigDir); err == nil && tokens != nil {
			client.token = &TokenResponse{
				IDToken:      tokens.IDToken,
				RefreshToken: tokens.RefreshToken,
			}
			client.tokenExpiry = tokens.TokenExpiry
			logger.Info("token initialized from disk", slog.Time("token_expiry", client.tokenExpiry))
		}
	}

	return client
}

func (c *Client) resolveConfigDir() (string, error) {
	if c.configDirErr != nil {
		return "", c.configDirErr
	}
	if c.configDir != "" {
		return c.configDir, nil
	}
	if strings.TrimSpace(c.config.ConfigDir) != "" {
		return filepath.Abs(c.config.ConfigDir)
	}
	defaultDir, err := getConfigPath()
	if err != nil {
		return "", err
	}
	return filepath.Abs(defaultDir)
}

func (c *Client) calculateTokenExpiry(tokenString string) time.Time {
	token, _, err := new(jwt.Parser).ParseUnverified(tokenString, jwt.MapClaims{})
	if err != nil {
		return time.Now().Add(50 * time.Minute)
	}

	if claims, ok := token.Claims.(jwt.MapClaims); ok {
		if exp, ok := claims["exp"].(float64); ok {
			return time.Unix(int64(exp), 0).Add(-c.config.TokenRefreshBuffer)
		}
	}

	return time.Now().Add(50 * time.Minute)
}

func (c *Client) logExpiringSoon(tokenExpiry time.Time) {
	timeUntilExpiry := time.Until(tokenExpiry)
	if timeUntilExpiry > 0 && timeUntilExpiry < 5*time.Minute {
		c.getLogger().Debug("token expiring soon", slog.Duration("time_until_expiry", timeUntilExpiry))
	}
}

func (c *Client) refreshTokenIfNeeded(ctx context.Context) error {
	c.mu.RLock()
	needsRefresh := c.token == nil || time.Now().After(c.tokenExpiry)
	tokenExpiry := c.tokenExpiry
	c.mu.RUnlock()

	if !needsRefresh {
		c.logExpiringSoon(tokenExpiry)
		return nil
	}

	if ctx == nil {
		return fmt.Errorf("creating refresh request: nil context")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("executing refresh request: %w", err)
	}

	c.mu.Lock()
	// Re-check under write lock in case another goroutine finished refreshing.
	if c.token != nil && !time.Now().After(c.tokenExpiry) {
		tokenExpiry = c.tokenExpiry
		c.mu.Unlock()
		c.logExpiringSoon(tokenExpiry)
		return nil
	}

	hasRefreshToken := c.token != nil && c.token.RefreshToken != ""
	if !hasRefreshToken {
		c.mu.Unlock()
		c.getLogger().Debug("token refresh needed", slog.Bool("has_refresh_token", false))
		return &AuthError{Description: "no valid tokens available"}
	}

	call := c.refreshInFlight
	startRefresh := false
	var refreshCtx context.Context
	if call == nil {
		var cancel context.CancelFunc
		refreshCtx, cancel = context.WithCancel(context.WithoutCancel(ctx))
		call = &refreshCall{
			done:    make(chan struct{}),
			cancel:  cancel,
			waiters: 1,
		}
		c.refreshInFlight = call
		startRefresh = true
	} else {
		call.waiters++
	}
	c.mu.Unlock()

	if startRefresh {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					call.panicVal = r
					call.panicked = true
				}
				call.cancel()
				c.mu.Lock()
				if c.refreshInFlight == call {
					c.refreshInFlight = nil
				}
				c.mu.Unlock()
				close(call.done)
			}()
			c.getLogger().Debug("token refresh needed", slog.Bool("has_refresh_token", true))
			call.err = c.refreshToken(refreshCtx)
		}()
	}

	select {
	case <-call.done:
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("executing refresh request: %w", err)
		}
		if call.panicked {
			panic(call.panicVal)
		}
		return call.err
	case <-ctx.Done():
		c.mu.Lock()
		call.waiters--
		lastWaiter := call.waiters == 0
		if lastWaiter {
			if c.refreshInFlight == call {
				c.refreshInFlight = nil
			}
			call.cancel()
		}
		c.mu.Unlock()
		if lastWaiter {
			// Wait for the aborted refresh goroutine to finish unwinding so no
			// background logger or disk writes outlive the last caller.
			<-call.done
		}
		return fmt.Errorf("executing refresh request: %w", ctx.Err())
	}
}

const maxB2CPolicyLength = 140

// validB2CPolicy matches Azure AD B2C user flow (b2c_1_*) and custom policy (b2c_1a_*) IDs.
// Enforcing a strict allowlist prevents path traversal or URL injection from unverified JWT claims.
var validB2CPolicy = regexp.MustCompile(`^b2c_1a?_[a-z0-9_-]+$`)

func extractB2CPolicy(idToken string) string {
	if idToken == "" {
		return ""
	}

	claims := jwt.MapClaims{}
	if _, _, err := new(jwt.Parser).ParseUnverified(idToken, claims); err != nil {
		return ""
	}

	for _, key := range []string{"tfp", "acr"} {
		raw, isStr := claims[key].(string)
		if !isStr {
			continue
		}
		policy := strings.ToLower(raw)
		if len(policy) <= maxB2CPolicyLength && validB2CPolicy.MatchString(policy) {
			return policy
		}
	}

	return ""
}

func tokenEndpointForIDToken(idToken string) string {
	if policy := extractB2CPolicy(idToken); policy != "" {
		return tokenEndpointBase + "/" + policy + "/oauth2/v2.0/token"
	}
	return TokenEndpoint
}

func (c *Client) refreshToken(ctx context.Context) error {
	c.getLogger().Debug("refreshing token")

	c.mu.RLock()
	var refreshToken, idToken string
	startGen := c.tokenGen
	if c.token != nil {
		refreshToken = c.token.RefreshToken
		idToken = c.token.IDToken
	}
	c.mu.RUnlock()

	if refreshToken == "" {
		return &AuthError{Description: "no refresh token available"}
	}

	endpoint := tokenEndpointForIDToken(idToken)

	data := url.Values{}
	data.Set("client_id", ClientID)
	data.Set("grant_type", RefreshGrantType)
	data.Set("client_info", "1")
	data.Set("x-client-SKU", "msal.js.browser")
	data.Set("x-client-VER", "2.32.1")
	data.Set("x-ms-lib-capability", "retry-after, h429")
	data.Set("x-client-current-telemetry", "5|61,0,,,|@azure/msal-react,1.5.1")
	data.Set("x-client-last-telemetry", "5|0|||0,0")
	data.Set("client-request-id", generateUUID())
	data.Set("refresh_token", refreshToken)

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewBufferString(data.Encode()))
	if err != nil {
		c.getLogger().Debug("failed to create refresh request", slog.String("error", err.Error()))
		return fmt.Errorf("creating refresh request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Origin", "https://www.costco.com")
	req.Header.Set("Pragma", "no-cache")
	req.Header.Set("Referer", "https://www.costco.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36")

	c.getLogger().Debug("sending refresh request", slog.String("endpoint", endpoint), slog.String("method", "POST"))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.getLogger().Debug("refresh request failed", slog.String("error", err.Error()))
		return fmt.Errorf("executing refresh request: %w", err)
	}
	defer resp.Body.Close()

	c.getLogger().Debug("refresh response received", slog.Int("status_code", resp.StatusCode))

	if resp.StatusCode != http.StatusOK {
		respBody := readErrorBody(resp.Body)
		c.getLogger().Debug("token refresh failed", slog.Int("status_code", resp.StatusCode), slog.String("body", respBody))
		if isRefreshAuthStatus(resp.StatusCode) {
			return fmt.Errorf("token refresh: %w", newHTTPAuthError(resp.StatusCode, respBody))
		}
		return formatHTTPError("token refresh failed", resp.StatusCode, respBody)
	}

	var tokenResp TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		c.getLogger().Debug("failed to decode refresh response", slog.String("error", err.Error()))
		return fmt.Errorf("decoding refresh response: %w", err)
	}

	tokenExpiry := c.calculateTokenExpiry(tokenResp.IDToken)
	return c.commitRefreshedToken(ctx, startGen, &tokenResp, tokenExpiry)
}

func (c *Client) commitRefreshedToken(ctx context.Context, startGen uint64, tokenResp *TokenResponse, tokenExpiry time.Time) error {
	// Serialize memory+disk updates and fence against abandoned or superseded
	// refreshes without holding c.mu across disk I/O.
	c.saveMu.Lock()
	defer c.saveMu.Unlock()

	c.mu.Lock()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return fmt.Errorf("executing refresh request: %w", err)
	}
	if c.tokenGen != startGen {
		c.mu.Unlock()
		return nil
	}
	c.token = tokenResp
	c.tokenExpiry = tokenExpiry
	c.tokenGen++
	c.mu.Unlock()

	c.getLogger().Info("token refreshed", slog.Time("token_expiry", tokenExpiry))

	// Save refreshed tokens to disk
	storedTokens := &StoredTokens{
		IDToken:               tokenResp.IDToken,
		RefreshToken:          tokenResp.RefreshToken,
		TokenExpiry:           tokenExpiry,
		RefreshTokenExpiresAt: time.Now().Add(time.Duration(tokenResp.RefreshTokenExpiresIn) * time.Second),
	}
	c.getLogger().Debug("saving refreshed tokens to disk")
	targetDir, err := c.resolveConfigDir()
	if err != nil {
		c.getLogger().Warn("failed to save refreshed tokens", slog.String("error", err.Error()))
	} else if err := SaveTokensToDir(targetDir, storedTokens); err != nil {
		c.getLogger().Warn("failed to save refreshed tokens", slog.String("error", err.Error()))
	} else {
		c.getLogger().Info("refreshed tokens saved successfully")
	}

	return nil
}

func (c *Client) executeGraphQL(ctx context.Context, query string, variables map[string]interface{}, result interface{}) error {
	if err := c.refreshTokenIfNeeded(ctx); err != nil {
		return err
	}

	reqBody := GraphQLRequest{
		Query:     query,
		Variables: variables,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		c.getLogger().Debug("failed to marshal graphql request", slog.String("error", err.Error()))
		return fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", GraphQLEndpoint, bytes.NewReader(body))
	if err != nil {
		c.getLogger().Debug("failed to create graphql request", slog.String("error", err.Error()))
		return fmt.Errorf("creating request: %w", err)
	}

	c.mu.RLock()
	if c.token == nil {
		c.mu.RUnlock()
		return &AuthError{Description: "no valid tokens available"}
	}
	token := c.token.IDToken
	c.mu.RUnlock()

	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Connection", "keep-alive")
	req.Header.Set("Content-Type", "application/json-patch+json")
	req.Header.Set("DNT", "1")
	req.Header.Set("Origin", "https://www.costco.com")
	req.Header.Set("Pragma", "no-cache")
	req.Header.Set("Referer", "https://www.costco.com/")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "same-site")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36")
	req.Header.Set(HeaderClientIdentifier, ClientIdentifier)
	req.Header.Set(HeaderAuthorization, "Bearer "+token)
	req.Header.Set(HeaderWCSClientID, WCSClientID)
	req.Header.Set(HeaderCostcoEnv, CostcoEnvironment)
	req.Header.Set(HeaderCostcoService, CostcoService)
	req.Header.Set("sec-ch-ua", `"Chromium";v="139", "Not;A=Brand";v="99"`)
	req.Header.Set("sec-ch-ua-mobile", "?0")
	req.Header.Set("sec-ch-ua-platform", `"macOS"`)

	c.getLogger().Debug("sending graphql request", slog.String("endpoint", GraphQLEndpoint), slog.String("method", "POST"))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.getLogger().Debug("graphql request failed", slog.String("error", err.Error()))
		return fmt.Errorf("executing request: %w", err)
	}
	defer resp.Body.Close()

	c.getLogger().Debug("graphql response received", slog.Int("status_code", resp.StatusCode))

	if resp.StatusCode != http.StatusOK {
		respBody := readErrorBody(resp.Body)
		c.getLogger().Debug("graphql request failed", slog.Int("status_code", resp.StatusCode), slog.String("body", respBody))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("graphql request: %w", newHTTPAuthError(resp.StatusCode, respBody))
		}
		return formatHTTPError("request failed", resp.StatusCode, respBody)
	}

	var graphQLResp GraphQLResponse
	graphQLResp.Data = result

	if err := json.NewDecoder(resp.Body).Decode(&graphQLResp); err != nil {
		c.getLogger().Debug("failed to decode graphql response", slog.String("error", err.Error()))
		return fmt.Errorf("decoding response: %w", err)
	}

	if len(graphQLResp.Errors) > 0 {
		c.getLogger().Warn("graphql errors in response", slog.Int("error_count", len(graphQLResp.Errors)))
		return fmt.Errorf("GraphQL errors: %v", graphQLResp.Errors)
	}

	return nil
}

// GetOnlineOrders retrieves online orders from Costco.com within the specified date range.
// Supports pagination to handle large numbers of orders efficiently.
//
// Parameters:
//   - ctx: Context for cancellation and timeouts
//   - startDate: Start date in YYYY-MM-DD format (e.g., "2025-01-01")
//   - endDate: End date in YYYY-MM-DD format (e.g., "2025-01-31")
//   - pageNumber: Page number to retrieve (1-based, e.g., 1 for first page)
//   - pageSize: Number of orders per page (e.g., 10, 20, 50)
//
// Returns:
//   - OnlineOrdersResponse containing orders, pagination info, and total count
//
// Example:
//
//	orders, err := client.GetOnlineOrders(ctx, "2025-01-01", "2025-01-31", 1, 10)
//	if err != nil {
//	    log.Fatal(err)
//	}
//	fmt.Printf("Found %d orders\n", orders.TotalNumberOfRecords)
//	for _, order := range orders.BCOrders {
//	    fmt.Printf("Order %s: $%.2f\n", order.OrderNumber, order.OrderTotal)
//	}
func (c *Client) GetOnlineOrders(ctx context.Context, startDate, endDate string, pageNumber, pageSize int) (*OnlineOrdersResponse, error) {
	c.getLogger().Info("fetching online orders",
		slog.String("start_date", startDate),
		slog.String("end_date", endDate),
		slog.Int("page_number", pageNumber),
		slog.Int("page_size", pageSize))

	variables := map[string]interface{}{
		"startDate":       startDate,
		"endDate":         endDate,
		"pageNumber":      pageNumber,
		"pageSize":        pageSize,
		"warehouseNumber": c.config.WarehouseNumber,
	}

	c.getLogger().Debug("executing graphql query", slog.String("operation", "getOnlineOrders"))

	var result struct {
		GetOnlineOrders []OnlineOrdersResponse `json:"getOnlineOrders"`
	}

	if err := c.executeGraphQL(ctx, OnlineOrdersQuery, variables, &result); err != nil {
		return nil, err
	}

	if len(result.GetOnlineOrders) == 0 {
		return nil, fmt.Errorf("no order data returned")
	}

	orderCount := len(result.GetOnlineOrders[0].BCOrders)
	c.getLogger().Info("fetched online orders",
		slog.Int("order_count", orderCount),
		slog.String("date_range", startDate+" to "+endDate))

	return &result.GetOnlineOrders[0], nil
}

// GetReceipts retrieves warehouse receipts within the specified date range.
// Can filter by document type to get warehouse purchases, fuel receipts, or both.
//
// Parameters:
//   - ctx: Context for cancellation and timeouts
//   - startDate: Start date in M/DD/YYYY format (e.g., "1/01/2025")
//   - endDate: End date in M/DD/YYYY format (e.g., "1/31/2025")
//   - documentType: Type of receipts to retrieve ("all", "warehouse", "fuel")
//   - documentSubType: Sub-type filter (usually "all")
//
// Returns:
//   - ReceiptsWithCountsResponse containing receipts and counts by type
//
// Note: The date format for receipts differs from online orders (M/DD/YYYY vs YYYY-MM-DD).
//
// Example:
//
//	receipts, err := client.GetReceipts(ctx, "1/01/2025", "1/31/2025", "all", "all")
//	if err != nil {
//	    log.Fatal(err)
//	}
//	fmt.Printf("Found %d warehouse receipts\n", receipts.InWarehouse)
//	for _, receipt := range receipts.Receipts {
//	    fmt.Printf("Receipt from %s: $%.2f\n",
//	        receipt.TransactionDateTime, receipt.Total)
//	}
func (c *Client) GetReceipts(ctx context.Context, startDate, endDate, documentType, documentSubType string) (*ReceiptsWithCountsResponse, error) {
	c.getLogger().Info("fetching receipts",
		slog.String("start_date", startDate),
		slog.String("end_date", endDate),
		slog.String("document_type", documentType))

	variables := map[string]interface{}{
		"startDate":       startDate,
		"endDate":         endDate,
		"documentType":    documentType,
		"documentSubType": documentSubType,
	}

	c.getLogger().Debug("executing graphql query", slog.String("operation", "receiptsWithCounts"))

	var result struct {
		ReceiptsWithCounts ReceiptsWithCountsResponse `json:"receiptsWithCounts"`
	}

	if err := c.executeGraphQL(ctx, ReceiptsQuery, variables, &result); err != nil {
		return nil, err
	}

	receiptCount := len(result.ReceiptsWithCounts.Receipts)
	c.getLogger().Info("fetched receipts",
		slog.Int("receipt_count", receiptCount),
		slog.String("document_type", documentType))

	return &result.ReceiptsWithCounts, nil
}

func generateUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// Fallback to timestamp-based UUID if random fails
		return fmt.Sprintf("%d-%d-%d-%d-%d",
			time.Now().Unix(),
			time.Now().UnixNano()%1000000,
			time.Now().UnixNano()%100000,
			time.Now().UnixNano()%10000,
			time.Now().UnixNano()%1000)
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// GetReceiptDetail retrieves complete details for a specific receipt, including all line items.
// This provides full transaction data including item descriptions, prices, taxes, and payment info.
//
// Parameters:
//   - ctx: Context for cancellation and timeouts
//   - barcode: Receipt barcode/transaction ID (e.g., "21134300501862509051323")
//   - documentType: Type of receipt ("warehouse" or "fuel")
//
// Returns:
//   - Receipt containing full transaction details and all line items
//
// Example:
//
//	receipt, err := client.GetReceiptDetail(ctx, "21134300501862509051323", "warehouse")
//	if err != nil {
//	    log.Fatal(err)
//	}
//	fmt.Printf("Receipt total: $%.2f with %d items\n",
//	    receipt.Total, len(receipt.ItemArray))
//	for _, item := range receipt.ItemArray {
//	    fmt.Printf("  %s: $%.2f\n", item.ItemDescription01, item.Amount)
//	}
func (c *Client) GetReceiptDetail(ctx context.Context, barcode, documentType string) (*Receipt, error) {
	c.getLogger().Info("fetching receipt detail",
		slog.String("barcode", barcode),
		slog.String("document_type", documentType))

	variables := map[string]interface{}{
		"barcode":      barcode,
		"documentType": documentType,
	}

	c.getLogger().Debug("executing graphql query", slog.String("operation", "getReceiptDetail"))

	var result struct {
		ReceiptsWithCounts struct {
			Receipts []Receipt `json:"receipts"`
		} `json:"receiptsWithCounts"`
	}

	if err := c.executeGraphQL(ctx, ReceiptDetailQuery, variables, &result); err != nil {
		return nil, err
	}

	if len(result.ReceiptsWithCounts.Receipts) == 0 {
		return nil, fmt.Errorf("no receipt found for barcode %s", barcode)
	}

	receipt := &result.ReceiptsWithCounts.Receipts[0]
	c.getLogger().Info("fetched receipt detail",
		slog.String("barcode", barcode),
		slog.String("document_type", documentType),
		slog.Int("item_count", len(receipt.ItemArray)),
		slog.Float64("total", receipt.Total))

	return receipt, nil
}
