package mesh

import (
	"strings"
	"testing"
	"time"
)

func ok(scripts ...string) []Step {
	var out []Step
	for _, s := range scripts {
		out = append(out, Step{Script: s, Exit: 0, Source: "ai", Cond: "exit:0"})
	}
	return out
}

func run(m *Mesh, request string, tokens int64, steps []Step) *Learned {
	tr := &Trace{Request: request, Steps: steps, Finished: true, Tokens: tokens}
	if it, p, _ := m.Match(request); it != nil {
		tr.IntentID, tr.Params = it.ID, p
	}
	return m.Learn(tr)
}

// path follows the trusted edges when every step succeeds.
func path(m *Mesh, request string) (scripts []string, complete bool) {
	it, params, _ := m.Match(request)
	if it == nil {
		return nil, false
	}
	cur, cond := Start, ""
	for i := 0; i < 50; i++ {
		e := it.Next(cur, cond)
		if e == nil {
			return scripts, false
		}
		if e.To == End {
			return scripts, true
		}
		scripts = append(scripts, Render(m.Nodes[e.To].Script, params))
		cur, cond = e.To, "exit:0"
	}
	return scripts, false
}

func TestTokenize(t *testing.T) {
	got := Tokenize(`  Deploy "my app"  to   staging!  `)
	if strings.Join(got, "|") != "Deploy|my app|to|staging" {
		t.Fatalf("%q", got)
	}
	if Key("Deploy API to Staging.") != Key("deploy api   to staging") {
		t.Fatal("keys should ignore case, spacing and final punctuation")
	}
}

// A pipeline is replayed only after it was seen promote_after times.
func TestPromotion(t *testing.T) {
	m := New()
	steps := []string{"git pull", "make build", "make test"}
	l := run(m, "build and test", 900, ok(steps...))
	if !l.NewIntent || len(l.NewNodes) != 3 || len(l.Promoted) != 0 {
		t.Fatalf("first run: %+v", l)
	}
	if _, complete := path(m, "build and test"); complete {
		t.Fatal("replayable after one sighting")
	}
	l = run(m, "Build and test.", 880, ok(steps...))
	if len(l.Promoted) != 4 || len(l.NewNodes) != 0 {
		t.Fatalf("second run should promote 4 edges: %+v", l)
	}
	got, complete := path(m, "build and test")
	if !complete || strings.Join(got, ";") != strings.Join(steps, ";") {
		t.Fatalf("path %v complete=%v", got, complete)
	}
	// A replayed run is accounted against the average AI run.
	tr := &Trace{Request: "build and test", Finished: true}
	it, _, _ := m.Match(tr.Request)
	tr.IntentID = it.ID
	for _, s := range steps {
		tr.Steps = append(tr.Steps, Step{Script: s, Source: "replay", Cond: "exit:0"})
	}
	if l := m.Learn(tr); l.Mode != "replay" || l.Saved != 890 || it.Replays != 1 {
		t.Fatalf("replay accounting: %+v", l)
	}
}

// Two requests that differ in words which show in the scripts prove a
// template; a third value is then replayed without ever having been seen.
func TestTemplateIsProven(t *testing.T) {
	m := New()
	a := []string{"kubectl -n staging set image deploy/api api=registry/api:latest", "kubectl -n staging rollout status deploy/api"}
	run(m, "deploy api to staging", 1000, ok(a...))
	run(m, "deploy api to staging", 1000, ok(a...))
	if _, _, _ = m.Match("deploy web to prod"); len(m.Intents) != 1 {
		t.Fatal("setup")
	}
	if it, _, _ := m.Match("deploy web to prod"); it != nil {
		t.Fatal("an unseen request matched before any proof")
	}
	b := []string{"kubectl -n prod set image deploy/web web=registry/web:latest", "kubectl -n prod rollout status deploy/web"}
	l := run(m, "deploy web to prod", 1000, ok(b...))
	if l.Generalized == "" || l.Template != "deploy {p1} to {p2}" {
		t.Fatalf("no template proven: %+v", l)
	}
	if len(m.Intents) != 1 {
		t.Fatalf("%d intents, want the one template", len(m.Intents))
	}
	got, complete := path(m, "deploy billing to qa")
	want := "kubectl -n qa set image deploy/billing billing=registry/billing:latest;kubectl -n qa rollout status deploy/billing"
	if !complete || strings.Join(got, ";") != want {
		t.Fatalf("third value: %v complete=%v", got, complete)
	}
	// The first request still works.
	if got, complete := path(m, "deploy api to staging"); !complete || got[0] != a[0] {
		t.Fatalf("original request after generalizing: %v", got)
	}
	// A value that could change the meaning of a script is not replayed.
	if it, _, unsafe := m.Match("deploy api;rm to staging"); it != nil || !unsafe {
		t.Fatal("an unsafe value matched")
	}
}

// Different scripts are no proof: the second request becomes its own intent.
func TestNoProofNoTemplate(t *testing.T) {
	m := New()
	run(m, "restart api", 500, ok("systemctl restart api"))
	run(m, "restart api", 500, ok("systemctl restart api"))
	l := run(m, "restart cache", 500, ok("redis-cli flushall", "systemctl restart redis"))
	if l.Generalized != "" || !l.NewIntent || len(m.Intents) != 2 {
		t.Fatalf("%+v intents=%d", l, len(m.Intents))
	}
	if got, _ := path(m, "restart api"); len(got) != 1 || got[0] != "systemctl restart api" {
		t.Fatalf("restart api changed: %v", got)
	}
}

// Other wording, same work: an alias, not a template.
func TestAliasIsProven(t *testing.T) {
	m := New()
	run(m, "run the tests", 400, ok("make test"))
	run(m, "run the tests", 400, ok("make test"))
	l := run(m, "run all tests", 400, ok("make test"))
	if !l.AliasAdded || len(m.Intents) != 1 {
		t.Fatalf("%+v", l)
	}
	if _, complete := path(m, "Run all tests!"); !complete {
		t.Fatal("alias not replayable")
	}
	if it, _, _ := m.Match("run some tests"); it != nil {
		t.Fatal("an alias must not turn a word into a wildcard")
	}
}

// A failure the AI handled becomes a conditional branch of the pipeline.
func TestConditionalBranch(t *testing.T) {
	m := New()
	good := ok("git pull", "make build")
	run(m, "update and build", 700, good)
	run(m, "update and build", 700, good)
	recover := func() []Step {
		return []Step{
			{Script: "git pull", Exit: 1, Output: "CONFLICT (content): merge conflict in go.sum", Source: "replay",
				Checks: []Check{{Label: "conflict", Pattern: "CONFLICT"}}, Cond: "exit:1:conflict"},
			{Script: "git checkout --theirs go.sum && git commit -am merge", Source: "ai", Cond: "exit:0"},
			{Script: "make build", Source: "replay", Cond: "exit:0"},
		}
	}
	it, _, _ := m.Match("update and build")
	pull := NodeID("git pull")
	if it.Next(pull, "exit:1:conflict") != nil {
		t.Fatal("branch known before it was seen")
	}
	for i := 0; i < 2; i++ {
		tr := &Trace{Request: "update and build", IntentID: it.ID, Steps: recover(), Finished: true, Tokens: 300}
		if l := m.Learn(tr); l.Mode != "assisted" {
			t.Fatalf("mode %s", l.Mode)
		}
	}
	e := it.Next(pull, "exit:1:conflict")
	if e == nil || m.Nodes[e.To].Script != "git checkout --theirs go.sum && git commit -am merge" {
		t.Fatalf("conflict branch not learned: %+v", e)
	}
	if e := it.Next(pull, "exit:0"); e == nil || m.Nodes[e.To].Script != "make build" {
		t.Fatal("the normal branch was lost")
	}
	if Classify(m.Nodes[pull].Checks, 1, "CONFLICT in x", nil) != "exit:1:conflict" {
		t.Fatal("check not kept on the node")
	}
	// Another failure with the same exit code is another condition.
	if other := Classify(m.Nodes[pull].Checks, 1, "network down", nil); !strings.HasPrefix(other, "exit:1:~") || it.Next(pull, other) != nil {
		t.Fatalf("another failure took the conflict branch: %s", other)
	}
	// The shared node "make build" has one identity.
	if m.Stats().Nodes != 3 {
		t.Fatalf("%d nodes", m.Stats().Nodes)
	}
	plan := m.PlanFor(it, nil)
	if !plan.Complete || len(plan.MainPath) != 2 || !strings.Contains(plan.Diagram, "conflict") {
		t.Fatalf("plan: %+v", plan)
	}
}

// Two pipelines that use the same script share its node.
func TestSharedNodes(t *testing.T) {
	m := New()
	for i := 0; i < 2; i++ {
		run(m, "build", 100, ok("npm ci", "npm run build"))
		run(m, "test", 100, ok("npm ci", "npm test"))
	}
	st := m.Stats()
	if st.Nodes != 3 || st.SharedNodes != 1 || st.Intents != 2 {
		t.Fatalf("%+v", st)
	}
	if got, _ := path(m, "test"); strings.Join(got, ";") != "npm ci;npm test" {
		t.Fatalf("%v", got)
	}
	if !m.Forget(m.sortedIntents()[0].ID) || m.Stats().Intents != 1 || m.Stats().Nodes != 2 {
		t.Fatalf("forget: %+v", m.Stats())
	}
}

// An unfinished run teaches no pipeline.
func TestUnfinishedRunsTeachNothing(t *testing.T) {
	m := New()
	tr := &Trace{Request: "risky thing", Steps: ok("step one"), Finished: false}
	if l := m.Learn(tr); l.Intent != "" || len(m.Intents) != 0 || len(m.Nodes) != 0 {
		t.Fatalf("%+v", l)
	}
}

// The AI can store a pipeline outright, as a template, and add what follows
// a step under a condition.
func TestTeachAndExtend(t *testing.T) {
	m := New()
	it, ids, err := m.Teach("release {service} {version}", []TaughtStep{
		{Script: "git tag {{service}}-{{version}}", Name: "tag"},
		{Script: "make -C {{service}} publish VERSION={{version}}", Name: "publish", Checks: []Check{{Label: "auth", Pattern: "401"}}},
	}, true, time.Time{})
	if err != nil || len(ids) != 2 || TemplateString(it.Template) != "release {service} {version}" {
		t.Fatalf("%v %v", ids, err)
	}
	got, complete := path(m, "release billing 1.4.0")
	if !complete || strings.Join(got, ";") != "git tag billing-1.4.0;make -C billing publish VERSION=1.4.0" {
		t.Fatalf("%v %v", got, complete)
	}
	// What follows a failed publish with an auth error: log in, publish again.
	more, err := m.Extend(it.ID, ids[1], "exit:1:auth", []TaughtStep{{Script: "make login", Name: "login"}}, ids[1], true, time.Time{})
	if err != nil || len(more) != 1 {
		t.Fatal(err)
	}
	if e := it.Next(ids[1], "exit:1:auth"); e == nil || e.To != more[0] {
		t.Fatal("extension not stored")
	}
	if e := it.Next(more[0], "exit:0"); e == nil || e.To != ids[1] {
		t.Fatal("the extension does not rejoin the pipeline")
	}
	// Untrusted teaching counts as one sighting.
	m.Teach("lint", []TaughtStep{{Script: "make lint"}}, false, time.Time{})
	if _, complete := path(m, "lint"); complete {
		t.Fatal("untrusted teaching was replayable at once")
	}
	if _, _, err := m.Teach("x", []TaughtStep{{Script: "a", Checks: []Check{{Label: "bad", Pattern: "("}}}}, true, time.Time{}); err == nil {
		t.Fatal("a broken pattern was accepted")
	}
	if _, err := m.Extend(it.ID, "n_missing", "", nil, End, true, time.Time{}); err == nil {
		t.Fatal("an unknown node was accepted")
	}
}
