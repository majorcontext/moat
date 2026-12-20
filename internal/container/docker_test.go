package container

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

func TestBuildContainerMounts_TmpfsWritableAndExec(t *testing.T) {
	got := buildContainerMounts(nil, []TmpfsMount{{Target: "/workspace/node_modules"}})

	if len(got) != 1 {
		t.Fatalf("got %d mounts, want 1", len(got))
	}
	if got[0].Type != mount.TypeTmpfs {
		t.Errorf("Type = %v, want %v", got[0].Type, mount.TypeTmpfs)
	}
	if got[0].TmpfsOptions == nil {
		t.Fatal("TmpfsOptions is nil")
	}
	if got[0].TmpfsOptions.Mode != tmpfsMode {
		t.Errorf("Mode = %o, want %o", got[0].TmpfsOptions.Mode, tmpfsMode)
	}
	wantOpts := [][]string{{"exec"}}
	if !reflect.DeepEqual(got[0].TmpfsOptions.Options, wantOpts) {
		t.Errorf("Options = %v, want %v", got[0].TmpfsOptions.Options, wantOpts)
	}
}

func TestBuildContainerMounts_BindMounts(t *testing.T) {
	binds := []MountConfig{
		{Source: "/host/project", Target: "/workspace", ReadOnly: false},
		{Source: "/host/secret", Target: "/etc/secret", ReadOnly: true},
	}

	got := buildContainerMounts(binds, nil)

	want := []mount.Mount{
		{Type: mount.TypeBind, Source: "/host/project", Target: "/workspace", ReadOnly: false},
		{Type: mount.TypeBind, Source: "/host/secret", Target: "/etc/secret", ReadOnly: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildContainerMounts() = %#v, want %#v", got, want)
	}
}

// A MountConfig with Volume:true becomes a Docker named-volume mount
// (Type=volume, Source is the volume name); without it, a bind mount.
func TestBuildContainerMounts_NamedVolume(t *testing.T) {
	binds := []MountConfig{
		{Source: "/host/project", Target: "/workspace"},
		{Source: "moat_agent_node-modules", Target: "/workspace/node_modules", Volume: true},
	}

	got := buildContainerMounts(binds, nil)

	want := []mount.Mount{
		{Type: mount.TypeBind, Source: "/host/project", Target: "/workspace"},
		{Type: mount.TypeVolume, Source: "moat_agent_node-modules", Target: "/workspace/node_modules"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildContainerMounts() = %#v, want %#v", got, want)
	}
}

// volumeOwnershipPlan: needs the helper only for a non-root container that has
// named volumes; skips for a root entrypoint or when there are no named volumes.
func TestVolumeOwnershipPlan(t *testing.T) {
	volMounts := []MountConfig{
		{Source: "/host/proj", Target: "/workspace"},                             // bind, ignored
		{Source: "moat_a_nm", Target: "/workspace/node_modules", Volume: true},   // volume
		{Source: "moat_a_store", Target: "/workspace/.pnpm-store", Volume: true}, // volume
	}

	// root entrypoint (User empty): moat-init chowns, no helper
	if _, _, ok := volumeOwnershipPlan(Config{User: "", Mounts: volMounts}); ok {
		t.Error("root entrypoint should not need the ownership helper")
	}
	// explicit root entrypoint ("0:0", forced by volume mode): also moat-init's
	// job, so still no helper. Without this case the helper would run and chown
	// the volume root to 0:0 (root), leaving the run user unable to write it.
	if _, _, ok := volumeOwnershipPlan(Config{User: "0:0", Mounts: volMounts}); ok {
		t.Error("0:0 root entrypoint should not need the ownership helper")
	}
	// non-root but no named volumes: nothing to do
	if _, _, ok := volumeOwnershipPlan(Config{User: "1000:1000", Mounts: []MountConfig{{Source: "/h", Target: "/workspace"}}}); ok {
		t.Error("no named volumes should not need the ownership helper")
	}
	// non-root with named volumes: plan covers only the volumes, in order
	mounts, cmd, ok := volumeOwnershipPlan(Config{User: "1000:1000", Mounts: volMounts})
	if !ok {
		t.Fatal("non-root + named volumes should need the ownership helper")
	}
	wantMounts := []mount.Mount{
		{Type: mount.TypeVolume, Source: "moat_a_nm", Target: "/moat-vol/0"},
		{Type: mount.TypeVolume, Source: "moat_a_store", Target: "/moat-vol/1"},
	}
	if !reflect.DeepEqual(mounts, wantMounts) {
		t.Errorf("helper mounts = %#v, want %#v", mounts, wantMounts)
	}
	wantCmd := []string{"chown", "1000:1000", "/moat-vol/0", "/moat-vol/1"}
	if !reflect.DeepEqual(cmd, wantCmd) {
		t.Errorf("chown cmd = %#v, want %#v", cmd, wantCmd)
	}
}

// The ownership helper must put chown in Entrypoint, not Cmd: moat-built images
// set ENTRYPOINT=moat-init, which drops to moatuser before running Cmd args, so a
// Cmd-only helper would chown as the non-root user and fail with EPERM.
func TestVolumeOwnershipHelperConfig(t *testing.T) {
	cmd := []string{"chown", "1000:1000", "/moat-vol/0"}
	c := volumeOwnershipHelperConfig(Config{Image: "moat/run:test"}, cmd)
	if !reflect.DeepEqual(c.Entrypoint, cmd) {
		t.Errorf("Entrypoint = %#v, want %#v (chown must override the image ENTRYPOINT)", c.Entrypoint, cmd)
	}
	if len(c.Cmd) != 0 {
		t.Errorf("Cmd must be empty (chown is the entrypoint), got %#v", c.Cmd)
	}
	if c.User != "0:0" {
		t.Errorf("User = %q, want 0:0", c.User)
	}
}

// Tmpfs must follow binds in the output slice so overlays of paths inside a
// bind take effect on the daemon side.
func TestBuildContainerMounts_TmpfsAfterBind(t *testing.T) {
	binds := []MountConfig{{Source: "/host/project", Target: "/workspace"}}
	tmpfs := []TmpfsMount{{Target: "/workspace/node_modules"}}

	got := buildContainerMounts(binds, tmpfs)

	if len(got) != 2 {
		t.Fatalf("got %d mounts, want 2", len(got))
	}
	if got[0].Type != mount.TypeBind {
		t.Errorf("mounts[0].Type = %v, want bind", got[0].Type)
	}
	if got[1].Type != mount.TypeTmpfs {
		t.Errorf("mounts[1].Type = %v, want tmpfs", got[1].Type)
	}
}

func TestConfig_GroupAdd(t *testing.T) {
	// Verify that GroupAdd field can be set on Config struct
	// and is properly typed as []string
	cfg := Config{
		Name:     "test-container",
		Image:    "ubuntu:22.04",
		GroupAdd: []string{"999", "docker"},
	}

	// Verify the GroupAdd field is set correctly
	if len(cfg.GroupAdd) != 2 {
		t.Errorf("expected GroupAdd to have 2 elements, got %d", len(cfg.GroupAdd))
	}
	if cfg.GroupAdd[0] != "999" {
		t.Errorf("expected GroupAdd[0] to be '999', got %q", cfg.GroupAdd[0])
	}
	if cfg.GroupAdd[1] != "docker" {
		t.Errorf("expected GroupAdd[1] to be 'docker', got %q", cfg.GroupAdd[1])
	}
}

func TestConfig_GroupAddEmpty(t *testing.T) {
	// Verify that Config works correctly with empty GroupAdd
	cfg := Config{
		Name:  "test-container",
		Image: "ubuntu:22.04",
	}

	// GroupAdd should be nil by default
	if cfg.GroupAdd != nil {
		t.Errorf("expected GroupAdd to be nil by default, got %v", cfg.GroupAdd)
	}
}

func TestConfig_Privileged(t *testing.T) {
	// Verify that Privileged field can be set on Config struct
	cfg := Config{
		Name:       "test-container",
		Image:      "ubuntu:22.04",
		Privileged: true,
	}

	// Verify the Privileged field is set correctly
	if !cfg.Privileged {
		t.Errorf("expected Privileged to be true, got false")
	}
}

func TestConfig_PrivilegedDefault(t *testing.T) {
	// Verify that Config defaults to non-privileged mode
	cfg := Config{
		Name:  "test-container",
		Image: "ubuntu:22.04",
	}

	// Privileged should be false by default
	if cfg.Privileged {
		t.Errorf("expected Privileged to be false by default, got true")
	}
}

func TestDockerRuntime_Type(t *testing.T) {
	// Test that DockerRuntime returns correct type
	// Note: This doesn't require a Docker daemon
	r := &DockerRuntime{}
	if r.Type() != RuntimeDocker {
		t.Errorf("Type() = %v, want %v", r.Type(), RuntimeDocker)
	}
}

func TestDockerRuntime_GVisorCaching(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}
	defer rt.Close()

	// First call - should check and cache
	result1 := rt.gvisorAvailable()

	// Second call - should use cached result
	result2 := rt.gvisorAvailable()

	// Results should be consistent
	if result1 != result2 {
		t.Errorf("gvisorAvailable returned inconsistent results: first=%v, second=%v", result1, result2)
	}

	// Verify the cached value matches the result
	if rt.gvisorAvail != result1 {
		t.Errorf("cached value doesn't match result: cached=%v, result=%v", rt.gvisorAvail, result1)
	}
}

func TestDockerRuntime_GVisorCaching_Concurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}
	defer rt.Close()

	// Run 10 concurrent calls to verify thread safety and consistent results
	const numGoroutines = 10
	results := make([]bool, numGoroutines)
	var wg sync.WaitGroup

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = rt.gvisorAvailable()
		}(i)
	}
	wg.Wait()

	// All results should be identical (validates sync.Once correctness)
	for i := 1; i < len(results); i++ {
		if results[i] != results[0] {
			t.Errorf("concurrent call %d returned %v, expected %v", i, results[i], results[0])
		}
	}

	// Verify the cached value matches all results
	if rt.gvisorAvail != results[0] {
		t.Errorf("cached value %v doesn't match results %v", rt.gvisorAvail, results[0])
	}
}

func TestDockerRuntime_CreateNetwork(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}

	networkName := "test-moat-network-" + strconv.FormatInt(time.Now().Unix(), 10)
	networkID, err := rt.NetworkManager().CreateNetwork(ctx, networkName)
	if err != nil {
		t.Fatalf("CreateNetwork failed: %v", err)
	}
	defer rt.NetworkManager().RemoveNetwork(ctx, networkID)

	if networkID == "" {
		t.Fatal("CreateNetwork returned empty network ID")
	}

	// Verify network exists
	inspect, err := rt.cli.NetworkInspect(ctx, networkID, client.NetworkInspectOptions{})
	if err != nil {
		t.Fatalf("network not created: %v", err)
	}
	if inspect.Network.Name != networkName {
		t.Errorf("network name: got %q, want %q", inspect.Network.Name, networkName)
	}
}

func TestDockerRuntime_RemoveNetwork(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}

	networkName := "test-moat-network-" + strconv.FormatInt(time.Now().Unix(), 10)
	networkID, err := rt.NetworkManager().CreateNetwork(ctx, networkName)
	if err != nil {
		t.Fatalf("CreateNetwork failed: %v", err)
	}

	if err := rt.NetworkManager().RemoveNetwork(ctx, networkID); err != nil {
		t.Fatalf("RemoveNetwork failed: %v", err)
	}

	// Verify network is gone
	_, err = rt.cli.NetworkInspect(ctx, networkID, client.NetworkInspectOptions{})
	if err == nil {
		t.Fatal("network still exists after removal")
	}
}

func TestDockerRuntime_RemoveNetwork_NotFound(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}

	// Try to remove a network that doesn't exist
	if err := rt.NetworkManager().RemoveNetwork(ctx, "nonexistent-network-id"); err != nil {
		t.Fatalf("RemoveNetwork should not fail for non-existent network: %v", err)
	}
}

func TestDockerRuntime_RemoveNetwork_ActiveEndpoints(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}

	// Create a network
	networkName := "test-moat-network-" + strconv.FormatInt(time.Now().Unix(), 10)
	networkID, err := rt.NetworkManager().CreateNetwork(ctx, networkName)
	if err != nil {
		t.Fatalf("CreateNetwork failed: %v", err)
	}
	defer rt.NetworkManager().ForceRemoveNetwork(ctx, networkID)

	// Create a container attached to the network
	containerName := "test-moat-container-" + strconv.FormatInt(time.Now().Unix(), 10)
	containerID, err := rt.CreateContainer(ctx, Config{
		Name:        containerName,
		Image:       "alpine:latest",
		Cmd:         []string{"sleep", "10"},
		NetworkMode: networkName, // Attach to the network
	})
	if err != nil {
		t.Fatalf("CreateContainer failed: %v", err)
	}
	defer rt.RemoveContainer(ctx, containerID)

	// Start the container to create an active endpoint
	if err := rt.StartContainer(ctx, containerID); err != nil {
		t.Fatalf("StartContainer failed: %v", err)
	}

	// Try to remove the network while the container is running
	// This should now return an error (active endpoints are no longer silently swallowed)
	if err := rt.NetworkManager().RemoveNetwork(ctx, networkID); err == nil {
		t.Fatal("RemoveNetwork should fail for network with active endpoints")
	}

	// ForceRemoveNetwork should succeed even with active endpoints
	if err := rt.NetworkManager().ForceRemoveNetwork(ctx, networkID); err != nil {
		t.Fatalf("ForceRemoveNetwork failed: %v", err)
	}

	// Verify network is gone
	_, err = rt.cli.NetworkInspect(ctx, networkID, client.NetworkInspectOptions{})
	if err == nil {
		t.Fatal("network still exists after force removal")
	}

	// Cleanup: stop and remove the container
	rt.StopContainer(ctx, containerID)
	rt.RemoveContainer(ctx, containerID)
}

func TestDockerRuntime_ForceRemoveNetwork(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}

	// Create a network
	networkName := "test-moat-network-" + strconv.FormatInt(time.Now().Unix(), 10)
	networkID, err := rt.NetworkManager().CreateNetwork(ctx, networkName)
	if err != nil {
		t.Fatalf("CreateNetwork failed: %v", err)
	}

	// Create and start a container attached to the network
	containerName := "test-moat-container-" + strconv.FormatInt(time.Now().Unix(), 10)
	containerID, err := rt.CreateContainer(ctx, Config{
		Name:        containerName,
		Image:       "alpine:latest",
		Cmd:         []string{"sleep", "30"},
		NetworkMode: networkName,
	})
	if err != nil {
		t.Fatalf("CreateContainer failed: %v", err)
	}
	defer rt.RemoveContainer(ctx, containerID)

	if err := rt.StartContainer(ctx, containerID); err != nil {
		t.Fatalf("StartContainer failed: %v", err)
	}

	// ForceRemoveNetwork should disconnect the container and remove the network
	if err := rt.NetworkManager().ForceRemoveNetwork(ctx, networkID); err != nil {
		t.Fatalf("ForceRemoveNetwork failed: %v", err)
	}

	// Verify network is gone
	_, err = rt.cli.NetworkInspect(ctx, networkID, client.NetworkInspectOptions{})
	if err == nil {
		t.Fatal("network still exists after force removal")
	}

	// Cleanup
	rt.StopContainer(ctx, containerID)
}

func TestDockerRuntime_ForceRemoveNetwork_NotFound(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}

	// ForceRemoveNetwork should not fail for a nonexistent network
	if err := rt.NetworkManager().ForceRemoveNetwork(ctx, "nonexistent-network-id"); err != nil {
		t.Fatalf("ForceRemoveNetwork should not fail for non-existent network: %v", err)
	}
}

func TestDockerRuntime_ListNetworks(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}

	// Create a moat-managed network (CreateNetwork adds moat.managed label)
	networkName := "test-moat-network-" + strconv.FormatInt(time.Now().Unix(), 10)
	networkID, err := rt.NetworkManager().CreateNetwork(ctx, networkName)
	if err != nil {
		t.Fatalf("CreateNetwork failed: %v", err)
	}
	defer rt.NetworkManager().RemoveNetwork(ctx, networkID)

	// ListNetworks should include the network we just created
	networks, err := rt.NetworkManager().ListNetworks(ctx)
	if err != nil {
		t.Fatalf("ListNetworks failed: %v", err)
	}

	found := false
	for _, n := range networks {
		if n.ID == networkID {
			found = true
			if n.Name != networkName {
				t.Errorf("network name: got %q, want %q", n.Name, networkName)
			}
			break
		}
	}
	if !found {
		t.Errorf("created network %s not found in ListNetworks results", networkName)
	}
}

func TestDockerRuntime_StartSidecar(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx := context.Background()
	rt, err := NewDockerRuntime(false)
	if err != nil {
		t.Fatalf("failed to create runtime: %v", err)
	}

	// Create network first
	networkName := "test-moat-network-" + strconv.FormatInt(time.Now().Unix(), 10)
	networkID, err := rt.NetworkManager().CreateNetwork(ctx, networkName)
	if err != nil {
		t.Fatalf("CreateNetwork failed: %v", err)
	}
	defer rt.NetworkManager().RemoveNetwork(ctx, networkID)

	// Start sidecar
	cfg := SidecarConfig{
		Image:     "alpine:latest",
		Name:      "test-sidecar-" + strconv.FormatInt(time.Now().Unix(), 10),
		Hostname:  "testsidecar",
		NetworkID: networkID,
		Cmd:       []string{"sleep", "30"},
	}

	containerID, err := rt.SidecarManager().StartSidecar(ctx, cfg)
	if err != nil {
		t.Fatalf("StartSidecar failed: %v", err)
	}
	defer rt.StopContainer(ctx, containerID)

	if containerID == "" {
		t.Fatal("StartSidecar returned empty container ID")
	}

	// Verify container is running
	inspect, err := rt.cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		t.Fatalf("container not created: %v", err)
	}
	if !inspect.Container.State.Running {
		t.Error("container is not running")
	}
	if inspect.Container.Config.Hostname != "testsidecar" {
		t.Errorf("hostname: got %q, want %q", inspect.Container.Config.Hostname, "testsidecar")
	}

	// Verify attached to network
	if _, ok := inspect.Container.NetworkSettings.Networks[networkName]; !ok {
		t.Errorf("container not attached to network %q", networkName)
	}
}

func TestDockerRuntime_StartSidecar_ValidationEmptyImage(t *testing.T) {
	ctx := context.Background()
	rt := &DockerRuntime{}
	rt.sidecarMgr = &dockerSidecarManager{}

	cfg := SidecarConfig{
		Image:     "", // Empty image
		Name:      "test-sidecar",
		Hostname:  "testsidecar",
		NetworkID: "network-123",
		Cmd:       []string{"sleep", "30"},
	}

	_, err := rt.SidecarManager().StartSidecar(ctx, cfg)
	if err == nil {
		t.Fatal("StartSidecar should fail with empty image")
	}
	if err.Error() != "sidecar image cannot be empty" {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDockerRuntime_StartSidecar_ValidationEmptyNetworkID(t *testing.T) {
	ctx := context.Background()
	rt := &DockerRuntime{}
	rt.sidecarMgr = &dockerSidecarManager{}

	cfg := SidecarConfig{
		Image:     "alpine:latest",
		Name:      "test-sidecar",
		Hostname:  "testsidecar",
		NetworkID: "", // Empty network ID
		Cmd:       []string{"sleep", "30"},
	}

	_, err := rt.SidecarManager().StartSidecar(ctx, cfg)
	if err == nil {
		t.Fatal("StartSidecar should fail with empty network ID")
	}
	if err.Error() != "sidecar network ID cannot be empty" {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDockerRuntime_StartSidecar_ValidationEmptyName(t *testing.T) {
	ctx := context.Background()
	rt := &DockerRuntime{}
	rt.sidecarMgr = &dockerSidecarManager{}

	cfg := SidecarConfig{
		Image:     "alpine:latest",
		Name:      "", // Empty name
		Hostname:  "testsidecar",
		NetworkID: "network-123",
		Cmd:       []string{"sleep", "30"},
	}

	_, err := rt.SidecarManager().StartSidecar(ctx, cfg)
	if err == nil {
		t.Fatal("StartSidecar should fail with empty name")
	}
	if err.Error() != "sidecar name cannot be empty" {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDockerRuntime_BuildImage_PathSelection(t *testing.T) {
	tests := []struct {
		name            string
		buildkitHost    string
		disableBuildKit string
		wantLegacy      bool // true if we expect the legacy builder path
	}{
		{
			name:         "uses standalone buildkit when BUILDKIT_HOST is set",
			buildkitHost: "tcp://192.0.2.1:1", // non-routable TEST-NET-1 address (RFC 5737)
			wantLegacy:   false,
		},
		{
			name:            "uses legacy builder when MOAT_DISABLE_BUILDKIT is set",
			disableBuildKit: "1",
			wantLegacy:      true,
		},
		{
			name:       "tries embedded buildkit then falls back to legacy builder",
			wantLegacy: true, // embedded fails (non-existent socket), falls back
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Save and restore env vars
			oldBuildKitHost := os.Getenv("BUILDKIT_HOST")
			oldDisableBuildKit := os.Getenv("MOAT_DISABLE_BUILDKIT")
			defer func() {
				if oldBuildKitHost != "" {
					os.Setenv("BUILDKIT_HOST", oldBuildKitHost)
				} else {
					os.Unsetenv("BUILDKIT_HOST")
				}
				if oldDisableBuildKit != "" {
					os.Setenv("MOAT_DISABLE_BUILDKIT", oldDisableBuildKit)
				} else {
					os.Unsetenv("MOAT_DISABLE_BUILDKIT")
				}
			}()

			// Set env vars for this test
			if tt.buildkitHost != "" {
				os.Setenv("BUILDKIT_HOST", tt.buildkitHost)
			} else {
				os.Unsetenv("BUILDKIT_HOST")
			}
			if tt.disableBuildKit != "" {
				os.Setenv("MOAT_DISABLE_BUILDKIT", tt.disableBuildKit)
			} else {
				os.Unsetenv("MOAT_DISABLE_BUILDKIT")
			}

			// Create a Docker client pointing to a non-existent socket.
			// This avoids nil-pointer panics and produces proper errors from each path.
			cli, err := client.New(client.WithHost("unix:///nonexistent.sock"))
			if err != nil {
				t.Fatalf("failed to create docker client: %v", err)
			}
			defer cli.Close()

			mgr := &dockerBuildManager{cli: cli}

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			err = mgr.BuildImage(ctx, "FROM alpine:latest\n", "test:latest", BuildOptions{})
			if err == nil {
				t.Fatal("expected error, got nil")
			}

			// Verify routing by checking whether the error came from the legacy builder.
			// The legacy builder always wraps errors as "building image: ..." from
			// buildImageWithBuilder's call to m.cli.ImageBuild. The standalone BuildKit
			// path never reaches that code — its errors come from WaitForReady or Solve.
			errMsg := strings.ToLower(err.Error())
			gotLegacy := strings.Contains(errMsg, "building image")

			if tt.wantLegacy && !gotLegacy {
				t.Errorf("expected legacy builder path (error containing \"building image\"), got: %v", err)
			}
			if !tt.wantLegacy && gotLegacy {
				t.Errorf("expected standalone buildkit path, but got legacy builder error: %v", err)
			}
		})
	}
}

func TestAcceptRulesForSerialAndHostPorts(t *testing.T) {
	// Strict + devices is the point of the plumbing: the serial listener's
	// OS-assigned port must appear in the allowlist or the firewall silently
	// drops the device.
	got := acceptRulesFor([]int{45678, 45679}, "172.17.0.1")
	want := "iptables -w -A OUTPUT -p tcp -d 172.17.0.1 --dport 45678 -j ACCEPT\n" +
		"iptables -w -A OUTPUT -p tcp -d 172.17.0.1 --dport 45679 -j ACCEPT\n"
	if got != want {
		t.Fatalf("acceptRulesFor = %q, want %q", got, want)
	}
	// The destination is the point. A rule without -d lets the container reach
	// that port on every host it can route to, which is a far wider hole than
	// the one serial listener it exists to permit.
	if !strings.Contains(got, "-d 172.17.0.1 --dport") {
		t.Fatalf("acceptRulesFor emitted an unscoped rule: %q", got)
	}
	// Companion: no allowed ports must produce a no-op, not an empty command
	// list (an empty %s would leave two blank lines — valid, but ":" states
	// the intent and survives any future wrapper).
	if got := acceptRulesFor(nil, "172.17.0.1"); got != ":" {
		t.Fatalf("acceptRulesFor(nil) = %q, want \":\"", got)
	}
	// Companion: ports with no destination must also be a no-op. Emitting them
	// unscoped is the failure this parameter exists to prevent, so a missing
	// address has to fail closed rather than fall back to a bare --dport.
	if got := acceptRulesFor([]int{45678}, ""); got != ":" {
		t.Fatalf("acceptRulesFor(ports, \"\") = %q, want \":\" — never an unscoped rule", got)
	}
}

func TestIPv6AcceptRules(t *testing.T) {
	// The shared IPv6 renderer (used by both the Docker and Apple firewall
	// scripts) must emit complete "$IP6T -w 5 -A OUTPUT ..." commands, each
	// terminated with "&&" so it chains into the all-or-nothing IPv6 block
	// ahead of the final DROP. A prior version emitted bare argument fragments
	// that concatenated into "$IP6T -w 5-A OUTPUT" (no space) and a dangling
	// "$IP6T -w 5"; ip6tables rejects both with a non-zero exit, so the "&&"
	// chain failed and the else-branch flushed the whole IPv6 policy on every
	// strict run — serial or not.
	got := ipv6AcceptRules([]int{45678, 45679}, "fd00::1")
	want := "$IP6T -w 5 -A OUTPUT -p tcp -d fd00::1 --dport 45678 -j ACCEPT &&\n\t\t\t   " +
		"$IP6T -w 5 -A OUTPUT -p tcp -d fd00::1 --dport 45679 -j ACCEPT &&\n\t\t\t   "
	if got != want {
		t.Fatalf("ipv6AcceptRules = %q, want %q", got, want)
	}
	// Regression guards on the exact malformations the old fragment produced.
	if strings.Contains(got, "$IP6T -w 5-A") {
		t.Fatalf("ipv6AcceptRules emits a spaceless \"$IP6T -w 5-A\": %q", got)
	}
	for _, line := range strings.Split(strings.TrimSpace(got), "&&") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "$IP6T -w 5 -A OUTPUT ") {
			t.Fatalf("ipv6AcceptRules produced a non-command fragment %q in %q", line, got)
		}
	}
	// Companion: no allowed ports emits nothing, so the proxy rule's "&&"
	// flows straight to the final DROP (unlike the standalone IPv4 block,
	// whose empty case needs a ":" no-op).
	if got := ipv6AcceptRules(nil, "fd00::1"); got != "" {
		t.Fatalf("ipv6AcceptRules(nil) = %q, want empty", got)
	}
	// An IPv4-bound listener has nothing to reach over IPv6, so the v6 chain
	// must stay shut rather than open the port on both stacks.
	if got := ipv6AcceptRules([]int{45678}, "172.17.0.1"); got != "" {
		t.Fatalf("ipv6AcceptRules with an IPv4 destination = %q, want empty", got)
	}
	if got := ipv6AcceptRules([]int{45678}, ""); got != "" {
		t.Fatalf("ipv6AcceptRules with no destination = %q, want empty", got)
	}
}

func TestSetupFirewallRejectsOutOfRangePorts(t *testing.T) {
	// A port outside 1..65535 in the allowlist must fail the firewall setup
	// rather than emit an iptables command that errors or silently truncates.
	r := &DockerRuntime{}
	for _, p := range []int{0, -1, 65536} {
		err := r.SetupFirewall(context.Background(), "c", "h", 8080, []int{p}, "172.17.0.1")
		if err == nil {
			t.Fatalf("SetupFirewall with extra port %d must fail", p)
		}
		// Assert on the reason: with the range check deleted this call still
		// fails (there is no container "c"), so a bare non-nil check passes
		// while the guard is gone.
		if !strings.Contains(err.Error(), "must be between 1 and 65535") {
			t.Fatalf("SetupFirewall with extra port %d failed for the wrong reason: %v", p, err)
		}
	}
	// Companion: the proxy port keeps its own range check.
	err := r.SetupFirewall(context.Background(), "c", "h", 0, nil, "")
	if err == nil {
		t.Fatal("SetupFirewall with proxy port 0 must fail")
	}
	if !strings.Contains(err.Error(), "must be between 1 and 65535") {
		t.Fatalf("SetupFirewall with proxy port 0 failed for the wrong reason: %v", err)
	}
}

// fakeDockerAPI serves ContainerInspect with the given network mode and
// records whether any exec was created, which is how SetupFirewall installs
// its iptables rules.
func fakeDockerAPI(t *testing.T, networkMode string) (*DockerRuntime, *atomic.Bool) {
	t.Helper()
	// Written on the server goroutine, read on the test goroutine.
	execCreated := &atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/containers/c/json"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Id":"c","HostConfig":{"NetworkMode":"` + networkMode + `"}}`))
		case strings.HasSuffix(req.URL.Path, "/containers/c/exec"):
			execCreated.Store(true)
			http.Error(w, `{"message":"exec not supported by fake"}`, http.StatusInternalServerError)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.41"))
	if err != nil {
		t.Fatalf("creating docker client: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	return &DockerRuntime{cli: cli}, execCreated
}

func TestSetupFirewallRefusesHostNetwork(t *testing.T) {
	// Under host networking the container's OUTPUT chain is the host's, so
	// installing the strict-policy rules would cut the machine's egress
	// (#493). SetupFirewall must refuse before running any iptables command.
	r, execCreated := fakeDockerAPI(t, "host")
	err := r.SetupFirewall(context.Background(), "c", "h", 8080, nil, "")
	if err == nil {
		t.Fatal("SetupFirewall on a host-network container must fail")
	}
	if !strings.Contains(err.Error(), "host networking") {
		t.Fatalf("SetupFirewall failed for the wrong reason: %v", err)
	}
	if execCreated.Load() {
		t.Fatal("SetupFirewall created an exec on a host-network container")
	}

	// Companion: a bridge container passes the guard and proceeds to the
	// iptables exec (which the fake rejects).
	r, execCreated = fakeDockerAPI(t, "bridge")
	err = r.SetupFirewall(context.Background(), "c", "h", 8080, nil, "")
	if err == nil || strings.Contains(err.Error(), "host networking") {
		t.Fatalf("SetupFirewall on a bridge container = %v, want the fake's exec error", err)
	}
	if !execCreated.Load() {
		t.Fatal("SetupFirewall did not reach the iptables exec on a bridge container")
	}
}

func TestDockerRuntimeUsesGVisor(t *testing.T) {
	for _, tt := range []struct {
		oci  string
		want bool
	}{
		{"runsc", true},
		{"", false},
		{"runc", false},
	} {
		r := &DockerRuntime{ociRuntime: tt.oci}
		if got := r.UsesGVisor(); got != tt.want {
			t.Errorf("UsesGVisor() with ociRuntime %q = %v, want %v", tt.oci, got, tt.want)
		}
	}
}

func TestDockerContainerStateMissing(t *testing.T) {
	rt, _ := fakeDockerAPI(t, "bridge")
	if _, err := rt.ContainerState(t.Context(), "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing container: %v", err)
	}
}
