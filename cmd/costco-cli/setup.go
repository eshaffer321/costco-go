package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/eshaffer321/costco-go/pkg/costco"
)

func setupCredentials() error {
	return setupCredentialsWithIO(os.Stdin, os.Stdout)
}

func setupCredentialsWithIO(in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)

	// Load existing config if any
	existingConfig, _ := costco.LoadConfig()

	fmt.Fprintln(out, "Costco CLI Setup")
	fmt.Fprintln(out, "================")
	fmt.Fprintln(out, "Your configuration will be stored in ~/.costco/")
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

	if err := costco.SaveConfig(config); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Fprintln(out, "\n✓ Configuration saved to ~/.costco/config.json")
	fmt.Fprintln(out, "\nSetup complete! Next, run:")
	fmt.Fprintln(out, "  costco-cli -cmd import-token")
	fmt.Fprintln(out, "\nThen log in to costco.com in your browser and paste the OAuth token response.")

	return nil
}
