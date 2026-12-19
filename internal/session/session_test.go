package session

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/snclabs/script-mesh/internal/mesh"
	"github.com/snclabs/script-mesh/internal/store"
)

func svc(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "mesh"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(st)
	if err != nil {
		t.Fatal(err)
	}
	s.Runner.Dir = t.TempDir()
	return s
}

var ctx = context.Background()

// aiDoes plays the AI: it runs the given scripts through ScriptMesh and
// finishes the run, reporting the tokens it spent.
func aiDoes(t *testing.T, s *Service, runID string, tokens int64, scripts ...string) *Report {
	t.Helper()
	for _, sc := range scripts {
		if _, err := s.Exec(ctx, runID, sc, "", nil, false); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := s.Finish(runID, true, tokens)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func by(r *Report) string {
	var b []string
	for _, s := range r.Ran {
		b = append(b, s.By)
	}
	return strings.Join(b, ",")
}

// The same request three times: the AI does it twice, ScriptMesh the third
// time, alone, and the third run is accounted as tokens saved.
func TestSameRequestIsTakenOver(t *testing.T) {
	s := svc(t)
	req := "build the site"
	r, err := s.Begin(ctx, req, BeginOptions{})
	if err != nil || r.Status != StatusUnknown || len(r.Ran) != 0 {
		t.Fatalf("first: %+v %v", r, err)
	}
	if f := aiDoes(t, s, r.RunID, 1200, "echo fetch", "echo build"); !f.Learned.NewIntent || len(f.Learned.NewNodes) != 2 {
		t.Fatalf("first finish: %+v", f.Learned)
	}
	r, _ = s.Begin(ctx, req, BeginOptions{})
	if r.Status != StatusHandoff || len(r.Ran) != 0 || r.Plan == nil || r.Plan.Complete {
		t.Fatalf("second: seen once, the AI still does it: %+v", r)
	}
	if f := aiDoes(t, s, r.RunID, 1100, "echo fetch", "echo build"); len(f.Learned.Promoted) != 3 {
		t.Fatalf("second finish should promote the pipeline: %+v", f.Learned)
	}
	r, _ = s.Begin(ctx, "Build the site.", BeginOptions{})
	if r.Status != StatusDone || by(r) != "scriptmesh,scriptmesh" || !strings.Contains(r.Ran[1].Output, "build") {
		t.Fatalf("third: %+v", r)
	}
	if r.Learned.Mode != "replay" || r.Learned.Saved != 1150 || r.Plan != nil {
		t.Fatalf("third accounting: %+v", r.Learned)
	}
	if plan, _ := s.Explain(req); !plan.Complete || !strings.Contains(plan.Diagram, "flowchart") {
		t.Fatalf("explain: %+v", plan)
	}
	m, _ := s.Store.Load()
	if st := m.Stats(); st.Replays != 1 || st.AIRuns != 2 || st.SavedTokens != 1150 || st.SpentTokens != 2300 {
		t.Fatalf("stats: %+v", st)
	}
}

// A new value of a proven template is run without the AI and without ever
// having been seen; an unsafe value is not.
func TestTemplateAcrossRuns(t *testing.T) {
	s := svc(t)
	for i := 0; i < 2; i++ {
		r, _ := s.Begin(ctx, "greet alice", BeginOptions{})
		aiDoes(t, s, r.RunID, 300, "echo hello alice")
	}
	r, _ := s.Begin(ctx, "greet bob", BeginOptions{})
	if r.Status != StatusUnknown {
		t.Fatalf("an unseen name before any proof: %s", r.Status)
	}
	if f := aiDoes(t, s, r.RunID, 300, "echo hello bob"); f.Learned.Generalized == "" || f.Template != "greet {p1}" {
		t.Fatalf("no template: %+v", f.Learned)
	}
	r, _ = s.Begin(ctx, "greet carol", BeginOptions{})
	if r.Status != StatusDone || !strings.Contains(r.Ran[0].Output, "hello carol") || r.Params["p1"] != "carol" {
		t.Fatalf("new value: %+v", r)
	}
	r, _ = s.Begin(ctx, "greet x;reboot", BeginOptions{})
	if r.Status != StatusUnknown || !strings.Contains(r.Next, "safely") {
		t.Fatalf("unsafe value: %+v", r)
	}
	// The AI recognizes other wording as the same intent; the wording is remembered.
	if _, err := s.Begin(ctx, "say hello to dave", BeginOptions{SameAs: "i_missing"}); err == nil {
		t.Fatal("same_as with an unknown intent should fail")
	}
	m, _ := s.Store.Load()
	var id string
	for k := range m.Intents {
		id = k
	}
	r, err := s.Begin(ctx, "say hello to dave", BeginOptions{SameAs: id, Params: map[string]string{"p1": "dave"}})
	if err != nil || r.Status != StatusDone || !strings.Contains(r.Ran[0].Output, "hello dave") || !r.Learned.AliasAdded {
		t.Fatalf("same_as: %+v %v", r, err)
	}
	if r, _ = s.Begin(ctx, "say hello to dave", BeginOptions{}); r.Status != StatusDone {
		t.Fatalf("remembered wording: %s", r.Status)
	}
}

// Work is shared: ScriptMesh runs what it knows, hands over at a new
// situation, the AI handles it, and the new branch becomes ScriptMesh's.
func TestNewSituationBecomesABranch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	s := svc(t)
	lock := filepath.Join(s.Runner.Dir, "lock")
	req := "publish the report"
	for i := 0; i < 2; i++ {
		r, _ := s.Begin(ctx, req, BeginOptions{})
		aiDoes(t, s, r.RunID, 900, "test ! -f lock", "echo published")
	}
	if r, _ := s.Begin(ctx, req, BeginOptions{}); r.Status != StatusDone {
		t.Fatalf("normal case: %s", r.Status)
	}
	for i := 0; i < 2; i++ {
		os.WriteFile(lock, nil, 0o600)
		r, _ := s.Begin(ctx, req, BeginOptions{})
		// ScriptMesh ran the check, it failed, and the map has no branch for that.
		if r.Status != StatusHandoff || by(r) != "scriptmesh" || r.Ran[0].Exit != 1 {
			t.Fatalf("round %d: %+v", i, r)
		}
		e, _ := s.Exec(ctx, r.RunID, "mv lock lock.old && echo unlocked", "clear the lock", nil, false)
		if e.Status != StatusActive {
			t.Fatalf("after the AI's new step: %s", e.Status)
		}
		// The AI reports a step it ran itself; from there the map knows the end.
		rec, _ := s.Record(r.RunID, []Recorded{{Script: "echo published", Exit: 0, Output: "published"}})
		if rec.Status != StatusReady {
			t.Fatalf("after rejoining the known step: %s", rec.Status)
		}
		f, _ := s.Finish(r.RunID, true, 250)
		if f.Learned.Mode != "assisted" || f.Learned.Saved != 650 {
			t.Fatalf("assisted run: %+v", f.Learned)
		}
	}
	os.WriteFile(lock, nil, 0o600)
	r, _ := s.Begin(ctx, req, BeginOptions{})
	if r.Status != StatusDone || by(r) != "scriptmesh,scriptmesh,scriptmesh" || !strings.Contains(r.Ran[1].Output, "unlocked") {
		t.Fatalf("the learned branch: %+v", r)
	}
	if _, err := os.Stat(lock); err == nil {
		t.Fatal("the branch did not clear the lock")
	}
	// A different failure is still handed over.
	plan, _ := s.Explain(req)
	if !plan.Complete || len(plan.Steps) != 3 {
		t.Fatalf("plan: %+v", plan)
	}
}

// A script that looks destructive is not run from the map without a go-ahead.
func TestDestructiveNeedsGoAhead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	s := svc(t)
	os.MkdirAll(filepath.Join(s.Runner.Dir, "build"), 0o755)
	err := s.Store.Update(func(m *mesh.Mesh) error {
		_, _, err := m.Teach("clean up", []mesh.TaughtStep{{Script: "rm -rf build"}, {Script: "echo clean"}}, true, s.Now())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := s.Begin(ctx, "clean up", BeginOptions{})
	if r.Status != StatusBlocked || r.Blocked != "rm -rf build" || len(r.Ran) != 0 {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(s.Runner.Dir, "build")); err != nil {
		t.Fatal("the blocked script ran")
	}
	r, _ = s.Continue(ctx, r.RunID, true)
	if r.Status != StatusDone || len(r.Ran) != 2 {
		t.Fatalf("after the go-ahead: %+v", r)
	}
	// The AI's own destructive step is held the same way.
	r, _ = s.Begin(ctx, "wipe the cache", BeginOptions{})
	if e, _ := s.Exec(ctx, r.RunID, "rm -rf cache", "", nil, false); e.Status != StatusBlocked {
		t.Fatalf("%s", e.Status)
	}
}

// A failed run changes nothing; a run cannot be finished twice.
func TestFailedRunsAndRunState(t *testing.T) {
	s := svc(t)
	r, _ := s.Begin(ctx, "try something", BeginOptions{})
	s.Exec(ctx, r.RunID, "echo attempt", "", nil, false)
	if f, err := s.Finish(r.RunID, false, 400); err != nil || f.Learned.Intent != "" {
		t.Fatalf("%+v %v", f, err)
	}
	if m, _ := s.Store.Load(); len(m.Intents) != 0 || len(m.Nodes) != 0 {
		t.Fatal("a failed run changed the map")
	}
	if _, err := s.Finish(r.RunID, true, 0); err == nil {
		t.Fatal("finished twice")
	}
	if _, err := s.Exec(ctx, "r_00000000", "echo x", "", nil, false); err == nil {
		t.Fatal("unknown run accepted")
	}
	if _, err := s.Begin(ctx, "   ", BeginOptions{}); err == nil {
		t.Fatal("empty request accepted")
	}
}
