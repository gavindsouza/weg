package site

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/gavindsouza/weg/internal/config"
	wegerrors "github.com/gavindsouza/weg/internal/errors"
	"github.com/gavindsouza/weg/internal/frappe"
	"github.com/gavindsouza/weg/internal/output"
	"github.com/gavindsouza/weg/internal/run"
	"github.com/gavindsouza/weg/internal/state"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var passwordCmd = &cobra.Command{
	Use:   "password [email]",
	Short: "Set or reset a user password",
	Long: `Set or reset a user's password.

If no email is provided, defaults to Administrator.
If no password is provided via --password flag, prompts for it interactively.

This is commonly used after:
  - Restoring from a production backup
  - Setting up a new development environment
  - Resetting a forgotten password

Examples:
  weg site password                      # Reset Administrator password (prompts)
  weg site password admin@example.com    # Reset specific user password
  weg site password --site test          # Reset password for specific site
  weg site password --password secret    # Non-interactive (not recommended)`,
	Args: cobra.MaximumNArgs(1),
	RunE: runPassword,
}

var (
	passwordSite   string
	passwordValue  string
	passwordLogout bool
)

func init() {
	SiteCmd.AddCommand(passwordCmd)
	passwordCmd.Flags().StringVar(&passwordSite, "site", "", "Site to update password for")
	passwordCmd.Flags().StringVar(&passwordValue, "password", "", "New password (prompts if not provided)")
	passwordCmd.Flags().BoolVar(&passwordLogout, "logout-all-sessions", false, "Logout all existing sessions")
}

func runPassword(cmd *cobra.Command, args []string) error {
	path := "."
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("invalid path: %w", err)
	}

	result, err := config.DetectProjectContext(absPath)
	if err != nil {
		return fmt.Errorf("failed to detect context: %w", err)
	}

	var benchPath string
	switch result.Context {
	case config.ContextWegBench:
		benchPath = result.BenchPath
	case config.ContextWegApp:
		benchPath = result.BenchPath
	default:
		return wegerrors.NotInProject(absPath)
	}

	// Determine site
	site := passwordSite
	if site == "" {
		st, err := state.Load(absPath)
		if err == nil {
			site = st.GetDefaultSite()
		}
		if site == "" {
			// Try currentsite.txt
			currentSitePath := filepath.Join(benchPath, "sites", "currentsite.txt")
			data, err := os.ReadFile(currentSitePath)
			if err == nil {
				site = strings.TrimSpace(string(data))
			}
		}
	}

	if site == "" {
		return wegerrors.Usage("no site specified and no default site found. Use --site flag")
	}

	// Determine user
	user := "Administrator"
	if len(args) > 0 {
		user = args[0]
	}

	// Get password
	password := passwordValue
	if password == "" {
		password, err = promptPassword(user)
		if err != nil {
			return err
		}
	}

	if len(password) < 4 {
		return wegerrors.Validation("password", "must be at least 4 characters")
	}

	output.Infof("Setting password for %s on %s...", user, site)

	// Frappe's own set-password command takes the user and password as
	// arguments, so they travel as data rather than inside Python source.
	frappeArgs := []string{"frappe", "--site", site, "set-password"}
	if passwordLogout {
		frappeArgs = append(frappeArgs, "--logout-all-sessions")
	}
	frappeArgs = append(frappeArgs, "--", user, password)
	if err := runFrappeQuiet(benchPath, frappeArgs...); err != nil {
		return fmt.Errorf("failed to set password: %w", err)
	}

	output.Printf("Password updated for %s", user)
	if passwordLogout {
		output.Print("All existing sessions have been logged out")
	}
	return nil
}

func promptPassword(user string) (string, error) {
	fmt.Printf("New password for %s: ", user)

	// Try to read password without echo (works on terminal)
	if term.IsTerminal(int(syscall.Stdin)) {
		password, err := term.ReadPassword(int(syscall.Stdin))
		fmt.Println() // Add newline after password entry
		if err != nil {
			return "", fmt.Errorf("failed to read password: %w", err)
		}

		// Confirm password
		fmt.Printf("Confirm password: ")
		confirm, err := term.ReadPassword(int(syscall.Stdin))
		fmt.Println()
		if err != nil {
			return "", fmt.Errorf("failed to read password confirmation: %w", err)
		}

		if string(password) != string(confirm) {
			return "", wegerrors.Validation("password", "passwords do not match")
		}

		return string(password), nil
	}

	// Fallback for non-terminal (piped input)
	reader := bufio.NewReader(os.Stdin)
	password, err := reader.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("failed to read password: %w", err)
	}
	return strings.TrimSpace(password), nil
}

// runFrappeQuiet runs a bench_helper command in the bench with its output
// captured; a failure carries the output.
func runFrappeQuiet(benchPath string, args ...string) error {
	c, err := frappe.BenchCommand("", benchPath, args)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	c.Stdout = &out
	c.Stderr = &out
	if err := runInterruptible(c); err != nil {
		if msg := strings.TrimSpace(out.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// runInterruptible runs c. c runs in its own process group, so a Ctrl-C
// typed at the terminal reaches weg and not c: weg then stops c and exits
// with status 130, as it did when c shared its group.
func runInterruptible(c run.Cmd) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := run.Exec{}.Run(ctx, c)
	if ctx.Err() != nil {
		os.Exit(130)
	}
	return err
}
