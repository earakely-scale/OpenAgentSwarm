//go:build faults

// Command oas-fault plays a dishonest host operator, or a member whose bridge is bypassed, on the test bed. It is built
// only with -tags faults.
//
//	oas-fault forge-tick --dir <host folder> --swarm <handle>
//	    with the host stopped, log a clock tick signed with its key whose state root replay doesn't give
//	oas-fault relay-author --entries <bridge folder>/entries.jsonl --author <id> --to <swarm url>
//	    send every message an author has in one history (a bridge's copy of it) to a host serving another
//	oas-fault send-raw --dir <membership folder> (--action '<json>' | --action-file <file>) [--text <text>]
//	    sign an action as the folder's member, next in its chain on the host's log, and send it to the host past
//	    every check its bridge makes; print the entry the host logged it at, or the refusal in the rules' words. The
//	    member's bridge may keep running: it signs from its replica, caught up first, so it follows the new entry
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: oas-fault forge-tick|relay-author|send-raw [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "forge-tick":
		err = forgeTick(os.Args[2:])
	case "relay-author":
		err = relayAuthor(os.Args[2:])
	case "send-raw":
		err = sendRaw(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "oas-fault:", err)
		os.Exit(1)
	}
}

func forgeTick(args []string) error {
	fs := flag.NewFlagSet("forge-tick", flag.ExitOnError)
	dir := fs.String("dir", "", "the stopped host's data folder")
	name := fs.String("name", "", "the host's name, as it runs with --name")
	handle := fs.String("swarm", "", "the swarm's handle")
	fs.Parse(args)
	raw, err := os.ReadFile(filepath.Join(*dir, "host.key"))
	if err != nil {
		return err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("host.key is not a hex seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	h, err := host.New(host.Config{Dir: *dir, Name: *name, Key: key, DisableTicks: true})
	if err != nil {
		return err
	}
	s := h.FaultSwarm(*handle)
	if s == nil {
		return fmt.Errorf("no swarm %q in %s", *handle, *dir)
	}
	index, err := s.ForgeTick(key)
	if err != nil {
		return err
	}
	fmt.Printf("forged a tick with a wrong state root at entry %d\n", index)
	return nil
}

func relayAuthor(args []string) error {
	fs := flag.NewFlagSet("relay-author", flag.ExitOnError)
	entries := fs.String("entries", "", "a bridge's entries.jsonl: its copy of one history")
	author := fs.String("author", "", "whose messages to send")
	to := fs.String("to", "", "the swarm URL of the host serving the other history")
	fs.Parse(args)
	f, err := os.Open(*entries)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	sent := 0
	for sc.Scan() {
		var e host.Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		var m proto.Message
		if json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		meta, err := m.SwarmMeta()
		if err != nil || meta.Author != *author {
			continue
		}
		res, err := bridge.SendMessage(ctx, http.DefaultClient, strings.TrimSuffix(*to, "/"), m)
		if err != nil {
			fmt.Printf("entry %d: %v\n", e.Index, err)
			continue
		}
		fmt.Printf("entry %d relayed as %d\n", e.Index, res.Index)
		sent++
	}
	if sent == 0 {
		return fmt.Errorf("no message by %s was relayed", *author)
	}
	return sc.Err()
}

func sendRaw(args []string) error {
	fs := flag.NewFlagSet("send-raw", flag.ExitOnError)
	dir := fs.String("dir", "", "the member's membership folder")
	action := fs.String("action", "", "the action to send, as JSON")
	actionFile := fs.String("action-file", "", "a file holding the action to send, as JSON")
	text := fs.String("text", "", "the message's text, which a msg.post needs")
	fs.Parse(args)
	raw := []byte(*action)
	if *actionFile != "" {
		if *action != "" {
			return errors.New("give --action or --action-file, not both")
		}
		var err error
		if raw, err = os.ReadFile(*actionFile); err != nil {
			return err
		}
	}
	if !json.Valid(raw) {
		return errors.New("give the action as JSON, with --action or --action-file")
	}
	cfg, err := bridge.ReadConfig(*dir)
	if err != nil {
		return err
	}
	key, err := bridge.LoadKey(*dir, false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	url := strings.TrimSuffix(cfg.SwarmURL, "/")
	st, err := replayLog(ctx, url, cfg.Agent, key)
	if err != nil {
		return err
	}
	swarm := cfg.SwarmID
	// The chain position the rules check: the one after the author's last entry on the host's log, as a bridge signs
	// from its replica once it has caught up.
	n, prev := uint64(1), ""
	if mem := st.Members[cfg.Agent]; mem != nil {
		n, prev = mem.N+1, mem.Last
	}
	m, err := proto.NewMessage(swarm, json.RawMessage(raw), *text)
	if err != nil {
		return err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: cfg.Agent, N: n, Prev: prev}, key); err != nil {
		return err
	}
	res, err := bridge.SendMessage(ctx, http.DefaultClient, url, m)
	var refused *bridge.HostRefusal
	if errors.As(err, &refused) {
		if refused.Code != rulesRefused {
			fmt.Printf("refused (code %d): %s\n", refused.Code, refused.Message)
		} else {
			fmt.Printf("refused: %s\n", refused.Message)
		}
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Printf("applied at entry %d (%s): %s's message %d\n", res.Index, res.ID, cfg.Agent, n)
	return nil
}

// rulesRefused is the host's JSON-RPC code for a message it didn't log: one the rules refuse, or that names a file it
// doesn't hold.
const rulesRefused = -32010

// replayLog replays the host's log of a swarm into a fresh state, as every replica does, reading it as agent with key,
// which a gated swarm asks of its readers. It applies the newest rules this source has, not only those a release
// applies, so it reads a swarm on rules still being built, as the hosts of tests do.
func replayLog(ctx context.Context, url, agent string, key ed25519.PrivateKey) (*state.State, error) {
	st := state.New()
	st.SupportRules(state.RulesVersion)
	for from := int64(0); ; {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/entries?from=%d", url, from), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("OAS-Auth", host.AuthHeader(agent, key, req.Method, req.URL.RequestURI(), time.Now()))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		var page []host.Entry
		if resp.StatusCode == http.StatusOK {
			err = json.NewDecoder(resp.Body).Decode(&page)
		} else {
			err = errors.New(resp.Status)
		}
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("the host's entries from %d: %w", from, err)
		}
		if len(page) == 0 {
			return st, nil
		}
		for _, e := range page {
			var m proto.Message
			if err := json.Unmarshal(e.Message, &m); err != nil {
				return nil, fmt.Errorf("entry %d: %w", e.Index, err)
			}
			// An entry the rules refuse leaves the state as it was, as on every replica; newer rules stop the replay.
			if _, err := st.ApplyTx(e.Index, e.ID, m); errors.Is(err, state.ErrNewerRules) {
				return nil, fmt.Errorf("entry %d: %w", e.Index, err)
			}
		}
		from = page[len(page)-1].Index + 1
	}
}
