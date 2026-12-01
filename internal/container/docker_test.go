package container

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
)

// TestCandidateEndpoints covers the probe order for the selected runtime mode.
// The assertions target the unix-socket branches, so skip on Windows where the
// named-pipe branch applies.
func TestCandidateEndpoints(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("endpoint layout differs on Windows (named pipes)")
	}

	t.Run("DOCKER_HOST override wins", func(t *testing.T) {
		t.Setenv("DOCKER_HOST", "tcp://daemon.example:2375")
		eps := candidateEndpoints("auto")
		if len(eps) != 1 {
			t.Fatalf("len = %d, want 1", len(eps))
		}
		if eps[0].name != "DOCKER_HOST" || eps[0].host != "tcp://daemon.example:2375" {
			t.Errorf("endpoint = %+v", eps[0])
		}
	})

	t.Run("auto probes docker then podman", func(t *testing.T) {
		t.Setenv("DOCKER_HOST", "")
		t.Setenv("XDG_RUNTIME_DIR", "")
		eps := candidateEndpoints("auto")
		if len(eps) == 0 || eps[0].host != "unix:///var/run/docker.sock" {
			t.Fatalf("first endpoint = %+v, want docker.sock", firstOr(eps))
		}
		if last := eps[len(eps)-1]; last.name != "podman (rootful)" {
			t.Errorf("last endpoint = %+v, want podman (rootful)", last)
		}
		for _, ep := range eps[1:] {
			if !strings.HasPrefix(ep.name, "podman") {
				t.Errorf("unexpected non-podman endpoint after docker: %+v", ep)
			}
		}
	})

	t.Run("docker mode probes only docker", func(t *testing.T) {
		t.Setenv("DOCKER_HOST", "")
		eps := candidateEndpoints("docker")
		if len(eps) != 1 || eps[0].name != "docker" {
			t.Fatalf("endpoints = %+v, want only docker", eps)
		}
	})

	t.Run("podman mode probes only podman", func(t *testing.T) {
		t.Setenv("DOCKER_HOST", "")
		eps := candidateEndpoints("podman")
		if len(eps) == 0 {
			t.Fatal("no podman endpoints")
		}
		for _, ep := range eps {
			if !strings.HasPrefix(ep.name, "podman") {
				t.Errorf("endpoint %q is not podman", ep.name)
			}
		}
	})

	t.Run("XDG_RUNTIME_DIR feeds rootless podman socket", func(t *testing.T) {
		t.Setenv("DOCKER_HOST", "")
		t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
		var found bool
		for _, ep := range candidateEndpoints("podman") {
			if ep.host == "unix:///run/user/1000/podman/podman.sock" {
				found = true
			}
		}
		if !found {
			t.Error("XDG_RUNTIME_DIR socket path not probed")
		}
	})
}

func TestResolveContainerRef(t *testing.T) {
	if got := resolveContainerRef("abc123", "xmdb-db"); got != "xmdb-db" {
		t.Errorf("name must win: got %q", got)
	}
	if got := resolveContainerRef("abc123", ""); got != "abc123" {
		t.Errorf("id fallback: got %q", got)
	}
	if got := resolveContainerRef("", ""); got != "" {
		t.Errorf("empty both: got %q", got)
	}
}

func firstOr(eps []endpoint) endpoint {
	if len(eps) == 0 {
		return endpoint{}
	}
	return eps[0]
}

// fakeDaemon spins up an HTTP server that speaks just enough of the Docker
// Engine API for the code under test, and returns a DockerManager wired to
// it through the real SDK client.
func newFakeDaemon(t *testing.T, handle func(path string, w http.ResponseWriter, r *http.Request) bool) *DockerManager {
	t.Helper()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		// Drop the API version prefix the SDK prepends (/v1.44/...).
		if len(segs) > 1 && strings.HasPrefix(segs[0], "v") && strings.Contains(segs[0], ".") {
			segs = segs[1:]
		}
		path := strings.Join(segs, "/")
		if path == "_ping" {
			w.Header().Set("API-Version", "1.44")
			w.Header().Set("OSType", "linux")
			w.WriteHeader(http.StatusOK)
			return
		}
		if !handle(path, w, r) {
			http.Error(w, fmt.Sprintf("fake daemon: no route %q", path), http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)

	cli, err := client.NewClientWithOpts(
		client.WithHost("tcp://"+strings.TrimPrefix(ts.URL, "http://")),
		client.WithHTTPClient(ts.Client()),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	return &DockerManager{client: cli}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func TestInspectStatusAndRefSelection(t *testing.T) {
	var seenRefs []string
	dm := newFakeDaemon(t, func(path string, w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(path, "containers/") && strings.HasSuffix(path, "/json") {
			ref := strings.TrimSuffix(strings.TrimPrefix(path, "containers/"), "/json")
			seenRefs = append(seenRefs, ref)
			running := ref == "xmdb-live"
			writeJSON(w, map[string]any{
				"Name": "/" + ref,
				"State": map[string]any{
					"Status":    map[bool]string{true: "running", false: "exited"}[running],
					"Running":   running,
					"StartedAt": "2026-01-01T00:00:00Z",
				},
			})
			return true
		}
		return false
	})
	ctx := context.Background()

	running, err := dm.IsContainerRunning(ctx, "id-1", "xmdb-live")
	if err != nil {
		t.Fatalf("IsContainerRunning: %v", err)
	}
	if !running {
		t.Error("xmdb-live should be running")
	}
	if len(seenRefs) != 1 || seenRefs[0] != "xmdb-live" {
		t.Errorf("name must be preferred over id: refs = %v", seenRefs)
	}

	status, err := dm.ContainerStatus(ctx, "id-1", "")
	if err != nil {
		t.Fatalf("ContainerStatus: %v", err)
	}
	if status != "exited" {
		t.Errorf("status = %q, want exited", status)
	}
	if len(seenRefs) != 2 || seenRefs[1] != "id-1" {
		t.Errorf("empty name must fall back to id: refs = %v", seenRefs)
	}
}

func TestVolumeExistsPaths(t *testing.T) {
	dm := newFakeDaemon(t, func(path string, w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(path, "volumes/") {
			return false
		}
		name := strings.TrimPrefix(path, "volumes/")
		if name == "existing-vol" {
			writeJSON(w, map[string]any{"Name": name})
			return true
		}
		http.Error(w, "no such volume", http.StatusNotFound)
		return true
	})
	ctx := context.Background()

	ok, err := dm.VolumeExists(ctx, "existing-vol")
	if err != nil || !ok {
		t.Errorf("existing volume: got (%v, %v)", ok, err)
	}
	ok, err = dm.VolumeExists(ctx, "ghost-vol")
	if err != nil || ok {
		t.Errorf("missing volume must be (false, nil): got (%v, %v)", ok, err)
	}
}

func TestListByPrefix(t *testing.T) {
	dm := newFakeDaemon(t, func(path string, w http.ResponseWriter, r *http.Request) bool {
		switch path {
		case "containers/json":
			writeJSON(w, []map[string]any{
				{"Id": "c1", "Names": []string{"/xmdb-postgres"}, "State": "running", "Status": "Up 1h"},
				{"Id": "c2", "Names": []string{"/other-app", "/xmdb-alias"}, "State": "exited", "Status": "Exited (0)"},
				{"Id": "c3", "Names": []string{"/unrelated"}, "State": "running", "Status": "Up 2h"},
			})
			return true
		case "volumes":
			writeJSON(w, map[string]any{"Volumes": []any{
				map[string]any{"Name": "xmdb-postgres-data"},
				map[string]any{"Name": "system-cache"},
				nil, // the daemon can emit null entries; Listing must skip them
			}})
			return true
		}
		return false
	})
	ctx := context.Background()

	containers, err := dm.ListContainersByPrefix(ctx, "xmdb-")
	if err != nil {
		t.Fatalf("ListContainersByPrefix: %v", err)
	}
	if len(containers) != 2 {
		t.Fatalf("got %d containers, want 2: %+v", len(containers), containers)
	}
	if containers[0].Name != "xmdb-postgres" || containers[0].ID != "c1" || containers[0].State != "running" {
		t.Errorf("container[0] = %+v", containers[0])
	}
	// The leading slash must be trimmed; the first matching name wins even
	// when a container has several.
	if containers[1].Name != "xmdb-alias" {
		t.Errorf("container[1].Name = %q, want the first matching alias", containers[1].Name)
	}

	volumes, err := dm.ListVolumesByPrefix(ctx, "xmdb-")
	if err != nil {
		t.Fatalf("ListVolumesByPrefix: %v", err)
	}
	if len(volumes) != 1 || volumes[0] != "xmdb-postgres-data" {
		t.Errorf("volumes = %v", volumes)
	}
}

// TestTailLogsDemux feeds a stdcopy-multiplexed stream (the daemon's binary
// log format) and checks both streams are decoded and merged.
func TestTailLogsDemux(t *testing.T) {
	dm := newFakeDaemon(t, func(path string, w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(path, "/logs") {
			var buf bytes.Buffer
			frame := func(stream stdcopy.StdType, msg string) {
				buf.WriteByte(byte(stream))
				buf.WriteByte(0)
				buf.WriteByte(0)
				buf.WriteByte(0)
				var lenBE [4]byte
				binary.BigEndian.PutUint32(lenBE[:], uint32(len(msg)))
				buf.Write(lenBE[:])
				buf.WriteString(msg)
			}
			frame(stdcopy.Stdout, "line one\n")
			frame(stdcopy.Stderr, "boom\n")
			frame(stdcopy.Stdout, "line two\n")
			_, _ = w.Write(buf.Bytes())
			return true
		}
		return false
	})

	out, err := dm.TailLogs(context.Background(), "id", "xmdb-db", 100)
	if err != nil {
		t.Fatalf("TailLogs: %v", err)
	}
	want := "line one\nline two\n\nboom"
	if out != want {
		t.Errorf("TailLogs = %q, want %q", out, want)
	}
}

func TestGetContainerStatsFormulas(t *testing.T) {
	// startedAt in the past so uptime is positive but bounded by the test run.
	startedAt := "2026-01-01T00:00:00Z"

	mkStats := func(total, preTotal, sys, preSys uint64, onlineCPUs uint32, percpu []uint64, mem map[string]any) map[string]any {
		return map[string]any{
			"cpu_stats": map[string]any{
				"cpu_usage":        map[string]any{"total_usage": total, "percpu_usage": percpu},
				"system_cpu_usage": sys,
				"online_cpus":      onlineCPUs,
			},
			"precpu_stats": map[string]any{
				"cpu_usage":        map[string]any{"total_usage": preTotal},
				"system_cpu_usage": preSys,
			},
			"memory_stats": mem,
		}
	}

	tests := []struct {
		name        string
		statsBody   func(w http.ResponseWriter)
		wantCPU     float64
		wantMemUsed uint64
		wantMemPct  float64
	}{
		{
			name: "cpu percent uses online cpus",
			statsBody: func(w http.ResponseWriter) {
				writeJSON(w, mkStats(2_000_000_000, 1_000_000_000, 10_000_000_000, 8_000_000_000, 2, nil,
					map[string]any{"usage": 800, "limit": 1600, "stats": map[string]any{"inactive_file": 200}}))
			},
			wantCPU:     100, // (1e9/2e9) * 2 * 100
			wantMemUsed: 600, // 800 - 200 inactive_file
			wantMemPct:  37.5,
		},
		{
			name: "cpu count falls back to percpu length",
			statsBody: func(w http.ResponseWriter) {
				writeJSON(w, mkStats(2_000_000_000, 1_000_000_000, 10_000_000_000, 6_000_000_000, 0, []uint64{1, 1, 1, 1},
					map[string]any{"usage": 500, "limit": 1000, "stats": map[string]any{"cache": 100}}))
			},
			wantCPU:     100, // (1e9/4e9) * 4 * 100
			wantMemUsed: 400, // 500 - 100 cache (inactive_file absent)
			wantMemPct:  40,
		},
		{
			name: "zero system delta keeps cpu at zero",
			statsBody: func(w http.ResponseWriter) {
				writeJSON(w, mkStats(5_000_000, 5_000_000, 7_000_000, 7_000_000, 1, nil,
					map[string]any{"usage": 10, "limit": 0}))
			},
			wantCPU:     0,
			wantMemUsed: 10,
			wantMemPct:  0, // limit 0 → no percent
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dm := newFakeDaemon(t, func(path string, w http.ResponseWriter, r *http.Request) bool {
				switch {
				case strings.HasPrefix(path, "containers/") && strings.HasSuffix(path, "/json"):
					writeJSON(w, map[string]any{
						"State": map[string]any{"Running": true, "StartedAt": startedAt},
					})
					return true
				case strings.HasSuffix(path, "/stats"):
					tt.statsBody(w)
					return true
				}
				return false
			})

			m, err := dm.GetContainerStats(context.Background(), "id", "xmdb-db")
			if err != nil {
				t.Fatalf("GetContainerStats: %v", err)
			}
			if m.StartedAt.IsZero() {
				t.Error("StartedAt not parsed")
			}
			if m.Uptime <= 0 {
				t.Errorf("uptime = %v, want positive for a running container", m.Uptime)
			}
			if diff := m.CPUPercent - tt.wantCPU; diff > 0.001 || diff < -0.001 {
				t.Errorf("CPUPercent = %.4f, want %.4f", m.CPUPercent, tt.wantCPU)
			}
			if m.MemUsage != tt.wantMemUsed {
				t.Errorf("MemUsage = %d, want %d", m.MemUsage, tt.wantMemUsed)
			}
			if diff := m.MemPercent - tt.wantMemPct; diff > 0.001 || diff < -0.001 {
				t.Errorf("MemPercent = %.4f, want %.4f", m.MemPercent, tt.wantMemPct)
			}
		})
	}

	t.Run("stats endpoint failure yields uptime-only metrics", func(t *testing.T) {
		dm := newFakeDaemon(t, func(path string, w http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(path, "/json") {
				writeJSON(w, map[string]any{
					"State": map[string]any{"Running": true, "StartedAt": startedAt},
				})
				return true
			}
			if strings.HasSuffix(path, "/stats") {
				http.Error(w, "stats unavailable", http.StatusInternalServerError)
				return true
			}
			return false
		})

		m, err := dm.GetContainerStats(context.Background(), "id", "xmdb-db")
		if err != nil {
			t.Fatalf("stats failure must degrade to partial metrics, got error: %v", err)
		}
		if m.CPUPercent != 0 || m.MemUsage != 0 {
			t.Errorf("partial metrics not zeroed: %+v", m)
		}
		if m.Uptime <= 0 {
			t.Error("uptime still expected from inspect")
		}
	})
}

// TestExecStreamsStdinAndStdout exercises the full exec path including the
// hijacked connection: the fake daemon plays the container side of a dump
// restore — it consumes stdin and replies over a stdcopy-framed stream.
func TestExecStreamsStdinAndStdout(t *testing.T) {
	stdinCh := make(chan []byte, 1)
	execCreated := false

	dm := newFakeDaemon(t, func(path string, w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.HasSuffix(path, "/exec"):
			execCreated = true
			writeJSON(w, map[string]any{"Id": "exec-1"})
			return true
		case strings.HasSuffix(path, "exec/exec-1/start"):
			// Hijack the raw connection, like a real daemon does for exec attach.
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "not hijackable", http.StatusInternalServerError)
				return true
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return true
			}
			go func() {
				defer conn.Close()
				// Switch protocols; the SDK's hijack expects a 101.
				_, _ = conn.Write([]byte("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\n\r\n"))

				// Consume stdin (the restore payload) until the client half-closes.
				payload, _ := io.ReadAll(conn)
				stdinCh <- payload

				// Reply on stdout, framed the way a non-TTY exec is demuxed.
				var buf bytes.Buffer
				frame := func(stream stdcopy.StdType, msg string) {
					buf.WriteByte(byte(stream))
					buf.WriteByte(0)
					buf.WriteByte(0)
					buf.WriteByte(0)
					var lenBE [4]byte
					binary.BigEndian.PutUint32(lenBE[:], uint32(len(msg)))
					buf.Write(lenBE[:])
					buf.WriteString(msg)
				}
				frame(stdcopy.Stdout, "restore ok\n")
				frame(stdcopy.Stderr, "warning: consider --single-transaction\n")
				_, _ = conn.Write(buf.Bytes())
			}()
			return true
		case strings.HasSuffix(path, "exec/exec-1/json"):
			writeJSON(w, map[string]any{"ExitCode": 0})
			return true
		}
		return false
	})

	var stdout bytes.Buffer
	res, err := dm.Exec(context.Background(), "id", "xmdb-db",
		[]string{"mysql", "-uroot"}, strings.NewReader("INSERT INTO t VALUES (1);"), &stdout)
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if !execCreated {
		t.Error("exec create endpoint never hit")
	}
	if res.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", res.ExitCode)
	}
	// The payload goroutine sends before writing its output frames, so it is
	// ready by the time Exec returns.
	gotStdin := <-stdinCh
	if !strings.Contains(string(gotStdin), "INSERT INTO t") {
		t.Errorf("stdin not forwarded to container: %q", gotStdin)
	}
	if stdout.String() != "restore ok\n" {
		t.Errorf("stdout = %q", stdout.String())
	}
	if res.Stderr != "warning: consider --single-transaction\n" {
		t.Errorf("stderr = %q", res.Stderr)
	}
}
