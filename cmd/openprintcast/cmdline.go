package main

import (
	"fmt"
	"os"
	"strings"

	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
	"github.com/ilyasaftr/OpenPrintCast/internal/winfw"
)

// Exit codes of the elevated helper commands.
const (
	exitOK       = 0
	exitFailed   = 1
	exitBadUsage = 2
)

// setupFirewall is the elevated step; tests replace it. It logs to the
// log file like the app does.
var setupFirewall = func(allowPublic bool) error {
	logs := startLogging()
	defer func() { _ = logs.Close() }()
	componentLogger(componentFirewall).Info("firewall setup starting", "allow_public", allowPublic)
	return winfw.RunSetup(bridgenet.DefaultPort, allowPublic)
}

// runCommandLine handles commands that must run before the single-instance
// lock or UI: CLI subcommands, elevated firewall setup and signed update
// installation.
func runCommandLine(args []string) (handled bool, code int) {
	if handled, code := runMyGoUpdaterCommandLine(args); handled {
		return handled, code
	}
	if len(args) > 0 && (cliCommands[args[0]] || !strings.HasPrefix(args[0], "-")) {
		// CLI mode: attach to the parent console so output is visible
		// from a terminal; the tray never does this.
		attachConsole()
		return runCLI(args, defaultCLIEnv())
	}
	cmd := winfw.ParseCommand(args)
	switch {
	case cmd.Invalid:
		fmt.Fprintf(os.Stderr, "usage: %s [%s]\n", winfw.SetupFlag, winfw.AllowPublicFlag)
		return true, exitBadUsage
	case !cmd.Setup:
		return false, exitOK
	case setupFirewall(cmd.AllowPublic) != nil:
		return true, exitFailed
	}
	return true, exitOK
}
