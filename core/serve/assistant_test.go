package serve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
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

func TestNothingWaitsForAnAssistantThatAnswersNothing(t *testing.T) {
	on, words := true, "naming is yours"
	for name, stop := range map[string]func(*testing.T, *Server){
		"turned off while it judges": func(t *testing.T, s *Server) {
			off := false
			if _, err := s.assistant.Setting.Change(inbox.AssistantRequest{On: &off}, time.Now()); err != nil {
				t.Fatal(err)
			}
		},
		// Nothing here keeps that the server runs, as after a sleep.
		"back from a gap that no peer has filled": func(*testing.T, *Server) { time.Sleep(2 * time.Minute) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hc := newHC()
				s := newServer(t, hc)
				if _, err := s.assistant.Setting.Change(inbox.AssistantRequest{On: &on, Instructions: &words}, time.Now()); err != nil {
					t.Fatal(err)
				}
				hc.report()
				if err := hc.store.Update(nameOf(agents["t1"]), func(r *store.Record, _ bool) error {
					r.WaitsUntilMs = time.Now().Add(9 * time.Minute).UnixMilli()
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				// The assistant's own loop does not run, as while it judges.
				start(t, s)
				time.Sleep(2 * endedPoll)
				synctest.Wait()
				if ids, _ := cards(t, s); len(ids) != 1 {
					t.Fatalf("%q show while it waits", ids)
				}
				stop(t, s)
				time.Sleep(2 * endedPoll)
				synctest.Wait()
				// The store's watch, which no test's bubble has, would say so.
				s.changed()
				synctest.Wait()
				if ids, _ := cards(t, s); len(ids) != 2 {
					t.Errorf("%q show, want both", ids)
				}
			})
		})
	}
}
