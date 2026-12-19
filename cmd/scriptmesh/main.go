// Command scriptmesh is the pipeline map an AI shares its shell work with.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/snclabs/script-mesh/internal/mcp"
	"github.com/snclabs/script-mesh/internal/mesh"
	"github.com/snclabs/script-mesh/internal/session"
	"github.com/snclabs/script-mesh/internal/store"
)

// Set at build time with -ldflags "-X main.version=...".
var version = "0.2.0"

const usage = `scriptmesh - a map of the script pipelines an AI runs, replayed without the AI

For an AI (Model Context Protocol, over standard input and output):
  scriptmesh mcp                       serve the map to an AI client

By hand or from a script (the same steps the AI takes):
  scriptmesh run "REQUEST" [--yes] [--same-as INTENT] [--param k=v]...
                                       run what the map knows; says where it ends
  scriptmesh exec RUN -- SCRIPT        run a script as the next step of a run
  scriptmesh continue RUN [--yes]      let the map go on from where the run stands
  scriptmesh finish RUN [--failed] [--tokens N]
                                       end the run and add it to the map

The map:
  scriptmesh explain "REQUEST"         what would run, branch by branch, and where the AI takes over
  scriptmesh graph [--intent ID] [--format mermaid|text]
  scriptmesh intents                   the kinds of request the map knows
  scriptmesh stats                     runs and tokens saved
  scriptmesh teach "REQUEST" [--trust] -- SCRIPT [-- SCRIPT]...
                                       store a pipeline outright
  scriptmesh forget INTENT
  scriptmesh init                      write scriptmesh.json with the defaults
  scriptmesh version

The map lives in --dir (default: $SCRIPTMESH_HOME, else ./.scriptmesh).
Exit codes of run and continue: 0 done, 3 the AI must continue, 4 blocked, 1 error.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	code, err := dispatch(os.Args[1], os.Args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "scriptmesh:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// split separates the arguments before the first "--" from the scripts
// after it (each further "--" starts another script).
func split(args []string) (before []string, scripts []string) {
	i := 0
	for ; i < len(args) && args[i] != "--"; i++ {
		before = append(before, args[i])
	}
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			scripts = append(scripts, strings.Join(cur, " "))
			cur = nil
		}
	}
	for i++; i < len(args); i++ {
		if args[i] == "--" {
			flush()
			continue
		}
		cur = append(cur, args[i])
	}
	flush()
	return
}

// positional moves flags after positional arguments in front, so that
// `scriptmesh run "x" --yes` works.
func positional(fs *flag.FlagSet, args []string, boolFlags ...string) []string {
	isBool := map[string]bool{}
	for _, b := range boolFlags {
		isBool["--"+b], isBool["-"+b] = true, true
	}
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && !isBool[a] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	fs.Parse(flags)
	return pos
}

func open(dir string) (*store.Store, *session.Service, error) {
	if dir == "" {
		dir = os.Getenv("SCRIPTMESH_HOME")
	}
	if dir == "" {
		dir = ".scriptmesh"
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	st, err := store.Open(abs)
	if err != nil {
		return nil, nil, err
	}
	svc, err := session.New(st)
	return st, svc, err
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

// show prints a report for a person.
func show(w io.Writer, r *session.Report) {
	for _, s := range r.Ran {
		mark := "ok  "
		if s.Exit != 0 {
			mark = fmt.Sprintf("x %-2d", s.Exit)
		}
		fmt.Fprintf(w, "[%-10s] %s $ %s  (%d ms)\n", s.By, mark, s.Script, s.Ms)
		if out := strings.TrimSpace(s.Output); out != "" {
			for _, line := range strings.Split(out, "\n") {
				fmt.Fprintln(w, "             | "+line)
			}
		}
	}
	fmt.Fprintf(w, "status: %s", r.Status)
	if r.RunID != "" && r.Status != session.StatusDone {
		fmt.Fprintf(w, "  run: %s", r.RunID)
	}
	if r.Template != "" {
		fmt.Fprintf(w, "  intent: %s \"%s\"", r.Intent, r.Template)
	}
	fmt.Fprintln(w)
	if r.Blocked != "" {
		fmt.Fprintln(w, "blocked script: "+r.Blocked)
	}
	if l := r.Learned; l != nil {
		if l.Generalized != "" {
			fmt.Fprintf(w, "learned: \"%s\" and this request are the same kind of request: \"%s\"\n", l.Generalized, l.Template)
		}
		if l.AliasAdded {
			fmt.Fprintln(w, "learned: this wording means the same request")
		}
		if len(l.NewNodes) > 0 {
			fmt.Fprintf(w, "learned: %d new step(s) on the map\n", len(l.NewNodes))
		}
		if len(l.Promoted) > 0 {
			fmt.Fprintf(w, "learned: %d step(s) are now run without the AI\n", len(l.Promoted))
		}
		if l.Saved > 0 {
			fmt.Fprintf(w, "saved: about %d tokens against an AI run of this request\n", l.Saved)
		}
	}
	fmt.Fprintln(w, "next: "+r.Next)
}

func exitCode(r *session.Report) int {
	switch r.Status {
	case session.StatusDone, session.StatusActive, session.StatusReady:
		return 0
	case session.StatusBlocked:
		return 4
	}
	return 3
}

func dispatch(cmd string, args []string) (int, error) {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	dir := fs.String("dir", "", "directory of the map (default $SCRIPTMESH_HOME or ./.scriptmesh)")
	asJSON := fs.Bool("json", false, "print JSON")
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	out := func(r *session.Report, err error) (int, error) {
		if err != nil {
			return 1, err
		}
		if *asJSON {
			printJSON(r)
		} else {
			show(os.Stdout, r)
		}
		return exitCode(r), nil
	}

	switch cmd {
	case "version", "--version", "-v":
		fmt.Println("scriptmesh " + version)
		return 0, nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0, nil

	case "init":
		fs.Parse(args)
		st, _, err := open(*dir)
		if err != nil {
			return 1, err
		}
		if _, err := os.Stat(filepath.Join(st.Dir, "scriptmesh.json")); err == nil {
			return 1, errors.New("scriptmesh.json already exists in " + st.Dir)
		}
		if err := st.WriteConfig(store.DefaultConfig()); err != nil {
			return 1, err
		}
		fmt.Println("wrote " + filepath.Join(st.Dir, "scriptmesh.json"))
		return 0, nil

	case "mcp":
		fs.Parse(args)
		_, svc, err := open(*dir)
		if err != nil {
			return 1, err
		}
		return 0, mcp.New(svc, version).Serve(ctx, os.Stdin, os.Stdout)

	case "run":
		yes := fs.Bool("yes", false, "allow scripts that look destructive")
		sameAs := fs.String("same-as", "", "the intent this request means")
		var params multi
		fs.Var(&params, "param", "slot value k=v for --same-as (repeatable)")
		pos := positional(fs, args, "yes", "json")
		if len(pos) != 1 {
			return 2, errors.New(`usage: scriptmesh run "REQUEST"`)
		}
		_, svc, err := open(*dir)
		if err != nil {
			return 1, err
		}
		o := session.BeginOptions{SameAs: *sameAs, AllowDestructive: *yes, Params: map[string]string{}}
		for _, p := range params {
			k, v, _ := strings.Cut(p, "=")
			o.Params[k] = v
		}
		return out(svc.Begin(ctx, pos[0], o))

	case "continue":
		yes := fs.Bool("yes", false, "allow scripts that look destructive")
		pos := positional(fs, args, "yes", "json")
		if len(pos) != 1 {
			return 2, errors.New("usage: scriptmesh continue RUN")
		}
		_, svc, err := open(*dir)
		if err != nil {
			return 1, err
		}
		return out(svc.Continue(ctx, pos[0], *yes))

	case "exec":
		before, scripts := split(args)
		yes := fs.Bool("yes", false, "allow a script that looks destructive")
		name := fs.String("name", "", "short label for the step")
		pos := positional(fs, before, "yes", "json")
		if len(pos) != 1 || len(scripts) != 1 {
			return 2, errors.New("usage: scriptmesh exec RUN -- SCRIPT")
		}
		_, svc, err := open(*dir)
		if err != nil {
			return 1, err
		}
		return out(svc.Exec(ctx, pos[0], scripts[0], *name, nil, *yes))

	case "finish":
		failed := fs.Bool("failed", false, "the request was not carried out: change nothing")
		tokens := fs.Int64("tokens", 0, "tokens the AI spent on this request")
		pos := positional(fs, args, "failed", "json")
		if len(pos) != 1 {
			return 2, errors.New("usage: scriptmesh finish RUN")
		}
		_, svc, err := open(*dir)
		if err != nil {
			return 1, err
		}
		return out(svc.Finish(pos[0], !*failed, *tokens))

	case "explain":
		pos := positional(fs, args, "json")
		if len(pos) != 1 {
			return 2, errors.New(`usage: scriptmesh explain "REQUEST"`)
		}
		st, svc, err := open(*dir)
		if err != nil {
			return 1, err
		}
		plan, err := svc.Explain(pos[0])
		if err != nil {
			return 1, err
		}
		if *asJSON {
			printJSON(plan)
			return 0, nil
		}
		if !plan.Known {
			fmt.Println(plan.Note)
			return 0, nil
		}
		m, _ := st.Load()
		fmt.Print(m.Text(m.Intents[plan.Intent], plan.Params))
		fmt.Println(plan.Note)
		return 0, nil

	case "graph":
		intent := fs.String("intent", "", "only this intent")
		format := fs.String("format", "mermaid", "mermaid or text")
		fs.Parse(args)
		st, _, err := open(*dir)
		if err != nil {
			return 1, err
		}
		m, err := st.Load()
		if err != nil {
			return 1, err
		}
		var only *mesh.Intent
		if *intent != "" {
			if only = m.Intents[*intent]; only == nil {
				return 1, fmt.Errorf("no intent %s", *intent)
			}
		}
		if *format == "text" {
			for _, it := range sorted(m) {
				if only == nil || only == it {
					fmt.Print(m.Text(it, nil))
				}
			}
			return 0, nil
		}
		fmt.Print(m.Mermaid(only, nil))
		return 0, nil

	case "intents":
		fs.Parse(args)
		st, _, err := open(*dir)
		if err != nil {
			return 1, err
		}
		m, err := st.Load()
		if err != nil {
			return 1, err
		}
		for _, it := range sorted(m) {
			p := m.PlanFor(it, nil)
			state := "learning"
			if p.Complete {
				state = "runs alone"
			}
			fmt.Printf("%s  %-11s  %2d steps  ai %d  shared %d  alone %d  \"%s\"\n", it.ID, state, len(p.Steps), it.AIRuns, it.Assisted, it.Replays, p.Template)
		}
		return 0, nil

	case "stats":
		fs.Parse(args)
		st, _, err := open(*dir)
		if err != nil {
			return 1, err
		}
		m, err := st.Load()
		if err != nil {
			return 1, err
		}
		s := m.Stats()
		if *asJSON {
			printJSON(s)
			return 0, nil
		}
		fmt.Printf("map:   %d intents, %d steps (%d shared by several pipelines), %d of %d edges trusted\n", s.Intents, s.Nodes, s.SharedNodes, s.Trusted, s.Edges)
		fmt.Printf("runs:  %d by the AI, %d shared, %d by ScriptMesh alone\n", s.AIRuns, s.Assisted, s.Replays)
		fmt.Printf("steps: %d decided by the AI, %d run by ScriptMesh from the map\n", s.StepsByAI, s.StepsByMesh)
		fmt.Printf("tokens: %d spent, about %d saved\n", s.SpentTokens, s.SavedTokens)
		return 0, nil

	case "teach":
		before, scripts := split(args)
		trust := fs.Bool("trust", false, "run it without the AI from now on")
		pos := positional(fs, before, "trust", "json")
		if len(pos) != 1 || len(scripts) == 0 {
			return 2, errors.New(`usage: scriptmesh teach "REQUEST" [--trust] -- SCRIPT [-- SCRIPT]...`)
		}
		st, _, err := open(*dir)
		if err != nil {
			return 1, err
		}
		var steps []mesh.TaughtStep
		for _, s := range scripts {
			steps = append(steps, mesh.TaughtStep{Script: s})
		}
		return 0, st.Update(func(m *mesh.Mesh) error {
			it, _, err := m.Teach(pos[0], steps, *trust, time.Now())
			if err == nil {
				fmt.Print(m.Text(it, nil))
			}
			return err
		})

	case "forget":
		pos := positional(fs, args, "json")
		if len(pos) != 1 {
			return 2, errors.New("usage: scriptmesh forget INTENT")
		}
		st, _, err := open(*dir)
		if err != nil {
			return 1, err
		}
		found := false
		if err := st.Update(func(m *mesh.Mesh) error { found = m.Forget(pos[0]); return nil }); err != nil {
			return 1, err
		}
		if !found {
			return 1, fmt.Errorf("no intent %s", pos[0])
		}
		fmt.Println("forgotten")
		return 0, nil
	}
	fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
	return 2, nil
}

func sorted(m *mesh.Mesh) []*mesh.Intent {
	out := make([]*mesh.Intent, 0, len(m.Intents))
	for _, it := range m.Intents {
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		return mesh.TemplateString(out[i].Template) < mesh.TemplateString(out[j].Template)
	})
	return out
}
