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
	"slices"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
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
	// RelayFork is what the check of a proof that a relay signed two histories of the swarm's mailbox, or a follow note
	// that lies about its decision, found: the membership's relay-fork.json, or the file --relay-fork names.
	RelayFork *verifyFork `json:"relay_fork,omitempty"`
	// Reference is what the check of a rules-6 cross-swarm reference (fed.Reference) found, when --reference names one.
	Reference *fed.Found `json:"reference,omitempty"`
	Problems  []string   `json:"problems,omitempty"`

	named map[string]string // each relay key the replayed log's policy named, and how it first named it
	keys  logKeys           // each tenure's host key and the witness rule from each size on, as the replay saw them
}

// logKeys is what a replay saw of each tenure's host key and of the witness rule from each size on: a reference made
// under an earlier host, before an exit, or earlier witnesses checks under those, not the state's current ones.
type logKeys struct {
	hosts map[int]string
	rules []witnessRuleAt
}

type witnessRuleAt struct {
	from   int64
	vkeys  []string
	quorum int
}

// note records the host key of the state's tenure and its witness rule, as of a log of size entries.
func (k *logKeys) note(size int64, st *state.State) {
	if k.hosts == nil {
		k.hosts = map[int]string{}
	}
	if _, ok := k.hosts[st.Tenure]; !ok && st.HostKey != "" {
		k.hosts[st.Tenure] = st.HostKey
	}
	vkeys, quorum := st.Policy.WitnessRule()
	if n := len(k.rules); n > 0 && slices.Equal(k.rules[n-1].vkeys, vkeys) && k.rules[n-1].quorum == quorum {
		return
	}
	k.rules = append(k.rules, witnessRuleAt{from: size, vkeys: vkeys, quorum: quorum})
}

// at is the host key of tenure and the witness rule of a checkpoint of size, when the replay saw them.
func (k *logKeys) at(tenure int, size int64) (string, []string, int, bool) {
	host, ok := k.hosts[tenure]
	if !ok {
		return "", nil, 0, false
	}
	for i := len(k.rules) - 1; i >= 0; i-- {
		if k.rules[i].from <= size {
			return host, k.rules[i].vkeys, k.rules[i].quorum, true
		}
	}
	return "", nil, 0, false
}

// verifyFork is a checked relay fork proof (relay.Fork). Its kind is "checkpoints", two checkpoints of one size with
// two roots, "receipts", a checkpoint the relay's receipts of its entries contradict, or "note", a follow note whose
// decision the relay's own witnessed mailbox shows isn't the first notice of its tenure.
type verifyFork struct {
	File   string `json:"file"`
	Relay  string `json:"relay"`           // the relay's note key, as the proof names it
	Named  string `json:"named,omitempty"` // how the swarm's log named that relay
	Kind   string `json:"kind"`
	Size   int64  `json:"size,omitempty"` // the size of the checkpoint the proof is about
	Checks bool   `json:"checks"`         // the relay signed two histories of this swarm's mailbox, or a lying note
}

// runVerify replays a membership's copy of the log from scratch, apart from its bridge, and checks it against the
// host's signed checkpoint: anyone holding a copy can check the swarm's history themselves.
func runVerify(args []string) error {
	fs := newFlagSet("verify", flag.ExitOnError)
	sw := fs.String("swarm", "", "swarm name")
	ag := fs.String("agent", "", "agent id")
	dirFlag := fs.String("dir", "", "membership folder")
	jsonOut := fs.Bool("json", false, "print JSON")
	forkFile := fs.String("relay-fork", "", "a relay fork proof to check, in place of the membership's relay-fork.json")
	refFile := fs.String("reference", "", "a reference to a child's result this swarm cited (rules 6), checked under "+
		"the host key and witness rule the replayed log holds")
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
	if *forkFile != "" {
		verifyRelayFork(*forkFile, cfg.SwarmID, rep, true)
	} else {
		verifyRelayFork(filepath.Join(dir, "relay-fork.json"), cfg.SwarmID, rep, false)
	}
	if *refFile != "" {
		verifyReference(*refFile, cfg.SwarmID, st, tree, rep)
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
		if f := rep.RelayFork; f != nil && f.Checks && f.Kind == "note" {
			fmt.Printf("%s: relay %s (%s) signed a follow note whose decision isn't the first notice of its tenure in "+
				"its mailbox, as its checkpoint of %d entries shows; the proof checks under its key\n", f.File, f.Relay,
				f.Named, f.Size)
		} else if f != nil && f.Checks {
			fmt.Printf("%s: relay %s (%s) signed two histories of the swarm's mailbox: %s; the proof checks under "+
				"its key\n", f.File, f.Relay, f.Named, map[string]string{
				"checkpoints": fmt.Sprintf("two checkpoints of %d entries with two roots", f.Size),
				"receipts":    fmt.Sprintf("a checkpoint of %d entries that its receipts of them contradict", f.Size)}[f.Kind])
		}
		if f := rep.Reference; f != nil {
			fmt.Printf("%s: task %s was accepted on the child's result, cited at its state %s (size %d); the child is "+
				"%s in this swarm's checkpoint of %d entries\n", *refFile, f.Task, f.ChildState, f.ChildSize,
				f.ChildStatus, f.Size)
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

// verifyRelayFork checks a relay fork proof (relay.Fork) at path, if there is one, or must be one: of this swarm, by a
// relay the replayed log's policy named, and checking under that relay's key. A proof that checks is a finding about
// the relay, not the log; a file that isn't such a proof is a problem.
func verifyRelayFork(path, swarm string, rep *verifyReport, must bool) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !must {
		return
	}
	v := &verifyFork{File: filepath.Base(path)}
	problem := func(s string) { rep.Problems = append(rep.Problems, v.File+": "+s) }
	if err != nil {
		problem(err.Error())
		return
	}
	rep.RelayFork = v
	var f relay.Fork
	if err := json.Unmarshal(raw, &f); err != nil {
		problem("not a relay fork proof: " + err.Error())
		return
	}
	v.Relay, v.Named, v.Kind = f.Relay, rep.named[f.Relay], f.Kind()
	if cp, err := tlog.ParseCheckpoint([]byte(f.Checkpoint), f.Relay); err == nil {
		v.Size = cp.Size
	}
	switch {
	case f.Swarm != swarm:
		problem(fmt.Sprintf("the proof is about swarm %s, not this one", f.Swarm))
	case v.Named == "":
		problem(fmt.Sprintf("the proof is against relay key %s, which the swarm's log never named as its relay, next "+
			"relay or backup relay", f.Relay))
	default:
		if err := f.Check(); err != nil {
			problem("the proof doesn't check: " + err.Error())
		} else {
			v.Checks = true
		}
	}
}

// verifyReference checks a rules-6 reference (fed.Reference) of this swarm's against the host key and witness rule of
// the tenure and size its parent checkpoint names, as the replayed log held them (the state's current ones when the
// replay saw none), and checks that checkpoint's root against the replayed log's at its size: a reference fetched
// before an exit or a witness change still checks after it, and only one of this log's history does.
func verifyReference(path, swarm string, st *state.State, tree *tlog.Tree, rep *verifyReport) {
	problem := func(s string) { rep.Problems = append(rep.Problems, filepath.Base(path)+": "+s) }
	raw, err := os.ReadFile(path)
	if err != nil {
		problem(err.Error())
		return
	}
	var r fed.Reference
	if err := json.Unmarshal(raw, &r); err != nil {
		problem("not a reference: " + err.Error())
		return
	}
	hostKey := st.HostKey
	vkeys, quorum := st.Policy.WitnessRule()
	var cp *tlog.Checkpoint
	if text, _, ok := strings.Cut(r.Parent.Checkpoint, "\n\n"); ok {
		if c, err := tlog.ParseCheckpointText(text + "\n"); err == nil {
			cp = c
			if _, _, tenure, err := fed.Origin(c.Origin); err == nil {
				if k, v, q, ok := rep.keys.at(tenure, c.Size); ok {
					hostKey, vkeys, quorum = k, v, q
				}
			}
		}
	}
	found, err := fed.VerifyReference(r, hostKey, vkeys, quorum)
	switch {
	case err != nil:
		problem("the reference doesn't check: " + err.Error())
		return
	case found.Parent != swarm:
		problem(fmt.Sprintf("the reference is about swarm %s, not this one", found.Parent))
		return
	}
	if tree != nil && cp != nil && cp.Size <= tree.Size() {
		if root, err := tree.Root(cp.Size); err != nil || root != cp.Root {
			problem(fmt.Sprintf("the reference's checkpoint of size %d isn't this log's", cp.Size))
			return
		}
	}
	rep.Reference = found
}

// verifyEntries replays stored entries in order: each one's id must be the hash of its canonical bytes, its signature
// must verify, and the rules must take it. A cut-off last line, as a crash leaves, ends the copy.
func verifyEntries(r io.Reader) (*verifyReport, *tlog.Tree, *state.State) {
	rep, tree, st := &verifyReport{named: map[string]string{}}, &tlog.Tree{}, state.New()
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
		for _, r := range []struct {
			how string
			r   *state.Relay
		}{{"the relay", st.Policy.Relay}, {"the next relay", st.Policy.NextRelay},
			{"the backup relay", st.Policy.BackupRelay}} {
			if r.r != nil && r.r.VKey != "" && rep.named[r.r.VKey] == "" {
				rep.named[r.r.VKey] = fmt.Sprintf("%s %s from entry %d", r.r.Name, r.how, e.Index)
			}
		}
		tree.Add(leaf)
		rep.Entries++
		rep.keys.note(rep.Entries, st)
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
