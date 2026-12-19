package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// CLI control commands talk to the running engine (Windows service or
// `serve --headless`) over IPC. When no engine answers they say so
// plainly instead of editing files behind the engine's back.

// ipcDialTimeout bounds how long a CLI command waits for the engine.
const ipcDialTimeout = 2 * time.Second

// cliIPCClient connects to the engine or reports the standard
// not-running error.
func cliIPCClient(env cliEnv) (*ipcClient, int) {
	if env.ipc == nil {
		fmt.Fprintln(env.errOut, "service not running; start it with `OpenPrintCast.exe service start` or run `OpenPrintCast.exe serve --headless`")
		return nil, exitFailed
	}
	client, err := env.ipc(ipcDialTimeout)
	if err != nil {
		fmt.Fprintln(env.errOut, "service not running; start it with `OpenPrintCast.exe service start` or run `OpenPrintCast.exe serve --headless`")
		return nil, exitFailed
	}
	return client, exitOK
}

// cliCallError prints an IPC failure and returns the exit code.
func cliCallError(env cliEnv, err error) int {
	var ipcErr *ipcError
	if errors.As(err, &ipcErr) && ipcErr.Code == "unauthorized" {
		fmt.Fprintf(env.errOut, "%s\n", ipcErr.Message)
		return exitFailed
	}
	fmt.Fprintf(env.errOut, "%v\n", err)
	return exitFailed
}

func cliPauseResume(args []string, env cliEnv, paused bool) int {
	flags := parseCLIFlags(args)
	if len(flags.rest) > 0 {
		name := "pause"
		if !paused {
			name = "resume"
		}
		return usageError(env, name+" [--json]")
	}
	client, code := cliIPCClient(env)
	if client == nil {
		return code
	}
	defer client.Close()
	method := "pause"
	if !paused {
		method = "resume"
	}
	var result map[string]bool
	if err := client.Call(method, nil, &result); err != nil {
		return cliCallError(env, err)
	}
	if flags.json {
		return writeJSON(env, result)
	}
	if paused {
		fmt.Fprintln(env.out, "Sharing paused. New print jobs will be rejected until you resume.")
	} else {
		fmt.Fprintln(env.out, "Sharing resumed.")
	}
	return exitOK
}

func cliShare(args []string, env cliEnv, shared bool) int {
	flags := parseCLIFlags(args)
	name := strings.Join(flags.rest, " ")
	if name == "" {
		verb := "share"
		if !shared {
			verb = "unshare"
		}
		return usageError(env, verb+" <printer name> [--json]")
	}
	client, code := cliIPCClient(env)
	if client == nil {
		return code
	}
	defer client.Close()
	method := "printers.share"
	if !shared {
		method = "printers.unshare"
	}
	var printers []ipcPrinter
	if err := client.Call(method, map[string]string{"name": name}, &printers); err != nil {
		return cliCallError(env, err)
	}
	if flags.json {
		return writeJSON(env, printers)
	}
	if shared {
		fmt.Fprintf(env.out, "%s is now shared.\n", name)
	} else {
		fmt.Fprintf(env.out, "%s is no longer shared.\n", name)
	}
	return exitOK
}

func cliJobsCancel(args []string, env cliEnv, flags cliFlags) int {
	if len(flags.rest) != 2 {
		return usageError(env, "jobs cancel <job id> [--json]")
	}
	client, code := cliIPCClient(env)
	if client == nil {
		return code
	}
	defer client.Close()
	var result map[string]bool
	if err := client.Call("jobs.cancel", map[string]string{"id": flags.rest[1]}, &result); err != nil {
		return cliCallError(env, err)
	}
	if flags.json {
		return writeJSON(env, result)
	}
	fmt.Fprintf(env.out, "Cancelling job %s.\n", flags.rest[1])
	return exitOK
}

func cliConfig(args []string, env cliEnv) int {
	flags := parseCLIFlags(args)
	if len(flags.rest) == 0 {
		return usageError(env, "config get [key] [--json] | config set <key> <value>")
	}
	client, code := cliIPCClient(env)
	if client == nil {
		return code
	}
	defer client.Close()
	switch flags.rest[0] {
	case "get":
		var cfg core.AppConfig
		if err := client.Call("config.get", nil, &cfg); err != nil {
			return cliCallError(env, err)
		}
		if len(flags.rest) == 1 {
			return writeJSON(env, cfg)
		}
		value, ok := configKeyValue(cfg, flags.rest[1])
		if !ok {
			fmt.Fprintf(env.errOut, "unknown config key %q\n", flags.rest[1])
			return exitBadUsage
		}
		if flags.json {
			return writeJSON(env, map[string]any{flags.rest[1]: value})
		}
		fmt.Fprintf(env.out, "%v\n", value)
		return exitOK
	case "set":
		if len(flags.rest) != 3 {
			return usageError(env, "config set <key> <value> [--json]")
		}
		var cfg core.AppConfig
		params := map[string]string{"key": flags.rest[1], "value": flags.rest[2]}
		if err := client.Call("config.set_key", params, &cfg); err != nil {
			return cliCallError(env, err)
		}
		if flags.json {
			return writeJSON(env, cfg)
		}
		value, _ := configKeyValue(cfg, flags.rest[1])
		fmt.Fprintf(env.out, "%s = %v\n", flags.rest[1], value)
		return exitOK
	default:
		return usageError(env, "config get [key] [--json] | config set <key> <value>")
	}
}

// configKeyValue reads one config key by its JSON name for display.
func configKeyValue(cfg core.AppConfig, key string) (any, bool) {
	switch key {
	case "max_render_dpi":
		return cfg.MaxRenderDPI, true
	case "reverse_page_order":
		return cfg.ReversePageOrder, true
	case "auto_rotate_to_fit":
		return cfg.AutoRotateToFit, true
	case "show_virtual_printers":
		return cfg.ShowVirtualPrinters, true
	case "folder_enabled":
		return cfg.FolderEnabled, true
	case "folder_path":
		return cfg.FolderPath, true
	case "notify_on_failure":
		return cfg.NotifyOnFailure, true
	case "verbose_logging":
		return cfg.VerboseLogging, true
	case "keep_job_history":
		return cfg.KeepJobHistory, true
	case "read_supply_levels":
		return cfg.ReadSupplyLevels, true
	case "language":
		return cfg.Language, true
	}
	return nil, false
}
