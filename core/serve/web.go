package serve

import (
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/peer"
	"github.com/dbaggott/crook/core/webpush"
	"github.com/dbaggott/crook/surfaces/web"
)

// HTTPSPort is the port `crook setup --phone` publishes the server at on the
// tailnet, on this machine and each peer.
const HTTPSPort = 8738

// apiPrefix starts the path of every request but those for the web app's
// files.
const apiPrefix = "/v3/"

// allowed returns the address of the peer whose page sent r, empty when none
// did, or why r may not be answered. A web page in the operator's browser
// carries their login too; it cannot add ClientHeader without a permission
// this server gives to its peers' pages alone, and a page that points its own
// name at this machine has the wrong Host. The web app's files, which hold
// nothing of the operator's, need no ClientHeader, which a browser can't send
// for them.
func (s *Server) allowed(r *http.Request) (from string, err error) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	switch {
	case r.Header.Get(LoginHeader) != s.access.Login:
		return "", errors.New("refused: not the operator's Tailscale login")
	case !strings.EqualFold(host, s.access.Host):
		return "", errors.New("refused: not this machine's tailnet name")
	case !strings.HasPrefix(r.URL.Path, apiPrefix):
		return "", nil
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != s.url() {
		if from, err = s.peerAt(origin); err != nil {
			return "", err
		}
	}
	// A browser asks for the permission without the header.
	if len(r.Header.Values(ClientHeader)) == 0 && (r.Method != http.MethodOptions || from == "") {
		return "", errors.New("refused: no " + ClientHeader + " header")
	}
	return from, nil
}

// peerAt returns the address of the peer whose web app's origin this is.
func (s *Server) peerAt(origin string) (string, error) {
	peers, err := s.peers.List()
	if err != nil {
		return "", fmt.Errorf("could not read this machine's peers: %w", err)
	}
	for _, p := range peers {
		if strings.EqualFold(peer.BaseURL(p.Address, HTTPSPort), origin) {
			return p.Address, nil
		}
	}
	return "", errors.New("refused: a page of a machine that is not a peer of this one")
}

// url is this server's own, as its operator's browser has it.
func (s *Server) url() string {
	return peer.BaseURL(strings.ToLower(s.access.Host), HTTPSPort)
}

// grant lets the page that sent r, a peer's, read the answer, and send the
// requests that the web app does.
func (s *Server) grant(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
	h.Set("Access-Control-Allow-Headers", ClientHeader+", Content-Type")
	h.Set("Vary", "Origin")
}

// page answers a request for one of the web app's files.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		fail(w, http.StatusNotFound, fmt.Errorf("no request %s %s", r.Method, r.URL.Path))
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	data, err := fs.ReadFile(web.Files, name)
	if err != nil {
		fail(w, http.StatusNotFound, fmt.Errorf("no request %s %s", r.Method, r.URL.Path))
		return
	}
	connect := "'self'"
	peers, err := s.peers.List()
	if err != nil {
		s.log.Warn("could not read this machine's peers, so the web app shows this machine alone", "error", err)
	}
	for _, p := range peers {
		connect += " " + peer.BaseURL(p.Address, HTTPSPort)
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; manifest-src 'self'; worker-src 'self'; connect-src "+connect+"; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	// The files change with the crook that serves them.
	h.Set("Cache-Control", "no-cache")
	kind := mime.TypeByExtension(path.Ext(name))
	switch path.Ext(name) {
	case ".js":
		kind = "text/javascript; charset=utf-8"
	case ".webmanifest":
		kind = "application/manifest+json"
	}
	h.Set("Content-Type", kind)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

// machineName returns the name of the machine at address, which its notifications
// carry too, however the operator wrote it.
func machineName(address string) string {
	if h, _, err := net.SplitHostPort(address); err == nil {
		address = h
	}
	return strings.ToLower(address)
}

// machines answers with the machines whose cards this one's web app shows.
func (s *Server) machines(w http.ResponseWriter) {
	peers, err := s.peers.List()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	list := inbox.MachineList{ProtocolVersion: inbox.ProtocolVersion, Machines: []inbox.Machine{{Name: machineName(s.access.Host), URL: s.url()}}}
	for _, p := range peers {
		list.Machines = append(list.Machines, inbox.Machine{Name: machineName(p.Address), URL: peer.BaseURL(p.Address, HTTPSPort)})
	}
	answer(w, http.StatusOK, list)
}

func (s *Server) webRegister(w http.ResponseWriter, r *http.Request, from string) {
	var req inbox.WebRegisterRequest
	err := readBody(w, r, &req)
	if err == nil {
		err = webpush.Check(req)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if err := s.browsers.Register(req, from); err != nil {
		s.failedSave(w, "browsers", err)
		return
	}
	answer(w, http.StatusOK, ok())
}

func (s *Server) webUnregister(w http.ResponseWriter, r *http.Request) {
	var req inbox.WebUnregisterRequest
	if err := readBody(w, r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if err := s.browsers.Unregister(req.Browser); err != nil {
		s.failedSave(w, "browsers", err)
		return
	}
	answer(w, http.StatusOK, ok())
}
