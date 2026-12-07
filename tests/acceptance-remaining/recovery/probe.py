#!/usr/bin/env python3
"""Measure genuine data plane and internal monitors without triggering checks."""
import hashlib, json, ssl, subprocess, sys, time, urllib.request, urllib.error, http.cookiejar
from pathlib import Path
base,cid,port,vol,ns,iface=sys.argv[1:]
base,vol=Path(base),Path(vol)
url=f"https://127.0.0.1:{port}"
client=urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=str(base/"cert.pem"))),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
def api(path,method="GET",body=None):
    value=None if body is None else json.dumps(body).encode()
    try:
        return json.load(client.open(urllib.request.Request(url+path,data=value,method=method,headers={"Origin":url,"Content-Type":"application/json"}),timeout=4))
    except urllib.error.HTTPError as error:
        raise RuntimeError(f"{method} {path}: HTTP {error.code}, {error.read(640).decode(errors='replace')}") from error
def goods():
    result=subprocess.run(["curl","--noproxy","","--proxy","socks5h://127.0.0.1:16089","--max-time","1.2","-fsS","http://10.77.66.2:29981/payload"],capture_output=True,env={"PATH":"/usr/bin:/bin"})
    out=result.stdout.decode(errors="replace").strip()
    return out if result.returncode==0 and out in ("peer-a-marker","peer-b-marker") else ""
def pid():
    r=api("/v1/runtime")
    return r.get("pid",0) if r.get("running") else 0
def events():
    return api("/v1/events?limit=100")["events"]
def state():
    w=api("/v1/health/smart")
    return {k:w.get(k) for k in ("wan_state","wan_positive","wan_lost_at","wan_recovered_at","recovery_progress","last_tracked_full","mode","healthy","known","total","counts_valid","round")}
def wait(pred,secs):
    start=time.monotonic()
    value=None
    while time.monotonic()-start<secs:
        value=pred()
        if value: return (round(time.monotonic()-start,2),value)
        time.sleep(.5)
    return (None,value)
def emit(case, **data):
    print(json.dumps({"case":case,**data},sort_keys=True),flush=True)
def switch(up):
    subprocess.run(["ip","-n",ns,"link","set",iface,"up" if up else "down"],check=True)
def snapshot():
    return {str(p.relative_to(vol)):hashlib.sha256(p.read_bytes()).hexdigest() for p in (vol/"config/xray.json",vol/"state/auth/credentials.json",vol/"state/health/settings.json") if p.is_file()}
api("/auth/login","POST",{"username":"hydraroutecore","password":sys.stdin.readline().rstrip("\n")})
settings={"enabled":True,"wan_enabled":True,"adaptive_enabled":True,"interval_seconds":5,"timeout_seconds":2,"fail_threshold":2,"recover_threshold":2,"normal_seconds":30,"degraded_seconds":10,"proxies_seconds":5,"offline_seconds":5,"control_ids":"labdns","control_catalog":[{"id":"labdns","name":"Isolated DNS fixture","protocol":"Do53","host":"1.1.1.1"}]}
api("/v1/health/settings","PUT",settings)
elapsed,baseline=wait(lambda: (lambda h,t: (h,t) if h["wan_state"]=="healthy" and t else None)(state(),goods()),45)
p0=pid()
initial=snapshot()
emit("baseline",elapsed_s=elapsed,observed=baseline,pid=p0,config_keys=sorted(initial))
if elapsed is None or not p0: raise SystemExit("fixture not ready")
for sec in (10,30,60):
    switch(False)
    started=time.monotonic(); lost=monitor=None; before=state()
    try:
        while time.monotonic()-started<sec:
            if lost is None and not goods(): lost=round(time.monotonic()-started,2)
            observed=state()
            if monitor is None and observed["wan_state"]=="degraded": monitor=round(time.monotonic()-started,2)
            time.sleep(.35)
    finally:
        switch(True)
    resumed=time.monotonic()
    down_elapsed=round(resumed-started,2)
    awake=wan=obs=None
    while time.monotonic()-resumed<45:
        if awake is None and goods(): awake=round(time.monotonic()-resumed,2)
        h=state()
        if wan is None and h["wan_state"]=="healthy": wan=round(time.monotonic()-resumed,2)
        if obs is None and h["last_tracked_full"] and h["last_tracked_full"]!=before["last_tracked_full"]: obs=round(time.monotonic()-resumed,2)
        if awake is not None and wan is not None and (monitor is None or obs is not None):break
        time.sleep(.45)
    emit(f"external_link_{sec}s",actual_link_down_s=down_elapsed,data_failure_s=lost,monitor_failure_s=monitor,data_recovery_s=awake,monitor_recovery_s=wan,tracked_full_round_s=obs,same_pid=pid()==p0,health=state(),event_types=[x["type"] for x in events()])
    if awake is None: raise SystemExit("failed to restore traffic before next case")
# One/all peers: leave WAN fixture reachable and distinguish payload markers.
for case,nodes in (("one_peer",["peer-a"]),("all_peers",["peer-a","peer-b"])):
    prior_marker=goods()
    for n in nodes: (base/(n+".down")).touch()
    began=time.monotonic()
    traffic_t=obs_t=None
    try:
        while time.monotonic()-began<48:
            h=state(); t=goods()
            correct=t=="peer-b-marker" if case=="one_peer" else not t
            if traffic_t is None and correct: traffic_t=round(time.monotonic()-began,2)
            if obs_t is None and h["counts_valid"] and h["total"]==2 and h["healthy"]==(1 if case=="one_peer" else 0): obs_t=round(time.monotonic()-began,2)
            if traffic_t is not None and obs_t is not None:break
            time.sleep(.5)
        down=state()
    finally:
        for n in nodes: (base/(n+".down")).unlink(missing_ok=True)
    data_back,_=wait(goods,45)
    obs_back,_=wait(lambda:(lambda h:h if h["counts_valid"] and h["healthy"]==2 else None)(state()),45)
    emit(case,prior_marker=prior_marker,conditional_traffic_s=traffic_t,observatory_s=obs_t,data_recovery_s=data_back,observatory_recovery_from_after_traffic_s=obs_back,down_health=down,same_pid=pid()==p0)
    if data_back is None:raise SystemExit("cannot resume peer traffic")
start=time.monotonic()
frozen=pid()
assert frozen>1
def signal(sig):
    subprocess.run(["docker","exec",cid,"sh","-ec",'test "$(cat "/proc/$1/comm")" = xray; kill -"$2" "$1"',"sh",str(frozen),sig],check=True,capture_output=True)
signal("STOP")
try:
    lost,_=wait(lambda: not goods(),5)
    new_t,new=wait(lambda:(lambda p:p if p and p!=frozen else None)(pid()),70)
finally:
    if pid()==frozen:signal("CONT")
back,marker=wait(goods,40)
types=[x["type"] for x in events()]
emit("frozen",data_failure_s=lost,new_pid_after_first_data_failure_s=new_t,data_recovery_from_after_restart_s=back,elapsed_s=round(time.monotonic()-start,2),watchdog_event_count=types.count("xray_unresponsive_restarted"),data_marker=marker)
if new:
    steady=True
    for _ in range(24):
        time.sleep(2)
        steady &= (pid()==new)
    emit("steady_window",seconds=48,pid_stable=steady,watchdog_event_count=[x["type"] for x in events()].count("xray_unresponsive_restarted"),configuration_same=initial==snapshot(),restart_count=subprocess.check_output(["docker","inspect","-f","{{.RestartCount}}",cid],text=True).strip())
