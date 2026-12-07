import http.server, ipaddress, ssl, threading, sys
from pathlib import Path
p=Path(sys.argv[2])
def f(k,v): return bytes([8*k+2,len(v)])+v
def n(k,v): return bytes([8*k,v])
def cat(v): return f(1,f(1,b"FIXTURE")+f(2,v))
if sys.argv[1]=="generate":
 for i in [1,2]:
  (p/f"ip{i}.dat").write_bytes(cat(f(1,ipaddress.ip_address(f"127.0.0.{i}").packed)+n(2,32)))
  (p/f"site{i}.dat").write_bytes(cat(n(1,2)+f(2,f"geo{i}.test".encode())))
 (p/"bad.dat").write_bytes(b"not a protobuf")
else:
 class Handler(http.server.BaseHTTPRequestHandler):
  def log_message(self,*a): pass
  def do_GET(self):
   if self.server.server_port==443:
    name=self.path.removeprefix("/")
    if name not in ("ip1.dat","site1.dat","ip2.dat","site2.dat","bad.dat"):
     self.send_error(404)
     return
    b=(p/name).read_bytes()
   else:
    b=b"HTTP_BODY_EXACT"
   self.send_response(200)
   self.send_header("Content-Length",str(len(b)))
   self.end_headers(); self.wfile.write(b)
 for a in ("127.0.0.1","127.0.0.2","127.0.0.3"):
  s=http.server.ThreadingHTTPServer((a,29997),Handler)
  threading.Thread(target=s.serve_forever,daemon=True).start()
 c=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);c.load_cert_chain(p/"cert.pem",p/"key.pem")
 for a in ("203.0.113.53","203.0.113.54"):
  s=http.server.ThreadingHTTPServer((a,443),Handler)
  s.socket=c.wrap_socket(s.socket,server_side=True)
  threading.Thread(target=s.serve_forever,daemon=True).start()
 threading.Event().wait()
