package toolchain

// nixInstall is the official single-user Nix install command.
const nixInstall = "sh <(curl --proto '=https' --tlsv1.2 -sSfL https://nixos.org/nix/install) --no-daemon"

// The upstream install commands for the tools weg can also install itself.
const (
	devboxInstall = "curl -fsSL https://get.jetify.com/devbox | bash"
	uvInstall     = "curl -LsSf https://astral.sh/uv/install.sh | sh"
)

// NixHint tells the user how to install Nix, which weg never does itself.
func NixHint() string {
	return "Install Nix with the official single-user installer:\n" +
		"  " + nixInstall + "\n" +
		"The installer may ask for root to create /nix, and it edits your shell profile files itself. " +
		"weg never runs it."
}

// ManualHint returns the upstream install command for t, for a user who
// installs it without weg. It is empty for a tool weg knows no command for.
func ManualHint(t Tool) string {
	switch t {
	case Devbox:
		return "Install devbox yourself with:\n  " + devboxInstall
	case UV:
		return "Install uv yourself with:\n  " + uvInstall
	case Nix:
		return NixHint()
	}
	return ""
}
