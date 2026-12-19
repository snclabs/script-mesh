// Package store keeps the map, the configuration, the runs in progress and
// the log of finished runs in one directory:
//
//	scriptmesh.json   configuration
//	mesh.json         the pipeline map
//	pending/<id>.json runs in progress (shared between the AI and ScriptMesh)
//	runs.jsonl        one line per finished run
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/snclabs/script-mesh/internal/mesh"
)

// Config is scriptmesh.json.
type Config struct {
	// PromoteAfter is how often a step must be seen in the same place before
	// ScriptMesh runs it by itself.
	PromoteAfter int `json:"promote_after"`
	// MaxSteps bounds one run (pipelines may loop).
	MaxSteps int `json:"max_steps"`
	// MaxRepeats is how often one run may run the same script before
	// ScriptMesh stops replaying and hands over: a pipeline that keeps
	// coming back to the same step is not getting anywhere.
	MaxRepeats int `json:"max_repeats"`
	// StepTimeoutSeconds stops a script that runs too long.
	StepTimeoutSeconds int `json:"step_timeout_seconds"`
	// Shell runs the scripts, e.g. ["bash", "-lc"]. Empty: sh -c (cmd /C on Windows).
	Shell []string `json:"shell"`
	// WorkDir is where scripts run. Empty: where scriptmesh was started.
	WorkDir string `json:"work_dir"`
	// AllowDestructive lets the map run scripts that look destructive
	// without asking each time.
	AllowDestructive bool `json:"allow_destructive"`
}

// DefaultConfig returns the defaults.
func DefaultConfig() Config {
	return Config{PromoteAfter: 2, MaxSteps: 50, MaxRepeats: 3, StepTimeoutSeconds: 600}
}

// Store is one directory.
type Store struct{ Dir string }

// Open returns the store in dir, creating the directory.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "pending"), 0o700); err != nil {
		return nil, err
	}
	// The files hold scripts and their outputs: for the owner only.
	os.Chmod(filepath.Join(dir, "pending"), 0o700)
	for _, f := range []string{"mesh.json", "runs.jsonl"} {
		os.Chmod(filepath.Join(dir, f), 0o600)
	}
	return &Store{Dir: dir}, nil
}

func (s *Store) path(name string) string { return filepath.Join(s.Dir, name) }

// Config reads scriptmesh.json, or the defaults when there is none.
func (s *Store) Config() (Config, error) {
	c := DefaultConfig()
	b, err := os.ReadFile(s.path("scriptmesh.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("scriptmesh.json: %w", err)
	}
	if c.PromoteAfter < 1 {
		return c, errors.New("scriptmesh.json: promote_after must be at least 1")
	}
	if c.MaxSteps < 1 {
		c.MaxSteps = 50
	}
	if c.MaxRepeats < 1 {
		c.MaxRepeats = 3
	}
	return c, nil
}

// WriteConfig writes scriptmesh.json.
func (s *Store) WriteConfig(c Config) error { return writeJSON(s.path("scriptmesh.json"), c) }

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads the map.
func (s *Store) Load() (*mesh.Mesh, error) {
	c, err := s.Config()
	if err != nil {
		return nil, err
	}
	m := mesh.New()
	b, err := os.ReadFile(s.path("mesh.json"))
	if err == nil {
		if err := json.Unmarshal(b, m); err != nil {
			return nil, fmt.Errorf("mesh.json: %w", err)
		}
		if m.Version > mesh.FormatVersion {
			return nil, fmt.Errorf("mesh.json has format %d; this build reads up to %d", m.Version, mesh.FormatVersion)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if m.Nodes == nil {
		m.Nodes = map[string]*mesh.Node{}
	}
	if m.Intents == nil {
		m.Intents = map[string]*mesh.Intent{}
	}
	if m.Aliases == nil {
		m.Aliases = map[string]mesh.Alias{}
	}
	m.PromoteAfter = c.PromoteAfter
	return m, nil
}

// lock takes the store's lock file; a lock older than a minute is taken
// over (its holder is gone).
func (s *Store) lock() (func(), error) {
	p := s.path("mesh.lock")
	for i := 0; ; i++ {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(p) }, nil
		}
		if st, serr := os.Stat(p); serr == nil && time.Since(st.ModTime()) > time.Minute {
			os.Remove(p)
			continue
		}
		if i > 400 {
			return nil, errors.New("the map is locked by another scriptmesh process")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Update loads the map, lets fn change it, and saves it, under the lock.
func (s *Store) Update(fn func(*mesh.Mesh) error) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m, err := s.Load()
	if err != nil {
		return err
	}
	if err := fn(m); err != nil {
		return err
	}
	m.Version = mesh.FormatVersion
	return writeJSON(s.path("mesh.json"), m)
}

var runID = regexp.MustCompile(`^r_[0-9a-f]{8,32}$`)

// SaveRun stores a run in progress.
func (s *Store) SaveRun(id string, v any) error {
	if !runID.MatchString(id) {
		return fmt.Errorf("bad run id %q", id)
	}
	return writeJSON(filepath.Join(s.Dir, "pending", id+".json"), v)
}

// LoadRun reads a run in progress.
func (s *Store) LoadRun(id string, v any) error {
	if !runID.MatchString(id) {
		return fmt.Errorf("bad run id %q", id)
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, "pending", id+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no run %s in progress (it may be finished)", id)
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// DeleteRun removes a run in progress.
func (s *Store) DeleteRun(id string) {
	if runID.MatchString(id) {
		os.Remove(filepath.Join(s.Dir, "pending", id+".json"))
	}
}

// PruneRuns removes runs in progress that nobody touched for maxAge: runs
// that were started and never finished.
func (s *Store) PruneRuns(maxAge time.Duration) int {
	entries, err := os.ReadDir(filepath.Join(s.Dir, "pending"))
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || time.Since(info.ModTime()) < maxAge {
			continue
		}
		if os.Remove(filepath.Join(s.Dir, "pending", e.Name())) == nil {
			n++
		}
	}
	return n
}

// AppendTrace adds a finished run to runs.jsonl.
func (s *Store) AppendTrace(tr *mesh.Trace) error {
	b, err := json.Marshal(tr)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.path("runs.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	f.Chmod(0o600) // a log written by an earlier version may be readable by others
	_, err = f.Write(append(b, '\n'))
	return err
}
