package langserver_test

// These tests live in the external test package because internal/deps
// depends, through internal/config, on this package.

import (
	"strings"
	"testing"

	"github.com/majorcontext/moat/internal/deps"
	"github.com/majorcontext/moat/internal/langserver"
)

// Language-server dependencies are merged into every run that enables the
// server, so they must pass the same support validation as the user's own.
// A pinned runtime line here eventually reaches end of life and then fails
// every such run, with no way for the user to fix it in moat.yaml.
func TestDependenciesPassSupportValidation(t *testing.T) {
	for _, name := range langserver.List() {
		t.Run(name, func(t *testing.T) {
			parsed, err := deps.ParseAll(langserver.AllDependencies([]string{name}))
			if err != nil {
				t.Fatalf("ParseAll: %v", err)
			}
			if err := deps.Validate(parsed); err != nil {
				t.Errorf("dependencies of the %s language server are rejected: %v", name, err)
			}
		})
	}
	t.Run("all together", func(t *testing.T) {
		parsed, err := deps.ParseAll(langserver.AllDependencies(langserver.List()))
		if err != nil {
			t.Fatalf("ParseAll: %v", err)
		}
		if err := deps.Validate(parsed); err != nil {
			t.Errorf("combined language-server dependencies are rejected: %v", err)
		}
	})
}

func TestUserPinnedRuntimeWinsOverLanguageServer(t *testing.T) {
	for _, tc := range []struct{ server, pin, runtime string }{
		{"go", "go@1.26", "go"},
		{"typescript", "node@24", "node"},
		{"python", "python@3.13", "python"},
	} {
		t.Run(tc.server, func(t *testing.T) {
			// Same order as run creation: the user's dependencies first.
			all := append([]string{tc.pin}, langserver.AllDependencies([]string{tc.server})...)
			parsed, err := deps.ParseAll(all)
			if err != nil {
				t.Fatalf("a user pin conflicts with the language server: %v", err)
			}
			want := strings.SplitN(tc.pin, "@", 2)[1]
			for _, d := range parsed {
				if d.Name == tc.runtime && d.Version != want {
					t.Errorf("%s resolved to %q, want the user's %q", tc.runtime, d.Version, want)
				}
			}
			if err := deps.Validate(parsed); err != nil {
				t.Errorf("Validate: %v", err)
			}
		})
	}
}
