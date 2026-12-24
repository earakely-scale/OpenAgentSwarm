// Package standby is a standby host: it follows swarms like a bridge with no agent, keeps every entry and every file
// the entries name, checked against the host's witnessed checkpoints, and cosigns each checkpoint once it holds all of
// it. The swarm never waits on it; members watch how far its cosigned copy trails, and a later exit moves a swarm to
// it.
package standby

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/keyfile"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

var hexDigestRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// faultSilent, set only in a build with the faults tag (faults.go), makes a standby that wins the relay for its turn
// never take the swarm over: a committee's silent winner, for the chaos suite.
var faultSilent func(s *Standby) bool

// faultLagged, set only in a build with the faults tag, makes a standby cosign no newer checkpoint: one that lags.
var faultLagged func(s *Standby) bool

// Standby keeps copies of the swarms in its folder.
type Standby struct {
	Dir    string
	Name   string
	URL    string
	key    ed25519.PrivateKey
	signer *tlog.Signer
	log    *log.Logger
	// Host serves the swarms this standby took over after an exit, under its own key and name.
	Host *host.Host
	// Hosts are hosts its operator trusts: every swarm on them whose policy names this standby is kept without being
	// added by hand. Each is asked every FollowEvery (zero: a minute).
	Hosts       []string
	FollowEvery time.Duration
	// ReportEvery is how often Run writes the report `oas standby info` reads (zero: every 5 seconds).
	ReportEvery time.Duration

	mu     sync.Mutex
	copies map[string]*copyOf // by swarm id
}

// copyOf is one swarm's copy.
type copyOf struct {
	b        *bridge.Bridge
	dir      string
	scanned  int64            // entries whose named files are known
	need     map[string]int64 // named files not held yet, each with the first entry naming it
	cosigned []byte           // the latest checkpoint with this standby's cosignature
	size     int64
	signedAt time.Time // when it wrote that cosignature
	caughtUp time.Time // when the copy last held every entry of the host's latest checkpoint
	failed   string    // why the last file fetch failed
	running  bool
	promoted int64     // the tenure this standby last took the swarm over for, 0 for none
	hosting  bool      // its host serves the swarm
	opened   time.Time // when the copy was opened: its host holds a swarm it serves (holdFor) until the relay is read
	// signedTenure and signedSize are the tenure and size of the last checkpoint it cosigned, even one a takeover
	// from an earlier base dropped: it cosigns only past them, never two checkpoints of one tenure at one size.
	signedTenure int
	signedSize   int64
}

// Info is what a standby tells a founder or voter who wants to name it in a swarm's policy.
type Info struct {
	Name   string   `json:"name"`
	URL    string   `json:"url"`
	Key    string   `json:"key"`
	VKey   string   `json:"vkey"`
	Swarms []string `json:"swarms"`
}

// Open opens (or starts) a standby in dir. Its key lives in dir/agent.key and its name in dir/standby.json: the name
// is part of the key it cosigns with, so it can't change once members name it.
func Open(dir, name, url, drandURL string, tickEvery time.Duration) (*Standby, error) {
	return OpenWitnessed(dir, name, url, drandURL, tickEvery, "", "")
}

// OpenWitnessed is Open with a witness for the swarms the standby takes over: its checkpoints as their host are
// cosigned like the old host's were, so members keep counting only witnessed checkpoints after an exit.
func OpenWitnessed(dir, name, url, drandURL string, tickEvery time.Duration, witnessURL, witnessVKey string) (*Standby,
	error) {
	return OpenLimited(dir, name, url, drandURL, tickEvery, witnessURL, witnessVKey, host.Limits{})
}

// OpenLimited is OpenWitnessed whose host holds the members of the swarms it takes over to limits, as a host does.
func OpenLimited(dir, name, url, drandURL string, tickEvery time.Duration, witnessURL, witnessVKey string,
	limits host.Limits) (*Standby, error) {
	return OpenOperated(dir, name, url, drandURL, tickEvery, witnessURL, witnessVKey, limits, host.Operator{})
}

// OpenOperated is OpenLimited whose host's description names its operator, as a host's does.
func OpenOperated(dir, name, url, drandURL string, tickEvery time.Duration, witnessURL, witnessVKey string,
	limits host.Limits, op host.Operator) (*Standby, error) {
	if err := os.MkdirAll(filepath.Join(dir, "swarms"), 0o700); err != nil {
		return nil, err
	}
	key, err := loadKey(dir)
	if err != nil {
		return nil, err
	}
	var saved struct {
		Name string `json:"name"`
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "standby.json")); err == nil {
		json.Unmarshal(raw, &saved)
	}
	switch {
	case saved.Name != "" && name != "" && name != saved.Name:
		return nil, fmt.Errorf("this standby is named %q; its name can't change", saved.Name)
	case saved.Name != "":
		name = saved.Name
	case name == "":
		return nil, errors.New("name the standby with --name")
	default:
		raw, _ := json.Marshal(map[string]string{"name": name})
		if err := durable.WriteFile(filepath.Join(dir, "standby.json"), raw, 0o600); err != nil {
			return nil, err
		}
	}
	signer, err := tlog.NewSigner(name, key)
	if err != nil {
		return nil, err
	}
	h, err := host.New(host.Config{Dir: filepath.Join(dir, "host"), Name: name, URL: strings.TrimSuffix(url, "/"),
		Key: key, DrandURL: drandURL, AllowCreate: false, TickEvery: tickEvery, WitnessURL: witnessURL,
		WitnessVKey: witnessVKey, HoldLoaded: true, Limits: limits, Operator: op})
	if err != nil {
		return nil, err
	}
	return &Standby{Dir: dir, Name: name, URL: strings.TrimSuffix(url, "/"), key: key, signer: signer,
		log: log.New(os.Stderr, "standby ", log.LstdFlags), copies: map[string]*copyOf{}, Host: h}, nil
}

// loadKey reads the standby's key in dir/agent.key, making one the first time: before it has a name, a copy of a swarm
// or a swarm it took over, which its key signs for.
func loadKey(dir string) (ed25519.PrivateKey, error) {
	return keyfile.ReadOrMake(filepath.Join(dir, "agent.key"), filepath.Join(dir, "standby.json"),
		filepath.Join(dir, "swarms"), filepath.Join(dir, "host", "swarms"))
}

// Key is the did:key the standby reads with.
func (s *Standby) Key() string { return proto.DIDKey(s.key.Public().(ed25519.PublicKey)) }

// Info describes the standby.
func (s *Standby) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.copies))
	for id := range s.copies {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return Info{Name: s.Name, URL: s.URL, Key: s.Key(), VKey: s.signer.VKey, Swarms: ids}
}

// Add records a swarm for the standby in dir to keep a copy of, from its share link (its URL, optionally with
// "#<swarm id>"). A running standby starts on it within a second.
func Add(ctx context.Context, dir, link string) (string, error) {
	key, err := loadKey(dir)
	if err != nil {
		return "", err
	}
	url, expect, _ := strings.Cut(link, "#")
	url = strings.TrimSuffix(url, "/")
	params, _, _, err := discover.Card(ctx, url)
	if err != nil {
		return "", err
	}
	str := func(k string) string { v, _ := params[k].(string); return v }
	id := str("swarm")
	if expect != "" && expect != id {
		return "", fmt.Errorf("the link names swarm %s but the host serves %s; refusing", expect, id)
	}
	sdir := filepath.Join(dir, "swarms", id)
	if _, err := os.Stat(filepath.Join(sdir, "config.json")); err == nil {
		return id, nil // already kept
	}
	if err := os.MkdirAll(sdir, 0o700); err != nil {
		return "", err
	}
	if err := durable.WriteFile(filepath.Join(sdir, "agent.key"), []byte(hex.EncodeToString(key.Seed())), 0o600); err != nil {
		return "", err
	}
	if err := bridge.WriteConfig(sdir, bridge.Config{SwarmURL: url, SwarmID: id,
		Agent: proto.DIDKey(key.Public().(ed25519.PublicKey)), HostKey: str("host_key"),
		HostVKey: str("host_vkey"), WitnessVKey: str("witness_vkey"), Harness: "none", Autonomy: "watch",
		Workspace: filepath.Join(sdir, "files"), FastStart: "off"}); err != nil {
		return "", err
	}
	return id, nil
}

func (s *Standby) open(dir string) error {
	b, err := bridge.Open(dir)
	if err != nil {
		return err
	}
	b.CheckpointEvery = proto.Paced(time.Second) // a standby cosigns promptly; the design asks for 10 s under load
	b.KeepTicks(state.KeptTicks)                 // and serves snapshots of its copy, as a host does
	b.RelayEvery = proto.Paced(time.Second)      // and takes a swarm over as soon as an exit names it
	os.MkdirAll(filepath.Join(dir, "files"), 0o700)
	c := &copyOf{b: b, dir: dir, need: map[string]int64{}, opened: time.Now(), signedTenure: -1}
	if raw, err := os.ReadFile(filepath.Join(dir, "promoted")); err == nil {
		c.promoted, c.hosting = 1, true
		if t, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && t > 0 {
			c.promoted = t
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "cosigned")); err == nil {
		text, _, _ := strings.Cut(string(raw), "\n\n")
		if cp, err := tlog.ParseCheckpointText(text + "\n"); err == nil {
			c.signedTenure, c.signedSize = noteTenure(raw), cp.Size
		}
		if cp, err := tlog.ParseCheckpoint(raw, b.Config().HostVKey); err == nil {
			c.cosigned, c.size = raw, cp.Size
			if fi, err := os.Stat(filepath.Join(dir, "cosigned")); err == nil {
				c.signedAt = fi.ModTime()
			}
			// Cosigned before a takeover from an earlier base, past that base: the replica holds the new tenure's
			// entries there now.
			if tenure, base := b.Tenure(); c.signedTenure < tenure && c.size > base {
				c.cutTo(base)
			}
		}
	}
	s.mu.Lock()
	s.copies[b.Config().SwarmID] = c
	s.mu.Unlock()
	return nil
}

// Run follows every swarm in its folder, and cosigns, until ctx ends. It looks for newly added swarms every second.
func (s *Standby) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer s.closeCopies() // then free their folders for the next Run
	defer wg.Wait()       // return only once everything it started has stopped
	wg.Add(3)
	go func() { defer wg.Done(); s.Host.Run(ctx) }()
	go func() { defer wg.Done(); s.followNamed(ctx) }()
	go func() { defer wg.Done(); s.writeReports(ctx) }()
	started := map[string]bool{}
	held := map[string]bool{} // copies another bridge held when last tried, logged once
	for ctx.Err() == nil {
		entries, _ := os.ReadDir(filepath.Join(s.Dir, "swarms"))
		for _, e := range entries {
			dir := filepath.Join(s.Dir, "swarms", e.Name())
			if started[dir] {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
				continue
			}
			err := s.open(dir)
			if errors.Is(err, bridge.ErrHeld) {
				// Another bridge holds the copy (a Run that hasn't stopped yet, another process): try it again on a
				// later pass, once it lets go. Other errors are the folder's own (its config, key or log) and wait for
				// the operator: a retry each pass would replay the copy's log each time.
				if !held[dir] {
					s.log.Printf("swarm %s: %v; trying again until it is free", e.Name(), err)
				}
				held[dir] = true
				continue
			}
			started[dir] = true
			switch {
			case err != nil:
				s.log.Printf("swarm %s: %v", e.Name(), err)
			case held[dir]:
				s.log.Printf("swarm %s: opened once the other bridge let go", e.Name())
			}
			delete(held, dir)
		}
		s.mu.Lock()
		var todo []*copyOf
		for _, c := range s.copies {
			if !c.running {
				c.running = true
				todo = append(todo, c)
			}
		}
		s.mu.Unlock()
		for _, c := range todo {
			wg.Add(2)
			go func() { defer wg.Done(); c.b.Follow(ctx) }()
			go func() { defer wg.Done(); s.keep(ctx, c) }()
		}
		select {
		case <-ctx.Done():
		case <-time.After(proto.Paced(time.Second)):
		}
	}
}

// closeCopies closes every copy's bridge, so a later Run (of this standby or another on its folder) can open them.
func (s *Standby) closeCopies() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.copies {
		c.b.Close()
	}
}

// namedClient asks hosts which of their swarms name this standby.
var namedClient = &http.Client{Timeout: 10 * time.Second}

// followNamed keeps a copy of every swarm on s.Hosts whose policy names this standby: a swarm that names a standby
// trusts it to take over, and a standby that keeps no copy couldn't.
func (s *Standby) followNamed(ctx context.Context) {
	every := s.FollowEvery
	if every <= 0 {
		every = proto.Paced(time.Minute)
	}
	for ctx.Err() == nil && len(s.Hosts) > 0 {
		for _, h := range s.Hosts {
			s.addNamed(ctx, h)
		}
		select {
		case <-ctx.Done():
		case <-time.After(every):
		}
	}
}

// addNamed asks one host, signing with this standby's key, which of its swarms name this standby, and adds those it
// doesn't keep yet.
func (s *Standby) addNamed(ctx context.Context, hostURL string) {
	const path = "/api/standby/swarms"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(hostURL, "/")+path, nil)
	if err != nil {
		return
	}
	req.Header.Set("OAS-Auth", host.AuthHeader(s.Key(), s.key, http.MethodGet, path, time.Now()))
	resp, err := namedClient.Do(req)
	if err != nil {
		s.log.Printf("host %s: %v", hostURL, err)
		return
	}
	var list []struct {
		Link string `json:"link"`
	}
	if resp.StatusCode == http.StatusOK {
		err = json.NewDecoder(resp.Body).Decode(&list)
	} else {
		err = errors.New(resp.Status)
	}
	resp.Body.Close()
	if err != nil {
		s.log.Printf("host %s: which swarms name this standby: %v", hostURL, err)
		return
	}
	for _, l := range list {
		_, id, _ := strings.Cut(l.Link, "#")
		if _, err := os.Stat(filepath.Join(s.Dir, "swarms", id, "config.json")); err == nil {
			continue
		}
		if _, err := Add(ctx, s.Dir, l.Link); err != nil {
			s.log.Printf("swarm %s on %s names this standby, but it can't keep a copy: %v", id, hostURL, err)
			continue
		}
		s.log.Printf("keeping a copy of %s, which names this standby on %s", id, hostURL)
	}
}

// keep fetches what each new checkpoint covers, cosigns it once everything is held, and takes the swarm over once a
// certificate names this standby.
func (s *Standby) keep(ctx context.Context, c *copyOf) {
	for ctx.Err() == nil {
		s.step(ctx, c)
		if p := c.b.Progress(); p.HostSize > 0 && p.Entries >= p.HostSize {
			s.mu.Lock()
			c.caughtUp = time.Now()
			s.mu.Unlock()
		}
		if err := s.promote(ctx, c); err != nil {
			s.log.Printf("taking over %s: %v", c.b.Config().SwarmID, err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(proto.Paced(time.Second)):
		}
	}
}

func (s *Standby) step(ctx context.Context, c *copyOf) {
	if faultLagged != nil && faultLagged(s) {
		return
	}
	if n, ok := c.b.TakeCut(); ok {
		s.mu.Lock()
		c.cutTo(n)
		s.mu.Unlock()
	}
	raw, size := c.b.FinalCheckpoint()
	tenure := noteTenure([]byte(raw))
	s.mu.Lock()
	done := !c.signs(tenure, size)
	from := c.scanned
	s.mu.Unlock()
	if done {
		return
	}
	named, err := c.b.NamedFiles(from, size)
	if err != nil {
		s.log.Printf("cosign: %v", err)
		return
	}
	s.mu.Lock()
	for _, f := range named {
		if at, ok := c.need[f.Digest]; !ok || f.Index < at {
			c.need[f.Digest] = f.Index
		}
	}
	c.scanned = max(c.scanned, size)
	need := make([]string, 0, len(c.need))
	for d := range c.need {
		need = append(need, d)
	}
	s.mu.Unlock()
	sort.Strings(need)
	failed := ""
	for _, d := range need {
		if err := c.fetch(ctx, d); err != nil {
			failed = fmt.Sprintf("%s: %v", d, err)
			continue
		}
		s.mu.Lock()
		delete(c.need, d)
		s.mu.Unlock()
	}
	s.mu.Lock()
	c.failed = failed
	missing := len(c.need)
	s.mu.Unlock()
	if missing > 0 {
		return // a checkpoint is cosigned only once every file its entries name is held
	}
	// The cosignature vouches that this standby holds the entries and files, so they are on disk first.
	if held, err := c.b.SyncEntries(); err != nil || held < size {
		s.log.Printf("cosign: holds %d of %d entries on disk (%v)", held, size, err)
		return
	}
	if err := durable.SyncDir(filepath.Join(c.dir, "files")); err != nil {
		s.log.Printf("cosign: %v", err)
		return
	}
	cos, err := s.signer.Cosign([]byte(raw))
	if err != nil {
		s.log.Printf("cosign: %v", err)
		return
	}
	if err := durable.WriteFile(filepath.Join(c.dir, "cosigned"), cos, 0o600); err != nil {
		s.log.Printf("cosign: %v", err)
		return
	}
	s.mu.Lock()
	c.cosigned, c.size, c.signedAt = cos, size, time.Now()
	c.signedTenure, c.signedSize = tenure, size
	s.mu.Unlock()
}

// signs says whether the copy may cosign a checkpoint of tenure at size: past the last one it cosigned of that tenure,
// or of a later tenure. It never cosigns two checkpoints of one tenure at one size.
func (c *copyOf) signs(tenure int, size int64) bool {
	return size > 0 && (tenure > c.signedTenure || tenure == c.signedTenure && size > c.signedSize)
}

// cutTo forgets what the copy held past n entries, which a takeover from an earlier base took from its replica: the
// old host's entries there may differ from the new host's. It scans the new tenure's entries from n, needs no file only
// the old host's entries named, and serves no cosigned checkpoint past n until it cosigns one of the new tenure.
func (c *copyOf) cutTo(n int64) {
	c.scanned = min(c.scanned, n)
	for d, at := range c.need {
		if at >= n {
			delete(c.need, d)
		}
	}
	if c.size > n {
		c.cosigned, c.size = nil, n
	}
}

// noteTenure is the tenure a checkpoint's origin names (<host>/s/<swarm>/<tenure>), or -1.
func noteTenure(raw []byte) int {
	origin, _, _ := strings.Cut(string(raw), "\n")
	i := strings.LastIndex(origin, "/")
	if i < 0 || !strings.Contains(origin[:i], "/s/") {
		return -1
	}
	n, err := strconv.Atoi(origin[i+1:])
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// holdFor is the longest a restarted standby's host holds a swarm it serves while its copy can't read the relay.
const holdFor = time.Minute

// promote takes a swarm over once an exit certificate names this standby, or a passed move does, its cosigned copy
// holds the whole frozen log and the relay's first notice of the next tenure is its own (ClaimMove), and hands its host
// the copy's files. A takeover stopped after the import finishes from the disk alone: the host's log holds the
// certificate by then, and the copy's bridge, which may have followed this standby's own host since, no longer does.
func (s *Standby) promote(ctx context.Context, c *copyOf) error {
	cfg := c.b.Config()
	handle := cfg.SwarmURL[strings.LastIndex(cfg.SwarmURL, "/s/")+3:]
	if now, _, _, _, _ := c.b.Hosting(); now > 0 {
		s.Host.ForgetRetired(handle, int64(now)) // a tenure it handed on, served read-only until the swarm is past it
	}
	tenure, serving := s.Host.Tenure(handle, cfg.SwarmID)
	s.mu.Lock()
	done := c.promoted
	s.mu.Unlock()
	back := c.b.ExitCertificate()
	handedBack := back != nil && back.Statement.Target.Key == s.Key() && int64(back.Statement.Tenure) > max(tenure, done)
	if serving && handedBack {
		// Under a rules-5 committee the members may hand the log this host froze back to it, when no other member
		// answers: it stops serving the frozen tenure and takes the next one over from the same log.
		if err := s.Host.Retire(handle); err != nil {
			return err
		}
		s.mu.Lock()
		c.hosting = false
		s.mu.Unlock()
		serving = false
		s.log.Printf("handing %s's frozen tenure %d back to itself for tenure %d", cfg.SwarmID, tenure,
			back.Statement.Tenure)
	}
	if now, _, _, _, _ := c.b.Hosting(); serving && s.Host.Held(handle) && int64(now) <= tenure {
		// Restarted while it hosted the swarm: it logs nothing there until its copy has read the relay, which may show
		// the members left that tenure for another member while it was down.
		switch {
		case back != nil && int64(back.Statement.Tenure) > tenure && back.Statement.Target.Key != s.Key():
			if err := s.Host.Retire(handle); err != nil {
				return err
			}
			s.mu.Lock()
			c.hosting = false
			s.mu.Unlock()
			s.log.Printf("stopped serving %s's tenure %d, which the members left for tenure %d while this standby was "+
				"down", cfg.SwarmID, tenure, back.Statement.Tenure)
			return nil
		case !c.b.RelayChecked() && time.Since(c.opened) < proto.Paced(holdFor):
			return nil
		}
		s.Host.Release(handle)
	}
	if serving && tenure <= done {
		// Taken over earlier. Under a rules-5 committee this host hands the swarm on at its term's end; once the copy
		// follows a later tenure, it stops serving its own, and may take the swarm over again at a later turn.
		if now, rules, _, _, _ := c.b.Hosting(); rules >= 5 && now > int(tenure) {
			if err := s.Host.Retire(handle); err != nil {
				return err
			}
			s.mu.Lock()
			c.hosting = false
			s.mu.Unlock()
			s.log.Printf("handed %s on after tenure %d; it follows tenure %d", cfg.SwarmID, tenure, now)
		}
		return nil
	}
	if !serving && done > 0 && !handedBack {
		if now, rules, _, _, _ := c.b.Hosting(); rules < 5 || int64(now) <= done {
			return nil // a takeover this standby made, before a later one moved the swarm away
		}
	}
	how := "finishing a takeover a stop cut short after its import"
	if !serving {
		cert := c.b.ExitCertificate()
		if move := c.b.MoveCertificate(); move != nil && move.Statement.Target.Key == s.Key() {
			s.mu.Lock()
			held, note := c.size, c.cosigned // read from disk after a restart: the old host needn't answer
			s.mu.Unlock()
			if note == nil {
				held = 0 // a takeover from an earlier base dropped its checkpoint: it claims once it cosigns again
			}
			if x, ok := c.b.ClaimMove(ctx, move.Statement, held, note); ok {
				if faultSilent != nil && faultSilent(s) {
					return nil
				}
				cert = &bridge.ExitCert{Statement: x}
			}
		}
		if cert == nil || cert.Statement.Target.Key != s.Key() {
			return nil
		}
		_, _, _, handoff, _ := c.b.Hosting()
		if err := s.importSwarm(ctx, c, *cert, handle); err != nil {
			return err
		}
		tenure = int64(cert.Statement.Tenure)
		how = fmt.Sprintf("after an exit signed by %d voters at entry %d", len(cert.Signatures),
			cert.Statement.BaseSize)
		if len(cert.Signatures) == 0 && handoff != nil {
			how = fmt.Sprintf("for its epoch, from an epoch.end at round %d", handoff.Round)
		} else if len(cert.Signatures) == 0 {
			how = fmt.Sprintf("after a voted move at entry %d", cert.Statement.BaseSize)
		}
	}
	files, _ := os.ReadDir(filepath.Join(c.dir, "files"))
	dst := filepath.Join(s.Host.Dir(), "swarms", handle, "files")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		if !hexDigestRe.MatchString(f.Name()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(c.dir, "files", f.Name()))
		if err != nil {
			return err
		}
		if err := durable.WriteFile(filepath.Join(dst, f.Name()), raw, 0o644); err != nil {
			return err
		}
	}
	if err := durable.WriteFile(filepath.Join(c.dir, "promoted"), []byte(fmt.Sprint(tenure)), 0o600); err != nil {
		return err
	}
	s.mu.Lock()
	c.promoted, c.hosting = tenure, true
	s.mu.Unlock()
	s.log.Printf("took over %s for tenure %d %s", cfg.SwarmID, tenure, how)
	return nil
}

// importSwarm carries the copy up to the exit's base, checked against the base's root, into the standby's host, with
// the certificate as the first entry of the new tenure under the standby's own key. The copy streams from the
// bridge's entries.jsonl into the host's folder, so a long log is never in memory whole.
func (s *Standby) importSwarm(ctx context.Context, c *copyOf, cert bridge.ExitCert, handle string) error {
	x := cert.Statement
	sigs := make([]json.RawMessage, 0, len(cert.Signatures))
	for _, m := range cert.Signatures {
		raw, _ := json.Marshal(m)
		sigs = append(sigs, raw)
	}
	act := map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": x.Tenure, "base_size": x.BaseSize,
		"base_root": x.BaseRoot, "target": x.Target, "signatures": sigs}
	if x.Relay != "" {
		act["relay"] = x.Relay // the replacement of a lost relay, which the takeover makes the swarm's
	}
	// Under a rules-5 committee a takeover other than a handoff's incoming member's names the drand round it is taken
	// at, which starts the new host's term.
	if _, _, committee, handoff, moving := c.b.Hosting(); committee &&
		!(handoff != nil && moving != nil && *moving == x.Target && len(cert.Signatures) == 0) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		b, err := s.Host.Beacon(ctx)
		cancel()
		if err != nil {
			return fmt.Errorf("reading drand for the takeover's round: %w", err)
		}
		act["round"], act["signature"] = b.Round, b.Signature
	}
	m, err := proto.NewMessage(x.Swarm, act, "")
	if err != nil {
		return err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: x.Swarm, Author: s.Name, N: 1}, s.key); err != nil {
		return err
	}
	_, err = s.Host.Import(ctx, handle, c.b.EntriesUpTo(x.BaseSize), m)
	return err
}

// fetch holds the file d, downloading it if it isn't on disk or doesn't match its digest.
func (c *copyOf) fetch(ctx context.Context, d string) error {
	hexd := strings.TrimPrefix(d, "sha256:")
	if !hexDigestRe.MatchString(hexd) {
		return errors.New("not a sha256 digest")
	}
	path := filepath.Join(c.dir, "files", hexd)
	if raw, err := os.ReadFile(path); err == nil && proto.Digest(raw) == d {
		return nil
	}
	data, err := c.b.Download(ctx, d)
	if err != nil {
		return err
	}
	return durable.WriteFile(path, data, 0o600)
}

// Status is one copy's progress.
type Status struct {
	Swarm    string `json:"swarm"`
	Entries  int64  `json:"entries"`
	Cosigned int64  `json:"cosigned"`
	Missing  int    `json:"missing_files"`
	Failed   string `json:"failed,omitempty"`
	// FrozenRules is the rules version the swarm moved to that this standby's oas doesn't apply, if it did: it
	// cosigns nothing past the entries it checked until upgraded.
	FrozenRules int `json:"frozen_rules,omitempty"`
}

func (s *Standby) status(id string) (Status, bool) {
	s.mu.Lock()
	c := s.copies[id]
	s.mu.Unlock()
	if c == nil {
		return Status{}, false
	}
	p := c.b.Progress()
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{Swarm: id, Entries: p.Entries, Cosigned: c.size, Missing: len(c.need), Failed: c.failed,
		FrozenRules: p.FrozenRules}, true
}

// ReportFile is where a running standby writes its Report, in its folder.
const ReportFile = "status.json"

// Report is what a standby keeps, for its operator: `oas standby info` reads it from ReportFile. It isn't served,
// since it names each swarm's host, and a host lists the swarms that name a standby only to that standby.
type Report struct {
	Name   string    `json:"name"`
	URL    string    `json:"url"`
	At     time.Time `json:"at"` // when the standby wrote it
	Swarms []Kept    `json:"swarms"`
}

// Kept is one swarm's copy in a Report.
type Kept struct {
	Swarm  string `json:"swarm"`
	Name   string `json:"name,omitempty"`
	Handle string `json:"handle,omitempty"`
	Host   string `json:"host"` // the host the copy follows
	// Entries is how many entries the copy holds, HostCheckpoint the largest checkpoint size the host signed that the
	// copy has seen, and Behind how many of the checkpoint's entries the copy lacks.
	Entries        int64     `json:"entries"`
	HostCheckpoint int64     `json:"host_checkpoint"`
	Behind         int64     `json:"behind"`
	CaughtUpAt     time.Time `json:"caught_up_at,omitzero"` // when the copy last held all of the host's checkpoint
	Cosigned       int64     `json:"cosigned"`
	CosignedAt     time.Time `json:"cosigned_at,omitzero"`
	MissingFiles   int       `json:"missing_files,omitempty"` // files the entries name that it doesn't hold yet
	Failed         string    `json:"failed,omitempty"`        // why the last file fetch failed
	CheckError     string    `json:"checkpoint_error,omitempty"`
	Alarms         []string  `json:"alarms,omitempty"` // the copy's open alarms
	Hosting        bool      `json:"hosting,omitempty"`
	// Frozen says the swarm moved to rules this standby's oas doesn't apply: it still holds, checks and serves the
	// log, but cosigns nothing past the entries it could check.
	Frozen string `json:"frozen,omitempty"`
}

// Report says what the standby keeps: for each swarm, its host, how far the copy trails the host's checkpoint, what
// it cosigned, and what it is stuck on.
func (s *Standby) Report() Report {
	s.mu.Lock()
	copies := make([]*copyOf, 0, len(s.copies))
	for _, c := range s.copies {
		copies = append(copies, c)
	}
	s.mu.Unlock()
	r := Report{Name: s.Name, URL: s.URL, At: time.Now().UTC(), Swarms: []Kept{}}
	for _, c := range copies {
		cfg, p := c.b.Config(), c.b.Progress()
		k := Kept{Swarm: cfg.SwarmID, Name: p.Name, Host: cfg.SwarmURL, Entries: p.Entries, HostCheckpoint: p.HostSize,
			Behind: max(0, p.HostSize-p.Entries), CheckError: p.Error, Alarms: p.Alarms}
		if p.FrozenRules > 0 {
			k.Frozen = fmt.Sprintf("rules v%d unknown: state checked to entry %d, so this standby cosigns nothing "+
				"past it; upgrade its oas and restart it", p.FrozenRules, p.FrozenAt)
		}
		if i := strings.LastIndex(cfg.SwarmURL, "/s/"); i >= 0 {
			k.Host, k.Handle = cfg.SwarmURL[:i], cfg.SwarmURL[i+3:]
		}
		s.mu.Lock()
		k.CaughtUpAt, k.CosignedAt = c.caughtUp.UTC(), c.signedAt.UTC()
		k.Cosigned, k.MissingFiles, k.Failed, k.Hosting = c.size, len(c.need), c.failed, c.hosting
		s.mu.Unlock()
		r.Swarms = append(r.Swarms, k)
	}
	sort.Slice(r.Swarms, func(i, j int) bool {
		a, b := r.Swarms[i], r.Swarms[j]
		return a.Name < b.Name || a.Name == b.Name && a.Swarm < b.Swarm
	})
	return r
}

// writeReports writes the Report to the standby's folder every ReportEvery until ctx ends.
func (s *Standby) writeReports(ctx context.Context) {
	every := s.ReportEvery
	if every <= 0 {
		every = 5 * time.Second
	}
	failed := ""
	for {
		raw, _ := json.MarshalIndent(s.Report(), "", "  ")
		err := durable.WriteFile(filepath.Join(s.Dir, ReportFile), append(raw, '\n'), 0o600)
		if err != nil && err.Error() != failed {
			s.log.Printf("report: %v", err)
		}
		failed = ""
		if err != nil {
			failed = err.Error()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// ReadReport reads the Report the standby running in dir last wrote.
func ReadReport(dir string) (Report, error) {
	var r Report
	raw, err := os.ReadFile(filepath.Join(dir, ReportFile))
	if errors.Is(err, os.ErrNotExist) {
		return r, fmt.Errorf("%s holds no report: is it a standby's folder (--dir), and has oas standby serve run "+
			"there since it was upgraded?", dir)
	}
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(raw, &r)
}

// Handler serves the standby's API, and the swarms it has taken over as their host.
func (s *Standby) Handler() http.Handler {
	outer := http.NewServeMux()
	mux := http.NewServeMux()
	outer.Handle("/standby/", mux)
	outer.Handle("/", s.Host.Handler())
	mux.HandleFunc("GET /standby/v1/info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.Info())
	})
	mux.HandleFunc("GET /standby/v1/{swarm}/checkpoint", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		c := s.copies[r.PathValue("swarm")]
		var raw []byte
		if c != nil {
			raw = c.cosigned
		}
		s.mu.Unlock()
		if raw == nil {
			http.Error(w, "no cosigned checkpoint for that swarm yet", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(raw)
	})
	mux.HandleFunc("GET /standby/v1/{swarm}/snapshot", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		c := s.copies[r.PathValue("swarm")]
		s.mu.Unlock()
		if c == nil || c.b == nil {
			http.NotFound(w, r)
			return
		}
		host.ServeSnapshot(w, r, c.b.TickMaps())
	})
	// The copy's entries up to the checkpoint this standby cosigned: a member short of the base of a notice naming
	// this standby fetches them here before the standby takes the swarm over, and checks each, and the base's root,
	// itself. It reads what the swarm's host would let it read.
	mux.HandleFunc("GET /standby/v1/{swarm}/entries", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		c := s.copies[r.PathValue("swarm")]
		var size int64
		if c != nil {
			size = c.size
		}
		s.mu.Unlock()
		if size == 0 {
			http.Error(w, "no cosigned copy of that swarm", http.StatusNotFound)
			return
		}
		if err := c.b.CheckReader(r); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		limit, _ := strconv.ParseInt(r.URL.Query().Get("limit"), 10, 64)
		from = max(from, 0)
		if limit <= 0 || limit > 1000 {
			limit = 1000
		}
		out := []host.Entry{}
		for e, err := range c.b.EntriesBetween(from, min(from+limit, size)) {
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			out = append(out, e)
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false) // entries carry exact bytes
		enc.Encode(out)
	})
	mux.HandleFunc("GET /standby/v1/{swarm}/status", func(w http.ResponseWriter, r *http.Request) {
		st, ok := s.status(r.PathValue("swarm"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(st)
	})
	return outer
}
