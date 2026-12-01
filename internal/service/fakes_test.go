package service

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/docker/docker/pkg/stdcopy"
	"github.com/iqbalmu/xmdb/internal/container"
	"github.com/iqbalmu/xmdb/internal/state"
)

// fakeExecResult is the scripted outcome of one container exec call.
type fakeExecResult struct {
	stdout   string
	stderr   string
	exitCode int
}

type fakeDaemonConfig struct {
	running        bool
	status         string
	logs           string
	exec           func(index int, cmd []string, stdin string) fakeExecResult
	failExecCreate func(cmd []string) bool
	stdinLen       func(cmd []string) int
}

type fakeExecRequest struct {
	Cmd         []string `json:"Cmd"`
	AttachStdin bool     `json:"AttachStdin"`
}

// newFakeDockerManager starts a server that speaks enough of the Docker Engine
// API for the service layer and returns a real DockerManager wired to it via
// DOCKER_HOST. Exec calls are served in order by cfg.exec.
func newFakeDockerManager(t *testing.T, cfg fakeDaemonConfig) *container.DockerManager {
	t.Helper()

	var mu sync.Mutex
	requests := map[string]fakeExecRequest{}
	results := map[string]fakeExecResult{}
	nextExec := 0

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := fakeDaemonPath(r.URL.Path)
		switch {
		case path == "_ping":
			w.Header().Set("API-Version", "1.44")
			w.Header().Set("OSType", "linux")
			w.WriteHeader(http.StatusOK)

		case strings.HasPrefix(path, "containers/") && strings.HasSuffix(path, "/json"):
			status := cfg.status
			if status == "" {
				status = "exited"
				if cfg.running {
					status = "running"
				}
			}
			ref := strings.TrimSuffix(strings.TrimPrefix(path, "containers/"), "/json")
			writeFakeJSON(w, map[string]any{
				"Name":  "/" + ref,
				"State": map[string]any{"Status": status, "Running": cfg.running},
			})

		case strings.HasSuffix(path, "/logs") && cfg.logs != "":
			_, _ = w.Write(fakeStreamFrames(cfg.logs, ""))

		case cfg.exec != nil && strings.HasSuffix(path, "/exec"):
			var req fakeExecRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if cfg.failExecCreate != nil && cfg.failExecCreate(req.Cmd) {
				http.Error(w, "fake daemon: refused exec", http.StatusForbidden)
				return
			}
			mu.Lock()
			id := fmt.Sprintf("exec-%d", nextExec)
			nextExec++
			requests[id] = req
			mu.Unlock()
			writeFakeJSON(w, map[string]any{"Id": id})

		case cfg.exec != nil && strings.HasPrefix(path, "exec/") && strings.HasSuffix(path, "/start"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "exec/"), "/start")
			mu.Lock()
			req := requests[id]
			mu.Unlock()
			index, _ := strconv.Atoi(strings.TrimPrefix(id, "exec-"))
			wantStdin := 0
			if cfg.stdinLen != nil {
				wantStdin = cfg.stdinLen(req.Cmd)
			}
			serveFakeExec(w, req, wantStdin, func(stdin string) fakeExecResult {
				res := cfg.exec(index, req.Cmd, stdin)
				mu.Lock()
				results[id] = res
				mu.Unlock()
				return res
			})

		case strings.HasPrefix(path, "exec/") && strings.HasSuffix(path, "/json"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "exec/"), "/json")
			mu.Lock()
			res := results[id]
			mu.Unlock()
			writeFakeJSON(w, map[string]any{"ExitCode": res.exitCode})

		default:
			http.Error(w, fmt.Sprintf("fake daemon: no route %q", path), http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)

	t.Setenv("DOCKER_HOST", "tcp://"+strings.TrimPrefix(ts.URL, "http://"))
	t.Setenv("DOCKER_API_VERSION", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")

	mgr, err := container.NewDockerManager("docker")
	if err != nil {
		t.Fatalf("NewDockerManager against fake daemon: %v", err)
	}
	return mgr
}

// serveFakeExec hijacks the connection like a real daemon does for exec attach,
// consumes stdin when the client attached it, then replies with stdcopy frames.
func serveFakeExec(w http.ResponseWriter, req fakeExecRequest, wantStdin int, run func(string) fakeExecResult) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "fake daemon: connection not hijackable", http.StatusInternalServerError)
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	go func() {
		defer conn.Close()
		if _, err := conn.Write([]byte("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\n\r\n")); err != nil {
			return
		}
		// Drain the start request (and any streamed stdin). Closing a socket
		// with unread bytes makes the client see RST instead of our output.
		input := readFakeExecStdin(rw, conn, wantStdin)
		stdin := stripExecStartLine(input)
		res := run(stdin)
		_, _ = conn.Write(fakeStreamFrames(res.stdout, res.stderr))
	}()
}

// readFakeExecStdin collects the streamed stdin. When the caller declares the
// payload length (wantStdin > 0) the read keeps going — across the 10s safety
// deadline per read — until the payload remaining after the start-options JSON
// line is complete: payload bytes may legitimately arrive long after attach,
// e.g. when a pipe is being filled by a concurrent dump exec. Without a
// declared length (no stdin attached) a short idle timeout marks the end of
// whatever buffered bytes exist, because the SDK's half-close is a no-op when
// nothing was attached.
func readFakeExecStdin(rw *bufio.ReadWriter, conn net.Conn, wantStdin int) string {
	if wantStdin <= 0 {
		return readFakeExecInput(rw.Reader, conn)
	}
	var buf bytes.Buffer
	chunk := make([]byte, 32*1024)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, err := rw.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
		}
		if err != nil {
			break
		}
		if len(stripExecStartLine(buf.String())) >= wantStdin {
			break
		}
	}
	return stripExecStartLine(buf.String())
}

// readFakeExecInput collects bytes arriving after hijack. The SDK's half-close
// is a no-op when nothing was buffered at hijack time, so a short idle timeout
// marks the end of the payload instead of waiting for EOF forever.
func readFakeExecInput(r io.Reader, conn net.Conn) string {
	var buf bytes.Buffer
	chunk := make([]byte, 32*1024)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		n, err := r.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
		}
		if err == nil {
			continue
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			break
		}
		break
	}
	_ = conn.SetReadDeadline(time.Time{})
	return buf.String()
}

// stripExecStartLine drops the JSON start-options line the SDK sends before
// the streamed stdin payload.
func stripExecStartLine(input string) string {
	lineEnd := strings.IndexByte(input, '\n')
	if lineEnd < 0 || !strings.HasPrefix(input, "{") || !strings.Contains(input[:lineEnd], "Detach") {
		return input
	}
	return input[lineEnd+1:]
}

// fakeStreamFrames encodes stdout and stderr the way a non-TTY exec attach does.
func fakeStreamFrames(stdout, stderr string) []byte {
	var buf bytes.Buffer
	frame := func(stream stdcopy.StdType, msg string) {
		buf.WriteByte(byte(stream))
		buf.WriteByte(0)
		buf.WriteByte(0)
		buf.WriteByte(0)
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(msg)))
		buf.Write(size[:])
		buf.WriteString(msg)
	}
	frame(stdcopy.Stdout, stdout)
	if stderr != "" {
		frame(stdcopy.Stderr, stderr)
	}
	return buf.Bytes()
}

func fakeDaemonPath(rawPath string) string {
	segs := strings.Split(strings.Trim(rawPath, "/"), "/")
	// The SDK prepends an API version such as /v1.44/.
	if len(segs) > 1 && strings.HasPrefix(segs[0], "v") && strings.Contains(segs[0], ".") {
		segs = segs[1:]
	}
	return strings.Join(segs, "/")
}

func writeFakeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// newHomeStateManager isolates both the state and snapshot stores in a temp HOME.
func newHomeStateManager(t *testing.T) *state.Manager {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	mgr, err := state.NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return mgr
}

func saveTestDatabase(t *testing.T, mgr *state.Manager, name, provider string) *state.Database {
	t.Helper()
	db := &state.Database{
		Name:          name,
		Provider:      provider,
		Version:       "16",
		ContainerName: "xmdb_" + name,
		ContainerID:   "container-" + name,
		Port:          15430,
		DatabaseName:  name,
		RootPassword:  "rootpw",
	}
	if err := mgr.Save(db); err != nil {
		t.Fatalf("Save(%s): %v", name, err)
	}
	return db
}
