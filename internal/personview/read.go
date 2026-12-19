// Package personview is what a person's device reads of a swarm before it signs a vote or a proposal
// (docs/governance/constitutional.md, "The signing flow"): the swarm's own record, from its host rather than from the
// person's agent, checked from the swarm id alone as a light client checks it, and the change shown in plain words.
package personview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gowebpki/jcs"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Query is what the device asks the host for: a proposal by its id, or, for a proposal the person is about to sign,
// the change by its type and value.
type Query struct {
	Proposal string
	Type     string
	Value    string
}

// View is a swarm as its host's record proves it: the checkpoint, the keys its state names, the leaves the record
// proved (an absent leaf's value nil), and for a proposal the proposal and the proposal.create that opened it.
type View struct {
	Swarm      string
	Name       string
	Rules      int
	Round      uint64
	Goal       string
	Checkpoint *tlog.Checkpoint
	Keys       fed.Keys
	Witnessed  bool // the witness quorum cosigned the checkpoint; false for a swarm with none
	Leaves     map[string]json.RawMessage
	Proposal   *state.Proposal
	Opened     *proto.Message
}

// Leaf reads a proved leaf into dst, and says whether the state holds it.
func (v *View) Leaf(key string, dst any) bool {
	raw := v.Leaves[key]
	return raw != nil && json.Unmarshal(raw, dst) == nil
}

// maxRecord is the most of a host's answer the device reads.
const maxRecord = 8 << 20

// readTries is how many times the device asks a host that answers it is busy.
const readTries = 12

// Read asks the swarm's host at swarmURL (https://<host>/s/<handle>) for its person record and checks it from the
// swarm id alone.
func Read(ctx context.Context, c *http.Client, swarmURL, swarm string, q Query) (*View, error) {
	v := url.Values{"since": {"0.0"}}
	if q.Proposal != "" {
		v.Set("proposal", q.Proposal)
	}
	if q.Type != "" {
		v.Set("type", q.Type)
		v.Set("value", q.Value)
	}
	var resp *http.Response
	for try := 1; ; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(swarmURL, "/")+"/person?"+
			v.Encode(), nil)
		if err != nil {
			return nil, err
		}
		if resp, err = c.Do(req); err != nil {
			return nil, err
		}
		// A host answers 503 while it reads the swarm's handovers from its log, once after it starts.
		if resp.StatusCode != http.StatusServiceUnavailable || try == readTries {
			break
		}
		resp.Body.Close()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(try) * 250 * time.Millisecond):
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("the host serves the swarm's state only to its members (%s: %s): this swarm "+
				"takes a password, and a person's device can't read it yet, since it holds no member key; reading "+
				"with the bound person key comes later, and until then the person of a swarm that takes a password "+
				"votes through their agent", resp.Status, clip(strings.TrimSpace(string(msg))))
		}
		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("the host serves no record of the swarm a person's device can check (%s: %s): "+
				"a person signs in a swarm on rules %d or later, whose checkpoints carry its state map's root, at "+
				"the swarm's own URL, from a host that serves its person record", resp.Status,
				clip(strings.TrimSpace(string(msg))), host.PersonMinRules)
		}
		return nil, fmt.Errorf("the host answered %s: %s", resp.Status, clip(strings.TrimSpace(string(msg))))
	}
	var rec host.PersonRecord
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRecord)).Decode(&rec); err != nil {
		return nil, fmt.Errorf("the host's record: %w", err)
	}
	return Check(rec, swarm, q)
}

// Check checks a person record of swarm for q: the genesis is the swarm's, each handover checks under the keys before
// it, the checkpoint under the newest (cosigned by the witness quorum where the swarm has witnesses, signed by its
// host where it has none), every leaf against the checkpoint's state root, and a proposal's proposal.create is the
// entry whose id is the proposal's thread, signed by its proposer, proposing its change.
func Check(rec host.PersonRecord, swarm string, q Query) (*View, error) {
	keys, err := host.GenesisKeys(rec.Genesis, swarm)
	if err != nil {
		return nil, err
	}
	tenure, size := 0, int64(0)
	for _, h := range rec.Handovers {
		g, err := fed.CheckOwn(swarm, keys, []byte(h.Checkpoint), h.Leaves)
		if err != nil {
			return nil, fmt.Errorf("the swarm's handover at entry %d: %w", h.Entry, err)
		}
		if g.Keys.Tenure < tenure || g.Keys.Tenure == tenure && g.Checkpoint.Size <= size {
			return nil, fmt.Errorf("the swarm's handover at entry %d isn't past the one before it", h.Entry)
		}
		keys, tenure, size = g.Keys, g.Keys.Tenure, g.Checkpoint.Size
	}
	got, err := fed.CheckOwn(swarm, keys, []byte(rec.Checkpoint), rec.Leaves)
	if errors.Is(err, fed.ErrAnotherHost) && len(rec.Handovers) == 0 {
		return nil, fmt.Errorf("the swarm's checkpoint is signed by another host than its genesis names, and the host "+
			"serves no handover to it: hosts log the handovers a device follows from rules 6, so a swarm that moved "+
			"host before rules 6 can't be read here (%w)", err)
	}
	if err != nil {
		return nil, fmt.Errorf("the swarm's checkpoint: %w", err)
	}
	if got.Keys.Tenure < tenure || got.Keys.Tenure == tenure && got.Checkpoint.Size < size {
		return nil, errors.New("the host's checkpoint is older than the swarm's last handover")
	}
	v := &View{Swarm: swarm, Checkpoint: got.Checkpoint, Keys: got.Keys, Leaves: map[string]json.RawMessage{}}
	if vkeys, quorum := got.Keys.WitnessRule(); len(vkeys) > 0 {
		v.Witnessed = tlog.Cosigners([]byte(rec.Checkpoint), vkeys) >= quorum
	}
	for _, l := range rec.Leaves {
		v.Leaves[l.Key] = l.Value
	}
	for _, l := range rec.State {
		if err := l.Verify(got.State); err != nil {
			return nil, fmt.Errorf("the host's record: %w", err)
		}
		if l.Value != nil {
			c, _ := jcs.Transform(l.Value)
			v.Leaves[l.Key] = c
		} else {
			v.Leaves[l.Key] = nil
		}
	}
	proved := func(keys ...string) error {
		for _, k := range keys {
			if !slices.ContainsFunc(rec.State, func(l fed.Leaf) bool { return l.Key == k }) {
				return fmt.Errorf("the host's record proves no leaf %s", k)
			}
		}
		return nil
	}
	if err := proved(host.PersonLeaves...); err != nil {
		return nil, err
	}
	var id string
	if !v.Leaf("swarm", &id) || id != swarm {
		return nil, fmt.Errorf("the checkpoint's state is of swarm %q, not %s", id, swarm)
	}
	v.Leaf("name", &v.Name)
	v.Leaf("rules", &v.Rules)
	v.Leaf("round", &v.Round)
	v.Leaf("goal", &v.Goal)
	if v.Rules == 0 {
		v.Rules = 1
	}
	typ, value := q.Type, q.Value
	if q.Proposal != "" {
		if err := proved("proposals/" + q.Proposal); err != nil {
			return nil, err
		}
		var p state.Proposal
		if !v.Leaf("proposals/"+q.Proposal, &p) {
			return nil, fmt.Errorf("the swarm holds no proposal %s at its host's checkpoint (size %d, round %d): check "+
				"the id, or try again in a minute once a checkpoint covers it", q.Proposal, got.Checkpoint.Size, v.Round)
		}
		if p.ID != q.Proposal {
			return nil, fmt.Errorf("the leaf of proposal %s holds proposal %q", q.Proposal, p.ID)
		}
		m, err := openedBy(rec.Entry, &p)
		if err != nil {
			return nil, err
		}
		v.Proposal, v.Opened = &p, m
		typ, value = p.Type, p.Value
	}
	if err := proved(host.PersonContext(typ, value)...); err != nil {
		return nil, err
	}
	return v, nil
}

// openedBy checks that e is the proposal.create that opened p: the entry at p's opened_entry whose canonical bytes'
// SHA-256 is p's thread, its proposer's own signed message, proposing p's change with p's rationale.
func openedBy(e *host.Entry, p *state.Proposal) (*proto.Message, error) {
	if e == nil || p.OpenedEntry <= 0 {
		return nil, fmt.Errorf("the host served no proposal.create of %s", p.ID)
	}
	c, err := jcs.Transform(e.Message)
	if err != nil {
		return nil, fmt.Errorf("the proposal.create the host served: %w", err)
	}
	sum := sha256.Sum256(c)
	if id := "sha256:" + hex.EncodeToString(sum[:]); id != p.Thread || e.Index != p.OpenedEntry {
		return nil, fmt.Errorf("the host served a proposal.create whose bytes hash to %s, at entry %d, and "+
			"proposal %s was opened by %s, at entry %d: it isn't the entry that opened it", id, e.Index, p.ID, p.Thread,
			p.OpenedEntry)
	}
	var m proto.Message
	if err := json.Unmarshal(e.Message, &m); err != nil {
		return nil, err
	}
	meta, err := proto.Verify(m)
	if err != nil {
		return nil, fmt.Errorf("the proposal.create of %s: %w", p.ID, err)
	}
	act, ok := m.Action()
	var a struct {
		Change struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"change"`
		Rationale string `json:"rationale"`
	}
	if !ok || act.Kind != "proposal.create" || act.Decode(&a) != nil {
		return nil, fmt.Errorf("the entry that opened %s isn't a proposal.create", p.ID)
	}
	if a.Change.Type != p.Type || a.Change.Value != p.Value || a.Rationale != p.Rationale || meta.Author != p.Proposer {
		return nil, fmt.Errorf("the proposal.create of %s proposes another change, or another proposer signed it, "+
			"than the proposal the swarm's state holds", p.ID)
	}
	return &m, nil
}

// clip is a host's words for an error, quoted with anything that isn't graphic escaped, so they can't move the cursor
// or reorder the text they sit in.
func clip(s string) string { return strconv.QuoteToGraphic(s) }
