// internal/deps/dockerfile.go
package deps

import (
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/majorcontext/moat/internal/initbin"
	"github.com/majorcontext/moat/internal/providers/claude"
	"github.com/majorcontext/moat/internal/providers/pi"
)

// HooksConfig holds hook commands for Dockerfile generation and image tagging.
// This mirrors config.HooksConfig to avoid circular imports.
type HooksConfig struct {
	PostBuild     string
	PostBuildRoot string
	PreRun        string
}

// DockerfileResult contains the generated Dockerfile and any additional context files
// that should be placed alongside the Dockerfile in the build context directory.
type DockerfileResult struct {
	// Dockerfile is the generated Dockerfile content.
	Dockerfile string

	// ContextFiles maps relative file paths to their contents.
	// These files should be written to the build context directory
	// alongside the Dockerfile (e.g., "moat-init" → entrypoint binary).
	ContextFiles map[string][]byte
}

// ValidateEntrypoint rejects development placeholders before building or using
// a cached image. Dockerfile generation remains available for inspection.
func (r *DockerfileResult) ValidateEntrypoint() error {
	if initbin.IsStub(r.ContextFiles["moat-init"]) {
		return fmt.Errorf("moat-init stub embedded — rebuild moat via 'make build' (runs go generate ./internal/initbin)")
	}
	return nil
}

const defaultBaseImage = "debian:bookworm-slim"

// knownSSHHostKeys maps hostnames to their SSH public keys.
// These are embedded to avoid network calls during image build and to ensure
// security (no TOFU - Trust On First Use vulnerability).
// Keys sourced from official documentation:
// - GitHub: https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints
// - GitLab: https://docs.gitlab.com/ee/user/gitlab_com/#ssh-host-keys-fingerprints
// - Bitbucket: https://support.atlassian.com/bitbucket-cloud/docs/configure-ssh-and-two-step-verification/
var knownSSHHostKeys = map[string][]string{
	"github.com": {
		"github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
		"github.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=",
		"github.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCj7ndNxQowgcQnjshcLrqPEiiphnt+VTTvDP6mHBL9j1aNUkY4Ue1gvwnGLVlOhGeYrnZaMgRK6+PKCUXaDbC7qtbW8gIkhL7aGCsOr/C56SJMy/BCZfxd1nWzAOxSDPgVsmerOBYfNqltV9/hWCqBywINIR+5dIg6JTJ72pcEpEjcYgXkE2YEFXV1JHnsKgbLWNlhScqb2UmyRkQyytRLtL+38TGxkxCflmO+5Z8CSSNY7GidjMIZ7Q4zMjA2n1nGrlTDkzwDCsw+wqFPGQA179cnfGWOWRVruj16z6XyvxvjJwbz0wQZ75XK5tKSb7FNyeIEs4TT4jk+S4dhPeAUC5y+bDYirYgM4GC7uEnztnZyaVWQ7B381AK4Qdrwt51ZqExKbQpTUNn+EjqoTwvqNj4kqx5QUCI0ThS/YkOxJCXmPUWZbhjpCg56i+2aB6CmK2JGhn57K5mj0MNdBXA4/WnwH6XoPWJzK5Nyu2zB3nAZp+S5hpQs+p1vN1/wsjk=",
	},
	"gitlab.com": {
		"gitlab.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAfuCHKVTjquxvt6CM6tdG4SLp1Btn/nOeHHE5UOzRdf",
		"gitlab.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBFSMqzJeV9rUzU4kWitGjeR4PWSa29SPqJ1fVkhtj3Hw9xjLVXVYrU9QlYWrOLXBpQ6KWjbjTDTdDkoohFzgbEY=",
		"gitlab.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCsj2bNKTBSpIYDEGk9KxsGh3mySTRgMtXL583qmBpzeQ+jqCMRgBqB98u3z++J1sKlXHWfM9dyhSevkMwSbhoR8XIq/U0tCNyokEi/ueaBMCvbcTHhO7FcwzY92WK4Yt0aGROY5qX2UKSeOvuP4D6TPqKF1onrSzH9bx9XUf2lEdWT/ia1NEKjunUqu1xOB/StKDHMoX4/OKyIzuS0q/T1zOATthvasJFoPrAjkohTyaDUz2LN5JoH839hViyEG82yB+MjcFV5MU3N1l1QL3cVUCh93xSaua1N85qivl+siMkPGbO5xR/En4iEY6K2XPASUEMaieWVNTRCtJ4S8H+9",
	},
	"bitbucket.org": {
		"bitbucket.org ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIazEu89wgQZ4bqs3d63QSMzYVa0MuJ2e2gKTKqu+UUO",
		"bitbucket.org ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBPIQmuzMBuKdWeF4+a2sjSSpBK0iqitSQ+5BM9KhpexuGt20JpTVM7u5BDZngncgrqDMbWdxMWWOGtZ9UgbqgZE=",
		"bitbucket.org ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQDQeJzhupRu0u0cdegZIa8e86EG2qOCsIsD1Xw0xSeiPDlCr7kq97NLmMbpKTX6Esc30NuoqEEHCuc7yWtwp8dI76EEEB1VqY9QJq6vk+aySyboD5QF61I/1WeTwu+deCbgKMGbUijeXhtfbxSxm6JwGrXrhBdofTsbKRUsrN1WoNgUa8uqN1Vx6WAJw1JHPhglEGGHea6QICwJOAr/6mrui/oB7pkaWKHj3z7d1IC4KWLtY47elvjbaTlkN04Kc/5LFEirorGYVbt15kAUlqGM65pk6ZBxtaO3+30LVlORZkxOh+LKL/BvbZ/iRNhItLqNyieoQj/uh/7Iv4uyH/cV/0b4WDSd3DptigWq84lJubb9t/DnZlrJazxyDCulTmKdOR7vs9gMTo+uoIrPSb8ScTtvw65+odKAlBj59dhnVp9zd7QUojOpXlL62Aw56U4oO+FALuevvMjiWeavKhJqlR7i5n9srYcrNV7ttmDw7kf/97P5zauIhxcjX+xHv4M=",
	},
}

// runtimeBaseImage returns the official Docker image for a runtime, or empty string
// if we should fall back to installing on Debian.
func runtimeBaseImage(name, version string) string {
	switch name {
	case "python":
		// Use slim variant - Debian-based, has apt, much smaller than full image
		return fmt.Sprintf("python:%s-slim", version)
	case "node":
		// Use slim variant - Debian-based, has apt
		return fmt.Sprintf("node:%s-slim", version)
	case "go":
		// Official golang image is Debian-based
		return fmt.Sprintf("golang:%s", version)
	default:
		return ""
	}
}

// containerUser is the non-root user created in generated images.
// Using UID 5000 to avoid collision with existing users in base images.
// Many base images have a default user at UID 1000, and deleting that user
// doesn't change ownership of their files - the new user would inherit access.
// UID 5000 is safely above the typical user range (1000-4999).
const (
	containerUser = "moatuser"
	containerUID  = "5000"
)

// categorizedDeps holds dependencies sorted by type for Dockerfile generation.
type categorizedDeps struct {
	aptPkgs        []string
	runtimes       []Dependency
	githubBins     []Dependency
	npmPkgs        []Dependency
	goInstallPkgs  []Dependency
	uvToolPkgs     []Dependency
	customDeps     []Dependency
	userCustomDeps []Dependency
	dynamicNpm     []Dependency
	dynamicPip     []Dependency
	dynamicUv      []Dependency
	dynamicCargo   []Dependency
	dynamicGo      []Dependency
	dockerMode     DockerMode // empty string means no docker, "host" or "dind" otherwise
}

// categorizeDeps sorts dependencies into categories for optimal Dockerfile layer caching.
func categorizeDeps(deps []Dependency) categorizedDeps {
	var c categorizedDeps
	for _, dep := range deps {
		if dep.IsDynamic() {
			//nolint:exhaustive // gated by dep.IsDynamic(); only TypeDynamic* values reach here
			switch dep.Type {
			case TypeDynamicNpm:
				c.dynamicNpm = append(c.dynamicNpm, dep)
			case TypeDynamicPip:
				c.dynamicPip = append(c.dynamicPip, dep)
			case TypeDynamicUv:
				c.dynamicUv = append(c.dynamicUv, dep)
			case TypeDynamicCargo:
				c.dynamicCargo = append(c.dynamicCargo, dep)
			case TypeDynamicGo:
				c.dynamicGo = append(c.dynamicGo, dep)
			}
			continue
		}

		spec, _ := GetSpec(dep.Name)
		switch spec.Type {
		case TypeApt:
			c.aptPkgs = append(c.aptPkgs, aptPackage(spec, dep.Version))
		case TypeRuntime:
			c.runtimes = append(c.runtimes, dep)
		case TypeGithubBinary:
			c.githubBins = append(c.githubBins, dep)
		case TypeNpm:
			c.npmPkgs = append(c.npmPkgs, dep)
		case TypeGoInstall:
			c.goInstallPkgs = append(c.goInstallPkgs, dep)
		case TypeUvTool:
			c.uvToolPkgs = append(c.uvToolPkgs, dep)
		case TypeCustom:
			if spec.UserInstall {
				// The Claude Code native installer downloads a ~240 MB binary
				// uncompressed, or ~84 MB through its zstd path — but it only
				// takes the zstd path when `zstd` is on PATH. Install it in the
				// root apt layer so claude-code builds fetch the smaller blob.
				if dep.Name == "claude-code" && !slices.Contains(c.aptPkgs, "zstd") {
					c.aptPkgs = append(c.aptPkgs, "zstd")
				}
				c.userCustomDeps = append(c.userCustomDeps, dep)
			} else {
				c.customDeps = append(c.customDeps, dep)
			}
		case TypeDocker:
			c.dockerMode = dep.DockerMode
		case TypeMeta:
			// Meta dependencies are expanded during parsing/validation
		default:
			// Other types (services, dynamic — handled above) need no
			// Dockerfile categorization here.
		}
	}
	return c
}

// writeDynamicDeps writes install commands for a slice of dynamic dependencies.
func writeDynamicDeps(b *strings.Builder, comment string, deps []Dependency) {
	if len(deps) == 0 {
		return
	}
	b.WriteString("# ")
	b.WriteString(comment)
	b.WriteString("\n")
	for _, dep := range deps {
		b.WriteString(getDynamicPackageCommands(dep).FormatForDockerfile())
	}
	b.WriteString("\n")
}

// GenerateDockerfile creates a Dockerfile for the given dependencies.
func GenerateDockerfile(deps []Dependency, opts *ImageSpec) (*DockerfileResult, error) {
	if opts == nil {
		opts = &ImageSpec{}
	}
	var b strings.Builder
	contextFiles := make(map[string][]byte)

	c := categorizeDeps(deps)

	// Add SSH packages if SSH grants are present
	if opts.NeedsSSH {
		c.aptPkgs = append(c.aptPkgs, "openssh-client", "socat")
	}

	// Note: Docker CLI is installed separately from Docker's official repo,
	// not via apt, to ensure a recent version compatible with modern daemons.

	// Determine base image and write header.
	// A user-specified base image overrides automatic runtime selection.
	var baseImage string
	var baseRuntime *Dependency
	if opts.BaseImage != "" {
		baseImage = opts.BaseImage
	} else {
		baseImage, baseRuntime = selectBaseImage(c.runtimes)
	}
	b.WriteString("FROM " + baseImage + "\n\n")
	b.WriteString("ENV DEBIAN_FRONTEND=noninteractive\n\n")

	// Add iptables when firewall is needed
	if opts.NeedsFirewall {
		c.aptPkgs = append(c.aptPkgs, "iptables")
	}

	// Add Xvfb and xclip when clipboard bridging is enabled
	if opts.NeedsClipboard {
		c.aptPkgs = append(c.aptPkgs, "xvfb", "xclip")
	}

	// Write all sections
	writeAllAptPackages(&b, c.aptPkgs, opts.useBuildKit())
	writeUserSetup(&b)
	writeDockerCLI(&b, c.dockerMode)
	writeRuntimes(&b, c.runtimes, baseRuntime)
	writeGithubBinaries(&b, c.githubBins)
	writeNpmPackages(&b, c.npmPkgs)
	writeGoInstallPackages(&b, c.goInstallPkgs)
	writeCustomDeps(&b, c.customDeps)
	writeUvToolPackages(&b, c.uvToolPkgs)
	// SSH known hosts must be written before plugin installation so that
	// any in-container git clone fallback can verify SSH host keys.
	// This runs as root (writes to /etc/ssh/).
	writeSSHKnownHosts(&b, opts.SSHHosts)

	// User-space custom deps (install-as: user) run as moatuser
	writeUserCustomDeps(&b, c.userCustomDeps)
	pluginResult := claude.GenerateDockerfileSnippet(opts.ClaudeMarketplaces, opts.ClaudePlugins, containerUser)
	b.WriteString(pluginResult.DockerfileSnippet)
	if pluginResult.ScriptName != "" {
		contextFiles[pluginResult.ScriptName] = pluginResult.ScriptContent
	}
	for name, content := range pluginResult.ExtraContextFiles {
		contextFiles[name] = content
	}

	// Pi: bake safe global settings + declared packages at build time.
	var piResult pi.SnippetResult
	if opts.PiBakeSettings {
		piResult = pi.GenerateDockerfileSnippet(opts.PiPackages, containerUser)
		b.WriteString(piResult.DockerfileSnippet)
		if piResult.ScriptName != "" {
			contextFiles[piResult.ScriptName] = piResult.ScriptContent
		}
	}

	// Restore root context only if user-space sections switched to moatuser
	// and subsequent sections need root access. This avoids redundant
	// USER root → USER moatuser transitions in the generated Dockerfile.
	inUserContext := len(c.userCustomDeps) > 0 || pluginResult.DockerfileSnippet != "" || piResult.DockerfileSnippet != ""
	if inUserContext {
		hasDynamicDeps := len(c.dynamicNpm)+len(c.dynamicPip)+len(c.dynamicUv)+len(c.dynamicCargo)+len(c.dynamicGo) > 0
		hasBuildHooks := opts.Hooks != nil && (opts.Hooks.PostBuildRoot != "" || opts.Hooks.PostBuild != "")
		if hasDynamicDeps || hasBuildHooks || opts.needsInit(c.dockerMode) {
			b.WriteString("USER root\n\n")
		}
	}

	// Dynamic package manager dependencies
	writeDynamicDeps(&b, "npm packages (dynamic)", c.dynamicNpm)
	writeDynamicDeps(&b, "pip packages (dynamic)", c.dynamicPip)
	writeDynamicDeps(&b, "uv packages (dynamic)", c.dynamicUv)
	writeDynamicDeps(&b, "cargo packages (dynamic)", c.dynamicCargo)
	writeDynamicDeps(&b, "go packages (dynamic)", c.dynamicGo)

	// User-defined build hooks
	writeBuildHooks(&b, opts.Hooks, contextFiles)

	// Finalize with entrypoint and user setup
	if err := writeEntrypoint(&b, opts, c.dockerMode, contextFiles); err != nil {
		return nil, err
	}

	return &DockerfileResult{
		Dockerfile:   b.String(),
		ContextFiles: contextFiles,
	}, nil
}

// selectBaseImage determines the base image based on runtime dependencies.
// Returns the image name and the runtime dependency provided by it (if any).
func selectBaseImage(runtimes []Dependency) (string, *Dependency) {
	if len(runtimes) != 1 {
		return defaultBaseImage, nil
	}

	rt := runtimes[0]
	spec, _ := GetSpec(rt.Name)
	version := rt.Version
	if version == "" {
		version = spec.Default
	}
	// Use the original (pre-resolution) version for Docker image tags.
	// Docker Hub maintains floating tags (e.g., python:3.11-slim) that always
	// point to the latest built images. Using resolved patch versions
	// (e.g., python:3.11.15-slim) can fail when a new patch is released
	// upstream but Docker Hub hasn't built the image yet.
	imageVersion := rt.OriginalVersion
	if imageVersion == "" {
		imageVersion = version
	}
	if img := runtimeBaseImage(rt.Name, imageVersion); img != "" {
		return img, &rt
	}
	return defaultBaseImage, nil
}

// baseAptPackages are always installed regardless of user configuration.
// iptables is NOT included here; it is added conditionally via NeedsFirewall.
// procps provides ps, required by agents that track background server processes.
var baseAptPackages = []string{"ca-certificates", "curl", "gnupg", "gosu", "procps", "unzip"}

// writeAllAptPackages writes a single apt-get install layer combining base and user packages.
// Uses BuildKit cache mounts for apt to speed up rebuilds when useBuildKit is true.
func writeAllAptPackages(b *strings.Builder, userPkgs []string, useBuildKit bool) {
	allPkgs := make([]string, 0, len(baseAptPackages)+len(userPkgs))
	allPkgs = append(allPkgs, baseAptPackages...)
	allPkgs = append(allPkgs, userPkgs...)
	sort.Strings(allPkgs)

	b.WriteString("# System packages\n")
	if useBuildKit {
		b.WriteString("RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \\\n")
		b.WriteString("    --mount=type=cache,target=/var/lib/apt,sharing=locked \\\n")
		b.WriteString("    apt-get update \\\n")
	} else {
		b.WriteString("RUN apt-get update \\\n")
	}
	b.WriteString("    && apt-get install -y --no-install-recommends \\\n")
	for i, pkg := range allPkgs {
		// Omit trailing backslash on last package when using BuildKit (no cleanup command follows).
		if i < len(allPkgs)-1 || !useBuildKit {
			b.WriteString("       " + shellQuote(pkg) + " \\\n")
		} else {
			b.WriteString("       " + shellQuote(pkg) + "\n\n")
		}
	}
	if !useBuildKit {
		b.WriteString("    && rm -rf /var/lib/apt/lists/*\n\n")
	}
}

// writeUserSetup writes the non-root user creation commands.
func writeUserSetup(b *strings.Builder) {
	b.WriteString("# Create non-root user\n")
	b.WriteString(fmt.Sprintf("RUN existing_user=$(getent passwd %s | cut -d: -f1) && \\\n", containerUID))
	b.WriteString("    if [ -n \"$existing_user\" ]; then \\\n")
	b.WriteString("      echo \"Removing existing user $existing_user with UID " + containerUID + "\" && \\\n")
	b.WriteString("      userdel -r \"$existing_user\" || echo \"Warning: failed to remove user $existing_user\"; \\\n")
	b.WriteString("    fi && \\\n")
	b.WriteString(fmt.Sprintf("    useradd -m -u %s -s /bin/bash %s && \\\n", containerUID, containerUser))
	// Pre-create the directories that run mounts land inside (~/.claude/projects
	// for Claude log sync, ~/.codex/sessions for Codex session sync). Otherwise
	// Docker creates the missing parents as root when it sets up the bind
	// mount, and the container user cannot stage agent config into them.
	b.WriteString(fmt.Sprintf("    mkdir -p /home/%s/.claude/projects /home/%s/.codex /home/%s/.config && \\\n", containerUser, containerUser, containerUser))
	b.WriteString(fmt.Sprintf("    chown -R %s:%s /home/%s/.claude /home/%s/.codex /home/%s/.config\n\n", containerUser, containerUser, containerUser, containerUser, containerUser))
}

// writeDockerCLI installs Docker CLI from Docker's official repository.
// We use the official repo instead of the docker.io apt package because
// the apt package is often too old and incompatible with modern Docker daemons.
//
// For host mode: Installs docker-ce-cli only (talks to host daemon via socket).
// For dind mode: Installs docker-ce-cli + docker-ce (daemon) + containerd.io.
func writeDockerCLI(b *strings.Builder, mode DockerMode) {
	if mode == "" {
		return
	}

	// Determine which packages to install based on mode
	packages := "docker-ce-cli"
	comment := "Docker CLI (from official Docker repo for up-to-date version)"
	if mode == DockerModeDind {
		packages = "docker-ce docker-ce-cli containerd.io docker-buildx-plugin"
		comment = "Docker daemon + CLI + buildx (from official Docker repo for dind mode)"
	}

	b.WriteString("# " + comment + "\n")
	b.WriteString("RUN install -m 0755 -d /etc/apt/keyrings \\\n")
	b.WriteString("    && curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc \\\n")
	b.WriteString("    && chmod a+r /etc/apt/keyrings/docker.asc \\\n")
	b.WriteString("    && echo \"deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian bookworm stable\" > /etc/apt/sources.list.d/docker.list \\\n")
	b.WriteString("    && apt-get update \\\n")
	b.WriteString("    && apt-get install -y --no-install-recommends " + packages + " \\\n")
	b.WriteString("    && rm -rf /var/lib/apt/lists/*\n\n")
}

// writeRuntimes writes runtime installation commands, skipping those provided by base image.
func writeRuntimes(b *strings.Builder, runtimes []Dependency, baseRuntime *Dependency) {
	for _, dep := range runtimes {
		if baseRuntime != nil && dep.Name == baseRuntime.Name {
			b.WriteString(fmt.Sprintf("# %s runtime (provided by base image)\n\n", dep.Name))
			continue
		}

		spec, _ := GetSpec(dep.Name)
		version := dep.Version
		if version == "" {
			version = spec.Default
		}
		b.WriteString(fmt.Sprintf("# %s runtime\n", dep.Name))
		b.WriteString(getRuntimeCommands(dep.Name, version).FormatForDockerfile())
		b.WriteString("\n")
	}
}

// writeGithubBinaries writes GitHub binary download commands.
func writeGithubBinaries(b *strings.Builder, deps []Dependency) {
	for _, dep := range deps {
		spec, _ := GetSpec(dep.Name)
		version := dep.Version
		if version == "" {
			version = spec.Default
		}
		b.WriteString(fmt.Sprintf("# %s\n", dep.Name))
		b.WriteString(getGithubBinaryCommands(dep.Name, version, spec).FormatForDockerfile())
		envKeys := make([]string, 0, len(spec.Env))
		for k := range spec.Env {
			envKeys = append(envKeys, k)
		}
		sort.Strings(envKeys)
		for _, k := range envKeys {
			b.WriteString(fmt.Sprintf("ENV %s=\"%s\"\n", k, spec.Env[k]))
		}
		b.WriteString("\n")
	}
}

// writeNpmPackages writes npm global package installation.
func writeNpmPackages(b *strings.Builder, deps []Dependency) {
	if len(deps) == 0 {
		return
	}
	pkgNames := make([]string, 0, len(deps))
	for _, dep := range deps {
		spec, _ := GetSpec(dep.Name)
		pkg := spec.Package
		if pkg == "" {
			pkg = dep.Name
		}
		// Version precedence matches the other writers: an explicit
		// `name@version` in moat.yaml, else the registry's pin, else whatever
		// npm resolves as latest.
		version := dep.Version
		if version == "" {
			version = spec.Default
		}
		if version != "" {
			pkg = pkg + "@" + version
		}
		pkgNames = append(pkgNames, pkg)
	}
	b.WriteString("# npm packages\n")
	b.WriteString("RUN npm install -g " + strings.Join(pkgNames, " ") + "\n\n")
}

// writeGoInstallPackages writes go install commands.
func writeGoInstallPackages(b *strings.Builder, deps []Dependency) {
	if len(deps) == 0 {
		return
	}
	b.WriteString("# go install packages\n")
	for _, dep := range deps {
		spec, _ := GetSpec(dep.Name)
		version := dep.Version
		if version == "" {
			version = spec.Default
		}
		b.WriteString(getGoInstallCommands(spec, version).FormatForDockerfile())
	}
	b.WriteString("\n")
}

// writeCustomDeps writes custom dependency installation commands.
func writeCustomDeps(b *strings.Builder, deps []Dependency) {
	for _, dep := range deps {
		spec, _ := GetSpec(dep.Name)
		version := dep.Version
		if version == "" {
			version = spec.Default
		}
		b.WriteString(fmt.Sprintf("# %s (custom)\n", dep.Name))
		b.WriteString(getCustomCommands(dep.Name, version).FormatForDockerfile())
		b.WriteString("\n")
	}
}

// writeUvToolPackages writes uv tool package installation.
func writeUvToolPackages(b *strings.Builder, deps []Dependency) {
	if len(deps) == 0 {
		return
	}
	b.WriteString("# uv tool packages\n")
	for _, dep := range deps {
		spec, _ := GetSpec(dep.Name)
		b.WriteString(getUvToolCommands(dep.Name, dep.Version, spec).FormatForDockerfile())
	}
	b.WriteString("\n")
}

// writeUserCustomDeps writes custom dependencies that require user-space installation.
// These are deps with user-install: true in the registry, meaning their installers
// write to $HOME and must run as the container user (moatuser) instead of root.
func writeUserCustomDeps(b *strings.Builder, deps []Dependency) {
	if len(deps) == 0 {
		return
	}
	b.WriteString(fmt.Sprintf("USER %s\n", containerUser))
	b.WriteString(fmt.Sprintf("WORKDIR /home/%s\n", containerUser))
	for _, dep := range deps {
		spec, _ := GetSpec(dep.Name)
		version := dep.Version
		if version == "" {
			version = spec.Default
		}
		b.WriteString(fmt.Sprintf("# %s (user-space)\n", dep.Name))
		cmds := getCustomCommands(dep.Name, version)
		for _, cmd := range cmds.Commands {
			b.WriteString("RUN " + cmd + "\n")
		}
		envKeys := make([]string, 0, len(cmds.EnvVars))
		for k := range cmds.EnvVars {
			envKeys = append(envKeys, k)
		}
		sort.Strings(envKeys)
		for _, k := range envKeys {
			b.WriteString(fmt.Sprintf("ENV %s=\"%s\"\n", k, cmds.EnvVars[k]))
		}
	}
	b.WriteString("\n")
}

// writeSSHKnownHosts writes known SSH host keys to /etc/ssh/ssh_known_hosts.
// Only hosts with known keys are written; unknown hosts are skipped.
func writeSSHKnownHosts(b *strings.Builder, hosts []string) {
	if len(hosts) == 0 {
		return
	}

	// Collect keys for granted hosts
	var keys []string
	for _, host := range hosts {
		if hostKeys, ok := knownSSHHostKeys[host]; ok {
			keys = append(keys, hostKeys...)
		}
	}

	if len(keys) == 0 {
		return
	}

	// Write keys to /etc/ssh/ssh_known_hosts
	b.WriteString("# SSH known hosts for granted SSH hosts\n")
	b.WriteString("RUN mkdir -p /etc/ssh && \\\n")
	for i, key := range keys {
		escaped := strings.ReplaceAll(key, "'", "'\"'\"'")
		if i < len(keys)-1 {
			b.WriteString(fmt.Sprintf("    echo '%s' >> /etc/ssh/ssh_known_hosts && \\\n", escaped))
		} else {
			b.WriteString(fmt.Sprintf("    echo '%s' >> /etc/ssh/ssh_known_hosts\n", escaped))
		}
	}
	b.WriteString("\n")
}

// writeBuildHooks writes user-defined build hook RUN commands.
// post_build_root runs as root, post_build runs as the container user.
// Both run after all dependency installation is complete.
//
// Multi-line hooks (YAML block scalars) are shipped as script files in the
// build context rather than flattened into one RUN line, so shell compound
// commands (case/if/for/while, functions), comments and backslash
// continuations keep their meaning.
func writeBuildHooks(b *strings.Builder, hooks *HooksConfig, contextFiles map[string][]byte) {
	if hooks == nil {
		return
	}
	if hooks.PostBuildRoot == "" && hooks.PostBuild == "" {
		return
	}

	if run := hookRunInstructions("post_build_root", hooks.PostBuildRoot, "", contextFiles); run != "" {
		b.WriteString("# Build hook: post_build_root\n")
		b.WriteString("WORKDIR /workspace\n")
		b.WriteString(run + "\n")
	}

	if run := hookRunInstructions("post_build", hooks.PostBuild, containerUser, contextFiles); run != "" {
		b.WriteString("# Build hook: post_build\n")
		b.WriteString(fmt.Sprintf("USER %s\n", containerUser))
		b.WriteString("WORKDIR /workspace\n")
		b.WriteString(run)
		b.WriteString("USER root\n\n")
	}
}

// hookRunInstructions returns the Dockerfile instructions that execute a build
// hook, or "" for an empty hook. A single-line hook becomes one RUN instruction
// with the command verbatim. A multi-line hook is added to contextFiles as
// hook-<name>.sh, COPYed into the image and run with `sh -e`, so it stops at
// the first failing command, as a chain of && would, while the shell parses
// the script whole. owner, when set, is the --chown user for the script, so a
// non-root hook can remove it from the sticky /tmp afterwards.
func hookRunInstructions(name, cmd, owner string, contextFiles map[string][]byte) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	if !strings.Contains(cmd, "\n") {
		return "RUN " + cmd + "\n"
	}
	file := "hook-" + strings.ReplaceAll(name, "_", "-") + ".sh"
	contextFiles[file] = []byte(cmd + "\n")
	chown := ""
	if owner != "" {
		chown = "--chown=" + owner + " "
	}
	return fmt.Sprintf("COPY %s%s /tmp/%s\nRUN sh -e /tmp/%s && rm -f /tmp/%s\n", chown, file, file, file, file)
}

// writeEntrypoint writes the entrypoint configuration and working directory.
// When the init entrypoint is needed, the compiled moat-init binary
// (cmd/moat-init, embedded in internal/initbin) is added as a context file
// and COPYed to /usr/local/bin/moat-init as the image ENTRYPOINT. Copying a
// prebuilt binary rather than embedding a large base64 blob inline in a RUN
// command avoids the gRPC transport errors Apple's container builder hits;
// everything is materialized from bytes in the moat host binary and COPY'd
// from the local build context — zero network at image build time.
//
// The binary is arch-matched: run images are always built for linux/amd64 or
// linux/arm64 (see container.dockerBuildManager), so the runtime.GOARCH blob
// from internal/initbin is the right one. A host whose GOARCH has no embedded
// blob cannot produce a correct entrypoint, and building an image without one
// would run the base image's command as root with none of the entrypoint's
// setup — so this fails the build instead of emitting an entrypoint-less image.
func writeEntrypoint(b *strings.Builder, opts *ImageSpec, dockerMode DockerMode, contextFiles map[string][]byte) error {
	// On native Linux Docker the container runs as the workspace owner's UID
	// (not 5000) so bind-mounted files keep host ownership. When that UID has
	// no passwd entry, moat-init stages agent config under /home/moatuser.
	// Writable directories let it replace foreign-owned files without changing
	// file modes baked by installers or build hooks (SSH rejects writable config
	// files and private keys). Run last to cover directories those steps create.
	b.WriteString("# Make home directories writable for arbitrary runtime UIDs (Linux bind mode)\n")
	b.WriteString(fmt.Sprintf("RUN find /home/%s -type d -exec chmod a+rwx {} +\n\n", containerUser))
	if opts.needsInit(dockerMode) {
		goBin, err := entrypointBinary(runtime.GOARCH)
		if err != nil {
			return err
		}
		contextFiles["moat-init"] = goBin
		b.WriteString("# Moat initialization entrypoint (privilege drop + feature setup)\n")
		b.WriteString("COPY moat-init /usr/local/bin/moat-init\n")
		b.WriteString("RUN chmod +x /usr/local/bin/moat-init\n")
		if opts.NeedsClipboard {
			// A separate entrypoint is absent in old images, so joining one
			// cannot accidentally rerun an old moat-init with an unknown flag.
			b.WriteString("RUN ln -s moat-init /usr/local/bin/moat-clipboard-watch\n")
		}
		b.WriteString("ENTRYPOINT [\"/usr/local/bin/moat-init\"]\n")
	} else {
		b.WriteString(fmt.Sprintf("# Run as non-root user\nUSER %s\n", containerUser))
	}
	b.WriteString(fmt.Sprintf("WORKDIR /home/%s\n", containerUser))
	return nil
}

// entrypointBinary resolves the embedded moat-init blob for a GOARCH or fails
// when none exists. Split out from writeEntrypoint so the unsupported-arch
// branch is unit-testable without cross-compiling the host.
func entrypointBinary(goarch string) ([]byte, error) {
	goBin := initbin.BinaryFor(goarch)
	if goBin == nil {
		return nil, fmt.Errorf("no moat-init entrypoint binary embedded for GOARCH %s; run images are only built for linux/amd64 and linux/arm64", goarch)
	}
	return goBin, nil
}
