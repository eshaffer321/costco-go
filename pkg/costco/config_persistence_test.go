package costco

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSaveAndLoadConfig(t *testing.T) {
	// Use a temporary test directory
	tempDir := t.TempDir()
	os.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)
	defer os.Unsetenv("COSTCO_TEST_CONFIG_PATH")

	// Test SaveConfig
	config := &StoredConfig{
		WarehouseNumber: "847",
	}

	err := SaveConfig(config)
	require.NoError(t, err)

	// Verify file was created with correct permissions
	configPath := filepath.Join(tempDir, configFile)
	info, err := os.Stat(configPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())

	// Test LoadConfig
	loadedConfig, err := LoadConfig()
	require.NoError(t, err)
	require.NotNil(t, loadedConfig)
	assert.Equal(t, "847", loadedConfig.WarehouseNumber)
}

func TestLoadConfig_NotExists(t *testing.T) {
	// Use a temporary test directory
	tempDir := t.TempDir()
	os.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)
	defer os.Unsetenv("COSTCO_TEST_CONFIG_PATH")

	// Load config when file doesn't exist
	config, err := LoadConfig()
	require.NoError(t, err)
	assert.Nil(t, config)
}

func TestSaveAndLoadTokens(t *testing.T) {
	// Use a temporary test directory
	tempDir := t.TempDir()
	os.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)
	defer os.Unsetenv("COSTCO_TEST_CONFIG_PATH")

	// Test SaveTokens
	expiry := time.Now().Add(1 * time.Hour)
	refreshExpiry := time.Now().Add(30 * 24 * time.Hour)
	tokens := &StoredTokens{
		IDToken:               "test-id-token",
		RefreshToken:          "test-refresh-token",
		TokenExpiry:           expiry,
		RefreshTokenExpiresAt: refreshExpiry,
	}

	err := SaveTokens(tokens)
	require.NoError(t, err)

	// Verify file was created with correct permissions
	tokenPath := filepath.Join(tempDir, tokenFile)
	info, err := os.Stat(tokenPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())

	// Verify UpdatedAt was set
	assert.False(t, tokens.UpdatedAt.IsZero())

	// Test LoadTokens
	loadedTokens, err := LoadTokens()
	require.NoError(t, err)
	require.NotNil(t, loadedTokens)
	assert.Equal(t, "test-id-token", loadedTokens.IDToken)
	assert.Equal(t, "test-refresh-token", loadedTokens.RefreshToken)
	assert.WithinDuration(t, expiry, loadedTokens.TokenExpiry, time.Second)
	assert.WithinDuration(t, refreshExpiry, loadedTokens.RefreshTokenExpiresAt, time.Second)
	assert.False(t, loadedTokens.UpdatedAt.IsZero())
}

func TestLoadTokens_NotExists(t *testing.T) {
	// Use a temporary test directory
	tempDir := t.TempDir()
	os.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)
	defer os.Unsetenv("COSTCO_TEST_CONFIG_PATH")

	// Load tokens when file doesn't exist
	tokens, err := LoadTokens()
	require.NoError(t, err)
	assert.Nil(t, tokens)
}

func TestClearTokens(t *testing.T) {
	// Use a temporary test directory
	tempDir := t.TempDir()
	os.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)
	defer os.Unsetenv("COSTCO_TEST_CONFIG_PATH")

	// First save some tokens
	tokens := &StoredTokens{
		IDToken:               "test-token",
		RefreshToken:          "test-refresh",
		TokenExpiry:           time.Now().Add(1 * time.Hour),
		RefreshTokenExpiresAt: time.Now().Add(30 * 24 * time.Hour),
	}
	err := SaveTokens(tokens)
	require.NoError(t, err)

	// Verify file exists
	tokenPath := filepath.Join(tempDir, tokenFile)
	_, err = os.Stat(tokenPath)
	require.NoError(t, err)

	// Clear tokens
	err = ClearTokens()
	require.NoError(t, err)

	// Verify file is deleted
	_, err = os.Stat(tokenPath)
	assert.True(t, os.IsNotExist(err))

	// Clearing again should not error
	err = ClearTokens()
	require.NoError(t, err)
}

func TestGetConfigInfo(t *testing.T) {
	// Use a temporary test directory
	tempDir := t.TempDir()
	os.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)
	defer os.Unsetenv("COSTCO_TEST_CONFIG_PATH")

	// Test with no files
	info := GetConfigInfo()
	assert.Contains(t, info, tempDir)
	assert.Contains(t, info, "not found")

	// Create config file
	config := &StoredConfig{
		WarehouseNumber: "847",
	}
	err := SaveConfig(config)
	require.NoError(t, err)

	// Test with config file only
	info = GetConfigInfo()
	assert.Contains(t, info, tempDir)
	assert.Contains(t, info, "config.json (exists)")
	assert.Contains(t, info, "tokens.json (not found)")

	// Create token file with valid token
	tokens := &StoredTokens{
		IDToken:               "test-token",
		RefreshToken:          "test-refresh",
		TokenExpiry:           time.Now().Add(1 * time.Hour),
		RefreshTokenExpiresAt: time.Now().Add(30 * 24 * time.Hour),
	}
	err = SaveTokens(tokens)
	require.NoError(t, err)

	// Test with both files
	info = GetConfigInfo()
	assert.Contains(t, info, tempDir)
	assert.Contains(t, info, "config.json (exists)")
	assert.Contains(t, info, "tokens.json (exists)")
	assert.Contains(t, info, "Token valid until:")
	assert.Contains(t, info, "Last updated:")

	// Create expired token
	expiredTokens := &StoredTokens{
		IDToken:               "expired-token",
		RefreshToken:          "test-refresh",
		TokenExpiry:           time.Now().Add(-1 * time.Hour), // Expired
		RefreshTokenExpiresAt: time.Now().Add(30 * 24 * time.Hour),
	}
	err = SaveTokens(expiredTokens)
	require.NoError(t, err)

	// Test with expired token
	info = GetConfigInfo()
	assert.Contains(t, info, "Token expired, will refresh")
}

func TestLoadConfig_InvalidJSON(t *testing.T) {
	// Use a temporary test directory
	tempDir := t.TempDir()
	os.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)
	defer os.Unsetenv("COSTCO_TEST_CONFIG_PATH")

	// Create config dir and write invalid JSON
	err := ensureConfigDir()
	require.NoError(t, err)

	configPath := filepath.Join(tempDir, configFile)
	err = os.WriteFile(configPath, []byte("invalid json"), 0600)
	require.NoError(t, err)

	// Try to load - should error
	config, err := LoadConfig()
	assert.Error(t, err)
	assert.Nil(t, config)
}

func TestLoadTokens_InvalidJSON(t *testing.T) {
	// Use a temporary test directory
	tempDir := t.TempDir()
	os.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)
	defer os.Unsetenv("COSTCO_TEST_CONFIG_PATH")

	// Create config dir and write invalid JSON
	err := ensureConfigDir()
	require.NoError(t, err)

	tokenPath := filepath.Join(tempDir, tokenFile)
	err = os.WriteFile(tokenPath, []byte("invalid json"), 0600)
	require.NoError(t, err)

	// Try to load - should error
	tokens, err := LoadTokens()
	assert.Error(t, err)
	assert.Nil(t, tokens)
}

func TestLoadConfig_LegacyEmailFieldIgnored(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)

	configPath := filepath.Join(tempDir, configFile)
	legacyJSON := `{"email": "legacy@example.com", "warehouse_number": "123"}`
	require.NoError(t, os.WriteFile(configPath, []byte(legacyJSON), 0600))

	loadedConfig, err := LoadConfig()
	require.NoError(t, err)
	require.NotNil(t, loadedConfig)
	assert.Equal(t, "123", loadedConfig.WarehouseNumber)
}

func TestSaveConfig_OmitsEmailField(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", tempDir)

	err := SaveConfig(&StoredConfig{WarehouseNumber: "123"})
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(tempDir, configFile))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"email"`)
	assert.Contains(t, string(raw), `"warehouse_number": "123"`)
}

func TestDefaultConfigDir(t *testing.T) {
	t.Run("respects and cleans COSTCO_TEST_CONFIG_PATH while preserving meaningful whitespace", func(t *testing.T) {
		tempDir := t.TempDir()
		raw := filepath.Join(tempDir, "sub", "..", "account ")
		t.Setenv("COSTCO_TEST_CONFIG_PATH", raw)

		dir, err := DefaultConfigDir()
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(tempDir, "account "), dir)
	})

	t.Run("falls back to HOME/.costco when env var is empty or whitespace-only", func(t *testing.T) {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		want := filepath.Join(home, configDir)

		for _, envVal := range []string{"", "   \t\n "} {
			t.Setenv("COSTCO_TEST_CONFIG_PATH", envVal)

			dir, getErr := DefaultConfigDir()
			require.NoError(t, getErr)
			assert.Equal(t, want, dir)
		}
	})
}

func TestDirScopedConfigPersistence(t *testing.T) {
	defaultDir := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)

	dirA := filepath.Join(t.TempDir(), "nested", "acct-a")
	dirB := filepath.Join(t.TempDir(), "acct-b")

	// Not-found semantics return (nil, nil)
	cfg, err := LoadConfigFromDir(dirA)
	require.NoError(t, err)
	assert.Nil(t, cfg)

	// SaveConfigToDir creates nested dir with 0700 and file with 0600
	require.NoError(t, SaveConfigToDir(dirA, &StoredConfig{WarehouseNumber: "101"}))
	require.NoError(t, SaveConfigToDir(dirB, &StoredConfig{WarehouseNumber: "202"}))

	dirInfo, err := os.Stat(dirA)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0700), dirInfo.Mode().Perm())

	fileInfo, err := os.Stat(filepath.Join(dirA, configFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), fileInfo.Mode().Perm())

	// Each directory reads back only its own config
	loadedA, err := LoadConfigFromDir(dirA)
	require.NoError(t, err)
	require.NotNil(t, loadedA)
	assert.Equal(t, "101", loadedA.WarehouseNumber)

	loadedB, err := LoadConfigFromDir(dirB)
	require.NoError(t, err)
	require.NotNil(t, loadedB)
	assert.Equal(t, "202", loadedB.WarehouseNumber)

	// Default directory remains untouched
	defaultCfg, err := LoadConfig()
	require.NoError(t, err)
	assert.Nil(t, defaultCfg)
}

func TestDirScopedTokenPersistence(t *testing.T) {
	defaultDir := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)

	dirA := filepath.Join(t.TempDir(), "nested", "acct-a")
	dirB := filepath.Join(t.TempDir(), "acct-b")

	// Not-found semantics return (nil, nil)
	tok, err := LoadTokensFromDir(dirA)
	require.NoError(t, err)
	assert.Nil(t, tok)

	expiryA := time.Now().Add(1 * time.Hour)
	expiryB := time.Now().Add(2 * time.Hour)
	refreshExpiry := time.Now().Add(30 * 24 * time.Hour)

	tokensA := &StoredTokens{
		IDToken:               "id-token-a",
		RefreshToken:          "refresh-token-a",
		TokenExpiry:           expiryA,
		RefreshTokenExpiresAt: refreshExpiry,
	}
	tokensB := &StoredTokens{
		IDToken:               "id-token-b",
		RefreshToken:          "refresh-token-b",
		TokenExpiry:           expiryB,
		RefreshTokenExpiresAt: refreshExpiry,
	}

	require.NoError(t, SaveTokensToDir(dirA, tokensA))
	require.NoError(t, SaveTokensToDir(dirB, tokensB))
	assert.False(t, tokensA.UpdatedAt.IsZero())

	// Verify 0700 dir and 0600 file permissions
	dirInfo, err := os.Stat(dirA)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0700), dirInfo.Mode().Perm())

	fileInfo, err := os.Stat(filepath.Join(dirA, tokenFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), fileInfo.Mode().Perm())

	// Verify isolation
	loadedA, err := LoadTokensFromDir(dirA)
	require.NoError(t, err)
	require.NotNil(t, loadedA)
	assert.Equal(t, "id-token-a", loadedA.IDToken)
	assert.Equal(t, "refresh-token-a", loadedA.RefreshToken)

	loadedB, err := LoadTokensFromDir(dirB)
	require.NoError(t, err)
	require.NotNil(t, loadedB)
	assert.Equal(t, "id-token-b", loadedB.IDToken)
	assert.Equal(t, "refresh-token-b", loadedB.RefreshToken)

	// Default directory remains untouched
	defaultTok, err := LoadTokens()
	require.NoError(t, err)
	assert.Nil(t, defaultTok)

	// ClearTokensInDir removes only dirA's tokens
	require.NoError(t, ClearTokensInDir(dirA))
	clearedA, err := LoadTokensFromDir(dirA)
	require.NoError(t, err)
	assert.Nil(t, clearedA)

	stillB, err := LoadTokensFromDir(dirB)
	require.NoError(t, err)
	require.NotNil(t, stillB)
	assert.Equal(t, "id-token-b", stillB.IDToken)

	// Clearing again is idempotent
	require.NoError(t, ClearTokensInDir(dirA))
}

func TestGetConfigInfoForDir(t *testing.T) {
	defaultDir := t.TempDir()
	t.Setenv("COSTCO_TEST_CONFIG_PATH", defaultDir)

	// Seed default dir with expired token to ensure GetConfigInfoForDir does not read global tokens.
	require.NoError(t, SaveTokens(&StoredTokens{
		IDToken:               "global-expired",
		RefreshToken:          "global-refresh",
		TokenExpiry:           time.Now().Add(-1 * time.Hour),
		RefreshTokenExpiresAt: time.Now().Add(24 * time.Hour),
	}))

	customDir := filepath.Join(t.TempDir(), "spouse")

	// Empty dir reports not found
	info := GetConfigInfoForDir(customDir)
	assert.Contains(t, info, "Config directory: "+customDir)
	assert.Contains(t, info, filepath.Join(customDir, configFile)+" (not found)")
	assert.Contains(t, info, filepath.Join(customDir, tokenFile)+" (not found)")

	// Save valid config & tokens in customDir
	require.NoError(t, SaveConfigToDir(customDir, &StoredConfig{WarehouseNumber: "999"}))
	require.NoError(t, SaveTokensToDir(customDir, &StoredTokens{
		IDToken:               "custom-valid",
		RefreshToken:          "custom-refresh",
		TokenExpiry:           time.Now().Add(1 * time.Hour),
		RefreshTokenExpiresAt: time.Now().Add(24 * time.Hour),
	}))

	info = GetConfigInfoForDir(customDir)
	assert.Contains(t, info, filepath.Join(customDir, configFile)+" (exists)")
	assert.Contains(t, info, filepath.Join(customDir, tokenFile)+" (exists)")
	assert.Contains(t, info, "Token valid until:")
	assert.NotContains(t, info, "Token expired, will refresh")

	// Overwrite with expired token in customDir
	require.NoError(t, SaveTokensToDir(customDir, &StoredTokens{
		IDToken:               "custom-expired",
		RefreshToken:          "custom-refresh",
		TokenExpiry:           time.Now().Add(-1 * time.Hour),
		RefreshTokenExpiresAt: time.Now().Add(24 * time.Hour),
	}))

	info = GetConfigInfoForDir(customDir)
	assert.Contains(t, info, "Token expired, will refresh")

	// Empty dir argument returns error message rather than reading CWD
	emptyInfo := GetConfigInfoForDir("   ")
	assert.Contains(t, emptyInfo, "Error getting config path:")
}

func TestDirScopedPersistence_ValidationErrors(t *testing.T) {
	t.Run("empty or whitespace dir is rejected", func(t *testing.T) {
		for _, dir := range []string{"", "   ", "\t\n"} {
			_, err := LoadConfigFromDir(dir)
			assert.Error(t, err)

			err = SaveConfigToDir(dir, &StoredConfig{WarehouseNumber: "847"})
			assert.Error(t, err)

			_, err = LoadTokensFromDir(dir)
			assert.Error(t, err)

			err = SaveTokensToDir(dir, &StoredTokens{IDToken: "tok"})
			assert.Error(t, err)

			err = ClearTokensInDir(dir)
			assert.Error(t, err)
		}
	})

	t.Run("nil config or tokens is rejected", func(t *testing.T) {
		dir := t.TempDir()
		assert.Error(t, SaveConfigToDir(dir, nil))
		assert.Error(t, SaveTokensToDir(dir, nil))
	})

	t.Run("invalid JSON returns error", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, configFile), []byte("{"), 0600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, tokenFile), []byte("{"), 0600))

		cfg, err := LoadConfigFromDir(dir)
		assert.Error(t, err)
		assert.Nil(t, cfg)

		tok, err := LoadTokensFromDir(dir)
		assert.Error(t, err)
		assert.Nil(t, tok)
	})

	t.Run("filesystem errors propagate and clean up temp files", func(t *testing.T) {
		// Blocking regular file where a directory is expected
		blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
		require.NoError(t, os.WriteFile(blockingFile, []byte("x"), 0600))
		assert.Error(t, SaveConfigToDir(blockingFile, &StoredConfig{WarehouseNumber: "847"}))
		assert.Error(t, SaveTokensToDir(blockingFile, &StoredTokens{IDToken: "tok"}))

		// Non-empty directory at target filename causes ReadFile, Rename, and Remove to fail
		dir := t.TempDir()
		cfgAsDir := filepath.Join(dir, configFile)
		tokAsDir := filepath.Join(dir, tokenFile)
		require.NoError(t, os.Mkdir(cfgAsDir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(cfgAsDir, "child"), []byte("1"), 0600))
		require.NoError(t, os.Mkdir(tokAsDir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(tokAsDir, "child"), []byte("1"), 0600))

		_, err := LoadConfigFromDir(dir)
		assert.Error(t, err)
		_, err = LoadTokensFromDir(dir)
		assert.Error(t, err)
		assert.Error(t, ClearTokensInDir(dir))
		assert.Error(t, SaveConfigToDir(dir, &StoredConfig{WarehouseNumber: "847"}))
		assert.Error(t, SaveTokensToDir(dir, &StoredTokens{IDToken: "tok"}))

		// Verify no orphaned temp files remain after failed atomic writes
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 2, "only the pre-existing config.json and tokens.json directories should exist")
	})
}
