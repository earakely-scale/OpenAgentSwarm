package signer

// Where oas signer install puts the program. Everything above and in Home belongs to root, but for the folders of the
// keys and of the socket, which belong to the program's own user: an agent's process can neither replace the program
// its owner runs with sudo nor answer in its place.
const (
	Home    = "/opt/oas-signer"
	Exe     = Home + "/oas-signer"
	KeysDir = Home + "/keys"
	RunDir  = Home + "/run"
	Socket  = RunDir + "/s"
)

// OwnerCommand starts the commands only the machine's administrator runs. It is the installed copy's whole path: the
// agent's user can change the oas on its own PATH.
const OwnerCommand = "sudo " + Exe
