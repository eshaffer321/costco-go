package costco

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	maxErrorBodyBytes = 8 * 1024 // 8 KiB cap for HTTP error response body reads
	maxErrorDescRunes = 160      // max runes for plain-text fallback descriptions
	maxB2CDescRunes   = 256      // max runes for OAuth2/Azure AD B2C error_description
)

var b2cTrailerMarkers = []string{
	"correlation id:",
	"trace id:",
	"timestamp:",
}

// ErrAuth is a sentinel error returned when Costco authentication fails
// (missing tokens, missing refresh token, rejected token refresh, or HTTP 401/403).
var ErrAuth = errors.New("costco: authentication failed")

// AuthError describes an authentication failure returned by the Costco client.
// It unwraps to ErrAuth so callers can match with errors.Is(err, costco.ErrAuth)
// or inspect structured fields with errors.As(err, &authErr).
type AuthError struct {
	StatusCode  int    // HTTP status code (0 for local missing-token errors)
	Code        string // OAuth2 error code (e.g., "invalid_grant"), if present
	Description string // Concise single-line human-readable summary
}

// Error returns a concise, single-line description of the authentication failure.
func (e *AuthError) Error() string {
	if e == nil {
		return ErrAuth.Error()
	}
	return formatErrorSummary("authentication failed", e.StatusCode, e.Code, e.Description)
}

// Unwrap returns ErrAuth so errors.Is(err, costco.ErrAuth) matches any *AuthError.
func (e *AuthError) Unwrap() error {
	return ErrAuth
}

type oauthErrorResponse struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func readErrorBody(r io.Reader) string {
	if r == nil {
		return ""
	}
	data, _ := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	return string(data)
}

func isRefreshAuthStatus(statusCode int) bool {
	return statusCode >= http.StatusBadRequest &&
		statusCode < http.StatusInternalServerError &&
		statusCode != http.StatusTooManyRequests
}

func newHTTPAuthError(statusCode int, body string) *AuthError {
	code, desc, ok := parseOAuthError(body)
	if ok {
		return &AuthError{
			StatusCode:  statusCode,
			Code:        code,
			Description: desc,
		}
	}
	return &AuthError{
		StatusCode:  statusCode,
		Description: sanitizeFallbackBody(statusCode, body),
	}
}

func formatHTTPError(prefix string, statusCode int, body string) error {
	code, desc, ok := parseOAuthError(body)
	if !ok {
		desc = sanitizeFallbackBody(statusCode, body)
	}
	return errors.New(formatErrorSummary(prefix, statusCode, code, desc))
}

func formatErrorSummary(prefix string, statusCode int, code, description string) string {
	var meta string
	switch {
	case statusCode > 0 && code != "":
		meta = fmt.Sprintf(" (status %d, %s)", statusCode, code)
	case statusCode > 0:
		meta = fmt.Sprintf(" (status %d)", statusCode)
	case code != "":
		meta = fmt.Sprintf(" (%s)", code)
	}

	if description != "" {
		return prefix + meta + ": " + description
	}
	return prefix + meta
}

func parseOAuthError(body string) (code, description string, ok bool) {
	trimmed := strings.TrimSpace(body)
	if !strings.HasPrefix(trimmed, "{") {
		return "", "", false
	}

	var oauthErr oauthErrorResponse
	if err := json.Unmarshal([]byte(trimmed), &oauthErr); err != nil {
		return "", "", false
	}

	code = cleanText(oauthErr.Error, maxErrorDescRunes)
	description = cleanText(oauthErr.ErrorDescription, maxB2CDescRunes)
	if code == "" && description == "" {
		return "", "", false
	}
	return code, description, true
}

func sanitizeFallbackBody(statusCode int, body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" ||
		strings.HasPrefix(trimmed, "{") ||
		strings.HasPrefix(trimmed, "[") ||
		strings.HasPrefix(trimmed, "<") {
		return http.StatusText(statusCode)
	}

	if cleaned := cleanText(trimmed, maxErrorDescRunes); cleaned != "" {
		return cleaned
	}
	return http.StatusText(statusCode)
}

func cleanText(raw string, maxRunes int) string {
	line := firstNonEmptyLine(raw)
	if line == "" {
		return ""
	}
	line = strings.Join(strings.Fields(line), " ")
	line = stripB2CTrailers(line)
	if line == "" || strings.ContainsAny(line, "{}<") || isStructuredJSONArray(raw, line) {
		return ""
	}
	return truncateRunes(line, maxRunes)
}

func isStructuredJSONArray(raw, line string) bool {
	if !strings.HasPrefix(line, "[") {
		return false
	}
	return json.Valid([]byte(line)) || json.Valid([]byte(strings.TrimSpace(raw)))
}

func firstNonEmptyLine(s string) string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func stripB2CTrailers(s string) string {
	cut := len(s)
	for _, marker := range b2cTrailerMarkers {
		if idx := indexASCIIFold(s, marker); idx >= 0 && idx < cut {
			cut = idx
		}
	}
	return strings.TrimSpace(s[:cut])
}

func indexASCIIFold(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 || len(s) < n {
		return -1
	}
	for i := 0; i <= len(s)-n; i++ {
		match := true
		for j := 0; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}
