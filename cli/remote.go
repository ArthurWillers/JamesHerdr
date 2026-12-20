package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const remoteExecTimeout = 15 * time.Second

// execRemoteFunc allows deterministic testing without real SSH connections.
var execRemoteFunc = defaultExecRemote

func extractOnFlag(rawArgs []string) (machine string, stripped []string, err error) {
	stripped = make([]string, 0, len(rawArgs))
	for i := 0; i < len(rawArgs); i++ {
		tok := rawArgs[i]
		if tok == "--" {
			stripped = append(stripped, rawArgs[i:]...)
			break
		}
		if tok == "--on" {
			if i+1 >= len(rawArgs) {
				return "", nil, fmt.Errorf("Missing value for --on")
			}
			machine = strings.TrimSpace(rawArgs[i+1])
			i++
			continue
		}
		if strings.HasPrefix(tok, "--on=") {
			machine = strings.TrimSpace(strings.TrimPrefix(tok, "--on="))
			continue
		}
		stripped = append(stripped, tok)
	}
	return machine, stripped, nil
}

func validateRemoteMachine(machine string) error {
	if machine == "" {
		return fmt.Errorf("Remote machine name cannot be empty")
	}
	if strings.HasPrefix(machine, "-") {
		return fmt.Errorf("Invalid remote machine name %q", machine)
	}
	for _, r := range machine {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("Invalid whitespace or control character in machine name %q", machine)
		}
	}
	return nil
}

func isAllowedRemoteCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	cmd := args[0]
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	switch cmd {
	case "snapshot":
		return true
	case "harness":
		return sub == "status" || sub == "subagents" || sub == "installed"
	case "checkpoint":
		return sub == "capture" || sub == "list" || sub == "ls" || sub == "diff"
	case "lead":
		return sub == "status"
	case "agent":
		return sub == "workers"
	default:
		return false
	}
}

func shellQuotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func buildRemoteCommandLine(useAgent bool, args []string) string {
	parts := make([]string, 0, len(args)+2)
	parts = append(parts, "jh")
	if useAgent {
		parts = append(parts, "--agent")
	}
	for _, a := range args {
		parts = append(parts, shellQuotePOSIX(a))
	}
	return `PATH="$HOME/.local/bin:$PATH" ` + strings.Join(parts, " ")
}

func defaultExecRemote(ctx context.Context, machine string, useAgent bool, args []string) ([]byte, []byte, error) {
	remoteCmd := buildRemoteCommandLine(useAgent, args)
	sshArgs := []string{
		"-o", "ControlMaster=auto",
		"-o", "ControlPersist=60",
		"-o", "ControlPath=/tmp/jh-ssh-%C",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"--",
		machine,
		remoteCmd,
	}
	cmd := exec.CommandContext(ctx, "ssh", sshArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func runRemoteCommand(machine string, useAgent bool, args []string) int {
	if err := validateRemoteMachine(machine); err != nil {
		return outErr("invalid_machine", err.Error())
	}
	if !isAllowedRemoteCommand(args) {
		return outErr("unsupported_remote_command", fmt.Sprintf("Command %q does not support --on", strings.Join(args[:min(len(args), 2)], " ")))
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteExecTimeout)
	defer cancel()
	stdout, stderr, err := execRemoteFunc(ctx, machine, useAgent, args)
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = err.Error()
		}
		if len(stdout) > 0 && strings.HasPrefix(strings.TrimSpace(string(stdout)), "{") {
			fmt.Print(string(stdout))
			return 1
		}
		return outErr("remote_exec_failed", fmt.Sprintf("Remote execution on %s failed: %s", machine, msg))
	}
	if len(stdout) > 0 {
		fmt.Print(string(stdout))
	}
	return 0
}
