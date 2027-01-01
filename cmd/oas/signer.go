package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
)

func runSigner(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: oas signer install|give|agents|rotate|waiting|approve|uninstall|run")
	}
	sub, args := args[0], args[1:]
	fs := newFlagSet("signer "+sub, flag.ExitOnError)
	socket := fs.String("socket", signer.Socket, "the signing program's socket")
	dir := fs.String("dir", "", "run: the folder the keys are in (default "+signer.KeysDir+"); give: the membership folder")
	sw := fs.String("swarm", "", "give: swarm name; rotate: the swarm's id or how it starts")
	ag := fs.String("agent", "", "give: agent id")
	uid := fs.Int("user", -1, "rotate: the number of the user whose agent it is")
	var pos []string
	for rest := args; len(rest) > 0; {
		fs.Parse(rest)
		if rest = fs.Args(); len(rest) > 0 {
			pos, rest = append(pos, rest[0]), rest[1:]
		}
	}
	ctx, c := context.Background(), signer.Dial(*socket)
	switch sub {
	case "install":
		return installSigner(os.Stdout)
	case "uninstall":
		return uninstallSigner(os.Stdout)
	case "run":
		if *dir == "" {
			*dir = signer.KeysDir
		}
		if err := os.MkdirAll(*dir, 0o700); err != nil {
			return err
		}
		l, err := signer.Listen(*socket)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return signer.New(*dir).Serve(ctx, l)
	case "give":
		if *dir == "" {
			var err error
			if *dir, err = pickMembership(*sw, *ag); err != nil {
				return err
			}
		}
		return giveKey(ctx, os.Stdout, *dir, *socket)
	case "agents":
		hs, err := c.Agents(ctx)
		if err != nil {
			return ownerFailed(err)
		}
		for _, h := range hs {
			fmt.Printf("%s of %s in %s: %s\n", h.Agent, userName(h.UID), h.Swarm, plural(len(h.Keys.Keys), "key"))
		}
		return nil
	case "rotate":
		if len(pos) != 1 {
			return errors.New("usage: " + signer.OwnerCommand + " rotate <agent> [--swarm <id>] [--user <number>]")
		}
		return rotateHeld(ctx, c, os.Stdout, pos[0], *sw, *uid)
	case "waiting":
		ws, err := c.Waiting(ctx)
		if err != nil {
			return ownerFailed(err)
		}
		for _, w := range ws {
			state := ""
			if w.OK {
				state = " (approved)"
			}
			fmt.Printf("%s  %s by %s of %s%s\n", w.ID[:12], w.Kind, w.Agent, userName(w.UID), state)
		}
		return nil
	case "approve":
		if len(pos) != 1 {
			return errors.New("usage: " + signer.OwnerCommand + " approve <id>")
		}
		return approveEntry(ctx, c, os.Stdin, os.Stdout, pos[0])
	}
	return fmt.Errorf("unknown signer command %q", sub)
}

// giveKey hands the membership's key to the program and says what the owner does next.
func giveKey(ctx context.Context, out io.Writer, dir, socket string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if socket, err = filepath.Abs(socket); err != nil {
		return err
	}
	cfg, err := bridge.ReadConfig(dir)
	if err != nil {
		return err
	}
	if err := bridge.GiveKey(ctx, dir, socket); err != nil {
		return err
	}
	fmt.Fprintf(out, "The signing program holds %s's key, and %s no longer does. Start the bridge again with oas start.\n"+
		"Any program of yours could have read that key until now, so replace it with one only the signing program has "+
		"held:\n  %s rotate %s\n", cfg.Agent, tilde(dir), signer.OwnerCommand, cfg.Agent)
	return nil
}

// rotateHeld has the program make a new key for the one agent held that the arguments name.
func rotateHeld(ctx context.Context, c *signer.Client, out io.Writer, agent, swarm string, uid int) error {
	hs, err := c.Agents(ctx)
	if err != nil {
		return ownerFailed(err)
	}
	var match []signer.Held
	for _, h := range hs {
		if h.Agent == agent && strings.HasPrefix(h.Swarm, swarm) && (uid < 0 || uid == h.UID) {
			match = append(match, h)
		}
	}
	switch {
	case len(match) == 0:
		return fmt.Errorf("the signing program holds no key of such an agent: %s agents lists those it has",
			signer.OwnerCommand)
	case len(match) > 1:
		var which []string
		for _, h := range match {
			which = append(which, fmt.Sprintf("--swarm %s --user %d", h.Swarm, h.UID))
		}
		return fmt.Errorf("several agents here are called %s; name one with:\n  %s", agent, strings.Join(which, "\n  "))
	}
	did, err := c.Rotate(ctx, match[0].Identity, match[0].UID)
	if err != nil {
		return ownerFailed(err)
	}
	fmt.Fprintf(out, "Made %s a new key, %s. Its bridge rotates to it within a minute or so while it runs, where the "+
		"swarm's rules are 4 or later; oas status shows key_rotation until then.\n", agent, did)
	return nil
}

// approveEntry shows the owner the whole of an entry that waits, and approves it if they say so.
func approveEntry(ctx context.Context, c *signer.Client, in io.Reader, out io.Writer, id string) error {
	ws, err := c.Waiting(ctx)
	if err != nil {
		return ownerFailed(err)
	}
	var w *signer.Waiting
	for i := range ws {
		if len(id) >= 8 && strings.HasPrefix(ws[i].ID, id) {
			if w != nil {
				return fmt.Errorf("two entries that wait start with %s: give more of the id", id)
			}
			w = &ws[i]
		}
	}
	if w == nil {
		return fmt.Errorf("nothing that waits has the id %s. One waits for an hour after the agent asked: have it ask "+
			"again", ascii(id))
	}
	if w.OK {
		fmt.Fprintf(out, "That is approved already, until %s.\n", w.Until.Local().Format(time.Kitchen))
		return nil
	}
	fmt.Fprint(out, entryCard(*w))
	fmt.Fprint(out, "\nHave it signed? [y/N] ")
	line, _ := readLineFrom(in)
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		fmt.Fprintln(out, "Not approved: nothing was signed.")
		return nil
	}
	if err := c.Approve(ctx, w.ID); err != nil {
		return ownerFailed(err)
	}
	fmt.Fprintln(out, "Approved, once, for the next 10 minutes. Now do again what asked for it.")
	return nil
}

// entryCard is everything in an entry the owner decides on. The agent wrote it, so it is shown in plain ASCII, each
// line of the agent's own behind a bar: nothing in it can pass for the program's words.
func entryCard(w signer.Waiting) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s of %s asks to sign %s\n", w.Agent, userName(w.UID), w.Kind)
	fmt.Fprintf(&b, "What it does: %s\n", w.Does)
	fmt.Fprintf(&b, "Swarm: %s\n", w.Swarm)
	if w.Context != w.Swarm {
		fmt.Fprintf(&b, "Thread: %s\n", ascii(w.Context))
	}
	if len(w.To) > 0 {
		to, _ := json.Marshal(w.To)
		fmt.Fprintf(&b, "To: %s\n", ascii(string(to)))
	}
	var action bytes.Buffer
	if json.Indent(&action, w.Action, "", "  ") != nil {
		action.Reset()
		action.Write(w.Action)
	}
	quoted := func(title, s string) {
		fmt.Fprintf(&b, "%s:\n", title)
		for _, line := range strings.Split(s, "\n") {
			fmt.Fprintf(&b, "  | %s\n", ascii(line))
		}
	}
	quoted("The entry", action.String())
	if w.Text != "" {
		quoted("Its text", w.Text)
	}
	return b.String()
}

// ascii is s with everything but printable ASCII written as an escape, so what is shown is what is there.
func ascii(s string) string {
	q := strconv.QuoteToASCII(s)
	return strings.ReplaceAll(q[1:len(q)-1], `\"`, `"`)
}

func userName(uid int) string {
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		return ascii(u.Username)
	}
	return fmt.Sprintf("user %d", uid)
}

// ownerFailed is the error of a command the owner runs: one the program refuses says why itself.
func ownerFailed(err error) error {
	var refused *signer.Refused
	if errors.As(err, &refused) {
		return err
	}
	return fmt.Errorf("the signing program doesn't answer: %w. Is it installed (sudo oas signer install)?", err)
}
