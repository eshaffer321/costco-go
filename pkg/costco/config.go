package costco

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Configuration and token persistence

const (
	configDir  = ".costco"
	configFile = "config.json"
	tokenFile  = "tokens.json"
)

// DefaultConfigDir returns the default directory used for Costco config and token files.
// It honors COSTCO_TEST_CONFIG_PATH when set, and otherwise resolves to ~/.costco.
func DefaultConfigDir() (string, error) {
	return getConfigPath()
}

func getConfigPath() (string, error) {
	// Allow overriding config path for testing
	if testPath := strings.TrimSpace(os.Getenv("COSTCO_TEST_CONFIG_PATH")); testPath != "" {
		return filepath.Clean(testPath), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, configDir), nil
}

func normalizeConfigDir(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", fmt.Errorf("config directory must not be empty")
	}
	return filepath.Clean(trimmed), nil
}

func ensureDir(dir string) error {
	return os.MkdirAll(dir, 0700) // Only user can read/write
}

func ensureConfigDir() error {
	configPath, err := getConfigPath()
	if err != nil {
		return err
	}
	return ensureDir(configPath)
}

func writePrivateFile(dir, filename string, data []byte) (retErr error) {
	if err := ensureDir(dir); err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(dir, "."+filename+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer func() {
		if retErr != nil {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err = tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err = tmpFile.Close(); err != nil {
		return err
	}

	return os.Rename(tmpPath, filepath.Join(dir, filename))
}

// SaveConfigToDir persists user configuration to disk at <dir>/config.json.
// The directory is created with 0700 permissions and the file with 0600 permissions.
func SaveConfigToDir(dir string, config *StoredConfig) error {
	configPath, err := normalizeConfigDir(dir)
	if err != nil {
		return err
	}
	if config == nil {
		return fmt.Errorf("config must not be nil")
	}

	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	return writePrivateFile(configPath, configFile, data)
}

// SaveConfig persists user configuration to disk at ~/.costco/config.json.
// The config file stores non-sensitive settings such as the default warehouse number.
// The file is created with 0600 permissions (user read/write only).
//
// Example:
//
//	config := &costco.StoredConfig{
//	    WarehouseNumber: "847",
//	}
//	err := costco.SaveConfig(config)
func SaveConfig(config *StoredConfig) error {
	configPath, err := getConfigPath()
	if err != nil {
		return err
	}
	return SaveConfigToDir(configPath, config)
}

// LoadConfigFromDir loads user configuration from <dir>/config.json.
// Returns (nil, nil) if the config file does not exist.
// Returns an error if dir is empty or the file exists but cannot be read or parsed.
func LoadConfigFromDir(dir string) (*StoredConfig, error) {
	configPath, err := normalizeConfigDir(dir)
	if err != nil {
		return nil, err
	}

	filePath := filepath.Join(configPath, configFile)
	data, err := os.ReadFile(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil // No config file yet
		}
		return nil, err
	}

	var config StoredConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}

	return &config, nil
}

// LoadConfig loads user configuration from ~/.costco/config.json.
// Returns nil if the config file doesn't exist (not an error).
// Returns an error only if the file exists but cannot be read or parsed.
//
// Example:
//
//	config, err := costco.LoadConfig()
//	if err != nil {
//	    return err
//	}
//	if config != nil {
//	    fmt.Printf("Warehouse: %s\n", config.WarehouseNumber)
//	}
func LoadConfig() (*StoredConfig, error) {
	configPath, err := getConfigPath()
	if err != nil {
		return nil, err
	}
	return LoadConfigFromDir(configPath)
}

// SaveTokensToDir persists authentication tokens to disk at <dir>/tokens.json.
// The directory is created with 0700 permissions and the file with 0600 permissions.
// The UpdatedAt timestamp is automatically set to the current time.
func SaveTokensToDir(dir string, tokens *StoredTokens) error {
	configPath, err := normalizeConfigDir(dir)
	if err != nil {
		return err
	}
	if tokens == nil {
		return fmt.Errorf("tokens must not be nil")
	}

	tokens.UpdatedAt = time.Now()

	data, err := json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return err
	}

	return writePrivateFile(configPath, tokenFile, data)
}

// SaveTokens persists authentication tokens to disk at ~/.costco/tokens.json.
// The token file is created with 0600 permissions (user read/write only) for security.
// This function is automatically called by the client after successful authentication
// or token refresh. The UpdatedAt timestamp is automatically set to the current time.
//
// Example:
//
//	tokens := &costco.StoredTokens{
//	    IDToken:      "eyJhbGc...",
//	    RefreshToken: "1//0g...",
//	    TokenExpiry:  time.Now().Add(1 * time.Hour),
//	}
//	err := costco.SaveTokens(tokens)
func SaveTokens(tokens *StoredTokens) error {
	configPath, err := getConfigPath()
	if err != nil {
		return err
	}
	return SaveTokensToDir(configPath, tokens)
}

// LoadTokensFromDir loads authentication tokens from <dir>/tokens.json.
// Returns (nil, nil) if the token file does not exist.
// Returns an error if dir is empty or the file exists but cannot be read or parsed.
func LoadTokensFromDir(dir string) (*StoredTokens, error) {
	configPath, err := normalizeConfigDir(dir)
	if err != nil {
		return nil, err
	}

	filePath := filepath.Join(configPath, tokenFile)
	data, err := os.ReadFile(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil // No tokens file yet
		}
		return nil, err
	}

	var tokens StoredTokens
	if err := json.Unmarshal(data, &tokens); err != nil {
		return nil, err
	}

	return &tokens, nil
}

// LoadTokens loads authentication tokens from ~/.costco/tokens.json.
// Returns nil if the token file doesn't exist (not an error).
// Returns an error only if the file exists but cannot be read or parsed.
// The client automatically calls this during initialization to restore saved tokens.
//
// Example:
//
//	tokens, err := costco.LoadTokens()
//	if err != nil {
//	    return err
//	}
//	if tokens != nil && time.Now().Before(tokens.TokenExpiry) {
//	    fmt.Println("Valid token found")
//	}
func LoadTokens() (*StoredTokens, error) {
	configPath, err := getConfigPath()
	if err != nil {
		return nil, err
	}
	return LoadTokensFromDir(configPath)
}

// ClearTokensInDir removes the saved token file from <dir>/tokens.json.
// Returns nil if the file does not exist (already cleared).
func ClearTokensInDir(dir string) error {
	configPath, err := normalizeConfigDir(dir)
	if err != nil {
		return err
	}

	filePath := filepath.Join(configPath, tokenFile)
	err = os.Remove(filePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ClearTokens removes the saved token file from ~/.costco/tokens.json.
// This is useful for forcing re-authentication or cleaning up after logout.
// Returns nil if the file doesn't exist (already cleared).
//
// Example:
//
//	err := costco.ClearTokens()
//	if err != nil {
//	    log.Printf("Failed to clear tokens: %v", err)
//	}
func ClearTokens() error {
	configPath, err := getConfigPath()
	if err != nil {
		return err
	}
	return ClearTokensInDir(configPath)
}

// GetConfigInfoForDir returns a human-readable summary of configuration state in dir.
// This includes the directory path, whether config and token files exist,
// token expiry status, and last update time.
func GetConfigInfoForDir(dir string) string {
	configPath, err := normalizeConfigDir(dir)
	if err != nil {
		return fmt.Sprintf("Error getting config path: %v", err)
	}

	info := fmt.Sprintf("Config directory: %s\n", configPath)

	// Check if config exists
	cfgPath := filepath.Join(configPath, configFile)
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		info += fmt.Sprintf("Config file: %s (exists)\n", cfgPath)
	} else {
		info += fmt.Sprintf("Config file: %s (not found)\n", cfgPath)
	}

	// Check if tokens exist
	tokPath := filepath.Join(configPath, tokenFile)
	if _, statErr := os.Stat(tokPath); statErr == nil {
		info += fmt.Sprintf("Token file: %s (exists)\n", tokPath)

		// Try to load and show token status
		if tokens, loadErr := LoadTokensFromDir(configPath); loadErr == nil && tokens != nil {
			if time.Now().Before(tokens.TokenExpiry) {
				info += fmt.Sprintf("  - Token valid until: %s\n", tokens.TokenExpiry.Format(time.RFC3339))
			} else {
				info += "  - Token expired, will refresh\n"
			}
			info += fmt.Sprintf("  - Last updated: %s\n", tokens.UpdatedAt.Format(time.RFC3339))
		}
	} else {
		info += fmt.Sprintf("Token file: %s (not found)\n", tokPath)
	}

	return info
}

// GetConfigInfo returns a human-readable summary of the current configuration state.
// This includes the config directory path, whether config and token files exist,
// token expiry status, and last update time. Useful for debugging and status checks.
//
// Example:
//
//	info := costco.GetConfigInfo()
//	fmt.Println(info)
//	// Output:
//	// Config directory: /Users/username/.costco
//	// Config file: /Users/username/.costco/config.json (exists)
//	// Token file: /Users/username/.costco/tokens.json (exists)
//	//   - Token valid until: 2025-10-20T15:30:00Z
//	//   - Last updated: 2025-10-20T14:30:00Z
func GetConfigInfo() string {
	configPath, err := getConfigPath()
	if err != nil {
		return fmt.Sprintf("Error getting config path: %v", err)
	}
	return GetConfigInfoForDir(configPath)
}
