package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func handleSetupToken(cmd *cobra.Command, args []string) error {
	token := args[0]
	cfg := LoadConfig()
	cfg.BarkToken = token
	if err := SaveConfig(cfg); err != nil {
		return fmt.Errorf("failed to save token: %w", err)
	}
	fmt.Printf("✓ Bark token saved to %s\n", GetConfigPath())
	fmt.Print("  Sending test notification…\n")
	if SendBark(token, "🔔 Watchdog Test", "Your Bark token is working! Watchdog is ready to monitor.") {
		fmt.Println("  ✓ Test notification sent successfully!")
	} else {
		fmt.Println("  ✗ Failed to send test notification — check your token.")
		os.Exit(1)
	}
	return nil
}

func handleCreate(cmd *cobra.Command, args []string) error {
	name := args[0]
	logfile := args[1]

	cfg := LoadConfig()
	if _, exists := cfg.Sessions[name]; exists {
		return fmt.Errorf("✗ Session %q already exists. Use 'remove' first or pick a different name", name)
	}

	resolved, err := filepath.Abs(logfile)
	if err != nil {
		return fmt.Errorf("✗ Invalid log file path: %w", err)
	}
	if _, err := os.Stat(resolved); os.IsNotExist(err) {
		return fmt.Errorf("✗ Log file does not exist: %s", resolved)
	}

	interval, _ := cmd.Flags().GetInt("interval")
	staleness, _ := cmd.Flags().GetInt("staleness")
	llmURL, _ := cmd.Flags().GetString("llm-url")
	llmModel, _ := cmd.Flags().GetString("llm-model")
	llmKey, _ := cmd.Flags().GetString("llm-key")
	llmInstruction, _ := cmd.Flags().GetString("llm-instruction")

	session := &Session{
		Logfile:          resolved,
		Interval:         interval,
		StalenessMinutes: staleness,
		CreatedAt:        time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Patterns:         make([]string, 0),
	}

	if llmURL != "" {
		if llmInstruction == "" {
			return fmt.Errorf("✗ --llm-instruction is required when --llm-url is set")
		}
		session.LLMUrl = llmURL
		session.LLMModel = llmModel
		session.LLMKey = llmKey
		session.LLMInstruction = llmInstruction
	} else {
		patternsStr, _ := cmd.Flags().GetString("patterns")
		if patternsStr != "" {
			for _, p := range strings.Split(patternsStr, ",") {
				t := strings.TrimSpace(p)
				if t != "" {
					session.Patterns = append(session.Patterns, t)
				}
			}
		} else {
			session.Patterns = make([]string, len(DEFAULT_PATTERNS))
			copy(session.Patterns, DEFAULT_PATTERNS)
		}
	}

	cfg.Sessions[name] = session
	SaveConfig(cfg)

	mode := "Rule-based"
	if llmURL != "" {
		mode = "LLM"
	}
	fmt.Printf("✓ Session %q created\n", name)
	fmt.Printf("  Logfile:   %s\n", resolved)
	fmt.Printf("  Interval:  %ds\n", interval)
	fmt.Printf("  Staleness: %d min\n", staleness)
	fmt.Printf("  Mode:      %s\n", mode)

	return StartDaemon(name, session, cfg)
}

func handleRemove(cmd *cobra.Command, args []string) error {
	name := args[0]
	cfg := LoadConfig()
	session, exists := cfg.Sessions[name]
	if !exists {
		return fmt.Errorf("✗ Session %q not found", name)
	}

	if session.Pid != nil && IsAlive(*session.Pid) {
		fmt.Printf("  Stopping daemon (PID %d)…\n", *session.Pid)
		StopDaemon(session, cfg)
	}

	delete(cfg.Sessions, name)
	SaveConfig(cfg)
	fmt.Printf("✓ Session %q removed\n", name)
	return nil
}

func handleList(cmd *cobra.Command, args []string) error {
	cfg := LoadConfig()
	sessions := cfg.Sessions

	if len(sessions) == 0 {
		fmt.Println("No watchdog sessions configured.")
		return nil
	}

	nameW := 12
	for n := range sessions {
		if len(n)+2 > nameW {
			nameW = len(n) + 2
		}
	}

	fmt.Printf("%-*s  %-42s  %-6s  %-7s  %-9s  %-8s\n", nameW, "Name", "Logfile", "Status", "PID", "Interval", "Mode")
	fmt.Print("------")
	for i := 0; i < nameW+42+6+7+9+8; i++ {
		fmt.Print("-")
	}
	fmt.Println()

	for sname, s := range sessions {
		pid := s.Pid
		alive := pid != nil && IsAlive(*pid)
		status := "🟢"
		if !alive {
			status = "🔴"
		}
		pidStr := "-"
		if alive {
			pidStr = fmt.Sprintf("%d", *pid)
		}
		mode := "Rule"
		if s.LLMUrl != "" {
			mode = "LLM"
		}
		lf := s.Logfile
		if len(lf) > 42 {
			lf = lf[:39] + "…"
		}
		iv := fmt.Sprintf("%ds", s.Interval)
		fmt.Printf("%-*s  %-42s  %-6s  %-7s  %-9s  %-8s\n", nameW, sname, lf, status, pidStr, iv, mode)
	}
	return nil
}

func handleStart(cmd *cobra.Command, args []string) error {
	name := args[0]
	cfg := LoadConfig()
	session, exists := cfg.Sessions[name]
	if !exists {
		return fmt.Errorf("✗ Session %q not found", name)
	}
	if session.Pid != nil && IsAlive(*session.Pid) {
		fmt.Printf("  Daemon already running (PID %d)\n", *session.Pid)
		return nil
	}
	return StartDaemon(name, session, cfg)
}

func handleStop(cmd *cobra.Command, args []string) error {
	name := args[0]
	cfg := LoadConfig()
	session, exists := cfg.Sessions[name]
	if !exists {
		return fmt.Errorf("✗ Session %q not found", name)
	}
	if session.Pid != nil && IsAlive(*session.Pid) {
		fmt.Printf("  Stopping daemon (PID %d)…\n", *session.Pid)
		StopDaemon(session, cfg)
		fmt.Println("  ✓ Daemon stopped")
	} else {
		fmt.Println("  Daemon not running")
	}
	return nil
}

func handleShow(cmd *cobra.Command, args []string) error {
	name := args[0]
	cfg := LoadConfig()
	s, exists := cfg.Sessions[name]
	if !exists {
		return fmt.Errorf("✗ Session %q not found", name)
	}

	mode := "Rule-based"
	if s.LLMUrl != "" {
		mode = "Smart LLM"
	}
	pid := s.Pid
	alive := pid != nil && IsAlive(*pid)
	activeStatus := "🟢 Yes"
	if !alive {
		activeStatus = "🔴 No"
	}
	pidStr := "-"
	if alive {
		pidStr = fmt.Sprintf("%d", *pid)
	}

	fmt.Printf("Session:  %s\n", name)
	fmt.Printf("  Logfile:     %s\n", s.Logfile)
	fmt.Printf("  Interval:    %d s\n", s.Interval)
	fmt.Printf("  Staleness:   %d min\n", s.StalenessMinutes)
	fmt.Printf("  Mode:        %s\n", mode)
	fmt.Printf("  Active:      %s\n", activeStatus)
	fmt.Printf("  PID:         %s\n", pidStr)
	fmt.Printf("  Created:     %s\n", s.CreatedAt)

	if mode == "Rule-based" {
		pats := s.Patterns
		if len(pats) == 0 {
			fmt.Println("  Patterns:    (none)")
		} else {
			fmt.Printf("  Patterns:    %s\n", strings.Join(pats, ", "))
		}
	} else {
		fmt.Printf("  LLM URL:     %s\n", s.LLMUrl)
		fmt.Printf("  LLM Model:   %s\n", s.LLMModel)
		keyHidden := "(not set)"
		if s.LLMKey != "" {
			if len(s.LLMKey) > 6 {
				keyHidden = s.LLMKey[:6] + "…"
			} else {
				keyHidden = s.LLMKey + "…"
			}
		}
		fmt.Printf("  LLM Key:     %s\n", keyHidden)
		fmt.Printf("  Instruction: %s\n", s.LLMInstruction)
	}
	return nil
}

func handleDaemon(cmd *cobra.Command, args []string) error {
	name := args[0]
	cfg := LoadConfig()
	session, exists := cfg.Sessions[name]
	if !exists {
		daemonLog("[%s] Session not found in config", name)
		return fmt.Errorf("session %q not found", name)
	}
	token := cfg.BarkToken
	if token == "" {
		daemonLog("[%s] No Bark token configured", name)
		return fmt.Errorf("no Bark token configured")
	}

	if session.LLMUrl != "" {
		LLMDaemon(name, session, token)
	} else {
		RuleBasedDaemon(name, session, token)
	}
	return nil
}
