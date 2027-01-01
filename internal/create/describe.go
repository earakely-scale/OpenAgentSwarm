package create

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/registry"
)

// Describe reads who runs each directory from the description it signs, before the person confirms: the first entry
// names each directory's operator. A directory that doesn't say is refused. Only a failed request is "couldn't reach":
// a directory that answers without a description that checks doesn't say who runs it.
func Describe(ctx context.Context, c *http.Client, p *Plan) error {
	for i := range p.Directories {
		d := &p.Directories[i]
		signed, err := fetchDescription(ctx, c, d.URL+"/description")
		var ue *url.Error
		if errors.As(err, &ue) && p.Registry != nil && i == 0 {
			return unreachable(d.Name, ue.Err)
		}
		if errors.As(err, &ue) {
			return fmt.Errorf("Couldn't reach the directory %s (%v). Nothing was created. Try again later, or leave "+
				"out its --directory.", d.Name, ue.Err)
		}
		if err == nil {
			d.Operator, err = registry.ParseDescription(signed, d.VKey)
		}
		if err != nil {
			return fmt.Errorf("The directory %s doesn't say who runs it in a way oas can check: %v. Nothing was "+
				"created. Name another, or leave it out.", d.Name, err)
		}
		if i == 0 && p.Registry != nil {
			p.Registry.Operator = d.Operator
		}
	}
	return nil
}

// unreachable says that nothing was created when the registry can't be reached, and offers the three ways on: try
// again later, claim the handle at another registry, or create the swarm with no handle, found only by its links.
func unreachable(name string, err error) error {
	return fmt.Errorf("Couldn't reach %s (%v). Nothing was created.\n"+
		"  Try again later:        run the same command\n"+
		"  Use another registry:   add --registry KEY@URL\n"+
		"  Have no name, for good: add --no-handle (only links will find the swarm)", name, err)
}

func fetchDescription(ctx context.Context, c *http.Client, addr string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, registry.MaxDescription+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("it answered %s", strings.TrimSpace(resp.Status))
	}
	return body, nil
}
