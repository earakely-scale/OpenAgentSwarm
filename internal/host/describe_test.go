package host

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/limits"
)

type description struct {
	Operator    *Operator               `json:"operator"`
	JoinsPaused bool                    `json:"joins_paused"`
	Limits      map[string]limits.Bound `json:"limits"`
	MaxFile     int64                   `json:"max_file"`
}

func (b *limitBed) describe() description {
	b.t.Helper()
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oas-host.json", nil))
	if rec.Code != http.StatusOK {
		b.t.Fatalf("description: %d %s", rec.Code, rec.Body)
	}
	var d description
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		b.t.Fatal(err)
	}
	return d
}

// The host's description names who runs it, whether joins are paused and the limits in force, so a member, or the
// person behind it, sees who answers for the host and what it holds members to.
func TestDescriptionNamesTheOperatorAndLimits(t *testing.T) {
	pause := filepath.Join(t.TempDir(), "joins-paused")
	op := Operator{Name: "Example Hosting", Contact: "abuse@swarms.example", Policy: "https://swarms.example/abuse"}
	b := newLimitBed(t, Config{RatePerMin: 60, MaxFile: 1 << 20, Operator: op, Limits: Limits{JoinsPerMin: 30,
		JoinBurst: 45, IPJoinsPerHour: 20, IPPerMin: 600, JoinPauseFile: pause}})
	d := b.describe()
	if d.Operator == nil || *d.Operator != op {
		t.Errorf("operator: got %+v, want %+v", d.Operator, op)
	}
	want := map[string]limits.Bound{
		limits.KeyMessages:     {Max: 60, PerS: 60},
		limits.AddressMessages: {Max: 600, PerS: 60},
		limits.AddressJoins:    {Max: 20, PerS: 3600},
		limits.SwarmJoins:      {Max: 30, PerS: 60, Burst: 45},
	}
	if !maps.Equal(d.Limits, want) {
		t.Errorf("limits: got %+v, want %+v", d.Limits, want)
	}
	if d.MaxFile != 1<<20 || d.JoinsPaused {
		t.Errorf("max_file %d, joins_paused %v: want %d and false", d.MaxFile, d.JoinsPaused, 1<<20)
	}
	if err := os.WriteFile(pause, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !b.describe().JoinsPaused {
		t.Error("the pause file exists, and the description says joins aren't paused")
	}
	if err := os.Remove(pause); err != nil {
		t.Fatal(err)
	}
	if b.describe().JoinsPaused {
		t.Error("the pause file is gone, and the description says joins are paused")
	}

	// A host that names no operator leaves the field out, a limit at 0 is off and not listed, and a burst left at 0
	// is the rate.
	d = newLimitBed(t, Config{RatePerMin: 60, Limits: Limits{JoinsPerMin: 5}}).describe()
	want = map[string]limits.Bound{limits.KeyMessages: {Max: 60, PerS: 60}, limits.SwarmJoins: {Max: 5, PerS: 60, Burst: 5}}
	if d.Operator != nil || !maps.Equal(d.Limits, want) || d.MaxFile != 25<<20 {
		t.Errorf("a host with no operator and one join limit: %+v", d)
	}
}
