package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Under a rules-5 committee the relay's mailbox is a log the swarm's witnesses cosign, and members act on the relay's
// order only once a checkpoint the witness quorum cosigned covers it (relay.go). A witness that never learns the
// mailbox's log cosigns none of it, so the swarm's first handoff waits for good. A witness learns it from the relay's
// list, <relay>/witness/logs, which an oas witness reads through its hosts' lists by default. This file finds a policy
// whose witnesses won't before a member proposes or votes it (committeeGuard), and names the witnesses that don't
// while the relay's entries wait (watchMailbox).

// WitnessHold is what one of the policy's witnesses holds of a relay's mailbox of the swarm, as a bridge found it.
type WitnessHold struct {
	Name string `json:"name"`
	// State is "cosigned" (it holds a checkpoint of the mailbox, of Size entries), "knows" (it knows the mailbox's log
	// and has cosigned none of it yet), "unknown" (it doesn't know the log) or "down" (it didn't answer).
	State string `json:"state"`
	Size  int64  `json:"size,omitempty"`
	// Follows says whether the witness reads the relay's list, directly or by following the lists of the host this
	// bridge follows, when the witness says where it learns logs (GET /witness/sources); nil when it doesn't say.
	Follows *bool `json:"follows,omitempty"`
}

// willCosign says whether the witness cosigns the mailbox, or will once the relay asks it to.
func (h WitnessHold) willCosign() bool {
	return h.State == "cosigned" || h.State == "knows" || h.Follows != nil && *h.Follows
}

// unsure says whether the witness didn't answer, or doesn't know the mailbox and doesn't say whether it will learn it.
func (h WitnessHold) unsure() bool {
	return !h.willCosign() && (h.State == "down" || h.Follows == nil)
}

// Describe says what the witness holds of the mailbox, in a phrase.
func (h WitnessHold) Describe() string {
	switch {
	case h.State == "cosigned":
		return fmt.Sprintf("%s holds it to %d", h.Name, h.Size)
	case h.State == "knows":
		return h.Name + " knows it and has cosigned none of it yet"
	case h.State == "down":
		return h.Name + " doesn't answer"
	case h.Follows == nil:
		return h.Name + " doesn't know its log and doesn't say where it learns logs"
	case *h.Follows:
		return h.Name + " doesn't know its log yet and reads the relay's list"
	}
	return h.Name + " doesn't know its log and doesn't read the relay's list"
}

// probeWitnesses asks each witness what it holds of rp's mailbox of the swarm, and where it learns logs. hostList is
// the list of the host this bridge follows, whose /witness/lists names the relay's.
func probeWitnesses(ctx context.Context, client *http.Client, rp state.Relay, swarm, hostList string,
	ws []state.Witness) []WitnessHold {
	origin := relay.MailboxOrigin(rp.VKey, swarm)
	relayList := strings.TrimSuffix(rp.URL, "/") + "/witness/logs"
	out := make([]WitnessHold, len(ws))
	var wg sync.WaitGroup
	for i, w := range ws {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = probeWitness(ctx, client, w, origin, rp.VKey, relayList, hostList)
		}()
	}
	wg.Wait()
	return out
}

func probeWitness(ctx context.Context, client *http.Client, w state.Witness, origin, vkey, relayList,
	hostList string) WitnessHold {
	h := WitnessHold{Name: w.Name, State: "down"}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	base := strings.TrimSuffix(w.URL, "/")
	if status, raw, err := fetch(ctx, client, base+"/"+relay.OriginHash(origin)+"/checkpoint"); err == nil {
		switch status {
		case http.StatusOK:
			if cp, err := tlog.ParseCheckpoint(raw, vkey); err == nil && cp.Origin == origin {
				h.State, h.Size = "cosigned", cp.Size
			}
		case http.StatusNoContent:
			h.State = "knows"
		case http.StatusNotFound:
			h.State = "unknown"
		}
	}
	if status, raw, err := fetch(ctx, client, base+"/witness/sources"); err == nil && status == http.StatusOK {
		var src struct {
			FollowLists bool     `json:"follow_lists"`
			Lists       []string `json:"lists"`
		}
		if json.Unmarshal(raw, &src) == nil {
			f := slices.Contains(src.Lists, relayList) || src.FollowLists && slices.Contains(src.Lists, hostList)
			h.Follows = &f
		}
	}
	return h
}

func fetch(ctx context.Context, client *http.Client, url string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, raw, err
}

// hostListLocked is the witness list of the host this bridge follows. Call with b.mu held.
func (b *Bridge) hostListLocked() string {
	u := b.cfg.SwarmURL
	if i := strings.LastIndex(u, "/s/"); i >= 0 {
		u = u[:i]
	}
	return strings.TrimSuffix(u, "/") + "/witness/logs"
}

// ErrMailboxUnwitnessed refuses a policy.set that would leave a committee hosting on a relay whose mailbox fewer
// than the witness quorum will cosign.
var ErrMailboxUnwitnessed = errors.New("the relay's mailbox wouldn't be witnessed")

// committeeGuard checks a policy.set before this member proposes it or votes for it: one that starts a committee
// hosting, or changes the witnesses or a relay while one hosts, leaves the swarm acting on its relay's order only
// through a mailbox the policy's witnesses cosign. It asks each witness of the policy the change leaves what it holds
// of each relay's mailbox that policy names, and where it learns logs. It refuses (ErrMailboxUnwitnessed) when the
// witnesses that answered leave fewer than the quorum able to cosign, and warns when some didn't answer or don't say.
// A rules.set onto rules 5 changes nothing the relay does, so it only warns, ahead of a committee voted on later.
func (b *Bridge) committeeGuard(ctx context.Context, typ, value string) (string, error) {
	if typ == "rules.set" && value == "5" {
		b.mu.Lock()
		p, hostList, swarm := b.st.Policy, b.hostListLocked(), b.cfg.SwarmID
		b.mu.Unlock()
		refuse, warn := b.mailboxWitnessing(ctx, p, swarm, hostList)
		if all := append(refuse, warn...); len(all) > 0 {
			return "on rules 5 voters can turn a committee on, which acts on the relay's order only once the witness " +
				"quorum cosigns its mailbox; before they do, the witnesses must read the relay's list: " +
				strings.Join(all, ". "), nil
		}
		return "", nil
	}
	if typ != "policy.set" {
		return "", nil
	}
	var c struct {
		Committee     *state.Committee `json:"committee"`
		Relay         *state.Relay     `json:"relay"`
		BackupRelay   *state.Relay     `json:"backup_relay"`
		Witnesses     *[]state.Witness `json:"witnesses"`
		WitnessQuorum *int             `json:"witness_quorum"`
	}
	if json.Unmarshal([]byte(value), &c) != nil {
		return "", nil // the rules refuse it
	}
	b.mu.Lock()
	p, on, rules := b.st.Policy, b.st.CommitteeOn() != nil, b.st.RulesIn()
	hostList, swarm := b.hostListLocked(), b.cfg.SwarmID
	b.mu.Unlock()
	if rules < 5 {
		return "", nil
	}
	if c.Committee != nil {
		p.Committee = nil
		if *c.Committee != (state.Committee{}) {
			cc := *c.Committee
			p.Committee = &cc
		}
	}
	starts := !on && p.Committee != nil && len(p.Standbys) >= state.MinCommittee
	changes := c.Witnesses != nil || c.WitnessQuorum != nil || c.Relay != nil || c.BackupRelay != nil
	if !starts && !(on && p.Committee != nil && changes) {
		return "", nil
	}
	if c.Witnesses != nil {
		p.Witnesses = *c.Witnesses
	}
	if c.WitnessQuorum != nil {
		p.WitnessQuorum = *c.WitnessQuorum
	}
	set := func(r *state.Relay) *state.Relay {
		if *r == (state.Relay{}) {
			return nil
		}
		x := *r
		return &x
	}
	if c.Relay != nil {
		p.Relay = set(c.Relay) // while a committee hosts it waits in next_relay, and orders the tenures after
	}
	if c.BackupRelay != nil {
		p.BackupRelay = set(c.BackupRelay)
	}
	refuse, warn := b.mailboxWitnessing(ctx, p, swarm, hostList)
	if len(refuse) > 0 {
		return "", fmt.Errorf("%w: under a committee members act on the relay's order only once the witness quorum "+
			"cosigns its mailbox, so the swarm's first handoff would wait for good. %s. A person can send it anyway "+
			"from a terminal with --force", ErrMailboxUnwitnessed, strings.Join(refuse, ". "))
	}
	if len(warn) > 0 {
		return "under a committee members act on the relay's order only once the witness quorum cosigns its " +
			"mailbox, and this bridge couldn't confirm it will: " + strings.Join(warn, ". "), nil
	}
	return "", nil
}

// mailboxWitnessing asks policy p's witnesses about the mailbox of each relay p names: refuse says, for each relay,
// that the witnesses that answered leave fewer than the quorum able to cosign it, and warn that some didn't answer
// or don't say, so they might.
func (b *Bridge) mailboxWitnessing(ctx context.Context, p state.Policy, swarm, hostList string) (refuse,
	warn []string) {
	_, quorum := p.WitnessRule()
	if len(p.Witnesses) == 0 || quorum == 0 {
		return nil, nil // a quorum of none: the relay's own signature witnesses its mailbox
	}
	for _, r := range []*state.Relay{p.Relay, p.NextRelay, p.BackupRelay} {
		if r == nil || r.VKey == "" {
			continue
		}
		holds := probeWitnesses(ctx, b.client, *r, swarm, hostList, p.Witnesses)
		will, unsure := 0, 0
		var lacking []string
		for _, h := range holds {
			switch {
			case h.willCosign():
				will++
			case h.unsure():
				unsure++
				lacking = append(lacking, h.Describe())
			default:
				lacking = append(lacking, h.Describe())
			}
		}
		why := fmt.Sprintf("relay %s: %d of the policy's %d witnesses must cosign its mailbox of this swarm, and %d "+
			"will (%s)", r.Name, quorum, len(holds), will, strings.Join(lacking, "; "))
		switch {
		case will >= quorum:
		case will+unsure >= quorum:
			warn = append(warn, why)
		default:
			refuse = append(refuse, why+fmt.Sprintf(". Have them read %s/witness/logs: an oas witness reads it "+
				"through its hosts' lists by default, and one run with --follow-lists=false or an older one needs "+
				"--log-list %s/witness/logs", strings.TrimSuffix(r.URL, "/"), strings.TrimSuffix(r.URL, "/")))
		}
	}
	return refuse, warn
}

// mailboxPatience is how long the relay's entries wait for the witnesses before a bridge asks them why.
const mailboxPatience = 20 * time.Second

// noteMailboxLocked records the relay entries this bridge read that wait for a witnessed checkpoint, and whether the
// host.move of the member the log is frozen for is among them: that member did its part, and the handoff waits on
// the witnesses. Call with b.mu held.
func (b *Bridge) noteMailboxLocked(waiting []relay.Entry) {
	b.mailboxWaiting, b.mailboxMove = len(waiting), false
	for _, e := range waiting {
		var m proto.Message
		var n struct {
			Statement struct {
				Tenure int           `json:"tenure"`
				Target state.Standby `json:"target"`
			} `json:"statement"`
		}
		if b.st.Moving == nil || json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && a.Kind == "host.move" && a.Decode(&n) == nil &&
			n.Statement.Tenure == b.st.Tenure+1 && n.Statement.Target.Key == b.st.Moving.Key {
			if meta, err := m.SwarmMeta(); err == nil && meta.Key == b.st.Moving.Key {
				b.mailboxMove = true
			}
		}
	}
	switch {
	case len(waiting) == 0:
		b.mailboxSince, b.mailboxHolds, b.mailboxAlarm = time.Time{}, nil, ""
		b.resolve("mailbox")
	case b.mailboxSince.IsZero():
		b.mailboxSince = time.Now()
	}
}

// watchMailbox asks the policy's witnesses, once the relay's entries have waited mailboxPatience for a witnessed
// checkpoint, what they hold of its mailbox, and raises a RELAY alarm naming what each holds and the list to read: no
// notice the relay holds decides anything until they cosign it, so a handoff waits on them. Its text changes only when
// a witness's answer does.
func (b *Bridge) watchMailbox(ctx context.Context) {
	b.mu.Lock()
	rp, rule := b.readingRelayLocked(), b.mailboxRuleLocked()
	patience := max(proto.Paced(mailboxPatience), 3*b.RelayEvery)
	due := rp != nil && rule.on && b.mailboxWaiting > 0 && time.Since(b.mailboxSince) > patience &&
		time.Since(b.mailboxProbed) > patience
	var ws []state.Witness
	hostList, swarm := b.hostListLocked(), b.cfg.SwarmID
	if due {
		ws, rp = append(ws, b.st.Policy.Witnesses...), &state.Relay{Name: rp.Name, URL: rp.URL, VKey: rp.VKey}
	}
	b.mu.Unlock()
	if !due {
		return
	}
	holds := probeWitnesses(ctx, b.client, *rp, swarm, hostList, ws)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mailboxProbed, b.mailboxHolds = time.Now(), holds
	if b.mailboxWaiting == 0 {
		return
	}
	var each []string
	for _, h := range holds {
		each = append(each, h.Describe())
	}
	list := strings.TrimSuffix(rp.URL, "/") + "/witness/logs"
	msg := fmt.Sprintf("RELAY %s's mailbox isn't witnessed: entries this bridge read wait for a checkpoint %d of the "+
		"policy's %d witnesses cosigned (%s). No notice on the relay decides anything until then, so a handoff waits "+
		"on the witnesses. A witness learns the mailbox from %s: an oas witness reads it through its hosts' lists by "+
		"default; one run with --follow-lists=false, or an older one, needs --log-list %s", rp.Name, rule.quorum,
		len(holds), strings.Join(each, "; "), list, list)
	if msg != b.mailboxAlarm {
		b.mailboxAlarm = msg
		b.alarmFor("mailbox", msg)
	}
}

// mailboxStatusLocked is the relay mailbox's witnessing as this bridge found it, under a committee. Call with b.mu
// held.
func (b *Bridge) mailboxStatusLocked() map[string]any {
	if !b.mailboxRuleLocked().on {
		return nil
	}
	out := map[string]any{"witnessed": int64(0), "waiting": b.mailboxWaiting}
	if b.mailbox != nil {
		out["witnessed"] = b.mailbox.Size()
	}
	if !b.mailboxSince.IsZero() {
		out["waiting_since"] = b.mailboxSince.UTC().Format(time.RFC3339)
	}
	if len(b.mailboxHolds) > 0 {
		out["witnesses"] = b.mailboxHolds
	}
	return out
}
