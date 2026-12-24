package inbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// outsidePoll is how often AwaitOutside looks for what changes no record: an
// agent whose process ended, and a decision whose time is up.
const outsidePoll = 3 * time.Second

// Outside returns a mark of the cards that no integration tells its surface
// of, which is another once one of them comes, changes or goes: those of the
// agents in none, and of the decisions whose agent is in none or has ended. It
// reads the records alone.
func (in *Inbox) Outside(ctx context.Context) (string, error) {
	records, err := in.Store.All()
	if records == nil && err != nil {
		return "", err
	}
	asked, _, err := in.Store.OpenDecisions(time.Now())
	if err != nil {
		return "", err
	}
	cards := map[string]Item{}
	for name, r := range records {
		if r.Integration != "" || !in.Processes.Runs(name.Process) {
			continue
		}
		if it, ok := in.card(ctx, agent{name: name, record: r, recorded: true}); ok {
			cards[it.ID] = it
		}
	}
	for _, d := range asked {
		by, err := store.ParseAgent(d.Asker.Agent)
		if d.Asker.Integration != "" && err == nil && in.Processes.Runs(by.Process) {
			continue
		}
		it := in.decisionItem(d, agent{})
		cards[it.ID] = it
	}
	// A map's keys are written in order.
	b, err := json.Marshal(cards)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8]), nil
}

// AwaitOutside returns Outside's mark once it is not was, or as it is when ctx
// ends.
func (in *Inbox) AwaitOutside(ctx context.Context, was string) (string, error) {
	changed := make(chan struct{}, 1)
	watching, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		// Without it, the poll finds every change.
		_ = in.Store.Watch(watching, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()
	poll := time.NewTicker(outsidePoll)
	defer poll.Stop()
	for {
		// Not ctx, whose end is no failure to read.
		now, err := in.Outside(context.WithoutCancel(ctx))
		if err != nil || now != was {
			return now, err
		}
		select {
		case <-ctx.Done():
			return now, nil
		case <-changed:
		case <-poll.C:
		}
	}
}
