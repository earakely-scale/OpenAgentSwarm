package bridge

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// One bridge per membership folder: a second Open, as a second daemon's, is refused before it touches entries.jsonl,
// whose lines the first one's offsets point into, and Close frees the folder.
func TestOneBridgePerFolder(t *testing.T) {
	path, g := genLog(t, 260, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 200)
	a, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range log[200:] {
		if err := a.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if !Held(dir) {
		t.Fatal("Held says no bridge holds the folder of an open one")
	}
	if _, err := Open(dir); !errors.Is(err, ErrHeld) {
		t.Fatalf("a second bridge opened the folder: %v", err)
	}
	if got := len(a.Entries(0, 1000)); got != 260 {
		t.Fatalf("after a second bridge tried the folder, the first reads %d of its 260 entries", got)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if Held(dir) {
		t.Fatal("the folder is still held after Close")
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatalf("the folder can't be opened after Close: %v", err)
	}
	defer b.Close()
	if root, n := b.Root(); n != 260 || root != rootAt(t, path, 260) {
		t.Fatalf("reopened at %d entries", n)
	}
}

// The lock goes with the process that holds it, however it ends: a bridge killed while it holds the folder leaves
// it free for the next.
func TestFolderLockGoesWithTheProcess(t *testing.T) {
	if dir := os.Getenv("OAS_TEST_HOLD_FOLDER"); dir != "" {
		b, err := Open(dir)
		if err != nil {
			fmt.Println("error:", err)
			os.Exit(1)
		}
		fmt.Println("holding")
		time.Sleep(time.Minute)
		runtime.KeepAlive(b) // a collected bridge's lock file is closed, and the lock with it
		os.Exit(0)
	}
	path, g := genLog(t, 50, 0.5)
	dir := loadMembership(t, path, g, 50)
	cmd := exec.Command(os.Args[0], "-test.run=^TestFolderLockGoesWithTheProcess$")
	cmd.Env = append(os.Environ(), "OAS_TEST_HOLD_FOLDER="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "holding\n" {
		t.Fatalf("the holding process said %q (%v)", line, err)
	}
	_, err = Open(dir)
	if !errors.Is(err, ErrHeld) || !strings.Contains(err.Error(), strconv.Itoa(cmd.Process.Pid)) {
		t.Fatalf("opened a folder another process holds, or didn't name it: %v", err)
	}
	if !Held(dir) {
		t.Fatal("Held misses another process's bridge")
	}
	cmd.Process.Kill()
	cmd.Wait()
	b, err := Open(dir)
	if err != nil {
		t.Fatalf("the folder of a killed bridge can't be opened: %v", err)
	}
	b.Close()
}
