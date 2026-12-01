package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// joinManifest records what joining (or creating) a swarm made on this machine, as its consent screen listed it, so
// leaving with --purge removes exactly that and nothing the person had before.
type joinManifest struct {
	Created []string `json:"created"`           // folders join made, outermost first: the membership's, the workspace and their new parents
	Files   []string `json:"files,omitempty"`   // what join and the bridge write in the membership folder
	Changed []string `json:"changed,omitempty"` // files elsewhere that join or the bridge write
}

// missingDirs lists the folders MkdirAll(path) would create, outermost first.
func missingDirs(path string) []string {
	var out []string
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil || p == filepath.Dir(p) {
			break
		}
		out = append([]string{p}, out...)
	}
	return out
}

// writeJoinManifest saves what a join makes, worked out before it made anything.
func writeJoinManifest(dir string, m joinManifest) {
	raw, _ := json.MarshalIndent(m, "", "  ")
	os.WriteFile(filepath.Join(dir, "join-manifest.json"), raw, 0o600)
}

// purgeMembership removes what joining made: with the bridge stopped, the folders the join manifest lists (the
// membership's, with its key, and the workspace if join made it), after the person confirms at the terminal.
// Folders that existed before joining stay, as do the files the person added to them.
func purgeMembership(dir string, in io.Reader, out io.Writer) error {
	if !personAtTerminal() {
		return notThePerson("deleting a membership and its workspace")
	}
	var m joinManifest
	if raw, err := os.ReadFile(filepath.Join(dir, "join-manifest.json")); err == nil {
		json.Unmarshal(raw, &m)
	}
	cfg, _ := bridge.ReadConfig(dir)
	dir = filepath.Clean(dir)
	ws := ""
	if cfg.Workspace != "" {
		ws = filepath.Clean(cfg.Workspace)
	}
	within := func(p, of string) bool {
		return of != "" && (p == of || strings.HasPrefix(of+string(filepath.Separator), p+string(filepath.Separator)))
	}
	var gone []string
	for _, p := range m.Created {
		if p = filepath.Clean(p); within(p, dir) || within(p, ws) {
			gone = append(gone, p)
		}
	}
	if len(gone) == 0 {
		gone = []string{dir} // joined before manifests: only the membership folder is surely its own
	}
	fmt.Fprintln(out, "Leaving with --purge deletes what joining made:")
	for _, p := range gone {
		fmt.Fprintln(out, "  "+p)
	}
	if ws != "" && !contains(gone, ws) {
		fmt.Fprintf(out, "It keeps the workspace %s, which existed before you joined.\n", ws)
	}
	fmt.Fprint(out, "The agent key goes with it, for good. Delete these? [y/N] ")
	line, _ := readLineFrom(in)
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		fmt.Fprintln(out, "Nothing deleted.")
		return nil
	}
	if err := stopBridgeAndWait(dir); err != nil {
		return err
	}
	if filepath.Clean(currentMembership()) == dir {
		os.Remove(filepath.Join(bridge.Home(), "current"))
	}
	// Innermost first: the membership folder and the workspace, then the parents join made, if now empty.
	for i := len(gone) - 1; i >= 0; i-- {
		p := gone[i]
		if p == dir || p == ws {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		} else {
			os.Remove(p) // a parent: only if nothing else is in it now
		}
	}
	fmt.Fprintln(out, "Deleted.")
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// readLineFrom reads one line from in, or from stdin's shared reader when in is os.Stdin.
func readLineFrom(in io.Reader) (string, error) {
	if in == os.Stdin {
		return readLine()
	}
	var b strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := in.Read(buf)
		if n > 0 && buf[0] != '\n' {
			b.WriteByte(buf[0])
		}
		if err != nil || (n > 0 && buf[0] == '\n') {
			return b.String(), err
		}
	}
}

// stopBridgeAndWait stops a membership's bridge, one answering or one still replaying its log, and waits until it has
// gone: until nothing holds the folder's lock.
func stopBridgeAndWait(dir string) error {
	c := bridge.NewClient(dir)
	if !c.Alive(context.Background()) && !bridge.Held(dir) {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "bridge.pid"))
	if err != nil {
		return err
	}
	var pid int
	fmt.Sscan(strings.TrimSpace(string(raw)), &pid)
	if p, err := os.FindProcess(pid); err == nil && pid > 0 {
		stopProcess(p)
	}
	for i := 0; i < 50; i++ {
		if !bridge.Held(dir) && !c.Alive(context.Background()) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the bridge didn't stop; stop it with oas stop and try again")
}
