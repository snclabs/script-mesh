package store

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/snclabs/script-mesh/internal/mesh"
)

func TestUpdateIsSerializedAndPersistent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "m")
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := st.Update(func(m *mesh.Mesh) error {
				_, _, err := m.Teach("count", []mesh.TaughtStep{{Script: "echo tick"}}, false, time.Now())
				return err
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	m, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	var it *mesh.Intent
	for _, x := range m.Intents {
		it = x
	}
	if it == nil || it.Candidate(mesh.Start, "").Seen != 20 {
		t.Fatalf("20 concurrent updates were not all kept: %+v", it)
	}
	if !it.Next(mesh.Start, "").Trusted || m.PromoteAfter != 2 {
		t.Fatal("promotion or configuration lost on reload")
	}
}

func TestConfigAndRuns(t *testing.T) {
	st, _ := Open(t.TempDir())
	if c, err := st.Config(); err != nil || c.PromoteAfter != 2 || c.MaxSteps != 50 {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	os.WriteFile(filepath.Join(st.Dir, "scriptmesh.json"), []byte(`{"promote_after": 0}`), 0o600)
	if _, err := st.Config(); err == nil {
		t.Fatal("promote_after 0 accepted")
	}
	os.WriteFile(filepath.Join(st.Dir, "scriptmesh.json"), []byte(`{"promote_after": 1, "shell": ["bash", "-lc"]}`), 0o600)
	if c, _ := st.Config(); c.PromoteAfter != 1 || c.Shell[0] != "bash" {
		t.Fatalf("%+v", c)
	}
	if err := st.SaveRun("../escape", 1); err == nil {
		t.Fatal("a run id with a path was accepted")
	}
	if err := st.SaveRun("r_0123456789ab", map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	var v map[string]int
	if err := st.LoadRun("r_0123456789ab", &v); err != nil || v["a"] != 1 {
		t.Fatal(err)
	}
	st.DeleteRun("r_0123456789ab")
	if err := st.LoadRun("r_0123456789ab", &v); err == nil {
		t.Fatal("deleted run still loads")
	}
}
