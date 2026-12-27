package peer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"github.com/dbaggott/crook/core/assistant"
	"github.com/dbaggott/crook/core/inbox"
)

// AssistantPath is the path on a server of a peer's setting of the assistant.
const AssistantPath = "/v3/peer/assistant"

// AssistantMessage is what the machine from signs to give setting, an
// AssistantSetting's JSON, to its peers.
// nonce, which it makes anew for each request, is what the answer has to name.
func AssistantMessage(from, nonce string, setting []byte) []byte {
	return append([]byte("crook peer assistant\n"+from+"\n"+nonce+"\n"), setting...)
}

// AssistantAnswerMessage is what the machine from signs to answer the request
// with nonce by its own setting.
func AssistantAnswerMessage(from, nonce string, setting []byte) []byte {
	return append([]byte("crook peer assistant answer\n"+from+"\n"+nonce+"\n"), setting...)
}

// TellSetting gives s to every peer once, all at the same time, and returns
// what each said.
func (r *Relay) TellSetting(ctx context.Context, s inbox.AssistantSetting) ([]assistant.Heard, error) {
	peers, err := r.store.List()
	if err != nil || len(peers) == 0 {
		return nil, err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	nonce := rand.Text()
	sig, err := r.signer.Sign(AssistantMessage(r.self, nonce, data))
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(inbox.PeerAssistantRequest{From: r.self, Nonce: nonce, Setting: data, Signature: sig})
	if err != nil {
		return nil, err
	}
	heard := make([]assistant.Heard, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		wg.Go(func() { heard[i] = r.tellSetting(ctx, p, nonce, body) })
	}
	wg.Wait()
	return heard, nil
}

func (r *Relay) tellSetting(ctx context.Context, p Peer, nonce string, body []byte) assistant.Heard {
	var answer inbox.PeerAssistantResult
	status, err := r.post(ctx, p, AssistantPath, body, &answer)
	switch {
	case err != nil:
		return assistant.Heard{Err: err}
	case status != http.StatusOK || answer.Result != inbox.ResultOK:
		// A crook older than this request refuses it, as in deliver.
		r.logOnce(p, AssistantPath, fmt.Sprint(status), "a peer did not take the assistant's setting: upgrade crook on it, or, if crook peer ls on either machine lacks the other, introduce them again",
			"status", status, "answer", answer.Message)
		return assistant.Heard{Err: fmt.Errorf("HTTP %d: %s", status, answer.Message)}
	}
	set, err := r.setting(p.ID, answer.Signature, AssistantAnswerMessage(p.ID, nonce, answer.Setting), answer.Setting)
	if err != nil {
		r.logOnce(p, AssistantPath, "unproven", "what answers at a peer's address did not prove to be that peer, so its setting of the assistant was not taken", "error", err)
		return assistant.Heard{Err: err}
	}
	r.logOnce(p, AssistantPath, "", "")
	return assistant.Heard{Setting: set}
}

// Setting returns the setting that req gives, when its machine is a peer and
// signed it with that peer's key.
func (r *Relay) Setting(req inbox.PeerAssistantRequest) (inbox.AssistantSetting, error) {
	return r.setting(req.From, req.Signature, AssistantMessage(req.From, req.Nonce, req.Setting), req.Setting)
}

// AnswerSetting returns the answer to the request with nonce, by s, this
// machine's setting.
func (r *Relay) AnswerSetting(nonce string, s inbox.AssistantSetting) (a inbox.PeerAssistantResult, err error) {
	if a.Setting, err = json.Marshal(s); err == nil {
		a.Signature, err = r.signer.Sign(AssistantAnswerMessage(r.self, nonce, a.Setting))
	}
	return a, err
}

// setting returns the setting in data, when the peer whose id is from signed
// message, which has it, with signature.
func (r *Relay) setting(from string, signature, message, data []byte) (s inbox.AssistantSetting, err error) {
	if err := r.verify(from, signature, message); err != nil {
		return s, err
	}
	// A field that a newer crook added is left out.
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&s); err != nil {
		return s, fmt.Errorf("%w: the setting is none: %w", ErrInvalid, err)
	}
	return s, nil
}
