package main

import (
	"bytes"
	"strings"
	"testing"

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
		{[]string{"on"}, 1, "before you turn it on"},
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
