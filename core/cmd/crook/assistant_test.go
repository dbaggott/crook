package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/assistant"
	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

func TestAssistantCommand(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	in := inbox.New(store.Open(t.TempDir()+"/agents"), nil)
	for _, step := range []struct {
		args []string
		code int
		has  string
	}{
		{nil, 0, "is off"},
		{[]string{"on"}, 1, "say what the assistant may answer"},
		{[]string{"on", "naming is yours", "--merge", "o/r", "--merge", "o/s"}, 0, "May merge in: o/r, o/s"},
		{[]string{"off"}, 0, "is off"},
		{[]string{"on"}, 0, "Your instructions: naming is yours\nMay merge in: o/r, o/s"},
		{[]string{"on", "--merge", "none"}, 0, "May merge in: no repo"},
		{[]string{"on", "--merge", "x"}, 1, "no repo"},
		{[]string{"off", "now"}, 2, "usage"},
		{[]string{"maybe"}, 2, "usage"},
	} {
		var out bytes.Buffer
		if code := setAssistant(in, step.args, &out, &out); code != step.code || !strings.Contains(out.String(), step.has) {
			t.Errorf("%q: %d, %s", step.args, code, out.String())
		}
	}
}

func TestAssistantCommandPastDamagedFiles(t *testing.T) {
	state, conf := t.TempDir(), t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("XDG_CONFIG_HOME", conf)
	in := inbox.New(store.Open(t.TempDir()+"/agents"), nil)
	file := assistant.File(filepath.Join(state, config.AssistantFile))
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(string(file), "{")
	if code := setAssistant(in, []string{"on", "naming is yours"}, io.Discard, io.Discard); code != 0 {
		t.Errorf("on over a damaged setting: %d", code)
	}
	write(filepath.Join(conf, config.File), "{,}")
	setAssistant(in, []string{"off"}, io.Discard, io.Discard)
	if s, err := file.Read(); err != nil || s.On {
		t.Errorf("off with a damaged config left %+v, %v", s, err)
	}
}
