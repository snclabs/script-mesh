package session

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/snclabs/script-mesh/internal/mesh"
)

func update(t *testing.T, s *Service, fn func(m *mesh.Mesh) error) {
	t.Helper()
	if err := s.Store.Update(fn); err != nil {
		t.Fatal(err)
	}
}

func touch(t *testing.T, s *Service, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.Runner.Dir, name), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// A pipeline may loop: check, repair, check again. When the repair does
// not help, ScriptMesh does not go round until max_steps: it hands over.
func TestLoopThatGetsNowhereIsHandedOver(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	loop := func(repair string) *Service {
		s := svc(t)
		update(t, s, func(m *mesh.Mesh) error {
			it, ids, err := m.Teach("wait for the service", []mesh.TaughtStep{{Script: "test -f ready", Name: "check"}}, true, time.Now())
			if err != nil {
				return err
			}
			_, err = m.Extend(it.ID, ids[0], "exit:1", []mesh.TaughtStep{{Script: repair, Name: "repair"}}, ids[0], true, time.Now())
			return err
		})
		return s
	}
	// The repair works: failed, repaired, checked again, done.
	s := loop("touch ready")
	r, err := s.Begin(ctx, "wait for the service", BeginOptions{})
	if err != nil || r.Status != StatusDone || by(r) != "scriptmesh,scriptmesh,scriptmesh" {
		t.Fatalf("a loop that ends: %+v %v", r, err)
	}
	// The repair does not work.
	s = loop("echo nudge >> log")
	r, err = s.Begin(ctx, "wait for the service", BeginOptions{})
	if err != nil || r.Status != StatusHandoff || len(r.Ran) != 2*s.Config.MaxRepeats || !strings.Contains(r.Next, "loop") {
		t.Fatalf("a loop that does not end: %d steps, %+v %v", len(r.Ran), r, err)
	}
	// Calling again does not start it again.
	if c, _ := s.Continue(ctx, r.RunID, false); c.Status != StatusHandoff || len(c.Ran) != 0 {
		t.Fatalf("continue went round again: %+v", c)
	}
	if f, err := s.Finish(r.RunID, false, 0); err != nil || !strings.Contains(f.Next, "not successful") {
		t.Fatalf("finish: %+v %v", f, err)
	}
}

func fileHas(t *testing.T, s *Service, name, text string) bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.Store.Dir, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Contains(string(b), text)
}

// What looks like a secret is not given back to the AI, not kept in the
// run, and not kept in the map or the log.
func TestSecretsStayOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	s := svc(t)
	touch(t, s, "settings", "name=shop\ndb_password=hunter2secret\n")
	r, _ := s.Begin(ctx, "show the settings", BeginOptions{})
	x, err := s.Exec(ctx, r.RunID, "cat settings", "", nil, false)
	if err != nil || strings.Contains(x.Ran[0].Output, "hunter2secret") || !strings.Contains(x.Ran[0].Output, "name=shop") || !strings.Contains(x.Ran[0].Output, "[redacted]") {
		t.Fatalf("output: %+v %v", x, err)
	}
	if fileHas(t, s, filepath.Join("pending", r.RunID+".json"), "hunter2secret") {
		t.Fatal("the run in progress keeps the secret")
	}
	rec, _ := s.Record(r.RunID, []Recorded{{Script: "env | grep TOKEN", Output: "API_TOKEN=abcd1234efgh5678"}})
	if strings.Contains(rec.Ran[0].Output, "abcd1234efgh5678") {
		t.Fatal("a reported output keeps the secret")
	}
	if f, err := s.Finish(r.RunID, true, 0); err != nil || !f.Learned.NewIntent {
		t.Fatalf("a run whose outputs had secrets is still learned: %+v %v", f, err)
	}
	// A script with a secret written into it: run, but not remembered.
	r, _ = s.Begin(ctx, "call the api", BeginOptions{})
	x, err = s.Exec(ctx, r.RunID, "echo calling # token=zyxw9876vuts5432", "", nil, false)
	if err != nil || x.Ran[0].Exit != 0 || strings.Contains(x.Ran[0].Script, "zyxw9876vuts5432") {
		t.Fatalf("exec: %+v %v", x, err)
	}
	f, err := s.Finish(r.RunID, true, 0)
	if err != nil || !strings.Contains(f.Next, "Not added") {
		t.Fatalf("finish: %+v %v", f, err)
	}
	m, _ := s.Store.Load()
	if it, _, _ := m.Match("call the api"); it != nil {
		t.Fatal("a script with a secret was remembered")
	}
	for _, name := range []string{"mesh.json", "runs.jsonl"} {
		if fileHas(t, s, name, "hunter2secret") || fileHas(t, s, name, "abcd1234efgh5678") || fileHas(t, s, name, "zyxw9876vuts5432") {
			t.Fatalf("%s keeps a secret", name)
		}
		st, err := os.Stat(filepath.Join(s.Store.Dir, name))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: mode %v %v", name, st.Mode().Perm(), err)
		}
	}
	if st, _ := os.Stat(filepath.Join(s.Store.Dir, "pending")); st.Mode().Perm() != 0o700 {
		t.Fatalf("pending: mode %v", st.Mode().Perm())
	}
}

// ScriptMesh learned how to repair one failure. A different failure of the
// same step, with the same exit code, goes to the AI.
func TestAnotherFailureGoesToTheAI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	s := svc(t)
	fetch := `if [ -f locked ]; then echo "error: lock held by pid $(cat locked)" >&2; exit 1; fi; if [ -f full ]; then echo "error: no space left on device" >&2; exit 1; fi; echo fetched`
	update(t, s, func(m *mesh.Mesh) error {
		_, _, err := m.Teach("refresh the data", []mesh.TaughtStep{{Script: fetch, Name: "fetch"}, {Script: "echo merged", Name: "merge"}}, true, time.Now())
		return err
	})
	for i, pid := range []string{"4411", "97"} {
		touch(t, s, "locked", pid)
		r, err := s.Begin(ctx, "refresh the data", BeginOptions{})
		if err != nil || r.Status != StatusHandoff || len(r.Ran) != 1 || !strings.HasPrefix(r.Ran[0].Cond, "exit:1:~") {
			t.Fatalf("run %d: %+v %v", i, r, err)
		}
		if _, err := s.Exec(ctx, r.RunID, "mv locked unlocked", "release the lock", nil, false); err != nil {
			t.Fatal(err)
		}
		x, _ := s.Exec(ctx, r.RunID, fetch, "", nil, false)
		if x.Status != StatusReady {
			t.Fatalf("run %d: after fetching again the map knows the rest: %+v", i, x)
		}
		if c, _ := s.Continue(ctx, r.RunID, false); c.Status != StatusDone {
			t.Fatalf("run %d: %+v", i, c)
		}
	}
	// The same failure, another pid: repaired by ScriptMesh alone.
	touch(t, s, "locked", "20031")
	r, _ := s.Begin(ctx, "refresh the data", BeginOptions{})
	if r.Status != StatusDone || by(r) != "scriptmesh,scriptmesh,scriptmesh,scriptmesh" {
		t.Fatalf("the learned repair was not replayed: %+v", r)
	}
	// Another failure: not repaired the same way.
	touch(t, s, "full", "")
	r, _ = s.Begin(ctx, "refresh the data", BeginOptions{})
	if r.Status != StatusHandoff || len(r.Ran) != 1 || !strings.Contains(r.Ran[0].Output, "no space left") {
		t.Fatalf("another failure took the lock repair: %+v", r)
	}
	found := false
	for _, st := range r.Plan.Steps {
		for _, br := range st.Branches {
			found = found || strings.Contains(br.Meaning, "lock held by pid N")
		}
	}
	if !found {
		t.Fatalf("the layout does not say what the branch is for: %+v", r.Plan.Steps)
	}
}

// ci is a stand-in for a project's tools; what it does depends on files.
const ci = `#!/bin/sh
case "$1" in
pull) if [ -f conflict ]; then echo "CONFLICT (content): Merge conflict in go.sum"; exit 1; fi; echo "Already up to date." ;;
rebase) mv conflict resolved; echo "rebased" ;;
install|test|build|image) echo "$1 $2 ok" ;;
rollout) echo "rollout $2 -> $3" ;;
health) if [ -f unhealthy ]; then echo "health check failed: $2 on $3 answers 503"; exit 1; fi; echo "healthy" ;;
rollback) mv unhealthy recovered; echo "rolled back $2 on $3" ;;
notify) echo "told the team about $2" ;;
esac
`

// Three kinds of request do the same work first (pull, install, test) and
// then part: one is done, one builds, one builds and deploys. A conflict
// is repaired the same way in all three; a failed health check, met in the
// deploy pipeline only, becomes a branch of that pipeline.
func TestSharedWorkThenDifferentWork(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	s := svc(t)
	touch(t, s, "ci", ci)
	trunk := []mesh.TaughtStep{{Script: "./ci pull", Name: "git pull", Checks: []mesh.Check{{Label: "conflict", Pattern: "CONFLICT"}}},
		{Script: "./ci install {{svc}}", Name: "install"}, {Script: "./ci test {{svc}}", Name: "test"}}
	more := func(steps ...mesh.TaughtStep) []mesh.TaughtStep {
		return append(append([]mesh.TaughtStep{}, trunk...), steps...)
	}
	build := mesh.TaughtStep{Script: "./ci build {{svc}}", Name: "build"}
	update(t, s, func(m *mesh.Mesh) error {
		now := time.Now()
		for req, steps := range map[string][]mesh.TaughtStep{
			"test {svc}":  trunk,
			"build {svc}": more(build),
			"deploy {svc} to {env}": more(build, mesh.TaughtStep{Script: "./ci image {{svc}}", Name: "image"},
				mesh.TaughtStep{Script: "./ci rollout {{svc}} {{env}}", Name: "roll out"}, mesh.TaughtStep{Script: "./ci health {{svc}} {{env}}", Name: "health check"}),
		} {
			it, ids, err := m.Teach(req, steps, true, now)
			if err != nil {
				return err
			}
			if _, err := m.Extend(it.ID, ids[0], "exit:1:conflict", []mesh.TaughtStep{{Script: "./ci rebase", Name: "rebase"}}, ids[1], true, now); err != nil {
				return err
			}
		}
		return nil
	})
	done := func(req string, steps int) *Report {
		t.Helper()
		r, err := s.Begin(ctx, req, BeginOptions{})
		if err != nil || r.Status != StatusDone || len(r.Ran) != steps || strings.Contains(by(r), "ai") {
			t.Fatalf("%s: %d steps, %+v %v", req, len(r.Ran), r, err)
		}
		return r
	}
	done("test api", 3)
	done("build web", 4)
	if r := done("deploy api to staging", 7); !strings.Contains(r.Ran[5].Output, "rollout api -> staging") {
		t.Fatalf("slots: %+v", r.Ran[5])
	}
	// The same branch in the shared work, whichever request meets it.
	touch(t, s, "conflict", "")
	if r := done("build api", 5); r.Ran[0].Cond != "exit:1:conflict" || r.Ran[1].Name != "rebase" {
		t.Fatalf("conflict: %+v", r.Ran)
	}
	touch(t, s, "conflict", "")
	done("test web", 4)
	// A new situation at the end of one pipeline: the AI handles it twice.
	for i, svcName := range []string{"api", "web"} {
		touch(t, s, "unhealthy", "")
		r, err := s.Begin(ctx, "deploy "+svcName+" to prod", BeginOptions{})
		if err != nil || r.Status != StatusHandoff || len(r.Ran) != 7 {
			t.Fatalf("run %d: %+v %v", i, r, err)
		}
		s.Exec(ctx, r.RunID, "./ci rollback "+svcName+" prod", "roll back", nil, false)
		s.Exec(ctx, r.RunID, "./ci notify "+svcName, "tell the team", nil, false)
		if f, err := s.Finish(r.RunID, true, 900); err != nil || f.Learned.Mode != "assisted" {
			t.Fatalf("finish %d: %+v %v", i, f, err)
		}
	}
	// Now it is a branch of the deploy pipeline, for any service.
	touch(t, s, "unhealthy", "")
	r := done("deploy billing to prod", 9)
	if r.Ran[7].Script != "./ci rollback billing prod" || r.Ran[8].Script != "./ci notify billing" {
		t.Fatalf("the branch: %+v", r.Ran[7:])
	}
	// The other pipelines did not get it, and the map is one mesh.
	m, _ := s.Store.Load()
	if st := m.Stats(); st.Intents != 3 || st.Nodes != 10 || st.SharedNodes != 5 || st.StepsByMesh < 40 || st.StepsByAI != 4 {
		t.Fatalf("stats: %+v", st)
	}
	g := m.Mermaid(nil, nil)
	if strings.Count(g, `["git pull"]`) != 1 || strings.Count(g, `["roll back"]`) != 1 || !strings.Contains(g, "①") || !strings.Contains(g, "health check failed: V on V answers N") {
		t.Fatalf("drawing:\n%s", g)
	}
}

// Runs that were started and never finished do not pile up.
func TestAbandonedRunsAreRemoved(t *testing.T) {
	s := svc(t)
	old, _ := s.Begin(ctx, "something nobody finished", BeginOptions{})
	p := filepath.Join(s.Store.Dir, "pending", old.RunID+".json")
	longAgo := time.Now().Add(-AbandonedAfter - time.Hour)
	if err := os.Chtimes(p, longAgo, longAgo); err != nil {
		t.Fatal(err)
	}
	fresh, _ := s.Begin(ctx, "something in progress", BeginOptions{})
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("the abandoned run was kept")
	}
	if _, err := s.Exec(ctx, fresh.RunID, "echo still here", "", nil, false); err != nil {
		t.Fatalf("a run in progress was removed: %v", err)
	}
}
