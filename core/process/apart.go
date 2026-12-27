package process

import (
	"context"
	"os/exec"
	"syscall"
)

type apart struct{}

// Apart returns a ctx whose commands, where their runner calls Place, go on
// when the terminal this process runs in is interrupted or closed: Ctrl-C
// reaches every process of the terminal's foreground group.
func Apart(ctx context.Context) context.Context { return context.WithValue(ctx, apart{}, true) }

// Place puts cmd, which has yet to start, in a process group of its own if ctx
// is one of Apart's.
func Place(ctx context.Context, cmd *exec.Cmd) {
	if ctx.Value(apart{}) != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
}
