package mesh

import (
	"strings"
	"testing"
	"time"
)

// One exit code covers many reasons. The same reason is one condition
// whatever names and numbers its message carries; another reason is another
// condition.
func TestFailuresAreToldApart(t *testing.T) {
	a := "hint: see the docs\nerror: pathspec 'feature/login' did not match any file(s) known to git (line 12)"
	a2 := "hint: see the docs\nerror: pathspec 'fix/cart' did not match any file(s) known to git (line 407)"
	b := "fatal: not a git repository (or any of the parent directories): .git"
	if Signature(a, nil) != Signature(a2, nil) {
		t.Fatalf("one reason, two signatures:\n%s\n%s", Signature(a, nil), Signature(a2, nil))
	}
	ca, cb := Classify(nil, 1, a, nil), Classify(nil, 1, b, nil)
	if !strings.HasPrefix(ca, "exit:1:~") || ca != Classify(nil, 1, a2, nil) || ca == cb {
		t.Fatalf("conditions: %s %s", ca, cb)
	}
	if Classify(nil, 0, a, nil) != "exit:0" || Classify(nil, 1, " \n", nil) != "exit:1" {
		t.Fatal("a success, or a failure that says nothing, has no signature")
	}
	// The values of the request are not part of the reason.
	p1, p2 := map[string]string{"p1": "api", "p2": "prod"}, map[string]string{"p1": "web", "p2": "staging"}
	if Classify(nil, 1, "health check failed: api on prod answers 503", p1) != Classify(nil, 1, "health check failed: web on staging answers 500", p2) {
		t.Fatal("the slot values made two failures out of one")
	}
	if Classify(nil, 1, "health check failed: api on prod answers 503", nil) == Classify(nil, 1, "health check failed: web on staging answers 500", nil) {
		t.Fatal("without slots, different names are different failures")
	}
}

// A repair learned for one failure is not replayed for another one, unless
// the AI stored a branch for the exit code as a whole.
func TestRepairIsForItsOwnFailure(t *testing.T) {
	m := New()
	now := time.Now()
	it, ids, err := m.Teach("sync the repo", []TaughtStep{{Script: "git fetch"}, {Script: "git merge"}}, true, now)
	if err != nil {
		t.Fatal(err)
	}
	fetch, merge := ids[0], ids[1]
	gone := "error: cannot lock ref 'refs/remotes/origin/x': unable to resolve reference"
	for i := 0; i < 2; i++ {
		l := m.Learn(&Trace{Request: "sync the repo", IntentID: it.ID, Finished: true, At: now, Steps: []Step{
			{Script: "git fetch", Exit: 1, Output: gone, Source: "replay"},
			{Script: "git remote prune origin", Source: "ai", Cond: "exit:0"},
			{Script: "git fetch", Source: "ai", Cond: "exit:0"},
			{Script: "git merge", Source: "replay", Cond: "exit:0"},
		}})
		if l.Mode != "assisted" {
			t.Fatal(l.Mode)
		}
	}
	cGone := Classify(nil, 1, gone, nil)
	e := it.Next(fetch, cGone)
	if e == nil || m.Nodes[e.To].Script != "git remote prune origin" {
		t.Fatalf("the repair was not learned: %+v", e)
	}
	offline := Classify(nil, 1, "fatal: unable to access 'https://host/r.git/': Could not resolve host", nil)
	if it.Next(fetch, offline) != nil {
		t.Fatal("the repair of one failure was replayed for another")
	}
	// What the signature stands for can be read.
	if !strings.Contains(m.Nodes[fetch].Signals[cGone], "cannot lock ref") {
		t.Fatalf("signals: %v", m.Nodes[fetch].Signals)
	}
	plan := m.PlanFor(it, nil)
	meaning := ""
	for _, s := range plan.Steps {
		for _, br := range s.Branches {
			if br.When == cGone {
				meaning = br.Meaning
			}
		}
	}
	if !strings.Contains(meaning, "cannot lock ref") || !strings.Contains(plan.Diagram, "exit:1 · error: cannot lock ref") {
		t.Fatalf("the branch does not say what it is for: %q\n%s", meaning, plan.Diagram)
	}
	// A branch for the exit code as a whole takes every other failure.
	if _, err := m.Extend(it.ID, fetch, "exit:1", []TaughtStep{{Script: "sleep 5 && git fetch", Name: "wait and retry"}}, merge, true, now); err != nil {
		t.Fatal(err)
	}
	if e := it.Next(fetch, offline); e == nil || m.Nodes[e.To].Name != "wait and retry" {
		t.Fatalf("catch-all not used: %+v", e)
	}
	if e := it.Next(fetch, cGone); e == nil || m.Nodes[e.To].Script != "git remote prune origin" {
		t.Fatal("the catch-all replaced the exact branch")
	}
	// A failure the AI handled once in its own way is still being learned:
	// until that branch is trusted, the catch-all takes it.
	disk := "error: no space left on device"
	m.Learn(&Trace{Request: "sync the repo", IntentID: it.ID, Finished: true, At: now, Steps: []Step{
		{Script: "git fetch", Exit: 1, Output: disk, Source: "replay"},
		{Script: "git gc", Source: "ai", Cond: "exit:0"},
		{Script: "git merge", Source: "ai", Cond: "exit:0"},
	}})
	if e := it.Next(fetch, Classify(nil, 1, disk, nil)); e == nil || m.Nodes[e.To].Name != "wait and retry" {
		t.Fatalf("a branch seen once hid the catch-all: %+v", e)
	}
	if it.Next(fetch, "exit:128:~abcdef") != nil {
		t.Fatal("the catch-all took another exit code")
	}
	if !strings.Contains(m.PlanFor(it, nil).Diagram, "any other") {
		t.Fatal("the drawing does not show the catch-all")
	}
}

func TestSlotValueCannotClimbOut(t *testing.T) {
	for v, want := range map[string]bool{"api": true, "v1.2.3": true, "src/app.go": true, "user@host": true,
		"../../etc/passwd": false, "a/../b": false, "..": false, "-rf": false, "a;b": false, "$(id)": false, "": false} {
		if SafeValue(v) != want {
			t.Errorf("SafeValue(%q) = %v", v, !want)
		}
	}
}

// "copy main to main" and "copy dev to dev" do not prove that the two words
// are two independent slots: "copy x to y" would run with x twice.
func TestRepeatedWordProvesNothing(t *testing.T) {
	m := New()
	run(m, "copy main to main", 500, ok("git push origin main:main"))
	run(m, "copy main to main", 500, ok("git push origin main:main"))
	run(m, "copy dev to dev", 500, ok("git push origin dev:dev"))
	if it, _, _ := m.Match("copy x to y"); it != nil {
		t.Fatalf("a template was made from a repeated word: %s", TemplateString(it.Template))
	}
	if s, done := path(m, "copy main to main"); !done || len(s) != 1 {
		t.Fatal("the known request was lost")
	}
}

// A continuation seen once and never again is dropped after a while, with
// the step nobody uses any more.
func TestStaleContinuationsAreForgotten(t *testing.T) {
	m := New()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	learn := func(at time.Time, scripts ...string) {
		tr := &Trace{Request: "make the report", Steps: ok(scripts...), Finished: true, At: at}
		if it, p, _ := m.Match(tr.Request); it != nil {
			tr.IntentID, tr.Params = it.ID, p
		}
		m.Learn(tr)
	}
	learn(t0, "echo collect", "echo report-2026-01-01")
	learn(t0.Add(24*time.Hour), "echo collect", "echo report-2026-01-02")
	if len(m.Nodes) != 3 {
		t.Fatalf("%d nodes", len(m.Nodes))
	}
	learn(t0.Add(StaleAfter+48*time.Hour), "echo collect", "echo report-2026-02-02")
	if m.Nodes[NodeID("echo report-2026-01-01")] != nil || m.Nodes[NodeID("echo report-2026-01-02")] != nil {
		t.Fatal("steps seen once, long ago, were kept")
	}
	if m.Nodes[NodeID("echo collect")] == nil || m.Nodes[NodeID("echo report-2026-02-02")] == nil {
		t.Fatal("a step in use was dropped")
	}
	it, _, _ := m.Match("make the report")
	if e := it.Next(Start, ""); e == nil || !e.Trusted {
		t.Fatal("the trusted start was dropped")
	}
}

func TestSecretsAreCutOut(t *testing.T) {
	key := "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----"
	for in, gone := range map[string]string{
		"db_password=hunter2secret":                        "hunter2secret",
		`{"api_key": "abcdef123456"}`:                      "abcdef123456",
		"Authorization: Bearer abc123def456ghi":            "abc123def456ghi",
		"cloning https://deploy:p4ssw0rd@host/repo.git":    "p4ssw0rd",
		"key AKIAIOSFODNN7EXAMPLE in use":                  "AKIAIOSFODNN7EXAMPLE",
		"saved\n" + key + "\ndone":                         "MIIEowIBAAKCAQEA",
		"export GH=ghp_abcdefghijklmnopqrstuvwxyz0123":     "ghp_abcdefghijklmnopqrstuvwxyz0123",
		"SECRET_ACCESS_KEY: 'wJalrXUtnFEMI/K7MDENG/bPxRf'": "wJalrXUtnFEMI",
	} {
		out := Redact(in)
		if strings.Contains(out, gone) || !strings.Contains(out, "[redacted]") {
			t.Errorf("Redact(%q) = %q", in, out)
		}
	}
	for _, plain := range []string{"tokens: 500", "3 passed, 0 failed", "bearer authentication failed", "open http://localhost:8080/health", "password: ok"} {
		if Redact(plain) != plain {
			t.Errorf("Redact changed %q to %q", plain, Redact(plain))
		}
	}
	if out := Redact("name=shop\ndb_password=hunter2secret\nport=5432"); !strings.Contains(out, "name=shop") || !strings.Contains(out, "port=5432") {
		t.Errorf("too much was cut: %q", out)
	}
	for script, want := range map[string]bool{
		`curl -H "Authorization: Bearer abc123def456ghi789" https://api.example/v1`: true,
		`mysql --password=hunter2secret shop`:                                       true,
		`git clone https://deploy:tok3nvalue99@host/r.git`:                          true,
		`kubectl create secret generic db --from-literal=password=abcd1234efgh`:     true,
		`curl -H "Authorization: Bearer $API_TOKEN" https://api.example/v1`:         false,
		`export API_TOKEN=$(cat ~/.token)`:                                          false,
		`PASSWORD="$DB_PASSWORD" ./migrate`:                                         false,
		`git clone https://deploy:$PASS@host/r.git`:                                 false,
		`grep -c token notes.txt`:                                                   false,
		`deploy --token={{p1}}`:                                                     false,
		`echo done`:                                                                 false,
	} {
		if HasSecret(script) != want {
			t.Errorf("HasSecret(%q) = %v", script, !want)
		}
	}
	m := New()
	if _, _, err := m.Teach("call the api", []TaughtStep{{Script: `curl -H "Authorization: Bearer abc123def456ghi789" https://api.example/v1`}}, true, time.Now()); err == nil || strings.Contains(err.Error(), "abc123def456ghi789") {
		t.Fatalf("a script with a secret was stored, or the error repeats it: %v", err)
	}
	if len(m.Intents) != 0 || len(m.Nodes) != 0 {
		t.Fatal("something was kept")
	}
}

func marks(line string) int {
	n := 0
	for _, r := range line {
		if r >= '①' && r <= '⑳' {
			n++
		}
	}
	return n
}

// Several requests do the same work first and then part for different
// work. The shared steps are one node each, and the drawing shows where the
// pipelines part and which goes where.
func TestPipelinesShareWorkThenPart(t *testing.T) {
	m := New()
	now := time.Now()
	trunk := []TaughtStep{{Script: "git pull", Name: "git pull", Checks: []Check{{Label: "conflict", Pattern: "CONFLICT"}}},
		{Script: "npm ci --prefix {{svc}}", Name: "install"}, {Script: "npm test --prefix {{svc}}", Name: "test"}}
	build := TaughtStep{Script: "npm run build --prefix {{svc}}", Name: "build"}
	teach := func(req string, steps ...TaughtStep) (*Intent, []string) {
		it, ids, err := m.Teach(req, steps, true, now)
		if err != nil {
			t.Fatal(err)
		}
		return it, ids
	}
	itTest, ids := teach("test {svc}", trunk...)
	pull, install, test := ids[0], ids[1], ids[2]
	itBuild, ids := teach("build {svc}", append(append([]TaughtStep{}, trunk...), build)...)
	buildID := ids[3]
	itDeploy, ids := teach("deploy {svc} to {env}", append(append([]TaughtStep{}, trunk...), build,
		TaughtStep{Script: "docker build -t {{svc}} {{svc}}", Name: "image"},
		TaughtStep{Script: "kubectl -n {{env}} rollout restart deploy/{{svc}}", Name: "roll out"})...)
	image := ids[4]
	for _, it := range []*Intent{itTest, itBuild, itDeploy} {
		if _, err := m.Extend(it.ID, pull, "exit:1:conflict", []TaughtStep{{Script: "git merge --abort && git pull --rebase", Name: "rebase"}}, install, true, now); err != nil {
			t.Fatal(err)
		}
	}
	st := m.Stats()
	if st.Intents != 3 || st.Nodes != 7 || st.SharedNodes != 5 {
		t.Fatalf("stats: %+v", st)
	}
	// Each request takes its own way out of the shared work.
	for req, want := range map[string]int{"test api": 3, "build api": 4, "deploy api to prod": 6} {
		if s, done := path(m, req); !done || len(s) != want {
			t.Fatalf("%s: %v %v", req, s, done)
		}
	}
	if s, _ := path(m, "deploy web to qa"); s[5] != "kubectl -n qa rollout restart deploy/web" {
		t.Fatalf("slots: %v", s)
	}
	g := m.Mermaid(nil, nil)
	var fromPull, fromTest, fromBuild []string
	for _, line := range strings.Split(g, "\n") {
		switch {
		case strings.HasPrefix(line, "  "+pull+" "):
			fromPull = append(fromPull, line)
		case strings.HasPrefix(line, "  "+test+" "):
			fromTest = append(fromTest, line)
		case strings.HasPrefix(line, "  "+buildID+" "):
			fromBuild = append(fromBuild, line)
		}
	}
	// Shared arrows are drawn once and carry no mark.
	if len(fromPull) != 2 || marks(fromPull[0])+marks(fromPull[1]) != 0 || strings.Count(g, "  "+pull+"[") != 1 {
		t.Fatalf("shared work is not drawn once:\n%s", g)
	}
	// After "test": one pipeline is done, two go on to build.
	if len(fromTest) != 2 {
		t.Fatalf("after test:\n%s", g)
	}
	for _, line := range fromTest {
		switch {
		case strings.Contains(line, "E_"+itTest.ID):
			if marks(line) != 1 {
				t.Fatalf("the end of the test pipeline is not marked: %s", line)
			}
		case strings.HasSuffix(line, " "+buildID):
			if marks(line) != 2 {
				t.Fatalf("the way to build is not marked with two pipelines: %s", line)
			}
		default:
			t.Fatalf("unexpected arrow: %s", line)
		}
	}
	// After "build": one is done, one goes on to the image.
	if len(fromBuild) != 2 || marks(fromBuild[0]) != 1 || marks(fromBuild[1]) != 1 || !strings.Contains(g, " "+image+"\n") {
		t.Fatalf("after build:\n%s", g)
	}
	// One pipeline alone needs no marks.
	if marks(m.Mermaid(itDeploy, nil)) != 0 {
		t.Fatal("marks in a drawing of one pipeline")
	}
}

func TestStepsAreCounted(t *testing.T) {
	m := New()
	run(m, "ship it", 0, ok("echo a", "echo b"))
	run(m, "ship it", 0, ok("echo a", "echo b"))
	it, _, _ := m.Match("ship it")
	m.Learn(&Trace{Request: "ship it", IntentID: it.ID, Finished: true, Steps: []Step{
		{Script: "echo a", Source: "replay", Cond: "exit:0"}, {Script: "echo b", Source: "replay", Cond: "exit:0"}}})
	if st := m.Stats(); st.StepsByAI != 4 || st.StepsByMesh != 2 || st.SavedTokens != 0 {
		t.Fatalf("without reported tokens the steps still count: %+v", st)
	}
}
