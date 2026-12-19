// Package runner executes one script and reports how it ended.
package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sync"
	"time"
)

// Runner runs scripts through a shell.
type Runner struct {
	Shell   []string      // e.g. ["sh", "-c"]; the platform default when empty
	Dir     string        // working directory ("" = the current one)
	Timeout time.Duration // per script (0 = none)
	Env     []string      // added to the environment
}

// Result is how a script ended.
type Result struct {
	Exit     int    `json:"exit"`
	Output   string `json:"output"` // stdout and stderr together, the last part when long
	Ms       int64  `json:"ms"`
	TimedOut bool   `json:"timed_out,omitempty"`
}

// DefaultShell is the shell used when none is configured.
func DefaultShell() []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd", "/C"}
	}
	return []string{"sh", "-c"}
}

// tail keeps the last max bytes written to it.
type tail struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.Write(p)
	if over := t.buf.Len() - 2*t.max; over > 0 {
		t.buf.Next(t.buf.Len() - t.max)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buf.Bytes()
	if len(b) > t.max {
		b = b[len(b)-t.max:]
	}
	return string(bytes.ToValidUTF8(b, []byte("?")))
}

// Run executes script. A script that cannot be started, or that is stopped
// by the timeout, ends with exit code -1.
func (r Runner) Run(ctx context.Context, script string) Result {
	shell := r.Shell
	if len(shell) == 0 {
		shell = DefaultShell()
	}
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, shell[0], append(append([]string{}, shell[1:]...), script)...)
	cmd.Dir = r.Dir
	cmd.Env = append(os.Environ(), r.Env...)
	out := &tail{max: 8 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	start := time.Now()
	err := cmd.Run()
	res := Result{Output: out.String(), Ms: time.Since(start).Milliseconds()}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		res.Exit, res.TimedOut = -1, errors.Is(ctx.Err(), context.DeadlineExceeded)
		res.Output += "\n[scriptmesh] stopped: " + ctx.Err().Error()
	case errors.As(err, &ee):
		res.Exit = ee.ExitCode()
	default:
		res.Exit = -1
		res.Output += "\n[scriptmesh] could not run: " + err.Error()
	}
	return res
}

var destructive = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+(-[a-z]*\s+)*-[a-z]*[rf]`),
	regexp.MustCompile(`(?i)\b(rmdir|del|rd)\s+/s`),
	regexp.MustCompile(`(?i)\bgit\s+(push\s+.*(--force|-f\b)|reset\s+--hard|clean\s+-[a-z]*f)`),
	regexp.MustCompile(`(?i)\bdrop\s+(table|database|schema)\b`),
	regexp.MustCompile(`(?i)\btruncate\s+table\b`),
	regexp.MustCompile(`(?i)\b(mkfs|fdisk|shutdown|reboot|halt)\b`),
	regexp.MustCompile(`(?i)\bdd\s+.*\bof=`),
	regexp.MustCompile(`(?i)\b(kubectl|helm)\s+.*\b(delete|uninstall)\b`),
	regexp.MustCompile(`(?i)\bterraform\s+.*\bdestroy\b`),
	regexp.MustCompile(`(?i)\bdocker\s+.*\b(rm|prune)\b`),
}

// Destructive reports whether a script looks like it deletes or overwrites
// things in a way that is hard to undo. Such a script is not run from the
// map without an explicit go-ahead.
func Destructive(script string) bool {
	for _, re := range destructive {
		if re.MatchString(script) {
			return true
		}
	}
	return false
}
