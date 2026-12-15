// Package config reads the file that says how dnbg-inbox is set up on this
// machine. The core writes none of it: dnbg-workflow's
// scripts/record-merge-performer.sh and dnbg-inbox/install-inbox.sh each
// write their own keys and keep the rest.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// File is the config file's path under the user's config directory.
var File = filepath.Join("dnbg-inbox", "config.json")

// Config is the config file. A key nobody has recorded is empty.
type Config struct {
	// Performer is the merge performer's directory.
	Performer string `json:"performer"`
	// Server is who may use this machine's inbox server, and where.
	Server Server `json:"server"`
}

// Server is what the inbox server checks each request against.
type Server struct {
	// Login is the operator's Tailscale login.
	Login string `json:"login"`
	// Host is this machine's tailnet name, without a trailing dot.
	Host string `json:"host"`
}

// Path returns the config file's path: under $XDG_CONFIG_HOME, or home's
// .config when that is unset.
func Path(getenv func(string) string, home string) string {
	base := getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, File)
}

// Read returns the config in the file at path.
func Read(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}
