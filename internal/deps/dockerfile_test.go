// internal/deps/dockerfile_test.go
package deps

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/majorcontext/moat/internal/providers/claude"
)

func TestDockerfileResultValidateEntrypoint(t *testing.T) {
	for _, tt := range []struct {
		name    string
		binary  []byte
		wantErr bool
	}{
		{"no entrypoint", nil, false},
		{"compiled entrypoint", []byte("\x7fELF"), false},
		{"stub", []byte("#!/bin/sh\n# moat-init-stub\nexit 1\n"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := DockerfileResult{ContextFiles: map[string][]byte{"moat-init": tt.binary}}
			err := result.ValidateEntrypoint()
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateEntrypoint() = %v, want error %v", err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "make build") {
				t.Fatalf("error should explain how to rebuild: %v", err)
			}
		})
	}
}

func TestGenerateDockerfile(t *testing.T) {
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "typescript"},
		{Name: "protoc", Version: "25.1"},
		{Name: "psql"},
	}

	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// With single runtime (node), should use official node image as base
	if !strings.HasPrefix(result.Dockerfile, "FROM node:22-slim") {
		t.Errorf("Dockerfile should start with FROM node:22-slim, got:\n%s", result.Dockerfile[:100])
	}

	// Check apt packages are batched
	if !strings.Contains(result.Dockerfile, "apt-get install") {
		t.Error("Dockerfile should have apt-get install")
	}
	if !strings.Contains(result.Dockerfile, "postgresql-client") {
		t.Error("Dockerfile should install postgresql-client")
	}

	// Node should be provided by base image, not installed
	if strings.Contains(result.Dockerfile, "nodesource") {
		t.Error("Dockerfile should NOT install Node.js when using node base image")
	}
	if !strings.Contains(result.Dockerfile, "provided by base image") {
		t.Error("Dockerfile should note that node is provided by base image")
	}

	// Check npm globals
	if !strings.Contains(result.Dockerfile, "npm install -g typescript") {
		t.Error("Dockerfile should install typescript via npm")
	}

	// Check protoc
	if !strings.Contains(result.Dockerfile, "protoc") || !strings.Contains(result.Dockerfile, "25.1") {
		t.Error("Dockerfile should install protoc 25.1")
	}
}

func TestGenerateDockerfileEmpty(t *testing.T) {
	result, err := GenerateDockerfile(nil, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if !strings.HasPrefix(result.Dockerfile, "FROM debian:bookworm-slim") {
		t.Error("Empty deps should still have base image")
	}
}

func TestGenerateDockerfileCustomBaseImage(t *testing.T) {
	// Custom base image should be used as FROM line
	result, err := GenerateDockerfile(nil, &ImageSpec{BaseImage: "ghcr.io/test-org/custom-base:latest"})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if !strings.HasPrefix(result.Dockerfile, "FROM ghcr.io/test-org/custom-base:latest") {
		t.Errorf("Dockerfile should use custom base image, got:\n%s", result.Dockerfile[:100])
	}
}

func TestGenerateDockerfileCustomBaseImageWithDeps(t *testing.T) {
	// Custom base image should override runtime-based selection
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "typescript"},
	}
	result, err := GenerateDockerfile(deps, &ImageSpec{BaseImage: "ghcr.io/test-org/custom-base:latest"})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if !strings.HasPrefix(result.Dockerfile, "FROM ghcr.io/test-org/custom-base:latest") {
		t.Errorf("Dockerfile should use custom base image even with runtime deps, got:\n%s", result.Dockerfile[:100])
	}
	// Node runtime should still be installed since custom base image doesn't provide it
	if strings.Contains(result.Dockerfile, "provided by base image") {
		t.Error("custom base image should not skip runtime installation")
	}
}

func TestGenerateDockerfileHasIptables(t *testing.T) {
	// Verify iptables is installed when NeedsFirewall is true
	deps := []Dependency{
		{Name: "python", Version: "3.11"},
	}
	result, err := GenerateDockerfile(deps, &ImageSpec{NeedsFirewall: true})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if !strings.Contains(result.Dockerfile, "iptables") {
		t.Errorf("Dockerfile should install iptables when NeedsFirewall is true.\nGenerated Dockerfile:\n%s", result.Dockerfile)
	}
}

func TestGenerateDockerfileNoIptablesWithoutFirewall(t *testing.T) {
	// Verify iptables is NOT installed when NeedsFirewall is false (default)
	deps := []Dependency{
		{Name: "python", Version: "3.11"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if strings.Contains(result.Dockerfile, "iptables") {
		t.Errorf("Dockerfile should NOT install iptables when NeedsFirewall is false.\nGenerated Dockerfile:\n%s", result.Dockerfile)
	}
}

func TestGenerateDockerfileMergedAptPackages(t *testing.T) {
	// Verify base and user apt packages are merged into a single layer
	deps := []Dependency{
		{Name: "git"},
		{Name: "psql"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	// Should have exactly one apt-get update
	count := strings.Count(result.Dockerfile, "apt-get update")
	if count != 1 {
		t.Errorf("Dockerfile should have exactly 1 apt-get update, got %d.\nGenerated Dockerfile:\n%s", count, result.Dockerfile)
	}
	// Base packages and user packages should be in the same section
	if !strings.Contains(result.Dockerfile, "ca-certificates") {
		t.Error("Dockerfile should include base package ca-certificates")
	}
	if !strings.Contains(result.Dockerfile, "git") {
		t.Error("Dockerfile should include user package git")
	}
	if !strings.Contains(result.Dockerfile, "postgresql-client") {
		t.Error("Dockerfile should include user package postgresql-client")
	}
}

func TestGenerateDockerfileBuildKitNoAptCleanup(t *testing.T) {
	// Verify rm -rf /var/lib/apt/lists/* is NOT present when BuildKit is enabled
	useBuildKit := true
	result, err := GenerateDockerfile(nil, &ImageSpec{UseBuildKit: &useBuildKit})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if strings.Contains(result.Dockerfile, "rm -rf /var/lib/apt/lists") {
		t.Error("Dockerfile should NOT have apt lists cleanup when BuildKit is enabled")
	}
}

func TestGenerateDockerfileNoBuildKitHasAptCleanup(t *testing.T) {
	// Verify rm -rf /var/lib/apt/lists/* IS present when BuildKit is disabled
	useBuildKit := false
	result, err := GenerateDockerfile(nil, &ImageSpec{UseBuildKit: &useBuildKit})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if !strings.Contains(result.Dockerfile, "rm -rf /var/lib/apt/lists") {
		t.Error("Dockerfile should have apt lists cleanup when BuildKit is disabled")
	}
}

func TestGenerateDockerfilePlaywright(t *testing.T) {
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "playwright"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	// Should use node as base
	if !strings.HasPrefix(result.Dockerfile, "FROM node:22-slim") {
		t.Errorf("Dockerfile should use node:22-slim as base, got:\n%s", result.Dockerfile[:100])
	}
	if !strings.Contains(result.Dockerfile, "npm install -g playwright") {
		t.Error("Dockerfile should install playwright")
	}
	if !strings.Contains(result.Dockerfile, "npx playwright install") {
		t.Error("Dockerfile should install playwright browsers")
	}
}

func TestGenerateDockerfileGo(t *testing.T) {
	deps := []Dependency{{Name: "go", Version: "1.22"}}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	// Should use official golang image as base
	if !strings.HasPrefix(result.Dockerfile, "FROM golang:1.22") {
		t.Errorf("Dockerfile should start with FROM golang:1.22, got:\n%s", result.Dockerfile[:100])
	}
	// Go should be provided by base image, not installed
	if strings.Contains(result.Dockerfile, "go.dev/dl") {
		t.Error("Dockerfile should NOT install Go when using golang base image")
	}
	if !strings.Contains(result.Dockerfile, "provided by base image") {
		t.Error("Dockerfile should note that go is provided by base image")
	}
}

func TestGenerateDockerfilePython(t *testing.T) {
	deps := []Dependency{{Name: "python", Version: "3.10"}}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	// Should use official python image as base
	if !strings.HasPrefix(result.Dockerfile, "FROM python:3.10-slim") {
		t.Errorf("Dockerfile should start with FROM python:3.10-slim, got:\n%s", result.Dockerfile[:100])
	}
	// Python should be provided by base image, not installed
	if strings.Contains(result.Dockerfile, "apt-get install -y python3") {
		t.Error("Dockerfile should NOT install python3 when using python base image")
	}
	if !strings.Contains(result.Dockerfile, "provided by base image") {
		t.Error("Dockerfile should note that python is provided by base image")
	}
}

func TestGenerateDockerfileWithSSH(t *testing.T) {
	// Test with NeedsSSH option (triggered by SSH grants)
	result, err := GenerateDockerfile(nil, &ImageSpec{NeedsSSH: true})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Check that openssh-client and socat are installed
	if !strings.Contains(result.Dockerfile, "openssh-client") {
		t.Error("Dockerfile should install openssh-client")
	}
	if !strings.Contains(result.Dockerfile, "socat") {
		t.Error("Dockerfile should install socat")
	}

	// Check that the entrypoint binary is COPYed (not inline base64)
	if !strings.Contains(result.Dockerfile, "COPY moat-init /usr/local/bin/moat-init") {
		t.Error("Dockerfile should COPY the moat-init entrypoint binary")
	}
	if !strings.Contains(result.Dockerfile, "ENTRYPOINT") {
		t.Error("Dockerfile should set ENTRYPOINT to moat-init")
	}

	// Check that context files include the entrypoint binary
	if _, ok := result.ContextFiles["moat-init"]; !ok {
		t.Error("ContextFiles should include moat-init")
	}
}

func TestGenerateDockerfileContextFiles(t *testing.T) {
	// Verify that all init-triggering options produce context files with non-empty content
	tests := []struct {
		name string
		opts *ImageSpec
		deps []Dependency
	}{
		{"SSH", &ImageSpec{NeedsSSH: true}, nil},
		{"ClaudeInit", &ImageSpec{InitProviders: []string{"claude"}}, nil},
		{"CodexInit", &ImageSpec{InitProviders: []string{"codex"}}, nil},
		{"GitIdentity", &ImageSpec{NeedsGitIdentity: true}, nil},
		{"DockerHost", nil, []Dependency{{Name: "docker", DockerMode: DockerModeHost}}},
		{"DockerDind", nil, []Dependency{{Name: "docker", DockerMode: DockerModeDind}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := GenerateDockerfile(tt.deps, tt.opts)
			if err != nil {
				t.Fatalf("GenerateDockerfile error: %v", err)
			}

			content, ok := result.ContextFiles["moat-init"]
			if !ok {
				t.Fatal("ContextFiles should include moat-init")
			}
			if len(content) == 0 {
				t.Error("moat-init content should not be empty")
			}
			if !strings.Contains(result.Dockerfile, "COPY moat-init /usr/local/bin/moat-init") {
				t.Error("Dockerfile should COPY moat-init")
			}
		})
	}

	// No entrypoint binary when none of the triggers are active
	t.Run("NoInit", func(t *testing.T) {
		result, err := GenerateDockerfile(nil, nil)
		if err != nil {
			t.Fatalf("GenerateDockerfile error: %v", err)
		}
		if _, ok := result.ContextFiles["moat-init"]; ok {
			t.Error("ContextFiles should not include moat-init when no init is needed")
		}
		if strings.Contains(result.Dockerfile, "COPY moat-init") {
			t.Error("Dockerfile should not COPY moat-init when no init is needed")
		}
	})
}

func TestGenerateDockerfileWithDepsAndSSH(t *testing.T) {
	// Test combining regular deps with SSH
	deps := []Dependency{{Name: "node", Version: "22"}}
	result, err := GenerateDockerfile(deps, &ImageSpec{NeedsSSH: true})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Node should be provided by base image
	if !strings.HasPrefix(result.Dockerfile, "FROM node:22-slim") {
		t.Errorf("Dockerfile should use node:22-slim as base, got:\n%s", result.Dockerfile[:100])
	}
	if !strings.Contains(result.Dockerfile, "provided by base image") {
		t.Error("Dockerfile should note that node is provided by base image")
	}

	// Check SSH is also installed
	if !strings.Contains(result.Dockerfile, "openssh-client") {
		t.Error("Dockerfile should install openssh-client")
	}
	if !strings.Contains(result.Dockerfile, "ENTRYPOINT") {
		t.Error("Dockerfile should set ENTRYPOINT")
	}
}

func TestGenerateDockerfileMultipleRuntimes(t *testing.T) {
	// With multiple runtimes, should fall back to Debian and install both
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "python", Version: "3.10"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should use Debian as base when multiple runtimes
	if !strings.HasPrefix(result.Dockerfile, "FROM debian:bookworm-slim") {
		t.Errorf("Dockerfile should use debian:bookworm-slim for multiple runtimes, got:\n%s", result.Dockerfile[:100])
	}

	// Both runtimes should be installed
	if !strings.Contains(result.Dockerfile, "nodesource") {
		t.Error("Dockerfile should install Node.js")
	}
	if !strings.Contains(result.Dockerfile, "uv python install --default --force 3.10") {
		t.Error("Dockerfile should install the requested Python version")
	}
}

// Tests for dynamic package manager dependencies

// Registry npm deps take their version from the dependency, then the
// registry's pin, then nothing (npm resolves latest).
func TestGenerateDockerfileRegistryNpmVersions(t *testing.T) {
	t.Run("registry pin is applied", func(t *testing.T) {
		result, err := GenerateDockerfile([]Dependency{{Name: "node"}, {Name: "codex-cli"}}, nil)
		if err != nil {
			t.Fatalf("GenerateDockerfile error: %v", err)
		}
		spec, ok := GetSpec("codex-cli")
		if !ok || spec.Default == "" {
			t.Fatal("codex-cli should be pinned in the registry")
		}
		want := "npm install -g @openai/codex@" + spec.Default
		if !strings.Contains(result.Dockerfile, want) {
			t.Errorf("Dockerfile should contain %q, got:\n%s", want, result.Dockerfile)
		}
	})

	t.Run("explicit version overrides the pin", func(t *testing.T) {
		result, err := GenerateDockerfile([]Dependency{{Name: "node"}, {Name: "codex-cli", Version: "0.140.0"}}, nil)
		if err != nil {
			t.Fatalf("GenerateDockerfile error: %v", err)
		}
		if !strings.Contains(result.Dockerfile, "npm install -g @openai/codex@0.140.0") {
			t.Errorf("Dockerfile should install the requested version, got:\n%s", result.Dockerfile)
		}
	})

	t.Run("unpinned registry package stays bare", func(t *testing.T) {
		result, err := GenerateDockerfile([]Dependency{{Name: "node"}, {Name: "typescript"}}, nil)
		if err != nil {
			t.Fatalf("GenerateDockerfile error: %v", err)
		}
		if spec, _ := GetSpec("typescript"); spec.Default != "" {
			t.Skip("typescript is now pinned; pick another unpinned package")
		}
		if !strings.Contains(result.Dockerfile, "npm install -g typescript\n") {
			t.Errorf("unpinned package should install without a version, got:\n%s", result.Dockerfile)
		}
	})
}

func TestGenerateDockerfileDynamicNpm(t *testing.T) {
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Type: TypeDynamicNpm, Package: "eslint", Name: "eslint"},
		{Type: TypeDynamicNpm, Package: "@anthropic-ai/claude-code", Name: "@anthropic-ai/claude-code", Version: "1.0.0"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have dynamic npm section
	if !strings.Contains(result.Dockerfile, "npm packages (dynamic)") {
		t.Error("Dockerfile should have npm packages (dynamic) section")
	}

	// Should install packages
	if !strings.Contains(result.Dockerfile, "npm install -g eslint") {
		t.Error("Dockerfile should install eslint")
	}
	if !strings.Contains(result.Dockerfile, "npm install -g @anthropic-ai/claude-code@1.0.0") {
		t.Error("Dockerfile should install scoped package with version")
	}
}

func TestGenerateDockerfileDynamicPip(t *testing.T) {
	deps := []Dependency{
		{Name: "python", Version: "3.11"},
		{Type: TypeDynamicPip, Package: "pytest", Name: "pytest"},
		{Type: TypeDynamicPip, Package: "requests", Name: "requests", Version: "2.28.0"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have dynamic pip section
	if !strings.Contains(result.Dockerfile, "pip packages (dynamic)") {
		t.Error("Dockerfile should have pip packages (dynamic) section")
	}

	// Should install packages with correct syntax
	if !strings.Contains(result.Dockerfile, "pip install pytest") {
		t.Error("Dockerfile should install pytest")
	}
	if !strings.Contains(result.Dockerfile, "pip install requests==2.28.0") {
		t.Error("Dockerfile should install requests with version specifier")
	}
}

// When python is not the base runtime (e.g. python + node), python comes from
// Debian apt, which ships the PEP 668 "externally managed" marker and breaks
// `pip install`. The generated Dockerfile must clear it.
func TestGenerateDockerfileDynamicPipWithNonPythonBase(t *testing.T) {
	deps := []Dependency{
		{Name: "python", Version: "3.11"},
		{Name: "node", Version: "22"},
		{Type: TypeDynamicPip, Package: "numpy", Name: "numpy"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	if !strings.Contains(result.Dockerfile, "FROM debian:bookworm-slim") {
		t.Fatalf("expected debian base for multi-runtime deps, got:\n%s", result.Dockerfile)
	}
	if !strings.Contains(result.Dockerfile, "EXTERNALLY-MANAGED") {
		t.Error("Dockerfile should remove the PEP 668 marker for the managed Python fallback")
	}
	if !strings.Contains(result.Dockerfile, "pip install numpy") {
		t.Error("Dockerfile should install numpy")
	}
}

// Companion case: with python as the sole runtime the official python image is
// used, which has no PEP 668 marker and no apt python install to patch.
func TestGenerateDockerfileDynamicPipWithPythonBase(t *testing.T) {
	deps := []Dependency{
		{Name: "python", Version: "3.11"},
		{Type: TypeDynamicPip, Package: "numpy", Name: "numpy"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	if !strings.Contains(result.Dockerfile, "FROM python:3.11-slim") {
		t.Fatalf("expected python base image, got:\n%s", result.Dockerfile)
	}
	if strings.Contains(result.Dockerfile, "EXTERNALLY-MANAGED") {
		t.Error("python base image needs no PEP 668 marker removal")
	}
	if !strings.Contains(result.Dockerfile, "pip install numpy") {
		t.Error("Dockerfile should install numpy")
	}
}

func TestGenerateDockerfileDynamicUv(t *testing.T) {
	deps := []Dependency{
		{Name: "python", Version: "3.11"},
		{Name: "uv"},
		{Type: TypeDynamicUv, Package: "ruff", Name: "ruff"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have dynamic uv section
	if !strings.Contains(result.Dockerfile, "uv packages (dynamic)") {
		t.Error("Dockerfile should have uv packages (dynamic) section")
	}

	// Should use uv tool install
	if !strings.Contains(result.Dockerfile, "uv tool install ruff") {
		t.Error("Dockerfile should install ruff via uv tool")
	}
}

func TestGenerateDockerfileDynamicCargo(t *testing.T) {
	deps := []Dependency{
		{Name: "rust"},
		{Type: TypeDynamicCargo, Package: "ripgrep", Name: "ripgrep"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have dynamic cargo section
	if !strings.Contains(result.Dockerfile, "cargo packages (dynamic)") {
		t.Error("Dockerfile should have cargo packages (dynamic) section")
	}

	// Should use cargo install
	if !strings.Contains(result.Dockerfile, "cargo install ripgrep") {
		t.Error("Dockerfile should install ripgrep via cargo")
	}
}

func TestGenerateDockerfileDynamicGo(t *testing.T) {
	deps := []Dependency{
		{Name: "go", Version: "1.22"},
		{Type: TypeDynamicGo, Package: "golang.org/x/tools/gopls", Name: "gopls"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have dynamic go section
	if !strings.Contains(result.Dockerfile, "go packages (dynamic)") {
		t.Error("Dockerfile should have go packages (dynamic) section")
	}

	// Should use go install with GOBIN
	if !strings.Contains(result.Dockerfile, "GOBIN=/usr/local/bin go install golang.org/x/tools/gopls@latest") {
		t.Error("Dockerfile should install gopls via go install with GOBIN")
	}
}

func TestGenerateDockerfileMixedDependencies(t *testing.T) {
	// Test a realistic mix of registry and dynamic deps
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "typescript"},
		{Name: "git"},
		{Name: "gh"},
		{Type: TypeDynamicNpm, Package: "eslint", Name: "eslint"},
		{Type: TypeDynamicNpm, Package: "prettier", Name: "prettier"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Check node base image
	if !strings.HasPrefix(result.Dockerfile, "FROM node:22-slim") {
		t.Error("Dockerfile should use node:22-slim as base")
	}

	// Check registry npm packages are batched
	if !strings.Contains(result.Dockerfile, "npm install -g typescript") {
		t.Error("Dockerfile should install typescript")
	}

	// Check apt packages
	if !strings.Contains(result.Dockerfile, "git") {
		t.Error("Dockerfile should install git")
	}

	// Check github binary (gh)
	if !strings.Contains(result.Dockerfile, "cli/cli/releases") {
		t.Error("Dockerfile should install gh from GitHub")
	}

	// Check dynamic npm packages are in separate section
	if !strings.Contains(result.Dockerfile, "npm packages (dynamic)") {
		t.Error("Dockerfile should have dynamic npm section")
	}
}

func TestGenerateDockerfileUvToolPackages(t *testing.T) {
	// Test uv-tool type deps from registry (not dynamic)
	deps := []Dependency{
		{Name: "python", Version: "3.11"},
		{Name: "uv"},
		{Name: "ruff"},
		{Name: "black"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have uv tool packages section
	if !strings.Contains(result.Dockerfile, "uv tool packages") {
		t.Error("Dockerfile should have uv tool packages section")
	}

	// Should install via uv tool install
	if !strings.Contains(result.Dockerfile, "uv tool install ruff") {
		t.Error("Dockerfile should install ruff via uv tool")
	}
	if !strings.Contains(result.Dockerfile, "uv tool install black") {
		t.Error("Dockerfile should install black via uv tool")
	}

	// uv's registry env should set UV_TOOL_BIN_DIR so tools land in /usr/local/bin
	if !strings.Contains(result.Dockerfile, `ENV UV_TOOL_BIN_DIR="/usr/local/bin"`) {
		t.Error("Dockerfile should set UV_TOOL_BIN_DIR from uv registry env")
	}

	// uv's registry env should set UV_TOOL_DIR so virtualenvs are accessible by moatuser
	if !strings.Contains(result.Dockerfile, `ENV UV_TOOL_DIR="/opt/uv-tools"`) {
		t.Error("Dockerfile should set UV_TOOL_DIR from uv registry env")
	}
}

func TestGenerateDockerfileGoInstallPackages(t *testing.T) {
	deps := []Dependency{
		{Name: "go", Version: "1.22"},
		{Name: "govulncheck"},                       // registry default pin
		{Name: "gopls"},                             // registry default pin
		{Name: "mockgen"},                           // unpinned registry entry -> @latest
		{Name: "protoc-gen-go", Version: "v1.36.0"}, // explicit override
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have go install packages section
	if !strings.Contains(result.Dockerfile, "go install packages") {
		t.Error("Dockerfile should have go install packages section")
	}

	// Registry pins must be honored: these tools' @latest outran the image Go.
	for _, want := range []string{
		"GOBIN=/usr/local/bin go install golang.org/x/vuln/cmd/govulncheck@v1.7.0",
		"GOBIN=/usr/local/bin go install golang.org/x/tools/gopls@v0.21.0",
	} {
		if !strings.Contains(result.Dockerfile, want) {
			t.Errorf("Dockerfile missing pinned go-install command %q\n%s", want, result.Dockerfile)
		}
	}
	// An explicit name@version in dependencies wins over the registry pin.
	if !strings.Contains(result.Dockerfile, "GOBIN=/usr/local/bin go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.0") {
		t.Errorf("explicit go-install version not honored\n%s", result.Dockerfile)
	}
	// An unpinned registry entry still resolves to @latest.
	if !strings.Contains(result.Dockerfile, "GOBIN=/usr/local/bin go install go.uber.org/mock/mockgen@latest") {
		t.Error("Dockerfile should install an unpinned go-install dep with @latest")
	}
}

func TestGenerateDockerfileMultiArchBinary(t *testing.T) {
	// Test that multi-arch binaries include arch detection
	deps := []Dependency{
		{Name: "bun"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have architecture detection
	if !strings.Contains(result.Dockerfile, "uname -m") {
		t.Error("Dockerfile should detect architecture")
	}
	if !strings.Contains(result.Dockerfile, "x86_64") {
		t.Error("Dockerfile should have x86_64 condition")
	}
}

func TestGenerateDockerfileWithoutBuildKit(t *testing.T) {
	// Test that disabling BuildKit removes cache mounts
	deps := []Dependency{
		{Name: "git"},
		{Name: "curl"},
	}
	useBuildKit := false
	result, err := GenerateDockerfile(deps, &ImageSpec{
		UseBuildKit: &useBuildKit,
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should NOT have BuildKit-specific cache mounts
	if strings.Contains(result.Dockerfile, "--mount=type=cache") {
		t.Error("Dockerfile should not contain --mount=type=cache when BuildKit is disabled")
	}

	// Should still have apt-get commands
	if !strings.Contains(result.Dockerfile, "apt-get update") {
		t.Error("Dockerfile should have apt-get update")
	}
	if !strings.Contains(result.Dockerfile, "apt-get install") {
		t.Error("Dockerfile should have apt-get install")
	}
}

func TestGenerateDockerfileWithBuildKit(t *testing.T) {
	// Test that enabling BuildKit includes cache mounts (default behavior)
	deps := []Dependency{
		{Name: "git"},
	}
	useBuildKit := true
	result, err := GenerateDockerfile(deps, &ImageSpec{
		UseBuildKit: &useBuildKit,
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have BuildKit-specific cache mounts
	if !strings.Contains(result.Dockerfile, "--mount=type=cache") {
		t.Error("Dockerfile should contain --mount=type=cache when BuildKit is enabled")
	}
}

func TestGenerateDockerfileClaudeCodeNativeInstall(t *testing.T) {
	// claude-code should use the native installer as moatuser, not npm
	deps := []Dependency{
		{Name: "claude-code"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should NOT use npm
	if strings.Contains(result.Dockerfile, "npm install") {
		t.Error("claude-code should not be installed via npm")
	}

	// Should use native installer
	if !strings.Contains(result.Dockerfile, "https://claude.ai/install.sh") {
		t.Error("Dockerfile should use native Claude installer")
	}

	// Should run as moatuser
	lines := strings.Split(result.Dockerfile, "\n")
	installerIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "claude.ai/install.sh") {
			installerIdx = i
			break
		}
	}
	if installerIdx < 0 {
		t.Fatal("installer line not found")
	}
	// Find the nearest USER directive before the installer
	foundUser := ""
	for i := installerIdx - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "USER ") {
			foundUser = strings.TrimSpace(lines[i])
			break
		}
	}
	if foundUser != "USER moatuser" {
		t.Errorf("claude-code installer should run as moatuser, got %q", foundUser)
	}

	// Should add PATH from install commands' EnvVars (includes native installer path)
	if !strings.Contains(result.Dockerfile, `ENV PATH="/home/moatuser/.claude/local/bin:/home/moatuser/.local/bin:$PATH"`) {
		t.Error("Dockerfile should add installer's PATH to environment")
	}

	// Should NOT have USER root after user-space install when no subsequent
	// sections need root access (no dynamic deps, SSH, hooks, or init).
	foundRoot := false
	for i := installerIdx + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "USER root" {
			foundRoot = true
			break
		}
	}
	if foundRoot {
		t.Error("Dockerfile should not have USER root when no subsequent sections need root")
	}
}

func TestWriteUserCustomDepsEnvSorted(t *testing.T) {
	// rust contributes three ENV vars (CARGO_HOME, PATH, RUSTUP_HOME), so it
	// exercises the ENV-sort path: they must be emitted in sorted key order so
	// the generated Dockerfile is stable run-to-run (Docker layer caching).
	var b strings.Builder
	writeUserCustomDeps(&b, []Dependency{{Name: "rust"}})
	out := b.String()

	ci := strings.Index(out, "ENV CARGO_HOME=")
	pi := strings.Index(out, "ENV PATH=")
	ri := strings.Index(out, "ENV RUSTUP_HOME=")
	if ci < 0 || pi < 0 || ri < 0 {
		t.Fatalf("missing ENV lines:\n%s", out)
	}
	if !(ci < pi && pi < ri) {
		t.Errorf("ENV keys not sorted (want CARGO_HOME<PATH<RUSTUP_HOME), got offsets %d/%d/%d:\n%s", ci, pi, ri, out)
	}

	var b2 strings.Builder
	writeUserCustomDeps(&b2, []Dependency{{Name: "rust"}})
	if b2.String() != out {
		t.Error("writeUserCustomDeps output is not deterministic")
	}
}

func TestGenerateDockerfileMixedUserAndRootCustomDeps(t *testing.T) {
	// Verify that user-install and root custom deps coexist correctly.
	deps := []Dependency{
		{Name: "rust"},        // root custom dep
		{Name: "claude-code"}, // user-install custom dep
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Rust should be installed as root (no USER switch around it)
	if !strings.Contains(result.Dockerfile, "rustup.rs") {
		t.Error("Dockerfile should install rust")
	}

	// Claude should be installed as moatuser
	if !strings.Contains(result.Dockerfile, "claude.ai/install.sh") {
		t.Error("Dockerfile should install claude-code")
	}

	// Rust section should come before user-space section
	rustIdx := strings.Index(result.Dockerfile, "rustup.rs")
	claudeIdx := strings.Index(result.Dockerfile, "claude.ai/install.sh")
	if rustIdx > claudeIdx {
		t.Error("root custom deps should be written before user-space custom deps")
	}

	// The USER moatuser block should only surround claude, not rust
	lines := strings.Split(result.Dockerfile, "\n")
	for i, line := range lines {
		if strings.Contains(line, "rustup.rs") {
			// Walk backwards to find nearest USER directive
			for j := i - 1; j >= 0; j-- {
				trimmed := strings.TrimSpace(lines[j])
				if strings.HasPrefix(trimmed, "USER ") {
					if trimmed != "USER root" {
						t.Errorf("rust should run as root, but nearest USER is %q", trimmed)
					}
					break
				}
			}
			break
		}
	}
}

func TestGenerateDockerfileWithClaudePlugins(t *testing.T) {
	// Test that Claude plugins are baked into the image via a script context file
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "claude-code"},
	}

	marketplaces := []claude.MarketplaceConfig{
		{Name: "claude-plugins-official", Source: "github", Repo: "anthropics/claude-plugins-official"},
		{Name: "aws-agent-skills", Source: "github", Repo: "itsmostafa/aws-agent-skills"},
	}
	plugins := []string{
		"claude-md-management@claude-plugins-official",
		"aws-agent-skills@aws-agent-skills",
	}

	result, err := GenerateDockerfile(deps, &ImageSpec{
		ClaudeMarketplaces: marketplaces,
		ClaudePlugins:      plugins,
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have section header
	if !strings.Contains(result.Dockerfile, "# Claude Code plugins") {
		t.Error("Dockerfile should have Claude Code plugins section")
	}

	// Should switch to moatuser for plugin installation
	if !strings.Contains(result.Dockerfile, "USER moatuser") {
		t.Error("Dockerfile should switch to moatuser for plugin installation")
	}

	// Should COPY and run the plugin install script
	if !strings.Contains(result.Dockerfile, "COPY --chown=moatuser claude-plugins.sh") {
		t.Error("Dockerfile should COPY plugin install script with correct ownership")
	}
	if !strings.Contains(result.Dockerfile, "RUN bash /tmp/claude-plugins.sh") {
		t.Error("Dockerfile should run plugin install script")
	}

	// Plugin script should be in context files
	scriptContent, ok := result.ContextFiles["claude-plugins.sh"]
	if !ok {
		t.Fatal("ContextFiles should include claude-plugins.sh")
	}
	script := string(scriptContent)

	// Script should track failures
	if !strings.Contains(script, "failures=0") {
		t.Error("script should initialize failure counter")
	}

	// Script should add marketplaces with error handling (in sorted order)
	if !strings.Contains(script, "if claude plugin marketplace add anthropics/claude-plugins-official; then") {
		t.Error("script should add claude-plugins-official marketplace with error handling")
	}
	if !strings.Contains(script, "if claude plugin marketplace add itsmostafa/aws-agent-skills; then") {
		t.Error("script should add aws-agent-skills marketplace with error handling")
	}

	// Script should install plugins with error handling (in sorted order)
	if !strings.Contains(script, "if claude plugin install aws-agent-skills@aws-agent-skills; then") {
		t.Error("script should install aws-agent-skills plugin with error handling")
	}
	if !strings.Contains(script, "if claude plugin install claude-md-management@claude-plugins-official; then") {
		t.Error("script should install claude-md-management plugin with error handling")
	}

	// Script should exit with failure if any operations failed
	if !strings.Contains(script, "exit 1") {
		t.Error("script should exit with non-zero status on failures")
	}

	// Should NOT have USER root after plugin installation when no subsequent
	// sections need root access (no dynamic deps, SSH, hooks, or init).
	lines := strings.Split(result.Dockerfile, "\n")
	pluginIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "claude-plugins.sh") && strings.Contains(line, "RUN") {
			pluginIdx = i
			break
		}
	}
	if pluginIdx < 0 {
		t.Fatal("plugin RUN line not found")
	}
	for i := pluginIdx + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "USER root" {
			t.Error("Dockerfile should not have USER root when no subsequent sections need root")
			break
		}
	}
}

func TestGenerateDockerfilePluginsWithInitNeedsRoot(t *testing.T) {
	// Verify USER root IS emitted after plugins when subsequent sections need root
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "claude-code"},
	}

	marketplaces := []claude.MarketplaceConfig{
		{Name: "test-market", Source: "github", Repo: "test/repo"},
	}
	plugins := []string{
		"test-plugin@test-market",
	}

	result, err := GenerateDockerfile(deps, &ImageSpec{
		ClaudeMarketplaces: marketplaces,
		ClaudePlugins:      plugins,
		InitProviders:      []string{"claude"},
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have USER root after plugins because InitProviders requires init
	// script setup which needs root for COPY and chmod.
	lines := strings.Split(result.Dockerfile, "\n")
	pluginIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "claude-plugins.sh") && strings.Contains(line, "RUN") {
			pluginIdx = i
			break
		}
	}
	if pluginIdx < 0 {
		t.Fatal("plugin RUN line not found")
	}
	foundRoot := false
	for i := pluginIdx + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "USER root" {
			foundRoot = true
			break
		}
	}
	if !foundRoot {
		t.Error("Dockerfile should have USER root after plugins when init is needed")
	}
}

func TestGenerateDockerfileNoPlugins(t *testing.T) {
	// Verify no plugin section when no plugins configured
	deps := []Dependency{
		{Name: "node", Version: "22"},
	}

	result, err := GenerateDockerfile(deps, &ImageSpec{})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	if strings.Contains(result.Dockerfile, "Claude Code plugins") {
		t.Error("Dockerfile should NOT have Claude plugins section when none configured")
	}
	if strings.Contains(result.Dockerfile, "claude plugin") {
		t.Error("Dockerfile should NOT have claude plugin commands when none configured")
	}
}

func TestGenerateDockerfilePluginValidation(t *testing.T) {
	// Test that invalid plugin/marketplace names are rejected
	deps := []Dependency{{Name: "node", Version: "22"}}

	t.Run("invalid marketplace repo", func(t *testing.T) {
		marketplaces := []claude.MarketplaceConfig{
			{Name: "good", Source: "github", Repo: "valid/repo"},
			{Name: "evil", Source: "github", Repo: "; rm -rf /"},
		}
		result, err := GenerateDockerfile(deps, &ImageSpec{
			ClaudeMarketplaces: marketplaces,
		})
		if err != nil {
			t.Fatalf("GenerateDockerfile error: %v", err)
		}
		script := string(result.ContextFiles["claude-plugins.sh"])
		// Valid repo should be included in script
		if !strings.Contains(script, "marketplace add valid/repo") {
			t.Error("valid marketplace should be included")
		}
		// Invalid repo should trigger error message (note: uses marketplace name, not repo)
		if !strings.Contains(script, "Invalid marketplace repo format: evil") {
			t.Error("invalid marketplace should show error message with name")
		}
		// The malicious repo value should NOT appear in the script
		if strings.Contains(script, "; rm -rf /") {
			t.Error("invalid repo value should not appear in output")
		}
	})

	t.Run("invalid plugin key", func(t *testing.T) {
		plugins := []string{
			"valid-plugin@valid-market",
			"bad;rm -rf /@market",
		}
		result, err := GenerateDockerfile(deps, &ImageSpec{
			ClaudePlugins: plugins,
		})
		if err != nil {
			t.Fatalf("GenerateDockerfile error: %v", err)
		}
		script := string(result.ContextFiles["claude-plugins.sh"])
		// Valid plugin should be included in script
		if !strings.Contains(script, "plugin install valid-plugin@valid-market") {
			t.Error("valid plugin should be included")
		}
		// Invalid plugin should trigger error message
		if !strings.Contains(script, "Invalid plugin format") {
			t.Error("invalid plugin should show error message")
		}
	})
}

// Test helper functions

func TestCategorizeDeps(t *testing.T) {
	deps := []Dependency{
		{Name: "git"},                 // apt
		{Name: "node", Version: "22"}, // runtime
		{Name: "gh"},                  // github binary
		{Name: "typescript"},          // npm
		{Name: "go", Version: "1.22"}, // runtime
		{Name: "govulncheck"},         // go-install
		{Type: TypeDynamicNpm, Package: "eslint", Name: "eslint"}, // dynamic npm
		{Type: TypeDynamicPip, Package: "pytest", Name: "pytest"}, // dynamic pip
	}

	c := categorizeDeps(deps)

	if len(c.aptPkgs) != 1 || c.aptPkgs[0] != "git" {
		t.Errorf("apt packages: got %v, want [git]", c.aptPkgs)
	}
	if len(c.runtimes) != 2 {
		t.Errorf("runtimes: got %d, want 2", len(c.runtimes))
	}
	if len(c.githubBins) != 1 {
		t.Errorf("github binaries: got %d, want 1", len(c.githubBins))
	}
	if len(c.npmPkgs) != 1 {
		t.Errorf("npm packages: got %d, want 1", len(c.npmPkgs))
	}
	if len(c.goInstallPkgs) != 1 {
		t.Errorf("go install packages: got %d, want 1", len(c.goInstallPkgs))
	}
	if len(c.dynamicNpm) != 1 {
		t.Errorf("dynamic npm: got %d, want 1", len(c.dynamicNpm))
	}
	if len(c.dynamicPip) != 1 {
		t.Errorf("dynamic pip: got %d, want 1", len(c.dynamicPip))
	}
	if c.dockerMode != "" {
		t.Errorf("dockerMode: got %q, want empty string", c.dockerMode)
	}
}

func TestCategorizeDepsWithDockerNoMode(t *testing.T) {
	// Test that a docker dependency without mode doesn't crash categorizeDeps.
	// Note: Parser now requires explicit mode, but categorizeDeps should still
	// handle empty DockerMode gracefully (no result.Dockerfile output for docker CLI).
	deps := []Dependency{
		{Name: "docker"}, // No mode set - would error in parser, but test internal behavior
		{Name: "git"},
	}

	c := categorizeDeps(deps)

	// Empty mode should not be defaulted - no docker CLI output
	if c.dockerMode != "" {
		t.Errorf("dockerMode: got %q, want empty string", c.dockerMode)
	}
	// docker should not be added to aptPkgs by categorizeDeps
	if len(c.aptPkgs) != 1 || c.aptPkgs[0] != "git" {
		t.Errorf("apt packages: got %v, want [git]", c.aptPkgs)
	}
}

func TestCategorizeDepsWithDockerDind(t *testing.T) {
	deps := []Dependency{
		{Name: "docker", DockerMode: DockerModeDind},
		{Name: "git"},
	}

	c := categorizeDeps(deps)

	if c.dockerMode != DockerModeDind {
		t.Errorf("dockerMode: got %q, want %q", c.dockerMode, DockerModeDind)
	}
	// docker should not be added to aptPkgs by categorizeDeps
	if len(c.aptPkgs) != 1 || c.aptPkgs[0] != "git" {
		t.Errorf("apt packages: got %v, want [git]", c.aptPkgs)
	}
}

func TestCategorizeDepsWithDockerHost(t *testing.T) {
	deps := []Dependency{
		{Name: "docker", DockerMode: DockerModeHost},
	}

	c := categorizeDeps(deps)

	if c.dockerMode != DockerModeHost {
		t.Errorf("dockerMode: got %q, want %q", c.dockerMode, DockerModeHost)
	}
}

func TestSelectBaseImage(t *testing.T) {
	tests := []struct {
		name     string
		runtimes []Dependency
		wantImg  string
		wantRT   bool // whether baseRuntime should be non-nil
	}{
		{"empty", nil, "debian:bookworm-slim", false},
		{"multiple", []Dependency{{Name: "node"}, {Name: "python"}}, "debian:bookworm-slim", false},
		{"node only", []Dependency{{Name: "node", Version: "22"}}, "node:22-slim", true},
		{"python only", []Dependency{{Name: "python", Version: "3.11"}}, "python:3.11-slim", true},
		{"go only", []Dependency{{Name: "go", Version: "1.22"}}, "golang:1.22", true},
		{"unknown runtime", []Dependency{{Name: "rust"}}, "debian:bookworm-slim", false},
		// Resolved patch versions should use the original (floating) version for Docker tags
		{"python resolved patch", []Dependency{{Name: "python", Version: "3.11.15", OriginalVersion: "3.11"}}, "python:3.11-slim", true},
		{"node resolved patch", []Dependency{{Name: "node", Version: "22.14.0", OriginalVersion: "22"}}, "node:22-slim", true},
		{"go resolved patch", []Dependency{{Name: "go", Version: "1.22.12", OriginalVersion: "1.22"}}, "golang:1.22", true},
		// When OriginalVersion is empty, Version is used directly (no resolution happened)
		{"python no resolution", []Dependency{{Name: "python", Version: "3.11.5"}}, "python:3.11.5-slim", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img, rt := selectBaseImage(tt.runtimes)
			if img != tt.wantImg {
				t.Errorf("image = %q, want %q", img, tt.wantImg)
			}
			if (rt != nil) != tt.wantRT {
				t.Errorf("baseRuntime nil = %v, want %v", rt == nil, !tt.wantRT)
			}
		})
	}
}

func TestWriteSSHKnownHosts(t *testing.T) {
	tests := []struct {
		name      string
		hosts     []string
		wantEmpty bool
		wantHosts []string // hosts that should appear in output
	}{
		{
			name:      "empty hosts",
			hosts:     nil,
			wantEmpty: true,
		},
		{
			name:      "empty slice",
			hosts:     []string{},
			wantEmpty: true,
		},
		{
			name:      "unknown host",
			hosts:     []string{"unknown.example.com"},
			wantEmpty: true,
		},
		{
			name:      "github only",
			hosts:     []string{"github.com"},
			wantEmpty: false,
			wantHosts: []string{"github.com ssh-ed25519", "github.com ecdsa-sha2", "github.com ssh-rsa"},
		},
		{
			name:      "gitlab only",
			hosts:     []string{"gitlab.com"},
			wantEmpty: false,
			wantHosts: []string{"gitlab.com ssh-ed25519", "gitlab.com ecdsa-sha2", "gitlab.com ssh-rsa"},
		},
		{
			name:      "multiple hosts",
			hosts:     []string{"github.com", "gitlab.com"},
			wantEmpty: false,
			wantHosts: []string{"github.com ssh-ed25519", "gitlab.com ssh-ed25519"},
		},
		{
			name:      "mixed known and unknown",
			hosts:     []string{"github.com", "unknown.example.com"},
			wantEmpty: false,
			wantHosts: []string{"github.com ssh-ed25519"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			writeSSHKnownHosts(&b, tt.hosts)
			output := b.String()

			if tt.wantEmpty {
				if output != "" {
					t.Errorf("expected empty output, got:\n%s", output)
				}
				return
			}

			// Should have mkdir and echo commands
			if !strings.Contains(output, "mkdir -p /etc/ssh") {
				t.Error("missing mkdir command")
			}
			if !strings.Contains(output, "/etc/ssh/ssh_known_hosts") {
				t.Error("missing known_hosts path")
			}

			// Check expected hosts appear
			for _, host := range tt.wantHosts {
				if !strings.Contains(output, host) {
					t.Errorf("missing expected host key: %s", host)
				}
			}
		})
	}
}

func TestGenerateDockerfileWithSSHHosts(t *testing.T) {
	// Test that SSHHosts option adds known_hosts to the Dockerfile
	opts := &ImageSpec{
		NeedsSSH: true,
		SSHHosts: []string{"github.com"},
	}

	result, err := GenerateDockerfile(nil, opts)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have SSH packages
	if !strings.Contains(result.Dockerfile, "openssh-client") {
		t.Error("missing openssh-client")
	}

	// Should have known_hosts for github.com
	if !strings.Contains(result.Dockerfile, "github.com ssh-ed25519") {
		t.Error("missing github.com ssh-ed25519 key")
	}
	if !strings.Contains(result.Dockerfile, "/etc/ssh/ssh_known_hosts") {
		t.Error("missing known_hosts path")
	}
}

func TestGenerateDockerfileSSHKnownHostsBeforePlugins(t *testing.T) {
	// SSH known_hosts must appear before the plugin install script so that
	// in-container git clone fallback can verify SSH host keys.
	marketplaces := []claude.MarketplaceConfig{
		{Name: "test-market", Source: "github", Repo: "owner/test-market"},
	}
	plugins := []string{"test-plugin@test-market"}

	result, err := GenerateDockerfile(nil, &ImageSpec{
		SSHHosts:           []string{"github.com"},
		ClaudeMarketplaces: marketplaces,
		ClaudePlugins:      plugins,
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	sshIdx := strings.Index(result.Dockerfile, "mkdir -p /etc/ssh")
	pluginIdx := strings.Index(result.Dockerfile, "claude-plugins.sh")
	if sshIdx < 0 {
		t.Fatal("SSH known_hosts setup not found in Dockerfile")
	}
	if pluginIdx < 0 {
		t.Fatal("plugin install script not found in Dockerfile")
	}
	if sshIdx > pluginIdx {
		t.Errorf("SSH known_hosts (pos %d) must appear before plugin install (pos %d)", sshIdx, pluginIdx)
	}
}

func TestGenerateDockerfileSSHHostsWithoutSSH(t *testing.T) {
	// SSHHosts without NeedsSSH should still work (hosts are added regardless)
	opts := &ImageSpec{
		NeedsSSH: false,
		SSHHosts: []string{"github.com"},
	}

	result, err := GenerateDockerfile(nil, opts)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have known_hosts even without SSH packages
	if !strings.Contains(result.Dockerfile, "github.com ssh-ed25519") {
		t.Error("missing github.com ssh-ed25519 key")
	}
}

func TestGenerateDockerfileWithDockerHost(t *testing.T) {
	// Test that docker:host installs docker-ce-cli from official repo
	deps := []Dependency{
		{Name: "docker", DockerMode: DockerModeHost},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should install docker-ce-cli from Docker's official repo
	if !strings.Contains(result.Dockerfile, "docker-ce-cli") {
		t.Error("Dockerfile should install docker-ce-cli package")
	}
	if !strings.Contains(result.Dockerfile, "download.docker.com") {
		t.Error("Dockerfile should use Docker's official repo")
	}
}

func TestGenerateDockerfileDockerWithOtherDeps(t *testing.T) {
	// Test docker dependency combined with other dependencies
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "docker", DockerMode: DockerModeHost},
		{Name: "git"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should use node as base image
	if !strings.HasPrefix(result.Dockerfile, "FROM node:22-slim") {
		t.Errorf("Dockerfile should use node:22-slim as base, got:\n%s", result.Dockerfile[:100])
	}

	// Should install docker-ce-cli from Docker's official repo
	if !strings.Contains(result.Dockerfile, "docker-ce-cli") {
		t.Error("Dockerfile should install docker-ce-cli package")
	}

	// Should also install git via apt
	if !strings.Contains(result.Dockerfile, "git") {
		t.Error("Dockerfile should install git package")
	}
}

func TestGenerateDockerfileDockerDind(t *testing.T) {
	// Test docker:dind dependency installs full Docker daemon
	deps := []Dependency{
		{Name: "docker", DockerMode: DockerModeDind},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should have dind mode comment
	if !strings.Contains(result.Dockerfile, "dind mode") {
		t.Error("Dockerfile should mention dind mode in comment")
	}

	// Should install docker-ce (full daemon)
	if !strings.Contains(result.Dockerfile, "docker-ce ") || !strings.Contains(result.Dockerfile, "docker-ce-cli") {
		t.Error("Dockerfile should install docker-ce and docker-ce-cli packages")
	}

	// Should install containerd.io
	if !strings.Contains(result.Dockerfile, "containerd.io") {
		t.Error("Dockerfile should install containerd.io package")
	}

	// Should use Docker's official repo
	if !strings.Contains(result.Dockerfile, "download.docker.com") {
		t.Error("Dockerfile should use Docker's official repo")
	}
}

func TestGenerateDockerfileDockerHost(t *testing.T) {
	// Test docker:host dependency installs CLI only
	deps := []Dependency{
		{Name: "docker", DockerMode: DockerModeHost},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should NOT have dind mode comment
	if strings.Contains(result.Dockerfile, "dind mode") {
		t.Error("Dockerfile should not mention dind mode for host mode")
	}

	// Should install docker-ce-cli only (not docker-ce daemon)
	if !strings.Contains(result.Dockerfile, "docker-ce-cli") {
		t.Error("Dockerfile should install docker-ce-cli package")
	}

	// Should NOT install containerd.io (not needed for CLI only)
	if strings.Contains(result.Dockerfile, "containerd.io") {
		t.Error("Dockerfile should not install containerd.io for host mode")
	}
}

func TestGenerateDockerfileDindWithOtherDeps(t *testing.T) {
	// Test docker:dind combined with other dependencies
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "docker", DockerMode: DockerModeDind},
		{Name: "git"},
	}
	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Should use node as base image
	if !strings.HasPrefix(result.Dockerfile, "FROM node:22-slim") {
		t.Errorf("Dockerfile should use node:22-slim as base, got:\n%s", result.Dockerfile[:100])
	}

	// Should install full docker suite for dind
	if !strings.Contains(result.Dockerfile, "docker-ce ") {
		t.Error("Dockerfile should install docker-ce package")
	}
	if !strings.Contains(result.Dockerfile, "containerd.io") {
		t.Error("Dockerfile should install containerd.io package")
	}

	// Should also install git via apt
	if !strings.Contains(result.Dockerfile, "git") {
		t.Error("Dockerfile should install git package")
	}
}

func TestKnownSSHHostKeysComplete(t *testing.T) {
	// Verify that all expected hosts have keys defined
	expectedHosts := []string{"github.com", "gitlab.com", "bitbucket.org"}

	for _, host := range expectedHosts {
		keys, ok := knownSSHHostKeys[host]
		if !ok {
			t.Errorf("missing keys for %s", host)
			continue
		}
		if len(keys) == 0 {
			t.Errorf("empty keys for %s", host)
		}

		// Each host should have at least ed25519 and ecdsa keys
		hasEd25519 := false
		hasEcdsa := false
		for _, key := range keys {
			if strings.Contains(key, "ssh-ed25519") {
				hasEd25519 = true
			}
			if strings.Contains(key, "ecdsa-sha2") {
				hasEcdsa = true
			}
		}
		if !hasEd25519 {
			t.Errorf("%s missing ssh-ed25519 key", host)
		}
		if !hasEcdsa {
			t.Errorf("%s missing ecdsa key", host)
		}
	}
}

func TestGenerateDockerfile_HooksPostBuild(t *testing.T) {
	result, err := GenerateDockerfile(nil, &ImageSpec{
		Hooks: &HooksConfig{
			PostBuild: "git config --global core.autocrlf input",
		},
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}
	if !strings.Contains(result.Dockerfile, "# Build hook: post_build") {
		t.Error("Dockerfile should contain post_build comment")
	}
	if !strings.Contains(result.Dockerfile, "git config --global core.autocrlf input") {
		t.Error("Dockerfile should contain the post_build command")
	}
}

func TestGenerateDockerfile_HooksPostBuildRoot(t *testing.T) {
	result, err := GenerateDockerfile(nil, &ImageSpec{
		Hooks: &HooksConfig{
			PostBuildRoot: "apt-get install -y figlet",
		},
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}
	if !strings.Contains(result.Dockerfile, "# Build hook: post_build_root") {
		t.Error("Dockerfile should contain post_build_root comment")
	}
	if !strings.Contains(result.Dockerfile, "apt-get install -y figlet") {
		t.Error("Dockerfile should contain the post_build_root command")
	}
	if !strings.Contains(result.Dockerfile, "WORKDIR /workspace\nRUN apt-get") {
		t.Error("Dockerfile should set WORKDIR /workspace before post_build_root command")
	}
}

func TestGenerateDockerfile_HooksBothBuild(t *testing.T) {
	result, err := GenerateDockerfile(nil, &ImageSpec{
		Hooks: &HooksConfig{
			PostBuild:     "git config --global core.autocrlf input",
			PostBuildRoot: "apt-get install -y figlet",
		},
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}
	// post_build_root should appear before post_build (root runs first, then user)
	rootIdx := strings.Index(result.Dockerfile, "post_build_root")
	userIdx := strings.Index(result.Dockerfile, "# Build hook: post_build\n")
	if rootIdx == -1 || userIdx == -1 {
		t.Fatal("Both hooks should be present")
	}
	if rootIdx > userIdx {
		t.Error("post_build_root should appear before post_build in Dockerfile")
	}
}

func TestGenerateDockerfile_HooksNil(t *testing.T) {
	result, err := GenerateDockerfile(nil, &ImageSpec{})
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}
	if strings.Contains(result.Dockerfile, "Build hook") {
		t.Error("Dockerfile should not contain build hooks when none configured")
	}
}

func TestGenerateDockerfile_HooksWorkdir(t *testing.T) {
	// Verify that post_build runs in /workspace
	result, err := GenerateDockerfile(nil, &ImageSpec{
		Hooks: &HooksConfig{
			PostBuild: "echo hello",
		},
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}
	// Find the WORKDIR /workspace before the build hook command
	lines := strings.Split(result.Dockerfile, "\n")
	hookIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "echo hello") {
			hookIdx = i
			break
		}
	}
	if hookIdx < 0 {
		t.Fatal("hook command not found in Dockerfile")
	}
	// Walk backwards to find nearest WORKDIR
	foundWorkdir := ""
	for i := hookIdx - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "WORKDIR ") {
			foundWorkdir = strings.TrimSpace(lines[i])
			break
		}
	}
	if foundWorkdir != "WORKDIR /workspace" {
		t.Errorf("post_build hook should run in /workspace, but nearest WORKDIR is %q", foundWorkdir)
	}
}

func TestGenerateDockerfile_HooksPreRunTriggersInit(t *testing.T) {
	// pre_run should trigger moat-init entrypoint even without other init features
	result, err := GenerateDockerfile(nil, &ImageSpec{
		Hooks: &HooksConfig{
			PreRun: "npm install",
		},
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}
	if !strings.Contains(result.Dockerfile, "moat-init") {
		t.Error("Dockerfile should include moat-init entrypoint when pre_run is set")
	}
}

func TestGenerateDockerfile_HooksSingleLine(t *testing.T) {
	result, err := GenerateDockerfile(nil, &ImageSpec{
		Hooks: &HooksConfig{
			PostBuildRoot: "  apt-get install -y figlet  \n",
			PostBuild:     "git config --global pull.rebase true",
		},
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}
	for _, want := range []string{
		"RUN apt-get install -y figlet\n",
		"RUN git config --global pull.rebase true\n",
	} {
		if !strings.Contains(result.Dockerfile, want) {
			t.Errorf("expected Dockerfile to contain %q, got:\n%s", want, result.Dockerfile)
		}
	}
	for name := range result.ContextFiles {
		if strings.HasPrefix(name, "hook-") {
			t.Errorf("single-line hook should not produce a context file, got %q", name)
		}
	}
}

func TestGenerateDockerfile_HooksMultiLine(t *testing.T) {
	// Multi-line hooks (YAML block scalars) ship as scripts, verbatim, so
	// compound commands survive. Regression: a case statement used to be
	// flattened into "case ... in && aarch64) ...", with its ";;" stripped.
	script := `set -e
# comment
case "$(uname -m)" in
  aarch64|arm64) arch=arm64 ;;
  *) arch=other ;;
esac
apt-get install -y \
  curl
`
	result, err := GenerateDockerfile(nil, &ImageSpec{
		Hooks: &HooksConfig{
			PostBuildRoot: script,
			PostBuild:     "touch ~/foo\ntouch ~/bar\n",
		},
	})
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}

	if got := string(result.ContextFiles["hook-post-build-root.sh"]); got != script {
		t.Errorf("post_build_root script not preserved verbatim:\ngot:  %q\nwant: %q", got, script)
	}
	if got := string(result.ContextFiles["hook-post-build.sh"]); got != "touch ~/foo\ntouch ~/bar\n" {
		t.Errorf("post_build script = %q", got)
	}

	for _, want := range []string{
		// Root hook: no chown.
		"# Build hook: post_build_root\nWORKDIR /workspace\nCOPY hook-post-build-root.sh /tmp/hook-post-build-root.sh\nRUN sh -e /tmp/hook-post-build-root.sh && rm -f /tmp/hook-post-build-root.sh\n",
		// User hook: owned by the container user so it can rm from sticky /tmp.
		"USER moatuser\nWORKDIR /workspace\nCOPY --chown=moatuser hook-post-build.sh /tmp/hook-post-build.sh\nRUN sh -e /tmp/hook-post-build.sh && rm -f /tmp/hook-post-build.sh\nUSER root\n",
	} {
		if !strings.Contains(result.Dockerfile, want) {
			t.Errorf("expected Dockerfile to contain:\n%s\ngot:\n%s", want, result.Dockerfile)
		}
	}
	if strings.Contains(result.Dockerfile, "esac") {
		t.Error("multi-line hook body leaked into the Dockerfile")
	}
}

// TestHookScriptShellSemantics runs generated hook scripts the way the image
// build does (sh -e) to check that compound commands work and that a failing
// line still stops the hook, as the old && chain did.
func TestHookScriptShellSemantics(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	run := func(t *testing.T, hook string) (string, error) {
		t.Helper()
		files := map[string][]byte{}
		if hookRunInstructions("post_build", hook, "", files) == "" {
			t.Fatal("no instructions for non-empty hook")
		}
		path := filepath.Join(t.TempDir(), "hook.sh")
		if err := os.WriteFile(path, files["hook-post-build.sh"], 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("sh", "-e", path).CombinedOutput()
		return string(out), err
	}

	t.Run("compound commands", func(t *testing.T) {
		out, err := run(t, "x=b\ncase \"$x\" in\n  a) echo A ;;\n  b) echo B ;;\nesac\nif true; then\n  echo \\\n    yes\nfi\n")
		if err != nil {
			t.Fatalf("script failed: %v\n%s", err, out)
		}
		if out != "B\nyes\n" {
			t.Errorf("output = %q, want %q", out, "B\nyes\n")
		}
	})

	t.Run("failing line stops the hook", func(t *testing.T) {
		out, err := run(t, "echo first\nfalse\necho after\n")
		if err == nil {
			t.Fatalf("expected failure, got success with output %q", out)
		}
		if strings.Contains(out, "after") {
			t.Errorf("commands after a failing line ran: %q", out)
		}
	})
}

func TestGenerateDockerfileYarnPnpmCorepack(t *testing.T) {
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "typescript"},
		{Name: "prettier"},
		{Name: "eslint"},
		{Name: "yarn"},
		{Name: "pnpm"},
	}

	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}

	// Verify npm packages (typescript, prettier, eslint) are grouped
	if !strings.Contains(result.Dockerfile, "npm install -g typescript prettier eslint") {
		t.Error("npm packages should be grouped into single install command")
		t.Logf("Dockerfile:\n%s", result.Dockerfile)
	}

	// Verify yarn is installed via corepack, NOT npm
	if strings.Contains(result.Dockerfile, "npm install -g yarn") {
		t.Error("yarn should NOT be installed via npm (conflicts with corepack)")
	}
	if !strings.Contains(result.Dockerfile, "corepack enable") {
		t.Error("corepack should be enabled for yarn")
	}
	if !strings.Contains(result.Dockerfile, "corepack prepare yarn@stable") {
		t.Error("yarn should be installed via corepack")
	}

	// Verify pnpm is installed via corepack, NOT npm
	if strings.Contains(result.Dockerfile, "npm install -g pnpm") {
		t.Error("pnpm should NOT be installed via npm (conflicts with corepack)")
	}
	if !strings.Contains(result.Dockerfile, "corepack prepare pnpm@latest") {
		t.Error("pnpm should be installed via corepack")
	}
}

func TestGenerateDockerfileNonInteractiveDeps(t *testing.T) {
	// Verify that pnpm and playwright produce non-interactive Dockerfiles:
	// - corepack won't prompt to download package managers
	// - project-local playwright finds pre-installed browsers
	deps := []Dependency{
		{Name: "node", Version: "22"},
		{Name: "pnpm"},
		{Name: "playwright"},
	}

	result, err := GenerateDockerfile(deps, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}

	for _, want := range []string{
		`COREPACK_ENABLE_DOWNLOAD_PROMPT="0"`,
		`PLAYWRIGHT_BROWSERS_PATH="/ms-playwright"`,
	} {
		if !strings.Contains(result.Dockerfile, want) {
			t.Errorf("Dockerfile missing %s\n%s", want, result.Dockerfile)
		}
	}
}

func TestImageSpecNeedsInit(t *testing.T) {
	tests := []struct {
		name       string
		opts       *ImageSpec
		dockerMode DockerMode
		want       bool
	}{
		{"nil opts no docker", nil, "", false},
		{"nil opts with docker", nil, DockerModeHost, true},
		{"empty opts", &ImageSpec{}, "", false},
		{"SSH", &ImageSpec{NeedsSSH: true}, "", true},
		{"ClaudeInit", &ImageSpec{InitProviders: []string{"claude"}}, "", true},
		{"CodexInit", &ImageSpec{InitProviders: []string{"codex"}}, "", true},
		{"GeminiInit", &ImageSpec{InitProviders: []string{"gemini"}}, "", true},
		{"GitIdentity", &ImageSpec{NeedsGitIdentity: true}, "", true},
		{"docker host", &ImageSpec{}, DockerModeHost, true},
		{"docker dind", &ImageSpec{}, DockerModeDind, true},
		{"pre_run hook", &ImageSpec{Hooks: &HooksConfig{PreRun: "npm install"}}, "", true},
		{"post_build only", &ImageSpec{Hooks: &HooksConfig{PostBuild: "echo hi"}}, "", false},
		// NeedsFirewall requires moat-init.sh because strict-policy Apple runs
		// rely on MOAT_EXTRA_HOSTS to write synthetic hostnames to /etc/hosts.
		{"firewall only", &ImageSpec{NeedsFirewall: true}, "", true},
		// Same class: the serial broker URL uses moat-host, which Apple/Docker
		// Desktop runs only resolve via MOAT_EXTRA_HOSTS in moat-init.sh.
		{"serial devices only", &ImageSpec{HasSerialDevices: true}, "", true},
		{"serial devices absent", &ImageSpec{}, "", false},
		// Same class again: a proxy-registered run's HTTP_PROXY uses
		// moat-proxy, which Apple/Docker Desktop runs only resolve via
		// MOAT_EXTRA_HOSTS in moat-init.sh.
		{"proxy only", &ImageSpec{NeedsProxy: true}, "", true},
		{"proxy absent", &ImageSpec{}, "", false},
		{"clipboard", &ImageSpec{NeedsClipboard: true}, "", true},
		// Named volumes require moat-init: it chowns the root-owned volume root to
		// the run user on root-entrypoint runtimes; without it the run hits EACCES.
		{"named volumes", &ImageSpec{HasNamedVolumes: true}, "", true},
		{"no named volumes", &ImageSpec{HasNamedVolumes: false}, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.opts.needsInit(tt.dockerMode)
			if got != tt.want {
				t.Errorf("needsInit() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGenerateDockerfileClipboard(t *testing.T) {
	result, err := GenerateDockerfile(nil, &ImageSpec{NeedsClipboard: true})
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if !strings.Contains(result.Dockerfile, "xvfb") {
		t.Errorf("Dockerfile should install xvfb when NeedsClipboard is true.\nGenerated Dockerfile:\n%s", result.Dockerfile)
	}
	if !strings.Contains(result.Dockerfile, "xclip") {
		t.Errorf("Dockerfile should install xclip when NeedsClipboard is true.\nGenerated Dockerfile:\n%s", result.Dockerfile)
	}
	if !strings.Contains(result.Dockerfile, "ln -s moat-init /usr/local/bin/moat-clipboard-watch") {
		t.Error("clipboard images must install the separate watcher entrypoint")
	}
}

func TestGenerateDockerfileNoClipboard(t *testing.T) {
	result, err := GenerateDockerfile(nil, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile error: %v", err)
	}
	if strings.Contains(result.Dockerfile, "xvfb") {
		t.Errorf("Dockerfile should NOT install xvfb by default.\nGenerated Dockerfile:\n%s", result.Dockerfile)
	}
	if strings.Contains(result.Dockerfile, "moat-clipboard-watch") {
		t.Error("clipboard-disabled images should not install a watcher entrypoint")
	}
}

func TestGenerateDockerfileClipboardNeedsInit(t *testing.T) {
	opts := &ImageSpec{NeedsClipboard: true}
	if !opts.needsInit("") {
		t.Error("NeedsClipboard should trigger needsInit")
	}
}

func TestGenerateDockerfileValidForLegacyBuilder(t *testing.T) {
	// Validate that generated Dockerfiles are parseable by Docker's legacy builder.
	// Every non-blank, non-comment line must either:
	// 1. Start with a known Dockerfile instruction
	// 2. Be a continuation of the previous instruction (previous line ends with \)
	//
	// This catches bugs where shell commands like ARCH=$(uname ...) appear as
	// standalone lines without a RUN prefix, which causes "unknown instruction" errors.
	knownInstructions := map[string]bool{
		"FROM": true, "RUN": true, "CMD": true, "LABEL": true,
		"EXPOSE": true, "ENV": true, "ADD": true, "COPY": true,
		"ENTRYPOINT": true, "VOLUME": true, "USER": true,
		"WORKDIR": true, "ARG": true, "ONBUILD": true,
		"STOPSIGNAL": true, "HEALTHCHECK": true, "SHELL": true,
	}

	// Test with a representative set of dependencies
	testCases := []struct {
		name string
		deps []Dependency
		opts *ImageSpec
	}{
		{
			name: "github binaries with arch detect",
			deps: []Dependency{
				{Name: "go"},
				{Name: "gofumpt"},
				{Name: "goreleaser"},
				{Name: "golangci-lint"},
				{Name: "ripgrep"},
				{Name: "fd"},
				{Name: "bat"},
				{Name: "bun"},
				{Name: "gh"},
				{Name: "sqlc"},
				{Name: "node"},
			},
		},
		{
			name: "custom deps with arch detect",
			deps: []Dependency{
				{Name: "go"},
				{Name: "helm"},
				{Name: "terraform"},
				{Name: "kubectl"},
				{Name: "aws"},
			},
		},
		{
			name: "mixed with SSH and hooks",
			deps: []Dependency{
				{Name: "go"},
				{Name: "gofumpt"},
				{Name: "claude-code"},
				{Name: "node"},
				{Name: "docker", DockerMode: "host"},
			},
			opts: &ImageSpec{
				NeedsSSH: true,
				SSHHosts: []string{"github.com"},
				Hooks:    &HooksConfig{PostBuild: "echo done"},
			},
		},
	}

	for _, buildKit := range []bool{true, false} {
		for _, tc := range testCases {
			name := tc.name
			if buildKit {
				name += "/buildkit"
			} else {
				name += "/legacy"
			}
			t.Run(name, func(t *testing.T) {
				bk := buildKit
				var opts *ImageSpec
				if tc.opts != nil {
					optsCopy := *tc.opts
					opts = &optsCopy
				} else {
					opts = &ImageSpec{}
				}
				opts.UseBuildKit = &bk

				result, err := GenerateDockerfile(tc.deps, opts)
				if err != nil {
					t.Fatalf("GenerateDockerfile error: %v", err)
				}

				lines := strings.Split(result.Dockerfile, "\n")
				inContinuation := false
				for i, line := range lines {
					trimmed := strings.TrimSpace(line)

					// Skip empty lines and comments
					if trimmed == "" || strings.HasPrefix(trimmed, "#") {
						if trimmed == "" {
							inContinuation = false
						}
						continue
					}

					if inContinuation {
						// This line is a continuation of the previous instruction — valid
						inContinuation = strings.HasSuffix(trimmed, "\\")
						continue
					}

					// This line must start with a known Dockerfile instruction
					firstWord := strings.SplitN(trimmed, " ", 2)[0]
					if !knownInstructions[strings.ToUpper(firstWord)] {
						t.Errorf("line %d is not a valid Dockerfile instruction and not a continuation:\n  %s", i+1, line)
					}

					inContinuation = strings.HasSuffix(trimmed, "\\")
				}
			})
		}
	}
}

func TestGenerateDockerfilePiBake(t *testing.T) {
	// With PiBakeSettings, the generated Dockerfile references the pi-config
	// script and the context files include it.
	res, err := GenerateDockerfile(
		[]Dependency{{Name: "pi-cli", Type: TypeNpm, Package: "@earendil-works/pi-coding-agent"}},
		&ImageSpec{PiBakeSettings: true, PiPackages: []string{"npm:@acme/x@1"}, InitProviders: []string{"pi"}},
	)
	if err != nil {
		t.Fatalf("GenerateDockerfile: %v", err)
	}
	if !strings.Contains(res.Dockerfile, "pi-config.sh") {
		t.Errorf("Dockerfile should reference pi-config.sh:\n%s", res.Dockerfile)
	}
	if _, ok := res.ContextFiles["pi-config.sh"]; !ok {
		t.Errorf("context files should include pi-config.sh, got keys %v", piBakeKeysOf(res.ContextFiles))
	}
	// Companion: without PiBakeSettings, neither appears.
	res2, _ := GenerateDockerfile(nil, &ImageSpec{})
	if strings.Contains(res2.Dockerfile, "pi-config.sh") {
		t.Errorf("no bake: Dockerfile should not reference pi-config.sh")
	}
	if _, ok := res2.ContextFiles["pi-config.sh"]; ok {
		t.Errorf("no bake: context files should not include pi-config.sh")
	}
}

func piBakeKeysOf(m map[string][]byte) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}

// TestEntrypointBinaryArchSupport pins the companion to the fail-open fix:
// every architecture with an embedded blob resolves, and an unsupported
// GOARCH is a hard error rather than an entrypoint-less image.
func TestEntrypointBinaryArchSupport(t *testing.T) {
	for _, goarch := range []string{"amd64", "arm64"} {
		b, err := entrypointBinary(goarch)
		if err != nil {
			t.Errorf("entrypointBinary(%q) error: %v", goarch, err)
		}
		if len(b) == 0 {
			t.Errorf("entrypointBinary(%q) returned no bytes", goarch)
		}
	}
	if _, err := entrypointBinary("riscv64"); err == nil {
		t.Error("entrypointBinary(\"riscv64\") succeeded; want a hard error")
	}
	// Companion: the unsupported-arch error must surface through
	// GenerateDockerfile rather than being swallowed. Simulate by asserting a
	// normal build still returns the entrypoint context file.
	res, err := GenerateDockerfile(nil, &ImageSpec{NeedsSSH: true})
	if err != nil {
		t.Fatalf("GenerateDockerfile(SSH): %v", err)
	}
	if _, ok := res.ContextFiles["moat-init"]; !ok {
		t.Error("init-needing build did not install the moat-init binary")
	}
}

// TestGenerateDockerfileClaudeCodeInstallsZstd pins the compressed-download
// optimization: the Claude Code installer only uses its ~84 MB .zst blob when
// `zstd` is on PATH; otherwise it fetches the ~240 MB raw binary. The companion
// asserts zstd is not dragged into unrelated images.
func TestGenerateDockerfileClaudeCodeInstallsZstd(t *testing.T) {
	withClaude, err := GenerateDockerfile([]Dependency{{Name: "claude-code"}}, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile(claude-code): %v", err)
	}
	if !strings.Contains(withClaude.Dockerfile, "zstd") {
		t.Error("claude-code build must install zstd so the installer takes its compressed path")
	}

	without, err := GenerateDockerfile([]Dependency{{Name: "node", Version: "22"}}, nil)
	if err != nil {
		t.Fatalf("GenerateDockerfile(node): %v", err)
	}
	if strings.Contains(without.Dockerfile, "zstd") {
		t.Error("zstd should only be added for claude-code")
	}
}

func TestGenerateDockerfileHomeWritableForAnyUID(t *testing.T) {
	// On Linux bind mode the container runs as the workspace owner's UID, not
	// moatuser, so home directories must allow creating and replacing files
	// after every step that writes there. Existing file modes must be preserved.
	chmod := "RUN find /home/moatuser -type d -exec chmod a+rwx {} +"
	tests := []struct {
		name string
		spec *ImageSpec
	}{
		{"with init entrypoint", &ImageSpec{InitProviders: []string{"claude"}}},
		{"without init entrypoint", &ImageSpec{}},
		{"with build hooks", &ImageSpec{Hooks: &HooksConfig{PostBuild: "touch ~/.private"}}},
		{"with plugins", &ImageSpec{
			ClaudeMarketplaces: []claude.MarketplaceConfig{{Name: "m", Source: "github", Repo: "o/r"}},
			ClaudePlugins:      []string{"p@m"},
			InitProviders:      []string{"claude"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := GenerateDockerfile([]Dependency{{Name: "node", Version: "22"}, {Name: "claude-code"}}, tt.spec)
			if err != nil {
				t.Fatalf("GenerateDockerfile error: %v", err)
			}
			df := result.Dockerfile
			idx := strings.Index(df, chmod)
			if idx < 0 {
				t.Fatalf("Dockerfile missing %q:\n%s", chmod, df)
			}
			// ~/.codex must exist in the image: otherwise Docker creates it as
			// root when bind-mounting ~/.codex/sessions, and a non-moatuser UID
			// cannot stage config.toml into it.
			if !strings.Contains(df, "/home/moatuser/.codex") {
				t.Errorf("Dockerfile does not pre-create /home/moatuser/.codex:\n%s", df)
			}
			// It must come after the last step that writes into the home as
			// moatuser, or those directories stay unwritable for other UIDs.
			for _, marker := range []string{"claude-plugins.sh", "useradd", "touch ~/.private"} {
				if last := strings.LastIndex(df, marker); last > idx {
					t.Errorf("%q appears after the chmod; home directories it creates stay unwritable", marker)
				}
			}
		})
	}
}

// Execute the generated permission step against a real tree: private files,
// executable files, and symlink targets must keep their original modes.
func TestHomeDirectoryPermissionsPreserveFiles(t *testing.T) {
	result, err := GenerateDockerfile(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(result.Dockerfile, "# Make home directories writable")
	if !ok {
		t.Fatal("missing home permission step")
	}
	_, tail, _ = strings.Cut(tail, "\nRUN ")
	command, _, _ := strings.Cut(tail, "\n")
	home := t.TempDir()
	outside := t.TempDir()
	outsideInfo, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "linked")); err != nil {
		t.Fatal(err)
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]os.FileMode{
		filepath.Join(sshDir, "config"):     0o600,
		filepath.Join(sshDir, "id_ed25519"): 0o600,
		filepath.Join(home, ".claude.json"): 0o600,
		filepath.Join(home, "tool"):         0o755,
		filepath.Join(outside, "private"):   0o600,
	}
	for path, mode := range files {
		if err := os.WriteFile(path, []byte("unchanged"), mode); err != nil {
			t.Fatal(err)
		}
	}
	command = strings.ReplaceAll(command, "/home/moatuser", `"$MOAT_TEST_HOME"`)
	cmd := exec.Command("sh", "-c", command)
	cmd.Env = append(os.Environ(), "MOAT_TEST_HOME="+home)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("permission step: %v\n%s", err, out)
	}
	for path, want := range files {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", path, got, want)
		}
	}
	for path, want := range map[string]os.FileMode{home: 0o777, sshDir: 0o777, outside: outsideInfo.Mode().Perm()} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %o, want %o", path, info.Mode().Perm(), want)
		}
	}
}
