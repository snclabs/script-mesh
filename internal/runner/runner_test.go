package runner

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	r := Runner{Dir: t.TempDir()}
	if res := r.Run(context.Background(), "echo hello"); res.Exit != 0 || strings.TrimSpace(res.Output) != "hello" {
		t.Fatalf("%+v", res)
	}
	if res := r.Run(context.Background(), "exit 3"); res.Exit != 3 {
		t.Fatalf("exit code: %+v", res)
	}
	bad := Runner{Shell: []string{"no-such-shell-binary", "-c"}}
	if res := bad.Run(context.Background(), "echo x"); res.Exit != -1 || !strings.Contains(res.Output, "could not run") {
		t.Fatalf("missing shell: %+v", res)
	}
}

func TestTimeoutAndLongOutput(t *testing.T) {
	if DefaultShell()[0] != "sh" {
		t.Skip("uses sh scripts")
	}
	r := Runner{Timeout: 300 * time.Millisecond}
	start := time.Now()
	res := r.Run(context.Background(), "sleep 5")
	if res.Exit != -1 || !res.TimedOut || time.Since(start) > 4*time.Second {
		t.Fatalf("timeout: %+v after %s", res, time.Since(start))
	}
	res = Runner{}.Run(context.Background(), "i=0; while [ $i -lt 4000 ]; do echo line-$i; i=$((i+1)); done; echo END-MARK")
	if len(res.Output) > 8<<10 || !strings.HasSuffix(strings.TrimSpace(res.Output), "END-MARK") {
		t.Fatalf("long output: %d bytes, ends %q", len(res.Output), res.Output[max(0, len(res.Output)-20):])
	}
}

func TestDestructive(t *testing.T) {
	for _, s := range []string{"rm -rf build", "rm -r -f x", "git push origin main --force", "git reset --hard HEAD~1", "psql -c 'DROP TABLE users'",
		"kubectl -n prod delete pod x", "terraform destroy -auto-approve", "docker system prune -af", "dd if=/dev/zero of=/dev/sda"} {
		if !Destructive(s) {
			t.Errorf("not flagged: %s", s)
		}
	}
	for _, s := range []string{"rm notes.txt", "git push origin main", "kubectl get pods", "echo drop the mic", "make clean", "docker build ."} {
		if Destructive(s) {
			t.Errorf("flagged: %s", s)
		}
	}
}
