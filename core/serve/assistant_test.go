package serve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
)

func TestTheAssistantIsSetAndShown(t *testing.T) {
	s := withPeer(t)
	state := func(w *httptest.ResponseRecorder) inbox.AssistantState {
		t.Helper()
		var got inbox.AssistantState
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %s: %v", w.Code, w.Body, err)
		}
		return got
	}
	if got := state(do(s, request("GET", "/v3/assistant", ""))); got.Setting.On || got.Acts == nil || got.Problem != "no judge here" {
		t.Errorf("at first %+v", got)
	}
	on := `{"on":true,"instructions":"naming is yours","mergeRepos":["o/r"]}`
	if got := state(do(s, from(request("POST", "/v3/assistant", on), "https://"+laptop+":8738"))); !got.Setting.On || got.Setting.ChangedAtMs == 0 {
		t.Errorf("set by a peer's page: %+v", got)
	}
	for _, body := range []string{`{"on":true,"instructions":"","mergeRepos":[]}`, `{"on":false,"instructions":"","mergeRepos":["x"]}`, `{"assistant":"/bin/sh"}`} {
		if w := do(s, request("POST", "/v3/assistant", body)); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if got := state(do(s, request("GET", "/v3/assistant", ""))); got.Setting.Instructions != "naming is yours" {
		t.Errorf("a refused one changed it: %+v", got)
	}
	if got := state(do(s, request("POST", "/v3/assistant", `{"on":false}`))); got.Setting.On || got.Setting.Instructions != "naming is yours" {
		t.Errorf("only off made it %+v", got)
	}
	wantFailure(t, do(s, from(request("POST", "/v3/assistant", on), "https://evil.example.com")), http.StatusForbidden, "not a peer")
}
