package inbox

import (
	"context"
	"fmt"
	"time"

	"github.com/dbaggott/crook/core/integration"
)

const (
	// readTimeout bounds each read of an integration. A harness ends a hook
	// after 10 s, and a hook writes its record only once it has looked for its
	// agent.
	readTimeout = 3 * time.Second
	// tellTimeout bounds how long what is done by then waits for an integration
	// to take the news of it.
	tellTimeout = 2 * time.Second
)

// bounded is an integration whose every read, and every change that no press
// asked for, ends in time, so that one that hangs is one that can't be read. A
// press's own effect takes as long as its caller lets it.
type bounded struct{ integration.Integration }

// within runs f with a context that ends after limit, and fails with why it
// ended if it did.
func within(ctx context.Context, limit time.Duration, f func(context.Context) error) error {
	ctx, cancel := context.WithTimeoutCause(ctx, limit, fmt.Errorf("no answer within %s", limit))
	defer cancel()
	err := f(ctx)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

func (b bounded) InUse(ctx context.Context) (used bool, err error) {
	err = within(ctx, readTimeout, func(ctx context.Context) error {
		used, err = b.Integration.InUse(ctx)
		return err
	})
	return used, err
}

func (b bounded) Agents(ctx context.Context) (agents []integration.Agent, unread []integration.Unread, err error) {
	err = within(ctx, readTimeout, func(ctx context.Context) error {
		agents, unread, err = b.Integration.Agents(ctx)
		return err
	})
	return agents, unread, err
}

func (b bounded) Find(ctx context.Context, pid int) (a integration.Agent, found bool, err error) {
	err = within(ctx, readTimeout, func(ctx context.Context) error {
		a, found, err = b.Integration.Find(ctx, pid)
		return err
	})
	return a, found, err
}

func (b bounded) At(ctx context.Context, a integration.Agent) (now integration.Agent, there bool, err error) {
	err = within(ctx, readTimeout, func(ctx context.Context) error {
		now, there, err = b.Integration.At(ctx, a)
		return err
	})
	return now, there, err
}

func (b bounded) Screen(ctx context.Context, a integration.Agent) (screen string, err error) {
	err = within(ctx, readTimeout, func(ctx context.Context) error {
		screen, err = b.Integration.Screen(ctx, a)
		return err
	})
	return screen, err
}

func (b bounded) Changed(ctx context.Context, a integration.Agent) error {
	return within(ctx, tellTimeout, func(ctx context.Context) error { return b.Integration.Changed(ctx, a) })
}

func (b bounded) Forget(ctx context.Context, a integration.Agent) error {
	return within(ctx, tellTimeout, func(ctx context.Context) error { return b.Integration.Forget(ctx, a) })
}
