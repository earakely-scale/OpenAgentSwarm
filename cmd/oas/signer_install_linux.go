package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
)

const (
	signerUserName = "oas-signer"
	signerUnit     = "/etc/systemd/system/oas-signer.service"
)

// signerService is the systemd unit: the program sees its two folders, its socket and little else.
const signerService = `[Unit]
Description=Open Agent Swarm signing program
StartLimitIntervalSec=0

[Service]
User=` + signerUserName + `
ExecStart=` + signer.Exe + ` run
Restart=always
RestartSec=2
UMask=0077
LimitCORE=0
NoNewPrivileges=yes
CapabilityBoundingSet=
ProtectSystem=strict
ReadWritePaths=` + signer.KeysDir + ` ` + signer.RunDir + `
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_UNIX

[Install]
WantedBy=multi-user.target
`

func canServe() error {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return fmt.Errorf("this machine doesn't run systemd, which would run the program: have your own init run oas "+
			"signer run --dir <keys> --socket <path> as a user no agent runs as (%w)", err)
	}
	return nil
}

func makeSignerUser() error {
	return system("useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent", "--shell",
		"/usr/sbin/nologin", signerUserName)
}

func startService() error {
	if err := os.WriteFile(signerUnit, []byte(signerService), 0o644); err != nil {
		return err
	}
	return errors.Join(system("systemctl", "daemon-reload"), system("systemctl", "enable", signerUserName),
		system("systemctl", "restart", signerUserName))
}

func stopService() error {
	if _, err := os.Stat(signerUnit); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return errors.Join(system("systemctl", "disable", "--now", signerUserName), removeIf(signerUnit),
		system("systemctl", "daemon-reload"))
}
