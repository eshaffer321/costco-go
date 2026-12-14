# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.6.0] - 2026-12-14

### Added
- **Per-client `Config.ConfigDir` for multi-login support**: Added `ConfigDir string` to `costco.Config` (`pkg/costco/options.go`) and stored the resolved config directory on `Client` (`pkg/costco/client.go`). When empty or whitespace-only, `NewClient` preserves the existing `COSTCO_TEST_CONFIG_PATH` / `~/.costco` resolution. Token initialization and automatic refresh now read from and write back exclusively to the client's resolved directory via `LoadTokensFromDir` / `SaveTokensToDir`, enabling concurrent `Client` instances for separate Costco logins without clobbering `~/.costco/tokens.json`.
- **Directory-scoped persistence helpers**: Exported `DefaultConfigDir`, `LoadConfigFromDir`, `SaveConfigToDir`, `LoadTokensFromDir`, `SaveTokensToDir`, `ClearTokensInDir`, and `GetConfigInfoForDir` in `pkg/costco/config.go` with `0700` directory / `0600` atomic file writes and `(nil, nil)` not-found semantics. Existing global helpers (`LoadConfig`, `SaveConfig`, `LoadTokens`, `SaveTokens`, `ClearTokens`, `GetConfigInfo`) remain unchanged and delegate to the dir-scoped helpers.
- **CLI `-account` and `-config-dir` flags**: Added `-account <name>` (strictly validated against `^[a-zA-Z0-9_-]+$` to prevent path traversal, resolving to `~/.costco/accounts/<name>`) and `-config-dir <dir>` (mutually exclusive with `-account`) to `cmd/costco-cli` across `setup`, `import-token`, `info`, and API commands (`orders`, `receipts`, `receipt-detail`).

### Changed
- **Actual target paths in CLI output and hints**: Updated `costco-cli` `setup`, `import-token`, missing-config/token checks, and auth remediation hints to display the resolved config/token paths and preserve `-account` / `-config-dir` flags instead of printing hardcoded `~/.costco/...` strings.

[0.6.0]: https://github.com/eshaffer321/costco-go/compare/v0.5.0...v0.6.0

## [0.5.0] - 2026-12-13

### Removed
- **Breaking: Removed unused `Config.Email` and `StoredConfig.Email` fields**: Dropped the unread `Email` field from `costco.Config` and `costco.StoredConfig` (`pkg/costco/options.go`) and stopped prompting for email in `costco-cli -cmd setup` (`cmd/costco-cli/setup.go`). Existing `~/.costco/config.json` files containing a legacy `"email"` JSON key continue to load without error (unknown fields are ignored by `encoding/json`).

### Fixed
- **Applied `DefaultWarehouse` (`"847"`) default**: `NewClient` (`pkg/costco/client.go`) now trims `Config.WarehouseNumber` and defaults empty or whitespace-only values to `DefaultWarehouse` (`"847"`), so GraphQL requests such as `GetOnlineOrders` no longer send `""` when `WarehouseNumber` is omitted. Updated `cmd/costco-cli/setup.go` to use `costco.DefaultWarehouse` instead of a hardcoded `"847"` literal.

[0.5.0]: https://github.com/eshaffer321/costco-go/compare/v0.4.3...v0.5.0

## [0.4.3] - 2026-12-13

### Fixed
- **Thread-safe & context-aware token refresh**: Deduplicated concurrent expired-token refreshes in `pkg/costco/client.go` with an in-flight singleflight coordinator (`refreshCall`) so concurrent callers trigger a single HTTP refresh request and share the result, eliminated the unlocked read data race on `c.tokenExpiry` during refresh logging and persistence, serialized memory/disk token updates with `saveMu`, and propagated caller context into refresh requests via `http.NewRequestWithContext` with reference-counted waiter cancellation.

[0.4.3]: https://github.com/eshaffer321/costco-go/compare/v0.4.2...v0.4.3

## [0.4.2] - 2026-12-13

### Fixed
- **CLI Separator Lines & Date Flag Validation**: Replaced `"=" + string(make([]byte, 80))` (which printed 80 NUL bytes) in `cmd/costco-cli` orders, receipts, and receipt-detail output with `strings.Repeat("=", 80)`. Added strict `YYYY-MM-DD` validation for `-start` and `-end` flags before config/token checks so malformed or explicitly empty dates (e.g. `2025-1-5`, `-start=`) fail fast and exit non-zero with an error naming the offending flag instead of silently defaulting to the zero time (`1/01/1`).

[0.4.2]: https://github.com/eshaffer321/costco-go/compare/v0.4.1...v0.4.2

## [0.4.1] - 2026-12-13

### Fixed
- **Deterministic `NetDiscounts` candidate matching**: Replaced Go map iteration over `byDesc` in the substring and word-overlap fallback steps of `NetDiscounts` (`pkg/costco/receipts.go`) with a receipt-ordered slice scan (`nettedDescs`), and preserved the first receipt-order occurrence in `byNumber`/`byDesc` for duplicate items, so ambiguous discounts and word-overlap ties deterministically apply to the first matching item in receipt order.

[0.4.1]: https://github.com/eshaffer321/costco-go/compare/v0.4.0...v0.4.1

## [0.4.0] - 2026-12-13

### Added
- **Typed Authentication Errors (`ErrAuth`, `*AuthError`)**: Exported sentinel `ErrAuth` and structured `*AuthError` (`StatusCode`, `Code`, `Description`, `Unwrap() error`) in `pkg/costco/errors.go` for missing tokens, missing refresh tokens, rejected token refreshes (`4xx` excluding `429`), and GraphQL HTTP `401`/`403` responses, allowing callers to classify auth failures via `errors.Is` / `errors.As` while keeping `429`, `5xx`, network, and decode errors non-`ErrAuth`.

### Changed
- **Sanitized Library Auth Errors & CLI Hint Relocation**: Parsed Azure AD B2C OAuth2 error JSON into concise single-line descriptions (stripping `\r\n`, `Correlation ID`, `Timestamp`, `Trace ID`, raw JSON/HTML, and the duplicated `"token refresh failed:"` prefix), removed `costco-cli -cmd import-token` hints from `pkg/costco` errors, and moved the CLI remediation hint into `cmd/costco-cli` when `errors.Is(err, costco.ErrAuth)`.
- **Quiet Library Error Logging**: Downgraded all log-and-return `Error` calls in `pkg/costco/client.go` to `Debug` (logging status code and bounded raw response bodies only at `Debug`) so callers running with `WARN`-level loggers control error logging and presentation.

[0.4.0]: https://github.com/eshaffer321/costco-go/compare/v0.3.17...v0.4.0

## [0.3.17] - 2026-12-13

### Fixed
- **`GetReceipts` single-request execution and error-chain preservation**: Removed the speculative `receiptsWithCounts` array-format fallback in `pkg/costco/client.go`, which previously re-sent the GraphQL request on any error (HTTP 500/401, network errors, canceled contexts, malformed JSON, GraphQL errors, or failed token refresh) and discarded the error chain via `%v`. `GetReceipts` now executes a single GraphQL request and returns the wrapped error directly so `errors.Is` and `errors.As` work consistently (e.g., `context.Canceled`). Enabled `errorlint` in `.golangci.yml` to prevent `%v` error-wrapping regressions.

[0.3.17]: https://github.com/eshaffer321/costco-go/compare/v0.3.16...v0.3.17

## [0.3.16] - 2026-12-09

### Fixed
- **OAuth B2C Policy Update & Dynamic Resolution**: Updated the default `TokenEndpoint` from B2C policy `b2c_1a_sso_wcs_signup_signin_209` to `b2c_1a_sso_wcs_signup_signin_221` to fix `AADB2C90088` token refresh failures. Token refresh now also derives the issuing B2C policy dynamically from the `id_token`'s `tfp` or `acr` claim (strictly validated against Azure AD B2C policy identifiers, falling back to `TokenEndpoint`), keeping existing `_209` tokens working and automatically following future Costco policy bumps.

[0.3.16]: https://github.com/eshaffer321/costco-go/compare/v0.3.15...v0.3.16

## [0.3.15] - 2026-12-04

### Fixed
- **`NetDiscounts` & `GetParentItemNumber` support for `/ MULTIPLE` and `FrenchItemDescription1`**: Costco multi-SKU instant savings coupons emit `"/ MULTIPLE"` in `ItemDescription01` while placing the purchased parent item number (e.g., `"/2054962"`) in `FrenchItemDescription1`. `GetParentItemNumber` now falls back to numeric item references in `FrenchItemDescription1`, and `NetDiscounts` matches `FrenchItemDescription1` by item number before description fallbacks, guards `"/ MULTIPLE"` against false description matches, and falls back to the immediately preceding same-department item when `FrenchItemDescription1` is absent.

[0.3.15]: https://github.com/eshaffer321/costco-go/compare/v0.3.14...v0.3.15

## [0.3.14] - 2026-11-30

### Changed
- **Quieter default `Warn` logging**: Downgraded three non-actionable diagnostic messages in `pkg/costco/client.go` (`"token expiring soon"`, `"OBJECT FORMAT FAILED - attempting ARRAY format fallback"`, and `"ARRAY FALLBACK SUCCEEDED!..."`) from `Warn` to `Debug` so downstream CLI consumers running at default `WARN` level only see actionable warnings.

[0.3.14]: https://github.com/eshaffer321/costco-go/compare/v0.3.13...v0.3.14

## [0.3.13] - 2026-09-21

### Fixed
- **`import-token` reliability**: Pasting the token JSON directly into the terminal and pressing Ctrl+D was unreliable across terminal emulators (bracketed paste, large payloads, etc.). When stdin is a terminal, `import-token` now opens `$EDITOR` (falling back to `vi`) on a temp file for pasting instead.

### Added
- **`-token-file` flag**: `costco-cli -cmd import-token -token-file path/to/token.json` imports token JSON straight from a file, bypassing both the editor and terminal paste. Piping via stdin (`cat token.json | costco-cli -cmd import-token`) continues to work as before.

[0.3.13]: https://github.com/eshaffer321/costco-go/compare/v0.3.12...v0.3.13

## [0.3.12] - 2026-08-17

### Fixed
- **CI**: Fixed failing tests that relied on the removed password-grant auth flow by pre-seeding a valid token on the test `Client` instead of hitting the token endpoint.
- **Formatting**: Removed a stray blank line in `client.go` that failed `gofmt`/lint checks.
- **Dependencies**: Ran `go mod tidy` to drop the unused `golang.org/x/term` (and its indirect `golang.org/x/sys`) dependency, which was failing the `go.mod`/`go.sum` tidiness check in CI.

[0.3.12]: https://github.com/eshaffer321/costco-go/compare/v0.3.11...v0.3.12

## [0.3.11] - 2026-06-20

### Fixed
- **OAuth B2C Policy Update**: Updated token endpoint from B2C policy `201` to `209` to match Costco's current authentication setup.
- **Token Refresh**: Removed unsupported `scope` parameter from refresh token requests, which was causing `AADB2C90117` errors. The `refresh_token` grant type should only include `grant_type`, `client_id`, and `refresh_token`.
- **Password Grant Removal**: Removed password-based authentication entirely. OAuth2 password grant no longer works with Costco's current setup. Users must use token import from browser: `costco-cli -cmd import-token`.

[0.3.11]: https://github.com/eshaffer321/costco-go/compare/v0.3.10...v0.3.11

## [0.3.10] - 2026-05-27

### Fixed
- **`NetDiscounts` word-overlap fallback**: Added a fourth matching strategy for cases where a coupon references a parent by a generic category name that shares no substring with the branded product description. For example, a coupon with `/AAA BATTERY` now correctly matches an item described as `DURACELL AAA` via the shared token `AAA`. Words shorter than 3 characters are excluded to avoid false positives. When multiple candidates share words with the coupon reference, the item with the most words in common is chosen.

[0.3.10]: https://github.com/eshaffer321/costco-go/compare/v0.3.9...v0.3.10

## [0.3.9] - 2026-05-26

### Added
- **`NetDiscounts(items []ReceiptItem) ([]ReceiptItem, []ReceiptItem)`**: New exported utility function that applies Costco discount line items to their parent items using a three-level matching strategy: (1) exact item-number match, (2) exact description match (case-insensitive), (3) substring/contains match. Returns the netted regular items and any orphaned discounts that could not be matched. Fixes the case where a coupon references a parent by a partial description token (e.g. `/AAA BATTERY`) that does not exactly match the parent's full description (e.g. `AA/AAA BATTERY`).

[0.3.9]: https://github.com/eshaffer321/costco-go/compare/v0.3.8...v0.3.9

## [0.3.8] - 2026-04-23

### Added
- **`costco-cli -cmd import-token`**: New CLI command to bootstrap authentication by pasting the JSON response from the Costco token endpoint. Eliminates the need to manually edit `~/.costco/tokens.json`. See README for instructions.
- **`ImportTokenResponse()`**: New exported library function that converts a `TokenResponse` into `StoredTokens`, parsing the JWT expiry and calculating refresh token expiry from `refresh_token_expires_in`.

[0.3.8]: https://github.com/eshaffer321/costco-go/compare/v0.3.7...v0.3.8

## [0.3.7] - 2026-04-23

### Fixed
- **Version Drift**: Sync `constants.go` and `README.md` badge to `0.3.7` — both were missed during the `v0.3.6` re-tag and still reported `0.3.5`.
- **go.mod**: Promoted `golang.org/x/term` from indirect to direct dependency.

### Added
- **CI Version Gate**: New `version-consistency` CI job that fails if `constants.go`, `CHANGELOG.md`, and the `README.md` badge don't all report the same version, preventing this class of drift in the future.

[0.3.7]: https://github.com/eshaffer321/costco-go/compare/v0.3.6...v0.3.7

## [0.3.6] - 2026-04-23

### Fixed
- **Module Checksum**: Re-tagged to resolve a `go.sum` checksum mismatch caused by a force-push to the `v0.3.5` tag. No code changes from v0.3.5.

[0.3.6]: https://github.com/eshaffer321/costco-go/compare/v0.3.5...v0.3.6

## [0.3.5] - 2026-03-16

### Fixed
- **Token Refresh Authentication**: Updated Azure AD B2C policy version from `184` to `201` to match Costco's current authentication policy. This fixes token refresh failures that occurred after Costco updated their authentication infrastructure.

[0.3.5]: https://github.com/eshaffer321/costco-go/compare/v0.3.3...v0.3.5

## [0.3.3] - 2025-12-07

### Fixed
- **Token Refresh Authentication**: Updated Azure AD B2C policy version from `157` to `184` to match Costco's current authentication policy. This fixes token refresh failures that occurred after Costco updated their authentication infrastructure.

[0.3.3]: https://github.com/eshaffer321/costco-go/compare/v0.3.2...v0.3.3

## [0.3.2] - 2025-11-17

### Added
- **Comprehensive Test Coverage**: Significantly increased test coverage from 62.8% to 82.8%
  - Added integration tests for analytics functions (`GetItemHistory`, `GetSpendingSummary`, `GetFrequentItems`) - now calling actual client methods instead of testing logic inline
  - Added comprehensive tests for config persistence functions (`SaveConfig`, `LoadConfig`, `SaveTokens`, `LoadTokens`, `ClearTokens`, `GetConfigInfo`)
  - New test file `config_persistence_test.go` with 11 test cases covering config file operations, token management, and edge cases
  - Tests now cover file permissions, JSON validation, non-existent files, and expired tokens

### Changed
- **Improved Test Quality**: Rewrote existing analytics tests to call actual client methods, ensuring real-world usage patterns are tested

[0.3.2]: https://github.com/eshaffer321/costco-go/compare/v0.3.1...v0.3.2

## [0.3.1] - 2025-10-24

### Fixed
- **GetParentItemNumber() Whitespace Handling**: Fixed bug where `GetParentItemNumber()` returned item numbers with leading/trailing whitespace when Costco's API includes spaces after the slash (e.g., "/ 1857091"). The method now trims whitespace, making item numbers usable for direct lookups without additional processing by consumers.

### Added
- Test coverage for discount items with whitespace variations in descriptions

[0.3.1]: https://github.com/eshaffer321/costco-go/compare/v0.3.0...v0.3.1

## [0.3.0] - 2025-10-23

### Added
- **Discount Line Item Helpers**: Added helper methods to identify and process discount line items in receipts
  - `ReceiptItem.IsDiscount()` - Returns true if the item is a discount/adjustment line item
  - `ReceiptItem.GetParentItemNumber()` - Returns the item number the discount applies to
- **Comprehensive Documentation**: Added "Handling Discount Line Items" section to README with:
  - Explanation of discount item characteristics
  - Distinction between discounts and returns
  - Real-world examples and use cases
  - Code examples for calculating net item amounts
- **Test Coverage**: Added comprehensive tests for discount helpers including:
  - Edge case testing (returns, empty descriptions, slash in middle of string)
  - Real-world data from actual Costco receipts
  - Workflow tests demonstrating practical usage patterns

### Fixed
- Clarified that discount amounts are already factored into receipt subtotals to prevent double-counting in consuming applications

[0.3.0]: https://github.com/eshaffer321/costco-go/compare/v0.2.0...v0.3.0

## [0.2.0] - 2025-10-20

### Added
- **New Named Types**: Replaced anonymous struct return types with proper named types for better usability:
  - `ItemPurchase` - for `GetItemHistory()` results
  - `SpendingByDepartment` - for `GetSpendingSummary()` results
  - `FrequentItem` - for `GetFrequentItems()` results
- **Client Interface**: Added `CostcoClient` interface for better testability and mocking support
- **Comprehensive Godoc**: Added detailed documentation to all exported types and functions with examples
- **Domain-Specific Files**: Organized types into logical domain files:
  - `orders.go` - Order-related types
  - `receipts.go` - Receipt-related types
  - `analytics.go` - Analytics types
  - `options.go` - Configuration types
  - `graphql.go` - GraphQL types
  - `interface.go` - Client interface definition
- **Migration Guide**: Added `MIGRATION_v0.2.0.md` with comprehensive upgrade instructions for AI agents
- **Audit Documentation**: Added `AUDIT.md` with detailed codebase analysis and recommendations

### Changed
- **Breaking**: `GetItemHistory()` now returns `[]ItemPurchase` instead of anonymous struct
- **Breaking**: `GetSpendingSummary()` now returns `map[int]SpendingByDepartment` instead of anonymous struct
- **Breaking**: `GetFrequentItems()` now returns `[]FrequentItem` instead of anonymous struct
- **File Organization**: Split `types.go` into domain-specific files for better code organization
- **Performance**: Replaced O(n²) bubble sort with O(n log n) stdlib `sort.Slice` in `GetFrequentItems()`
- **Code Quality**: Removed duplicate type definitions between files

### Removed
- **Breaking**: Removed `types.go` (types moved to domain-specific files)
- Removed duplicate `TransactionWithItems` definition from `helpers.go` (now only in `analytics.go`)

### Improved
- Better code organization with clear separation of concerns
- Enhanced discoverability with logical type grouping
- Improved testability with interface-based design
- Better IDE autocomplete and documentation support
- Cleaner, more maintainable codebase structure

### Migration Notes
See `MIGRATION_v0.2.0.md` for detailed upgrade instructions. Key changes:
- Update code using `GetItemHistory()`, `GetSpendingSummary()`, or `GetFrequentItems()` to use new named types
- No changes needed for core API methods (`GetOnlineOrders`, `GetReceipts`, `GetReceiptDetail`)
- Import path remains unchanged in v0.2.0 (corrected to `github.com/eshaffer321/costco-go/pkg/costco` in v0.2.1)

[0.2.0]: https://github.com/eshaffer321/costco-go/compare/v0.1.1...v0.2.0

## [0.1.1] - 2025-10-19

### Fixed
- Improved receipt fetching logging to eliminate misleading ERROR logs during normal operation
- Optimized `GetReceipts()` fallback logic to try object format first (the format Costco API currently returns), reducing unnecessary failed attempts
- Added clear diagnostic logging with emojis to identify if array fallback is ever needed
- Reduced log noise by changing generic GraphQL decode errors to DEBUG level

[0.1.1]: https://github.com/eshaffer321/costco-go/compare/v0.1.0...v0.1.1

## [0.1.0] - 2025-10-19

### Added
- Initial release of Costco Go client library
- Authentication using Azure AD B2C OAuth2/OIDC flow
- Order history retrieval via GraphQL API
- Support for refresh tokens
- Structured logging with slog (silent by default using io.Discard)
- CLI tool for command-line usage
- Configurable warehouse selection
- Pagination support for order history

### Fixed
- Azure AD B2C authentication flow
- GraphQL array response handling
- Linting and formatting issues
- Test failures with structured logging

[0.1.0]: https://github.com/eshaffer321/costco-go/releases/tag/v0.1.0
