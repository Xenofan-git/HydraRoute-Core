//go:build linux

package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/tproxy"
)

// Runs only in a newly-created disposable network/mount namespace. All
// traffic is synthetic; the only destinations are two local veth endpoints.
func TestNativeTransparentDataPath(t *testing.T) {
	if os.Getenv("HR_TPROXY_REAL_ISOLATED") != "1" {
		t.Skip("requires disposable network namespace")
	}
	ifaces, e := net.Interfaces()
	if e != nil {
		t.Fatal(e)
	}
	for _, i := range ifaces {
		if i.Name != "lo" {
			t.Fatal("not an empty test namespace", i.Name)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	run := func(name string, args ...string) string {
		t.Helper()
		b, e := exec.CommandContext(ctx, name, args...).CombinedOutput()
		if e != nil {
			t.Fatalf("%s %v: %v: %s", name, args, e, b)
		}
		return string(b)
	}
	client := fmt.Sprintf("hrtp-c-%d", os.Getpid())
	server := fmt.Sprintf("hrtp-s-%d", os.Getpid())
	run("ip", "netns", "add", client)
	defer exec.Command("ip", "netns", "del", client).Run()
	run("ip", "netns", "add", server)
	defer exec.Command("ip", "netns", "del", server).Run()
	run("ip", "link", "set", "lo", "up")
	run("ip", "link", "add", "hrlan0", "type", "veth", "peer", "name", "hrclient")
	run("ip", "link", "set", "hrclient", "netns", client)
	run("ip", "addr", "add", "192.168.55.1/24", "dev", "hrlan0")
	run("ip", "link", "set", "hrlan0", "up")
	run("ip", "-n", client, "addr", "add", "192.168.55.2/24", "dev", "hrclient")
	run("ip", "-n", client, "link", "set", "hrclient", "up")
	run("ip", "-n", client, "link", "set", "lo", "up")
	run("ip", "-n", client, "route", "add", "default", "via", "192.168.55.1")
	run("ip", "link", "add", "hrwan0", "type", "veth", "peer", "name", "hrserver")
	run("ip", "link", "set", "hrserver", "netns", server)
	run("ip", "addr", "add", "198.18.0.1/24", "dev", "hrwan0")
	run("ip", "link", "set", "hrwan0", "up")
	run("ip", "-n", server, "addr", "add", "198.18.0.2/24", "dev", "hrserver")
	run("ip", "-n", server, "link", "set", "hrserver", "up")
	run("ip", "-n", server, "link", "set", "lo", "up")
	run("ip", "-n", server, "route", "add", "default", "via", "198.18.0.1")
	run("sysctl", "-w", "net.ipv4.ip_forward=1")
	// Model the existing external one-arm anti-bypass guard: local
	// prerouting delivery must work while ordinary forwarding is denied.
	run("nft", "add", "table", "inet", "fixture_onearm_guard")
	run("nft", "add", "chain", "inet", "fixture_onearm_guard", "forward_guard", "{ type filter hook forward priority -10; policy accept; }")
	run("nft", "add", "rule", "inet", "fixture_onearm_guard", "forward_guard", "iifname", "hrlan0", "ip", "saddr", "192.168.55.0/24", "ip", "daddr", "198.18.0.2", "drop")
	echo := `import socket,select
t=socket.socket();t.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1);t.bind(('198.18.0.2',18080));t.listen(8)
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);u.bind(('198.18.0.2',18081))
print('READY',flush=True)
while True:
 for s in select.select([t,u],[],[])[0]:
  if s is t:
   c,a=t.accept();c.settimeout(3)
   try:c.sendall(a[0].encode()+b'|'+c.recv(1024))
   finally:c.close()
  else:
   data,a=u.recvfrom(1024);u.sendto(a[0].encode()+b'|'+data,a)`
	echoCmd := exec.CommandContext(ctx, "ip", "netns", "exec", server, "python3", "-u", "-c", echo)
	p, e := echoCmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	echoCmd.Stderr = os.Stderr
	if e = echoCmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { _ = echoCmd.Process.Kill(); _ = echoCmd.Wait() }()
	line, e := bufio.NewReader(p).ReadString('\n')
	if e != nil || strings.TrimSpace(line) != "READY" {
		t.Fatal("echo server not ready", line, e)
	}
	dir, e := os.MkdirTemp("/tmp", "hr-native-xray-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	if e = os.Chmod(dir, 0755); e != nil {
		t.Fatal(e)
	}
	src, e := os.ReadFile(os.Getenv("XRAY_BINARY"))
	if e != nil {
		t.Fatal(e)
	}
	binary := filepath.Join(dir, "xray")
	if e = os.WriteFile(binary, src, 0755); e != nil {
		t.Fatal(e)
	}
	r := compiler.RoutingConfig{Enabled: true, Port: 1088, DefaultAction: "direct"}
	cfg, e := compiler.Compile(compiler.CompileRequest{TransparentProxy: true, Routing: &r, Profiles: []compiler.Profile{{ID: "fixture", Enabled: true, Port: 1086, Nodes: []compiler.Node{{Key: "fixture", Outbound: json.RawMessage(`{"protocol":"freedom"}`)}}}}})
	if e != nil {
		t.Fatal(e)
	}
	config := filepath.Join(dir, "config.json")
	if e = os.WriteFile(config, cfg, 0644); e != nil {
		t.Fatal(e)
	}
	// Run as unprivileged nobody, only CAP_NET_RAW inherited/ambient; not
	// CAP_NET_ADMIN. This matches the proposed native Xray service boundary.
	xray := exec.CommandContext(ctx, "setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", "--inh-caps=+net_raw", "--ambient-caps=+net_raw", "--bounding-set=-all,+net_raw", "--no-new-privs", binary, "run", "-config", config)
	xray.Stdout = os.Stdout
	xray.Stderr = os.Stderr
	if e = xray.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if xray.ProcessState == nil {
			_ = xray.Process.Kill()
			_ = xray.Wait()
		}
	}()
	ready := false
	for i := 0; i < 30; i++ {
		c, e := net.DialTimeout("tcp", "127.0.0.1:17993", 100*time.Millisecond)
		if e == nil {
			c.Close()
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("transparent listener not ready with CAP_NET_RAW")
	}
	k := tproxy.NewNativeKernel()
	snap, e := k.Install(ctx, tproxy.Config{Enabled: true, Interface: "hrlan0", Subnet: "192.168.55.0/24"})
	if e != nil {
		t.Fatal(e)
	}
	clientCode := `import socket,sys
expected=sys.argv[1]
s=socket.create_connection(('198.18.0.2',18080),3);s.sendall(b'tcp');assert s.recv(64)==expected.encode()+b'|tcp';s.close()
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);u.settimeout(3);u.sendto(b'udp',('198.18.0.2',18081));assert u.recvfrom(64)[0]==expected.encode()+b'|udp';u.close()
print('TCP and UDP',expected)`
	t.Log(run("ip", "netns", "exec", client, "python3", "-c", clientCode, "198.18.0.1"))
	if e = xray.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	_ = xray.Wait()
	// Xray is gone but the guard still prevents direct forwarding.
	fail := exec.CommandContext(ctx, "ip", "netns", "exec", client, "python3", "-c", "import socket; socket.create_connection(('198.18.0.2',18080),1)")
	if e = fail.Run(); e == nil {
		t.Fatal("TCP leaked when Xray stopped")
	}
	uFail := exec.CommandContext(ctx, "ip", "netns", "exec", client, "python3", "-c", "import socket; s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.settimeout(1);s.sendto(b'udp',('198.18.0.2',18081));s.recvfrom(64)")
	if e = uFail.Run(); e == nil {
		t.Fatal("UDP leaked when Xray stopped")
	}
	if e = k.Remove(ctx, snap); e != nil {
		t.Fatal("cleanup failed", e)
	}
	// The external guard is not ours: it must survive native disable.
	run("nft", "list", "table", "inet", "fixture_onearm_guard")
	if e := exec.CommandContext(ctx, "ip", "netns", "exec", client, "python3", "-c", "import socket; socket.create_connection(('198.18.0.2',18080),1)").Run(); e == nil {
		t.Fatal("external guard lost after native disable")
	}
	run("nft", "delete", "table", "inet", "fixture_onearm_guard")
	t.Log(run("ip", "netns", "exec", client, "python3", "-c", clientCode, "192.168.55.2"))
}
