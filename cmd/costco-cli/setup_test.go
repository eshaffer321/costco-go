package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eshaffer321/costco-go/pkg/costco"
)

type errReader struct {
	err error
}

func (e errReader) Read(_ []byte) (int, error) {
	return 0, e.err
}

func TestSetupCredentialsWithIO(t *testing.T) {
	t.Run("fresh setup defaults to DefaultWarehouse without prompting for email", func(t *testing.T) {
		dir := withTempConfig(t)

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: dir}, strings.NewReader("\n"), &out)
		require.NoError(t, err)

		output := out.String()
		assert.NotContains(t, strings.ToLower(output), "email")
		assert.Contains(t, output, "Warehouse Number ["+costco.DefaultWarehouse+"]: ")
		assert.Contains(t, output, dir)
		assert.Contains(t, output, filepath.Join(dir, "config.json"))
		assert.NotContains(t, output, "~/.costco/")

		saved, err := costco.LoadConfigFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, costco.DefaultWarehouse, saved.WarehouseNumber)

		raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
		require.NoError(t, err)
		assert.NotContains(t, string(raw), `"email"`)
	})

	t.Run("fresh setup saves trimmed explicit warehouse number", func(t *testing.T) {
		dir := withTempConfig(t)

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: dir}, strings.NewReader("  123  \n"), &out)
		require.NoError(t, err)

		saved, err := costco.LoadConfigFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, "123", saved.WarehouseNumber)
	})

	t.Run("named account setup prints account path and account import hint", func(t *testing.T) {
		defaultDir := withTempConfig(t)
		accountDir := filepath.Join(defaultDir, "accounts", "spouse")

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: accountDir, account: "spouse"}, strings.NewReader("999\n"), &out)
		require.NoError(t, err)

		output := out.String()
		assert.Contains(t, output, accountDir)
		assert.Contains(t, output, filepath.Join(accountDir, "config.json"))
		assert.Contains(t, output, "costco-cli -account spouse -cmd import-token")

		saved, err := costco.LoadConfigFromDir(accountDir)
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, "999", saved.WarehouseNumber)

		defaultCfg, err := costco.LoadConfigFromDir(defaultDir)
		require.NoError(t, err)
		assert.Nil(t, defaultCfg)
	})

	t.Run("existing config preserves warehouse number on empty input", func(t *testing.T) {
		dir := withTempConfig(t)
		require.NoError(t, costco.SaveConfigToDir(dir, &costco.StoredConfig{WarehouseNumber: "555"}))

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: dir}, strings.NewReader("\n"), &out)
		require.NoError(t, err)

		assert.Contains(t, out.String(), "Warehouse Number [555]: ")
		assert.NotContains(t, strings.ToLower(out.String()), "email")

		saved, err := costco.LoadConfigFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, "555", saved.WarehouseNumber)
	})

	t.Run("legacy config with email loads cleanly and re-saves without email", func(t *testing.T) {
		dir := withTempConfig(t)

		require.NoError(t, os.MkdirAll(dir, 0700))
		configPath := filepath.Join(dir, "config.json")
		require.NoError(t, os.WriteFile(configPath, []byte(`{"email": "legacy@example.com", "warehouse_number": "321"}`), 0600))

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: dir}, strings.NewReader("\n"), &out)
		require.NoError(t, err)

		assert.Contains(t, out.String(), "Warehouse Number [321]: ")
		// Strip the temp directory path (which contains the subtest name) before checking for email prompts.
		assert.NotContains(t, strings.ToLower(strings.ReplaceAll(out.String(), dir, "")), "email")

		saved, err := costco.LoadConfigFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, "321", saved.WarehouseNumber)

		raw, err := os.ReadFile(configPath)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), `"email"`)
	})

	t.Run("existing whitespace-only warehouse falls back to DefaultWarehouse", func(t *testing.T) {
		dir := withTempConfig(t)
		require.NoError(t, costco.SaveConfigToDir(dir, &costco.StoredConfig{WarehouseNumber: "   "}))

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: dir}, strings.NewReader("\n"), &out)
		require.NoError(t, err)

		assert.Contains(t, out.String(), "Warehouse Number ["+costco.DefaultWarehouse+"]: ")

		saved, err := costco.LoadConfigFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, costco.DefaultWarehouse, saved.WarehouseNumber)
	})

	t.Run("EOF without trailing newline preserves entered warehouse", func(t *testing.T) {
		dir := withTempConfig(t)

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: dir}, strings.NewReader("421"), &out)
		require.NoError(t, err)

		saved, err := costco.LoadConfigFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, "421", saved.WarehouseNumber)
	})

	t.Run("stdin read error is returned", func(t *testing.T) {
		dir := withTempConfig(t)

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: dir}, errReader{err: errors.New("broken pipe")}, &out)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "broken pipe")
	})

	t.Run("save config error is returned", func(t *testing.T) {
		blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
		require.NoError(t, os.WriteFile(blockingFile, []byte("x"), 0600))

		var out bytes.Buffer
		err := setupCredentialsWithIO(cliTarget{configDir: blockingFile}, strings.NewReader("123\n"), &out)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to save config")
	})
}
