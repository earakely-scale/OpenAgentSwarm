package tlog

import (
	"strings"
	"testing"
)

// The first n entries of a longer log give the tiles a log of n entries does, and none that covers a later one.
func TestReadTile(t *testing.T) {
	log, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	var long Tree
	leaves := make([][]byte, 600)
	for i := range leaves {
		leaves[i] = LeafFor([]byte{byte(i), byte(i >> 8)})
		if err := long.Add(leaves[i]); err != nil {
			t.Fatal(err)
		}
		if i < 500 {
			if _, err := log.Append(leaves[i]); err != nil {
				t.Fatal(err)
			}
		}
	}
	for path, ok := range map[string]bool{"0/000": true, "0/001.p/244": true, "1/000.p/1": true, "entries/000": true,
		"entries/001.p/244": true, "0/001.p/245": false, "0/001": false, "0/002.p/1": false, "1/000.p/2": false,
		"2/000.p/1": false, "entries/001.p/245": false, "0/x072/x057/x594/x037/x927/936": false,
		"entries/x072/x057/x594/x037/x927/936": false} {
		got, err := ReadTile(path, 500, long.Reader(), func(i int64) ([]byte, error) { return leaves[i], nil })
		want, werr := log.Tile(path)
		if (err == nil) != ok || (werr == nil) != ok || string(got) != string(want) {
			t.Errorf("%s: %v, and %v from the shorter log", path, err, werr)
		}
		if !ok && (err == nil || !strings.Contains(err.Error(), "beyond the log")) {
			t.Errorf("%s: %v", path, err)
		}
	}
}
