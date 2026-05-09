package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Config represents the watchdog configuration stored in .watchdogrc
type Config struct {
	BarkToken string              `json:"bark_token"`
	Sessions  map[string]*Session `json:"sessions"`
}

// Session represents a single watchdog monitoring session
type Session struct {
	Logfile          string   `json:"logfile"`
	Interval         int      `json:"interval"`
	StalenessMinutes int      `json:"staleness_minutes"`
	Pid              *int     `json:"pid"`
	Active           bool     `json:"active"`
	CreatedAt        string   `json:"created_at"`
	LLMUrl           string   `json:"llm_url"`
	LLMModel         string   `json:"llm_model"`
	LLMKey           string   `json:"llm_key"`
	LLMInstruction   string   `json:"llm_instruction"`
	Patterns         []string `json:"patterns"`
}

// Default constants
var (
	DEFAULT_PATTERNS  = []string{"ERROR", "FATAL", "Exception", "Traceback", "FAILED", "CRITICAL"}
	DEFAULT_FINISHED  = []string{"finished", "completed", "SUCCESS", "DONE"}
	DEFAULT_INTERVAL   = 30
	DEFAULT_STALENESS  = 5 // minutes
)

// Config path singleton (matching Python's _CONFIG_PATH)
var configPath string
var configPathSet bool

// ResolveConfig resolves the config file path using 4-level precedence.
// 1. --config arg (non-empty)
// 2. WATCHDOG_CONFIG env var
// 3. ./.watchdogrc in current directory (if exists)
// 4. ~/.watchdog/sessions.json (fallback)
func ResolveConfig(configArg string) {
	if configPathSet {
		return
	}
	var resolved string

	if configArg != "" {
		resolved, _ = filepath.Abs(configArg)
	} else if env := os.Getenv("WATCHDOG_CONFIG"); env != "" {
		resolved, _ = filepath.Abs(env)
	} else {
		cwd, _ := os.Getwd()
		local := filepath.Join(cwd, ".watchdogrc")
		if _, err := os.Stat(local); err == nil {
			resolved = local
		} else {
			home, _ := os.UserHomeDir()
			resolved = filepath.Join(home, ".watchdog", "sessions.json")
		}
	}

	if resolved != "" {
		os.MkdirAll(filepath.Dir(resolved), 0755)
		configPath = resolved
		configPathSet = true
	}
}

// GetConfigPath returns the resolved config file path.
func GetConfigPath() string {
	if !configPathSet {
		ResolveConfig("")
	}
	return configPath
}

// GetDaemonLogPath returns the path to the daemon log file (sibling of config).
func GetDaemonLogPath() string {
	return filepath.Join(filepath.Dir(GetConfigPath()), "watchdog-daemon.log")
}

// LoadConfig reads the config file. Returns a default config on any error.
func LoadConfig() *Config {
	path := GetConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return &Config{BarkToken: "", Sessions: make(map[string]*Session)}
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return &Config{BarkToken: "", Sessions: make(map[string]*Session)}
	}
	if cfg.Sessions == nil {
		cfg.Sessions = make(map[string]*Session)
	}
	return &cfg
}

// SaveConfig atomically writes the config file (tmp + rename).
func SaveConfig(cfg *Config) error {
	path := GetConfigPath()
	os.MkdirAll(filepath.Dir(path), 0755)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0644); err != nil {
		return fmt.Errorf("write tmp config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename config: %w", err)
	}
	return nil
}

// PauseSession marks a session as inactive (pid=nil, active=false) and saves.
func PauseSession(name string) {
	cfg := LoadConfig()
	if s, ok := cfg.Sessions[name]; ok {
		s.Pid = nil
		s.Active = false
		SaveConfig(cfg)
		daemonLog("[%s] Session paused (staleness)", name)
	} else {
		daemonLog("[%s] Session already absent (staleness)", name)
	}
}

// IsAlive checks whether a process with the given PID is running.
func IsAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil
}

// KillProcess terminates a process gracefully (SIGTERM), then forcefully (SIGKILL).
func KillProcess(pid int) bool {
	if !IsAlive(pid) {
		return true
	}
	syscall.Kill(pid, syscall.SIGTERM)
	for range 50 {
		time.Sleep(100 * time.Millisecond)
		if !IsAlive(pid) {
			return true
		}
	}
	syscall.Kill(pid, syscall.SIGKILL)
	return true
}

// daemonLog appends a timestamped message to the daemon log file.
func daemonLog(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	ts := time.Now().Format("2006-01-02 15:04:05")
	f, err := os.OpenFile(GetDaemonLogPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return // nowhere to log the logging failure
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] %s\n", ts, msg)
}
