#!/usr/bin/env python3
"""Private non-forwarding peers. Serve only synthetic marker and health DNS."""
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
import io, socket, socketserver, struct, tempfile, threading, time
from pathlib import Path
import sys
state=Path(sys.argv[1])
class Peer(socketserver.StreamRequestHandler):
    def handle(self):
        self.request.settimeout(4)
        label=self.server.label
        if (state/(label+".down")).exists(): return
        try:
            line=self.rfile.readline(512).decode("ascii").strip()
            if not line: return
            method,target,_=line.split()
            self.drain()
            if method=="CONNECT":
                if target != "10.77.66.2:29981": return
                self.wfile.write(b"HTTP/1.1 200 Connection established\r\n\r\n")
                line=self.rfile.readline(512).decode("ascii").strip()
                method,target,_=line.split()
                self.drain()
            if method!="GET" or target not in (
                "/probe","/payload","http://10.77.66.2:29981/probe","http://10.77.66.2:29981/payload"):
                return
            if label=="peer-b" and target.endswith("/probe"): time.sleep(.15)
            marker=(label+"-marker").encode()
            self.wfile.write(b"HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: "+str(len(marker)).encode()+b"\r\n\r\n"+marker)
        except (OSError,ValueError,UnicodeDecodeError): return
    def drain(self):
        for _ in range(32):
            line=self.rfile.readline(4096)
            if line==b"\r\n": return
            if not line or len(line)>=4096: break
        raise ValueError("invalid headers")
class DNS(socketserver.BaseRequestHandler):
    def handle(self):
        q,s=self.request
        if len(q)<17: return
        i=12
        while i<len(q) and 0<q[i]<64: i+=q[i]+1
        if i+5>len(q) or q[i:i+5]!=b"\x00\x00\x01\x00\x01": return
        response = q[:2]+struct.pack("!5H",0x8180,1,1,0,0)+q[12:i+5]+bytes.fromhex("c00c0001000100000001000401010101")
        s.sendto(response,self.client_address)
class TCP(socketserver.ThreadingTCPServer):
    allow_reuse_address=True
    daemon_threads=True
for port,label in ((29981,"peer-a"),(29982,"peer-b")):
    srv=TCP(("10.77.66.2",port),Peer);srv.label=label
    threading.Thread(target=srv.serve_forever,daemon=True).start()
socketserver.UDPServer(("1.1.1.1",53),DNS).serve_forever()
