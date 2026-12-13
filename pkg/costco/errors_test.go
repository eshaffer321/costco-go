package costco

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertCleanErrorMessage(t *testing.T, msg string) {
	t.Helper()
	assert.NotEmpty(t, msg)
	assert.False(t, strings.ContainsAny(msg, "\r\n"), "error must be single-line: %q", msg)
	assert.False(t, strings.ContainsAny(msg, "{}<"), "error must not contain raw JSON/HTML delimiters: %q", msg)
	assert.NotContains(t, msg, "costco-cli", "library error must not reference costco-cli: %q", msg)
	assert.NotContains(t, msg, "Correlation ID", "error must not leak B2C Correlation ID: %q", msg)
	assert.NotContains(t, msg, "Timestamp", "error must not leak B2C Timestamp: %q", msg)
	assert.NotContains(t, msg, "Trace ID", "error must not leak B2C Trace ID: %q", msg)
	assert.NotContains(t, msg, "token refresh failed: token refresh failed", "error must not duplicate prefix: %q", msg)
}

func TestAuthError_UnwrapAndErrorsIsAs(t *testing.T) {
	authErr := &AuthError{
		StatusCode:  http.StatusBadRequest,
		Code:        "invalid_grant",
		Description: "AADB2C90090: The specified token is not valid.",
	}
	wrapped := fmt.Errorf("token refresh: %w", authErr)

	assert.True(t, errors.Is(authErr, ErrAuth))
	assert.True(t, errors.Is(wrapped, ErrAuth))

	var target *AuthError
	require.True(t, errors.As(wrapped, &target))
	assert.Equal(t, http.StatusBadRequest, target.StatusCode)
	assert.Equal(t, "invalid_grant", target.Code)
	assert.Equal(t, "AADB2C90090: The specified token is not valid.", target.Description)
}

func TestAuthError_ErrorFormatting(t *testing.T) {
	tests := []struct {
		name     string
		err      *AuthError
		expected string
	}{
		{
			name:     "nil receiver falls back to ErrAuth text",
			err:      nil,
			expected: ErrAuth.Error(),
		},
		{
			name:     "empty struct",
			err:      &AuthError{},
			expected: "authentication failed",
		},
		{
			name:     "local missing tokens",
			err:      &AuthError{Description: "no valid tokens available"},
			expected: "authentication failed: no valid tokens available",
		},
		{
			name:     "local missing refresh token",
			err:      &AuthError{Description: "no refresh token available"},
			expected: "authentication failed: no refresh token available",
		},
		{
			name: "status with code and description",
			err: &AuthError{
				StatusCode:  http.StatusBadRequest,
				Code:        "invalid_grant",
				Description: "AADB2C90090: The specified token is not valid.",
			},
			expected: "authentication failed (status 400, invalid_grant): AADB2C90090: The specified token is not valid.",
		},
		{
			name: "status with code only",
			err: &AuthError{
				StatusCode: http.StatusBadRequest,
				Code:       "invalid_grant",
			},
			expected: "authentication failed (status 400, invalid_grant)",
		},
		{
			name: "status with description only",
			err: &AuthError{
				StatusCode:  http.StatusUnauthorized,
				Description: "Unauthorized",
			},
			expected: "authentication failed (status 401): Unauthorized",
		},
		{
			name: "status only",
			err: &AuthError{
				StatusCode: 499,
			},
			expected: "authentication failed (status 499)",
		},
		{
			name: "code without status",
			err: &AuthError{
				Code:        "invalid_grant",
				Description: "expired",
			},
			expected: "authentication failed (invalid_grant): expired",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := tc.err.Error()
			assert.Equal(t, tc.expected, msg)
			assertCleanErrorMessage(t, msg)
		})
	}
}

func TestNewHTTPAuthError_ParsingAndSanitization(t *testing.T) {
	tests := []struct {
		name            string
		statusCode      int
		body            string
		wantCode        string
		wantDescription string
	}{
		{
			name:            "standard Azure AD B2C CRLF error JSON",
			statusCode:      http.StatusBadRequest,
			body:            `{"error":"invalid_grant","error_description":"AADB2C90090: The specified token is not valid.\r\nCorrelation ID: 12345678-1234-1234-1234-1234567890ab\r\nTimestamp: 2026-12-13 06:00:00Z\r\n"}`,
			wantCode:        "invalid_grant",
			wantDescription: "AADB2C90090: The specified token is not valid.",
		},
		{
			name:            "Azure AD B2C LF error JSON with leading blank line",
			statusCode:      http.StatusBadRequest,
			body:            `{"error":"invalid_grant","error_description":"\nAADB2C90088: The provided grant has not been issued for this endpoint.\nCorrelation ID: abc\nTimestamp: 2026-12-13 06:00:00Z"}`,
			wantCode:        "invalid_grant",
			wantDescription: "AADB2C90088: The provided grant has not been issued for this endpoint.",
		},
		{
			name:            "single-line description with inline Trace ID, Correlation ID, and Timestamp",
			statusCode:      http.StatusBadRequest,
			body:            `{"error":"invalid_grant","error_description":"AADSTS700082: The refresh token has expired due to inactivity. Trace ID: 1111 Correlation ID: 2222 Timestamp: 2026-12-13 06:00:00Z"}`,
			wantCode:        "invalid_grant",
			wantDescription: "AADSTS700082: The refresh token has expired due to inactivity.",
		},
		{
			name:            "OAuth JSON with error code only",
			statusCode:      http.StatusBadRequest,
			body:            `{"error":"invalid_grant"}`,
			wantCode:        "invalid_grant",
			wantDescription: "",
		},
		{
			name:            "OAuth JSON with description only",
			statusCode:      http.StatusBadRequest,
			body:            `{"error_description":"AADB2C90090: Bad token\r\nCorrelation ID: abc"}`,
			wantCode:        "",
			wantDescription: "AADB2C90090: Bad token",
		},
		{
			name:            "non-OAuth JSON falls back to status text without leaking braces",
			statusCode:      http.StatusForbidden,
			body:            `{"message":"Forbidden","detail":{"reason":"blocked"}}`,
			wantCode:        "",
			wantDescription: "Forbidden",
		},
		{
			name:            "empty JSON object falls back to status text",
			statusCode:      http.StatusUnauthorized,
			body:            `{}`,
			wantCode:        "",
			wantDescription: "Unauthorized",
		},
		{
			name:            "Akamai HTML 403 block page falls back to status text",
			statusCode:      http.StatusForbidden,
			body:            "<html>\n<head><title>Access Denied</title></head>\n<body><h1>Access Denied</h1>\nYou don't have permission.</body></html>",
			wantCode:        "",
			wantDescription: "Forbidden",
		},
		{
			name:            "empty body falls back to status text",
			statusCode:      http.StatusUnauthorized,
			body:            "   \r\n  ",
			wantCode:        "",
			wantDescription: "Unauthorized",
		},
		{
			name:            "concise plain text body is preserved as single line",
			statusCode:      http.StatusUnauthorized,
			body:            "Invalid   bearer\ttoken\nsecond line ignored",
			wantCode:        "",
			wantDescription: "Invalid bearer token",
		},
		{
			name:            "overlong plain text body is truncated",
			statusCode:      http.StatusForbidden,
			body:            strings.Repeat("a", 250),
			wantCode:        "",
			wantDescription: strings.Repeat("a", maxErrorDescRunes-3) + "...",
		},
		{
			name:            "OAuth error_description containing raw JSON or HTML is stripped to avoid delimiter leak",
			statusCode:      http.StatusBadRequest,
			body:            `{"error":"invalid_request","error_description":"<html>bad</html>"}`,
			wantCode:        "invalid_request",
			wantDescription: "",
		},
		{
			name:            "OAuth error_description containing raw JSON array is stripped while preserving code",
			statusCode:      http.StatusBadRequest,
			body:            `{"error":"invalid_grant","error_description":"[\"expired\",\"retry\"]"}`,
			wantCode:        "invalid_grant",
			wantDescription: "",
		},
		{
			name:            "OAuth error_description containing multi-line JSON array is stripped",
			statusCode:      http.StatusBadRequest,
			body:            `{"error":"invalid_grant","error_description":"[\n\"expired\",\n\"retry\"\n]"}`,
			wantCode:        "invalid_grant",
			wantDescription: "",
		},
		{
			name:            "ordinary bracketed description is preserved",
			statusCode:      http.StatusBadRequest,
			body:            `{"error":"invalid_grant","error_description":"[B2C] token expired"}`,
			wantCode:        "invalid_grant",
			wantDescription: "[B2C] token expired",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := newHTTPAuthError(tc.statusCode, tc.body)
			require.NotNil(t, err)
			assert.True(t, errors.Is(err, ErrAuth))
			assert.Equal(t, tc.statusCode, err.StatusCode)
			assert.Equal(t, tc.wantCode, err.Code)
			assert.Equal(t, tc.wantDescription, err.Description)
			assertCleanErrorMessage(t, err.Error())
		})
	}
}

func TestReadErrorBody_BoundsReadSize(t *testing.T) {
	huge := strings.Repeat("x", maxErrorBodyBytes+4096)
	got := readErrorBody(strings.NewReader(huge))
	assert.Len(t, got, maxErrorBodyBytes)
	assert.Empty(t, readErrorBody(nil))
}

func TestIsRefreshAuthStatus(t *testing.T) {
	assert.True(t, isRefreshAuthStatus(http.StatusBadRequest))
	assert.True(t, isRefreshAuthStatus(http.StatusUnauthorized))
	assert.True(t, isRefreshAuthStatus(http.StatusForbidden))
	assert.True(t, isRefreshAuthStatus(http.StatusNotFound))

	assert.False(t, isRefreshAuthStatus(http.StatusTooManyRequests))
	assert.False(t, isRefreshAuthStatus(http.StatusInternalServerError))
	assert.False(t, isRefreshAuthStatus(http.StatusBadGateway))
	assert.False(t, isRefreshAuthStatus(http.StatusServiceUnavailable))
	assert.False(t, isRefreshAuthStatus(http.StatusGatewayTimeout))
	assert.False(t, isRefreshAuthStatus(http.StatusFound))
}

func TestFormatHTTPError_NonAuthSanitized(t *testing.T) {
	tests := []struct {
		name       string
		op         string
		statusCode int
		body       string
		want       string
	}{
		{
			name:       "B2C 503 HTML outage",
			op:         "token refresh failed",
			statusCode: http.StatusServiceUnavailable,
			body:       "<html><body>503 Service Unavailable</body></html>",
			want:       "token refresh failed (status 503): Service Unavailable",
		},
		{
			name:       "B2C 429 JSON error",
			op:         "token refresh failed",
			statusCode: http.StatusTooManyRequests,
			body:       `{"error":"temporarily_unavailable","error_description":"Too many requests.\r\nCorrelation ID: 123\r\nTimestamp: 2026-12-13"}`,
			want:       "token refresh failed (status 429, temporarily_unavailable): Too many requests.",
		},
		{
			name:       "GraphQL 500 non-OAuth JSON",
			op:         "request failed",
			statusCode: http.StatusInternalServerError,
			body:       `{"error_id":"abc","trace":"stack"}`,
			want:       "request failed (status 500): Internal Server Error",
		},
		{
			name:       "GraphQL 502 plain text",
			op:         "request failed",
			statusCode: http.StatusBadGateway,
			body:       "bad gateway from upstream",
			want:       "request failed (status 502): bad gateway from upstream",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := formatHTTPError(tc.op, tc.statusCode, tc.body)
			require.Error(t, err)
			assert.False(t, errors.Is(err, ErrAuth))
			assert.Equal(t, tc.want, err.Error())
			assertCleanErrorMessage(t, err.Error())
		})
	}
}
