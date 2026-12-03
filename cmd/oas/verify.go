package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// verifyReport is what oas verify found.
type verifyReport struct {
	Entries    int64    `json:"entries"`
	Refused    []string `json:"refused,omitempty"` // entries the rules refuse, which the host should never have logged
	Rules      int      `json:"rules"`
	StateRoot  string   `json:"state_root"`
	Checkpoint *struct {
		Size    int64    `json:"size"`
		Signers []string `json:"signers"`
		Final   bool     `json:"final"`   // cosigned by as many of the policy's witnesses as it requires
		Matches bool     `json:"matches"` // its root is the root of the entries replayed here
	} `json:"checkpoint,omitempty"`
	Problems []string `json:"problems,omitempty"`
}

// runVerify replays a membership's copy of the log from scratch, apart from its bridge, and checks it against the
// host's signed checkpoint: anyone holding a copy can check the swarm's history themselves.
func runVerify(args []string) error {
	fs := newFlagSet("verify", flag.ExitOnError)
	sw := fs.String("swarm", "", "swarm name")
	ag := fs.String("agent", "", "agent id")
	dirFlag := fs.String("dir", "", "membership folder")
	jsonOut := fs.Bool("json", false, "print JSON")
	fs.Parse(args)
	dir := *dirFlag
	if dir == "" {
		var err error
		if dir, err = pickMembership(*sw, *ag); err != nil {
			return err
		}
	}
	cfg, err := bridge.ReadConfig(dir)
	if err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(dir, "entries.jsonl"))
	if err != nil {
		return fmt.Errorf("this membership holds no copy of the log yet: %w", err)
	}
	defer f.Close()
	rep, tree, st := verifyEntries(f)
	rep.StateRoot, rep.Rules = st.Root(), st.RulesIn()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := verifyCheckpoint(ctx, cfg, st, tree, rep); err != nil {
		rep.Problems = append(rep.Problems, "the host's checkpoint: "+err.Error())
	}
	if *jsonOut {
		out, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(out))
	} else {
		fmt.Printf("replayed %d entries from scratch: rules %d, state root %s\n", rep.Entries, rep.Rules, rep.StateRoot)
		for _, r := range rep.Refused {
			fmt.Println("  REFUSED  " + r)
		}
		if c := rep.Checkpoint; c != nil {
			fmt.Printf("host checkpoint at %d, signed by %s; final: %v; matches the replayed log: %v\n", c.Size,
				strings.Join(c.Signers, ", "), c.Final, c.Matches)
		}
		for _, p := range rep.Problems {
			fmt.Println("  PROBLEM  " + p)
		}
	}
	if len(rep.Refused) > 0 || len(rep.Problems) > 0 {
		return errors.New("the log doesn't verify")
	}
	return nil
}

// verifyEntries replays stored entries in order: each one's id must be the hash of its canonical bytes, its signature
// must verify, and the rules must take it. A cut-off last line, as a crash leaves, ends the copy.
func verifyEntries(r io.Reader) (*verifyReport, *tlog.Tree, *state.State) {
	rep, tree, st := &verifyReport{}, &tlog.Tree{}, state.New()
	frozen := false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var e host.Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			break
		}
		if e.Index != rep.Entries {
			rep.Problems = append(rep.Problems, fmt.Sprintf("entry %d is out of order (expected %d)", e.Index, rep.Entries))
			break
		}
		leaf := tlog.LeafFor(e.Message)
		if id := "sha256:" + hex.EncodeToString(leaf); id != e.ID {
			rep.Problems = append(rep.Problems, fmt.Sprintf("entry %d: its id doesn't match its bytes", e.Index))
			break
		}
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			rep.Problems = append(rep.Problems, fmt.Sprintf("entry %d: %v", e.Index, err))
			break
		}
		if c, err := proto.Canonical(m); err != nil || !bytes.Equal(c, e.Message) {
			rep.Problems = append(rep.Problems, fmt.Sprintf("entry %d isn't in canonical form", e.Index))
			break
		}
		if frozen {
			// Past rules this build doesn't apply, an entry is checked only for its signature and its place in the
			// tree, which the host's checkpoint covers.
			if _, err := proto.Verify(m); err != nil {
				rep.Refused = append(rep.Refused, fmt.Sprintf("entry %d: %v", e.Index, err))
			}
		} else if _, err := st.ApplyTx(e.Index, e.ID, m); err != nil {
			if errors.Is(err, state.ErrNewerRules) {
				rep.Problems = append(rep.Problems, fmt.Sprintf("entry %d: %v; the state stops before it, and the "+
					"entries from it on are checked only for their signatures and against the host's checkpoint",
					e.Index, err))
				frozen = true
				if _, err := proto.Verify(m); err != nil {
					rep.Refused = append(rep.Refused, fmt.Sprintf("entry %d: %v", e.Index, err))
				}
			} else {
				rep.Refused = append(rep.Refused, fmt.Sprintf("entry %d: %v", e.Index, err))
			}
		}
		tree.Add(leaf)
		rep.Entries++
	}
	return rep, tree, st
}

// verifyCheckpoint fetches the host's checkpoint, checks its signatures (the host's, and the witnesses' the policy
// names), and compares its root with the replayed log's.
func verifyCheckpoint(ctx context.Context, cfg bridge.Config, st *state.State, tree *tlog.Tree, rep *verifyReport) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(cfg.SwarmURL, "/")+"/checkpoint", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}
	witnesses, quorum := st.Policy.WitnessRule()
	if len(witnesses) == 0 && cfg.WitnessVKey != "" {
		witnesses, quorum = []string{cfg.WitnessVKey}, 1
	}
	cp, err := tlog.ParseCheckpoint(raw, cfg.HostVKey, witnesses...)
	if err != nil {
		return err
	}
	rep.Checkpoint = &struct {
		Size    int64    `json:"size"`
		Signers []string `json:"signers"`
		Final   bool     `json:"final"`
		Matches bool     `json:"matches"`
	}{Size: cp.Size, Signers: cp.Signers, Final: tlog.Cosigners(raw, witnesses) >= quorum}
	if cp.Size > tree.Size() {
		rep.Problems = append(rep.Problems, fmt.Sprintf("the host's log is at %d, this copy at %d: let the bridge "+
			"catch up, then verify again", cp.Size, tree.Size()))
		return nil
	}
	root, err := tree.Root(cp.Size)
	if err != nil {
		return err
	}
	rep.Checkpoint.Matches = root == cp.Root
	if !rep.Checkpoint.Matches {
		rep.Problems = append(rep.Problems, fmt.Sprintf("the host signed size %d with root %s, but the replayed log's "+
			"root there is %s", cp.Size, base64.StdEncoding.EncodeToString(cp.Root[:]),
			base64.StdEncoding.EncodeToString(root[:])))
	}
	return nil
}
