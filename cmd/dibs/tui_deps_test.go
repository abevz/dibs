package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestNoInteractiveDependencies(t *testing.T) {
	for _, pkg := range []string{"./cmd/dibs", "./internal/watch"} {
		cmd := exec.Command("go", "list", "-deps", pkg)
		cmd.Dir = "../.."
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list %s: %v: %s", pkg, err, out)
		}
		for _, dep := range strings.Fields(string(out)) {
			// The CLI uses x/term for local isatty checks without terminal queries.
			if pkg == "./cmd/dibs" && dep == "github.com/charmbracelet/x/term" {
				continue
			}
			if strings.HasPrefix(dep, "github.com/charmbracelet/") || strings.HasPrefix(dep, "github.com/muesli/termenv") {
				t.Errorf("%s loads %s", pkg, dep)
			}
		}
	}
}
