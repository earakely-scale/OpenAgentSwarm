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
	"sync"
	"time"

	"github.com/gowebpki/jcs"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Query is what the device asks the host for: a proposal by its id, or, for a proposal the person is about to sign,
// the change by its type and value and the entries it cites as its evidence, by log index.
type Query struct {
	Proposal string
	Type     string
	Value    string
	Evidence []int64
}

// View is a swarm as its host's record proves it: the checkpoint, the keys its state names, the leaves the record
// proved (an absent leaf's value nil), for a proposal the proposal and the proposal.create that opened it, and the
// entries the query cites, in its order.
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
	Evidence   []Evidence
}

// Evidence is an entry of the swarm's log that the checkpoint proves, as the person reads it: its kind (its action's,
// empty for a message that carries none), its author and its text, the author's words.
type Evidence struct {
	Index  int64
	ID     string
	Kind   string
	Author string
	Text   string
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
// swarm id alone. A host committee's leader changes every epoch, and a host that handed the log on serves it frozen
// (the genesis host for good), so Read also asks, all at once, each host the record's proved policy names as a
// standby, at <standby>/s/<handle> (at most state.MaxStandbys), and keeps the newest record that checks, of the latest
// tenure and then the largest size, as a child's bridge follows its parent's hosts. A host that answers 404 is passed
// over: a member that doesn't lead serves no swarm there.
func Read(ctx context.Context, c *http.Client, swarmURL, swarm string, q Query) (*View, error) {
	swarmURL = strings.TrimSuffix(swarmURL, "/")
	best := readAt(ctx, c, swarmURL, swarm, q)
	if best.err != nil {
		var a *answer
		if errors.As(best.err, &a) {
			return nil, a.explain(swarmURL, swarm)
		}
		return nil, best.err
	}
	hosts := standbyHosts(best.rec.Leaves, swarmURL)
	reads := make([]record, len(hosts))
	var wg sync.WaitGroup
	for i, u := range hosts {
		wg.Add(1)
		go func() { defer wg.Done(); reads[i] = readAt(ctx, c, u, swarm, q) }()
	}
	wg.Wait()
	var unread []string
	for _, r := range reads {
		var a *answer
		switch {
		case r.err == nil:
			if r.after(best) {
				best = r
			}
		case errors.As(r.err, &a) && a.code == http.StatusNotFound:
		default:
			why := r.err
			var ue *url.Error
			if errors.As(why, &ue) {
				why = ue.Err // it names the address again
			}
			unread = append(unread, fmt.Sprintf("%s (%v)", r.url, why))
		}
	}
	v, err := Check(*best.rec, swarm, q)
	var none *noProposal
	if errors.As(err, &none) {
		return nil, none.explain(best.url, unread)
	}
	return v, err
}

// record is a host's person record as the device read it, the checkpoint its keys check, or why it has none.
type record struct {
	url string
	rec *host.PersonRecord
	got *fed.Checked
	err error
}

// after says whether r is past o: a later tenure, or a larger size in the same one.
func (r record) after(o record) bool {
	return r.got.Keys.Tenure > o.got.Keys.Tenure ||
		r.got.Keys.Tenure == o.got.Keys.Tenure && r.got.Checkpoint.Size > o.got.Checkpoint.Size
}

// readAt asks the host at swarmURL for its person record and checks its keys and checkpoint from the swarm id.
func readAt(ctx context.Context, c *http.Client, swarmURL, swarm string, q Query) record {
	r := record{url: swarmURL}
	if r.rec, r.err = fetch(ctx, c, swarmURL, q); r.err == nil {
		r.got, r.err = checkKeys(*r.rec, swarm)
	}
	return r
}

// standbyHosts are the swarm URLs, <standby>/s/<handle>, at which the standbys the record's policy leaf names would
// serve the swarm swarmURL names, other than swarmURL, at most state.MaxStandbys. The leaf is the anchor leaf the
// record's checkpoint proves (checkKeys).
func standbyHosts(leaves []fed.Leaf, swarmURL string) []string {
	i := strings.LastIndex(swarmURL, "/s/")
	if i < 0 {
		return nil
	}
	handle := swarmURL[i+len("/s/"):]
	var p struct {
		Standbys []struct {
			URL string `json:"url"`
		} `json:"standbys"`
	}
	for _, l := range leaves {
		if l.Key == "policy" && l.Value != nil {
			_ = json.Unmarshal(l.Value, &p)
		}
	}
	var hosts []string
	for _, sb := range p.Standbys[:min(len(p.Standbys), state.MaxStandbys)] {
		u, err := url.Parse(sb.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			continue
		}
		h := strings.TrimSuffix(sb.URL, "/") + "/s/" + handle
		if h != swarmURL && !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// answer is a host's answer to the device that isn't a record: its status and its words.
type answer struct {
	status string
	code   int
	words  string
}

func (a *answer) Error() string {
	return fmt.Sprintf("the host answered %s: %s", a.status, clip(a.words))
}

// explain is what the device says of an answer from the host its share link names.
func (a *answer) explain(swarmURL, swarm string) error {
	switch {
	case a.code == http.StatusUnauthorized:
		return fmt.Errorf("the host serves the swarm's state only to its members (%s: %s): this swarm takes a "+
			"password, and a person's device can't read it yet, since it holds no member key; reading with the bound "+
			"person key comes later, and until then the person of a swarm that takes a password votes through their "+
			"agent", a.status, clip(a.words))
	case a.code == http.StatusNotFound && a.words == "no such swarm":
		return fmt.Errorf("the host at %s serves no swarm under that name (%s: %s): check the link; a host that "+
			"handed swarm %s on to another member of its committee stops serving it, so sign with the share link oas "+
			"share prints on your agent's machine now, which names the host that serves the swarm", swarmURL,
			a.status, clip(a.words), swarm)
	case a.code == http.StatusNotFound:
		return fmt.Errorf("the host serves no record of the swarm a person's device can check (%s: %s): a person "+
			"signs in a swarm on rules %d or later, whose checkpoints carry its state map's root, at the swarm's own "+
			"URL, from a host that serves its person record", a.status, clip(a.words), host.PersonMinRules)
	}
	return a
}

// noProposal is a record whose state holds no proposal of the id asked for.
type noProposal struct {
	id    string
	size  int64
	round uint64
}

func (e *noProposal) Error() string {
	return fmt.Sprintf("the swarm holds no proposal %s at the checkpoint its record proves (size %d, round %d)",
		e.id, e.size, e.round)
}

// explain is what the device says of a proposal the newest record it read, at swarmURL, doesn't hold, the hosts that
// gave it no record it could check named in unread. With every host read, the proposal may be newer than the
// checkpoints they serve, or the swarm may be changing host, and a minute's wait shows it; else a host it couldn't read
// may hold it, and waiting won't show it here.
func (e *noProposal) explain(swarmURL string, unread []string) error {
	if len(unread) == 0 {
		return fmt.Errorf("the swarm holds no proposal %s at the newest checkpoint its hosts serve (%s, size %d, "+
			"round %d): check the id; a proposal opened in the last minute, or while the swarm changes host, shows once "+
			"a checkpoint covers it, so try again in a minute, and if it still doesn't show, sign with the share link "+
			"oas share prints on your agent's machine now, which names the host that serves the swarm", e.id, swarmURL,
			e.size, e.round)
	}
	return fmt.Errorf("the swarm holds no proposal %s at the newest checkpoint this device could read (%s, size %d, "+
		"round %d), and %s gave it no record it could check: check the id; if it's right, the swarm may be at one of "+
		"those hosts now, and waiting won't show it here, so sign with the share link oas share prints on your agent's "+
		"machine now, which names the host that serves the swarm", e.id, swarmURL, e.size, e.round,
		strings.Join(unread, ", "))
}

// fetch asks the host at swarmURL for its person record for q: an *answer when it answers anything but one.
func fetch(ctx context.Context, c *http.Client, swarmURL string, q Query) (*host.PersonRecord, error) {
	v := url.Values{"since": {"0.0"}}
	if q.Proposal != "" {
		v.Set("proposal", q.Proposal)
	}
	if q.Type != "" {
		v.Set("type", q.Type)
		v.Set("value", q.Value)
	}
	if len(q.Evidence) > 0 {
		ev := make([]string, len(q.Evidence))
		for i, e := range q.Evidence {
			ev[i] = strconv.FormatInt(e, 10)
		}
		v.Set("evidence", strings.Join(ev, ","))
	}
	var resp *http.Response
	for try := 1; ; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, swarmURL+"/person?"+v.Encode(), nil)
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
		return nil, &answer{status: resp.Status, code: resp.StatusCode, words: strings.TrimSpace(string(msg))}
	}
	var rec host.PersonRecord
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRecord)).Decode(&rec); err != nil {
		return nil, fmt.Errorf("the host's record: %w", err)
	}
	return &rec, nil
}

// Check checks a person record of swarm for q: the genesis is the swarm's, each handover checks under the keys before
// it, the checkpoint under the newest (cosigned by the witness quorum where the swarm has witnesses, signed by its
// host where it has none), every leaf against the checkpoint's state root, a proposal's proposal.create is the entry
// whose id is the proposal's thread, signed by its proposer, proposing its change, and each entry the query cites is
// in the checkpoint's log at its index.
func Check(rec host.PersonRecord, swarm string, q Query) (*View, error) {
	got, err := checkKeys(rec, swarm)
	if err != nil {
		return nil, err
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
			return nil, &noProposal{id: q.Proposal, size: got.Checkpoint.Size, round: v.Round}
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
	if v.Evidence, err = cited(rec.Evidence, got.Checkpoint, q.Evidence); err != nil {
		return nil, err
	}
	return v, nil
}

// cited checks the entries a record serves for the evidence want: each at the index want names, in its order, in the
// log of the checkpoint cp by its inclusion proof, and a message, read as data.
func cited(es []host.ProvedEntry, cp *tlog.Checkpoint, want []int64) ([]Evidence, error) {
	if len(es) != len(want) {
		return nil, fmt.Errorf("the host served %d entries for the %d the proposal cites", len(es), len(want))
	}
	var out []Evidence
	for k, i := range want {
		e := es[k]
		if i >= cp.Size {
			return nil, fmt.Errorf("entry %d isn't in the log the swarm's checkpoint covers, entries 0 to %d: an entry "+
				"logged in the last minute shows once a checkpoint covers it, so try again in a minute", i, cp.Size-1)
		}
		c, err := jcs.Transform(e.Message)
		if err != nil {
			return nil, fmt.Errorf("entry %d the host served: %w", i, err)
		}
		leaf := tlog.LeafFor(c)
		if e.Index != i || len(e.Inclusion) > 63 || tlog.CheckInclusion(e.Inclusion, cp.Size, cp.Root, i, leaf) != nil {
			return nil, fmt.Errorf("the host served, for entry %d, an entry the swarm's checkpoint doesn't prove is "+
				"its log's entry %d", i, i)
		}
		var m proto.Message
		if err := json.Unmarshal(c, &m); err != nil {
			return nil, fmt.Errorf("entry %d: %w", i, err)
		}
		meta, _ := m.SwarmMeta()
		a, _ := m.Action()
		out = append(out, Evidence{Index: i, ID: "sha256:" + hex.EncodeToString(leaf), Kind: a.Kind,
			Author: meta.Author, Text: m.Text()})
	}
	return out, nil
}

// checkKeys checks a person record's keys and checkpoint from the swarm id: the genesis is the swarm's, each handover
// checks under the keys before it, and the checkpoint under the newest.
func checkKeys(rec host.PersonRecord, swarm string) (*fed.Checked, error) {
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
	return got, nil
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
