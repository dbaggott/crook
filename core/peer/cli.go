package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/tink-crypto/tink-go/v2/tink"
)

const usage = `usage: crook peer <command>

Introduces this machine to the operator's other machines, once per pair:
run crook peer invite on one, then crook peer add with what it printed on
the other.

  invite [--address <address>]
      prints a one-time invite to this machine, good for 10 minutes
  add '<invite>' [--address <address>]
      introduces this machine to the one that printed the invite, and keeps
      it as a peer
  ls
      lists this machine's peers
  remove <id>
      removes a peer from this machine; remove this one on it too

--address is where the other machine reaches this one: by default, this
machine's tailnet name, as crook setup --phone recorded it.
`

// Env is what Main runs with.
type Env struct {
	Store *Store
	// Self returns this machine's identity, with no address, and what signs
	// as this machine.
	Self func() (inbox.PeerIdentity, tink.Signer, error)
	// Host is this machine's tailnet name, empty when crook setup --phone has
	// not recorded one.
	Host string
	// Port is the port each machine's server is published at.
	Port   int
	Client *http.Client
	// Retry is how long crook peer add tries a step of the handshake again.
	Retry  Retry
	Now    func() time.Time
	Stdout io.Writer
	Stderr io.Writer
}

// Main runs `crook peer` with args, and returns its exit code: 0 when it did
// what was asked, 1 on an error, 2 on a usage error.
func Main(ctx context.Context, env Env, args []string) int {
	failed := func(err error) int {
		fmt.Fprintf(env.Stderr, "crook peer: %v\n", err)
		return 1
	}
	misused := func() int {
		fmt.Fprint(env.Stderr, usage)
		return 2
	}
	if len(args) == 0 {
		return misused()
	}
	switch args[0] {
	case "invite", "add":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		address := fs.String("address", "", "")
		// The flag may come before or after the invite.
		var rest []string
		for list := args[1:]; ; {
			if err := fs.Parse(list); err != nil {
				return misused()
			}
			if fs.NArg() == 0 {
				break
			}
			rest = append(rest, fs.Arg(0))
			list = fs.Args()[1:]
		}
		if (args[0] == "invite") != (len(rest) == 0) || len(rest) > 1 {
			return misused()
		}
		self, signer, err := env.Self()
		if err != nil {
			return failed(err)
		}
		if self.Address = *address; self.Address == "" {
			if self.Address = env.Host; self.Address == "" {
				return failed(errors.New("this machine runs no server for its peers to reach; run crook setup --phone, or give --address"))
			}
		}
		if args[0] == "invite" {
			token, err := env.Store.Invite(self, env.Now())
			if err != nil {
				return failed(err)
			}
			fmt.Fprintln(env.Stdout, token)
			fmt.Fprintf(env.Stderr, "Within %d minutes, run crook peer add with it on the other machine.\n", int(InviteLife.Minutes()))
			return 0
		}
		token, err := ParseToken(rest[0])
		if err != nil {
			return failed(err)
		}
		p, err := Join(ctx, Joiner{Client: env.Client, Store: env.Store, Self: self, Signer: signer, Retry: env.Retry, Now: env.Now}, token, BaseURL(token.Address, env.Port))
		if err != nil {
			return failed(err)
		}
		fmt.Fprintf(env.Stdout, "added %s at %s\n", p.ID, p.Address)
		return 0
	case "ls":
		if len(args) != 1 {
			return misused()
		}
		peers, err := env.Store.List()
		if err != nil {
			return failed(err)
		}
		for _, p := range peers {
			fmt.Fprintf(env.Stdout, "%s  %s  added %s\n", p.ID, p.Address, p.AddedAt.Local().Format(time.DateTime))
		}
		bound, expires, err := env.Store.Pending(env.Now())
		if err != nil {
			return failed(err)
		}
		if bound != nil {
			fmt.Fprintf(env.Stdout, "%s  %s  pending until %s\n", bound.ID, bound.Address, expires.Local().Format(time.DateTime))
		}
		return 0
	case "remove":
		if len(args) != 2 {
			return misused()
		}
		found, err := env.Store.Remove(args[1])
		if err != nil {
			return failed(err)
		}
		if !found {
			return failed(fmt.Errorf("no peer %s; crook peer ls lists them", args[1]))
		}
		fmt.Fprintf(env.Stdout, "removed %s\n", args[1])
		return 0
	case "-h", "--help", "help":
		fmt.Fprint(env.Stdout, usage)
		return 0
	}
	return misused()
}

// BaseURL returns the URL of the server at address, at port unless address
// names its own.
func BaseURL(address string, port int) string {
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(address, fmt.Sprint(port))
	}
	return "https://" + address
}

// The handshake's paths on a server.
const (
	IntroducePath = "/v2/peer/introduce"
	ConfirmPath   = "/v2/peer/confirm"
)

// Retry is how long a step of the handshake is tried again when it gets no
// answer, or one that is not the server's own: for For, with pauses doubling
// from First.
type Retry struct {
	For, First time.Duration
}

// DefaultRetry is crook peer add's.
var DefaultRetry = Retry{For: 30 * time.Second, First: time.Second}

// Joiner is the joining machine, as Join runs on it.
type Joiner struct {
	Client *http.Client
	Store  *Store
	Self   inbox.PeerIdentity
	Signer tink.Signer
	Retry  Retry
	Now    func() time.Time
}

// Join introduces j to the machine that gave token, at the server at base,
// confirms the introduction, and keeps that machine as a peer once the
// confirm is answered ok. Until then it keeps nothing.
func Join(ctx context.Context, j Joiner, token Token, base string) (Peer, error) {
	if token.ID == j.Self.ID {
		return Peer{}, errors.New("the invite is this machine's own; run crook peer add on the other machine")
	}
	var answer inbox.PeerIntroduceResult
	if _, err := j.post(ctx, base+IntroducePath, inbox.PeerIntroduceRequest{Secret: token.Secret, PeerIdentity: j.Self}, &answer); err != nil {
		return Peer{}, fmt.Errorf("%s did not take the introduction: %w", token.Address, err)
	}
	if answer.ID != token.ID || !bytes.Equal(answer.PublicKey, token.PublicKey) {
		return Peer{}, fmt.Errorf("%s answered as another machine than the invite names, so nothing was kept", token.Address)
	}
	// The inviter is pending here, in this process alone, until the confirm.
	sig, err := j.Signer.Sign(ConfirmMessage(token.ID, j.Self.ID, token.Secret))
	if err != nil {
		return Peer{}, err
	}
	var ok inbox.ActResult
	unanswered, err := j.post(ctx, base+ConfirmPath, inbox.PeerConfirmRequest{Secret: token.Secret, ID: j.Self.ID, Signature: sig}, &ok)
	if err != nil {
		err = fmt.Errorf("%s did not take the confirm: %w", token.Address, err)
		if unanswered {
			err = oneSided(err, j.Self.ID)
		}
		return Peer{}, err
	}
	p := Peer{PeerIdentity: token.PeerIdentity, AddedAt: j.Now()}
	if err := j.Store.Add(p); err != nil {
		return Peer{}, oneSided(err, j.Self.ID)
	}
	return p, nil
}

// oneSided is err, from a confirm the inviter may have committed, with the
// two ways to finish it.
func oneSided(err error, self string) error {
	return fmt.Errorf("%w. The other machine may have kept this one: run this same crook peer add again within the invite's %d minutes, or else run crook peer remove %s on the other machine", err, int(InviteLife.Minutes()), self)
}

// post sends body to url and decodes the server's ok answer into answer,
// trying again with growing pauses for j.Retry.For while it gets no answer,
// or one that is not the server's own. It reports whether any try went
// unanswered, so that the server may have taken it.
func (j Joiner) post(ctx context.Context, url string, body, answer any) (unanswered bool, err error) {
	data, err := json.Marshal(body)
	if err != nil {
		return false, err
	}
	deadline := time.Now().Add(j.Retry.For)
	pause := j.Retry.First
	for {
		retry, err := j.try(ctx, url, data, answer)
		if err == nil || !retry {
			return unanswered, err
		}
		unanswered = true
		if time.Now().Add(pause).After(deadline) {
			return unanswered, err
		}
		select {
		case <-ctx.Done():
			return unanswered, ctx.Err()
		case <-time.After(pause):
		}
		pause *= 2
	}
}

// try sends data to url once, and reports whether a failure is worth trying
// again: no answer, or one that is not the server's own.
func (j Joiner) try(ctx context.Context, url string, data []byte, answer any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := j.Client.Do(req)
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return true, err
	}
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, answer); err != nil {
			return true, fmt.Errorf("an answer crook does not give: %w", err)
		}
		return false, nil
	}
	var refused inbox.ActResult
	if json.Unmarshal(body, &refused) != nil || refused.Message == "" || resp.StatusCode >= 500 {
		return true, fmt.Errorf("answered %s", resp.Status)
	}
	return false, errors.New(refused.Message)
}
