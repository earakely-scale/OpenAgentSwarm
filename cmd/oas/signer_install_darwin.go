package main

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
)

const (
	signerUserName = "_oassigner" // macOS starts its service users' names with _
	signerLabel    = "com.openagentswarms.signer"
	signerPlist    = "/Library/LaunchDaemons/" + signerLabel + ".plist"
)

const signerService = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + signerLabel + `</string>
  <key>UserName</key><string>` + signerUserName + `</string>
  <key>ProgramArguments</key><array><string>` + signer.Exe + `</string><string>run</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>2</integer>
  <key>Umask</key><integer>63</integer>
  <key>HardResourceLimits</key><dict><key>Core</key><integer>0</integer></dict>
</dict>
</plist>
`

func canServe() error { return nil }

// makeSignerUser makes a hidden user and a group of its own, with a number free in both below 500, where macOS keeps
// its service users.
func makeSignerUser() error {
	for n := 499; n >= 300; n-- {
		id := strconv.Itoa(n)
		if _, err := user.LookupId(id); err == nil {
			continue
		}
		if _, err := user.LookupGroupId(id); err == nil {
			continue
		}
		group, who := "/Groups/"+signerUserName, "/Users/"+signerUserName
		for _, a := range [][]string{{group, "PrimaryGroupID", id}, {who, "UniqueID", id}, {who, "PrimaryGroupID", id},
			{who, "UserShell", "/usr/bin/false"}, {who, "NFSHomeDirectory", "/var/empty"}, {who, "IsHidden", "1"},
			{who, "RealName", "Open Agent Swarm signing program"}} {
			if err := system("/usr/bin/dscl", append([]string{".", "-create"}, a...)...); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.New("no user number is free between 300 and 499")
}

func startService() error {
	if err := stopService(); err != nil {
		return err
	}
	if err := os.WriteFile(signerPlist, []byte(signerService), 0o644); err != nil {
		return err
	}
	var err error
	for range 20 { // launchd refuses a label whose last service is still going away
		if err = system("/bin/launchctl", "bootstrap", "system", signerPlist); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("starting the service: %w", err)
}

func stopService() error {
	if system("/bin/launchctl", "print", "system/"+signerLabel) == nil {
		if err := system("/bin/launchctl", "bootout", "system/"+signerLabel); err != nil {
			return err
		}
	}
	return removeIf(signerPlist)
}
