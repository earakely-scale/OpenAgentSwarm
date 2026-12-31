package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/memory"
)

const memoryHelp = `oas memory add finding.json   copy a local draft and its evidence, print its ID
oas memory search [terms]     list drafts and direct objections or replacements as JSON
oas memory verify ID          check evidence bytes for a draft and its dependencies
`

func runMemory(args []string) error {
	if len(args) == 0 || args[0] == "help" || isFlagHelp(args[0]) {
		fmt.Print(memoryHelp)
		return nil
	}
	if agentSession() {
		return errors.New("local research drafts are unavailable in agent sessions")
	}
	s := memory.Store(filepath.Join(bridge.Home(), "memory"))
	switch args[0] {
	case "add":
		if len(args) != 2 {
			return errors.New(memoryHelp)
		}
		id, err := s.Add(args[1])
		if err != nil {
			return err
		}
		fmt.Println(id)
		return nil
	case "search":
		drafts, err := s.Search(strings.Join(args[1:], " "))
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(drafts)
	case "verify":
		if len(args) != 2 {
			return errors.New(memoryHelp)
		}
		return s.Verify(args[1])
	default:
		return errors.New(memoryHelp)
	}
}
