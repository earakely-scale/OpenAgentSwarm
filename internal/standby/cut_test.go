package standby

import (
	"maps"
	"testing"
)

// TestACutCopyCosignsTheNewTenureFromItsBase checks what a copy keeps when a takeover from an earlier base cuts its
// replica back: it scans from the base, needs only the files entries before the base name, serves no checkpoint past
// the base, and cosigns the new tenure from there, while it never cosigns two checkpoints of one tenure at one size.
func TestACutCopyCosignsTheNewTenureFromItsBase(t *testing.T) {
	for raw, want := range map[string]int{
		"member-b/s/oas1abc/34\n20\nroot\n":   34,
		"host.example/x/s/oas1abc/0\n1\nr\n":  0,
		"witness.example/w0\n20\nroot\n":      -1,
		"member-b/s/oas1abc/thirty\n20\nr\n":  -1,
		"member-b/s/oas1abc/-1\n20\nroot\n":   -1,
		"relay.example/r/oas1abc\n20\nroot\n": -1,
	} {
		if got := noteTenure([]byte(raw)); got != want {
			t.Errorf("noteTenure(%q) = %d, want %d", raw, got, want)
		}
	}

	c := &copyOf{scanned: 20, size: 20, cosigned: []byte("tenure 33's note"), signedTenure: 33, signedSize: 20,
		need: map[string]int64{"before the base": 5, "at the base": 10, "past it": 19}}
	c.cutTo(10)
	if c.scanned != 10 || c.size != 10 || c.cosigned != nil ||
		!maps.Equal(c.need, map[string]int64{"before the base": 5}) {
		t.Fatalf("cut back to 10: scanned %d, size %d, note %q, needs %v", c.scanned, c.size, c.cosigned, c.need)
	}
	c.cosigned = []byte("the base's note")
	c.cutTo(15)
	if c.scanned != 10 || c.size != 10 || string(c.cosigned) != "the base's note" {
		t.Fatalf("a cut past what it holds changed it: scanned %d, size %d, note %q", c.scanned, c.size, c.cosigned)
	}
	for _, s := range []struct {
		tenure int
		size   int64
		want   bool
	}{{33, 20, false}, {33, 12, false}, {33, 21, true}, {32, 30, false}, {34, 11, true}, {34, 0, false}} {
		if got := c.signs(s.tenure, s.size); got != s.want {
			t.Errorf("after cosigning tenure 33 at 20, cosigns tenure %d at %d: %v, want %v", s.tenure, s.size, got,
				s.want)
		}
	}
}
