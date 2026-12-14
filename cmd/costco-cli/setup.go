package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/eshaffer321/costco-go/pkg/costco"
)

func setupCredentials(target cliTarget) error {
	return setupCredentialsWithIO(target, os.Stdin, os.Stdout)
}

func setupCredentialsWithIO(target cliTarget, in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)

	// Load existing config if any
	existingConfig, _ := costco.LoadConfigFromDir(target.configDir)

	fmt.Fprintln(out, "Costco CLI Setup")
	fmt.Fprintln(out, "================")
	fmt.Fprintf(out, "Your configuration will be stored in %s\n", target.configDir)
	fmt.Fprintln(out)

	// Get warehouse
	defaultWarehouse := costco.DefaultWarehouse
	if existingConfig != nil {
		if existing := strings.TrimSpace(existingConfig.WarehouseNumber); existing != "" {
			defaultWarehouse = existing
		}
	}
	fmt.Fprintf(out, "Warehouse Number [%s]: ", defaultWarehouse)

	warehouse, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("failed to read warehouse number: %w", err)
	}
	warehouse = strings.TrimSpace(warehouse)
	if warehouse == "" {
		warehouse = defaultWarehouse
	}

	// Save config
	config := &costco.StoredConfig{
		WarehouseNumber: warehouse,
	}

	if err := costco.SaveConfigToDir(target.configDir, config); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Fprintf(out, "\n✓ Configuration saved to %s\n", filepath.Join(target.configDir, "config.json"))
	fmt.Fprintln(out, "\nSetup complete! Next, run:")
	fmt.Fprintf(out, "  %s\n", target.commandHint("import-token"))
	fmt.Fprintln(out, "\nThen log in to costco.com in your browser and paste the OAuth token response.")

	return nil
}
