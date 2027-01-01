//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
)

// installSigner puts a copy of this program in signer.Home and has the system run it as a user of its own. Run again,
// it installs this version over the last and keeps the keys.
func installSigner(out io.Writer) error {
	if os.Getuid() != 0 {
		return errors.New("this makes a system user and a service, so run it with sudo")
	}
	if err := canServe(); err != nil {
		return err
	}
	for _, dir := range []string{filepath.Dir(signer.Home), signer.Home} {
		if err := rootsFolder(dir); err != nil {
			return err
		}
	}
	uid, err := signerUser()
	if err != nil {
		return fmt.Errorf("making the program's user: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := copyProgram(exe, signer.Exe); err != nil {
		return err
	}
	for dir, mode := range map[string]os.FileMode{signer.KeysDir: 0o700, signer.RunDir: 0o755} {
		if err := os.Mkdir(dir, mode); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := errors.Join(os.Lchown(dir, uid, 0), os.Chmod(dir, mode)); err != nil {
			return err
		}
	}
	if err := startService(); err != nil {
		return err
	}
	if err := waitForSigner(10 * time.Second); err != nil {
		return err
	}
	fmt.Fprintf(out, "The signing program runs as %s and starts with the machine.\nGive it an agent's key, as the "+
		"agent's own user, with the bridge stopped:\n  oas stop\n  oas signer give\n", signerUserName)
	return nil
}

func uninstallSigner(out io.Writer) error {
	if os.Getuid() != 0 {
		return errors.New("this removes a service, so run it with sudo")
	}
	if err := stopService(); err != nil {
		return err
	}
	if err := errors.Join(removeIf(signer.Exe), removeIf(signer.Socket)); err != nil {
		return err
	}
	fmt.Fprintf(out, "The signing program is gone. The keys stay in %s: agents whose keys are there can't sign until "+
		"it is installed again.\n", signer.KeysDir)
	return nil
}

// rootsFolder makes dir if it isn't there, and refuses one another user could change what is in.
func rootsFolder(dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || st.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s must be a folder only root can change, and it is %s: the program an administrator runs "+
			"from there could be replaced", dir, info.Mode())
	}
	return nil
}

// copyProgram copies from over to, which a running program may be using, as one only root can change.
func copyProgram(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(to), "new-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, in)
	if err := errors.Join(err, tmp.Chmod(0o755), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), to)
}

func waitForSigner(most time.Duration) error {
	c := signer.Dial(signer.Socket)
	for end := time.Now().Add(most); ; time.Sleep(100 * time.Millisecond) {
		_, err := c.Agents(context.Background())
		if err == nil {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("the service started, and the program doesn't answer: %w", err)
		}
	}
}

func removeIf(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// system runs one of the system's own programs.
func system(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// signerUser is the number of the program's user, made if it isn't there.
func signerUser() (int, error) {
	u, err := user.Lookup(signerUserName)
	if err != nil {
		if err := makeSignerUser(); err != nil {
			return 0, err
		}
		if u, err = user.Lookup(signerUserName); err != nil {
			return 0, err
		}
	}
	uid, err := strconv.Atoi(u.Uid)
	if err == nil && uid == 0 {
		err = fmt.Errorf("%s is root", signerUserName)
	}
	return uid, err
}
