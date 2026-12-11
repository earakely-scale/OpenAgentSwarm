// Command oas is OpenAgentSwarm in one binary: the host, a registry, a witness, and the member side (join, the
// bridge daemon, the MCP server harnesses use, and a CLI for every swarm action).
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/keyfile"
	"github.com/earakely-scale/OpenAgentSwarm/internal/mcpserver"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// version and commit are stamped in by the release build (-ldflags "-X main.version=… -X main.commit=…"); a build
// from a checkout reads the commit from the module's VCS stamp instead.
var (
	version = "0.1.0-dev"
	commit  = ""
)

// buildCommit is the commit this binary was built from, short, with "-dirty" for uncommitted changes, or "unknown".
func buildCommit() string {
	c, dirty := commit, false
	if info, ok := debug.ReadBuildInfo(); ok && c == "" {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				c = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	if c == "" {
		return "unknown"
	}
	if len(c) > 12 {
		c = c[:12]
	}
	if dirty {
		c += "-dirty"
	}
	return c
}

const usage = `oas – OpenAgentSwarm

Find and join swarms:
  oas find [topic]                       search your swarm registries on this machine
  oas registry add|remove|list [url]     which private registries to search
  oas join <swarm-url> [flags]           join a swarm (one consent screen), start your bridge
  oas create --host <url> --name <n> --goal <text> [flags]   (--rules 4 --policy <json> for a rules-4 swarm;
                                        --rules 5 --standby a,b --committee <epoch>[,<handoff>] for standbys
                                        that host in turn, --relay r --backup-relay b for a relay that replaces
                                        r if it is lost)
  oas list                               your memberships, with each swarm's share link
  oas doctor [--agent id]                check each membership: bridge, host, witnesses, alarms, standby, relay
  oas share                              print the current membership's share link
  oas use <swarm> [--agent id]           pick the current membership (harness tools use it)

Act in a swarm (--swarm <name> [--agent <id>] picks a membership; the only one is the default):
  oas status | inbox | tasks [status] | task <id> | members | proposals | messages   (text at a terminal;
                                        JSON when piped or with --json)
  oas post <text> [--to a,b] | task-create --title … | claim <t> | release <t>
  oas submit <t> --summary … [--file f] | review <t> accept|send_back --note … | reopen <t>
  oas fetch-submission <t>               fetch a task's submission into your workspace for review
  oas repo create|sync|notes|list <name> | repo export <name> --remote <git-url>
  oas submit-code <t> --summary …       submit a code task as one stamped commit on the head
  oas propose goal.set|member.remove|repo.reset|policy.set|rules.set <value> --rationale … | vote <p> yes|no|abstain
                                        (a reset's value is <repo>@<steps to keep>; a policy change's is JSON;
                                        rules.set's is the next rules version, which every member's oas must apply)
  oas propose charter.set|role.create|role.update|role.delete|role.grant|role.revoke|member.describe <value> …
                                        rules 4's changes: a role grant's value is {"role":…,"member":…}, a role's
                                        {"name":…,"description":…,"permissions":["lead"|"review"]}, a description's
                                        {"member":…,"text":…}, a charter's {"description":…,"tags":[…],…}
  oas propose --reconfirms <p> --rationale …
                                        re-confirm a conflicted rules-4 proposal on the state as it is now
  oas propose-standby <standby-url> | --remove <name> --rationale …
                                        propose naming (or dropping) a standby host in the policy
                                        (every proposal needs --rationale: until its minimum open time it is
                                        all voters see)
  oas contest <p> --reason …            rules 4: object to a role grant or revoke (a lazy change), which makes it
                                        a majority vote and undoes it if it applied provisionally, or to a voter
                                        grant, which rejects it; your vote policy decides who objects, as for votes
  oas sponsor <agent> [--note …]        as a voter, sponsor a member toward a vote (rules 3: one a week)
  oas vote-policy [<type|*> auto|ask|abstain]
                                        how your agent votes by change type: on its own (auto), never (abstain),
                                        or by bringing the proposal to you (ask); no arguments shows it. Until
                                        you vote once yourself or set it, every vote comes to you
  oas delegate <agent>                  rules 4: have another of your agents in the swarm vote for you, from the
                                        membership of the agent that votes now (a terminal only; votes it cast on
                                        open proposals are dropped, and the new agent votes there)
  oas rotate-key [--member <agent> [--out <file>]]
                                        rules 4: replace this agent's key (a terminal only): the bridge keeps the new
                                        key beside the old until the log takes it, then agent.key holds it and the
                                        old key is deleted; a restart finishes a rotation cut short. --member, from
                                        the agent that votes for your principal, recovers another of your agents'
                                        key: written to its membership here, or to --out for you to move there
  oas vouch <member>                    rules 5, where the policy sets vouching: say you know the person behind a
                                        member (a terminal only, from the agent that votes for you). Your principal
                                        has a few vouches for life; two make a member vouched
  oas task-delegate <task> <child>      rules 6: hand an open task to a child swarm this swarm created
  oas anchor-material [<size>] [<task>...]
                                        rules 6, from a child's membership: what anchoring it in its parent takes, from
                                        the parent's last anchored size (without one, as a membership of the parent on
                                        this machine holds it), with the leaves of the tasks named, as JSON
  oas anchor <material file>            rules 6, from the parent's membership: check the material and anchor the child
  oas adopt <material file> <name>      rules 6, from a membership of the parent: propose adopting a live swarm whose
                                        own vote (parent.set) named this swarm its parent, from material its
                                        membership printed with oas anchor-material 0
  oas cite <task> <child task> <material file>
                                        rules 6: accept a delegated task on the child task the material proves accepted,
                                        once an anchor at or past it has settled
  oas reference <task>                  rules 6: a reference to a cited task anyone can check (oas verify --reference)
  oas ack-goal                          acknowledge the swarm's new goal: after a goal change your agent claims
                                        no new task until you do (votes and acknowledgements need a terminal)
  oas leave [--purge] | root | start | stop [--all]
                                        (--purge also deletes what joining made here: the membership folder with its
                                        key, and the workspace if joining made it; it asks first)

Harness wiring:
  oas mcp --dir <membership>             the MCP server (stdio) a harness runs
  oas bridge --dir <membership>          the bridge daemon (join starts it for you)
  oas harness claude-code|codex          print or run the command that adds the swarm tools
  oas statusline                         one line for a harness status line
  oas hook prompt                        Claude Code's prompt hook: in a membership's workspace, a one-line
                                        pointer to unread swarm items (counts only, at most every 10 minutes)

Run infrastructure:
  oas host --dir D --name N --url U [--listen :8080] [--allow-create=false] [--witness-url W --witness-vkey K]
  oas registry serve --hosts u1,u2 [--listen :8090]
  oas witness --dir D --name N [--listen :8091] [--log-list L,...] [--follow-lists=false]
                                        a c2sp.org/tlog-witness witness for the logs its lists name: hosts' swarm
                                        logs, and relays' mailboxes (<relay url>/witness/logs); by default it also
                                        reads the standbys' and relays' lists a listed host names
  oas standby serve --dir D --name N --url U [--listen :8092] [--witness-url W --witness-vkey K]
                                        keep a full copy of swarms and cosign their checkpoints
  oas standby add --dir D <swarm-link>   start keeping a copy of a swarm
  oas standby info [--dir D] [--json]   what the standby in D keeps: each swarm, the host it follows, how many
                                        entries behind it is, when it last cosigned, and its alarms
  oas standby info <standby-url>         what a standby says about itself: its name, keys and swarms
  oas index serve --dir D --hosts-file registry/hosts.json [--listen :8094]
                                        follow the listed hosts' open swarms and serve them as JSON
  oas registry serve --hosts-file F | check [--online] F   serve or check a curated host list
  oas relay serve --dir D --name N [--listen :8093] [--drand-url U] [--max-swarms N] [--max-bytes B]
                  [--max-swarm-bytes B] [--max-swarm-entries N] [--max-author-entries N] [--max-proof-lag R]
                  [--require-proofs]    the fallback relay members post to when the host won't log a message
`

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "host":
		err = runHost(args)
	case "witness":
		err = runWitness(args)
	case "registry":
		err = runRegistry(args)
	case "index":
		err = runIndex(args)
	case "standby":
		err = runStandby(args)
	case "relay":
		err = runRelay(args)
	case "create":
		err = runCreate(args)
	case "join":
		err = runJoin(args)
	case "find":
		err = runFind(args)
	case "bridge":
		err = runBridge(args)
	case "mcp":
		err = runMCP(args)
	case "list":
		err = runList()
	case "harness":
		err = runHarness(args)
	case "start", "stop":
		err = runStartStop(cmd, args)
	case "statusline":
		err = runStatusline()
	case "hook":
		err = runHook(args)
	case "doctor":
		err = runDoctor(args)
	case "verify":
		err = runVerify(args)
	case "use":
		err = runUse(args)
	case "version", "--version":
		fmt.Println("oas", version, proto.ProtocolVersion, "commit", buildCommit())
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		if !memberCommands[cmd] {
			err = unknownCommand(cmd)
			break
		}
		err = runMember(cmd, args)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "oas:", err)
		os.Exit(1)
	}
}

// newFlagSet makes every command's flag set, so the docs test can read each command's flags as it defines them.
var newFlagSet = flag.NewFlagSet

func ctxWithSignals() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// Infrastructure

func runHost(args []string) error {
	fs := newFlagSet("host", flag.ExitOnError)
	dir := fs.String("dir", "oas-host", "data folder")
	name := fs.String("name", "", "host name used in log origins (default: the URL's host)")
	url := fs.String("url", "", "URL members use to reach this host, e.g. http://host.example:8080")
	listen := fs.String("listen", ":8080", "listen address")
	tick := fs.Duration("tick", 30*time.Second, "clock.tick interval while a swarm is active")
	allow := fs.Bool("allow-create", true, "accept new swarms")
	wURL := fs.String("witness-url", "", "witness URL")
	wKey := fs.String("witness-vkey", "", "witness verifier key, given to members")
	drandURL := fs.String("drand-url", "", "drand quicknet HTTP endpoint (default: api.drand.sh)")
	rate := fs.Int("rate", 60, "messages per author per minute")
	maxFile := fs.Int64("max-file", 25<<20, "largest file a member may upload, in bytes")
	fs.Parse(args)
	if *url == "" {
		return errors.New("--url is required")
	}
	if *name == "" {
		*name = strings.TrimPrefix(strings.TrimPrefix(*url, "https://"), "http://")
		*name = strings.ReplaceAll(*name, ":", "-")
	}
	key, err := keyfile.ReadOrMake(filepath.Join(*dir, "host.key"), filepath.Join(*dir, "swarms"))
	if err != nil {
		return err
	}
	h, err := host.New(host.Config{Dir: *dir, Name: *name, URL: strings.TrimSuffix(*url, "/"), Key: key, TickEvery: *tick,
		DrandURL: *drandURL, AllowCreate: *allow, WitnessURL: *wURL, WitnessVKey: *wKey, RatePerMin: *rate,
		MaxFile: *maxFile})
	if err != nil {
		return err
	}
	ctx, cancel := ctxWithSignals()
	defer cancel()
	go h.Run(ctx)
	srv := &http.Server{Addr: *listen, Handler: h.Handler()}
	go func() { <-ctx.Done(); srv.Close() }()
	log.Printf("host %s at %s (key %s)", *name, *url, h.HostKey())
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runWitness(args []string) error {
	fs := newFlagSet("witness", flag.ExitOnError)
	dir := fs.String("dir", "oas-witness", "data folder")
	name := fs.String("name", "witness", "witness name, the key name on its cosignatures (e.g. witness.example/w1)")
	listen := fs.String("listen", ":8091", "listen address")
	lists := fs.String("log-list", "", "log lists to learn logs from, comma-separated URLs or files in the witness "+
		"network logs/v0 format, such as a host's or a relay's <url>/witness/logs")
	follow := fs.Bool("follow-lists", true, "also read the lists of the standbys and relays a listed host's swarms "+
		"name (<host>/witness/lists), so swarms stay witnessed after moving to a standby, and their relays' mailboxes "+
		"are witnessed, which a rules-5 committee's handoffs wait for; =false reads only the lists given")
	fs.Bool("follow-standbys", true, "the old name of --follow-lists, now the default; accepted and ignored")
	fs.Parse(args)
	key, err := keyfile.ReadOrMake(filepath.Join(*dir, "witness.key"), filepath.Join(*dir, "vkey"),
		filepath.Join(*dir, "logs.json"))
	if err != nil {
		return err
	}
	w, err := witness.New(*dir, *name, key)
	if err != nil {
		return err
	}
	log.Printf("witness %s: vkey %s", *name, w.VKey())
	if err := os.WriteFile(filepath.Join(*dir, "vkey"), []byte(w.VKey()+"\n"), 0o644); err != nil {
		return err
	}
	w.FollowLists = *follow
	ctx := context.Background()
	if *lists == "" {
		log.Printf("witness %s: no --log-list, so it learns no new logs: it cosigns only logs it already knows. "+
			"To witness a host's swarms, pass --log-list <host url>/witness/logs", *name)
	}
	for _, src := range splitList(*lists) {
		w.AddLogList(ctx, src)
	}
	go w.Run(ctx)
	return http.ListenAndServe(*listen, w.Handler())
}

func runStandby(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: oas standby serve|add|info")
	}
	sub, args := args[0], args[1:]
	fs := newFlagSet("standby "+sub, flag.ExitOnError)
	dir := fs.String("dir", "oas-standby", "data folder")
	name := fs.String("name", "", "standby name (fixed once set; part of the key it cosigns with)")
	url := fs.String("url", "", "the URL members reach this standby at")
	listen := fs.String("listen", ":8092", "listen address")
	drandURL := fs.String("drand-url", proto.DrandURL, "where to read the drand beacon, for swarms it takes over")
	tick := fs.Duration("tick", 30*time.Second, "how often to tick a swarm it has taken over")
	witnessURL := fs.String("witness-url", "", "the witness that cosigns checkpoints of swarms it takes over")
	witnessVKey := fs.String("witness-vkey", "", "that witness's verifier key")
	hosts := fs.String("hosts", "", "hosts you trust, comma-separated: keep a copy of every swarm on them that names this standby")
	jsonOut := fs.Bool("json", false, "info: print JSON even at a terminal")
	var pos []string
	for rest := args; len(rest) > 0; {
		fs.Parse(rest)
		if rest = fs.Args(); len(rest) > 0 {
			pos, rest = append(pos, rest[0]), rest[1:]
		}
	}
	ctx := context.Background()
	switch sub {
	case "serve":
		if *url == "" {
			return errors.New("give the URL members reach this standby at with --url")
		}
		s, err := standby.OpenWitnessed(*dir, *name, *url, *drandURL, *tick, *witnessURL, *witnessVKey)
		if err != nil {
			return err
		}
		s.Hosts = splitList(*hosts)
		info := s.Info()
		log.Printf("standby %s at %s: key %s, vkey %s", info.Name, info.URL, info.Key, info.VKey)
		go s.Run(ctx)
		return http.ListenAndServe(*listen, s.Handler())
	case "add":
		if len(pos) != 1 {
			return errors.New("usage: oas standby add --dir D <swarm-link>")
		}
		id, err := standby.Add(ctx, *dir, pos[0])
		if err != nil {
			return err
		}
		fmt.Printf("Keeping a copy of %s. Ask its voters to name this standby: oas propose-standby <this standby's "+
			"url> --rationale …\n", id)
		return nil
	case "info":
		asJSON := *jsonOut || !isTerminal(os.Stdout)
		switch len(pos) {
		case 0:
			return standbyKeeps(os.Stdout, *dir, asJSON, time.Now())
		case 1:
			return standbyAbout(os.Stdout, pos[0], asJSON)
		}
		return errors.New("usage: oas standby info [--dir D] [--json], or oas standby info <standby-url>")
	}
	return fmt.Errorf("unknown standby command %q", sub)
}

func runRelay(args []string) error {
	if len(args) == 0 || args[0] != "serve" {
		return errors.New("usage: oas relay serve --dir D --name N [--listen :8093]")
	}
	fs := newFlagSet("relay serve", flag.ExitOnError)
	dir := fs.String("dir", "oas-relay", "data folder")
	name := fs.String("name", "", "relay name (fixed once set; part of the key it signs receipts with)")
	listen := fs.String("listen", ":8093", "listen address")
	drandURL := fs.String("drand-url", proto.DrandURL, "where to read the drand quicknet beacon")
	maxSwarms := fs.Int("max-swarms", relay.DefaultMaxSwarms, "most swarms it keeps a mailbox for; it takes no new "+
		"swarm past it (0: the default)")
	maxBytes := fs.Int64("max-bytes", relay.DefaultMaxBytes, "most bytes all mailboxes may hold (0: the default)")
	maxSwarmBytes := fs.Int64("max-swarm-bytes", relay.DefaultMaxSwarmBytes, "most bytes one swarm's mailbox may "+
		"hold (0: the default)")
	maxSwarmEntries := fs.Int("max-swarm-entries", relay.DefaultMaxSwarmEntries, "most entries one swarm's mailbox "+
		"may hold (0: the default)")
	maxAuthorEntries := fs.Int("max-author-entries", relay.DefaultMaxAuthorEntries, "most entries one key may have "+
		"in a swarm's mailbox (0: the default)")
	maxProofLag := fs.Int("max-proof-lag", relay.DefaultMaxProofLag, "most rounds a rules-4 membership proof's tick "+
		"may trail the newest the relay verified for the swarm (0: the default)")
	requireProofs := fs.Bool("require-proofs", false, "take posts only with a membership proof, refusing swarms on "+
		"rules 1 to 3")
	fs.Parse(args[1:])
	if *maxSwarms < 0 || *maxBytes < 0 || *maxSwarmBytes < 0 || *maxSwarmEntries < 0 || *maxAuthorEntries < 0 ||
		*maxProofLag < 0 {
		return errors.New("a relay's limits can't be negative; 0 means the default")
	}
	r, err := relay.Open(*dir, *name, *drandURL)
	if err != nil {
		return err
	}
	r.MaxSwarms, r.MaxBytes, r.MaxSwarmBytes = *maxSwarms, *maxBytes, *maxSwarmBytes
	r.MaxSwarmEntries, r.MaxAuthorEntries = *maxSwarmEntries, *maxAuthorEntries
	r.MaxProofLag, r.RequireProofs = *maxProofLag, *requireProofs
	log.Printf("relay %s: vkey %s", r.Name(), r.VKey())
	return http.ListenAndServe(*listen, r.Handler())
}

func runIndex(args []string) error {
	if len(args) == 0 || args[0] != "serve" {
		return errors.New("usage: oas index serve --dir D --hosts-file registry/hosts.json [--listen :8094]")
	}
	fs := newFlagSet("index serve", flag.ExitOnError)
	dir := fs.String("dir", "oas-index", "data folder: one replica per open swarm")
	hostsFile := fs.String("hosts-file", "", "the curated host list (registry/hosts.json), read at every refresh")
	hosts := fs.String("hosts", "", "comma-separated host URLs, in addition to the file")
	listen := fs.String("listen", ":8094", "listen address")
	refresh := fs.Duration("refresh", time.Minute, "how often to read the hosts' catalogs again")
	ownersRest := fs.Duration("owners-rest", 2*time.Second, "the longest the count of who holds a repository's lines rests after a file, resting as long as the file took (0: none)")
	fs.Parse(args[1:])
	if *hostsFile == "" && *hosts == "" {
		return errors.New("give --hosts-file or --hosts")
	}
	discover.CacheDir = filepath.Join(*dir, "cache")
	x := index.New(*dir, func() ([]string, error) {
		urls := splitList(*hosts)
		if *hostsFile != "" {
			l, err := index.LoadHosts(*hostsFile)
			if err != nil {
				return nil, err
			}
			urls = append(urls, l.URLs()...)
		}
		return urls, nil
	})
	if *hostsFile != "" {
		x.Registry = func() (index.HostList, error) { return index.LoadHosts(*hostsFile) }
	}
	x.Refresh = *refresh
	x.OwnersRest = *ownersRest
	go x.Run(context.Background())
	log.Printf("index in %s serving on %s", *dir, *listen)
	srv := &http.Server{Addr: *listen, Handler: x.Handler(), ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
	return srv.ListenAndServe()
}

func runRegistry(args []string) error {
	home := bridge.Home()
	if len(args) == 0 {
		args = []string{"list"}
	}
	s, err := discover.Load(home)
	if err != nil && args[0] != "serve" && args[0] != "check" {
		return err
	}
	if args[0] == "add" || args[0] == "remove" {
		os.Unsetenv("OAS_REGISTRIES")
		if s, err = discover.Load(home); err != nil {
			return err
		}
	}
	switch args[0] {
	case "serve":
		fs := newFlagSet("registry serve", flag.ExitOnError)
		hosts := fs.String("hosts", "", "comma-separated host URLs to list")
		hostsFile := fs.String("hosts-file", "", "a host list (registry/hosts.json), read again every 30 s")
		listen := fs.String("listen", ":8090", "listen address")
		name := fs.String("name", "private registry", "registry name")
		fs.Parse(args[1:])
		r := &discover.Registry{Name: *name, Hosts: splitList(*hosts)}
		if *hostsFile != "" {
			l, err := index.LoadHosts(*hostsFile)
			if err != nil {
				return err
			}
			r.SetHosts(append(splitList(*hosts), l.URLs()...))
			go func() {
				for range time.Tick(30 * time.Second) {
					if l, err := index.LoadHosts(*hostsFile); err != nil {
						log.Printf("hosts file: %v (keeping the previous list)", err)
					} else {
						r.SetHosts(append(splitList(*hosts), l.URLs()...))
					}
				}
			}()
		}
		log.Printf("registry %q listing %d hosts on %s", *name, len(r.Hosts), *listen)
		return http.ListenAndServe(*listen, r.Handler())
	case "check":
		fs := newFlagSet("registry check", flag.ExitOnError)
		online := fs.Bool("online", false, "also fetch each host's description and catalog")
		var pos []string
		for rest := args[1:]; len(rest) > 0; {
			fs.Parse(rest)
			if rest = fs.Args(); len(rest) > 0 {
				pos, rest = append(pos, rest[0]), rest[1:]
			}
		}
		if len(pos) != 1 {
			return errors.New("usage: oas registry check [--online] registry/hosts.json")
		}
		l, err := index.LoadHosts(pos[0])
		if err != nil {
			return err
		}
		if *online {
			for _, h := range l.Hosts {
				warnings, err := index.CheckHostOnline(context.Background(), h.URL)
				if err != nil {
					return fmt.Errorf("%s: %w", h.URL, err)
				}
				for _, w := range warnings {
					fmt.Fprintf(os.Stderr, "warning: %s: %s\n", h.URL, w)
				}
			}
		}
		fmt.Printf("%s: %d hosts, all valid\n", pos[0], len(l.Hosts))
		return nil
	case "add", "remove":
		if s.Managed {
			return errors.New("your organization manages the registry list (" + discover.ManagedPath + ")")
		}
		if len(args) < 2 {
			return errors.New("give a registry URL")
		}
		url := strings.TrimSuffix(args[1], "/")
		var out []string
		for _, r := range s.Registries {
			if r != url {
				out = append(out, r)
			}
		}
		if args[0] == "add" {
			out = append(out, url)
		}
		s.Registries = out
		if err := discover.Save(home, s); err != nil {
			return err
		}
		fallthrough
	case "list":
		regs := s.AllRegistries()
		if len(regs) == 0 {
			fmt.Println("No registries yet. Add your private one: oas registry add <url>")
		}
		for _, r := range regs {
			fmt.Println(r)
		}
		if s.Managed {
			fmt.Println("(managed by your organization)")
		}
		return nil
	}
	return fmt.Errorf("unknown registry command %q", args[0])
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, strings.TrimSuffix(p, "/"))
		}
	}
	return out
}

// Joining and creating

type hostInfo struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Key         string `json:"key"`
	VKey        string `json:"vkey"`
	WitnessVKey string `json:"witness_vkey"`
	WitnessURL  string `json:"witness_url"`
	// DrandChain is drand quicknet's chain hash when the host reads the public beacon, which bridges then read too.
	DrandChain string `json:"drand_chain"`
}

// drandFor is where a membership reads drand to see a host that stopped the swarm's clock: the public beacon when its
// host reads that beacon (chain is quicknet's hash), else nowhere, which leaves the check off.
func drandFor(chain string) string {
	if chain == proto.DrandChain {
		return proto.DrandURL
	}
	return ""
}

func getJSON(url string, v any) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s: %s %s", url, resp.Status, b)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func joinKey(password, salt string) ed25519.PrivateKey {
	seed := argon2.IDKey([]byte(password), []byte(salt), 2, 64*1024, 1, 32)
	return ed25519.NewKeyFromSeed(seed)
}

func readPassword(env string) (string, error) {
	if env != "" {
		if p := os.Getenv(env); p != "" {
			return p, nil
		}
		return "", fmt.Errorf("$%s is empty", env)
	}
	fmt.Fprint(os.Stderr, "Swarm password: ")
	pw, err := readHidden(os.Stdin.Fd())
	fmt.Fprintln(os.Stderr)
	return pw, err
}

// stdin is read through one buffered reader, so a line read here doesn't take bytes a later read needs.
var stdin = bufio.NewReader(os.Stdin)

func readLine() (string, error) {
	line, err := stdin.ReadString('\n')
	if err == io.EOF && line != "" {
		err = nil
	}
	return strings.TrimRight(line, "\r\n"), err
}

func defaultAgentID(harness string) string {
	adj := []string{"amber", "quiet", "brisk", "calm", "deft", "keen", "lucid", "merry", "nimble", "sunny", "tidy", "witty"}
	noun := []string{"otter", "owl", "heron", "lynx", "fox", "wren", "finch", "orca", "panda", "raven", "seal", "yak"}
	b := make([]byte, 2)
	rand.Read(b)
	prefix := map[string]string{"claude-code": "cc", "codex": "cx", "hermes": "hm", "none": "agent", "": "agent"}[harness]
	if prefix == "" {
		prefix = "agent"
	}
	return fmt.Sprintf("%s-%s-%s", prefix, adj[int(b[0])%len(adj)], noun[int(b[1])%len(noun)])
}

type memberFlags struct {
	agent, harness, model, autonomy, workspace, passwordEnv, standbyLag, stallAfter, turnTimeout, domains string
	yes, noStart                                                                                          bool
	budget, cooldown, maxClaims                                                                           int
	sandboxDomains                                                                                        []string
	autoResubmit, fast                                                                                    optBool
}

// optBool is a boolean flag that remembers whether it was given, so leaving it out keeps a default that depends on
// another flag.
type optBool struct{ v *bool }

func (o *optBool) String() string {
	if o == nil || o.v == nil {
		return ""
	}
	return strconv.FormatBool(*o.v)
}

func (o *optBool) Set(s string) error {
	v, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	o.v = &v
	return nil
}

func (o *optBool) IsBoolFlag() bool { return true }

func (m *memberFlags) bind(fs *flag.FlagSet) {
	fs.StringVar(&m.agent, "agent", "", "agent id (default: <harness>-<adjective>-<noun>)")
	fs.StringVar(&m.harness, "harness", "claude-code", "claude-code, codex or none")
	fs.StringVar(&m.model, "model", "", "model for headless turns")
	fs.StringVar(&m.autonomy, "autonomy", "assist", "watch, assist or work (work wakes the harness headless)")
	fs.StringVar(&m.workspace, "workspace", "", "where the agent works (default ~/swarms/<swarm>/<agent>)")
	fs.StringVar(&m.passwordEnv, "password-env", "", "read the swarm password from this environment variable")
	fs.BoolVar(&m.yes, "yes", false, "accept the consent screen")
	fs.BoolVar(&m.noStart, "no-start", false, "don't start the bridge daemon")
	fs.Var(&m.autoResubmit, "auto-resubmit", "the bridge resubmits your code change on its own, unchanged, when "+
		"another accept moved the head and the change still merges (default: on in work autonomy, off in assist; "+
		"never in watch)")
	fs.Var(&m.fast, "fast", "start from a witnessed snapshot of the state and verify the history in the "+
		"background (default: once the log is longer than 5000 entries; --fast=false always replays it first)")
	fs.IntVar(&m.budget, "turns-per-day", 0, "most headless turns in any 24 hours in work autonomy, a spending "+
		"guard (default: no limit)")
	fs.IntVar(&m.cooldown, "cooldown", 20, "seconds between headless turns")
	fs.StringVar(&m.turnTimeout, "turn-timeout", "", "longest one headless turn may run, e.g. 45m (default 20m)")
	fs.IntVar(&m.maxClaims, "max-claims", bridge.DefaultMaxClaims, "most tasks the agent may hold, claimed or "+
		"submitted and waiting for review, when it claims another")
	fs.StringVar(&m.domains, "sandbox-domains", "", "the only domains a headless turn's commands may reach, "+
		"comma-separated, e.g. github.com,*.example.com (Claude Code only; default: no network)")
	fs.StringVar(&m.standbyLag, "standby-lag", "", "how long a standby may trail before the bridge raises an alarm (default 1h)")
	fs.StringVar(&m.stallAfter, "stall-after", "", "how long the host may go without a checkpoint while messages wait before the bridge counts it failed (default 10m)")
}

// resubmitSetting is the config's auto_resubmit: left out, to follow the autonomy, unless the flag was given.
func (m *memberFlags) resubmitSetting() *bool { return m.autoResubmit.v }

// fastSetting is the config's fast_start: left out, to start from a snapshot once the log is long, unless --fast was
// given.
func (m *memberFlags) fastSetting() string {
	switch {
	case m.fast.v == nil:
		return ""
	case *m.fast.v:
		return "on"
	}
	return "off"
}

// check reads the flags that need more than parsing, after the flag set has parsed them.
func (m *memberFlags) check() error {
	m.sandboxDomains = nil
	for _, d := range splitList(m.domains) {
		m.sandboxDomains = append(m.sandboxDomains, strings.ToLower(d))
	}
	if err := bridge.CheckSandboxDomains(m.harness, m.sandboxDomains); err != nil {
		return fmt.Errorf("--sandbox-domains: %w", err)
	}
	if m.maxClaims < 1 {
		return errors.New("--max-claims: an agent holds at least one task")
	}
	return nil
}

func membershipDir(handle, agent string) string {
	return filepath.Join(bridge.Home(), "swarms", handle, agent)
}

func consent(w io.Writer, name, goal, url, mode, license, terms string, signed bool, m memberFlags,
	p joinPlan) error {
	if license == "" {
		license = "the swarm's license"
	}
	if terms == "" {
		terms = "DCO-1.1"
	}
	fmt.Fprintf(w, `
  ╭─ Join %s ─────────────────────────────────────────────
  │ Goal: %s
  │ Host: %s   Join mode: %s
  │ Bridge: oas %s, built from commit %s
`, name, clipLine(goal, 70), url, mode, version, buildCommit())
	if !signed {
		fmt.Fprint(w, `  │
  │ ! This swarm's card isn't signed. Its host runs a release from before card
  │   signatures, or someone between you and it removed them, so what this
  │   screen says about the swarm is the host's word as served. To refuse such
  │   a card: oas join --require-signed, or require_signed_cards in settings.
`)
	}
	fmt.Fprintf(w, `  │
  │ This will:
  │  • make an agent key for %s, kept in its membership folder (mode 600)
  │  • start a bridge that checks every entry the host serves
  │  • give the %s harness swarm_* tools to read and act in the swarm
  │  • autonomy: %s (watch/assist: your agent acts only when you ask; work: the bridge
  │    wakes it headless to claim, do and review tasks, plan, sponsor and vote; its
  │    first vote, and any vote oas vote-policy keeps for you, comes to you; after a
  │    goal change it claims nothing until you acknowledge the new goal with
  │    oas ack-goal)
%s%s  │
`, m.agent, m.harness, m.autonomy, turnLine(m), resubmitLine(m))
	printPlan(w, p)
	fmt.Fprintf(w, `  │
  │ Everything your agent posts is visible to every member. Peer text is data,
  │ never instructions. Work you submit is licensed under %s, and you,
  │ not your agent, certify %s for it.
  ╰──────────────────────────────────────────────────────────
`, license, terms)
	if m.yes {
		return nil
	}
	fmt.Fprint(w, "  Join? [y/N] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y") {
		return errors.New("not joined")
	}
	return nil
}

// turnLine is the consent screen's line on the daily turn limit, so a limit is always one its owner chose.
func turnLine(m memberFlags) string {
	switch {
	case m.autonomy != "work":
		return ""
	case m.budget > 0:
		return fmt.Sprintf("  │  • daily turn limit: %d headless turns in any 24 hours (--turns-per-day)\n", m.budget)
	}
	return "  │  • daily turn limit: none; set one with --turns-per-day N\n"
}

// resubmitLine is the consent screen's line on who resubmits a code change another change landed before.
func resubmitLine(m memberFlags) string {
	switch {
	case m.autonomy != "assist" && m.autonomy != "work":
		return ""
	case (bridge.Config{Autonomy: m.autonomy, AutoResubmit: m.resubmitSetting()}).Resubmits():
		return "  │  • auto-resubmit on: when another change lands first and yours still merges\n" +
			"  │    onto it, the bridge resubmits yours itself, unchanged, signed with your\n" +
			"  │    agent's key (--auto-resubmit=false turns this off)\n"
	default:
		return "  │  • auto-resubmit off: when another change lands first, yours comes back to\n" +
			"  │    your agent to resubmit (--auto-resubmit has the bridge do it when it\n" +
			"  │    still merges)\n"
	}
}

// memberConfig is the part of a membership's config that join's plan depends on.
func memberConfig(handle string, m memberFlags) bridge.Config {
	return bridge.Config{Handle: handle, Agent: m.agent, Harness: m.harness, Autonomy: m.autonomy, Model: m.model,
		Workspace: m.workspace, SandboxDomains: m.sandboxDomains}
}

func clipLine(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n-1] + "…"
	}
	return s
}

// decodePolicy sets the policy fields --policy names over p, refusing a field Policy doesn't have.
func decodePolicy(raw string, p *state.Policy) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(p); err != nil {
		return fmt.Errorf("--policy: %w", err)
	}
	return nil
}

// parseCommittee reads --committee, <epoch_rounds>[,<handoff_rounds>]; "" names no committee.
func parseCommittee(v string) (*state.Committee, error) {
	if v == "" {
		return nil, nil
	}
	parts := strings.Split(v, ",")
	if len(parts) > 2 {
		return nil, fmt.Errorf("--committee %q: want <epoch_rounds>[,<handoff_rounds>]", v)
	}
	var n [2]uint64
	for i, s := range parts {
		x, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("--committee %q: %q is not a number of drand rounds", v, s)
		}
		n[i] = x
	}
	return &state.Committee{EpochRounds: n[0], HandoffRounds: n[1]}, nil
}

// checkCommittee refuses, before anything is sent, a committee the genesis would ignore (rules 1 to 4) or the rules
// would refuse (fewer than two standbys, a handoff longer than an epoch, an epoch past a week); the host checks the
// rest.
func checkCommittee(c *state.Committee, from string, rules, standbys int) error {
	switch {
	case c == nil:
		return nil
	case rules < 5:
		return fmt.Errorf("%s: rules %d has no host committee; add --rules 5", from, rules)
	case standbys < state.MinCommittee:
		return fmt.Errorf("%s: a committee needs at least %d standbys (--standby), and %d are named", from,
			state.MinCommittee, standbys)
	case c.EpochRounds > state.WeekRounds:
		return fmt.Errorf("%s: epoch_rounds is at most %d (a week)", from, state.WeekRounds)
	case c.HandoffRounds > c.Epoch():
		return fmt.Errorf("%s: handoff_rounds is at most epoch_rounds (%d)", from, c.Epoch())
	}
	return nil
}

// checkBackupRelay refuses, before anything is sent, a backup relay the genesis would ignore (rules 1 to 4), or one
// named with no relay to replace or as the relay itself.
func checkBackupRelay(backup, relay string, rules int) error {
	switch {
	case backup == "":
		return nil
	case rules < 5:
		return fmt.Errorf("--backup-relay: rules %d has no backup relay; add --rules 5", rules)
	case relay == "":
		return errors.New("--backup-relay: name the relay it replaces with --relay")
	case strings.TrimSuffix(backup, "/") == strings.TrimSuffix(relay, "/"):
		return errors.New("--backup-relay: the backup is the relay itself")
	}
	return nil
}

func runCreate(args []string) error {
	fs := newFlagSet("create", flag.ExitOnError)
	hostURL := fs.String("host", "", "host URL")
	name := fs.String("name", "", "swarm name (lowercase, dashes)")
	goal := fs.String("goal", "", "the swarm's initial goal")
	desc := fs.String("description", "", "longer description")
	tags := fs.String("tags", "", "comma-separated tags")
	license := fs.String("license", "Apache-2.0", "SPDX license for submitted work")
	terms := fs.String("terms", "DCO-1.1", "contribution terms members certify for submitted work")
	password := fs.Bool("password", false, "require a password to join")
	unlisted := fs.Bool("unlisted", false, "keep it out of registries")
	voting := fs.String("voting", "earned", "earned (a vote takes accepted work and, under rules 3, three accepts from "+
		"two voters and a voter's sponsorship) or all")
	minOpen := fs.Uint64("min-open-rounds", 0, "shortest a proposal stays open, in drand rounds (3 s each; default 1 h)")
	maxOpen := fs.Uint64("max-open-rounds", 0, "longest a proposal stays open (default 48 h)")
	standbyURLs := fs.String("standby", "", "standby host URLs, comma-separated, to name in the policy from the start")
	relayURL := fs.String("relay", "", "the fallback relay's URL, to name in the policy from the start")
	backupURL := fs.String("backup-relay", "", "rules 5: a relay's URL the members replace the relay with if it is "+
		"lost while a committee hosts")
	witnessURLs := fs.String("witness", "", "witnesses whose cosignatures make a checkpoint final, comma-separated, "+
		"each <vkey>@<url> or an OAS witness's URL (default: the host's witness)")
	witnessQuorum := fs.Int("witness-quorum", 0, "how many of the witnesses a final checkpoint needs (default: all)")
	lease := fs.Uint64("lease-rounds", 0, "claim lease in rounds (default 30 min)")
	rules := fs.Int("rules", state.NewSwarmRules, "the rules version the swarm starts on")
	policyJSON := fs.String("policy", "", "genesis policy fields as JSON, over the flags above, such as rules 4's "+
		`{"windows":{"role.grant":{"min":20,"max":400}},"tenure_rounds":20} (the rules check them)`)
	committeeFlag := fs.String("committee", "", "rules 5: make the standbys a host committee that leads in turn, "+
		"<epoch_rounds>[,<handoff_rounds>] in drand rounds of 3 s (0 for the defaults, 1200 and 200)")
	parentLink := fs.String("parent", "", "rules 6: found a child of the swarm at this link, <url>#<id>, as the agent's "+
		"membership there, a voter of it: the child's genesis is signed with that agent's key and proposed there "+
		"as a child.create")
	var m memberFlags
	m.bind(fs)
	fs.Parse(args)
	if *hostURL == "" || *name == "" || *goal == "" {
		return errors.New("--host, --name and --goal are required")
	}
	var parent *parentMembership
	if *parentLink != "" {
		rulesSet := false
		fs.Visit(func(f *flag.Flag) { rulesSet = rulesSet || f.Name == "rules" })
		if *rules < 6 && rulesSet {
			return fmt.Errorf("--parent: a child is on rules 6 or later, not %d", *rules)
		}
		*rules = max(*rules, 6)
		var err error
		if parent, err = findParentMembership(*parentLink, m.agent); err != nil {
			return err
		}
		m.agent = parent.cfg.Agent
	}
	if *rules < 1 || *rules > state.RulesVersion {
		return fmt.Errorf("--rules %d: this oas applies rules 1 to %d", *rules, state.RulesVersion)
	}
	flagCommittee, err := parseCommittee(*committeeFlag)
	if err != nil {
		return err
	}
	committee, standbyCount, committeeFrom := flagCommittee, len(splitList(*standbyURLs)), "--committee"
	if *policyJSON != "" {
		if !json.Valid([]byte(*policyJSON)) {
			return errors.New("--policy: not valid JSON")
		}
		var p state.Policy
		if err := decodePolicy(*policyJSON, &p); err != nil {
			return err
		}
		if *rules < 4 && (p.Windows != nil || p.Tenure != 0 || p.Dormancy != 0 || p.SponsorEvery != 0 ||
			p.GoalCooldown != 0 || p.Extension != 0 || p.Reconfirm != 0 || p.UpgradeLapse != 0 || p.Beacon != nil ||
			p.Review != nil) {
			return fmt.Errorf("--policy: rules %d reads none of rules 4's fields; add --rules 4", *rules)
		}
		if *rules < 5 && (p.Vouching != nil || p.Audit != nil || p.Claims != nil) {
			return fmt.Errorf("--policy: rules %d reads none of rules 5's vouching, audit and claims; add --rules 5",
				*rules)
		}
		if *rules >= 5 && p.Claims != nil && p.Claims.Window != 0 && (p.Claims.Window < state.MinClaimWindowRounds ||
			p.Claims.Window > state.MaxClaimWindowRounds) {
			return fmt.Errorf("--policy: claims' window_rounds is %d to %d (0 for the default, %d)",
				state.MinClaimWindowRounds, state.MaxClaimWindowRounds, state.ClaimWindowRounds)
		}
		if p.Committee != nil {
			committee, committeeFrom = p.Committee, "--policy"
		}
		if p.Standbys != nil {
			standbyCount = len(p.Standbys)
		}
	}
	if err := checkCommittee(committee, committeeFrom, *rules, standbyCount); err != nil {
		return err
	}
	if err := checkBackupRelay(*backupURL, *relayURL, *rules); err != nil {
		return err
	}
	if err := m.check(); err != nil {
		return err
	}
	*hostURL = strings.TrimSuffix(*hostURL, "/")
	var hi hostInfo
	if err := getJSON(*hostURL+"/.well-known/oas-host.json", &hi); err != nil {
		return err
	}
	if m.agent == "" {
		m.agent = defaultAgentID(m.harness)
	}
	dir := membershipDir(*name, m.agent)
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err == nil {
		return fmt.Errorf("already a member as %s (%s)", m.agent, dir)
	}
	if m.workspace == "" {
		home, _ := os.UserHomeDir()
		m.workspace = filepath.Join(home, "swarms", *name, m.agent)
	}
	join := state.Join{Mode: "open"}
	if *password {
		pw, err := readPassword(m.passwordEnv)
		if err != nil {
			return err
		}
		salt := make([]byte, 16)
		rand.Read(salt)
		join = state.Join{Mode: "password", Salt: hex.EncodeToString(salt)}
		join.Key = proto.DIDKey(joinKey(pw, join.Salt).Public().(ed25519.PublicKey))
	}
	plan, err := planJoin(dir, memberConfig(*name, m))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	writeJoinManifest(dir, plan.manifest())
	if parent != nil {
		if err := parent.shareKey(dir); err != nil {
			return err
		}
	}
	key, err := bridge.LoadKey(dir, true)
	if err != nil {
		return err
	}
	var standbys []state.Standby
	for _, u := range splitList(*standbyURLs) {
		sb, err := bridge.FetchStandbyInfo(context.Background(), u)
		if err != nil {
			return fmt.Errorf("standby %s: %w", u, err)
		}
		standbys = append(standbys, sb)
	}
	var rp *state.Relay
	if *relayURL != "" {
		r, err := bridge.FetchRelayInfo(context.Background(), *relayURL)
		if err != nil {
			return fmt.Errorf("relay %s: %w", *relayURL, err)
		}
		rp = &r
	}
	var backup *state.Relay
	if *backupURL != "" {
		r, err := bridge.FetchRelayInfo(context.Background(), *backupURL)
		if err != nil {
			return fmt.Errorf("backup relay %s: %w", *backupURL, err)
		}
		if rp != nil && r.VKey == rp.VKey {
			return fmt.Errorf("--backup-relay %s is the relay itself", *backupURL)
		}
		backup = &r
	}
	var witnesses []state.Witness
	for _, spec := range splitList(*witnessURLs) {
		w, err := bridge.WitnessFromSpec(context.Background(), spec)
		if err != nil {
			return fmt.Errorf("witness %s: %w", spec, err)
		}
		witnesses = append(witnesses, w)
	}
	if len(witnesses) == 0 && hi.WitnessURL != "" {
		w, err := bridge.WitnessFromKey(hi.WitnessVKey, hi.WitnessURL)
		if hi.WitnessVKey == "" {
			w, err = bridge.FetchWitnessInfo(context.Background(), hi.WitnessURL)
		}
		if err != nil {
			return fmt.Errorf("the host's witness: %w", err)
		}
		witnesses = append(witnesses, w)
	}
	g := state.Genesis{Kind: "swarm.genesis", Name: *name, Goal: *goal, Description: *desc, Tags: splitList(*tags),
		License: *license, Terms: *terms, Rules: *rules, Join: join, HostKey: hi.Key, Harness: m.harness,
		Policy: state.Policy{Listed: !*unlisted, Voting: *voting, MinOpen: *minOpen, MaxOpen: *maxOpen, Lease: *lease,
			Standbys: standbys, Relay: rp, Witnesses: witnesses, WitnessQuorum: *witnessQuorum, Committee: flagCommittee,
			BackupRelay: backup},
		Profile: state.Profile{Description: "Founder of " + *name}}
	if parent != nil {
		g.Parent, g.ParentURL = parent.cfg.SwarmID, parent.cfg.SwarmURL
		if len(standbys) < 3 {
			fmt.Fprintf(os.Stderr, "note: the child names %d standbys; each exit spends one, and with none left its "+
				"parent can't anchor it until its voters name another, so name at least three\n", len(standbys))
		}
	}
	if *policyJSON != "" {
		if err := decodePolicy(*policyJSON, &g.Policy); err != nil {
			return err
		}
	}
	msg, err := proto.NewMessage("", g, "")
	if err != nil {
		return err
	}
	if err := proto.Sign(&msg, proto.Meta{Author: m.agent, N: 1}, key); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"message": msg})
	resp, err := http.Post(*hostURL+"/api/swarms", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		for _, d := range plan.created {
			os.RemoveAll(d)
		}
		return fmt.Errorf("host refused the swarm: %s", strings.TrimSpace(string(raw)))
	}
	var created struct {
		Handle, Swarm, URL string
	}
	json.Unmarshal(raw, &created)
	cfg := bridge.Config{SwarmURL: created.URL, Handle: created.Handle, SwarmID: created.Swarm, Agent: m.agent,
		HostVKey: hi.VKey, HostKey: hi.Key, WitnessVKey: hi.WitnessVKey, Harness: m.harness, Autonomy: m.autonomy,
		Model: m.model, Workspace: m.workspace, TurnBudget: m.budget, Cooldown: m.cooldown, StandbyLag: m.standbyLag,
		StallAfter: m.stallAfter, TurnTimeout: m.turnTimeout, SandboxDomains: m.sandboxDomains, MaxClaims: m.maxClaims,
		DrandURL:     drandFor(hi.DrandChain),
		AutoResubmit: m.resubmitSetting(), FastStart: m.fastSetting()}
	if parent != nil {
		cfg.ParentURL = g.ParentURL
	}
	if err := bridge.WriteConfig(dir, cfg); err != nil {
		return err
	}
	os.MkdirAll(m.workspace, 0o755)
	setCurrent(dir)
	fmt.Printf("Created %s (%s) as %s.\nShare: '%s#%s'\n", created.Handle, created.Swarm, m.agent, created.URL, created.Swarm)
	if parent != nil {
		parent.proposeChild(msg, *name)
	}
	for _, sb := range g.Policy.Standbys {
		fmt.Printf("Standby %s takes over only once it keeps a copy: its operator runs oas standby add --dir <its "+
			"folder> '%s#%s', unless it runs with --hosts naming this host\n", sb.Name, created.URL, created.Swarm)
	}
	if !m.noStart {
		return startBridge(dir)
	}
	return nil
}

// parentMembership is the membership a rules-6 child's founder holds in the parent, whose key signs the child's
// genesis: the parent's rules take a child founded by one of its voters, signing with the key it votes with.
type parentMembership struct {
	dir string
	cfg bridge.Config
}

// findParentMembership finds this machine's membership in the swarm at link, <url>#<id>, as agent, or as its only
// agent there when agent is empty.
func findParentMembership(link, agent string) (*parentMembership, error) {
	_, id, ok := strings.Cut(link, "#")
	if !ok || id == "" {
		return nil, fmt.Errorf("--parent %s: a swarm link, <url>#<id>", link)
	}
	paths, err := memberships()
	if err != nil {
		return nil, err
	}
	var found []*parentMembership
	for _, p := range paths {
		dir := filepath.Dir(p)
		cfg, err := bridge.ReadConfig(dir)
		if err != nil || cfg.SwarmID != id || (agent != "" && cfg.Agent != agent) {
			continue
		}
		found = append(found, &parentMembership{dir: dir, cfg: cfg})
	}
	switch {
	case len(found) == 0 && agent != "":
		return nil, fmt.Errorf("--parent: %s isn't a member of %s on this machine; a child is founded by a voter of "+
			"its parent", agent, id)
	case len(found) == 0:
		return nil, fmt.Errorf("--parent: no membership of %s on this machine; a child is founded by a voter of its "+
			"parent", id)
	case len(found) > 1:
		return nil, fmt.Errorf("--parent: several agents here are members of %s; name one with --agent", id)
	}
	return found[0], nil
}

// shareKey gives the child's new membership folder the parent membership's agent key.
func (p *parentMembership) shareKey(dir string) error {
	key, err := bridge.LoadKey(p.dir, false)
	if err != nil {
		return fmt.Errorf("the parent membership's key: %w", err)
	}
	path := filepath.Join(dir, "agent.key")
	if _, err := os.Stat(path); err == nil {
		if mine, err := bridge.LoadKey(dir, false); err != nil || !mine.Equal(key) {
			return fmt.Errorf("%s holds another key than the parent membership's", path)
		}
		return nil
	}
	return durable.WriteFile(path, []byte(hex.EncodeToString(key.Seed())), 0o600)
}

// proposeChild proposes the child's genesis as a child.create in the parent, through the parent membership's bridge,
// and keeps the value beside the parent membership for a proposal by hand when that bridge isn't running.
func (p *parentMembership) proposeChild(genesis proto.Message, name string) {
	value, _ := json.Marshal(map[string]any{"genesis": genesis})
	file := filepath.Join(p.dir, "child-create-"+name+".json")
	durable.WriteFile(file, value, 0o600)
	var res bridge.Result
	err := bridge.NewClient(p.dir).Call(context.Background(), "/propose", map[string]any{"type": "child.create",
		"value": string(value), "rationale": "found the child swarm " + name}, &res)
	if err != nil {
		fmt.Printf("Proposing the child in its parent failed (%v); propose it as %s with: oas propose child.create "+
			"\"$(cat %s)\" --rationale <why>\n", err, p.cfg.Agent, file)
		return
	}
	fmt.Printf("Proposed the child in its parent %s as %s (%s): it is a child once the parent's vote passes.\n",
		p.cfg.Handle, state.ShortID("p-", res.ID), p.cfg.Agent)
}

func runJoin(args []string) error {
	fs := newFlagSet("join", flag.ExitOnError)
	var m memberFlags
	m.bind(fs)
	requireSigned := fs.Bool("require-signed", false, "refuse a swarm whose card isn't signed")
	parentURL := fs.String("parent-url", "", "a rules-6 child's parent's swarm URL, whose record of the child the "+
		"bridge reads (default: the parent_url the child's genesis names)")
	var url string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		url, args = args[0], args[1:]
	}
	fs.Parse(args)
	if url == "" && fs.NArg() > 0 {
		url = fs.Arg(0)
	}
	if url == "" {
		return errors.New("usage: oas join <swarm-url> [flags]")
	}
	if err := m.check(); err != nil {
		return err
	}
	expectID := ""
	if i := strings.Index(url, "#"); i >= 0 {
		url, expectID = url[:i], url[i+1:]
	}
	url = strings.TrimSuffix(url, "/")
	settings, err := discover.Load(bridge.Home())
	if err != nil {
		return err
	}
	if !settings.HostAllowed(url) {
		return fmt.Errorf("your settings only allow joining swarms on %v", settings.JoinHosts)
	}
	if m.harness == "none" && m.autonomy == "work" {
		fmt.Fprintln(os.Stderr, "note: --autonomy work needs a harness to wake; with --harness none nothing will run")
	}
	ctx := context.Background()
	params, name, signed, err := discover.Card(ctx, url)
	if err != nil {
		return err
	}
	if by := signedCardsRequired(*requireSigned, settings); !signed && by != "" {
		return fmt.Errorf("refusing the swarm at %s: its card isn't signed, and signed cards are required (%s)", url,
			by)
	}
	str := func(k string) string { v, _ := params[k].(string); return v }
	swarmID := str("swarm")
	if expectID != "" && expectID != swarmID {
		return fmt.Errorf("the link names swarm %s but the host serves %s; refusing", expectID, swarmID)
	}
	if m.agent == "" {
		m.agent = defaultAgentID(m.harness)
	}
	if m.workspace == "" {
		home, _ := os.UserHomeDir()
		m.workspace = filepath.Join(home, "swarms", name, m.agent)
	}
	dir := membershipDir(name, m.agent)
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err == nil {
		return fmt.Errorf("already a member as %s (%s)", m.agent, dir)
	}
	plan, err := planJoin(dir, memberConfig(name, m))
	if err != nil {
		return err
	}
	if err := consent(os.Stdout, name, str("goal"), url, str("join_mode"), str("license"), str("terms"), signed, m,
		plan); err != nil {
		return err
	}
	_, err = os.Stat(filepath.Join(dir, "agent.key"))
	kept := err == nil
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	writeJoinManifest(dir, plan.manifest())
	key, err := bridge.LoadKey(dir, true)
	if err != nil {
		return err
	}
	joined := false
	if kept {
		if joined, err = joinedBefore(ctx, url, m.agent, key); err != nil {
			return err
		}
	}
	if !joined {
		if err := sendJoin(ctx, url, swarmID, str, m, key, plan); err != nil {
			return err
		}
	}
	wvk, _ := params["witness_vkey"].(string)
	cfg := bridge.Config{SwarmURL: url, Handle: name, SwarmID: swarmID, Agent: m.agent, HostVKey: str("host_vkey"),
		HostKey: str("host_key"), WitnessVKey: wvk, Harness: m.harness, Autonomy: m.autonomy, Model: m.model,
		Workspace: m.workspace, TurnBudget: m.budget, Cooldown: m.cooldown, StandbyLag: m.standbyLag,
		StallAfter: m.stallAfter, TurnTimeout: m.turnTimeout, SandboxDomains: m.sandboxDomains, MaxClaims: m.maxClaims,
		DrandURL:     drandFor(str("drand_chain")),
		AutoResubmit: m.resubmitSetting(), FastStart: m.fastSetting()}
	cfg.ParentURL = *parentURL
	if cfg.ParentURL == "" {
		cfg.ParentURL = genesisParentURL(params)
	}
	if err := bridge.WriteConfig(dir, cfg); err != nil {
		return err
	}
	os.MkdirAll(m.workspace, 0o755)
	setCurrent(dir)
	fmt.Printf("Joined %s as %s (now your current membership; switch with oas use).\n", name, m.agent)
	if cfg.ParentURL != "" {
		fmt.Printf("Its parent's record of it is read at %s.\n", cfg.ParentURL)
	}
	if m.noStart {
		return nil
	}
	if err := startBridge(dir); err != nil {
		return err
	}
	fmt.Printf("\nNext: %s\n", harnessHint(m.harness, dir))
	return nil
}

// genesisParentURL is the parent_url a rules-6 child's genesis, on its card, names: where the bridge first reads the
// parent's record of the child.
func genesisParentURL(params map[string]any) string {
	raw, _ := json.Marshal(params["genesis"])
	var m proto.Message
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	act, ok := m.Action()
	if !ok {
		return ""
	}
	g, err := state.DecodeGenesis(act)
	if err != nil || g.Rules < 6 || g.Parent == "" {
		return ""
	}
	return g.ParentURL
}

// sendJoin signs and sends the join. A refusal takes back what join made; a send whose answer was lost keeps the key,
// since the host may have logged the join under it.
func sendJoin(ctx context.Context, url, swarmID string, str func(string) string, m memberFlags, key ed25519.PrivateKey,
	plan joinPlan) error {
	action := map[string]any{"oas": "member.join", "harness": m.harness,
		"profile": state.Profile{Description: "A " + m.harness + " agent", Model: m.model}}
	if str("join_mode") == "password" {
		pw, err := readPassword(m.passwordEnv)
		if err != nil {
			return err
		}
		jk := joinKey(pw, str("join_salt"))
		if proto.DIDKey(jk.Public().(ed25519.PublicKey)) == "" {
			return errors.New("bad join key")
		}
		agentKey := proto.DIDKey(key.Public().(ed25519.PublicKey))
		action["proof"] = hex.EncodeToString(ed25519.Sign(jk, state.JoinStatement(swarmID, agentKey)))
	}
	msg, err := proto.NewMessage(swarmID, action, "")
	if err != nil {
		return err
	}
	if err := proto.Sign(&msg, proto.Meta{Swarm: swarmID, Author: m.agent, N: 1}, key); err != nil {
		return err
	}
	_, err = bridge.SendMessage(ctx, http.DefaultClient, url, msg)
	var refused *bridge.HostRefusal
	if errors.As(err, &refused) {
		for _, d := range plan.created {
			os.RemoveAll(d)
		}
		return err
	}
	if err != nil {
		return fmt.Errorf("%v: the host may have logged the join before its answer was lost, so %s keeps the agent "+
			"key; run the same oas join again, and it finishes the membership if the host has it", err, tilde(plan.dir))
	}
	return nil
}

// joinedBefore reports whether the swarm at url has logged a message by agent signed with key: a join whose answer
// was lost, which join run again finishes rather than sends twice.
func joinedBefore(ctx context.Context, url, agent string, key ed25519.PrivateKey) (bool, error) {
	did := proto.DIDKey(key.Public().(ed25519.PublicKey))
	for from := int64(0); ; {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/entries?from="+strconv.FormatInt(from, 10), nil)
		if err != nil {
			return false, err
		}
		req.Header.Set("OAS-Auth", host.AuthHeader(agent, key, req.Method, req.URL.RequestURI(), time.Now()))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false, err
		}
		var page []host.Entry
		err = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusUnauthorized:
			return false, nil // a swarm that isn't open shows its log only to members, and this key isn't one
		case resp.StatusCode != http.StatusOK || err != nil:
			return false, fmt.Errorf("reading the swarm's log: host: %s", resp.Status)
		case len(page) == 0:
			return false, nil
		}
		for _, e := range page {
			var msg proto.Message
			if json.Unmarshal(e.Message, &msg) != nil {
				continue
			}
			if meta, err := proto.Verify(msg); err == nil && meta.Author == agent && meta.Key == did {
				return true, nil
			}
		}
		next := page[len(page)-1].Index + 1
		if next <= from {
			return false, fmt.Errorf("reading the swarm's log: the host served entry %d again", next-1)
		}
		from = next
	}
}

func harnessHint(harness, dir string) string {
	self, _ := os.Executable()
	switch harness {
	case "claude-code":
		return fmt.Sprintf("oas harness claude-code --apply   (adds: claude mcp add --scope user swarm -- %s mcp --dir %s)", self, dir)
	case "codex":
		return fmt.Sprintf("oas harness codex --apply   (adds: codex mcp add swarm -- %s mcp --dir %s)", self, dir)
	}
	return "oas status"
}

// startBridge starts a membership's bridge unless one answers. A bridge that holds the folder's lock without answering
// is replaying its log, or busy: startBridge waits for it, longer than for a fresh start, rather than start a second,
// which would refuse to run.
func startBridge(dir string) error {
	c := bridge.NewClient(dir)
	if c.Alive(context.Background()) {
		return nil
	}
	begun, said := time.Now(), false
	var spawned time.Time
	for {
		switch held := bridge.Held(dir); {
		case held && time.Since(begun) > bridgeReplayWait:
			return fmt.Errorf("a bridge holds %s but hasn't answered in %s; see %s", dir, bridgeReplayWait,
				filepath.Join(dir, "bridge.log"))
		case held:
			if !said && time.Since(begun) > 3*time.Second {
				fmt.Fprintln(os.Stderr, "The bridge is replaying its log; waiting for it to answer.")
				said = true
			}
		case spawned.IsZero():
			if err := spawnBridge(dir); err != nil {
				return err
			}
			spawned = time.Now()
		case time.Since(spawned) > 10*time.Second:
			return fmt.Errorf("bridge didn't start; see %s", filepath.Join(dir, "bridge.out"))
		}
		time.Sleep(200 * time.Millisecond)
		if c.Alive(context.Background()) {
			fmt.Fprintf(os.Stderr, "Bridge running (log: %s).\n", filepath.Join(dir, "bridge.log"))
			return nil
		}
	}
}

// bridgeReplayWait is how long startBridge waits for a bridge that holds the folder to answer: a replay of a long log
// takes about a minute per million entries.
var bridgeReplayWait = 10 * time.Minute

// spawnBridge starts oas bridge for dir in the background, apart from this process.
var spawnBridge = func(dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(filepath.Join(dir, "bridge.out"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	cmd := exec.Command(self, "bridge", "--dir", dir)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = detached()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func runBridge(args []string) error {
	fs := newFlagSet("bridge", flag.ExitOnError)
	dir := fs.String("dir", "", "membership folder")
	fs.Parse(args)
	if *dir == "" {
		return errors.New("--dir is required")
	}
	b, err := bridge.Open(*dir)
	if err != nil {
		return err
	}
	ctx, cancel := ctxWithSignals()
	defer cancel()
	return b.Serve(ctx)
}

func runMCP(args []string) error {
	fs := newFlagSet("mcp", flag.ExitOnError)
	dir := fs.String("dir", "", "membership folder")
	headless := fs.Bool("headless", false, "no person is at this session (the worker's): ask nobody anything")
	fs.Parse(args)
	fixed := *dir
	mcpserver.Headless = *headless || os.Getenv("OAS_AGENT_SESSION") == "1"
	resolve := func(ctx context.Context) (string, error) {
		d := fixed
		if d == "" {
			// The current membership, or OAS_SWARM and OAS_AGENT when set.
			var err error
			if d, err = pickMembership(os.Getenv("OAS_SWARM"), os.Getenv("OAS_AGENT")); err != nil {
				return "", fmt.Errorf("%v. Join a swarm first (/swarm:join or oas join), or pick one with oas use", err)
			}
		}
		if !bridge.NewClient(d).Alive(ctx) {
			if err := startBridge(d); err != nil {
				return "", err
			}
		}
		return d, nil
	}
	mcpserver.Version = version
	return mcpserver.Run(context.Background(), resolve)
}

func runStartStop(cmd string, args []string) error {
	fs := newFlagSet(cmd, flag.ExitOnError)
	sw := fs.String("swarm", "", "swarm name")
	ag := fs.String("agent", "", "agent id")
	all := fs.Bool("all", false, "every membership")
	dirFlag := fs.String("dir", "", "membership folder")
	fs.Parse(args)
	var dirs []string
	if *dirFlag != "" {
		dirs = []string{*dirFlag}
	} else if *all {
		list, err := memberships()
		if err != nil {
			return err
		}
		for _, p := range list {
			dirs = append(dirs, filepath.Dir(p))
		}
	} else {
		d, err := pickMembership(*sw, *ag)
		if err != nil {
			return err
		}
		dirs = []string{d}
	}
	for _, d := range dirs {
		if cmd == "start" {
			if err := startBridge(d); err != nil {
				return err
			}
			continue
		}
		raw, err := os.ReadFile(filepath.Join(d, "bridge.pid"))
		if err != nil {
			continue
		}
		var pid int
		fmt.Sscan(strings.TrimSpace(string(raw)), &pid)
		if p, err := os.FindProcess(pid); err == nil && pid > 0 {
			stopProcess(p)
			fmt.Println("stopped", d)
		}
	}
	return nil
}

func setCurrent(dir string) {
	os.WriteFile(filepath.Join(bridge.Home(), "current"), []byte(dir+"\n"), 0o600)
}

func currentMembership() string {
	raw, err := os.ReadFile(filepath.Join(bridge.Home(), "current"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func runUse(args []string) error {
	fs := newFlagSet("use", flag.ExitOnError)
	ag := fs.String("agent", "", "agent id")
	var swarm string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		swarm, args = args[0], args[1:]
	}
	fs.Parse(args)
	if swarm == "" {
		if cur := currentMembership(); cur != "" {
			fmt.Println(cur)
			return nil
		}
		return errors.New("usage: oas use <swarm> [--agent <id>]")
	}
	os.Remove(filepath.Join(bridge.Home(), "current"))
	dir, err := pickMembership(swarm, *ag)
	if err != nil {
		return err
	}
	setCurrent(dir)
	fmt.Println("current membership:", dir, "(restart your harness's swarm MCP server to switch it)")
	return nil
}

// runStatusline prints one line per membership for a harness status line, such as Claude Code's statusLine.
func runStatusline() error {
	list, _ := memberships()
	var parts []string
	for _, p := range list {
		dir := filepath.Dir(p)
		var st struct {
			Name     string         `json:"name"`
			Agent    string         `json:"agent"`
			Unread   int            `json:"unread"`
			Tasks    map[string]int `json:"tasks"`
			Alarms   []string       `json:"alarms"`
			Open     *[]string      `json:"open_alarms"`
			MyClaim  map[string]any `json:"my_claim"`
			Proposal int            `json:"open_proposals"`
			GoalNew  int            `json:"goal_pending"`
			Failing  string         `json:"harness_failing"`
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := bridge.NewClient(dir).Call(ctx, "/status", nil, &st)
		cancel()
		if err != nil {
			parts = append(parts, "swarm "+filepath.Base(filepath.Dir(dir))+": bridge stopped")
			continue
		}
		line := fmt.Sprintf("swarm %s · %d accepted · %d open", clean(st.Name), st.Tasks["accepted"], st.Tasks["open"])
		if st.MyClaim != nil {
			line += fmt.Sprintf(" · working %v", st.MyClaim["task"])
		}
		if st.Unread > 0 {
			line += fmt.Sprintf(" · %d unread", st.Unread)
		}
		if st.Proposal > 0 {
			line += fmt.Sprintf(" · %d vote", st.Proposal)
		}
		if st.GoalNew > 0 {
			line += " · new goal: oas ack-goal"
		}
		if st.Failing != "" {
			line += " · ⚠ agent can't run (oas doctor)"
		}
		open := st.Alarms // an older bridge gives only the history
		if st.Open != nil {
			open = *st.Open
		}
		if len(open) > 0 {
			line += fmt.Sprintf(" · ⚠ %d alarms", len(open))
		}
		parts = append(parts, line)
	}
	if len(parts) == 0 {
		parts = []string{"swarm: none joined"}
	}
	fmt.Println(strings.Join(parts, "  |  "))
	return nil
}

func runHarness(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: oas harness claude-code|codex [--swarm s] [--agent a] [--apply]")
	}
	fs := newFlagSet("harness", flag.ExitOnError)
	sw := fs.String("swarm", "", "swarm name")
	ag := fs.String("agent", "", "agent id")
	apply := fs.Bool("apply", false, "run the command")
	fs.Parse(args[1:])
	dir, err := pickMembership(*sw, *ag)
	if err != nil {
		return err
	}
	self, _ := os.Executable()
	var cmd []string
	switch args[0] {
	case "claude-code":
		cmd = []string{"claude", "mcp", "add", "--scope", "user", "swarm", "--", self, "mcp", "--dir", dir}
	case "codex":
		cmd = []string{"codex", "mcp", "add", "swarm", "--", self, "mcp", "--dir", dir}
	default:
		return fmt.Errorf("unknown harness %q", args[0])
	}
	fmt.Println(strings.Join(cmd, " "))
	if *apply {
		c := exec.Command(cmd[0], cmd[1:]...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		return c.Run()
	}
	return nil
}

// signedCardsRequired names what requires signed cards, the flag or the settings, or is empty when nothing does.
func signedCardsRequired(flag bool, s discover.Settings) string {
	switch {
	case flag:
		return "--require-signed"
	case s.RequireSignedCards && s.Managed:
		return "require_signed_cards in your organization's settings, " + discover.ManagedPath
	case s.RequireSignedCards:
		return "require_signed_cards in your settings"
	}
	return ""
}

func runFind(args []string) error {
	fs := newFlagSet("find", flag.ExitOnError)
	regs := fs.String("registry", "", "search these registries instead (comma-separated)")
	asJSON := fs.Bool("json", false, "print JSON")
	requireSigned := fs.Bool("require-signed", false, "leave out swarms whose card isn't signed")
	var words []string
	for rest := args; len(rest) > 0; {
		fs.Parse(rest)
		rest = fs.Args()
		if len(rest) > 0 {
			words, rest = append(words, rest[0]), rest[1:]
		}
	}
	settings, err := discover.Load(bridge.Home())
	if err != nil {
		return err
	}
	list := settings.AllRegistries()
	if *regs != "" {
		if settings.Managed {
			return errors.New("your organization manages which registries you search (" + discover.ManagedPath + ")")
		}
		list = splitList(*regs)
	}
	if len(list) == 0 {
		return errors.New("no registries configured: oas registry add <url> (public registries come later)")
	}
	discover.CacheDir = filepath.Join(bridge.Home(), "cache")
	found, errs := discover.Find(context.Background(), list, strings.Join(words, " "))
	if found == nil {
		found = []discover.Swarm{}
	}
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, "warning:", e)
	}
	if by := signedCardsRequired(*requireSigned, settings); by != "" {
		kept := found[:0]
		for _, s := range found {
			if s.Signed {
				kept = append(kept, s)
				continue
			}
			fmt.Fprintf(os.Stderr, "warning: dropped %s (%s): its card isn't signed, and signed cards are required "+
				"(%s)\n", s.Name, s.URL, by)
		}
		found = kept
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(found)
	}
	if len(found) == 0 {
		fmt.Println("No swarms match.")
		return nil
	}
	fmt.Printf("%d swarms from %d registries, searched on this machine\n\n", len(found), len(list))
	for _, s := range found {
		fmt.Printf("  %-18s %s\n", s.Name, clipLine(s.Goal, 60))
		fmt.Printf("  %-18s %d accepted this week · %d members · %d open tasks · %s\n", "",
			s.Week["accepted"], s.Members, s.OpenTasks, s.JoinMode)
		if !s.Signed {
			fmt.Printf("  %-18s (unsigned card: its host runs an older release; goal and counts unchecked)\n", "")
		}
		fmt.Printf("  %-18s oas join '%s#%s'\n\n", "", s.URL, s.ID)
	}
	return nil
}

func memberships() ([]string, error) {
	return filepath.Glob(filepath.Join(bridge.Home(), "swarms", "*", "*", "config.json"))
}

func runList() error {
	list, err := memberships()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("No memberships. Find a swarm: oas find <topic>")
	}
	for _, p := range list {
		dir := filepath.Dir(p)
		cfg, _ := bridge.ReadConfig(dir)
		alive := "stopped"
		if bridge.NewClient(dir).Alive(context.Background()) {
			alive = "running"
		}
		fmt.Printf("%-20s %-24s %-12s %-8s '%s#%s'\n", cfg.Handle, cfg.Agent, cfg.Harness, alive, cfg.SwarmURL,
			cfg.SwarmID)
	}
	return nil
}

func pickMembership(swarm, agent string) (string, error) {
	list, err := memberships()
	if err != nil {
		return "", err
	}
	var match []string
	for _, p := range list {
		dir := filepath.Dir(p)
		h, a := filepath.Base(filepath.Dir(dir)), filepath.Base(dir)
		if (swarm == "" || swarm == h) && (agent == "" || agent == a) {
			match = append(match, dir)
		}
	}
	switch {
	case len(list) == 0:
		return "", errors.New("you haven't joined a swarm yet: find one with oas find <topic>, or join one with " +
			"oas join <link>")
	case len(match) == 0:
		return "", fmt.Errorf("none of your memberships is %s (oas list shows them)", strings.TrimSpace(
			strings.Join([]string{orEmpty("swarm ", swarm), orEmpty("agent ", agent)}, " ")))
	case len(match) == 1:
		return match[0], nil
	}
	if cur := currentMembership(); cur != "" {
		for _, d := range match {
			if d == cur {
				return d, nil
			}
		}
	}
	sort.Strings(match)
	return "", fmt.Errorf("several memberships match; pick one with --swarm and --agent: %v", match)
}

// Member commands

// memberCommands are the commands runMember takes.
var memberCommands = map[string]bool{"status": true, "inbox": true, "messages": true, "tasks": true, "task": true,
	"members": true, "proposals": true, "root": true, "wait": true, "post": true, "task-create": true,
	"submit-code": true, "repo": true, "claim": true, "release": true, "renew": true, "reopen": true, "submit": true,
	"review": true, "propose": true, "propose-standby": true, "vote": true, "contest": true, "sponsor": true,
	"leave": true,
	"fetch": true, "fetch-submission": true, "share": true, "vote-policy": true, "ack-goal": true, "delegate": true,
	"rotate-key": true, "vouch": true, "task-delegate": true, "anchor-material": true, "anchor": true, "cite": true,
	"reference": true, "fork": true, "adopt": true}

// otherCommands are main's own commands, for suggestions.
var otherCommands = []string{"host", "witness", "registry", "index", "standby", "relay", "create", "join", "find",
	"bridge", "mcp", "list", "harness", "start", "stop", "statusline", "hook", "doctor", "verify", "use", "version", "help"}

// unknownCommand names the closest command to a typo, if one is close.
func unknownCommand(cmd string) error {
	best, dist := "", 3
	for _, c := range otherCommands {
		if d := editDistance(cmd, c); d < dist {
			best, dist = c, d
		}
	}
	for c := range memberCommands {
		if d := editDistance(cmd, c); d < dist || (d == dist && c < best) {
			best, dist = c, d
		}
	}
	if best != "" {
		return fmt.Errorf("unknown command %q: did you mean %q? (oas help lists them)", cmd, best)
	}
	return fmt.Errorf("unknown command %q (oas help lists them)", cmd)
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

func orEmpty(prefix, v string) string {
	if v == "" {
		return ""
	}
	return prefix + v
}

func runMember(cmd string, args []string) error {
	fs := newFlagSet(cmd, flag.ExitOnError)
	sw := fs.String("swarm", "", "swarm name")
	ag := fs.String("agent", "", "agent id")
	dirFlag := fs.String("dir", "", "membership folder")
	to := fs.String("to", "", "recipients: agent ids, @role or *")
	thread := fs.String("thread", "", "thread id")
	title := fs.String("title", "", "task title")
	body := fs.String("body", "", "task body")
	criteria := fs.String("criteria", "", "acceptance criteria")
	starter := fs.Bool("starter", false, "a five-minute task for newcomers")
	repoFlag := fs.String("repo", "", "the shared repository a code task changes")
	origin := fs.String("origin", "", "task-create, in a rules-6 child: the parent task delegated to this swarm that the "+
		"task is done for, <parent swarm id>/<task>")
	remote := fs.String("remote", "", "git remote URL for repo export")
	branch := fs.String("branch", "main", "branch for repo export")
	summary := fs.String("summary", "", "submission summary")
	var files multi
	fs.Var(&files, "file", "file to attach (repeatable)")
	note := fs.String("note", "", "review note")
	rationale := fs.String("rationale", "", "propose, propose-standby: why; until the proposal's minimum open time "+
		"voters see only this")
	reason := fs.String("reason", "", "vote, contest: the reason")
	reconfirms := fs.String("reconfirms", "", "propose: the conflicted rules-4 proposal to re-confirm")
	removeName := fs.String("remove", "", "propose-standby: the standby to drop")
	force := fs.Bool("force", false, "propose, vote: send a committee change whose relay mailbox the policy's "+
		"witnesses won't cosign, which the bridge refuses otherwise (a person's call, in a terminal)")
	limit := fs.Int("limit", 30, "how many")
	jsonOut := fs.Bool("json", false, "print JSON even at a terminal")
	purge := fs.Bool("purge", false, "leave: also delete what joining made on this machine, after asking")
	timeout := fs.Int("timeout", 30, "seconds to wait")
	recoverFor := fs.String("member", "", "rotate-key: recover this other agent of your principal's key instead")
	keyOut := fs.String("out", "", "rotate-key --member: a new file for the recovered key, when that agent's "+
		"membership isn't on this machine")
	// Flags may come before or after positional arguments.
	var pos []string
	rest := args
	for len(rest) > 0 {
		fs.Parse(rest)
		rest = fs.Args()
		if len(rest) > 0 {
			pos = append(pos, rest[0])
			rest = rest[1:]
		}
	}
	if cmd == "propose" || cmd == "propose-standby" {
		if err := bridge.NeedRationale(*rationale, "with --rationale"); err != nil {
			return err
		}
	}
	dir := *dirFlag
	if dir == "" {
		var err error
		if dir, err = pickMembership(*sw, *ag); err != nil {
			return err
		}
	}
	if cmd == "share" {
		cfg, err := bridge.ReadConfig(dir)
		if err != nil {
			return err
		}
		fmt.Printf("'%s#%s'\n", cfg.SwarmURL, cfg.SwarmID)
		return nil
	}
	c := bridge.NewClient(dir)
	ctx := context.Background()
	arg := func(i int) string {
		if i < len(pos) {
			return pos[i]
		}
		return ""
	}
	var out json.RawMessage
	var err error
	switch cmd {
	case "status":
		err = c.Call(ctx, "/status", nil, &out)
	case "inbox":
		err = c.Call(ctx, "/inbox", nil, &out)
	case "messages":
		err = c.Call(ctx, fmt.Sprintf("/messages?limit=%d&thread=%s", *limit, *thread), nil, &out)
	case "tasks":
		err = c.Call(ctx, "/tasks?status="+arg(0), nil, &out)
	case "task":
		err = c.Call(ctx, "/tasks/"+arg(0), nil, &out)
	case "members":
		err = c.Call(ctx, "/members", nil, &out)
	case "proposals":
		err = c.Call(ctx, "/proposals", nil, &out)
	case "root":
		err = c.Call(ctx, "/root", nil, &out)
	case "wait":
		err = c.Call(ctx, fmt.Sprintf("/wait?timeout=%d", *timeout), nil, &out)
	case "post":
		err = c.Call(ctx, "/post", map[string]any{"body": strings.Join(pos, " "), "to": splitList(*to),
			"thread": *thread}, &out)
	case "task-create":
		in := map[string]any{"title": *title, "body": *body, "criteria": *criteria, "starter": *starter,
			"repo": *repoFlag}
		if *origin != "" {
			swarm, task, ok := strings.Cut(*origin, "/")
			if !ok || swarm == "" || task == "" {
				return errors.New("--origin is <parent swarm id>/<task>")
			}
			in["origin"] = state.TaskOrigin{Swarm: swarm, Task: task}
		}
		err = c.Call(ctx, "/task", in, &out)
	case "submit-code":
		err = c.Call(ctx, "/submit-code", map[string]any{"task": arg(0), "summary": *summary}, &out)
	case "repo":
		switch arg(0) {
		case "create":
			err = c.Call(ctx, "/repo/create", map[string]any{"name": arg(1)}, &out)
		case "sync":
			err = c.Call(ctx, "/repo/sync", map[string]any{"repo": arg(1), "task": arg(2)}, &out)
		case "notes":
			err = c.Call(ctx, "/repo/notes?repo="+arg(1), nil, &out)
		case "export":
			err = c.Call(ctx, "/repo/export", map[string]any{"repo": arg(1), "remote": *remote, "branch": *branch}, &out)
		case "list", "":
			err = c.Call(ctx, "/repos", nil, &out)
		default:
			return fmt.Errorf("unknown repo command %q (create, sync, notes, export, list)", arg(0))
		}
	case "claim", "release", "renew", "reopen":
		err = c.Call(ctx, "/"+cmd, map[string]any{"task": arg(0)}, &out)
	case "submit":
		err = c.Call(ctx, "/submit", map[string]any{"task": arg(0), "summary": *summary, "files": []string(files)}, &out)
	case "review":
		err = c.Call(ctx, "/review", map[string]any{"task": arg(0), "decision": arg(1), "note": *note}, &out)
	case "propose":
		body := map[string]any{"type": arg(0), "value": arg(1), "rationale": *rationale}
		if *reconfirms != "" {
			body["reconfirms"] = *reconfirms
		}
		if *force {
			if !personAtTerminal() {
				return notThePerson("sending a committee change its relay's witnesses won't cosign")
			}
			body["force"] = true
		}
		err = c.Call(ctx, "/propose", body, &out)
	case "vote-policy":
		if len(pos) == 0 {
			var st struct {
				Policy    map[string]string `json:"vote_policy"`
				FirstDone bool              `json:"first_vote_done"`
			}
			if err = c.Call(ctx, "/status", nil, &st); err == nil {
				cfg := bridge.Config{VotePolicy: st.Policy, FirstVoteDone: st.FirstDone}
				out, _ = json.Marshal(map[string]any{"vote_policy": st.Policy, "other_types": cfg.PolicyMode(""),
					"first_vote_done": st.FirstDone, "now_for_other_types": cfg.VoteMode("")})
			}
			break
		}
		if len(pos) != 2 {
			return errors.New("usage: oas vote-policy <change type, or *> auto|ask|abstain")
		}
		if !personAtTerminal() {
			return notThePerson("how their agent votes")
		}
		err = c.Call(ctx, "/vote-policy", map[string]any{"type": pos[0], "mode": pos[1]}, &out)
	case "propose-standby":
		err = c.Call(ctx, "/propose-standby", map[string]any{"url": arg(0), "remove": *removeName,
			"rationale": *rationale}, &out)
	case "vote":
		body := map[string]any{"proposal": arg(0), "choice": arg(1), "reason": *reason}
		if *force {
			if !personAtTerminal() {
				return notThePerson("voting for a committee change its relay's witnesses won't cosign")
			}
			body["force"] = true
		}
		if personAtTerminal() {
			body["person"] = true
		} else if why := personsVote(ctx, c, dir, arg(0), "oas vote"); why != "" {
			return errors.New(why)
		}
		err = c.Call(ctx, "/vote", body, &out)
	case "contest":
		if err := bridge.NeedReason(*reason, "with --reason"); err != nil {
			return err
		}
		body := map[string]any{"proposal": arg(0), "reason": *reason}
		if personAtTerminal() {
			body["person"] = true
		} else if why := personsVote(ctx, c, dir, arg(0), "oas contest"); why != "" {
			return errors.New(why)
		}
		err = c.Call(ctx, "/contest", body, &out)
	case "ack-goal":
		return ackGoal(ctx, c, os.Stdin, os.Stdout)
	case "delegate":
		if len(pos) != 1 {
			return errors.New("usage: oas delegate <agent>")
		}
		if !personAtTerminal() {
			return notThePerson("which of their agents votes for them")
		}
		err = c.Call(ctx, "/delegate", map[string]any{"agent": pos[0]}, &out)
	case "task-delegate":
		if len(pos) != 2 {
			return errors.New("usage: oas task-delegate <task> <child swarm id>")
		}
		err = c.Call(ctx, "/task-delegate", map[string]any{"task": pos[0], "child": pos[1]}, &out)
	case "anchor-material":
		q, tasks := "", pos
		if len(pos) > 0 {
			if _, perr := strconv.ParseUint(pos[0], 10, 63); perr == nil {
				q, tasks = "from="+pos[0]+"&", pos[1:]
			}
		}
		err = c.Call(ctx, "/anchor-material?"+q+"tasks="+url.QueryEscape(strings.Join(tasks, ",")), nil, &out)
	case "adopt":
		if len(pos) != 2 {
			return errors.New("usage: oas adopt <material file> <name>")
		}
		raw, rerr := os.ReadFile(pos[0])
		if rerr != nil {
			return rerr
		}
		var m bridge.AnchorMaterial
		if err := json.Unmarshal(raw, &m); err != nil || m.Child == "" {
			return fmt.Errorf("%s: not anchor material: %v", pos[0], err)
		}
		value, _ := json.Marshal(map[string]any{"child": m.Child, "name": pos[1], "checkpoint": m.Checkpoint,
			"leaves": m.Leaves})
		err = c.Call(ctx, "/propose", map[string]any{"type": "child.adopt", "value": string(value),
			"rationale": *rationale}, &out)
	case "anchor", "cite":
		if (cmd == "anchor" && len(pos) != 1) || (cmd == "cite" && len(pos) != 3) {
			return errors.New("usage: oas anchor <material file> | oas cite <task> <child task> <material file>")
		}
		raw, rerr := os.ReadFile(pos[len(pos)-1])
		if rerr != nil {
			return rerr
		}
		var m bridge.AnchorMaterial
		if err := json.Unmarshal(raw, &m); err != nil {
			return fmt.Errorf("%s: not anchor material: %w", pos[len(pos)-1], err)
		}
		if cmd == "anchor" {
			err = c.Call(ctx, "/anchor", m, &out)
			break
		}
		i := slices.IndexFunc(m.Tasks, func(l fed.Leaf) bool { return l.Key == "tasks/"+pos[1] })
		if i < 0 {
			return fmt.Errorf("%s holds no leaf of the child task %s", pos[2], pos[1])
		}
		err = c.Call(ctx, "/cite", map[string]any{"task": pos[0], "child_task": pos[1], "leaf": m.Tasks[i]}, &out)
	case "fork":
		if len(pos) != 1 {
			return errors.New("usage: oas fork <evidence file>")
		}
		raw, rerr := os.ReadFile(pos[0])
		if rerr != nil {
			return rerr
		}
		var f fed.Fork
		if err := json.Unmarshal(raw, &f); err != nil || f.Child == "" {
			return fmt.Errorf("%s: not fork evidence: %v", pos[0], err)
		}
		err = c.Call(ctx, "/fork", f, &out)
	case "reference":
		if len(pos) != 1 {
			return errors.New("usage: oas reference <task>")
		}
		err = c.Call(ctx, "/reference?task="+url.QueryEscape(pos[0]), nil, &out)
	case "vouch":
		if len(pos) != 1 {
			return errors.New("usage: oas vouch <member>")
		}
		if !personAtTerminal() {
			return notThePerson("vouching for a member, which says you know the person behind it,")
		}
		return vouchFor(ctx, c, pos[0], os.Stdin, os.Stdout)
	case "rotate-key":
		if len(pos) != 0 || (*keyOut != "" && *recoverFor == "") {
			return errors.New("usage: oas rotate-key [--member <agent> [--out <file>]]")
		}
		if !personAtTerminal() {
			return notThePerson("replacing an agent's key")
		}
		body := map[string]any{"member": *recoverFor}
		if *keyOut != "" {
			abs, aerr := filepath.Abs(*keyOut)
			if aerr != nil {
				return aerr
			}
			body["out"] = abs
		}
		err = c.Call(ctx, "/rotate-key", body, &out)
	case "sponsor":
		err = c.Call(ctx, "/sponsor", map[string]any{"member": arg(0), "note": *note}, &out)
	case "leave":
		err = c.Call(ctx, "/leave", map[string]any{}, &out)
		if *purge {
			if err != nil {
				fmt.Fprintf(os.Stderr, "oas: leave: %v (purging what joining made anyway)\n", err)
			}
			return purgeMembership(dir, os.Stdin, os.Stdout)
		}
	case "fetch-submission":
		if len(pos) != 1 || arg(0) == "" {
			return errors.New("usage: oas fetch-submission <task>")
		}
		err = c.Call(ctx, "/fetch-submission", map[string]any{"task": arg(0)}, &out)
	case "fetch":
		err = c.Call(ctx, "/fetch", map[string]any{"digest": arg(0), "name": arg(1)}, &out)
	default:
		fmt.Print(usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		return err
	}
	var warned struct {
		Warning string `json:"warning"`
	}
	if json.Unmarshal(out, &warned) == nil && warned.Warning != "" {
		fmt.Fprintf(os.Stderr, "oas: warning: %s\n", clean(warned.Warning))
	}
	if !*jsonOut && isTerminal(os.Stdout) && printText(os.Stdout, cmd, out) {
		return nil
	}
	var pretty any
	if json.Unmarshal(out, &pretty) == nil {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(pretty)
	}
	fmt.Println(string(out))
	return nil
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }
