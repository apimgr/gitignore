// Package mode implements application mode detection and configuration.
// It provides Production, Development, and Debug modes with different settings for
// logging, debugging, error handling, caching, and profiling.
package mode

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/apimgr/gitignore/src/config"
)

// Mode represents the application execution mode
type Mode string

const (
	// Production mode: optimized for production use with security and performance
	Production Mode = "production"

	// Development mode: optimized for development with debugging and verbose output
	Development Mode = "development"

	// Debug mode is explicit and defaults the independent debug flag on.
	Debug Mode = "debug"
)

var (
	// current holds the current application mode
	current Mode = Production

	// debug holds the independent debug-flag state (--debug / DEBUG=true).
	// Debug is tracked independently of mode: mode and debug are two
	// independent axes producing four operational states (see AI.md PART 6).
	debug                bool
	blockProfileRate     int
	mutexProfileFraction int

	// mu protects concurrent access to current mode and debug
	mu sync.RWMutex
)

// Get returns the current application mode
func Get() Mode {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

// Set sets the application mode.
// "debug" selects the distinct Debug mode and defaults the independent debug
// flag on; an explicit SetDebug/--debug flag or DEBUG env var still wins.
func Set(mode string) error {
	normalized := strings.ToLower(strings.TrimSpace(mode))

	parsed, err := ParseMode(normalized)
	if err != nil {
		return err
	}

	mu.Lock()
	current = parsed
	mu.Unlock()

	if normalized == "debug" {
		SetDebug(true)
	}

	return nil
}

// ParseMode parses a mode string and returns the corresponding Mode constant.
// Accepts: "dev", "development", "prod", "production", and "debug"
// (case-insensitive). Debug is a distinct mode that also defaults its flag on.
func ParseMode(s string) (Mode, error) {
	s = strings.ToLower(strings.TrimSpace(s))

	switch s {
	case "dev", "development":
		return Development, nil
	case "debug":
		return Debug, nil
	case "prod", "production":
		return Production, nil
	default:
		return "", fmt.Errorf("invalid mode: %q (must be one of: dev, development, prod, production, debug)", s)
	}
}

// IsAppModeDev reports whether development defaults apply (Development or Debug).
func IsAppModeDev() bool {
	current := Get()
	return current == Development || current == Debug
}

// IsAppModeProd returns true if the current mode is Production
func IsAppModeProd() bool {
	return Get() == Production
}

// IsDebugEnabled returns true if the independent debug flag is enabled
// (--debug CLI flag, DEBUG=true env var, or the "debug" mode alias).
// Debug is tracked independently of mode: mode and debug are two
// independent axes producing four operational states (see AI.md PART 6).
func IsDebugEnabled() bool {
	mu.RLock()
	defer mu.RUnlock()
	return debug
}

// SetDebug sets the independent debug flag. It does not change the
// application mode. Debug affects verbosity and diagnostics ONLY — it
// never disables authentication or security checks, in any mode.
func SetDebug(enabled bool) {
	mu.Lock()
	debug = enabled
	blockRate, mutexFraction := blockProfileRate, mutexProfileFraction
	mu.Unlock()
	applyProfiling(enabled, blockRate, mutexFraction)
}

// SetProfilingRates configures runtime profiling rates. Rates are applied only
// while debug is enabled; disabling debug always turns both profiles off.
func SetProfilingRates(blockRate, mutexFraction int) {
	if blockRate < 0 {
		blockRate = 0
	}
	if mutexFraction < 0 {
		mutexFraction = 0
	}
	mu.Lock()
	blockProfileRate, mutexProfileFraction = blockRate, mutexFraction
	enabled := debug
	mu.Unlock()
	applyProfiling(enabled, blockRate, mutexFraction)
}

func applyProfiling(enabled bool, blockRate, mutexFraction int) {
	if !enabled {
		blockRate, mutexFraction = 0, 0
	}
	runtime.SetBlockProfileRate(blockRate)
	runtime.SetMutexProfileFraction(mutexFraction)
}

// Init initializes the mode based on environment variables.
// This should be called before CLI flag parsing so flags can override it.
func Init() {
	if modeEnv := os.Getenv("MODE"); modeEnv != "" {
		if err := Set(modeEnv); err != nil {
			// If invalid mode in env var, log warning but keep default
			fmt.Fprintf(os.Stderr, "Warning: %v, using default: %s\n", err, Production)
		}
	}
}

// InitDebug initializes the independent debug flag from the DEBUG
// environment variable. This should be called after Init (so the
// "debug" mode alias is applied first) and before CLI flag parsing so
// --debug can still override it. An explicitly set DEBUG env var
// (truthy OR falsy) always wins over the "debug" mode alias —
// MODE=debug DEBUG=false runs development mode with debug off.
func InitDebug() {
	v, set := os.LookupEnv("DEBUG")
	if !set || v == "" {
		return
	}

	parsed, err := config.ParseBool(v, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: invalid DEBUG value: %q, ignoring\n", v)
		return
	}

	SetDebug(parsed)
}

// GetErrorDetail returns error details based on the current mode.
// In development mode, returns full error details with stack traces.
// In production mode, returns generic error message without internal details.
func GetErrorDetail(err error) string {
	if err == nil {
		return ""
	}

	if IsAppModeDev() {
		// In development, return full error details
		return fmt.Sprintf("%+v", err)
	}

	// In production, return generic error message
	return "An internal error occurred. Please try again later."
}

// ShouldShowDebugEndpoints returns true if debug endpoints should be enabled.
// Debug endpoints include /debug/pprof/* and /debug/vars.
// These are gated by the independent debug flag (--debug/DEBUG=true) in
// BOTH production and development mode — development mode alone does
// NOT enable them (see AI.md PART 6).
func ShouldShowDebugEndpoints() bool {
	return IsDebugEnabled()
}

// ShouldCacheTemplates returns true if templates should be cached.
// Development: false (reload templates on each request)
// Production: true (cache compiled templates)
func ShouldCacheTemplates() bool {
	return IsAppModeProd()
}

// ShouldCacheStaticFiles returns true if static files should be cached.
// Development: false (reload static files on each request)
// Production: true (cache static files in memory)
func ShouldCacheStaticFiles() bool {
	return IsAppModeProd()
}

// ShouldEnableAutoReload returns true if auto-reload should be enabled.
// Development: true (watch for file changes and reload)
// Production: false (no auto-reload)
func ShouldEnableAutoReload() bool {
	return IsAppModeDev()
}

// ShouldEnableProfiling returns true if profiling endpoints should be enabled.
// Gated by the independent debug flag (--debug/DEBUG=true), not by mode
// alone — pprof endpoints stay disabled in development mode until debug
// is explicitly enabled (see AI.md PART 6).
func ShouldEnableProfiling() bool {
	return IsDebugEnabled()
}

// GetPanicRecoveryMode returns the panic recovery behavior.
// Development: "verbose" (full stack trace in response)
// Production: "graceful" (log error, return 500, continue)
func GetPanicRecoveryMode() string {
	if IsAppModeDev() {
		return "verbose"
	}
	return "graceful"
}

// String returns the string representation of the mode
func (m Mode) String() string {
	return string(m)
}
