//go:build linux

package tproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// AgentHandler is implemented only by the privileged controller. Socket
// transport does not provide arbitrary command execution or file access.
type AgentHandler func(context.Context, AgentRequest) AgentResponse

func peerUID(c *net.UnixConn) (uint32, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var inner error
	if err := raw.Control(func(fd uintptr) {
		cred, inner = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if inner != nil || cred == nil {
		return 0, fmt.Errorf("cannot verify agent peer")
	}
	return cred.Uid, nil
}

// ServeAgent serializes all operations on the authenticated Unix socket.
// One bounded newline-terminated request per connection, no multiplexing.
// Slow clients cannot hold the privileged controller indefinitely.
func ServeAgent(ctx context.Context, listener *net.UnixListener, allowedUID uint32, handler AgentHandler) error {
	if listener == nil || handler == nil {
		return fmt.Errorf("agent not configured")
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = listener.Close()
		case <-done:
		}
	}()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		serveAgentConnection(ctx, conn, allowedUID, handler)
	}
}
func serveAgentConnection(parent context.Context, c *net.UnixConn, allowedUID uint32, handler AgentHandler) {
	defer c.Close()
	uid, err := peerUID(c)
	if err != nil || uid != allowedUID {
		return
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReaderSize(c, MaxAgentRequest+2)
	data, err := r.ReadSlice('\n')
	if err != nil || len(data) > MaxAgentRequest+1 {
		return
	}
	req, err := DecodeAgentRequest(data[:len(data)-1])
	if err != nil {
		_ = c.SetWriteDeadline(time.Now().Add(time.Second))
		_ = json.NewEncoder(c).Encode(AgentResponse{Error: "invalid agent request"})
		return
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	result := handler(ctx, req)
	_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = json.NewEncoder(c).Encode(result)
}

// SystemdAgentListener accepts just the one systemd-owned Unix listening FD;
// the service cannot be coerced into binding a caller-selected path, TCP port,
// or world-readable socket. Directory permissions and Group are in the unit.
func SystemdAgentListener() (*net.UnixListener, error) {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		return nil, fmt.Errorf("one systemd socket required")
	}
	f := os.NewFile(3, "systemd-tproxy-socket")
	if f == nil {
		return nil, fmt.Errorf("missing socket")
	}
	defer f.Close()
	l, e := net.FileListener(f)
	if e != nil {
		return nil, e
	}
	unix, ok := l.(*net.UnixListener)
	if !ok {
		_ = l.Close()
		return nil, fmt.Errorf("Unix socket required")
	}
	// Systemd owns the path, not the service. Never unlink it on shutdown.
	unix.SetUnlinkOnClose(false)
	return unix, nil
}

// CallAgent is the unprivileged client. Only the fixed packaged socket is used.
const AgentSocket = "/run/hydraroute-tproxy/control.sock"

func CallAgent(ctx context.Context, req AgentRequest) (AgentResponse, error) {
	var result AgentResponse
	data, e := json.Marshal(req)
	if e != nil {
		return result, e
	}
	if _, e := DecodeAgentRequest(data); e != nil {
		return result, e
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	c, e := d.DialContext(ctx, "unix", AgentSocket)
	if e != nil {
		return result, fmt.Errorf("native TProxy helper unavailable")
	}
	defer c.Close()
	deadline := time.Now().Add(30 * time.Second)
	if t, ok := ctx.Deadline(); ok && t.Before(deadline) {
		deadline = t
	}
	_ = c.SetDeadline(deadline)
	if _, e := io.WriteString(c, string(data)+"\n"); e != nil {
		return result, e
	}
	decoder := json.NewDecoder(io.LimitReader(c, MaxAgentRequest+1))
	decoder.DisallowUnknownFields()
	if e := decoder.Decode(&result); e != nil {
		return result, fmt.Errorf("invalid agent response")
	}
	if !result.OK {
		return result, fmt.Errorf("TProxy helper: %s", strings.TrimSpace(result.Error))
	}
	return result, nil
}
