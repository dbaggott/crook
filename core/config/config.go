// Package config names crook's files on this machine, and reads and records
// the one that says how it is set up.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// File is the config file's path under the user's config directory.
var File = filepath.Join("crook", "config.json")

// KeyFile is the path of this machine's Firebase service account key, beside
// the config file.
var KeyFile = filepath.Join("crook", "firebase-key.json")

// PhonesFile is the path of the registered phones under the user's state
// directory.
var PhonesFile = filepath.Join("crook", "phones.json")

// BrowsersFile is the path of the browsers that the web app notifies under the
// user's state directory.
var BrowsersFile = filepath.Join("crook", "browsers.json")

// IdentityFile is the path of this machine's identity under the user's state
// directory.
var IdentityFile = filepath.Join("crook", "identity.json")

// PeersFile and InviteFile are the paths of this machine's peers and of its
// open invite, under the user's state directory.
var (
	PeersFile  = filepath.Join("crook", "peers.json")
	InviteFile = filepath.Join("crook", "invite.json")
)

// AssistantFile is the path of the setting of the operator's assistant under
// the user's state directory.
var AssistantFile = filepath.Join("crook", "assistant.json")

// AgentsDir is the path of the folder of the agents' records, under the user's
// state directory.
var AgentsDir = filepath.Join("crook", "agents")

// Config is the config file. A key nobody has recorded is empty.
type Config struct {
	// Server is who may use this machine's inbox server, and where.
	Server Server `json:"server"`
	// Log is the level the inbox server logs at, as log/slog names it, such as
	// debug; empty is info.
	Log string `json:"log,omitempty"`
	// Hooks is whether the operator wants crook's hooks in their agent
	// harnesses, or nil when they have not said.
	Hooks *bool `json:"hooks,omitempty"`
	// Phone is whether the operator wants this machine's server, for their
	// phone, or nil when they have not said.
	Phone *bool `json:"phone,omitempty"`
	// Agents is which agents crook serves: InIntegrations, or, when empty, every
	// one that has an operator.
	Agents string `json:"agents,omitempty"`
	// Assistant is the program that judges cards in place of crook's own, as
	// protocol/assistant.md says. No surface can set it.
	Assistant string `json:"assistant,omitempty"`
	// ClosingLine is what an operator whose scripts run agents outside Herdr
	// set before Agents was there: closingLineInHerdr means InIntegrations.
	ClosingLine string `json:"closingLine,omitempty"`
}

// InIntegrations is the Agents of an operator who wants crook only for the
// agents in an integration.
const InIntegrations = "integrations"

const closingLineInHerdr = "herdr"

// Limited reports whether crook serves only the agents in an integration.
func (c Config) Limited() bool {
	return c.Agents == InIntegrations || c.ClosingLine == closingLineInHerdr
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
	return filepath.Join(base(getenv, StateHome, home, ".local", "state"), PhonesFile)
}

// BrowsersPath returns the registered browsers' path, beside the phones'.
func BrowsersPath(getenv func(string) string, home string) string {
	return filepath.Join(base(getenv, StateHome, home, ".local", "state"), BrowsersFile)
}

// IdentityPath returns this machine's identity's path, beside the phones'.
func IdentityPath(getenv func(string) string, home string) string {
	return filepath.Join(base(getenv, StateHome, home, ".local", "state"), IdentityFile)
}

// PeersPath returns this machine's peers' path, beside its identity.
func PeersPath(getenv func(string) string, home string) string {
	return filepath.Join(base(getenv, StateHome, home, ".local", "state"), PeersFile)
}

// InvitePath returns this machine's open invite's path, beside its peers.
func InvitePath(getenv func(string) string, home string) string {
	return filepath.Join(base(getenv, StateHome, home, ".local", "state"), InviteFile)
}

// AssistantPath returns the assistant's setting's path, beside the phones'.
func AssistantPath(getenv func(string) string, home string) string {
	return filepath.Join(base(getenv, StateHome, home, ".local", "state"), AssistantFile)
}

// AgentsPath returns the path of the folder of the agents' records, beside the
// phones.
func AgentsPath(getenv func(string) string, home string) string {
	return filepath.Join(base(getenv, StateHome, home, ".local", "state"), AgentsDir)
}

// StateHome is the variable that names the user's state directory.
const StateHome = "XDG_STATE_HOME"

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

// SetServer records server in the config file at path, as set does.
func SetServer(path string, server Server) error { return set(path, "server", server) }

// SetHooks records in the config file at path whether the operator wants
// crook's hooks, as set does.
func SetHooks(path string, hooks bool) error { return set(path, "hooks", hooks) }

// SetPhone records in the config file at path whether the operator wants the
// server for their phone, as set does.
func SetPhone(path string, phone bool) error { return set(path, "phone", phone) }

// set records key's value in the config file at path, keeping its other keys,
// its mode, and a symlink to it. A file that is not a JSON object is replaced.
func set(path, key string, value any) error {
	keys := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		var current map[string]json.RawMessage
		if json.Unmarshal(data, &current) == nil && current != nil {
			for k, v := range current {
				keys[k] = v
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	keys[key] = value
	data, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Written in place, which follows a symlink and keeps the mode.
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
