#!/usr/bin/env python3
"""Exercise the actual bootstrap provisioning logic with isolated command fixtures."""
import os, pathlib, subprocess, tempfile
ROOT=pathlib.Path(__file__).resolve().parents[2]
body=(ROOT/'deploy/docker/bootstrap.sh').read_text()
body=body[body.index('die(){'):body.index('prepare_docker "$@"\ncase')]
# Isolate fresh-host filesystem and EUID checks from the machine running tests.
body=body.replace('/etc/ssl/certs/ca-certificates.crt','"$FIXTURE/ca"')
body=body.replace('/var/lib/docker','"$FIXTURE/docker-data"').replace('/var/lib/containerd','"$FIXTURE/containerd-data"').replace('/etc/docker','"$FIXTURE/docker-etc"').replace('/var/run/docker.sock','"$FIXTURE/docker.sock"')
body=body.replace('(( EUID != 0 ))','(( TEST_EUID != 0 ))')
body=body.replace('/etc/os-release','"$FIXTURE/os-release"')
fixture=r'''
set -euo pipefail
export HOME="$FIXTURE/home"
mkdir -p "$HOME"
printf ca >"$FIXTURE/ca"
printf 'ID=%s\nVERSION_ID=%s\n' "$DISTRO" "$VERSION" >"$FIXTURE/os-release"
TEST_EUID=0
getent(){ if [[ "${BAD_HOME:-no}" = yes ]]; then return 2; fi; printf 'qa:x:0:0:qa:%s/home:/bin/bash\n' "$FIXTURE"; }
if [[ "${UNSET_HOME:-no}" = yes ]]; then unset HOME; fi
if [[ "${BAD_HOME:-no}" = yes ]]; then unset HOME; fi
env(){ if [[ "$1" = LC_ALL=C ]]; then shift; "$@"; else builtin command env "$@"; fi; }
command(){
 if [[ "$*" = "-v docker" ]]; then [[ "$ENGINE" = yes || -e "$FIXTURE/engine" ]]
 elif [[ "$*" = "-v dockerd" ]]; then return 1
 else builtin command "$@"
 fi
}
dpkg(){ [[ "$1" = --print-architecture ]] && echo "$ARCH"; }
dpkg-query(){ if [[ "${*: -1}" = "${PACKAGE:-none}" ]]; then printf installed; else return 1; fi; }
cat(){ if [[ "$1" = /proc/1/comm ]]; then echo "${PID1:-systemd}"; else builtin command cat "$@"; fi; }
apt-get(){
 echo "APT $*" >>"$FIXTURE/actions"
 if [[ "$1" = -s ]]; then
   if [[ "${PLAN:-safe}" = upgrade ]]; then echo 'Inst docker.io [1] (2)'; elif [[ "${PLAN:-safe}" = remove ]]; then echo 'Remv existing'; elif [[ "${PLAN:-safe}" = downgrade ]]; then echo '0 upgraded, 1 newly installed, 1 downgraded'; else echo 'Inst docker-compose (2.26)'; fi
 elif [[ "$1" = -y ]]; then
   touch "$FIXTURE/compose"
   if [[ " $* " = *" docker.io "* ]]; then touch "$FIXTURE/engine"; fi
 fi
}
systemctl(){ echo "SYSTEMCTL $*" >>"$FIXTURE/actions"; }
docker(){
 case "$1" in
 info) [[ "${DAEMON:-ok}" = ok ]] && [[ "$ENGINE" = yes || -e "$FIXTURE/engine" ]];;
 context) echo "${CONTEXT:-default}";;
 compose) case "$2" in
 version) [[ "$COMPOSE" = yes || -e "$FIXTURE/compose" ]];;
 up) if [[ "${WAIT:-yes}" = yes ]]; then echo "--wait --wait-timeout"; else echo "old plugin"; fi;;
 *) return 99;;
 esac;;
 *) return 99;;
 esac
}
'''
def check(name,success,actions=None,error=None,**kw):
    with tempfile.TemporaryDirectory() as d:
        env=dict(os.environ,FIXTURE=d,DISTRO='debian',VERSION='13',ARCH='amd64',ENGINE='yes',COMPOSE='yes')
        for k in ('DOCKER_HOST','DOCKER_CONTEXT','DOCKER_CONFIG','PACKAGE','PLAN','PID1','WAIT','CONTEXT','DAEMON','UNSET_HOME','BAD_HOME','HRCORE_DOCKER_DIR'):
            env.pop(k,None)
        env.update(kw)
        script=fixture+'\n'+body+'\nprepare_docker\n'
        r=subprocess.run(['bash','-c',script],env=env,capture_output=True,text=True,timeout=10)
        actual=(pathlib.Path(d)/'actions').read_text() if (pathlib.Path(d)/'actions').exists() else ''
        assert (r.returncode==0)==success,(name,r.returncode,r.stdout,r.stderr)
        if actions is not None:assert actions in actual,(name,actual)
        else:assert not actual,(name,actual)
        if error:assert error in r.stderr,(name,r.stderr)
        if not success:assert 'APT -y' not in actual,(name,actual)
        print('PASS',name)
check('existing healthy Docker untouched',True)
check('working remote Docker untouched',True,DOCKER_HOST='ssh://test.invalid')
check('fresh Debian 13 AMD64',True,'install docker.io docker-cli docker-compose',ENGINE='no',COMPOSE='no')
check('fresh Debian 13 ARM64',True,'install docker.io docker-cli docker-compose',ENGINE='no',COMPOSE='no',ARCH='arm64')
for version in ('24.04','26.04'):
    for arch in ('amd64','arm64'):
        check('fresh Ubuntu '+version+' '+arch,True,'install docker.io docker-compose-v2',ENGINE='no',COMPOSE='no',DISTRO='ubuntu',VERSION=version,ARCH=arch)
check('missing distro Compose only',True,'install docker-compose',COMPOSE='no',PACKAGE='docker.io')
check('missing CE Compose only',True,'install docker-compose-plugin',COMPOSE='no',PACKAGE='docker-ce-cli')
check('daemon unavailable not restarted',False,error='unavailable',DAEMON='fail')
check('unknown client not replaced',False,error='Unrecognized Docker',COMPOSE='no')
check('remote missing plugin not modified',False,error='Custom Docker context',COMPOSE='no',DOCKER_HOST='ssh://test.invalid')
check('fresh custom endpoint refused',False,error='Custom Docker endpoint',ENGINE='no',COMPOSE='no',DOCKER_HOST='ssh://test.invalid')
check('existing runtime package refused',False,error='Existing runtime package',ENGINE='no',COMPOSE='no',PACKAGE='containerd')
check('no systemd refused',False,error='requires a Linux host with systemd',ENGINE='no',COMPOSE='no',PID1='bash')
check('unsupported system not changed',False,error='supports Debian 13',ENGINE='no',COMPOSE='no',VERSION='12')
check('unsupported CPU not changed',False,error='Unsupported package architecture',ENGINE='no',COMPOSE='no',ARCH='i386')
check('old plugin not replaced automatically',False,error='must support up --wait',WAIT='no')
check('fresh host dependency upgrade allowed',True,'APT -y',ENGINE='no',COMPOSE='no',PLAN='upgrade')
check('existing engine upgrade refused',False,'APT -s',error='upgrade installed packages',COMPOSE='no',PACKAGE='docker.io',PLAN='upgrade')
check('HOME unset resolved from account',True,UNSET_HOME='yes')
check('HOME cannot be resolved',False,error='Cannot resolve',BAD_HOME='yes')
check('APT removal refused',False,'APT -s',error='remove or downgrade packages',ENGINE='no',COMPOSE='no',PLAN='remove')
check('APT downgrade refused',False,'APT -s',error='remove or downgrade packages',ENGINE='no',COMPOSE='no',PLAN='downgrade')
