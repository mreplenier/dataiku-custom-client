package main

import (
	"log"
	"os"
	"strings"
	"testing"
)

// The fragment is the only channel between the command line and the opening
// screen, so its precedence and escaping are worth pinning down.
func TestStartFragment(t *testing.T) {
	const base = "http://127.0.0.1:5000/"

	cases := []struct {
		name     string
		settings bool
		project  string
		object   string
		want     string
	}{
		{"nothing named opens the landing page", false, "", "", base},
		{"a project opens its flow", false, "MYPROJ", "", base + "#project=MYPROJ"},
		{"an object lands on its card", false, "MYPROJ", "compute_x", base + "#project=MYPROJ&object=compute_x"},
		{"an object without a project is nothing", false, "", "compute_x", base},
		{"settings win over a project", true, "MYPROJ", "compute_x", base + "#settings"},
		{"settings alone", true, "", "", base + "#settings"},
		{"a space arrives percent-encoded, not as a plus", false, "MY PROJ", "my obj", base + "#project=MY%20PROJ&object=my%20obj"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := startFragment(base, c.settings, c.project, c.object); got != c.want {
				t.Errorf("startFragment(%q, %v, %q, %q) = %q, want %q", base, c.settings, c.project, c.object, got, c.want)
			}
		})
	}
}

// The window's log goes to the journal, not to the terminal it was started from.
func TestTheLogGoesToTheJournal(t *testing.T) {
	t.Setenv("DKU_CONFIG_DIR", t.TempDir())
	defer log.SetOutput(os.Stderr)
	divertLog()
	log.Print("ui: build lancé")
	raw, err := os.ReadFile(journalPath())
	if err != nil || !strings.Contains(string(raw), "ui: build lancé") {
		t.Fatalf("journal = %q, %v", raw, err)
	}
}
