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
	// Row checks a claimed row against its swarm's first entry, where the checker can get one.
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

// Check reads a registry's whole list over HTTP from base, the URL its routes are under, and checks it against the
// registry's key, vkey, which the checker must have from somewhere other than the registry:
//   - the checkpoint is signed by that key, and cosigned by at least o.Cosigned of o.Witnesses;
//   - every row is well formed;
//   - no handle or swarm appears twice;
//   - the rows give the checkpoint's root;
//   - the list still holds what an older checkpoint did;
//   - each receipt given is for a row the list holds at the receipt's index, under the root it names.
//
// An error is a reason not to trust the list. An error that can't be a network fault is proof the registry lied, since
// everything checked is signed by its key.
func Check(ctx context.Context, c *http.Client, base, vkey string, o CheckOptions) (*Report, error) {
	base = strings.TrimSuffix(base, "/") + "/"
	keyName, _, _ := strings.Cut(vkey, "+")
	raw, err := get(ctx, c, base+"checkpoint", 64<<10)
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
	var rows []Record
	handles, swarms := map[string]bool{}, map[string]bool{}
	for int64(len(rows)) < cp.Size {
		page, err := get(ctx, c, fmt.Sprintf("%srecords?start=%d&n=%d", base, len(rows), MaxPage), 8<<20)
		if err != nil {
			return nil, err
		}
		lines := bytes.SplitAfter(page, []byte("\n"))
		took := 0
		for _, line := range lines {
			if int64(len(rows)) == cp.Size || len(line) == 0 {
				break
			}
			if line[len(line)-1] != '\n' {
				return nil, fmt.Errorf("row %d has no end", len(rows))
			}
			line = line[:len(line)-1]
			row, err := ParseRecord(line)
			if err != nil {
				return nil, fmt.Errorf("row %d: %w", len(rows), err)
			}
			if handles[row.Handle] {
				return nil, fmt.Errorf("row %d gives the handle %q a second time", len(rows), row.Handle)
			}
			if swarms[row.Swarm] {
				return nil, fmt.Errorf("row %d gives the swarm %s a second handle", len(rows), row.Swarm)
			}
			if row.From == FromClaim && o.Row != nil {
				if err := o.Row(row); err != nil {
					return nil, fmt.Errorf("row %d, @%s: %w", len(rows), row.Handle, err)
				}
			}
			handles[row.Handle], swarms[row.Swarm] = true, true
			if err := tree.Add(tlog.LeafFor(line)); err != nil {
				return nil, err
			}
			rows = append(rows, row)
			if row.From == FromClaim {
				rep.Claimed++
			} else {
				rep.Imported++
			}
			took++
		}
		if took == 0 {
			return nil, fmt.Errorf("the checkpoint is of %d rows, but the list stops at %d", cp.Size, len(rows))
		}
	}
	root, err := tree.Root(cp.Size)
	if err != nil {
		return nil, err
	}
	if root != cp.Root {
		return nil, errors.New("the list's rows don't give the root its checkpoint signs")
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
			return nil, fmt.Errorf("the list holds %d rows, fewer than the %d its older checkpoint did", cp.Size, old.Size)
		}
		if r, err := tree.Root(old.Size); err != nil || r != old.Root {
			return nil, fmt.Errorf("the list's first %d rows aren't the ones its older checkpoint signed", old.Size)
		}
	}
	for k, signed := range o.Receipts {
		rc, err := ParseReceipt(signed, vkey)
		if err != nil {
			return nil, fmt.Errorf("receipt %d: %w", k, err)
		}
		switch {
		case rc.Origin != cp.Origin:
			return nil, fmt.Errorf("receipt %d is of %q, not %q", k, rc.Origin, cp.Origin)
		case rc.Index >= cp.Size:
			return nil, fmt.Errorf("receipt %d gives @%s row %d, which the list of %d rows doesn't have", k, rc.Handle,
				rc.Index, cp.Size)
		case rows[rc.Index].Handle != rc.Handle || rows[rc.Index].Swarm != rc.Swarm:
			return nil, fmt.Errorf("receipt %d gives @%s to %s at row %d, where the list has @%s for %s", k, rc.Handle,
				rc.Swarm, rc.Index, rows[rc.Index].Handle, rows[rc.Index].Swarm)
		}
		if r, err := tree.Root(rc.Index + 1); err != nil || r != rc.Root {
			return nil, fmt.Errorf("receipt %d names a root the list's first %d rows don't give", k, rc.Index+1)
		}
	}
	return rep, nil
}

func get(ctx context.Context, c *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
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
