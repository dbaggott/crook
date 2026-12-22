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
	"slices"
	"time"

	"github.com/dbaggott/crook/core/inbox"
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
	// Self returns this machine's identity, with no address.
	Self func() (inbox.PeerIdentity, error)
	// Host is this machine's tailnet name, empty when crook setup --phone has
	// not recorded one.
	Host string
	// Port is the port each machine's server is published at.
	Port   int
	Client *http.Client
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
		self, err := env.Self()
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
		p, err := Join(ctx, env.Client, env.Store, token, self, Endpoint(token.Address, env.Port), env.Now())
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

// Endpoint returns the URL of the introduction on the server at address,
// at port unless address names its own.
func Endpoint(address string, port int) string {
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(address, fmt.Sprint(port))
	}
	return "https://" + address + IntroducePath
}

// IntroducePath is the introduction's path on a server.
const IntroducePath = "/v2/peer/introduce"

// Join introduces self to the machine that gave token, at url, and keeps that
// machine as a peer once its answer shows the token's identity.
func Join(ctx context.Context, c *http.Client, s *Store, token Token, self inbox.PeerIdentity, url string, now time.Time) (Peer, error) {
	if token.ID == self.ID {
		return Peer{}, errors.New("the invite is this machine's own; run crook peer add on the other machine")
	}
	body, err := json.Marshal(inbox.PeerIntroduceRequest{Secret: token.Secret, PeerIdentity: self})
	if err != nil {
		return Peer{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Peer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	// Past this point the inviter may have kept this machine and used up its
	// invite, which a failure here can't tell, so the error says how to start
	// over.
	resp, err := c.Do(req)
	if err != nil {
		return Peer{}, startOver(token, self, fmt.Errorf("no answer from %s: %w", token.Address, err))
	}
	defer resp.Body.Close()
	var res inbox.PeerIntroduceResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&res); err != nil {
		return Peer{}, startOver(token, self, fmt.Errorf("%s answered %s, not as crook does", token.Address, resp.Status))
	}
	if resp.StatusCode != http.StatusOK {
		return Peer{}, fmt.Errorf("%s refused the introduction: %s", token.Address, res.Message)
	}
	if res.ID != token.ID || !slices.Equal(res.PublicKey, token.PublicKey) {
		return Peer{}, startOver(token, self, fmt.Errorf("%s answered as another machine than the invite names, so this machine kept nothing", token.Address))
	}
	p := Peer{PeerIdentity: token.PeerIdentity, AddedAt: now}
	if err := s.Add(p); err != nil {
		return Peer{}, startOver(token, self, err)
	}
	return p, nil
}

// startOver is err, from an introduction the inviter may have taken, with how
// to start it over.
func startOver(token Token, self inbox.PeerIdentity, err error) error {
	return fmt.Errorf("%w. The other machine may have kept this one: if its crook peer ls lists %s, run crook peer remove %[2]s there, then crook peer invite again", err, self.ID)
}
