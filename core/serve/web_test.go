package serve

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/peer"
	"github.com/dbaggott/crook/surfaces/web"
)

const laptop = "laptop.example.ts.net"

func withPeer(t *testing.T) *Server {
	t.Helper()
	s, peers := newServerOn(t, newHC())
	if err := peers.Add(peer.Peer{PeerIdentity: inbox.PeerIdentity{ID: "p", Address: laptop, PublicKey: []byte("k")}, AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return s
}

func from(r *http.Request, origin string) *http.Request {
	r.Header.Set("Origin", origin)
	return r
}

func TestThePageIsForTheOperatorAlone(t *testing.T) {
	s := withPeer(t)
	for _, path := range []string{"/", "/app.js", "/inbox.js", "/sw.js", "/crook.webmanifest", "/icon-180.png"} {
		r := request("GET", path, "")
		r.Header.Del(ClientHeader)
		w := do(s, r)
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Errorf("%s: %d", path, w.Code)
		}
		csp := w.Header().Get("Content-Security-Policy")
		for _, has := range []string{"default-src 'none'", "script-src 'self';", "frame-ancestors 'none'", "connect-src 'self' https://" + laptop + ":8738;"} {
			if !strings.Contains(csp, has) {
				t.Errorf("%s: policy %q lacks %q", path, csp, has)
			}
		}
		r.Header.Set(LoginHeader, "you@example.com")
		wantFailure(t, do(s, r), http.StatusForbidden, "login")
	}
	for _, path := range []string{"/web.go", "/package.json", "/test/page.test.js", "/../serve.go"} {
		wantFailure(t, do(s, request("GET", path, "")), http.StatusNotFound, "no request")
	}
}

// The page names each of its files by a path that the server has.
func TestThePagesFilesAreThere(t *testing.T) {
	html, err := fs.ReadFile(web.Files, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range strings.Split(string(html), `"/`)[1:] {
		name, _, _ := strings.Cut(part, `"`)
		if _, err := fs.Stat(web.Files, name); err != nil {
			t.Error(err)
		}
	}
}

func TestAPeersPageMayAskAndPress(t *testing.T) {
	s := withPeer(t)
	origin := "https://" + laptop + ":8738"
	pre := from(request("OPTIONS", "/v3/act", ""), origin)
	pre.Header.Del(ClientHeader)
	w := do(s, pre)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != origin || !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), ClientHeader) {
		t.Errorf("preflight: %d %v", w.Code, w.Header())
	}
	if w := do(s, from(request("GET", "/v3/machines", ""), origin)); w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != origin {
		t.Errorf("answer: %d %v", w.Code, w.Header())
	}
	bare := from(request("GET", "/v3/cards", ""), origin)
	bare.Header.Del(ClientHeader)
	wantFailure(t, do(s, bare), http.StatusForbidden, ClientHeader)
	other := from(request("GET", "/v3/cards", ""), origin)
	other.Header.Set(LoginHeader, "you@example.com")
	wantFailure(t, do(s, other), http.StatusForbidden, "login")
	for _, origin := range []string{"https://" + laptop, "http://" + laptop + ":8738", "https://" + laptop + ":9000", "https://evil.example.com", "null"} {
		w := do(s, from(request("GET", "/v3/cards", ""), origin))
		if w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s was granted", origin)
		}
		wantFailure(t, w, http.StatusForbidden, "not a peer")
	}
}

func TestMachinesAreThisOneAndItsPeers(t *testing.T) {
	var got inbox.MachineList
	w := do(withPeer(t), from(request("GET", "/v3/machines", ""), "https://"+host+":8738"))
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Machines) != 2 || got.Machines[0] != (inbox.Machine{Name: host, URL: "https://" + host + ":8738"}) || got.Machines[1].URL != "https://"+laptop+":8738" {
		t.Errorf("machines %+v", got.Machines)
	}
}

func TestABadBrowserRegistrationIsRefused(t *testing.T) {
	s := withPeer(t)
	wantFailure(t, do(s, request("POST", "/v3/web/register", `{"browser":"b","endpoint":"https://evil.example.com/x","publicKey":"","auth":"","signingKey":"","quiet":true}`)), http.StatusBadRequest, "push service")
	if w := do(s, request("POST", "/v3/web/unregister", `{"browser":"b"}`)); w.Code != http.StatusOK {
		t.Errorf("unregister: %d", w.Code)
	}
}
