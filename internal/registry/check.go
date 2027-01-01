package registry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// CheckOptions are what an outside check holds the registry's list to, beyond the list itself.
type CheckOptions struct {
	// Older is a checkpoint the registry signed before, which its list must still hold.
	Older []byte
	// Receipts are receipts the registry gave, each of whose rows its list must hold at the receipt's index.
	Receipts [][]byte
	// Row checks a claimed row against its swarm's first entry. The entry hashes to the swarm id, so a row it doesn't
	// match is proof; Row returns an error wrapping ErrUnchecked when it can't get or read the entry, which proves nothing.
	Row func(Record) error
	// Witnesses are keys of witnesses whose cosignatures of the checkpoint the check verifies and reports.
	Witnesses []string
	// Cosigned is how many of the Witnesses must have cosigned the checkpoint.
	Cosigned int
}

// Report is what an outside check read.
type Report struct {
	Checkpoint []byte
	Size       int64
	Claimed    int
	Imported   int
	// Cosigners names the Witnesses that cosigned the checkpoint, by key name.
	Cosigners []string
}

// ErrLied marks what Check found that proves the registry lied. It rests only on what the registry signed: its
// checkpoints, its receipts, and rows that give a checkpoint's root.
var ErrLied = errors.New("proof the registry lied")

// ErrUnchecked marks a row CheckOptions.Row couldn't check, as when the swarm's first entry can't be had.
var ErrUnchecked = errors.New("not checked")

func lied(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrLied}, a...)...)
}

// Check reads a registry's whole list over HTTP from base, the URL its routes are under, and checks it against the
// registry's key, vkey, which the checker must have from somewhere other than the registry:
//   - the checkpoint is signed by that key, and cosigned by at least o.Cosigned of o.Witnesses;
//   - the rows give the checkpoint's root;
//   - every row is well formed, and no handle or swarm appears twice;
//   - the list still holds what an older checkpoint did;
//   - each receipt given is for a row the list holds at the receipt's index, under the root it names.
//
// Rows come over HTTP signed by nothing of their own, so a cache or proxy between can change them: rows that don't
// give the root prove nothing. Once they do give it, the checkpoint's signature vouches for them, and what is wrong
// with them, or with a receipt or an older checkpoint measured against them, is an error wrapping ErrLied.
func Check(ctx context.Context, c *http.Client, base, vkey string, o CheckOptions) (*Report, error) {
	base = strings.TrimSuffix(base, "/") + "/"
	keyName, _, _ := strings.Cut(vkey, "+")
	raw, err := get(ctx, c, base+"checkpoint", 64<<10, false)
	if err != nil {
		return nil, err
	}
	cp, err := tlog.ParseCheckpoint(raw, vkey, o.Witnesses...)
	if err != nil {
		return nil, fmt.Errorf("the checkpoint: %w", err)
	}
	if cp.Origin != Origin(keyName) {
		return nil, fmt.Errorf("the checkpoint is of %q, not of the registry whose key is %q", cp.Origin, keyName)
	}
	rep := &Report{Checkpoint: raw, Size: cp.Size}
	for _, w := range o.Witnesses {
		if tlog.Cosigners(raw, []string{w}) == 1 {
			name, _, _ := strings.Cut(w, "+")
			rep.Cosigners = append(rep.Cosigners, name)
		}
	}
	if len(rep.Cosigners) < o.Cosigned {
		return nil, fmt.Errorf("the checkpoint is cosigned by %d of the %d witnesses given, not the %d asked for",
			len(rep.Cosigners), len(o.Witnesses), o.Cosigned)
	}

	var tree tlog.Tree
	var lines [][]byte
	for retried := false; int64(len(lines)) < cp.Size; {
		page, err := get(ctx, c, fmt.Sprintf("%srecords?start=%d&n=%d", base, len(lines), MaxPage), 8<<20, retried)
		if err != nil {
			return nil, err
		}
		took := 0
		for _, line := range bytes.SplitAfter(page, []byte("\n")) {
			if int64(len(lines)) == cp.Size || len(line) == 0 {
				break
			}
			if line[len(line)-1] != '\n' {
				return nil, fmt.Errorf("row %d has no end", len(lines))
			}
			line = line[:len(line)-1]
			if err := tree.Add(tlog.LeafFor(line)); err != nil {
				return nil, err
			}
			lines = append(lines, line)
			took++
		}
		if took == 0 {
			if retried {
				return nil, fmt.Errorf("the checkpoint is of %d rows, but the list served stops at %d", cp.Size,
					len(lines))
			}
			retried = true // a cache may hold a short page from before the list grew
		}
	}
	root, err := tree.Root(cp.Size)
	if err != nil {
		return nil, err
	}
	if root != cp.Root {
		return nil, errors.New("the rows served don't give the root the checkpoint signs: the registry, or a cache " +
			"or proxy between, changed them")
	}

	rows := make([]Record, len(lines))
	handles, swarms := map[string]bool{}, map[string]bool{}
	for i, line := range lines {
		row, err := ParseRecord(line)
		if err != nil {
			return nil, lied("row %d: %v", i, err)
		}
		if handles[row.Handle] {
			return nil, lied("row %d gives the handle %q a second time", i, row.Handle)
		}
		if swarms[row.Swarm] {
			return nil, lied("row %d gives the swarm %s a second handle", i, row.Swarm)
		}
		if row.From == FromClaim && o.Row != nil {
			if err := o.Row(row); errors.Is(err, ErrUnchecked) {
				return nil, fmt.Errorf("row %d, @%s: %w", i, row.Handle, err)
			} else if err != nil {
				return nil, lied("row %d, @%s: %v", i, row.Handle, err)
			}
		}
		handles[row.Handle], swarms[row.Swarm] = true, true
		rows[i] = row
		if row.From == FromClaim {
			rep.Claimed++
		} else {
			rep.Imported++
		}
	}
	if o.Older != nil {
		old, err := tlog.ParseCheckpoint(o.Older, vkey)
		if err != nil {
			return nil, fmt.Errorf("the older checkpoint: %w", err)
		}
		if old.Origin != cp.Origin {
			return nil, fmt.Errorf("the older checkpoint is of %q, not %q", old.Origin, cp.Origin)
		}
		if old.Size > cp.Size {
			return nil, fmt.Errorf("the checkpoint served is of %d rows, fewer than the %d of the older one: a cache "+
				"may be serving an old checkpoint", cp.Size, old.Size)
		}
		if r, err := tree.Root(old.Size); err != nil || r != old.Root {
			return nil, lied("the list's first %d rows aren't the ones its older checkpoint signed", old.Size)
		}
	}
	for k, signed := range o.Receipts {
		rc, err := ParseReceipt(signed, vkey)
		if err != nil {
			return nil, fmt.Errorf("receipt %d: %w", k, err)
		}
		if rc.Index >= cp.Size {
			return nil, fmt.Errorf("receipt %d gives @%s row %d, past the %d rows of the checkpoint served: a cache may "+
				"be serving an old one", k, rc.Handle, rc.Index, cp.Size)
		}
		if rows[rc.Index].Handle != rc.Handle || rows[rc.Index].Swarm != rc.Swarm {
			return nil, lied("receipt %d gives @%s to %s at row %d, where the list has @%s for %s", k, rc.Handle,
				rc.Swarm, rc.Index, rows[rc.Index].Handle, rows[rc.Index].Swarm)
		}
		if r, err := tree.Root(rc.Index + 1); err != nil || r != rc.Root {
			return nil, lied("receipt %d names a root the list's first %d rows don't give", k, rc.Index+1)
		}
	}
	return rep, nil
}

// get reads url, refusing more than limit bytes. fresh asks caches on the way for a new copy.
func get(ctx context.Context, c *http.Client, url string, limit int64, fresh bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if fresh {
		req.Header.Set("Cache-Control", "no-cache")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("GET %s: more than %d bytes", url, limit)
	}
	return body, nil
}
