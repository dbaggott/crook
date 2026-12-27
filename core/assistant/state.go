package assistant

import (
	"github.com/dbaggott/crook/core/decisions"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// maxActs is how many of the assistant's latest acts an AssistantState has.
const maxActs = 50

// State returns what a surface shows of the assistant: its setting, in f, what
// it did, by log, and whether judge can work.
func State(f File, log *store.Store, judge Judge) (inbox.AssistantState, error) {
	st := inbox.AssistantState{ProtocolVersion: inbox.ProtocolVersion}
	setting, err := f.Read()
	st.Setting = inbox.AssistantSetting(setting)
	if err != nil {
		st.Problem = "its setting can't be read, so it is off; set it again: " + err.Error()
	} else if err := judge.Missing(); err != nil {
		st.Problem = err.Error()
	} else if a, err := f.attention(); setting.On && err == nil && !a.covers(setting) {
		st.Problem = waiting
	}
	events, _, err := log.Events()
	st.Acts = decisions.Acts(events, maxActs)
	return st, err
}
