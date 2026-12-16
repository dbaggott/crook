// Package config names dnbg-inbox's files on this machine, and reads the one
// that says how it is set up. The core writes none of that one: dnbg-workflow's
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

// KeyFile is the path of this machine's Firebase service account key, beside
// the config file.
var KeyFile = filepath.Join("dnbg-inbox", "firebase-key.json")

// PhonesFile is the path of the registered phones under the user's state
// directory.
var PhonesFile = filepath.Join("dnbg-inbox", "phones.json")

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
	return filepath.Join(base(getenv, "XDG_CONFIG_HOME", home, ".config"), File)
}

// KeyPath returns the Firebase key's path.
func KeyPath(getenv func(string) string, home string) string {
	return filepath.Join(base(getenv, "XDG_CONFIG_HOME", home, ".config"), KeyFile)
}

// PhonesPath returns the registered phones' path: under $XDG_STATE_HOME, or
// home's .local/state when that is unset.
func PhonesPath(getenv func(string) string, home string) string {
	return filepath.Join(base(getenv, "XDG_STATE_HOME", home, ".local", "state"), PhonesFile)
}

// base returns the folder the variable names, or the one under home when it
// is unset.
func base(getenv func(string) string, variable, home string, under ...string) string {
	if dir := getenv(variable); dir != "" {
		return dir
	}
	return filepath.Join(append([]string{home}, under...)...)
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
