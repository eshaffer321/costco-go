package costco

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClient(t *testing.T) {
	config := Config{
		WarehouseNumber: "847",
	}

	client := NewClient(config)

	assert.NotNil(t, client)
	assert.Equal(t, config.WarehouseNumber, client.config.WarehouseNumber)
	assert.Equal(t, 5*time.Minute, client.config.TokenRefreshBuffer)
}

func TestRefreshToken(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := r.ParseForm()
		require.NoError(t, err)

		if r.Form.Get("grant_type") == "refresh_token" {
			assert.Equal(t, "old-refresh-token", r.Form.Get("refresh_token"))

			resp := TokenResponse{
				IDToken:               generateTestJWT(time.Now().Add(2 * time.Hour).Unix()),
				TokenType:             "Bearer",
				RefreshToken:          "new-refresh-token",
				RefreshTokenExpiresIn: 7776000,
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
		}
	}))
	defer server.Close()

	client := &Client{
		httpClient: &http.Client{
			Transport: &testTransport{
				baseURL: server.URL,
			},
		},
		config: Config{
			WarehouseNumber:    "847",
			TokenRefreshBuffer: 5 * time.Minute,
		},
		token: &TokenResponse{
			IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
			RefreshToken: "old-refresh-token",
		},
		tokenExpiry: time.Now().Add(-1 * time.Hour),
	}

	err := client.refreshToken(context.Background())
	require.NoError(t, err)

	assert.NotNil(t, client.token)
	assert.Equal(t, "new-refresh-token", client.token.RefreshToken)
	assert.True(t, client.tokenExpiry.After(time.Now()))
}

func TestGetOnlineOrders(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/v2.0/token" {
			resp := TokenResponse{
				IDToken:               generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
				TokenType:             "Bearer",
				RefreshToken:          "test-refresh-token",
				RefreshTokenExpiresIn: 7776000,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.URL.Path == "/graphql" {
			assert.Equal(t, "POST", r.Method)
			assert.Equal(t, HeaderContentTypeJSON, r.Header.Get("Content-Type"))
			assert.Contains(t, r.Header.Get("costco-x-authorization"), "Bearer ")

			var req GraphQLRequest
			err := json.NewDecoder(r.Body).Decode(&req)
			require.NoError(t, err)

			assert.Contains(t, req.Query, "getOnlineOrders")
			assert.Equal(t, "2025-01-01", req.Variables["startDate"])
			assert.Equal(t, "2025-01-31", req.Variables["endDate"])

			resp := map[string]interface{}{
				"data": map[string]interface{}{
					"getOnlineOrders": []map[string]interface{}{
						{
							"pageNumber":           1,
							"pageSize":             10,
							"totalNumberOfRecords": 1,
							"bcOrders": []map[string]interface{}{
								{
									"orderHeaderId":      "12345",
									"orderPlacedDate":    "2025-01-15",
									"orderNumber":        "ORD-001",
									"orderTotal":         99.99,
									"warehouseNumber":    "847",
									"status":             "Delivered",
									"emailAddress":       "test@example.com",
									"orderCancelAllowed": false,
									"orderPaymentFailed": false,
									"orderReturnAllowed": true,
									"orderLineItems":     []interface{}{},
								},
							},
						},
					},
				},
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
		}
	}))
	defer server.Close()

	client := &Client{
		httpClient: &http.Client{
			Transport: &testTransport{
				baseURL: server.URL,
			},
		},
		config: Config{
			WarehouseNumber:    "847",
			TokenRefreshBuffer: 5 * time.Minute,
		},
		token: &TokenResponse{
			IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
			RefreshToken: "test-refresh-token",
		},
		tokenExpiry: time.Now().Add(1 * time.Hour),
	}

	orders, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
	require.NoError(t, err)

	assert.NotNil(t, orders)
	assert.Equal(t, 1, orders.PageNumber)
	assert.Equal(t, 10, orders.PageSize)
	assert.Equal(t, 1, orders.TotalNumberOfRecords)
	assert.Len(t, orders.BCOrders, 1)
	assert.Equal(t, "12345", orders.BCOrders[0].OrderHeaderID)
	assert.Equal(t, "ORD-001", orders.BCOrders[0].OrderNumber)
	assert.Equal(t, 99.99, orders.BCOrders[0].OrderTotal)
}

func TestGetReceiptDetail(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/v2.0/token" {
			resp := TokenResponse{
				IDToken:               generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
				TokenType:             "Bearer",
				RefreshToken:          "test-refresh-token",
				RefreshTokenExpiresIn: 7776000,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.URL.Path == "/graphql" {
			var req GraphQLRequest
			err := json.NewDecoder(r.Body).Decode(&req)
			require.NoError(t, err)

			assert.Contains(t, req.Query, "receiptsWithCounts")
			assert.Equal(t, "21134300501862509051323", req.Variables["barcode"])

			resp := map[string]interface{}{
				"data": map[string]interface{}{
					"receiptsWithCounts": map[string]interface{}{
						"receipts": []map[string]interface{}{
							{
								"warehouseName":       "MERIDIAN",
								"receiptType":         "In-Warehouse",
								"documentType":        "WarehouseReceiptDetail",
								"transactionDateTime": "2025-09-05T13:23:00",
								"transactionBarcode":  "21134300501862509051323",
								"total":               269.13,
								"totalItemCount":      20,
								"subTotal":            253.9,
								"taxes":               15.23,
								"membershipNumber":    "111869503713",
								"itemArray": []map[string]interface{}{
									{
										"itemNumber":          "1529345",
										"itemDescription01":   "ALM TORTILLA",
										"itemDescription02":   "20CT T8H5 P720 SL45",
										"unit":                1,
										"amount":              11.89,
										"itemUnitPriceAmount": 11.89,
									},
								},
								"tenderArray": []map[string]interface{}{
									{
										"tenderTypeCode":       "064",
										"tenderDescription":    "COSTCO VISA",
										"amountTender":         269.13,
										"displayAccountNumber": "9920",
									},
								},
							},
						},
					},
				},
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
		}
	}))
	defer server.Close()

	client := &Client{
		httpClient: &http.Client{
			Transport: &testTransport{
				baseURL: server.URL,
			},
		},
		config: Config{
			WarehouseNumber:    "847",
			TokenRefreshBuffer: 5 * time.Minute,
		},
		token: &TokenResponse{
			IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
			RefreshToken: "test-refresh-token",
		},
		tokenExpiry: time.Now().Add(1 * time.Hour),
	}

	receipt, err := client.GetReceiptDetail(context.Background(), "21134300501862509051323", "warehouse")
	require.NoError(t, err)

	assert.NotNil(t, receipt)
	assert.Equal(t, "MERIDIAN", receipt.WarehouseName)
	assert.Equal(t, "21134300501862509051323", receipt.TransactionBarcode)
	assert.Equal(t, 269.13, receipt.Total)
	assert.Equal(t, 20, receipt.TotalItemCount)
	assert.Len(t, receipt.ItemArray, 1)
	assert.Equal(t, "1529345", receipt.ItemArray[0].ItemNumber)
}

func generateTestJWT(exp int64) string {
	// Create a base64-encoded JWT with the correct exp value
	// This is a simplified JWT for testing - not cryptographically valid
	payload := fmt.Sprintf(`{"exp":%d,"iat":1757379753,"email":"test@example.com"}`, exp)
	// In a real JWT these would be base64url encoded, but for testing we can use a simplified version
	return "eyJhbGciOiJSUzI1NiIsImtpZCI6InRlc3QiLCJ0eXAiOiJKV1QifQ." +
		base64Encode(payload) +
		".signature"
}

func base64Encode(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

// testTransport is a custom RoundTripper that redirects requests to our test server
type testTransport struct {
	baseURL string
}

func (t *testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Replace the host with our test server
	testURL := t.baseURL
	switch {
	case strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token"):
		testURL += "/oauth2/v2.0/token"
	case req.URL.Path == "/ebusiness/order/v1/orders/graphql":
		testURL += "/graphql"
	default:
		testURL += req.URL.Path
	}

	newReq, err := http.NewRequestWithContext(req.Context(), req.Method, testURL, req.Body)
	if err != nil {
		return nil, err
	}

	newReq.Header = req.Header
	return http.DefaultTransport.RoundTrip(newReq)
}

func TestClientWithLogger(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	// Create a buffer to capture log output
	var buf bytes.Buffer
	handler := slog.NewTextHandler(&buf, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	})
	logger := slog.New(handler)

	// Create server that returns auth token
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/v2.0/token" {
			resp := TokenResponse{
				IDToken:               generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
				TokenType:             "Bearer",
				RefreshToken:          "test-refresh-token",
				RefreshTokenExpiresIn: 7776000,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.URL.Path == "/graphql" {
			resp := map[string]interface{}{
				"data": map[string]interface{}{
					"getOnlineOrders": []map[string]interface{}{
						{
							"pageNumber":           1,
							"pageSize":             10,
							"totalNumberOfRecords": 0,
							"bcOrders":             []interface{}{},
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
		}
	}))
	defer server.Close()

	// Create client with custom logger
	config := Config{
		WarehouseNumber:    "847",
		TokenRefreshBuffer: 5 * time.Minute,
		Logger:             logger,
	}

	client := NewClient(config)
	client.httpClient = &http.Client{
		Transport: &testTransport{
			baseURL: server.URL,
		},
	}

	// Perform an operation that should log
	_, _ = client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)

	// Verify logs were captured (logger scoping is now caller's responsibility)
	output := buf.String()
	assert.NotEmpty(t, output, "Expected log output to be captured")
	assert.Contains(t, output, "fetching online orders", "Expected 'fetching online orders' log message")
}

func TestClientWithoutLogger(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" {
			http.NotFound(w, r)
			return
		}
		resp := map[string]interface{}{
			"data": map[string]interface{}{
				"getOnlineOrders": []map[string]interface{}{
					{
						"pageNumber":           1,
						"pageSize":             10,
						"totalNumberOfRecords": 0,
						"bcOrders":             []interface{}{},
					},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	captureDefaultSlog := func(fn func()) string {
		var buf bytes.Buffer
		prev := slog.Default()
		prevLogWriter := log.Writer()
		prevLogFlags := log.Flags()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{
			Level: slog.LevelDebug,
		})))
		func() {
			defer func() {
				slog.SetDefault(prev)
				log.SetOutput(prevLogWriter)
				log.SetFlags(prevLogFlags)
			}()
			fn()
		}()
		return buf.String()
	}

	t.Run("NewClient with nil logger", func(t *testing.T) {
		output := captureDefaultSlog(func() {
			client := NewClient(Config{
				WarehouseNumber:    "847",
				TokenRefreshBuffer: 5 * time.Minute,
				Logger:             nil,
			})
			client.httpClient = &http.Client{
				Transport: &testTransport{
					baseURL: server.URL,
				},
			}
			client.token = &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
				RefreshToken: "test-refresh-token",
			}
			client.tokenExpiry = time.Now().Add(1 * time.Hour)

			orders, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
			require.NoError(t, err, "Operation should succeed with nil logger")
			require.NotNil(t, orders)
		})

		assert.Empty(t, output, "No log output should be sent to slog.Default() when Config.Logger is nil")
	})

	t.Run("zero-value client uses getLogger fallback silently", func(t *testing.T) {
		output := captureDefaultSlog(func() {
			client := &Client{
				httpClient: &http.Client{
					Transport: &testTransport{
						baseURL: server.URL,
					},
				},
				config: Config{
					WarehouseNumber:    "847",
					TokenRefreshBuffer: 5 * time.Minute,
				},
				token: &TokenResponse{
					IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
					RefreshToken: "test-refresh-token",
				},
				tokenExpiry: time.Now().Add(1 * time.Hour),
				logger:      nil,
			}

			orders, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
			require.NoError(t, err, "Operation should succeed with nil Client.logger")
			require.NotNil(t, orders)
		})

		assert.Empty(t, output, "No log output should be sent to slog.Default() when Client.logger is nil")
	})
}

func TestClientLoggerWithJSON(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	// Create a buffer to capture JSON log output
	var buf bytes.Buffer
	handler := slog.NewJSONHandler(&buf, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})
	logger := slog.New(handler)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/v2.0/token" {
			resp := TokenResponse{
				IDToken:               generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
				TokenType:             "Bearer",
				RefreshToken:          "test-refresh-token",
				RefreshTokenExpiresIn: 7776000,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.URL.Path == "/graphql" {
			resp := map[string]interface{}{
				"data": map[string]interface{}{
					"getOnlineOrders": []map[string]interface{}{
						{
							"pageNumber":           1,
							"pageSize":             10,
							"totalNumberOfRecords": 0,
							"bcOrders":             []interface{}{},
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
		}
	}))
	defer server.Close()

	config := Config{
		WarehouseNumber:    "847",
		TokenRefreshBuffer: 5 * time.Minute,
		Logger:             logger,
	}

	client := NewClient(config)
	client.httpClient = &http.Client{
		Transport: &testTransport{
			baseURL: server.URL,
		},
	}

	_, _ = client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)

	output := buf.String()
	assert.NotEmpty(t, output, "Expected JSON log output")

	// Parse each line as JSON to verify it's valid JSON (logger scoping is now caller's responsibility)
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		var logEntry map[string]interface{}
		err := json.Unmarshal([]byte(line), &logEntry)
		assert.NoError(t, err, "Each log line should be valid JSON")
		// Verify standard log fields exist
		assert.Contains(t, logEntry, "msg", "Log entry should contain 'msg' field")
		assert.Contains(t, logEntry, "level", "Log entry should contain 'level' field")
	}
}

func TestRefreshTokenIfNeeded_LogsExpiringSoonAtDebugNotWarn(t *testing.T) {
	var warnBuf bytes.Buffer
	warnLogger := slog.New(slog.NewJSONHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	client := &Client{
		config: Config{
			WarehouseNumber:    "847",
			TokenRefreshBuffer: 5 * time.Minute,
		},
		logger: warnLogger,
		token: &TokenResponse{
			IDToken:      generateTestJWT(time.Now().Add(2 * time.Minute).Unix()),
			RefreshToken: "test-refresh-token",
		},
		tokenExpiry: time.Now().Add(2 * time.Minute),
	}

	require.NoError(t, client.refreshTokenIfNeeded(context.Background()))
	assert.Empty(t, warnBuf.String(), "routine pre-expiry check must not emit WARN logs")

	var debugBuf bytes.Buffer
	client.logger = slog.New(slog.NewJSONHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	require.NoError(t, client.refreshTokenIfNeeded(context.Background()))
	assert.Contains(t, debugBuf.String(), "token expiring soon")
}

func generateTestJWTWithClaims(t *testing.T, claims map[string]interface{}) string {
	t.Helper()
	payloadBytes, err := json.Marshal(claims)
	require.NoError(t, err)
	return "eyJhbGciOiJSUzI1NiIsImtpZCI6InRlc3QiLCJ0eXAiOiJKV1QifQ." +
		base64Encode(string(payloadBytes)) +
		".signature"
}

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestTokenEndpointConstant(t *testing.T) {
	assert.Equal(t,
		"https://signin.costco.com/e0714dd4-784d-46d6-a278-3e29553483eb/b2c_1a_sso_wcs_signup_signin_221/oauth2/v2.0/token",
		TokenEndpoint,
	)
}

func TestTokenEndpointForIDToken(t *testing.T) {
	const (
		baseURL  = "https://signin.costco.com/e0714dd4-784d-46d6-a278-3e29553483eb"
		suffix   = "/oauth2/v2.0/token"
		expClaim = int64(1800000000)
	)

	maxLenPolicy := "B2C_1A_" + strings.Repeat("a", 133)  // 140 chars total
	tooLongPolicy := "B2C_1A_" + strings.Repeat("a", 134) // 141 chars total

	tests := []struct {
		name     string
		idToken  string
		expected string
	}{
		{
			name: "acr claim with current 221 policy normalized to lowercase",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_SSO_WCS_signup_signin_221",
			}),
			expected: baseURL + "/b2c_1a_sso_wcs_signup_signin_221" + suffix,
		},
		{
			name: "acr claim preserves existing 209 policy for previously imported tokens",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_SSO_WCS_signup_signin_209",
			}),
			expected: baseURL + "/b2c_1a_sso_wcs_signup_signin_209" + suffix,
		},
		{
			name: "acr claim follows future policy bump",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_SSO_WCS_signup_signin_250",
			}),
			expected: baseURL + "/b2c_1a_sso_wcs_signup_signin_250" + suffix,
		},
		{
			name: "built-in B2C_1 user flow with hyphen",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1_SSO-WCS_signin_221",
			}),
			expected: baseURL + "/b2c_1_sso-wcs_signin_221" + suffix,
		},
		{
			name: "tfp claim used when acr is absent",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"tfp": "B2C_1A_SSO_WCS_signup_signin_230",
			}),
			expected: baseURL + "/b2c_1a_sso_wcs_signup_signin_230" + suffix,
		},
		{
			name: "tfp takes precedence over acr when both are present",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"tfp": "B2C_1A_SSO_WCS_signup_signin_221",
				"acr": "B2C_1A_SSO_WCS_signup_signin_209",
			}),
			expected: baseURL + "/b2c_1a_sso_wcs_signup_signin_221" + suffix,
		},
		{
			name: "falls back to acr when tfp is empty or invalid",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"tfp": "",
				"acr": "B2C_1A_SSO_WCS_signup_signin_221",
			}),
			expected: baseURL + "/b2c_1a_sso_wcs_signup_signin_221" + suffix,
		},
		{
			name: "accepts policy at exact 140-character Azure B2C limit",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": maxLenPolicy,
			}),
			expected: baseURL + "/" + strings.ToLower(maxLenPolicy) + suffix,
		},
		{
			name: "rejects policy exceeding 140-character limit",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": tooLongPolicy,
			}),
			expected: TokenEndpoint,
		},
		{
			name: "ignores non-B2C generic OIDC acr value",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "1",
			}),
			expected: TokenEndpoint,
		},
		{
			name: "ignores non-string acr and tfp claims",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"tfp": 221,
				"acr": []string{"B2C_1A_SSO_WCS_signup_signin_221"},
			}),
			expected: TokenEndpoint,
		},
		{
			name: "falls back when neither tfp nor acr is present",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
			}),
			expected: TokenEndpoint,
		},
		{
			name:     "falls back on empty id_token",
			idToken:  "",
			expected: TokenEndpoint,
		},
		{
			name:     "falls back on malformed id_token",
			idToken:  "not-a-valid-jwt",
			expected: TokenEndpoint,
		},
		{
			name: "rejects path traversal in acr",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_evil/../../other",
			}),
			expected: TokenEndpoint,
		},
		{
			name: "rejects query string injection in acr",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_evil?foo=bar",
			}),
			expected: TokenEndpoint,
		},
		{
			name: "rejects fragment injection in acr",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_evil#frag",
			}),
			expected: TokenEndpoint,
		},
		{
			name: "rejects percent-encoded characters in acr",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_evil%2fbar",
			}),
			expected: TokenEndpoint,
		},
		{
			name: "rejects whitespace in acr",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_evil policy",
			}),
			expected: TokenEndpoint,
		},
		{
			name: "rejects bare prefix with no policy suffix",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": expClaim,
				"acr": "B2C_1A_",
			}),
			expected: TokenEndpoint,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, tokenEndpointForIDToken(tc.idToken))
		})
	}
}

func TestRefreshToken_UsesPolicyFromIDToken(t *testing.T) {
	const baseURL = "https://signin.costco.com/e0714dd4-784d-46d6-a278-3e29553483eb"

	tests := []struct {
		name            string
		idToken         string
		expectedURL     string
		responseIDToken string
	}{
		{
			name: "refreshes _221 token against _221 endpoint",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": time.Now().Add(-1 * time.Hour).Unix(),
				"acr": "B2C_1A_SSO_WCS_signup_signin_221",
			}),
			expectedURL: baseURL + "/b2c_1a_sso_wcs_signup_signin_221/oauth2/v2.0/token",
			responseIDToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": time.Now().Add(2 * time.Hour).Unix(),
				"acr": "B2C_1A_SSO_WCS_signup_signin_221",
			}),
		},
		{
			name: "refreshes existing _209 token against _209 endpoint",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": time.Now().Add(-1 * time.Hour).Unix(),
				"acr": "B2C_1A_SSO_WCS_signup_signin_209",
			}),
			expectedURL: baseURL + "/b2c_1a_sso_wcs_signup_signin_209/oauth2/v2.0/token",
			responseIDToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": time.Now().Add(2 * time.Hour).Unix(),
				"acr": "B2C_1A_SSO_WCS_signup_signin_209",
			}),
		},
		{
			name: "refreshes future _235 token via tfp claim",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": time.Now().Add(-1 * time.Hour).Unix(),
				"tfp": "B2C_1A_SSO_WCS_signup_signin_235",
			}),
			expectedURL: baseURL + "/b2c_1a_sso_wcs_signup_signin_235/oauth2/v2.0/token",
			responseIDToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": time.Now().Add(2 * time.Hour).Unix(),
				"tfp": "B2C_1A_SSO_WCS_signup_signin_235",
			}),
		},
		{
			name:            "falls back to default TokenEndpoint when id_token lacks policy claim",
			idToken:         generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
			expectedURL:     TokenEndpoint,
			responseIDToken: generateTestJWT(time.Now().Add(2 * time.Hour).Unix()),
		},
		{
			name: "falls back to default TokenEndpoint when acr contains injection attempt",
			idToken: generateTestJWTWithClaims(t, map[string]interface{}{
				"exp": time.Now().Add(-1 * time.Hour).Unix(),
				"acr": "B2C_1A_evil/../../steal",
			}),
			expectedURL:     TokenEndpoint,
			responseIDToken: generateTestJWT(time.Now().Add(2 * time.Hour).Unix()),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cleanup := SetupTestConfig(t)
			defer cleanup()

			var capturedURL string
			var debugBuf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

			client := &Client{
				httpClient: &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						capturedURL = req.URL.String()
						require.Equal(t, http.MethodPost, req.Method)
						require.NoError(t, req.ParseForm())
						assert.Equal(t, RefreshGrantType, req.Form.Get("grant_type"))
						assert.Equal(t, "old-refresh-token", req.Form.Get("refresh_token"))

						respBytes, err := json.Marshal(TokenResponse{
							IDToken:               tc.responseIDToken,
							TokenType:             "Bearer",
							RefreshToken:          "new-refresh-token",
							RefreshTokenExpiresIn: 7776000,
						})
						require.NoError(t, err)

						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(bytes.NewReader(respBytes)),
						}, nil
					}),
				},
				config: Config{
					WarehouseNumber:    "847",
					TokenRefreshBuffer: 5 * time.Minute,
				},
				logger: logger,
				token: &TokenResponse{
					IDToken:      tc.idToken,
					RefreshToken: "old-refresh-token",
				},
				tokenExpiry: time.Now().Add(-1 * time.Hour),
			}

			err := client.refreshToken(context.Background())
			require.NoError(t, err)

			assert.Equal(t, tc.expectedURL, capturedURL)
			assert.Equal(t, "new-refresh-token", client.token.RefreshToken)
			assert.Equal(t, tc.responseIDToken, client.token.IDToken)
			assert.Contains(t, debugBuf.String(), tc.expectedURL, "debug log should record the resolved refresh endpoint")
		})
	}
}

func TestRefreshToken_NoRefreshTokenReturnsError(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	called := false
	client := &Client{
		httpClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				called = true
				return nil, fmt.Errorf("unexpected HTTP call")
			}),
		},
	}

	err := client.refreshToken(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no refresh token available")
	assert.False(t, called, "should not make HTTP request when refresh token is missing")
}

func newTestClientWithRoundTrip(rt roundTripFunc) *Client {
	return &Client{
		httpClient: &http.Client{Transport: rt},
		config: Config{
			WarehouseNumber:    "847",
			TokenRefreshBuffer: 5 * time.Minute,
		},
		token: &TokenResponse{
			IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
			RefreshToken: "test-refresh-token",
		},
		tokenExpiry: time.Now().Add(1 * time.Hour),
	}
}

func TestGetReceipts_ObjectResponse(t *testing.T) {
	var requestCount atomic.Int32
	client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
		requestCount.Add(1)
		assert.Equal(t, http.MethodPost, req.Method)
		assert.Equal(t, GraphQLEndpoint, req.URL.String())
		assert.Equal(t, HeaderContentTypeJSON, req.Header.Get(HeaderContentType))
		assert.Contains(t, req.Header.Get(HeaderAuthorization), "Bearer ")

		var gqlReq GraphQLRequest
		require.NoError(t, json.NewDecoder(req.Body).Decode(&gqlReq))
		assert.Contains(t, gqlReq.Query, "receiptsWithCounts")
		assert.Equal(t, "1/01/2025", gqlReq.Variables["startDate"])
		assert.Equal(t, "1/31/2025", gqlReq.Variables["endDate"])
		assert.Equal(t, "all", gqlReq.Variables["documentType"])
		assert.Equal(t, "all", gqlReq.Variables["documentSubType"])

		body := `{
			"data": {
				"receiptsWithCounts": {
					"inWarehouse": 5,
					"gasStation": 3,
					"carWash": 1,
					"gasAndCarWash": 4,
					"receipts": [
						{
							"warehouseName": "MERIDIAN",
							"receiptType": "In-Warehouse",
							"documentType": "WarehouseReceipt",
							"transactionDateTime": "2025-01-15T12:30:00",
							"transactionBarcode": "123456789",
							"total": 123.45,
							"totalItemCount": 7
						}
					]
				}
			}
		}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	require.NoError(t, err)
	require.NotNil(t, receipts)
	assert.Equal(t, int32(1), requestCount.Load(), "GetReceipts must send exactly one request")
	assert.Equal(t, 5, receipts.InWarehouse)
	assert.Equal(t, 3, receipts.GasStation)
	assert.Equal(t, 1, receipts.CarWash)
	assert.Equal(t, 4, receipts.GasAndCarWash)
	require.Len(t, receipts.Receipts, 1)
	assert.Equal(t, "MERIDIAN", receipts.Receipts[0].WarehouseName)
	assert.Equal(t, "123456789", receipts.Receipts[0].TransactionBarcode)
	assert.Equal(t, 123.45, receipts.Receipts[0].Total)
}

func TestGetReceipts_HTTP500SendsSingleRequest(t *testing.T) {
	var requestCount atomic.Int32
	client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
		requestCount.Add(1)
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("internal server error")),
		}, nil
	})

	receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	require.Error(t, err)
	assert.Nil(t, receipts)
	assert.Contains(t, err.Error(), "500")
	assert.Equal(t, int32(1), requestCount.Load(), "HTTP 500 must not trigger a second GraphQL request")
}

func TestGetReceipts_ContextCancellationPreservesErrorChain(t *testing.T) {
	t.Run("context.Canceled directly", func(t *testing.T) {
		var requestCount atomic.Int32
		client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
			requestCount.Add(1)
			return nil, req.Context().Err()
		})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		receipts, err := client.GetReceipts(ctx, "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.Nil(t, receipts)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, int32(1), requestCount.Load(), "canceled context must not retry the request")
	})

	t.Run("context.DeadlineExceeded directly", func(t *testing.T) {
		var requestCount atomic.Int32
		client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
			requestCount.Add(1)
			return nil, req.Context().Err()
		})

		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-1*time.Second))
		defer cancel()

		receipts, err := client.GetReceipts(ctx, "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.Nil(t, receipts)
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, int32(1), requestCount.Load(), "timed-out context must not retry the request")
	})

	t.Run("context.Canceled propagates through GetAllTransactionItems", func(t *testing.T) {
		var requestCount atomic.Int32
		client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
			requestCount.Add(1)
			return nil, req.Context().Err()
		})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		txs, err := client.GetAllTransactionItems(ctx, "2025-01-01", "2025-01-31")
		require.Error(t, err)
		assert.Nil(t, txs)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, int32(1), requestCount.Load())
	})
}

func TestGetReceipts_ErrorPathsSendSingleRequestAndPreserveChain(t *testing.T) {
	t.Run("malformed non-JSON body", func(t *testing.T) {
		var requestCount atomic.Int32
		client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
			requestCount.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html"}},
				Body:       io.NopCloser(strings.NewReader("<html>502 Bad Gateway</html>")),
			}, nil
		})

		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.Nil(t, receipts)
		assert.Equal(t, int32(1), requestCount.Load())
		var syntaxErr *json.SyntaxError
		assert.ErrorAs(t, err, &syntaxErr)
	})

	t.Run("unexpected array response returns UnmarshalTypeError without retry", func(t *testing.T) {
		var requestCount atomic.Int32
		client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
			requestCount.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":{"receiptsWithCounts":[{"inWarehouse":1}]}}`)),
			}, nil
		})

		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.Nil(t, receipts)
		assert.Equal(t, int32(1), requestCount.Load())
		var typeErr *json.UnmarshalTypeError
		assert.ErrorAs(t, err, &typeErr)
	})

	t.Run("GraphQL errors array", func(t *testing.T) {
		var requestCount atomic.Int32
		client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
			requestCount.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":null,"errors":[{"message":"unauthorized"}]}`)),
			}, nil
		})

		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.Nil(t, receipts)
		assert.Contains(t, err.Error(), "unauthorized")
		assert.Equal(t, int32(1), requestCount.Load())
	})

	t.Run("transport error preserves url.Error and underlying sentinel", func(t *testing.T) {
		var requestCount atomic.Int32
		sentinelErr := errors.New("connection reset by peer")
		client := newTestClientWithRoundTrip(func(req *http.Request) (*http.Response, error) {
			requestCount.Add(1)
			return nil, sentinelErr
		})

		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.Nil(t, receipts)
		assert.Equal(t, int32(1), requestCount.Load())
		assert.ErrorIs(t, err, sentinelErr)
		var urlErr *url.Error
		assert.ErrorAs(t, err, &urlErr)
	})

	t.Run("failed token refresh attempts refresh once and does not call GraphQL", func(t *testing.T) {
		var refreshCount, graphqlCount atomic.Int32
		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
						refreshCount.Add(1)
						return &http.Response{
							StatusCode: http.StatusUnauthorized,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`)),
						}, nil
					}
					graphqlCount.Add(1)
					return nil, errors.New("unexpected GraphQL call")
				}),
			},
			config: Config{
				WarehouseNumber:    "847",
				TokenRefreshBuffer: 5 * time.Minute,
			},
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "expired-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.Nil(t, receipts)
		assert.ErrorIs(t, err, ErrAuth)
		assert.Contains(t, err.Error(), "token refresh")
		assert.Equal(t, int32(1), refreshCount.Load(), "token refresh must be attempted only once")
		assert.Equal(t, int32(0), graphqlCount.Load())
	})

	t.Run("missing token makes zero HTTP requests", func(t *testing.T) {
		var httpCount atomic.Int32
		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					httpCount.Add(1)
					return nil, errors.New("unexpected HTTP call")
				}),
			},
		}

		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.Nil(t, receipts)
		assert.Contains(t, err.Error(), "no valid tokens available")
		assert.Equal(t, int32(0), httpCount.Load())
	})
}

func TestAuthErrors_MissingTokensAndRefreshToken(t *testing.T) {
	t.Run("missing tokens across public API methods", func(t *testing.T) {
		methods := []struct {
			name string
			call func(c *Client) error
		}{
			{
				name: "GetOnlineOrders",
				call: func(c *Client) error {
					_, err := c.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
					return err
				},
			},
			{
				name: "GetReceiptDetail",
				call: func(c *Client) error {
					_, err := c.GetReceiptDetail(context.Background(), "123456", "warehouse")
					return err
				},
			},
			{
				name: "GetReceipts",
				call: func(c *Client) error {
					_, err := c.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
					return err
				},
			},
		}

		for _, tc := range methods {
			t.Run(tc.name, func(t *testing.T) {
				var warnBuf bytes.Buffer
				client := &Client{
					httpClient: &http.Client{
						Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
							return nil, fmt.Errorf("unexpected HTTP call")
						}),
					},
					logger: slog.New(slog.NewJSONHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn})),
				}

				err := tc.call(client)
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrAuth), "expected ErrAuth, got %v", err)

				var authErr *AuthError
				require.True(t, errors.As(err, &authErr))
				assert.Equal(t, 0, authErr.StatusCode)
				assert.Equal(t, "", authErr.Code)
				assert.Equal(t, "no valid tokens available", authErr.Description)
				assertCleanErrorMessage(t, err.Error())
				assert.Empty(t, warnBuf.String())
			})
		}
	})

	t.Run("direct refreshToken with missing refresh token", func(t *testing.T) {
		client := &Client{
			token: &TokenResponse{IDToken: "only-id-token"},
		}
		err := client.refreshToken(context.Background())
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrAuth))

		var authErr *AuthError
		require.True(t, errors.As(err, &authErr))
		assert.Equal(t, 0, authErr.StatusCode)
		assert.Equal(t, "no refresh token available", authErr.Description)
		assertCleanErrorMessage(t, err.Error())
	})
}

func TestRefreshToken_StatusClassificationAndLogging(t *testing.T) {
	const b2cInvalidGrant = `{"error":"invalid_grant","error_description":"AADB2C90090: The specified token is not valid.\r\nCorrelation ID: 12345678-1234-1234-1234-1234567890ab\r\nTimestamp: 2026-12-13 06:00:00Z\r\n"}`

	tests := []struct {
		name            string
		statusCode      int
		body            string
		wantAuthErr     bool
		wantCode        string
		wantDescription string
	}{
		{
			name:            "400 Azure B2C invalid_grant is ErrAuth with parsed fields",
			statusCode:      http.StatusBadRequest,
			body:            b2cInvalidGrant,
			wantAuthErr:     true,
			wantCode:        "invalid_grant",
			wantDescription: "AADB2C90090: The specified token is not valid.",
		},
		{
			name:            "401 non-JSON plain text is ErrAuth",
			statusCode:      http.StatusUnauthorized,
			body:            "Unauthorized client\nmore detail",
			wantAuthErr:     true,
			wantCode:        "",
			wantDescription: "Unauthorized client",
		},
		{
			name:            "403 HTML block page is ErrAuth without HTML",
			statusCode:      http.StatusForbidden,
			body:            "<html><body><h1>Access Denied</h1></body></html>",
			wantAuthErr:     true,
			wantCode:        "",
			wantDescription: "Forbidden",
		},
		{
			name:            "404 retired B2C policy is ErrAuth",
			statusCode:      http.StatusNotFound,
			body:            `{"message":"Policy not found"}`,
			wantAuthErr:     true,
			wantCode:        "",
			wantDescription: "Not Found",
		},
		{
			name:        "429 rate limit is transient non-ErrAuth",
			statusCode:  http.StatusTooManyRequests,
			body:        `{"error":"temporarily_unavailable","error_description":"Rate limit exceeded.\r\nCorrelation ID: abc"}`,
			wantAuthErr: false,
		},
		{
			name:        "500 server error is transient non-ErrAuth",
			statusCode:  http.StatusInternalServerError,
			body:        `{"error":"server_error","error_description":"Internal failure.\r\nCorrelation ID: abc"}`,
			wantAuthErr: false,
		},
		{
			name:        "503 HTML outage is transient non-ErrAuth",
			statusCode:  http.StatusServiceUnavailable,
			body:        "<html><body>Service Unavailable</body></html>",
			wantAuthErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var warnBuf bytes.Buffer
			warnLogger := slog.New(slog.NewJSONHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

			newClient := func(logger *slog.Logger) (*Client, *int) {
				calls := 0
				c := &Client{
					httpClient: &http.Client{
						Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
							calls++
							return &http.Response{
								StatusCode: tc.statusCode,
								Header:     http.Header{"Content-Type": []string{"application/json"}},
								Body:       io.NopCloser(strings.NewReader(tc.body)),
							}, nil
						}),
					},
					logger: logger,
					token: &TokenResponse{
						IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
						RefreshToken: "expired-refresh-token",
					},
					tokenExpiry: time.Now().Add(-1 * time.Hour),
				}
				return c, &calls
			}

			client, calls := newClient(warnLogger)
			_, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
			require.Error(t, err)
			assert.Equal(t, 1, *calls)
			assert.Equal(t, tc.wantAuthErr, errors.Is(err, ErrAuth), "err=%v", err)
			assertCleanErrorMessage(t, err.Error())
			assert.Empty(t, warnBuf.String(), "failed refresh must not emit WARN/ERROR logs")

			if tc.wantAuthErr {
				var authErr *AuthError
				require.True(t, errors.As(err, &authErr))
				assert.Equal(t, tc.statusCode, authErr.StatusCode)
				assert.Equal(t, tc.wantCode, authErr.Code)
				assert.Equal(t, tc.wantDescription, authErr.Description)
			}

			// Verify full raw status/body diagnostics remain available at Debug level.
			var debugBuf bytes.Buffer
			debugClient, _ := newClient(slog.New(slog.NewJSONHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
			_, err = debugClient.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
			require.Error(t, err)
			debugOutput := debugBuf.String()
			assert.Contains(t, debugOutput, `"msg":"token refresh failed"`)
			assert.Contains(t, debugOutput, fmt.Sprintf(`"status_code":%d`, tc.statusCode))
			assert.Contains(t, debugOutput, `"body":`)
		})
	}
}

func TestRefreshToken_NetworkAndDecodeErrorsAreNotAuthAndLogAtDebug(t *testing.T) {
	t.Run("network error", func(t *testing.T) {
		var warnBuf, debugBuf bytes.Buffer
		newClient := func(logger *slog.Logger) *Client {
			return &Client{
				httpClient: &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						return nil, errors.New("connection reset by peer")
					}),
				},
				logger: logger,
				token: &TokenResponse{
					IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
					RefreshToken: "refresh-token",
				},
				tokenExpiry: time.Now().Add(-1 * time.Hour),
			}
		}

		_, err := newClient(slog.New(slog.NewJSONHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))).
			GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
		require.Error(t, err)
		assert.False(t, errors.Is(err, ErrAuth))
		assert.Empty(t, warnBuf.String())

		_, err = newClient(slog.New(slog.NewJSONHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))).
			GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
		require.Error(t, err)
		assert.Contains(t, debugBuf.String(), `"msg":"refresh request failed"`)
	})

	t.Run("invalid JSON decode error", func(t *testing.T) {
		var warnBuf, debugBuf bytes.Buffer
		newClient := func(logger *slog.Logger) *Client {
			return &Client{
				httpClient: &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader("not-valid-json")),
						}, nil
					}),
				},
				logger: logger,
				token: &TokenResponse{
					IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
					RefreshToken: "refresh-token",
				},
				tokenExpiry: time.Now().Add(-1 * time.Hour),
			}
		}

		_, err := newClient(slog.New(slog.NewJSONHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))).
			GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
		require.Error(t, err)
		assert.False(t, errors.Is(err, ErrAuth))
		assert.Empty(t, warnBuf.String())

		_, err = newClient(slog.New(slog.NewJSONHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))).
			GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
		require.Error(t, err)
		assert.Contains(t, debugBuf.String(), `"msg":"failed to decode refresh response"`)
	})
}

func TestExecuteGraphQL_AuthAndErrorClassificationAndLogging(t *testing.T) {
	const akamaiHTML = "<html>\n<head><title>Access Denied</title></head>\n<body><h1>Access Denied</h1>\nReference #18.abc</body>\n</html>"

	tests := []struct {
		name            string
		statusCode      int
		body            string
		wantAuthErr     bool
		wantDescription string
	}{
		{
			name:            "401 empty body returns ErrAuth",
			statusCode:      http.StatusUnauthorized,
			body:            "",
			wantAuthErr:     true,
			wantDescription: "Unauthorized",
		},
		{
			name:            "403 Akamai HTML page returns clean ErrAuth",
			statusCode:      http.StatusForbidden,
			body:            akamaiHTML,
			wantAuthErr:     true,
			wantDescription: "Forbidden",
		},
		{
			name:            "403 non-OAuth JSON returns clean ErrAuth",
			statusCode:      http.StatusForbidden,
			body:            `{"message":"Forbidden"}`,
			wantAuthErr:     true,
			wantDescription: "Forbidden",
		},
		{
			name:        "500 server error is not ErrAuth",
			statusCode:  http.StatusInternalServerError,
			body:        `{"error":"boom"}`,
			wantAuthErr: false,
		},
		{
			name:        "502 HTML bad gateway is not ErrAuth",
			statusCode:  http.StatusBadGateway,
			body:        "<html><body>502 Bad Gateway</body></html>",
			wantAuthErr: false,
		},
		{
			name:        "429 throttled is not ErrAuth",
			statusCode:  http.StatusTooManyRequests,
			body:        "Too Many Requests",
			wantAuthErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var warnBuf bytes.Buffer
			newClient := func(logger *slog.Logger) *Client {
				return &Client{
					httpClient: &http.Client{
						Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
							return &http.Response{
								StatusCode: tc.statusCode,
								Header:     http.Header{"Content-Type": []string{"text/html"}},
								Body:       io.NopCloser(strings.NewReader(tc.body)),
							}, nil
						}),
					},
					logger: logger,
					token: &TokenResponse{
						IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
						RefreshToken: "valid-refresh-token",
					},
					tokenExpiry: time.Now().Add(1 * time.Hour),
				}
			}

			client := newClient(slog.New(slog.NewJSONHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
			_, err := client.GetReceiptDetail(context.Background(), "21134300501862509051323", "warehouse")
			require.Error(t, err)
			assert.Equal(t, tc.wantAuthErr, errors.Is(err, ErrAuth), "err=%v", err)
			assertCleanErrorMessage(t, err.Error())
			assert.Empty(t, warnBuf.String(), "failed GraphQL request must not emit WARN/ERROR logs")

			if tc.wantAuthErr {
				var authErr *AuthError
				require.True(t, errors.As(err, &authErr))
				assert.Equal(t, tc.statusCode, authErr.StatusCode)
				assert.Equal(t, tc.wantDescription, authErr.Description)
			}

			var debugBuf bytes.Buffer
			debugClient := newClient(slog.New(slog.NewJSONHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
			_, err = debugClient.GetReceiptDetail(context.Background(), "21134300501862509051323", "warehouse")
			require.Error(t, err)
			debugOutput := debugBuf.String()
			assert.Contains(t, debugOutput, `"msg":"graphql request failed"`)
			assert.Contains(t, debugOutput, fmt.Sprintf(`"status_code":%d`, tc.statusCode))
			assert.Contains(t, debugOutput, `"body":`)
		})
	}

	t.Run("GraphQL network error is not ErrAuth and logs at Debug only", func(t *testing.T) {
		var warnBuf, debugBuf bytes.Buffer
		newClient := func(logger *slog.Logger) *Client {
			return &Client{
				httpClient: &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						return nil, errors.New("dial tcp: i/o timeout")
					}),
				},
				logger: logger,
				token: &TokenResponse{
					IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
					RefreshToken: "valid-refresh-token",
				},
				tokenExpiry: time.Now().Add(1 * time.Hour),
			}
		}

		_, err := newClient(slog.New(slog.NewJSONHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))).
			GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
		require.Error(t, err)
		assert.False(t, errors.Is(err, ErrAuth))
		assert.Empty(t, warnBuf.String())

		_, err = newClient(slog.New(slog.NewJSONHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))).
			GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
		require.Error(t, err)
		assert.Contains(t, debugBuf.String(), `"msg":"graphql request failed"`)
	})

	t.Run("GraphQL payload error is not ErrAuth", func(t *testing.T) {
		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"errors":[{"message":"something went wrong"}]}`)),
					}, nil
				}),
			},
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
				RefreshToken: "valid-refresh-token",
			},
			tokenExpiry: time.Now().Add(1 * time.Hour),
		}

		_, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
		require.Error(t, err)
		assert.False(t, errors.Is(err, ErrAuth))
	})
}

func TestGetReceipts_PreservesErrAuthWithoutRetrying(t *testing.T) {
	tests := []struct {
		name       string
		expired    bool
		statusCode int
		body       string
		wantCode   string
	}{
		{
			name:       "expired refresh token 400 invalid_grant",
			expired:    true,
			statusCode: http.StatusBadRequest,
			body:       `{"error":"invalid_grant","error_description":"AADB2C90090: Token expired.\r\nCorrelation ID: abc"}`,
			wantCode:   "invalid_grant",
		},
		{
			name:       "GraphQL 401 unauthorized",
			expired:    false,
			statusCode: http.StatusUnauthorized,
			body:       "Unauthorized",
		},
		{
			name:       "GraphQL 403 forbidden HTML",
			expired:    false,
			statusCode: http.StatusForbidden,
			body:       "<html><body>Access Denied</body></html>",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			expiry := time.Now().Add(1 * time.Hour)
			if tc.expired {
				expiry = time.Now().Add(-1 * time.Hour)
			}

			client := &Client{
				httpClient: &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						calls++
						return &http.Response{
							StatusCode: tc.statusCode,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(tc.body)),
						}, nil
					}),
				},
				token: &TokenResponse{
					IDToken:      generateTestJWT(expiry.Unix()),
					RefreshToken: "refresh-token",
				},
				tokenExpiry: expiry,
			}

			_, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
			require.Error(t, err)
			assert.Equal(t, 1, calls, "GetReceipts must not send a second request on ErrAuth")
			assert.True(t, errors.Is(err, ErrAuth), "GetReceipts must preserve ErrAuth, got %v", err)

			var authErr *AuthError
			require.True(t, errors.As(err, &authErr))
			assert.Equal(t, tc.statusCode, authErr.StatusCode)
			assert.Equal(t, tc.wantCode, authErr.Code)
			assertCleanErrorMessage(t, err.Error())
		})
	}
}

func TestConcurrentTokenRefresh_SingleRefreshRequest(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	const numCallers = 16
	newIDToken := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())

	var refreshCount atomic.Int32
	var graphqlCount atomic.Int32
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	var startOnce sync.Once

	client := &Client{
		httpClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
					refreshCount.Add(1)
					startOnce.Do(func() { close(refreshStarted) })
					<-releaseRefresh

					respBytes, err := json.Marshal(TokenResponse{
						IDToken:               newIDToken,
						TokenType:             "Bearer",
						RefreshToken:          "new-refresh-token",
						RefreshTokenExpiresIn: 7776000,
					})
					if err != nil {
						return nil, err
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(bytes.NewReader(respBytes)),
					}, nil
				}

				graphqlCount.Add(1)
				if req.Header.Get(HeaderAuthorization) != "Bearer "+newIDToken {
					return nil, fmt.Errorf("unexpected authorization header: %q", req.Header.Get(HeaderAuthorization))
				}
				body := `{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		},
		config: Config{
			WarehouseNumber:    "847",
			TokenRefreshBuffer: 5 * time.Minute,
		},
		token: &TokenResponse{
			IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
			RefreshToken: "old-refresh-token",
		},
		tokenExpiry: time.Now().Add(-1 * time.Hour),
	}

	startGate := make(chan struct{})
	errs := make([]error, numCallers)
	var wg sync.WaitGroup
	for i := 0; i < numCallers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			_, errs[idx] = client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		}(i)
	}

	close(startGate)
	<-refreshStarted
	require.Eventually(t, func() bool {
		client.mu.RLock()
		defer client.mu.RUnlock()
		return client.refreshInFlight != nil && client.refreshInFlight.waiters == numCallers
	}, 2*time.Second, time.Millisecond, "all concurrent callers should join the single in-flight refresh")
	close(releaseRefresh)
	wg.Wait()

	for i, err := range errs {
		assert.NoError(t, err, "caller %d failed", i)
	}
	assert.Equal(t, int32(1), refreshCount.Load(), "concurrent expired-token callers must trigger exactly one refresh request")
	assert.Equal(t, int32(numCallers), graphqlCount.Load(), "all callers must execute their GraphQL request")
}

func TestConcurrentTokenRefresh_SharesErrorAndAllowsRetry(t *testing.T) {
	cleanup := SetupTestConfig(t)
	defer cleanup()

	const numCallers = 8
	newIDToken := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())

	var refreshCount atomic.Int32
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var startOnce sync.Once

	client := &Client{
		httpClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
					attempt := refreshCount.Add(1)
					if attempt == 1 {
						startOnce.Do(func() { close(firstStarted) })
						<-releaseFirst
						return &http.Response{
							StatusCode: http.StatusBadRequest,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_grant","error_description":"token rejected"}`)),
						}, nil
					}
					respBytes, err := json.Marshal(TokenResponse{
						IDToken:               newIDToken,
						TokenType:             "Bearer",
						RefreshToken:          "recovered-refresh-token",
						RefreshTokenExpiresIn: 7776000,
					})
					if err != nil {
						return nil, err
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(bytes.NewReader(respBytes)),
					}, nil
				}

				body := `{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		},
		config: Config{
			WarehouseNumber:    "847",
			TokenRefreshBuffer: 5 * time.Minute,
		},
		token: &TokenResponse{
			IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
			RefreshToken: "old-refresh-token",
		},
		tokenExpiry: time.Now().Add(-1 * time.Hour),
	}

	errs := make([]error, numCallers)
	var wg sync.WaitGroup
	for i := 0; i < numCallers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		}(i)
	}

	<-firstStarted
	require.Eventually(t, func() bool {
		client.mu.RLock()
		defer client.mu.RUnlock()
		return client.refreshInFlight != nil && client.refreshInFlight.waiters == numCallers
	}, 2*time.Second, time.Millisecond)
	close(releaseFirst)
	wg.Wait()

	assert.Equal(t, int32(1), refreshCount.Load(), "failed refresh wave must send only one refresh request")
	for i, err := range errs {
		require.Error(t, err, "caller %d should receive refresh error", i)
		assert.ErrorIs(t, err, ErrAuth)
	}

	// A subsequent call after the failed wave must be able to retry and succeed.
	receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	require.NoError(t, err)
	require.NotNil(t, receipts)
	assert.Equal(t, int32(2), refreshCount.Load())
}

func TestRefreshToken_ContextCancellation(t *testing.T) {
	t.Run("mid-flight cancellation aborts refresh request", func(t *testing.T) {
		cleanup := SetupTestConfig(t)
		defer cleanup()

		var debugBuf bytes.Buffer
		refreshStarted := make(chan struct{})
		refreshAborted := make(chan struct{})
		var graphqlCount atomic.Int32

		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
						close(refreshStarted)
						select {
						case <-req.Context().Done():
							close(refreshAborted)
							return nil, req.Context().Err()
						case <-time.After(2 * time.Second):
							return nil, errors.New("refresh request was not cancelled by caller context")
						}
					}
					graphqlCount.Add(1)
					return nil, errors.New("unexpected GraphQL call")
				}),
			},
			config: Config{
				WarehouseNumber:    "847",
				TokenRefreshBuffer: 5 * time.Minute,
			},
			logger: slog.New(slog.NewJSONHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug})),
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, err := client.GetReceipts(ctx, "1/01/2025", "1/31/2025", "all", "all")
			errCh <- err
		}()

		<-refreshStarted
		cancel()

		select {
		case err := <-errCh:
			require.Error(t, err)
			assert.ErrorIs(t, err, context.Canceled)
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for cancelled refresh to return")
		}

		select {
		case <-refreshAborted:
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for in-flight HTTP refresh request to observe cancellation")
		}

		// Reading debugBuf immediately after GetReceipts returns verifies no
		// detached refresh goroutine still writes to the caller's logger (-race).
		assert.Contains(t, debugBuf.String(), "refresh request failed")
		assert.Equal(t, int32(0), graphqlCount.Load())
	})

	t.Run("pre-cancelled context does not send refresh request", func(t *testing.T) {
		cleanup := SetupTestConfig(t)
		defer cleanup()

		var httpCount atomic.Int32
		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					httpCount.Add(1)
					return nil, errors.New("unexpected HTTP call")
				}),
			},
			config: Config{
				WarehouseNumber:    "847",
				TokenRefreshBuffer: 5 * time.Minute,
			},
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := client.GetReceipts(ctx, "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, int32(0), httpCount.Load())
	})

	t.Run("context deadline exceeded aborts refresh request", func(t *testing.T) {
		cleanup := SetupTestConfig(t)
		defer cleanup()

		var started atomic.Bool
		refreshAborted := make(chan struct{})
		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					started.Store(true)
					select {
					case <-req.Context().Done():
						close(refreshAborted)
						return nil, req.Context().Err()
					case <-time.After(2 * time.Second):
						return nil, errors.New("refresh request did not observe deadline")
					}
				}),
			},
			config: Config{
				WarehouseNumber:    "847",
				TokenRefreshBuffer: 5 * time.Minute,
			},
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		_, err := client.GetReceipts(ctx, "1/01/2025", "1/31/2025", "all", "all")
		require.Error(t, err)
		assert.ErrorIs(t, err, context.DeadlineExceeded)

		if started.Load() {
			select {
			case <-refreshAborted:
			case <-time.After(1 * time.Second):
				t.Fatal("timed out waiting for refresh request to observe cancellation")
			}
		}
	})

	t.Run("cancelling one waiter does not cancel refresh for active waiter", func(t *testing.T) {
		cleanup := SetupTestConfig(t)
		defer cleanup()

		newIDToken := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())
		var refreshCount atomic.Int32
		refreshStarted := make(chan struct{})
		releaseRefresh := make(chan struct{})

		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
						refreshCount.Add(1)
						close(refreshStarted)
						select {
						case <-req.Context().Done():
							return nil, req.Context().Err()
						case <-releaseRefresh:
						}
						respBytes, err := json.Marshal(TokenResponse{
							IDToken:               newIDToken,
							TokenType:             "Bearer",
							RefreshToken:          "new-refresh-token",
							RefreshTokenExpiresIn: 7776000,
						})
						if err != nil {
							return nil, err
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(bytes.NewReader(respBytes)),
						}, nil
					}
					body := `{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(body)),
					}, nil
				}),
			},
			config: Config{
				WarehouseNumber:    "847",
				TokenRefreshBuffer: 5 * time.Minute,
			},
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		ctxA, cancelA := context.WithCancel(context.Background())
		errA := make(chan error, 1)
		go func() {
			_, err := client.GetReceipts(ctxA, "1/01/2025", "1/31/2025", "all", "all")
			errA <- err
		}()
		<-refreshStarted

		errB := make(chan error, 1)
		go func() {
			_, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
			errB <- err
		}()

		require.Eventually(t, func() bool {
			client.mu.RLock()
			defer client.mu.RUnlock()
			return client.refreshInFlight != nil && client.refreshInFlight.waiters == 2
		}, 2*time.Second, time.Millisecond)

		// Cancelling the initiating caller must unblock it immediately while keeping
		// the shared refresh alive for caller B.
		cancelA()
		select {
		case err := <-errA:
			require.Error(t, err)
			assert.ErrorIs(t, err, context.Canceled)
		case <-time.After(1 * time.Second):
			t.Fatal("cancelled waiter did not unblock promptly")
		}

		close(releaseRefresh)
		select {
		case err := <-errB:
			require.NoError(t, err)
		case <-time.After(1 * time.Second):
			t.Fatal("active waiter did not complete")
		}

		assert.Equal(t, int32(1), refreshCount.Load())
	})

	t.Run("cancelling all waiters aborts refresh and allows subsequent caller to refresh", func(t *testing.T) {
		cleanup := SetupTestConfig(t)
		defer cleanup()

		newIDToken := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())
		var refreshCount atomic.Int32
		firstStarted := make(chan struct{})
		firstAborted := make(chan struct{})

		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
						attempt := refreshCount.Add(1)
						if attempt == 1 {
							close(firstStarted)
							select {
							case <-req.Context().Done():
								close(firstAborted)
								return nil, req.Context().Err()
							case <-time.After(2 * time.Second):
								return nil, errors.New("first refresh was not cancelled")
							}
						}
						respBytes, err := json.Marshal(TokenResponse{
							IDToken:               newIDToken,
							TokenType:             "Bearer",
							RefreshToken:          "fresh-refresh-token",
							RefreshTokenExpiresIn: 7776000,
						})
						if err != nil {
							return nil, err
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(bytes.NewReader(respBytes)),
						}, nil
					}
					body := `{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(body)),
					}, nil
				}),
			},
			config: Config{
				WarehouseNumber:    "847",
				TokenRefreshBuffer: 5 * time.Minute,
			},
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		ctxA, cancelA := context.WithCancel(context.Background())
		ctxB, cancelB := context.WithCancel(context.Background())
		errA := make(chan error, 1)
		errB := make(chan error, 1)

		go func() {
			_, err := client.GetReceipts(ctxA, "1/01/2025", "1/31/2025", "all", "all")
			errA <- err
		}()
		<-firstStarted

		go func() {
			_, err := client.GetReceipts(ctxB, "1/01/2025", "1/31/2025", "all", "all")
			errB <- err
		}()

		require.Eventually(t, func() bool {
			client.mu.RLock()
			defer client.mu.RUnlock()
			return client.refreshInFlight != nil && client.refreshInFlight.waiters == 2
		}, 2*time.Second, time.Millisecond)

		cancelA()
		require.ErrorIs(t, <-errA, context.Canceled)

		// Refresh must still be running until the last waiter cancels.
		select {
		case <-firstAborted:
			t.Fatal("refresh should not abort while waiter B is still active")
		default:
		}

		cancelB()
		require.ErrorIs(t, <-errB, context.Canceled)

		select {
		case <-firstAborted:
		case <-time.After(1 * time.Second):
			t.Fatal("refresh did not abort after all waiters cancelled")
		}

		// Caller C immediately after must start a fresh refresh and succeed.
		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.NoError(t, err)
		require.NotNil(t, receipts)
		assert.Equal(t, int32(2), refreshCount.Load())
	})

	t.Run("abandoned refresh cannot overwrite newer replacement token", func(t *testing.T) {
		cleanup := SetupTestConfig(t)
		defer cleanup()

		staleIDToken := generateTestJWT(time.Now().Add(1 * time.Hour).Unix())
		freshIDToken := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())

		staleBytes, err := json.Marshal(TokenResponse{
			IDToken:               staleIDToken,
			TokenType:             "Bearer",
			RefreshToken:          "stale-refresh-token-A",
			RefreshTokenExpiresIn: 7776000,
		})
		require.NoError(t, err)

		freshBytes, err := json.Marshal(TokenResponse{
			IDToken:               freshIDToken,
			TokenType:             "Bearer",
			RefreshToken:          "fresh-refresh-token-B",
			RefreshTokenExpiresIn: 7776000,
		})
		require.NoError(t, err)

		aDecoding := make(chan struct{})
		resumeA := make(chan struct{})
		var refreshCount atomic.Int32

		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
						attempt := refreshCount.Add(1)
						if attempt == 1 {
							return &http.Response{
								StatusCode: http.StatusOK,
								Header:     http.Header{"Content-Type": []string{"application/json"}},
								Body: &gatedReadCloser{
									data:    staleBytes,
									onStart: func() { close(aDecoding) },
									release: resumeA,
								},
							}, nil
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(bytes.NewReader(freshBytes)),
						}, nil
					}
					body := `{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(body)),
					}, nil
				}),
			},
			config: Config{
				WarehouseNumber:    "847",
				TokenRefreshBuffer: 5 * time.Minute,
			},
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		ctxA, cancelA := context.WithCancel(context.Background())
		errA := make(chan error, 1)
		go func() {
			_, callErr := client.GetReceipts(ctxA, "1/01/2025", "1/31/2025", "all", "all")
			errA <- callErr
		}()

		<-aDecoding
		// Cancel caller A after refresh A received HTTP 200 and paused mid-decode.
		cancelA()
		require.Eventually(t, func() bool {
			client.mu.RLock()
			defer client.mu.RUnlock()
			return client.refreshInFlight == nil
		}, 2*time.Second, time.Millisecond, "abandoned refresh should clear refreshInFlight")

		// Caller B starts refresh B and commits token B to memory and disk.
		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.NoError(t, err)
		require.NotNil(t, receipts)

		// Now let refresh A finish decoding and attempt to commit; it must be rejected.
		close(resumeA)
		select {
		case callErr := <-errA:
			require.ErrorIs(t, callErr, context.Canceled)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for caller A to exit")
		}

		client.mu.RLock()
		gotIDToken := client.token.IDToken
		gotRefreshToken := client.token.RefreshToken
		client.mu.RUnlock()
		assert.Equal(t, freshIDToken, gotIDToken, "abandoned refresh A must not overwrite B's ID token in memory")
		assert.Equal(t, "fresh-refresh-token-B", gotRefreshToken, "abandoned refresh A must not overwrite B's refresh token in memory")

		stored, err := LoadTokens()
		require.NoError(t, err)
		require.NotNil(t, stored)
		assert.Equal(t, freshIDToken, stored.IDToken, "abandoned refresh A must not overwrite B's ID token on disk")
		assert.Equal(t, "fresh-refresh-token-B", stored.RefreshToken, "abandoned refresh A must not overwrite B's refresh token on disk")
	})

	t.Run("panic in refresh transport propagates to caller", func(t *testing.T) {
		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					panic("boom transport")
				}),
			},
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		assert.PanicsWithValue(t, "boom transport", func() {
			_, _ = client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		})
	})

	t.Run("panic in refresh debug logger clears refreshInFlight for later callers", func(t *testing.T) {
		cleanup := SetupTestConfig(t)
		defer cleanup()

		newIDToken := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())
		var panicOnce atomic.Bool
		panicOnce.Store(true)

		client := &Client{
			httpClient: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
						respBytes, err := json.Marshal(TokenResponse{
							IDToken:               newIDToken,
							TokenType:             "Bearer",
							RefreshToken:          "recovered-refresh-token",
							RefreshTokenExpiresIn: 7776000,
						})
						if err != nil {
							return nil, err
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(bytes.NewReader(respBytes)),
						}, nil
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`)),
					}, nil
				}),
			},
			logger: slog.New(&panicOnMsgHandler{
				targetMsg: "token refresh needed",
				should:    &panicOnce,
			}),
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		assert.PanicsWithValue(t, "boom logger", func() {
			_, _ = client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		})

		// Subsequent caller must not deadlock on an orphaned refreshInFlight.
		panicOnce.Store(false)
		receipts, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
		require.NoError(t, err)
		require.NotNil(t, receipts)
	})

	t.Run("nil context returns error without panic", func(t *testing.T) {
		client := &Client{
			token: &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
				RefreshToken: "old-refresh-token",
			},
			tokenExpiry: time.Now().Add(-1 * time.Hour),
		}

		//nolint:staticcheck // intentionally verifying nil context handling
		err := client.refreshTokenIfNeeded(nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "nil context")
	})
}

type gatedReadCloser struct {
	data    []byte
	offset  int
	onStart func()
	once    sync.Once
	release <-chan struct{}
}

func (g *gatedReadCloser) Read(p []byte) (int, error) {
	g.once.Do(func() {
		if g.onStart != nil {
			g.onStart()
		}
		<-g.release
	})
	if g.offset >= len(g.data) {
		return 0, io.EOF
	}
	n := copy(p, g.data[g.offset:])
	g.offset += n
	return n, nil
}

func (g *gatedReadCloser) Close() error {
	return nil
}

type panicOnMsgHandler struct {
	targetMsg string
	should    *atomic.Bool
}

func (h *panicOnMsgHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *panicOnMsgHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == h.targetMsg && h.should.Load() {
		panic("boom logger")
	}
	return nil
}

func (h *panicOnMsgHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }

func (h *panicOnMsgHandler) WithGroup(_ string) slog.Handler { return h }

func TestNewClient_DefaultWarehouse(t *testing.T) {
	t.Setenv("COSTCO_TEST_CONFIG_PATH", t.TempDir())

	tests := []struct {
		name            string
		warehouseNumber string
		wantWarehouse   string
	}{
		{
			name:            "empty defaults to DefaultWarehouse",
			warehouseNumber: "",
			wantWarehouse:   DefaultWarehouse,
		},
		{
			name:            "whitespace-only defaults to DefaultWarehouse",
			warehouseNumber: "   \t\n ",
			wantWarehouse:   DefaultWarehouse,
		},
		{
			name:            "explicit warehouse is preserved",
			warehouseNumber: "123",
			wantWarehouse:   "123",
		},
		{
			name:            "explicit warehouse with surrounding whitespace is trimmed",
			warehouseNumber: " 123 ",
			wantWarehouse:   "123",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := NewClient(Config{
				WarehouseNumber: tc.warehouseNumber,
			})
			assert.Equal(t, tc.wantWarehouse, client.config.WarehouseNumber)
		})
	}
}

func TestGetOnlineOrders_WarehouseNumberSentInGraphQLRequest(t *testing.T) {
	tests := []struct {
		name            string
		warehouseNumber string
		wantWarehouse   string
	}{
		{
			name:            "empty config sends DefaultWarehouse",
			warehouseNumber: "",
			wantWarehouse:   DefaultWarehouse,
		},
		{
			name:            "whitespace-only config sends DefaultWarehouse",
			warehouseNumber: "   ",
			wantWarehouse:   DefaultWarehouse,
		},
		{
			name:            "explicit warehouse is sent as configured",
			warehouseNumber: "123",
			wantWarehouse:   "123",
		},
		{
			name:            "explicit warehouse is trimmed before sending",
			warehouseNumber: " 123 ",
			wantWarehouse:   "123",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("COSTCO_TEST_CONFIG_PATH", t.TempDir())

			var capturedWarehouse any
			var requestCount int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/graphql", r.URL.Path)
				requestCount++

				var req GraphQLRequest
				err := json.NewDecoder(r.Body).Decode(&req)
				require.NoError(t, err)
				capturedWarehouse = req.Variables["warehouseNumber"]

				resp := map[string]interface{}{
					"data": map[string]interface{}{
						"getOnlineOrders": []map[string]interface{}{
							{
								"pageNumber":           1,
								"pageSize":             10,
								"totalNumberOfRecords": 0,
								"bcOrders":             []interface{}{},
							},
						},
					},
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(resp)
			}))
			defer server.Close()

			client := NewClient(Config{
				WarehouseNumber: tc.warehouseNumber,
			})
			client.httpClient = &http.Client{
				Transport: &testTransport{
					baseURL: server.URL,
				},
			}
			client.token = &TokenResponse{
				IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
				RefreshToken: "test-refresh-token",
			}
			client.tokenExpiry = time.Now().Add(1 * time.Hour)

			_, err := client.GetOnlineOrders(context.Background(), "2025-01-01", "2025-01-31", 1, 10)
			require.NoError(t, err)
			assert.Equal(t, 1, requestCount)
			assert.Equal(t, tc.wantWarehouse, capturedWarehouse)
		})
	}
}

func TestNewClient_ConfigDir(t *testing.T) {
	t.Run("explicit ConfigDir loads tokens exclusively from custom dir", func(t *testing.T) {
		defaultDir := t.TempDir()
		t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)
		customDir := t.TempDir()

		defaultID := generateTestJWT(time.Now().Add(1 * time.Hour).Unix())
		customID := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())

		require.NoError(t, SaveTokensToDir(defaultDir, &StoredTokens{
			IDToken:      defaultID,
			RefreshToken: "default-refresh",
			TokenExpiry:  time.Now().Add(1 * time.Hour),
		}))
		require.NoError(t, SaveTokensToDir(customDir, &StoredTokens{
			IDToken:      customID,
			RefreshToken: "custom-refresh",
			TokenExpiry:  time.Now().Add(2 * time.Hour),
		}))

		client := NewClient(Config{
			ConfigDir: customDir,
		})

		require.NotNil(t, client.token)
		assert.Equal(t, filepath.Clean(customDir), client.configDir)
		assert.Equal(t, customID, client.token.IDToken)
		assert.Equal(t, "custom-refresh", client.token.RefreshToken)
	})

	t.Run("explicit ConfigDir preserves meaningful trailing space distinct from sibling", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows strips trailing spaces from directory names")
		}
		parent := t.TempDir()
		dirWithSpace := filepath.Join(parent, "account ")
		siblingDir := filepath.Join(parent, "account")

		spaceID := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())
		siblingID := generateTestJWT(time.Now().Add(1 * time.Hour).Unix())
		require.NoError(t, SaveTokensToDir(dirWithSpace, &StoredTokens{
			IDToken:      spaceID,
			RefreshToken: "space-refresh",
			TokenExpiry:  time.Now().Add(2 * time.Hour),
		}))
		require.NoError(t, SaveTokensToDir(siblingDir, &StoredTokens{
			IDToken:      siblingID,
			RefreshToken: "sibling-refresh",
			TokenExpiry:  time.Now().Add(1 * time.Hour),
		}))

		client := NewClient(Config{ConfigDir: dirWithSpace})
		assert.Equal(t, dirWithSpace, client.configDir)
		require.NotNil(t, client.token)
		assert.Equal(t, spaceID, client.token.IDToken)
		assert.Equal(t, "space-refresh", client.token.RefreshToken)
	})

	t.Run("explicit ConfigDir with no tokens does not fall back to default dir", func(t *testing.T) {
		defaultDir := t.TempDir()
		t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)
		emptyCustomDir := t.TempDir()

		require.NoError(t, SaveTokensToDir(defaultDir, &StoredTokens{
			IDToken:      generateTestJWT(time.Now().Add(1 * time.Hour).Unix()),
			RefreshToken: "default-refresh",
			TokenExpiry:  time.Now().Add(1 * time.Hour),
		}))

		client := NewClient(Config{
			ConfigDir: emptyCustomDir,
		})

		assert.Equal(t, filepath.Clean(emptyCustomDir), client.configDir)
		assert.Nil(t, client.token)
	})

	t.Run("empty or whitespace ConfigDir respects COSTCO_TEST_CONFIG_PATH", func(t *testing.T) {
		defaultDir := t.TempDir()
		t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)

		defaultID := generateTestJWT(time.Now().Add(1 * time.Hour).Unix())
		require.NoError(t, SaveTokensToDir(defaultDir, &StoredTokens{
			IDToken:      defaultID,
			RefreshToken: "default-refresh",
			TokenExpiry:  time.Now().Add(1 * time.Hour),
		}))

		for _, dir := range []string{"", "   \t "} {
			client := NewClient(Config{ConfigDir: dir})
			assert.Equal(t, defaultDir, client.configDir)
			require.NotNil(t, client.token)
			assert.Equal(t, defaultID, client.token.IDToken)
		}
	})

	t.Run("empty ConfigDir falls back to HOME/.costco when env var is unset", func(t *testing.T) {
		t.Setenv("COSTCO_TEST_CONFIG_PATH", "")
		fakeHome := t.TempDir()
		t.Setenv("HOME", fakeHome)
		t.Setenv("USERPROFILE", fakeHome)

		expectedDir := filepath.Join(fakeHome, configDir)
		homeID := generateTestJWT(time.Now().Add(1 * time.Hour).Unix())
		require.NoError(t, SaveTokensToDir(expectedDir, &StoredTokens{
			IDToken:      homeID,
			RefreshToken: "home-refresh",
			TokenExpiry:  time.Now().Add(1 * time.Hour),
		}))

		client := NewClient(Config{})
		assert.Equal(t, expectedDir, client.configDir)
		require.NotNil(t, client.token)
		assert.Equal(t, homeID, client.token.IDToken)
	})
}

func TestClient_ConcurrentRefreshIsolatedConfigDirs(t *testing.T) {
	defaultDir := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)

	// Seed default dir with sentinel tokens that must remain completely untouched.
	sentinelTokens := &StoredTokens{
		IDToken:               "sentinel-default-id",
		RefreshToken:          "sentinel-default-refresh",
		TokenExpiry:           time.Now().Add(2 * time.Hour),
		RefreshTokenExpiresAt: time.Now().Add(30 * 24 * time.Hour),
	}
	require.NoError(t, SaveTokensToDir(defaultDir, sentinelTokens))
	sentinelRawBefore, err := os.ReadFile(filepath.Join(defaultDir, tokenFile))
	require.NoError(t, err)

	dirA := t.TempDir()
	dirB := t.TempDir()

	expiredID := generateTestJWT(time.Now().Add(-1 * time.Hour).Unix())
	require.NoError(t, SaveTokensToDir(dirA, &StoredTokens{
		IDToken:               expiredID,
		RefreshToken:          "old-refresh-A",
		TokenExpiry:           time.Now().Add(-1 * time.Hour),
		RefreshTokenExpiresAt: time.Now().Add(30 * 24 * time.Hour),
	}))
	require.NoError(t, SaveTokensToDir(dirB, &StoredTokens{
		IDToken:               expiredID,
		RefreshToken:          "old-refresh-B",
		TokenExpiry:           time.Now().Add(-1 * time.Hour),
		RefreshTokenExpiresAt: time.Now().Add(30 * 24 * time.Hour),
	}))

	newIDA := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())
	newIDB := generateTestJWT(time.Now().Add(3 * time.Hour).Unix())

	// Barrier ensures both clients' refresh HTTP calls overlap concurrently.
	bothRefreshesStarted := make(chan struct{})
	var startedCount atomic.Int32

	makeTransport := func(wantOldRefresh, returnID, returnRefresh string) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
				bodyBytes, readErr := io.ReadAll(req.Body)
				if readErr != nil {
					return nil, readErr
				}
				values, parseErr := url.ParseQuery(string(bodyBytes))
				if parseErr != nil {
					return nil, parseErr
				}
				if got := values.Get("refresh_token"); got != wantOldRefresh {
					return nil, fmt.Errorf("unexpected refresh_token: got %q, want %q", got, wantOldRefresh)
				}

				if startedCount.Add(1) == 2 {
					close(bothRefreshesStarted)
				}
				select {
				case <-bothRefreshesStarted:
				case <-time.After(2 * time.Second):
					return nil, fmt.Errorf("timed out waiting for concurrent refresh barrier")
				}

				respBytes, marshalErr := json.Marshal(TokenResponse{
					IDToken:               returnID,
					TokenType:             "Bearer",
					RefreshToken:          returnRefresh,
					RefreshTokenExpiresIn: 7776000,
				})
				if marshalErr != nil {
					return nil, marshalErr
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(respBytes)),
				}, nil
			}

			if gotAuth := req.Header.Get(HeaderAuthorization); gotAuth != "Bearer "+returnID {
				return nil, fmt.Errorf("unexpected auth header: got %q, want %q", gotAuth, "Bearer "+returnID)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`)),
			}, nil
		})
	}

	clientA := NewClient(Config{ConfigDir: dirA})
	clientA.httpClient = &http.Client{Transport: makeTransport("old-refresh-A", newIDA, "new-refresh-A")}

	clientB := NewClient(Config{ConfigDir: dirB})
	clientB.httpClient = &http.Client{Transport: makeTransport("old-refresh-B", newIDB, "new-refresh-B")}

	const workersPerClient = 4
	errCh := make(chan error, workersPerClient*2)
	var wg sync.WaitGroup

	for range workersPerClient {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, callErr := clientA.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
			errCh <- callErr
		}()
		go func() {
			defer wg.Done()
			_, callErr := clientB.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
			errCh <- callErr
		}()
	}

	wg.Wait()
	close(errCh)
	for callErr := range errCh {
		require.NoError(t, callErr)
	}

	// Verify each directory received ONLY its own refreshed tokens.
	storedA, err := LoadTokensFromDir(dirA)
	require.NoError(t, err)
	require.NotNil(t, storedA)
	assert.Equal(t, newIDA, storedA.IDToken)
	assert.Equal(t, "new-refresh-A", storedA.RefreshToken)

	storedB, err := LoadTokensFromDir(dirB)
	require.NoError(t, err)
	require.NotNil(t, storedB)
	assert.Equal(t, newIDB, storedB.IDToken)
	assert.Equal(t, "new-refresh-B", storedB.RefreshToken)

	// Verify default directory was never touched.
	sentinelRawAfter, err := os.ReadFile(filepath.Join(defaultDir, tokenFile))
	require.NoError(t, err)
	assert.Equal(t, string(sentinelRawBefore), string(sentinelRawAfter))
}

func TestClient_RefreshUsesStoredConfigDirNotGlobalEnv(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", dir1)

	require.NoError(t, SaveTokensToDir(dir1, &StoredTokens{
		IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
		RefreshToken: "old-refresh-1",
		TokenExpiry:  time.Now().Add(-1 * time.Hour),
	}))

	client := NewClient(Config{})

	// Mutate COSTCO_TEST_CONFIG_PATH after client construction; refresh must still
	// persist to dir1 (pinned on client.configDir), not dir2.
	t.Setenv("COSTCO_TEST_CONFIG_PATH", dir2)

	newID := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
				respBytes, marshalErr := json.Marshal(TokenResponse{
					IDToken:               newID,
					TokenType:             "Bearer",
					RefreshToken:          "new-refresh-1",
					RefreshTokenExpiresIn: 7776000,
				})
				if marshalErr != nil {
					return nil, marshalErr
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(respBytes)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`)),
			}, nil
		}),
	}

	_, err := client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	require.NoError(t, err)

	stored1, err := LoadTokensFromDir(dir1)
	require.NoError(t, err)
	require.NotNil(t, stored1)
	assert.Equal(t, newID, stored1.IDToken)
	assert.Equal(t, "new-refresh-1", stored1.RefreshToken)

	stored2, err := LoadTokensFromDir(dir2)
	require.NoError(t, err)
	assert.Nil(t, stored2)
}

func TestClient_ResolveConfigDirFallbackForStructLiteral(t *testing.T) {
	customDir := filepath.Join(t.TempDir(), "account ")
	c := &Client{config: Config{ConfigDir: customDir}}
	got, err := c.resolveConfigDir()
	require.NoError(t, err)
	want, err := filepath.Abs(customDir)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestClient_RelativeConfigDirPinnedAcrossChdir(t *testing.T) {
	workA := t.TempDir()
	workB := t.TempDir()
	accountA := filepath.Join(workA, "account")
	accountB := filepath.Join(workB, "account")

	// Seed expired token in workA/account and construct client with relative ConfigDir while in workA.
	require.NoError(t, SaveTokensToDir(accountA, &StoredTokens{
		IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
		RefreshToken: "old-relative-refresh",
		TokenExpiry:  time.Now().Add(-1 * time.Hour),
	}))

	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(workA))
	t.Cleanup(func() {
		_ = os.Chdir(origWD)
	})

	client := NewClient(Config{ConfigDir: "account"})
	cwdA, err := os.Getwd()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(cwdA, "account"), client.configDir)
	require.NotNil(t, client.token)
	assert.Equal(t, "old-relative-refresh", client.token.RefreshToken)

	// Switch working directory to workB before token refresh.
	require.NoError(t, os.Chdir(workB))

	newID := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
				respBytes, marshalErr := json.Marshal(TokenResponse{
					IDToken:               newID,
					TokenType:             "Bearer",
					RefreshToken:          "new-relative-refresh",
					RefreshTokenExpiresIn: 7776000,
				})
				if marshalErr != nil {
					return nil, marshalErr
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(respBytes)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`)),
			}, nil
		}),
	}

	_, err = client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	require.NoError(t, err)

	// Refreshed token must be saved in workA/account, never redirected to workB/account.
	storedA, err := LoadTokensFromDir(accountA)
	require.NoError(t, err)
	require.NotNil(t, storedA)
	assert.Equal(t, newID, storedA.IDToken)
	assert.Equal(t, "new-relative-refresh", storedA.RefreshToken)

	storedB, err := LoadTokensFromDir(accountB)
	require.NoError(t, err)
	assert.Nil(t, storedB)
}

func TestClient_ConfigDirErrDoesNotFallBackToDefault(t *testing.T) {
	defaultDir := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	c := &Client{
		config:       Config{ConfigDir: "relative-dir"},
		configDirErr: errors.New("getwd failed"),
		logger:       logger,
	}
	dir, err := c.resolveConfigDir()
	assert.ErrorContains(t, err, "getwd failed")
	assert.Empty(t, dir)

	// commitRefreshedToken must log a warning and leave defaultDir untouched when configDirErr is set.
	newID := generateTestJWT(time.Now().Add(1 * time.Hour).Unix())
	err = c.commitRefreshedToken(context.Background(), 0, &TokenResponse{
		IDToken:               newID,
		RefreshToken:          "refreshed",
		RefreshTokenExpiresIn: 3600,
	}, time.Now().Add(1*time.Hour))
	require.NoError(t, err)
	assert.Contains(t, logBuf.String(), "failed to save refreshed tokens")
	assert.Contains(t, logBuf.String(), "getwd failed")

	defaultTokens, loadErr := LoadTokensFromDir(defaultDir)
	require.NoError(t, loadErr)
	assert.Nil(t, defaultTokens)
}

func TestClient_CommitRefreshedTokenLogsWarnOnSaveFailure(t *testing.T) {
	blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(blockingFile, []byte("x"), 0600))

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	c := NewClient(Config{
		ConfigDir: blockingFile,
		Logger:    logger,
	})

	newID := generateTestJWT(time.Now().Add(1 * time.Hour).Unix())
	err := c.commitRefreshedToken(context.Background(), 0, &TokenResponse{
		IDToken:               newID,
		RefreshToken:          "refreshed",
		RefreshTokenExpiresIn: 3600,
	}, time.Now().Add(1*time.Hour))
	require.NoError(t, err)
	assert.Contains(t, logBuf.String(), "failed to save refreshed tokens")
}

func TestClient_ResolveConfigDirDefaultFallbackForStructLiteral(t *testing.T) {
	defaultDir := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)

	c := &Client{}
	got, err := c.resolveConfigDir()
	require.NoError(t, err)
	want, err := filepath.Abs(defaultDir)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestClient_DotConfigDirPreservesTrailingSpaceDirectoryName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows strips trailing spaces from directory names")
	}
	parent := t.TempDir()
	dirWithSpace := filepath.Join(parent, "account ")
	siblingDir := filepath.Join(parent, "account")

	require.NoError(t, SaveTokensToDir(dirWithSpace, &StoredTokens{
		IDToken:      generateTestJWT(time.Now().Add(-1 * time.Hour).Unix()),
		RefreshToken: "space-dir-old-refresh",
		TokenExpiry:  time.Now().Add(-1 * time.Hour),
	}))
	require.NoError(t, SaveTokensToDir(siblingDir, &StoredTokens{
		IDToken:      "sibling-id",
		RefreshToken: "sibling-refresh",
		TokenExpiry:  time.Now().Add(2 * time.Hour),
	}))

	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dirWithSpace))
	t.Cleanup(func() {
		_ = os.Chdir(origWD)
	})

	client := NewClient(Config{ConfigDir: "."})
	require.NotNil(t, client.token)
	assert.Equal(t, "space-dir-old-refresh", client.token.RefreshToken)

	newID := generateTestJWT(time.Now().Add(2 * time.Hour).Unix())
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
				respBytes, marshalErr := json.Marshal(TokenResponse{
					IDToken:               newID,
					TokenType:             "Bearer",
					RefreshToken:          "space-dir-new-refresh",
					RefreshTokenExpiresIn: 7776000,
				})
				if marshalErr != nil {
					return nil, marshalErr
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(respBytes)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":{"receiptsWithCounts":{"inWarehouse":1,"receipts":[]}}}`)),
			}, nil
		}),
	}

	_, err = client.GetReceipts(context.Background(), "1/01/2025", "1/31/2025", "all", "all")
	require.NoError(t, err)

	storedSpace, err := LoadTokensFromDir(dirWithSpace)
	require.NoError(t, err)
	require.NotNil(t, storedSpace)
	assert.Equal(t, newID, storedSpace.IDToken)
	assert.Equal(t, "space-dir-new-refresh", storedSpace.RefreshToken)

	storedSibling, err := LoadTokensFromDir(siblingDir)
	require.NoError(t, err)
	require.NotNil(t, storedSibling)
	assert.Equal(t, "sibling-id", storedSibling.IDToken)
	assert.Equal(t, "sibling-refresh", storedSibling.RefreshToken)
}
