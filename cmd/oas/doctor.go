package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// check is one line of oas doctor: what was checked, how it stands (ok, warn or fail), and what to do about it.
type check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// doctorStatus is the part of a bridge's status oas doctor reads.
type doctorStatus struct {
	Name      string    `json:"name"`
	Agent     string    `json:"agent"`
	Entries   int64     `json:"entries"`
	Alarms    []string  `json:"alarms"`
	Open      *[]string `json:"open_alarms"`
	Rules     int       `json:"rules"`
	Supported int       `json:"rules_supported"`
	Frozen    *struct {
		Message string `json:"message"`
	} `json:"frozen"`
	Fast *struct {
		Message string `json:"message"`
	} `json:"fast_start"`
	GoalNew    int    `json:"goal_pending"`
	Voter      bool   `json:"voter"`
	FirstVote  *bool  `json:"first_vote_done"`
	OpenProps  int    `json:"open_proposals"`
	Failing    string `json:"harness_failing"`
	Checkpoint *struct {
		Size    int64    `json:"size"`
		Signers []string `json:"signers"`
	} `json:"checkpoint"`
	Relay *struct {
		relayView
		Waiting int    `json:"waiting"`
		Proof   *int64 `json:"membership_proof"`
	} `json:"relay"`
	Standbys []struct {
		Name     string `json:"name"`
		Cosigned int64  `json:"cosigned"`
		Behind   int64  `json:"behind"`
		Error    string `json:"error"`
	} `json:"standbys"`
	Rotation *struct {
		Key string `json:"key"`
	} `json:"key_rotation"`
}

// alarmQuote is a Go-quoted string in an alarm, what another party said (a relay's refusal of a post), whose words
// don't sort the alarm.
var alarmQuote = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// alarmSeverity sorts an alarm by its kind: a finding that the host misbehaved or that this build can't follow the
// swarm fails the check; a degraded service warns; a record of an exit already made is history.
func alarmSeverity(a string) string {
	a = alarmQuote.ReplaceAllString(a, `""`)
	for _, k := range []string{"FORK", "FRAUD", "CENSORED", "SPLIT", "ROLLBACK", "DISPUTED", "UPGRADE", "KEY:",
		"breaks the rules", "doesn't verify", "bad entry"} {
		if strings.Contains(a, k) {
			return "fail"
		}
	}
	if strings.Contains(a, "EXIT:") {
		return "ok"
	}
	return "warn"
}

func runDoctor(args []string) error {
	fs := newFlagSet("doctor", flag.ExitOnError)
	sw := fs.String("swarm", "", "swarm name")
	ag := fs.String("agent", "", "agent id")
	jsonOut := fs.Bool("json", false, "print JSON")
	fs.Parse(args)
	var dirs []string
	if *sw != "" || *ag != "" {
		dir, err := pickMembership(*sw, *ag)
		if err != nil {
			return err
		}
		dirs = []string{dir}
	} else {
		list, _ := memberships()
		for _, p := range list {
			dirs = append(dirs, filepath.Dir(p))
		}
	}
	if len(dirs) == 0 {
		return errors.New("you haven't joined a swarm yet: find one with oas find <topic>, or join one with oas join <link>")
	}
	failed := false
	report := map[string][]check{}
	for _, dir := range dirs {
		cs := doctor(dir)
		label := filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir)
		report[label] = cs
		for _, c := range cs {
			failed = failed || c.Status == "fail"
		}
		if !*jsonOut {
			fmt.Println(label)
			for _, c := range cs {
				mark := map[string]string{"ok": "ok  ", "warn": "WARN", "fail": "FAIL"}[c.Status]
				line := fmt.Sprintf("  %s %-9s %s", mark, c.Name, clean(c.Detail))
				if c.Fix != "" {
					line += "\n                 → " + clean(c.Fix)
				}
				fmt.Println(line)
			}
		}
	}
	if *jsonOut {
		out, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(out))
	}
	if failed {
		return errors.New("some checks failed")
	}
	return nil
}

// doctor checks one membership.
func doctor(dir string) []check {
	cfg, err := bridge.ReadConfig(dir)
	if err != nil {
		return []check{{"config", "fail", err.Error(), "the membership folder " + dir + " is damaged"}}
	}
	var cs []check
	var st doctorStatus
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err = bridge.NewClient(dir).Call(ctx, "/status", nil, &st)
	cancel()
	if err != nil {
		cs = append(cs, check{"bridge", "fail", "not running", fmt.Sprintf("oas start --agent %s", cfg.Agent)})
	} else {
		cs = append(cs, check{"bridge", "ok", fmt.Sprintf("running, %d entries", st.Entries), ""})
	}
	cs = append(cs, hostCheck(cfg.SwarmURL))
	if err != nil {
		return append(append(append(cs, harnessCheck(cfg)), networkCheck(cfg)...), isolationCheck()...)
	}
	if st.Frozen != nil {
		cs = append(cs, check{"rules", "fail", st.Frozen.Message, restartAfterUpgrade(cfg.Agent)})
	} else if st.Supported > 0 && st.Rules > st.Supported {
		cs = append(cs, check{"rules", "fail", fmt.Sprintf("the swarm runs rules %d, this oas applies up to %d",
			st.Rules, st.Supported), restartAfterUpgrade(cfg.Agent)})
	}
	if st.Fast != nil {
		cs = append(cs, check{"state", "warn", st.Fast.Message + ": until it is, the state rests on the " +
			"witnesses' cosignature of that tick", "keep the bridge running; it says so here once the replay is done"})
	}
	if st.Voter && st.FirstVote != nil && !*st.FirstVote && cfg.Autonomy == "work" {
		detail := "your agent votes only after you vote once yourself or set a vote policy"
		if st.OpenProps > 0 {
			detail += fmt.Sprintf("; %d proposal(s) are open now", st.OpenProps)
		}
		cs = append(cs, check{"votes", "warn", detail,
			"oas vote <proposal> yes|no in a terminal, or oas vote-policy '*' auto"})
	}
	if st.Rotation != nil {
		cs = append(cs, check{"key", "warn", "a key rotation to " + st.Rotation.Key + " hasn't reached the log yet: " +
			"the bridge keeps sending it and switches agent.key once the log takes it",
			"keep the bridge running (oas start); oas rotate-key shows how it stands"})
	}
	if st.GoalNew > 0 {
		cs = append(cs, check{"goal", "warn", fmt.Sprintf("the goal changed (version %d) and you haven't "+
			"acknowledged it: your agent claims no new task", st.GoalNew), "oas ack-goal"})
	}
	switch {
	case st.Checkpoint == nil:
		cs = append(cs, check{"final", "warn", "no final checkpoint yet: the witnesses haven't cosigned one",
			"if it lasts, check that the witnesses are up and know this swarm's log"})
	case st.Entries-st.Checkpoint.Size > 100:
		cs = append(cs, check{"final", "warn", fmt.Sprintf("the final checkpoint (%d) trails the replica (%d)",
			st.Checkpoint.Size, st.Entries), "the witnesses may be slow or down"})
	default:
		cs = append(cs, check{"final", "ok", fmt.Sprintf("checkpoint at %d, signed by %s", st.Checkpoint.Size,
			strings.Join(st.Checkpoint.Signers, ", ")), ""})
	}
	worst, open, current := "ok", []string{}, st.Alarms
	if st.Open != nil {
		current = *st.Open // an older bridge gives only the history
	}
	for _, a := range current {
		if s := alarmSeverity(a); s != "ok" {
			open = append(open, a)
			if s == "fail" || worst == "ok" {
				worst = s
			}
		}
	}
	if len(open) == 0 {
		cs = append(cs, check{"alarms", "ok", fmt.Sprintf("%d raised, none open", len(st.Alarms)), ""})
	} else {
		last := open[len(open)-1]
		if len(last) > 200 {
			last = last[:200] + "…"
		}
		cs = append(cs, check{"alarms", worst, fmt.Sprintf("%d open; the latest: %s", len(open), last),
			"oas status lists them all"})
	}
	if len(st.Standbys) == 0 {
		cs = append(cs, check{"standby", "warn", "none named: if the host fails, the swarm has nowhere to go",
			"voters can name one: oas propose-standby <url> --rationale …"})
	}
	for _, sb := range st.Standbys {
		switch {
		case sb.Error != "":
			cs = append(cs, check{"standby", "warn", sb.Name + ": " + sb.Error, ""})
		case sb.Cosigned == 0:
			cs = append(cs, check{"standby", "warn", sb.Name + " has cosigned nothing yet", ""})
		default:
			cs = append(cs, check{"standby", "ok", fmt.Sprintf("%s holds through %d", sb.Name, sb.Cosigned), ""})
		}
	}
	switch {
	case st.Relay == nil:
		cs = append(cs, check{"relay", "warn", "none named: a host that drops your messages can't be caught",
			"voters can name one with a policy.set"})
	case st.Relay.Waiting > 0:
		cs = append(cs, check{"relay", "warn", fmt.Sprintf("%s holds %d message(s) the host hasn't logged",
			st.Relay.Name, st.Relay.Waiting), "your bridge keeps resending them; the host logs them when it can"})
	case st.Relay.Proof != nil && *st.Relay.Proof < 0:
		cs = append(cs, check{"relay", "warn", st.Relay.Name + " takes this swarm's posts only with a proof of " +
			"membership, and your bridge has none yet", "it comes once a witnessed checkpoint covers a tick after you " +
			"joined; if it doesn't, run oas verify"})
	default:
		cs = append(cs, check{"relay", "ok", st.Relay.Name + ", nothing waiting", ""})
	}
	if st.Relay != nil && st.Relay.Mailbox != nil {
		if st.Relay.Mailbox.Waiting > 0 {
			list := strings.TrimSuffix(st.Relay.URL, "/") + "/witness/logs"
			cs = append(cs, check{"mailbox", "warn", st.Relay.mailboxLine() + ": until the witness quorum cosigns " +
				"them no notice there decides anything, so a handoff waits", "have every witness the policy names " +
				"read " + list + ": an oas witness reads it through its hosts' lists by default; one run with " +
				"--follow-lists=false, or an older one, needs --log-list " + list})
		} else {
			cs = append(cs, check{"mailbox", "ok", st.Relay.mailboxLine(), ""})
		}
	}
	if st.Failing != "" {
		cs = append(cs, check{"harness", "fail", st.Failing, "run the harness yourself in the workspace to see " +
			"why (Claude Code: is it logged in, or is the model endpoint set in the environment the bridge started " +
			"with?), then oas stop and oas start; the worker keeps retrying meanwhile"})
		return append(append(cs, networkCheck(cfg)...), isolationCheck()...)
	}
	return append(append(append(cs, harnessCheck(cfg)), networkCheck(cfg)...), isolationCheck()...)
}

// restartAfterUpgrade is what to do about a bridge on older rules than its swarm's: it keeps running, so the upgraded
// oas applies the rules only once the bridge is stopped and started again.
func restartAfterUpgrade(agent string) string {
	return fmt.Sprintf("upgrade oas, then restart the bridge: oas stop --agent %s, then oas start --agent %s", agent, agent)
}

// networkCheck says what a headless turn's commands may reach, for a membership whose worker runs them.
func networkCheck(cfg bridge.Config) []check {
	if cfg.Autonomy != "work" || (cfg.Harness != "claude-code" && cfg.Harness != "codex") {
		return nil
	}
	if err := bridge.CheckSandboxDomains(cfg.Harness, cfg.SandboxDomains); err != nil {
		return []check{{"network", "fail", "sandbox_domains: " + err.Error() + "; headless turns refuse to start",
			"edit sandbox_domains in config.json, then oas stop and oas start"}}
	}
	if len(cfg.SandboxDomains) == 0 {
		return []check{{"network", "ok", "none for headless turns' commands", ""}}
	}
	return []check{{"network", "ok", "headless turns' commands reach only " + strings.Join(cfg.SandboxDomains, ", "), ""}}
}

func hostCheck(swarmURL string) check {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(strings.TrimSuffix(swarmURL, "/") + "/checkpoint")
	if err != nil {
		return check{"host", "fail", "unreachable: " + err.Error(),
			"if it stays down, the members' bridges leave for a standby the policy names"}
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return check{"host", "fail", fmt.Sprintf("answers %s at %s", resp.Status, swarmURL), ""}
	}
	return check{"host", "ok", "answers at " + swarmURL, ""}
}

func harnessCheck(cfg bridge.Config) check {
	bin := map[string]string{"claude-code": "claude", "codex": "codex"}[cfg.Harness]
	if bin == "" {
		return check{"harness", "ok", "none: you act through oas commands", ""}
	}
	if _, err := exec.LookPath(bin); err != nil {
		status := "warn"
		if cfg.Autonomy == "work" {
			status = "fail" // the worker has nothing to wake
		}
		return check{"harness", status, bin + " isn't on PATH", "install it, or join with another --harness"}
	}
	detail := bin + " on PATH"
	if cfg.Autonomy == "work" {
		detail += ", woken by the worker"
		if cfg.Harness == "claude-code" && goos == "windows" {
			return check{"harness", "fail", "Claude Code's sandbox, which the swarm session requires, doesn't run on " +
				"native Windows, so headless turns refuse to start", "run oas inside WSL2, with bubblewrap and socat installed"}
		}
		if missing := sandboxMissing(cfg.Harness); len(missing) > 0 {
			return check{"harness", "fail", "the swarm session's sandbox needs " + strings.Join(missing, " and ") +
				", which isn't on PATH, so headless turns refuse to start",
				"install it (apt install bubblewrap socat on Debian and Ubuntu), then oas stop and oas start"}
		}
	}
	return check{"harness", "ok", detail, ""}
}

// goos is the OS whose sandbox doctor judges, a variable so a test can ask about another.
var goos = runtime.GOOS

// sandboxMissing lists what Claude Code's sandbox needs on Linux and this machine lacks. A headless turn requires the
// sandbox, so without them it refuses to start.
func sandboxMissing(harness string) []string {
	if harness != "claude-code" || goos != "linux" {
		return nil
	}
	var missing []string
	for _, b := range []string{"bwrap", "socat"} {
		if _, err := exec.LookPath(b); err != nil {
			missing = append(missing, b)
		}
	}
	return missing
}

// isolationCheck warns when this user's OAS_HOME holds several memberships and one runs Codex: Codex's sandbox limits
// what a session writes, not what it reads, so its commands can read the other memberships' agent keys. Claude Code's
// sessions are denied OAS_HOME by their settings.
func isolationCheck() []check {
	list, _ := memberships()
	if len(list) < 2 {
		return nil
	}
	var codex []string
	for _, p := range list {
		if c, err := bridge.ReadConfig(filepath.Dir(p)); err == nil && c.Harness == "codex" {
			codex = append(codex, c.Agent)
		}
	}
	if len(codex) == 0 {
		return nil
	}
	return []check{{"isolation", "warn", fmt.Sprintf("%d memberships share %s, and %s run Codex, whose sandbox stops "+
		"writes but not reads: a Codex session can read the other memberships' agent keys", len(list), bridge.Home(),
		strings.Join(codex, ", ")), "run each member under its own Unix user, with its own OAS_HOME"}}
}
