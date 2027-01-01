package registry

import (
	"errors"
	"fmt"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// descriptionFile holds what the registry says of itself, signed: who runs it.
const descriptionFile = "description"

// MaxDescription is the most bytes a description takes, signature included.
const MaxDescription = 1 << 10

// describe signs what the registry says of itself: its origin, which names it, so one directory's description can't be
// served as another's, and who runs it.
func describe(s *tlog.Signer, operator string) ([]byte, error) {
	if state.CheckOperator(operator) != nil {
		return nil, fmt.Errorf("the operator %q isn't who runs the registry in at most 64 plain characters", operator)
	}
	return s.SignNote(fmt.Sprintf("%s description\noperator %s\n", Origin(s.Name), operator))
}

// ParseDescription checks a directory's description against its key and returns who it says runs it. That is a
// statement, not proof: show it as the directory's own word.
func ParseDescription(signed []byte, vkey string) (string, error) {
	if len(signed) > MaxDescription {
		return "", fmt.Errorf("the description is over %d bytes", MaxDescription)
	}
	text, err := tlog.OpenNote(signed, vkey)
	if err != nil {
		return "", fmt.Errorf("the description's signature: %w", err)
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) != 2 {
		return "", errors.New("a description has two lines")
	}
	if name, _, _ := strings.Cut(vkey, "+"); lines[0] != Origin(name)+" description" {
		return "", fmt.Errorf("the description is %q, not of the directory whose key is %q", lines[0], name)
	}
	operator, ok := strings.CutPrefix(lines[1], "operator ")
	if !ok || state.CheckOperator(operator) != nil {
		return "", errors.New("the description doesn't say who runs it in at most 64 plain characters")
	}
	return operator, nil
}
