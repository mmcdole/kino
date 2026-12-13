package main

import (
	"os/exec"
	"testing"

	"github.com/mmcdole/kino/internal/menu"
)

func TestRunLauncher(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("launcher fixture requires sh")
	}
	entries := []menu.Entry{{Label: "One"}, {Label: "Two Words"}}
	line, err := runLauncher(t.Context(), []string{sh, "-c", "read -r first; read -r second; echo \"$second\"; echo \"$first\""}, entries)
	if err != nil || line != "Two Words" {
		t.Fatalf("selection = %q, %v", line, err)
	}
	line, err = runLauncher(t.Context(), []string{sh, "-c", "exit 1"}, entries)
	if err != nil || line != "" {
		t.Fatalf("dismissal = %q, %v", line, err)
	}
	_, err = runLauncher(t.Context(), []string{sh, "-c", "echo failed >&2; exit 1"}, entries)
	if err == nil || err.Error() != sh+": failed" {
		t.Fatalf("launcher error = %v", err)
	}
}
