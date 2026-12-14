package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildImportTestJWT(exp int64) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp)))
	return header + "." + payload + ".fakesignature"
}

func tokenJSON(t *testing.T, exp int64) string {
	t.Helper()
	return fmt.Sprintf(`{"id_token":%q,"refresh_token":"refresh-abc","refresh_token_expires_in":7776000}`,
		buildImportTestJWT(exp))
}

func withTempConfig(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), ".costco")
	t.Setenv("COSTCO_TEST_CONFIG_PATH", dir)
	return dir
}

func TestImportTokens_Success(t *testing.T) {
	configDir := withTempConfig(t)

	exp := time.Now().Add(15 * time.Minute).Unix()
	in := strings.NewReader(tokenJSON(t, exp))
	var out bytes.Buffer

	err := importTokens(in, configDir, &out)
	require.NoError(t, err)
	assert.Contains(t, out.String(), "✓ Tokens saved to "+filepath.Join(configDir, "tokens.json"))
	assert.NotContains(t, out.String(), "~/.costco/")
	assert.Contains(t, out.String(), "ID token valid until")
	assert.Contains(t, out.String(), "Refresh token valid until")
}

func TestImportTokens_InvalidJSON(t *testing.T) {
	configDir := withTempConfig(t)

	in := strings.NewReader("not json at all")
	var out bytes.Buffer

	err := importTokens(in, configDir, &out)
	assert.ErrorContains(t, err, "parsing JSON")
}

func TestImportTokens_MissingIDToken(t *testing.T) {
	configDir := withTempConfig(t)

	in := strings.NewReader(`{"refresh_token":"abc","refresh_token_expires_in":7776000}`)
	var out bytes.Buffer

	err := importTokens(in, configDir, &out)
	assert.ErrorContains(t, err, "id_token")
}

func TestImportTokens_MissingRefreshToken(t *testing.T) {
	configDir := withTempConfig(t)

	exp := time.Now().Add(15 * time.Minute).Unix()
	json := fmt.Sprintf(`{"id_token":%q,"refresh_token_expires_in":7776000}`, buildImportTestJWT(exp))
	in := strings.NewReader(json)
	var out bytes.Buffer

	err := importTokens(in, configDir, &out)
	assert.ErrorContains(t, err, "refresh_token")
}

func TestImportTokens_WritesToTargetDirOnly(t *testing.T) {
	defaultDir := withTempConfig(t)
	accountDir := filepath.Join(defaultDir, "accounts", "spouse")

	exp := time.Now().Add(15 * time.Minute).Unix()
	in := strings.NewReader(tokenJSON(t, exp))
	var out bytes.Buffer

	require.NoError(t, importTokens(in, accountDir, &out))
	_, err := os.Stat(filepath.Join(accountDir, "tokens.json"))
	assert.NoError(t, err, "tokens.json should exist in target dir after import")
	assert.Contains(t, out.String(), filepath.Join(accountDir, "tokens.json"))

	_, defaultErr := os.Stat(filepath.Join(defaultDir, "tokens.json"))
	assert.True(t, os.IsNotExist(defaultErr), "default tokens.json must remain untouched")
}

func TestEditTokenJSON_ReturnsFileContentsWrittenByEditor(t *testing.T) {
	exp := time.Now().Add(15 * time.Minute).Unix()
	want := tokenJSON(t, exp)

	fakeEditor := func(path string) error {
		return os.WriteFile(path, []byte(want), 0o600)
	}

	got, err := editTokenJSON(fakeEditor)
	require.NoError(t, err)
	assert.Equal(t, want, string(got))
}

func TestEditTokenJSON_PropagatesEditorError(t *testing.T) {
	fakeEditor := func(path string) error {
		return fmt.Errorf("boom")
	}

	_, err := editTokenJSON(fakeEditor)
	assert.ErrorContains(t, err, "boom")
}

func TestRunImportTokensFromFile_Success(t *testing.T) {
	defaultDir := withTempConfig(t)
	targetDir := filepath.Join(defaultDir, "accounts", "spouse")

	exp := time.Now().Add(15 * time.Minute).Unix()
	dir := t.TempDir()
	path := filepath.Join(dir, "token.json")
	require.NoError(t, os.WriteFile(path, []byte(tokenJSON(t, exp)), 0o600))

	var out bytes.Buffer
	err := runImportTokensFromFile(path, targetDir, &out)
	require.NoError(t, err)
	assert.Contains(t, out.String(), filepath.Join(targetDir, "tokens.json"))

	_, statErr := os.Stat(filepath.Join(targetDir, "tokens.json"))
	assert.NoError(t, statErr)

	_, defaultErr := os.Stat(filepath.Join(defaultDir, "tokens.json"))
	assert.True(t, os.IsNotExist(defaultErr))
}

func TestRunImportTokensFromFile_MissingFile(t *testing.T) {
	configDir := withTempConfig(t)

	var out bytes.Buffer
	err := runImportTokensFromFile(filepath.Join(t.TempDir(), "does-not-exist.json"), configDir, &out)
	assert.ErrorContains(t, err, "reading token file")
}

func TestRunImportTokensInteractive_Success(t *testing.T) {
	configDir := withTempConfig(t)

	exp := time.Now().Add(15 * time.Minute).Unix()
	want := tokenJSON(t, exp)
	fakeEdit := func(runEditor func(string) error) ([]byte, error) {
		return []byte(want), nil
	}

	var out bytes.Buffer
	waitIn := strings.NewReader("\n")

	err := runImportTokensInteractive(&out, waitIn, configDir, fakeEdit, nil)
	require.NoError(t, err)
	assert.Contains(t, out.String(), "Press Enter when you're ready to open the editor")
	assert.Contains(t, out.String(), "✓ Tokens saved to "+filepath.Join(configDir, "tokens.json"))
}

func TestRunImportTokensInteractive_EditError(t *testing.T) {
	configDir := withTempConfig(t)
	fakeEdit := func(runEditor func(string) error) ([]byte, error) {
		return nil, fmt.Errorf("editor blew up")
	}

	var out bytes.Buffer
	err := runImportTokensInteractive(&out, strings.NewReader("\n"), configDir, fakeEdit, nil)
	assert.ErrorContains(t, err, "editor blew up")
}

func TestRunEditorCmd_UsesEDITOR(t *testing.T) {
	scriptPath := filepath.Join(t.TempDir(), "fake-editor.sh")
	require.NoError(t, os.WriteFile(scriptPath, []byte("#!/bin/sh\necho 'edited-content' > \"$1\"\n"), 0o755))
	t.Setenv("EDITOR", scriptPath)

	targetPath := filepath.Join(t.TempDir(), "target.json")
	require.NoError(t, os.WriteFile(targetPath, nil, 0o600))

	require.NoError(t, runEditorCmd(targetPath))

	data, err := os.ReadFile(targetPath)
	require.NoError(t, err)
	assert.Equal(t, "edited-content\n", string(data))
}

func TestRunEditorCmd_PropagatesCommandError(t *testing.T) {
	t.Setenv("EDITOR", "/bin/false")

	err := runEditorCmd(filepath.Join(t.TempDir(), "target.json"))
	assert.ErrorContains(t, err, "running editor")
}

func TestIsInteractive_FalseForRegularFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "not-a-tty")
	require.NoError(t, err)
	defer f.Close()

	assert.False(t, isInteractive(f))
}
