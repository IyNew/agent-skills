package main

import (
	"bufio"
	"crypto/md5"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// StartDaemon spawns a child daemon process for the given session.
func StartDaemon(name string, session *Session, cfg *Config) error {
	selfPath, err := os.Executable()
	if err != nil {
		selfPath = os.Args[0]
	}

	logFile, err := os.OpenFile(GetDaemonLogPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("failed to open daemon log: %w", err)
	}

	cmd := exec.Command(selfPath, "--config", GetConfigPath(), "daemon", name)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("failed to start daemon: %w", err)
	}

	pid := cmd.Process.Pid
	session.Pid = &pid
	session.Active = true
	_ = SaveConfig(cfg)

	daemonLog("[%s] Daemon started (PID %d)", name, cmd.Process.Pid)
	return nil
}

// StopDaemon stops the daemon process for the given session.
func StopDaemon(session *Session, cfg *Config) error {
	if session.Pid != nil && IsAlive(*session.Pid) {
		KillProcess(*session.Pid)
	}
	session.Pid = nil
	session.Active = false
	_ = SaveConfig(cfg)
	return nil
}

// RuleBasedDaemon runs the rule-based monitoring loop forever (until killed or staleness pause).
func RuleBasedDaemon(name string, session *Session, token string) {
	logfile := session.Logfile
	interval := session.Interval
	if interval <= 0 {
		interval = DEFAULT_INTERVAL
	}
	staleness := session.StalenessMinutes
	if staleness <= 0 {
		staleness = DEFAULT_STALENESS
	}
	patterns := session.Patterns
	if len(patterns) == 0 {
		patterns = DEFAULT_PATTERNS
	}

	// Compile regexes
	var regexes []*regexp.Regexp
	for _, p := range patterns {
		re, err := regexp.Compile("(?i)" + p)
		if err != nil {
			daemonLog("[%s] Invalid pattern %q: %s", name, p, err)
			continue
		}
		regexes = append(regexes, re)
	}
	var finishedRegexes []*regexp.Regexp
	for _, p := range DEFAULT_FINISHED {
		re, err := regexp.Compile("(?i)" + p)
		if err == nil {
			finishedRegexes = append(finishedRegexes, re)
		}
	}

	var filePos int64
	notifiedHashes := make(map[string]struct{})
	stalenessNotified := false
	finishedNotified := false

	// SIGTERM channel for graceful exit
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)

	daemonLog("[%s] Daemon started (rule-based) — interval=%ds staleness=%dmin patterns=%v",
		name, interval, staleness, patterns)
	SendBark(token, fmt.Sprintf("\U0001f7e2 Watchdog started: %s", name),
		fmt.Sprintf("Monitoring %s every %ds", logfile, interval))
	daemonLog("[%s] Startup notification sent", name)

	for {
		select {
		case <-sigCh:
			daemonLog("[%s] Daemon received signal, exiting", name)
			return
		default:
		}

		// --- staleness check ---
		func() {
			info, err := os.Stat(logfile)
			if err != nil {
				daemonLog("[%s] Cannot stat logfile: %s", name, err)
				return
			}
			age := time.Since(info.ModTime()).Minutes()
			if age > float64(staleness) && !stalenessNotified {
				title := fmt.Sprintf("\u23f8\ufe0f Paused: %s", name)
				body := fmt.Sprintf("Log file not modified in %.1f minutes (threshold: %d min)", age, staleness)
				SendBark(token, title, body)
				daemonLog("[%s] Staleness pause triggered: %s", name, body)
				PauseSession(name)
				// We need to exit without using signal
				go func() { sigCh <- syscall.SIGTERM }()
			} else if age <= float64(staleness) {
				stalenessNotified = false
			}
		}()

		// --- read new lines ---
		var newLines []string
		func() {
			f, err := os.Open(logfile)
			if err != nil {
				daemonLog("[%s] Cannot read logfile: %s", name, err)
				return
			}
			defer f.Close()

			// Detect truncation
			curPos, _ := f.Seek(0, 1) // current position
			if curPos > 0 && curPos < filePos {
				daemonLog("[%s] Log truncated/rotated, resetting position", name)
				filePos = 0
			}

			f.Seek(filePos, 0)
			reader := bufio.NewReader(f)
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					break
				}
				newLines = append(newLines, line)
			}
			filePos, _ = f.Seek(0, 1)
		}()

		// --- match lines ---
		for _, line := range newLines {
			raw := trimLineEnd(line)
			hash := fmt.Sprintf("%x", md5.Sum([]byte(raw)))
			if _, seen := notifiedHashes[hash]; seen {
				continue
			}

			matched := false

			// finished patterns (notify once)
			if !finishedNotified {
				for _, fr := range finishedRegexes {
					if fr.MatchString(raw) {
						title := fmt.Sprintf("\u2705 Finished: %s", name)
						SendBark(token, title, truncateStr(raw, 200))
						daemonLog("[%s] Finished notification: %s", name, truncateStr(raw, 200))
						finishedNotified = true
						matched = true
						break
					}
				}
				if matched {
					notifiedHashes[hash] = struct{}{}
					continue
				}
			}

			// error patterns
			for _, r := range regexes {
				if r.MatchString(raw) {
					title := fmt.Sprintf("\u26a0\ufe0f Alert: %s", name)
					SendBark(token, title, truncateStr(raw, 200))
					daemonLog("[%s] Alert: %s", name, truncateStr(raw, 200))
					notifiedHashes[hash] = struct{}{}
					break
				}
			}
		}

		// cap dedup set
		if len(notifiedHashes) > 10000 {
			newSet := make(map[string]struct{})
			count := 0
			for k := range notifiedHashes {
				if count >= 5000 {
					break
				}
				newSet[k] = struct{}{}
				count++
			}
			notifiedHashes = newSet
		}

		time.Sleep(time.Duration(interval) * time.Second)
	}
}

// LLMDaemon runs the LLM-powered monitoring loop forever (until killed or staleness pause).
func LLMDaemon(name string, session *Session, token string) {
	logfile := session.Logfile
	interval := session.Interval
	if interval <= 0 {
		interval = DEFAULT_INTERVAL
	}
	staleness := session.StalenessMinutes
	if staleness <= 0 {
		staleness = DEFAULT_STALENESS
	}
	llmURL := session.LLMUrl
	llmModel := session.LLMModel
	llmKey := session.LLMKey
	llmInstruction := session.LLMInstruction
	if llmInstruction == "" {
		llmInstruction = "Notify me of any issues in the logs."
	}

	var filePos int64
	stalenessNotified := false

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)

	modelStr := llmModel
	if modelStr == "" {
		modelStr = "(not set)"
	}
	daemonLog("[%s] Daemon started (LLM mode) — interval=%ds staleness=%dmin model=%s", name, interval, staleness, modelStr)
	SendBark(token, fmt.Sprintf("\U0001f7e2 Watchdog started: %s", name), fmt.Sprintf("Monitoring %s every %ds", logfile, interval))
	daemonLog("[%s] Startup notification sent", name)

	for {
		select {
		case <-sigCh:
			daemonLog("[%s] Daemon received signal, exiting", name)
			return
		default:
		}

		// staleness check
		func() {
			info, err := os.Stat(logfile)
			if err != nil {
				daemonLog("[%s] Cannot stat logfile: %s", name, err)
				return
			}
			age := time.Since(info.ModTime()).Minutes()
			if age > float64(staleness) && !stalenessNotified {
				title := fmt.Sprintf("\u23f8\ufe0f Paused: %s", name)
				body := fmt.Sprintf("Log file not modified in %.1f minutes (threshold: %d min)", age, staleness)
				SendBark(token, title, body)
				daemonLog("[%s] Staleness pause triggered: %s", name, body)
				PauseSession(name)
				go func() { sigCh <- syscall.SIGTERM }()
			} else if age <= float64(staleness) {
				stalenessNotified = false
			}
		}()

		// read new lines
		var newLines []string
		func() {
			f, err := os.Open(logfile)
			if err != nil {
				daemonLog("[%s] Cannot read logfile: %s", name, err)
				return
			}
			defer f.Close()
			curPos, _ := f.Seek(0, 1)
			if curPos > 0 && curPos < filePos {
				daemonLog("[%s] Log truncated/rotated, resetting position", name)
				filePos = 0
			}
			f.Seek(filePos, 0)
			reader := bufio.NewReader(f)
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					break
				}
				newLines = append(newLines, line)
			}
			filePos, _ = f.Seek(0, 1)
		}()

		// LLM analysis
		if len(newLines) > 0 {
			start := 0
			if len(newLines) > 50 {
				start = len(newLines) - 50
			}
			context := strings.TrimSpace(strings.Join(newLines[start:], ""))
			if context != "" {
				decision, err := CallLLM(llmURL, llmModel, llmKey, llmInstruction, context)
				if err != nil {
					daemonLog("[%s] LLM call failed: %s", name, err)
				} else if decision.Decision == "notify" {
					llmTitle := decision.Title
					if llmTitle == "" {
						llmTitle = "LLM Alert: " + name
					}
					llmReason := decision.Reason
					if llmReason == "" {
						llmReason = truncateStr(context, 200)
					}
					SendBark(token, llmTitle, llmReason)
					daemonLog("[%s] LLM notified: %s — %s", name, llmTitle, truncateStr(llmReason, 150))
				} else {
					reason := decision.Reason
					if reason == "" {
						reason = "no reason"
					}
					daemonLog("[%s] LLM ignored: %s", name, truncateStr(reason, 100))
				}
			}
		}

		time.Sleep(time.Duration(interval) * time.Second)
	}
}

// trimLineEnd removes trailing \n and \r from a line.
func trimLineEnd(s string) string {
	if len(s) > 0 && s[len(s)-1] == '\n' {
		s = s[:len(s)-1]
	}
	if len(s) > 0 && s[len(s)-1] == '\r' {
		s = s[:len(s)-1]
	}
	return s
}

// truncateStr truncates a string to maxLen characters.
func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
