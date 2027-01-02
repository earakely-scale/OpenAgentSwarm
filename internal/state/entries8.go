package state

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 8 a batch that isn't final can still go, and another come at its place. So an entry says which final head
// its author knew, and may name only entries below it: on a log without that head it has no effect, and what it names
// never turns into something else.

// Roots gives the root of the log's first size entries, and false for a size the log doesn't have.
type Roots func(size int64) (root [32]byte, ok bool)

// Head is how an entry names the final head its author knew.
func Head(size int64, root [32]byte) string {
	return strconv.FormatInt(size, 10) + " " + base64.StdEncoding.EncodeToString(root[:])
}

// finalLog is the log before the batch being applied.
type finalLog struct {
	size int64
	root Roots
}

var errNoRoots = errors.New("a batch's entries can't be checked without the log's roots")

// checkSeen refuses an entry whose author knew no head of this log, and notes how far the head goes that it names.
func (s *State) checkSeen(meta proto.Meta) (err error) {
	s.knew, err = s.log.covers(meta.Seen)
	return err
}

// covers is how many entries of this log the head covers that an entry names as seen.
func (l *finalLog) covers(seen string) (int64, error) {
	if l == nil || l.root == nil {
		return 0, errNoRoots
	}
	n, _, _ := strings.Cut(seen, " ")
	size, err := strconv.ParseInt(n, 10, 64)
	if err != nil || size < 1 {
		return 0, fmt.Errorf("an entry names the final head its author knew, as a size and a root, not %q", seen)
	}
	if size > l.size {
		return 0, fmt.Errorf("its author knew a log of %d entries, and this one has %d before the batch", size, l.size)
	}
	if root, ok := l.root(size); !ok || Head(size, root) != seen {
		return 0, fmt.Errorf("its author knew another log: this one's first %d entries have another root", size)
	}
	return size, nil
}

// checkEvidence is the check of the entries that an entry at index cites, which its author knew as final.
func (s *State) checkEvidence(ev []int64, index int64, least int) error {
	if err := checkEvidence(ev, index, least); err != nil {
		return err
	}
	return s.citesFinal(ev)
}

func (s *State) citesFinal(ev []int64) error {
	if !s.byMembers() {
		return nil
	}
	for _, e := range ev {
		if e >= s.knew {
			return fmt.Errorf("evidence: entry %d isn't among the %d that its author knew as final", e, s.knew)
		}
	}
	return nil
}

// NewID is the id of what an entry makes: t- for a task, p- for a proposal, c- for a challenge. While a host orders the
// log it has ten hex digits. Members take 32, since nobody keeps someone from trying entries until two ids are alike.
func (s *State) NewID(prefix, messageID string) string {
	if s.byMembers() {
		return prefix + strings.TrimPrefix(messageID, "sha256:")[:32]
	}
	return ShortID(prefix, messageID)
}
