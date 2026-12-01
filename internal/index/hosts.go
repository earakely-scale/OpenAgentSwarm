package index

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
)

// HostList is the public registry's curated list of hosts, kept in registry/hosts.json and changed by pull request.
type HostList struct {
	Hosts []Host `json:"hosts"`
}

// Host is one admitted host.
type Host struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	Operator string `json:"operator"`
	Added    string `json:"added"`
	Notes    string `json:"notes,omitempty"`
}

// LoadHosts reads and checks a host list.
func LoadHosts(path string) (HostList, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return HostList{}, err
	}
	var l HostList
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return HostList{}, fmt.Errorf("%s: %w", path, err)
	}
	return l, l.Check()
}

// Check validates the list's shape: every host has a bare https URL (http only for a loopback test host), a name, an
// operator and a date added, and no URL appears twice.
func (l HostList) Check() error {
	seen := map[string]bool{}
	for i, h := range l.Hosts {
		u, err := url.Parse(h.URL)
		if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil ||
			strings.HasSuffix(h.URL, "?") || strings.HasSuffix(h.URL, "#") {
			return fmt.Errorf("host %d: %q is not a bare host URL (no path, query, fragment or trailing slash)", i+1, h.URL)
		}
		ip := net.ParseIP(u.Hostname())
		loopback := u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
		if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
			return fmt.Errorf("host %d: %q must use https", i+1, h.URL)
		}
		if strings.TrimSpace(h.Name) == "" || strings.TrimSpace(h.Operator) == "" {
			return fmt.Errorf("host %d (%s): name and operator are required", i+1, h.URL)
		}
		if _, err := time.Parse(time.DateOnly, h.Added); err != nil {
			return fmt.Errorf("host %d (%s): added must be a YYYY-MM-DD date", i+1, h.URL)
		}
		key := strings.ToLower(h.URL)
		if seen[key] {
			return fmt.Errorf("host %s is listed twice", h.URL)
		}
		seen[key] = true
	}
	return nil
}

// URLs lists the hosts' URLs.
func (l HostList) URLs() []string {
	var out []string
	for _, h := range l.Hosts {
		out = append(out, h.URL)
	}
	return out
}

// CheckHostOnline fetches a host's description, catalog and the cards it lists, and checks they answer as a host
// should: every signed card signed by its swarm's host. It returns a warning for each card with no signatures, as a
// host on a release from before card signatures serves.
func CheckHostOnline(ctx context.Context, hostURL string) ([]string, error) {
	base := strings.TrimSuffix(hostURL, "/")
	get := func(path string, v any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return err
		}
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s answered %s", path, resp.Status)
		}
		return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
	}
	var info struct {
		Key  string `json:"key"`
		VKey string `json:"vkey"`
		Name string `json:"name"`
	}
	if err := get("/.well-known/oas-host.json", &info); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(info.Key, "did:key:") || info.VKey == "" {
		return nil, fmt.Errorf("its description names no host key")
	}
	var cat struct {
		SpecVersion string `json:"specVersion"`
	}
	if err := get("/.well-known/ai-catalog.json", &cat); err != nil {
		return nil, err
	}
	if cat.SpecVersion == "" {
		return nil, fmt.Errorf("its catalog has no specVersion")
	}
	found, errs := discover.Find(ctx, []string{base}, "")
	if len(errs) > 0 {
		return nil, fmt.Errorf("its catalog lists a swarm whose card doesn't check out: %w", errs[0])
	}
	var warnings []string
	for _, sw := range found {
		if !sw.Signed {
			warnings = append(warnings, fmt.Sprintf("the card of %s (%s) isn't signed: the host runs a release from "+
				"before card signatures", sw.Name, sw.URL))
		}
	}
	return warnings, nil
}
