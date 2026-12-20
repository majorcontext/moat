package container

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/build"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"go.majorcontext.com/moat/internal/buildkit"
	"go.majorcontext.com/moat/internal/container/output"
	"go.majorcontext.com/moat/internal/id"
	"go.majorcontext.com/moat/internal/log"
	"go.majorcontext.com/moat/internal/ui"
)

// ErrGVisorNotAvailable is returned when gVisor is required but not installed.
var ErrGVisorNotAvailable = errors.New(`gVisor (runsc) is required but not available

To install on Linux (Debian/Ubuntu), copy and run:

  curl -fsSL https://gvisor.dev/archive.key | sudo gpg --dearmor -o /usr/share/keyrings/gvisor.gpg && \
    echo "deb [signed-by=/usr/share/keyrings/gvisor.gpg] https://storage.googleapis.com/gvisor/releases release main" | \
    sudo tee /etc/apt/sources.list.d/gvisor.list && \
    sudo apt update && sudo apt install -y runsc && \
    sudo runsc install && \
    sudo systemctl reload docker

For Docker Desktop (macOS/Windows):
  See https://gvisor.dev/docs/user_guide/install/

To bypass (reduced isolation):
  moat run --no-sandbox`)

// DockerRuntime implements Runtime using Docker.
type DockerRuntime struct {
	cli        *client.Client
	ociRuntime string // "runsc" or "runc"

	// gVisor availability cache (initialized once via sync.Once, safe for concurrent reads)
	gvisorOnce  sync.Once
	gvisorAvail bool

	networkMgr *dockerNetworkManager
	sidecarMgr *dockerSidecarManager
	buildMgr   *dockerBuildManager
}

// Verify DockerRuntime satisfies the Runtime interface at compile time.
var _ Runtime = (*DockerRuntime)(nil)

// dockerNetworkManager implements NetworkManager for Docker.
type dockerNetworkManager struct {
	cli *client.Client
}

// dockerSidecarManager implements SidecarManager for Docker.
type dockerSidecarManager struct {
	cli        *client.Client
	ociRuntime string // Same OCI runtime as main container ("runsc" or "")
	// Note: BuildKit sidecars inherit the main container's OCI runtime.
	// BuildKit is expected to work with gVisor (runsc), though this
	// combination has not been extensively tested in production.
}

// dockerBuildManager implements BuildManager for Docker.
type dockerBuildManager struct {
	cli *client.Client
}

// NewDockerRuntime creates a new Docker runtime.
// If sandbox is true, requires gVisor (runsc) and fails if unavailable.
// If sandbox is false, uses standard runc runtime with a warning.
func NewDockerRuntime(sandbox bool) (*DockerRuntime, error) {
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("creating docker client: %w", err)
	}

	r := &DockerRuntime{
		cli: cli,
	}

	var ociRuntime string // empty string = Docker's default runtime
	if !sandbox {
		// Only warn on Linux where gVisor is available but explicitly disabled
		// On macOS/Windows, gVisor is unavailable by default (not a security downgrade)
		if goruntime.GOOS == "linux" {
			ui.Warn("Running without gVisor sandbox. Container isolation is reduced.")
			log.Debug("running without gVisor sandbox - reduced isolation")
		}
		// Leave ociRuntime empty to use Docker's default (usually runc)
	} else {
		// Verify gVisor is available using cached check
		if !r.gvisorAvailable() {
			cli.Close()
			return nil, fmt.Errorf("%w", ErrGVisorNotAvailable)
		}
		ociRuntime = "runsc"
	}

	r.ociRuntime = ociRuntime
	r.networkMgr = &dockerNetworkManager{cli: cli}
	r.sidecarMgr = &dockerSidecarManager{cli: cli, ociRuntime: ociRuntime}
	r.buildMgr = &dockerBuildManager{cli: cli}
	return r, nil
}

// NetworkManager returns the Docker network manager.
func (r *DockerRuntime) NetworkManager() NetworkManager {
	return r.networkMgr
}

// SidecarManager returns the Docker sidecar manager.
func (r *DockerRuntime) SidecarManager() SidecarManager {
	return r.sidecarMgr
}

// BuildManager returns the Docker build manager.
func (r *DockerRuntime) BuildManager() BuildManager {
	return r.buildMgr
}

// ServiceManager returns the Docker service manager for database/cache sidecars.
func (r *DockerRuntime) ServiceManager() ServiceManager {
	return &dockerServiceManager{
		sidecar: r.SidecarManager(),
		network: r.NetworkManager(),
		cli:     r.cli,
	}
}

// Type returns RuntimeDocker.
func (r *DockerRuntime) Type() RuntimeType {
	return RuntimeDocker
}

// Ping verifies the Docker daemon is accessible.
func (r *DockerRuntime) Ping(ctx context.Context) error {
	_, err := r.cli.Ping(ctx, client.PingOptions{})
	if err != nil {
		return fmt.Errorf("docker daemon not accessible: %w", err)
	}
	return nil
}

// buildContainerMounts converts moat's MountConfig and TmpfsMount entries into
// Docker SDK mount.Mount structs. Tmpfs mounts follow bind mounts so overlays
// of paths inside a bind take effect.
func buildContainerMounts(binds []MountConfig, tmpfs []TmpfsMount) []mount.Mount {
	mounts := make([]mount.Mount, 0, len(binds)+len(tmpfs))
	for _, m := range binds {
		mtype := mount.TypeBind
		if m.Volume {
			mtype = mount.TypeVolume
		}
		mounts = append(mounts, mount.Mount{
			Type:     mtype,
			Source:   m.Source,
			Target:   m.Target,
			ReadOnly: m.ReadOnly,
		})
	}
	for _, tm := range tmpfs {
		// "exec" overrides runc's default noexec — excluded paths like
		// node_modules contain native binaries (turbo, esbuild) that must spawn.
		mounts = append(mounts, mount.Mount{
			Type:   mount.TypeTmpfs,
			Target: tm.Target,
			TmpfsOptions: &mount.TmpfsOptions{
				Mode:    tmpfsMode,
				Options: [][]string{{"exec"}},
			},
		})
	}
	return mounts
}

// volumeOwnershipPlan decides whether named-volume roots must be chowned before a
// non-root container starts, and returns the helper-container mounts and chown
// command to do it. ok is false when no initialization is needed: a root entrypoint
// (cfg.User == "") chowns the volumes itself via moat-init, and a config with no
// named volumes has nothing to do.
//
// Docker creates named-volume roots owned by root:root. When the main container runs
// as a non-root user (cfg.User set — e.g. the workspace UID on Linux native Docker),
// it cannot write to a fresh volume root, and moat-init's in-container chown only runs
// when the entrypoint is root. So the non-root case is handled here instead.
func volumeOwnershipPlan(cfg Config) (helperMounts []mount.Mount, cmd []string, ok bool) {
	// Root entrypoint - "" (Docker Desktop default) or an explicit "0:0" (volume-mode
	// runs force this) - chowns named-volume roots via moat-init/MOAT_VOLUME_CHOWN, so
	// the helper is a no-op. Without the "0:0" case the helper would run and chown the
	// volume root to 0:0 (root), leaving the run user unable to write it.
	if cfg.User == "" || cfg.User == "0:0" {
		return nil, nil, false
	}
	var paths []string
	for _, m := range cfg.Mounts {
		if !m.Volume {
			continue
		}
		p := fmt.Sprintf("/moat-vol/%d", len(paths))
		paths = append(paths, p)
		helperMounts = append(helperMounts, mount.Mount{Type: mount.TypeVolume, Source: m.Source, Target: p})
	}
	if len(paths) == 0 {
		return nil, nil, false
	}
	// Non-recursive: only the volume root needs the owner fixed; contents are created
	// by the run user. cfg.User is "uid:gid", valid for chown.
	cmd = append([]string{"chown", cfg.User}, paths...)
	return helperMounts, cmd, true
}

// volumeOwnershipHelperConfig builds the container config for the ownership helper.
//
// The chown command goes in Entrypoint, NOT Cmd. moat-built images set the
// moat-init entrypoint, which (running as root) drops to moatuser via gosu
// before exec'ing its arguments — so a Cmd-only helper would run chown as
// moatuser (uid 5000), which lacks CAP_CHOWN, and fail with EPERM. Overriding
// Entrypoint runs chown directly as the root container user. cfg.Image is the run
// image (already pulled by CreateContainer's ensureImage) and has chown.
func volumeOwnershipHelperConfig(cfg Config, cmd []string) *container.Config {
	return &container.Config{
		Image:      cfg.Image,
		User:       "0:0", // root, so it can chown the volume roots
		Entrypoint: cmd,
	}
}

// initNamedVolumeOwnership runs a short-lived root helper container to chown named
// volume roots to the run user, when required (see volumeOwnershipPlan). It is a
// no-op for root-entrypoint containers (macOS/Windows Docker Desktop) and for runs
// with no named volumes.
func (r *DockerRuntime) initNamedVolumeOwnership(ctx context.Context, cfg Config) error {
	helperMounts, cmd, ok := volumeOwnershipPlan(cfg)
	if !ok {
		return nil
	}

	// Idempotency: Docker creates a named-volume root as root:root only on first
	// creation, so the chown is needed once. If every named volume already exists,
	// it was created and chowned by an earlier run — skip the helper round-trip on
	// the hot path. (A volume that pre-exists but was created for a different UID
	// keeps that owner; that only arises when the same agent is run by different
	// host users, which is unusual.)
	allExist := true
	for _, m := range helperMounts {
		if _, err := r.cli.VolumeInspect(ctx, m.Source, client.VolumeInspectOptions{}); err != nil {
			allExist = false
			break
		}
	}
	if allExist {
		return nil
	}

	resp, err := r.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: volumeOwnershipHelperConfig(cfg, cmd),
		HostConfig: &container.HostConfig{
			Runtime:     r.ociRuntime,
			Mounts:      helperMounts,
			NetworkMode: "none",
		},
	})
	if err != nil {
		return fmt.Errorf("creating volume-ownership helper: %w", err)
	}
	defer func() { _, _ = r.cli.ContainerRemove(ctx, resp.ID, client.ContainerRemoveOptions{Force: true}) }() //nolint:errcheck

	if _, err := r.cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("starting volume-ownership helper: %w", err)
	}

	waitRes := r.cli.ContainerWait(ctx, resp.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	statusCh, errCh := waitRes.Result, waitRes.Error
	select {
	case err := <-errCh:
		return fmt.Errorf("waiting for volume-ownership helper: %w", err)
	case status := <-statusCh:
		if status.StatusCode != 0 {
			return fmt.Errorf("volume-ownership helper exited %d (chown %s on named volumes)", status.StatusCode, cfg.User)
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func buildPortBindings(bindings map[int]string) (network.PortSet, network.PortMap, error) {
	if len(bindings) == 0 {
		return nil, nil, nil
	}
	exposedPorts := make(network.PortSet)
	portBindings := make(network.PortMap)
	for containerPort, hostIP := range bindings {
		port, err := network.ParsePort(fmt.Sprintf("%d/tcp", containerPort))
		if err != nil {
			return nil, nil, fmt.Errorf("invalid container port %d: %w", containerPort, err)
		}
		var addr netip.Addr
		if hostIP != "" {
			addr, err = netip.ParseAddr(hostIP)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid host bind address %q for port %d: %w", hostIP, containerPort, err)
			}
		}
		exposedPorts[port] = struct{}{}
		portBindings[port] = []network.PortBinding{{
			HostIP:   addr,
			HostPort: "",
		}}
	}
	return exposedPorts, portBindings, nil
}

func parseDNSServers(servers []string) ([]netip.Addr, error) {
	addrs := make([]netip.Addr, 0, len(servers))
	for _, server := range servers {
		addr, err := netip.ParseAddr(server)
		if err != nil {
			return nil, fmt.Errorf("invalid DNS server %q: %w", server, err)
		}
		addrs = append(addrs, addr)
	}
	return addrs, nil
}

// CreateContainer creates a new Docker container.
func (r *DockerRuntime) CreateContainer(ctx context.Context, cfg Config) (string, error) {
	// Verify gVisor is still available if we're configured to use it
	if r.ociRuntime == "runsc" && !r.gvisorAvailable() {
		return "", fmt.Errorf("gVisor was available at startup but is no longer configured - did Docker daemon configuration change? %w", ErrGVisorNotAvailable)
	}

	// Pull image if not present
	if err := r.ensureImage(ctx, cfg.Image); err != nil {
		return "", err
	}

	// Fix named-volume root ownership for non-root containers before they start
	// (Docker creates volume roots as root:root; moat-init can only chown them when
	// the entrypoint is root). No-op for root-entrypoint runs and runs without volumes.
	if err := r.initNamedVolumeOwnership(ctx, cfg); err != nil {
		return "", err
	}

	mounts := buildContainerMounts(cfg.Mounts, cfg.TmpfsMounts)

	// Default to bridge network if not specified
	networkMode := container.NetworkMode(cfg.NetworkMode)
	if cfg.NetworkMode == "" {
		networkMode = "bridge"
	}

	// Build port bindings
	exposedPorts, portBindings, err := buildPortBindings(cfg.PortBindings)
	if err != nil {
		return "", err
	}

	useTTY := cfg.Interactive && cfg.Terminal != nil
	var consoleSize [2]uint
	if useTTY {
		consoleSize = [2]uint{cfg.Terminal.Height, cfg.Terminal.Width}
	}

	// Configure DNS servers for Docker containers.
	// On macOS/Windows without custom DNS, leave unset so Docker's built-in
	// DNS is used — it resolves host.docker.internal, which is required for
	// proxy connectivity. Overriding with Google DNS breaks this on Rancher
	// Desktop where host-gateway maps to the wrong IP.
	// (Apple containers handle DNS separately in apple.go.)
	var dns []netip.Addr
	if goruntime.GOOS == "linux" || len(cfg.DNS) > 0 {
		dns, err = parseDNSServers(DefaultDNS(cfg.DNS))
		if err != nil {
			return "", err
		}
	}

	// Configure resource limits
	var memoryBytes int64
	if cfg.MemoryMB > 0 {
		memoryBytes = int64(cfg.MemoryMB) * 1024 * 1024
	}

	// CPU quota: CPUs * 100000 microseconds per 100ms period
	// Docker uses a period of 100000 microseconds (100ms)
	// If you want 2 CPUs, set quota to 200000 (2 * 100000)
	var cpuQuota int64
	var cpuPeriod int64
	if cfg.CPUs > 0 {
		cpuPeriod = 100000 // 100ms period
		cpuQuota = int64(cfg.CPUs) * cpuPeriod
	}

	var dockerUlimits []*container.Ulimit
	for _, u := range cfg.Ulimits {
		dockerUlimits = append(dockerUlimits, &container.Ulimit{
			Name: u.Name,
			Soft: u.Soft,
			Hard: u.Hard,
		})
	}

	resp, err := r.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:      cfg.Image,
			Cmd:        cfg.Cmd,
			WorkingDir: cfg.WorkingDir,
			Env:        cfg.Env,
			User:       cfg.User,
			Tty:        useTTY,
			OpenStdin:  cfg.Interactive,
			// Deliver pipe EOF to the guest and drain its output on the
			// original attachment before the daemon closes the connection.
			StdinOnce:    cfg.Interactive && !useTTY,
			ExposedPorts: exposedPorts,
		},
		HostConfig: &container.HostConfig{
			ConsoleSize:  consoleSize,
			Runtime:      r.ociRuntime, // "runsc" or "runc" or ""
			Mounts:       mounts,
			NetworkMode:  networkMode,
			ExtraHosts:   cfg.ExtraHosts,
			PortBindings: portBindings,
			CapAdd:       cfg.CapAdd,
			GroupAdd:     cfg.GroupAdd,
			Privileged:   cfg.Privileged,
			DNS:          dns,
			Resources: container.Resources{
				Memory:    memoryBytes,
				CPUQuota:  cpuQuota,
				CPUPeriod: cpuPeriod,
				Ulimits:   dockerUlimits,
			},
		},
		Name: cfg.Name,
	})
	if err != nil {
		return "", fmt.Errorf("creating container: %w", err)
	}

	return resp.ID, nil
}

// StartContainer starts an existing container.
func (r *DockerRuntime) StartContainer(ctx context.Context, containerID string) error {
	if _, err := r.cli.ContainerStart(ctx, containerID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("starting container: %w", err)
	}
	return nil
}

// VolumeCreate creates a named volume. Docker's VolumeCreate is idempotent: if a
// volume with the same name already exists, it returns the existing volume.
func (r *DockerRuntime) VolumeCreate(ctx context.Context, name string) error {
	if _, err := r.cli.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name:   name,
		Labels: map[string]string{"moat": "workspace"},
	}); err != nil {
		return fmt.Errorf("create volume %s: %w", name, err)
	}
	return nil
}

// VolumeRemove removes a named volume. force removes even if it appears in use.
func (r *DockerRuntime) VolumeRemove(ctx context.Context, name string, force bool) error {
	if _, err := r.cli.VolumeRemove(ctx, name, client.VolumeRemoveOptions{Force: force}); err != nil {
		// Ignore "not found" - the volume may already be gone (e.g. idle GC
		// reclaimed an orphan before `moat destroy` ran). Treating it as success
		// keeps destroy/GC idempotent and avoids spurious warnings.
		if errdefs.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("remove volume %s: %w", name, err)
	}
	return nil
}

// VolumeList returns names of volumes whose name starts with prefix.
func (r *DockerRuntime) VolumeList(ctx context.Context, prefix string) ([]string, error) {
	resp, err := r.cli.VolumeList(ctx, client.VolumeListOptions{
		Filters: make(client.Filters).Add("label", "moat=workspace"),
	})
	if err != nil {
		return nil, fmt.Errorf("list volumes: %w", err)
	}
	var names []string
	for _, v := range resp.Items {
		if strings.HasPrefix(v.Name, prefix) {
			names = append(names, v.Name)
		}
	}
	return names, nil
}

// volumeExportTimeout bounds a single VolumeExport. A whole-tree tar copy of a
// workspace volume completes in seconds to a few minutes; the cap exists only to
// keep a wedged container or stalled daemon from hanging `moat snapshot` forever.
const volumeExportTimeout = 30 * time.Minute

// volumeExportImage is the throwaway base image for the export sidecar. It only
// needs a POSIX sh + tar (and chmod), which debian-slim provides. Named so a
// pull failure can surface the image in the error.
const volumeExportImage = "debian:bookworm-slim"

// VolumeExport copies the volume's contents to hostDir by running a short-lived
// container that mounts the volume read-only at /vol and bind-mounts hostDir
// read-write at /out, then copies the contents across with tar. hostDir must
// already exist on the host.
//
// The copy is a `tar | tar --no-same-owner` pipe (not `cp -a`) followed by a
// recursive chmod, both chosen to avoid the chown the macOS bind mount rejects:
//   - The volume's files are owned by moatuser (uid 5000). On macOS Docker
//     Desktop the host bind mount at /out is a virtual filesystem that rejects
//     chown to arbitrary uids and other privileged metadata ops (xattr/context),
//     so a plain `cp -a` (which preserves all of them) fails with exit 1. tar
//     with --no-same-owner restores mode, timestamps, and symlinks but NOT
//     ownership/xattrs/context — none of the ops the macOS mount rejects.
//   - The export container runs as root. On Linux Docker the materialized files
//     are root-owned, so the non-root moat process can't read restrictive-mode
//     files when it re-archives hostDir; `chmod -R go+rX` grants read+traverse
//     to group/other so moat can always read the copy. This chmod is BEST-EFFORT
//     (errors ignored): on macOS Docker Desktop the files are mapped to the
//     invoking user's uid (already owner-readable by moat), and the virtual FS
//     rejects chmod on read-only entries like .git/objects — failures there are
//     expected and harmless. Ownership is irrelevant: the snapshot is re-archived
//     and extracted under the user's own uid.
func (r *DockerRuntime) VolumeExport(ctx context.Context, name, hostDir string) error {
	// Bound the export: WaitContainer otherwise blocks on the caller's ctx, which
	// is only canceled by Ctrl-C, so a stalled Docker daemon or a wedged export
	// container would hang `moat snapshot` indefinitely. A whole-tree tar copy is
	// minutes at most; cap it generously.
	ctx, cancel := context.WithTimeout(ctx, volumeExportTimeout)
	defer cancel()

	cfg := Config{
		Name:  id.Generate("moat-export"),
		Image: volumeExportImage,
		// In POSIX sh, $? after a pipeline reports only the rightmost command's
		// status, so a failure in the source `tar -cf - .` (a read error, or a
		// non-zero exit that still emits a valid *subset* archive) would go
		// undetected: the destination tar extracts the partial stream cleanly and
		// the pipeline reports success, yielding a silently truncated snapshot.
		// Capture the source tar's status via a temp file and require both ends
		// to be 0 - the same guard the populate path uses (see the moat-init
		// entrypoint).
		// chmod stays best-effort (see the doc comment above).
		Cmd: []string{"sh", "-c", `( cd /vol && tar -cf - . ; echo $? > /tmp/moat-export-rc ) | ( cd /out && tar --no-same-owner -xf - )
dst_rc=$?
src_rc=$(cat /tmp/moat-export-rc 2>/dev/null || echo 1)
if [ "$src_rc" -ne 0 ] || [ "$dst_rc" -ne 0 ]; then echo "moat: volume export failed (src=$src_rc dst=$dst_rc)" >&2; exit 1; fi
chmod -R go+rX /out 2>/dev/null || true`},
		Mounts: []MountConfig{
			{Volume: true, Source: name, Target: "/vol", ReadOnly: true},
			{Source: hostDir, Target: "/out", ReadOnly: false},
		},
	}
	ctrID, err := r.CreateContainer(ctx, cfg)
	if err != nil {
		// Name the image so an unpullable base (air-gapped host, registry rate
		// limit, custom registry) gives an actionable error instead of an opaque
		// pull failure.
		return fmt.Errorf("create export container (image %s must be pullable): %w", volumeExportImage, err)
	}
	// Use a fresh context for cleanup: if the caller's ctx is canceled (e.g.
	// Ctrl-C during the export), removing the throwaway container with the
	// already-canceled ctx would be rejected and leak a moat-export-* container.
	defer func() { _ = r.RemoveContainer(context.Background(), ctrID) }()

	if startErr := r.StartContainer(ctx, ctrID); startErr != nil {
		return fmt.Errorf("start export container: %w", startErr)
	}
	code, err := r.WaitContainer(ctx, ctrID)
	if err != nil {
		return fmt.Errorf("export container wait: %w", err)
	}
	if code != 0 {
		// Surface the container's own stderr so a failure is diagnosable instead
		// of an opaque exit code (the container still exists until the defer).
		detail := ""
		if logs, logErr := r.ContainerLogsAll(ctx, ctrID); logErr == nil {
			detail = strings.TrimSpace(string(logs))
			if len(detail) > 800 {
				detail = "..." + detail[len(detail)-800:]
			}
		}
		if detail != "" {
			return fmt.Errorf("export container exited with code %d: %s", code, detail)
		}
		return fmt.Errorf("export container exited with code %d", code)
	}
	return nil
}

// GetPortBindings returns the actual host ports assigned to container ports.
func (r *DockerRuntime) GetPortBindings(ctx context.Context, containerID string) (map[int]int, error) {
	inspect, err := r.cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("inspecting container: %w", err)
	}

	result := make(map[int]int)
	for port, bindings := range inspect.Container.NetworkSettings.Ports {
		if len(bindings) == 0 {
			continue
		}
		containerPort := int(port.Num())
		hostPort, err := strconv.Atoi(bindings[0].HostPort)
		if err != nil {
			continue
		}
		result[containerPort] = hostPort
	}
	return result, nil
}

// StopContainer stops a running container.
func (r *DockerRuntime) StopContainer(ctx context.Context, containerID string) error {
	if _, err := r.cli.ContainerStop(ctx, containerID, client.ContainerStopOptions{}); err != nil {
		return fmt.Errorf("stopping container: %w", err)
	}
	return nil
}

// WaitContainer blocks until the container exits.
func (r *DockerRuntime) WaitContainer(ctx context.Context, containerID string) (int64, error) {
	waitRes := r.cli.ContainerWait(ctx, containerID, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	statusCh, errCh := waitRes.Result, waitRes.Error
	select {
	case err := <-errCh:
		return -1, fmt.Errorf("waiting for container: %w", err)
	case status := <-statusCh:
		return status.StatusCode, nil
	}
}

// RemoveContainer removes a container.
func (r *DockerRuntime) RemoveContainer(ctx context.Context, containerID string) error {
	if _, err := r.cli.ContainerRemove(ctx, containerID, client.ContainerRemoveOptions{
		Force: true,
	}); err != nil {
		// Ignore "not found" errors - container may have already been removed
		if errdefs.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("removing container: %w", err)
	}
	return nil
}

// ContainerLogs returns the logs from a container (follows output).
// For non-TTY containers, the Docker multiplexed format is demuxed
// so the returned reader produces clean text.
func (r *DockerRuntime) ContainerLogs(ctx context.Context, containerID string) (io.ReadCloser, error) {
	raw, err := r.cli.ContainerLogs(ctx, containerID, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     true,
	})
	if err != nil {
		return nil, err
	}

	// Check if container was created with TTY
	inspect, inspectErr := r.cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if inspectErr != nil {
		raw.Close()
		return nil, fmt.Errorf("inspecting container for log format: %w", inspectErr)
	}
	if inspect.Container.Config.Tty {
		// TTY mode: logs are plain text
		return raw, nil
	}

	// Non-TTY: demux Docker's multiplexed stdout/stderr format
	pr, pw := io.Pipe()
	go func() {
		_, copyErr := stdcopy.StdCopy(pw, pw, raw)
		raw.Close()
		pw.CloseWithError(copyErr)
	}()
	return pr, nil
}

// ContainerLogsAll returns all logs from a container (does not follow).
// The logs are demultiplexed from Docker's format (removes 8-byte headers).
func (r *DockerRuntime) ContainerLogsAll(ctx context.Context, containerID string) ([]byte, error) {
	// Wait for the container to stop so Docker's log driver has flushed.
	// For already-stopped containers this returns immediately. For fast-exiting
	// containers it prevents reading logs before they're written.
	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	waitRes := r.cli.ContainerWait(waitCtx, containerID, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	statusCh, errCh := waitRes.Result, waitRes.Error
	select {
	case <-errCh: //nolint:errcheck // see below
		// Ignore errors — container may already be removed
	case <-statusCh:
	}

	reader, err := r.cli.ContainerLogs(ctx, containerID, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     false,
	})
	if err != nil {
		return nil, fmt.Errorf("getting container logs: %w", err)
	}
	defer reader.Close()

	// Check if container was created with TTY to determine if logs are multiplexed
	inspect, err := r.cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("inspecting container to determine log format: %w", err)
	}

	if inspect.Container.Config.Tty {
		// TTY mode: logs are not multiplexed, read directly
		return io.ReadAll(reader)
	}

	// Non-TTY mode: demux Docker's multiplexed format
	var stdout, stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdout, &stderr, reader); err != nil {
		return nil, fmt.Errorf("demuxing logs: %w", err)
	}

	// Combine stdout and stderr
	// NOTE: Interleaved ordering between stdout/stderr is lost during demuxing.
	// Docker's multiplexed format preserves ordering within each stream but not across
	// streams. This is acceptable for logs.jsonl (audit/observability) where having all
	// content matters more than perfect ordering. TTY mode preserves ordering naturally.
	combined := append(stdout.Bytes(), stderr.Bytes()...)
	return combined, nil
}

// GetHostAddress returns the address for containers to reach the host.
func (r *DockerRuntime) GetHostAddress() string {
	if goruntime.GOOS == "linux" {
		// On Linux with host network mode, use localhost
		return "127.0.0.1"
	}
	// On macOS/Windows, Docker Desktop provides host.docker.internal
	return "host.docker.internal"
}

// SupportsHostNetwork returns true on Linux where host network mode is available.
func (r *DockerRuntime) SupportsHostNetwork() bool {
	return goruntime.GOOS == "linux"
}

// UsesGVisor reports whether containers run under gVisor (runsc). Under
// Docker's --network=host, gVisor's netstack gets no interfaces unless runsc
// itself runs with --network=host, which a stock `runsc install` does not
// configure, so callers must not pick host networking for these containers.
func (r *DockerRuntime) UsesGVisor() bool {
	return r.ociRuntime == "runsc"
}

// Close releases Docker client resources.
func (r *DockerRuntime) Close() error {
	return r.cli.Close()
}

// gvisorAvailable checks if gVisor (runsc) is available, using cached result if available.
// The cache prevents repeated Docker client creation and API calls during runtime initialization
// and container creation. Thread-safe via sync.Once.
//
// Note: The result is cached permanently for this runtime instance. If the Docker daemon
// is temporarily unreachable during the first check, gVisor will be cached as unavailable
// for the lifetime of this runtime. This is acceptable because runtime instances are
// typically short-lived (one per moat run).
func (r *DockerRuntime) gvisorAvailable() bool {
	r.gvisorOnce.Do(func() {
		// Use background context for the check since the result is cached permanently.
		// This avoids issues with canceled/expired contexts from concurrent callers.
		checkCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		info, err := r.cli.Info(checkCtx, client.InfoOptions{})
		if err != nil {
			log.Error("gVisor availability check failed - caching as unavailable", "error", err)
			r.gvisorAvail = false
			return
		}

		for name := range info.Info.Runtimes {
			if name == "runsc" {
				r.gvisorAvail = true
				return
			}
		}
		r.gvisorAvail = false
	})
	return r.gvisorAvail
}

// acceptRulesFor renders the IPv4 accept rules for the run's serial-listener
// ports, as a shell snippet indented for the firewall script. Empty input
// yields a no-op so the script stays syntactically valid either way.
//
// dest is the host address the container dials to reach those listeners, and
// every rule is scoped to it. The destination is not optional: a bare
// "--dport N -j ACCEPT" would grant the container egress to that port on every
// host it can route to, a far wider hole than the device access it exists to
// permit. An empty dest therefore emits nothing rather than falling back.
func acceptRulesFor(ports []int, dest string) string {
	if len(ports) == 0 || dest == "" {
		return ":"
	}
	var b strings.Builder
	for _, p := range ports {
		fmt.Fprintf(&b, "iptables -w -A OUTPUT -p tcp -d %s --dport %d -j ACCEPT\n", dest, p)
	}
	return b.String()
}

// SetupFirewall configures iptables and ip6tables to block all outbound traffic
// except to the proxy, covering both IPv4 and IPv6.
// The proxyHost parameter is accepted for interface consistency but not used in the
// iptables rules. This is intentional: host.docker.internal resolves to a dynamic IP
// that varies per Docker installation, and resolving it inside the container would
// add complexity. The security model relies on the proxy port being unique (randomly
// assigned per-run) rather than IP filtering. Combined with the proxy's authentication
// for Apple containers, this provides sufficient protection.
// extraPorts are the run's serial RFC2217 listener ports, allowed in addition
// to the proxy port and scoped to extraAddr — the host address those listeners
// bind. network.host and base_url ports are not in this list: they are enforced
// on the proxy's own path, and a rule here carries no destination restriction
// beyond extraAddr.
// If ip6tables is not available (minimal images), a warning is emitted to stderr
// but the setup does not fail — the container may not have IPv6 connectivity.
func (r *DockerRuntime) SetupFirewall(ctx context.Context, containerID string, proxyHost string, proxyPort int, extraPorts []int, extraAddr string) error {
	// Validate port range
	if proxyPort < 1 || proxyPort > 65535 {
		return fmt.Errorf("invalid proxy port %d: must be between 1 and 65535", proxyPort)
	}
	for _, p := range extraPorts {
		if p < 1 || p > 65535 {
			return fmt.Errorf("invalid extra port %d: must be between 1 and 65535", p)
		}
	}

	// Refuse to firewall a container that shares the host network namespace:
	// the rules below would be installed in the host's own OUTPUT chain and
	// drop every outbound connection on the machine (#493). The run manager
	// never selects host networking for a firewalled run; this guards against
	// a regression turning into a machine-wide outage.
	ctrInspect, err := r.cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspecting container for firewall setup: %w", err)
	}
	if ctrInspect.Container.HostConfig != nil && ctrInspect.Container.HostConfig.NetworkMode.IsHost() {
		return fmt.Errorf("refusing to install firewall rules in container %s: it uses host networking, so the rules would apply to the host's firewall", containerID)
	}

	// iptables rules:
	// 1. Allow loopback
	// 2. Allow established connections (for responses)
	// 3. Allow DNS (needed to resolve hostnames before proxy can intercept)
	// 4. Allow traffic to proxy port (any destination - see function comment)
	// 5. Allow traffic to the run's allowed host ports
	// 6. Drop everything else

	// We run these as a single script to minimize exec calls
	// Use -w flag to wait for xtables lock (avoids exit code 4 from lock contention)
	// Use conntrack module instead of state for better container compatibility
	_ = proxyHost // See function comment for why this is unused
	script := fmt.Sprintf(`
		# Verify iptables is available
		if ! command -v iptables >/dev/null 2>&1; then
			echo "ERROR: iptables not found - container will not be firewalled" >&2
			exit 1
		fi

		# Flush existing rules (may fail if no rules exist, that's OK)
		iptables -w -F OUTPUT 2>/dev/null || true

		# Allow loopback
		iptables -w -A OUTPUT -o lo -j ACCEPT

		# Allow established/related connections (conntrack more reliable than state in containers)
		iptables -w -A OUTPUT -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT

		# Allow DNS (UDP 53) - needed for initial hostname resolution
		iptables -w -A OUTPUT -p udp --dport 53 -j ACCEPT

		# Allow traffic to proxy port (destination IP not filtered - see function comment)
		iptables -w -A OUTPUT -p tcp --dport %d -j ACCEPT

		# Allow the run's serial-listener ports, scoped to the address those
		# listeners bind. network.host and base_url stay proxy-mediated and are
		# deliberately absent: a destination-less rule here would grant egress
		# to that port on every reachable host. Omitted when empty.
		%s

		# Drop all other outbound traffic
		iptables -w -A OUTPUT -j DROP

		# Mirror rules for IPv6 to prevent bypass via AAAA records.
		# Prefer ip6tables-legacy for nf_tables compatibility on some
		# container kernels that lack nf_tables modules.
		# The DROP-all rule also blocks ICMPv6 Neighbor Solicitation, which
		# effectively disables IPv6 for the container — this is intentional;
		# fully blocked is better than partially open.
		if command -v ip6tables-legacy >/dev/null 2>&1; then
			IP6T=ip6tables-legacy
		elif command -v ip6tables >/dev/null 2>&1; then
			IP6T=ip6tables
		else
			echo "WARN: ip6tables not found - IPv6 traffic will not be firewalled" >&2
			IP6T=""
		fi
		if [ -n "$IP6T" ]; then
			# Use -w 5 (5-second timeout) instead of bare -w (wait forever).
			# On some CI hosts the ip6_tables kernel module is absent, causing
			# ip6tables to block indefinitely on the xtables lock.
			if $IP6T -w 5 -F OUTPUT 2>/dev/null &&
			   $IP6T -w 5 -A OUTPUT -o lo -j ACCEPT &&
			   $IP6T -w 5 -A OUTPUT -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT &&
			   $IP6T -w 5 -A OUTPUT -p udp --dport 53 -j ACCEPT &&
			   $IP6T -w 5 -A OUTPUT -p tcp --dport %d -j ACCEPT &&
			   %s$IP6T -w 5 -A OUTPUT -j DROP; then
				: # IPv6 firewall installed
			else
				# Flush partial rules so the container isn't left with an
				# incomplete policy (e.g. ACCEPT lo without a final DROP).
				$IP6T -w 5 -F OUTPUT 2>/dev/null || true
				echo "WARN: ip6tables rules failed — IPv6 traffic will not be firewalled" >&2
			fi
		fi
	`, proxyPort, acceptRulesFor(extraPorts, extraAddr), proxyPort, ipv6AcceptRules(extraPorts, extraAddr))

	execConfig := client.ExecCreateOptions{
		Cmd:          []string{"sh", "-c", script},
		AttachStdout: true,
		AttachStderr: true,
		User:         "root", // iptables requires root privileges
	}

	execID, err := r.cli.ExecCreate(ctx, containerID, execConfig)
	if err != nil {
		return fmt.Errorf("creating exec for firewall setup: %w", err)
	}

	resp, err := r.cli.ExecAttach(ctx, execID.ID, client.ExecAttachOptions{})
	if err != nil {
		return fmt.Errorf("attaching to exec for firewall setup: %w", err)
	}
	defer resp.Close()

	// Read output to capture error messages
	var output bytes.Buffer
	_, _ = io.Copy(&output, resp.Reader)

	// Check exit code
	inspect, err := r.cli.ExecInspect(ctx, execID.ID, client.ExecInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspecting exec for firewall setup: %w", err)
	}

	if inspect.ExitCode != 0 {
		return fmt.Errorf("firewall setup failed with exit code %d: %s", inspect.ExitCode, output.String())
	}

	// Surface ip6tables warnings so they appear in moat's diagnostic logs.
	if strings.Contains(output.String(), "WARN: ip6tables") {
		log.Warn("ip6tables unavailable in container — IPv6 egress is not firewalled", "container", containerID)
	}

	return nil
}

// Exec runs a command inside a running container.
func (r *DockerRuntime) Exec(ctx context.Context, containerID string, cmd []string, stdin []byte, stdout, stderr io.Writer) error {
	execConfig := client.ExecCreateOptions{
		Cmd:          cmd,
		User:         "moatuser",
		AttachStdin:  len(stdin) > 0,
		AttachStdout: true,
		AttachStderr: true,
	}

	execID, err := r.cli.ExecCreate(ctx, containerID, execConfig)
	if err != nil {
		return fmt.Errorf("creating exec: %w", err)
	}

	resp, err := r.cli.ExecAttach(ctx, execID.ID, client.ExecAttachOptions{})
	if err != nil {
		return fmt.Errorf("attaching to exec: %w", err)
	}
	defer resp.Close()

	// Write stdin data and close write side to signal EOF
	if len(stdin) > 0 {
		if _, writeErr := resp.Conn.Write(stdin); writeErr != nil {
			return fmt.Errorf("writing to exec stdin: %w", writeErr)
		}
	}
	if closeWriter, ok := resp.Conn.(interface{ CloseWrite() error }); ok {
		if closeErr := closeWriter.CloseWrite(); closeErr != nil {
			return fmt.Errorf("closing exec stdin: %w", closeErr)
		}
	}

	// Demux stdout/stderr from the Docker multiplexed stream
	_, _ = stdcopy.StdCopy(stdout, stderr, resp.Reader)

	// Check exit code
	inspect, err := r.cli.ExecInspect(ctx, execID.ID, client.ExecInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspecting exec: %w", err)
	}
	if inspect.ExitCode != 0 {
		return &ExecError{ExitCode: inspect.ExitCode}
	}
	return nil
}

// ExecInteractive runs a command inside a running container with a PTY.
func (r *DockerRuntime) ExecInteractive(ctx context.Context, containerID string, cmd []string, opts ExecOptions) error {
	execCfg := client.ExecCreateOptions{
		Cmd:          cmd,
		User:         "moatuser",
		TTY:          opts.TTY,
		AttachStdin:  opts.Stdin != nil,
		AttachStdout: true,
		AttachStderr: !opts.TTY, // in TTY mode stderr is merged into stdout
	}

	execID, err := r.cli.ExecCreate(ctx, containerID, execCfg)
	if err != nil {
		return fmt.Errorf("creating exec: %w", err)
	}

	resp, err := r.cli.ExecAttach(ctx, execID.ID, client.ExecAttachOptions{TTY: opts.TTY})
	if err != nil {
		return fmt.Errorf("attaching to exec: %w", err)
	}
	defer resp.Close()

	// Apply the initial size before output starts, then service resizes.
	if opts.TTY && opts.InitialWidth > 0 && opts.InitialHeight > 0 {
		_, _ = r.cli.ExecResize(ctx, execID.ID, client.ExecResizeOptions{
			Height: opts.InitialHeight,
			Width:  opts.InitialWidth,
		})
	}
	if opts.TTY && opts.Resize != nil {
		// Short-lived goroutine owned by the caller's resize pump: it runs until
		// the caller closes opts.Resize (immediately after ExecInteractive
		// returns), not for the life of this method. Resizes that land after the
		// exec finishes are harmless no-ops on a completed exec.
		go func() {
			for size := range opts.Resize {
				if size.Width == 0 || size.Height == 0 {
					continue
				}
				_, _ = r.cli.ExecResize(ctx, execID.ID, client.ExecResizeOptions{
					Height: size.Height,
					Width:  size.Width,
				})
			}
		}()
	}

	outputDone := make(chan error, 1)
	go func() {
		if opts.TTY {
			// TTY mode is a single raw stream.
			_, copyErr := io.Copy(opts.Stdout, resp.Reader)
			outputDone <- copyErr
		} else {
			_, copyErr := stdcopy.StdCopy(opts.Stdout, opts.Stderr, resp.Reader)
			outputDone <- copyErr
		}
	}()

	if opts.Stdin != nil {
		go func() {
			_, _ = io.Copy(resp.Conn, opts.Stdin)
			if cw, ok := resp.Conn.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
		}()
	}

	select {
	case <-ctx.Done():
		// Intentional trade-off: on cancellation (e.g. SIGTERM) we return
		// ctx.Err() and skip ContainerExecInspect. If the agent exits non-zero
		// in the same instant, that code is dropped rather than surfaced as an
		// ExecError — acceptable, since a canceled join doesn't care about the
		// agent's exit code, and inspecting here would need a background context.
		return ctx.Err()
	case copyErr := <-outputDone:
		if copyErr != nil && copyErr != io.EOF {
			return copyErr
		}
	}

	inspect, err := r.cli.ExecInspect(ctx, execID.ID, client.ExecInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspecting exec: %w", err)
	}
	if inspect.ExitCode != 0 {
		return &ExecError{ExitCode: inspect.ExitCode}
	}
	return nil
}

// ensureImage pulls an image if it doesn't exist locally.
func (r *DockerRuntime) ensureImage(ctx context.Context, imageName string) error {
	exists, err := r.buildMgr.ImageExists(ctx, imageName)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	output.PullingImage(imageName)
	reader, err := r.cli.ImagePull(ctx, imageName, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pulling image %s: %w", imageName, err)
	}
	defer reader.Close()

	// Drain the reader to complete the pull (discard JSON progress output)
	_, _ = io.Copy(io.Discard, reader)
	return nil
}

// ListImages returns all moat-managed images.
// Filters to images with "moat/" prefix in any tag.
func (r *DockerRuntime) ListImages(ctx context.Context) ([]ImageInfo, error) {
	images, err := r.cli.ImageList(ctx, client.ImageListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing images: %w", err)
	}

	var result []ImageInfo
	for _, img := range images.Items {
		// Check if any tag has moat/ prefix
		for _, tag := range img.RepoTags {
			if strings.HasPrefix(tag, "moat/") {
				result = append(result, ImageInfo{
					ID:      img.ID,
					Tag:     tag,
					Size:    img.Size,
					Created: time.Unix(img.Created, 0),
				})
				break // Only add once per image
			}
		}
	}
	return result, nil
}

// ListContainers returns all moat containers.
// Filters to containers whose name matches an 8-char hex run ID pattern.
func (r *DockerRuntime) ListContainers(ctx context.Context) ([]Info, error) {
	containers, err := r.cli.ContainerList(ctx, client.ContainerListOptions{
		All: true, // Include stopped containers
	})
	if err != nil {
		return nil, fmt.Errorf("listing containers: %w", err)
	}

	var result []Info
	for _, c := range containers.Items {
		// Check if any name looks like a moat run ID (run_<12 hex>)
		for _, name := range c.Names {
			// Names have leading slash, e.g., "/run_d2d975055e71"
			name = strings.TrimPrefix(name, "/")
			if isRunID(name) {
				result = append(result, Info{
					ID:      c.ID[:12],
					Name:    name,
					Image:   c.Image,
					Status:  string(c.State),
					Created: time.Unix(c.Created, 0),
				})
				break
			}
		}
	}
	return result, nil
}

// RemoveImage removes an image by ID or tag.
func (r *DockerRuntime) RemoveImage(ctx context.Context, id string) error {
	_, err := r.cli.ImageRemove(ctx, id, client.ImageRemoveOptions{
		Force:         true,
		PruneChildren: true,
	})
	if err != nil {
		return fmt.Errorf("removing image %s: %w", id, err)
	}
	return nil
}

// ContainerState returns the state of a container ("running", "exited", "created", etc).
// Returns an error if the container doesn't exist.
func (r *DockerRuntime) ContainerState(ctx context.Context, containerID string) (string, error) {
	inspect, err := r.cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return "", fmt.Errorf("container %s: %w", containerID, os.ErrNotExist)
	}
	if err != nil {
		return "", fmt.Errorf("inspecting container: %w", err)
	}
	return string(inspect.Container.State.Status), nil
}

// ResizeTTY resizes the container's TTY to the given dimensions.
func (r *DockerRuntime) ResizeTTY(ctx context.Context, containerID string, height, width uint) error {
	_, err := r.cli.ContainerResize(ctx, containerID, client.ContainerResizeOptions{
		Height: height,
		Width:  width,
	})
	return err
}

// StartAttached starts a container with stdin/stdout/stderr already attached.
// This is required for TUI applications that need the terminal connected
// before the process starts. The attach happens first, then start, ensuring
// the I/O streams are ready when the container's process begins.
func (r *DockerRuntime) StartAttached(ctx context.Context, containerID string, opts AttachOptions) error {
	// Attach before starting so I/O streams are ready when the process begins
	resp, err := r.cli.ContainerAttach(ctx, containerID, client.ContainerAttachOptions{
		Stream: true,
		Stdin:  opts.Stdin != nil,
		Stdout: opts.Stdout != nil,
		Stderr: opts.Stderr != nil,
	})
	if err != nil {
		return fmt.Errorf("attaching to container: %w", err)
	}
	defer resp.Close()

	// Set connection deadline from context to ensure I/O doesn't hang.
	// This is particularly important for non-TTY mode where reads can stall.
	if deadline, ok := ctx.Deadline(); ok {
		if err := resp.Conn.SetDeadline(deadline); err != nil {
			return fmt.Errorf("setting connection deadline: %w", err)
		}
	}

	// Set up bidirectional copy BEFORE starting the container.
	// This ensures the goroutines are ready to receive output as soon as
	// the container starts, avoiding race conditions with fast-exiting containers.
	outputDone := make(chan error, 1)
	stdinDone := make(chan error, 1)

	// Copy container output to stdout/stderr
	go func() {
		if opts.TTY {
			// In TTY mode, output is raw (single stream)
			_, err := io.Copy(opts.Stdout, resp.Reader)
			outputDone <- err
		} else {
			// In non-TTY mode, Docker multiplexes stdout/stderr with headers.
			// Use stdcopy.StdCopy to demux the stream.
			_, err := stdcopy.StdCopy(opts.Stdout, opts.Stderr, resp.Reader)
			outputDone <- err
		}
	}()

	// Copy stdin to container (if provided)
	if opts.Stdin != nil {
		go func() {
			_, err := io.Copy(resp.Conn, opts.Stdin)
			// Close write side when stdin ends
			if closeWriter, ok := resp.Conn.(interface{ CloseWrite() error }); ok {
				if closeErr := closeWriter.CloseWrite(); closeErr != nil && err == nil {
					err = closeErr
				}
			}
			stdinDone <- err
		}()
	}

	// Start the container now that I/O streams are ready
	if _, err := r.cli.ContainerStart(ctx, containerID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("starting container: %w", err)
	}

	// Refresh the create-time size in case the host terminal changed during setup.
	if opts.TTY && opts.InitialWidth > 0 && opts.InitialHeight > 0 {
		if err := r.ResizeTTY(ctx, containerID, opts.InitialHeight, opts.InitialWidth); err != nil {
			// Log but don't fail - the container has started successfully
			// and a later resize from SIGWINCH will fix it
			_ = err // Intentionally ignored; resize is best-effort
		}
	}

	// Wait for context cancellation, stdin error (e.g., escape sequence), or output completion
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-stdinDone:
			// Stdin error - could be escape sequence or EOF
			if err != nil && err != io.EOF {
				return err
			}
			// Normal stdin EOF - continue waiting for output
		case err := <-outputDone:
			if err != nil && err != io.EOF {
				return err
			}
			return nil
		}
	}
}

// dockerNetworkManager methods

// CreateNetwork creates a Docker network for inter-container communication.
// Returns the network ID. Bounded by networkCreateTimeout so a wedged Docker
// daemon surfaces as a clear error instead of an indefinite hang.
func (m *dockerNetworkManager) CreateNetwork(ctx context.Context, name string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, networkCreateTimeout)
	defer cancel()

	resp, err := m.cli.NetworkCreate(callCtx, name, client.NetworkCreateOptions{
		Driver: "bridge", // Bridge network for inter-container communication
		Labels: map[string]string{"moat.managed": "true"},
	})
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return "", fmt.Errorf("creating network %s: timed out after %s — Docker daemon may be unresponsive. List moat networks with `docker network ls --filter label=moat.managed=true` and remove unused entries with `docker network rm <id>`",
				name, networkCreateTimeout)
		}
		return "", fmt.Errorf("creating network: %w", err)
	}
	return resp.ID, nil
}

// RemoveNetwork removes a Docker network by ID.
// Returns an error if the network has active endpoints (use ForceRemoveNetwork as fallback).
// Does not fail if network doesn't exist.
func (m *dockerNetworkManager) RemoveNetwork(ctx context.Context, networkID string) error {
	_, err := m.cli.NetworkRemove(ctx, networkID, client.NetworkRemoveOptions{})
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("removing network: %w", err)
	}
	return nil
}

// ForceRemoveNetwork forcibly disconnects all containers from a network
// and then removes it. This is a defense-in-depth fallback when RemoveNetwork
// fails due to active endpoints (e.g., containers not yet fully removed).
func (m *dockerNetworkManager) ForceRemoveNetwork(ctx context.Context, networkID string) error {
	inspect, err := m.cli.NetworkInspect(ctx, networkID, client.NetworkInspectOptions{})
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil // Already gone
		}
		return fmt.Errorf("inspecting network for force removal: %w", err)
	}

	// Force-disconnect all connected containers
	for containerID := range inspect.Network.Containers {
		log.Debug("force-disconnecting container from network", "container", containerID, "network", networkID)
		if _, disconnectErr := m.cli.NetworkDisconnect(ctx, networkID, client.NetworkDisconnectOptions{Container: containerID, Force: true}); disconnectErr != nil {
			if !errdefs.IsNotFound(disconnectErr) {
				log.Debug("failed to disconnect container", "container", containerID, "error", disconnectErr)
			}
		}
	}

	// Now remove the network
	if _, removeErr := m.cli.NetworkRemove(ctx, networkID, client.NetworkRemoveOptions{}); removeErr != nil {
		if errdefs.IsNotFound(removeErr) {
			return nil
		}
		return fmt.Errorf("removing network after force disconnect: %w", removeErr)
	}
	return nil
}

// ListNetworks returns all moat-managed networks (those with label moat.managed=true).
func (m *dockerNetworkManager) ListNetworks(ctx context.Context) ([]NetworkInfo, error) {
	networks, err := m.cli.NetworkList(ctx, client.NetworkListOptions{
		Filters: make(client.Filters).Add("label", "moat.managed=true"),
	})
	if err != nil {
		return nil, fmt.Errorf("listing networks: %w", err)
	}

	result := make([]NetworkInfo, 0, len(networks.Items))
	for _, n := range networks.Items {
		result = append(result, NetworkInfo{
			ID:   n.ID,
			Name: n.Name,
		})
	}
	return result, nil
}

// NetworkGateway returns the IPv4 gateway for the given Docker network.
func (m *dockerNetworkManager) NetworkGateway(ctx context.Context, networkID string) string {
	inspect, err := m.cli.NetworkInspect(ctx, networkID, client.NetworkInspectOptions{})
	if err != nil {
		log.Debug("failed to inspect network for gateway", "network", networkID, "error", err)
		return ""
	}
	for _, cfg := range inspect.Network.IPAM.Config {
		if gw := cfg.Gateway; gw.Is4() || gw.Is4In6() {
			return gw.String()
		}
	}
	return ""
}

// dockerSidecarManager methods

// StartSidecar starts a sidecar container (pull, create, start).
// The container is attached to the specified network and assigned a hostname.
// Returns the container ID.
func (m *dockerSidecarManager) StartSidecar(ctx context.Context, cfg SidecarConfig) (string, error) {
	// Validate input
	if cfg.Image == "" {
		return "", fmt.Errorf("sidecar image cannot be empty")
	}
	if cfg.NetworkID == "" {
		return "", fmt.Errorf("sidecar network ID cannot be empty")
	}
	if cfg.Name == "" {
		return "", fmt.Errorf("sidecar name cannot be empty")
	}

	// Pull image if not present
	if err := m.ensureImage(ctx, cfg.Image); err != nil {
		return "", fmt.Errorf("pulling sidecar image: %w", err)
	}

	mounts := buildContainerMounts(cfg.Mounts, nil)

	// Create container with labels for orphan cleanup
	labels := make(map[string]string)
	if cfg.RunID != "" {
		labels["moat.run-id"] = cfg.RunID
		labels["moat.role"] = "buildkit-sidecar" // default, can be overridden
	}
	for k, v := range cfg.Labels {
		labels[k] = v
	}

	resp, err := m.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:    cfg.Image,
			Cmd:      cfg.Cmd,
			Hostname: cfg.Hostname,
			Labels:   labels,
			Env:      cfg.Env,
		},
		HostConfig: &container.HostConfig{
			Runtime:     m.ociRuntime, // Use same OCI runtime as main container
			NetworkMode: container.NetworkMode(cfg.NetworkID),
			Privileged:  cfg.Privileged,
			Mounts:      mounts,
			Resources: container.Resources{
				Memory: int64(cfg.MemoryMB) * 1024 * 1024, // 0 means no limit
			},
		},
		NetworkingConfig: &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{
				cfg.NetworkID: {
					Aliases: []string{cfg.Hostname},
				},
			},
		},
		Name: cfg.Name,
	})
	if err != nil {
		return "", fmt.Errorf("creating sidecar container: %w", err)
	}

	// Start container
	if _, err := m.cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		// Clean up on failure
		_, _ = m.cli.ContainerRemove(ctx, resp.ID, client.ContainerRemoveOptions{Force: true})
		return "", fmt.Errorf("starting sidecar container: %w", err)
	}

	return resp.ID, nil
}

// InspectContainer returns container inspection data.
func (m *dockerSidecarManager) InspectContainer(ctx context.Context, containerID string) (InspectResponse, error) {
	inspect, err := m.cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return InspectResponse{}, fmt.Errorf("inspecting container: %w", err)
	}
	// Convert Docker's inspect response to our common type
	return InspectResponse{
		State: &State{
			Running: inspect.Container.State.Running,
		},
	}, nil
}

// ensureImage pulls an image if it doesn't exist locally.
func (m *dockerSidecarManager) ensureImage(ctx context.Context, imageName string) error {
	exists, err := m.imageExists(ctx, imageName)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	output.PullingImage(imageName)
	reader, err := m.cli.ImagePull(ctx, imageName, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pulling image %s: %w", imageName, err)
	}
	defer reader.Close()

	// Drain the reader to complete the pull (discard JSON progress output)
	_, _ = io.Copy(io.Discard, reader)
	return nil
}

// imageExists checks if an image exists locally.
func (m *dockerSidecarManager) imageExists(ctx context.Context, tag string) (bool, error) {
	_, err := m.cli.ImageInspect(ctx, tag)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("inspecting image %s: %w", tag, err)
	}
	return true, nil
}

// dockerBuildManager methods

// ImageExists checks if an image exists locally.
func (m *dockerBuildManager) ImageExists(ctx context.Context, tag string) (bool, error) {
	_, err := m.cli.ImageInspect(ctx, tag)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("inspecting image %s: %w", tag, err)
	}
	return true, nil
}

// BuildImage builds a Docker image from Dockerfile content.
//
// Build routing:
//  1. BUILDKIT_HOST set       → standalone BuildKit (dind sidecar)
//  2. MOAT_DISABLE_BUILDKIT=1 → legacy builder directly
//  3. Default                 → try Docker's embedded BuildKit, fall back to legacy builder
//
// Note: opts.DNS is ignored for Docker builds; Docker uses daemon-level DNS configuration.
func (m *dockerBuildManager) BuildImage(ctx context.Context, dockerfile string, tag string, opts BuildOptions) error {
	// Use standalone BuildKit client if BUILDKIT_HOST is set (docker:dind mode with BuildKit sidecar)
	if buildkitHost := os.Getenv("BUILDKIT_HOST"); buildkitHost != "" {
		log.Debug("using standalone buildkit client for image build", "buildkit_host", buildkitHost, "tag", tag)
		return m.buildImageWithBuildKit(ctx, dockerfile, tag, opts)
	}

	// Skip BuildKit entirely if explicitly disabled
	if os.Getenv("MOAT_DISABLE_BUILDKIT") == "1" {
		log.Debug("buildkit disabled via MOAT_DISABLE_BUILDKIT, using legacy builder", "tag", tag)
		return m.buildImageWithLegacyBuilder(ctx, dockerfile, tag, opts)
	}

	// Default: try Docker's embedded BuildKit, fall back to legacy builder
	log.Debug("trying embedded buildkit for image build", "tag", tag)
	err := m.buildImageWithEmbeddedBuildKit(ctx, dockerfile, tag, opts)
	if err == nil {
		return nil
	}
	log.Debug("embedded buildkit unavailable, falling back to legacy builder", "error", err)
	ui.Warn("BuildKit unavailable, falling back to legacy builder")
	return m.buildImageWithLegacyBuilder(ctx, dockerfile, tag, opts)
}

// prepareBuildContext creates a temp directory with the Dockerfile and context files,
// and returns the directory path and target platform. The caller must defer os.RemoveAll
// on the returned directory.
func prepareBuildContext(dockerfile string, opts BuildOptions) (tmpDir string, platform string, err error) {
	tmpDir, err = os.MkdirTemp("", "moat-build-*")
	if err != nil {
		return "", "", fmt.Errorf("creating temp dir: %w", err)
	}

	dockerfilePath := filepath.Join(tmpDir, "Dockerfile")
	if writeErr := os.WriteFile(dockerfilePath, []byte(dockerfile), 0o644); writeErr != nil {
		os.RemoveAll(tmpDir)
		return "", "", fmt.Errorf("writing Dockerfile: %w", writeErr)
	}

	for name, content := range opts.ContextFiles {
		path := filepath.Join(tmpDir, name)
		if dir := filepath.Dir(path); dir != tmpDir {
			if mkdirErr := os.MkdirAll(dir, 0o755); mkdirErr != nil {
				os.RemoveAll(tmpDir)
				return "", "", fmt.Errorf("creating context dir for %s: %w", name, mkdirErr)
			}
		}
		if writeErr := os.WriteFile(path, content, 0o644); writeErr != nil {
			os.RemoveAll(tmpDir)
			return "", "", fmt.Errorf("writing context file %s: %w", name, writeErr)
		}
	}

	platform = "linux/amd64"
	if goruntime.GOARCH == "arm64" {
		platform = "linux/arm64"
	}

	return tmpDir, platform, nil
}

// buildImageWithBuildKit builds an image using the standalone BuildKit client.
func (m *dockerBuildManager) buildImageWithBuildKit(ctx context.Context, dockerfile string, tag string, opts BuildOptions) error {
	tmpDir, platform, err := prepareBuildContext(dockerfile, opts)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	bkClient, err := buildkit.NewClient()
	if err != nil {
		return fmt.Errorf("creating buildkit client: %w", err)
	}

	return bkClient.Build(ctx, buildkit.BuildOptions{
		Tag:        tag,
		ContextDir: tmpDir,
		NoCache:    opts.NoCache,
		Platform:   platform,
	})
}

// buildImageWithEmbeddedBuildKit builds an image using Docker's embedded BuildKit.
// Connects via DialHijack on /grpc and /session — the same mechanism `docker buildx` uses.
// Returns an error if embedded BuildKit is not available (caller should fall back to legacy builder).
func (m *dockerBuildManager) buildImageWithEmbeddedBuildKit(ctx context.Context, dockerfile string, tag string, opts BuildOptions) error {
	bkClient := buildkit.NewEmbeddedClient(
		func(ctx context.Context, _ string) (net.Conn, error) {
			return m.cli.DialHijack(ctx, "/grpc", "h2c", nil)
		},
		func(ctx context.Context, proto string, meta map[string][]string) (net.Conn, error) {
			return m.cli.DialHijack(ctx, "/session", proto, meta)
		},
	)

	// Quick ping to verify embedded BuildKit is available.
	// If this fails, the caller falls back to the legacy builder.
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := bkClient.Ping(pingCtx); err != nil {
		return fmt.Errorf("embedded BuildKit not available: %w", err)
	}

	tmpDir, platform, err := prepareBuildContext(dockerfile, opts)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	return bkClient.Build(ctx, buildkit.BuildOptions{
		Tag:        tag,
		ContextDir: tmpDir,
		NoCache:    opts.NoCache,
		Platform:   platform,
	})
}

// buildImageWithLegacyBuilder builds an image using the Docker SDK's legacy (V1) builder.
// This is the fallback when BuildKit is not available.
func (m *dockerBuildManager) buildImageWithLegacyBuilder(ctx context.Context, dockerfile string, tag string, opts BuildOptions) error {
	// Determine platform based on host architecture
	platform := ocispec.Platform{OS: "linux", Architecture: "amd64"}
	if goruntime.GOARCH == "arm64" {
		platform.Architecture = "arm64"
	}

	return m.buildImageWithBuilder(ctx, dockerfile, tag, platform, build.BuilderV1, opts)
}

// buildImageWithBuilder performs the actual image build with the specified builder.
func (m *dockerBuildManager) buildImageWithBuilder(ctx context.Context, dockerfile string, tag string, platform ocispec.Platform, builderVersion build.BuilderVersion, opts BuildOptions) error {
	// Create a tar archive with the Dockerfile
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	// Add Dockerfile to tar
	header := &tar.Header{
		Name: "Dockerfile",
		Mode: 0o644,
		Size: int64(len(dockerfile)),
	}
	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("writing tar header: %w", err)
	}
	if _, err := tw.Write([]byte(dockerfile)); err != nil {
		return fmt.Errorf("writing Dockerfile to tar: %w", err)
	}

	// Add context files to tar
	for name, content := range opts.ContextFiles {
		h := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(h); err != nil {
			return fmt.Errorf("writing tar header for %s: %w", name, err)
		}
		if _, err := tw.Write(content); err != nil {
			return fmt.Errorf("writing %s to tar: %w", name, err)
		}
	}

	if err := tw.Close(); err != nil {
		return fmt.Errorf("closing tar writer: %w", err)
	}

	output.BuildingImage(tag)

	// Build the image
	resp, err := m.cli.ImageBuild(ctx, &buf, client.ImageBuildOptions{
		Tags:       []string{tag},
		Dockerfile: "Dockerfile",
		Remove:     true,
		Platforms:  []ocispec.Platform{platform},
		Version:    builderVersion,
		NoCache:    opts.NoCache,
	})
	if err != nil {
		return fmt.Errorf("building image: %w", err)
	}
	defer resp.Body.Close()

	// Stream build output and check for errors
	decoder := json.NewDecoder(resp.Body)
	for {
		var msg struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		if err := decoder.Decode(&msg); err != nil {
			if err == io.EOF {
				break
			}
			return fmt.Errorf("reading build output: %w", err)
		}
		if msg.Error != "" {
			return fmt.Errorf("build error: %s", msg.Error)
		}
		if msg.Stream != "" {
			fmt.Print(msg.Stream)
		}
	}

	return nil
}

// GetImageHomeDir returns the home directory configured in an image.
// It inspects the image config for the USER directive and determines the home directory.
// Returns "/root" if detection fails or the user is root.
func (m *dockerBuildManager) GetImageHomeDir(ctx context.Context, imageName string) string {
	// Default to /root
	const defaultHome = "/root"

	// Ensure image is available first
	if err := m.ensureImage(ctx, imageName); err != nil {
		return defaultHome
	}

	inspect, err := m.cli.ImageInspect(ctx, imageName)
	if err != nil {
		return defaultHome
	}

	// Check for explicit HOME in environment
	for _, env := range inspect.Config.Env {
		if strings.HasPrefix(env, "HOME=") {
			return strings.TrimPrefix(env, "HOME=")
		}
	}

	// Check the USER directive - if non-root, derive home from it
	user := inspect.Config.User
	if user == "" || user == "root" || user == "0" {
		return defaultHome
	}

	// For non-root users, common convention is /home/<user>
	// Strip any UID:GID format (e.g., "1000:1000" or "node:node")
	if colonIdx := strings.Index(user, ":"); colonIdx != -1 {
		user = user[:colonIdx]
	}

	// If it's a numeric UID, we can't determine the home directory
	if _, err := strconv.Atoi(user); err == nil {
		return defaultHome
	}

	// Validate username contains only safe characters (POSIX username pattern)
	// This prevents path traversal attacks from malicious image configs
	if !isValidUsername(user) {
		return defaultHome
	}

	return "/home/" + user
}

// ensureImage pulls an image if it doesn't exist locally.
func (m *dockerBuildManager) ensureImage(ctx context.Context, imageName string) error {
	exists, err := m.ImageExists(ctx, imageName)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	output.PullingImage(imageName)
	reader, err := m.cli.ImagePull(ctx, imageName, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pulling image %s: %w", imageName, err)
	}
	defer reader.Close()

	// Drain the reader to complete the pull (discard JSON progress output)
	_, _ = io.Copy(io.Discard, reader)
	return nil
}
