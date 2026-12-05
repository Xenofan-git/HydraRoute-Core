import os
from pathlib import Path
import subprocess
import tempfile
import unittest

DEPLOY = Path(__file__).resolve().parents[2] / "deploy"
SOURCE = DEPLOY / "uninstall.sh"
CORE = "hydraroute-core.service"
UPDATER = "hydraroute-update.service"
LIB = "/usr/local/libexec/hydraroute"
STATE = "/var/lib/hydraroute"
UNITS = "/etc/systemd/system"
MANAGED = f"{UNITS}/{CORE}.d/80-lan-panel.conf"
LXC_SERVICE = "/run/systemd/system/service.d/zzz-lxc-service.conf"
MOCK_DISTROBUILDER = """[Service]
ProcSubset=all
ProtectProc=default
ProtectControlGroups=no
ProtectKernelTunables=no
NoNewPrivileges=no
LoadCredential=
PrivateNetwork=no
ImportCredential=
"""


MOCK_SYSTEMCTL = r"""#!/bin/bash
set -eu
if [[ "$1" != show ]]; then
    printf '%s\n' "$*" >>"$ROOT/systemctl-calls"
    case "$1" in is-active) exit 3;; disable|daemon-reload) exit 0;; *) exit 99;; esac
fi
if [[ "$2" = -p && "$3" = Version ]]; then echo 257; exit; fi
unit=$2
case "$unit" in
    hydraroute-core.service) bin=hrapi ;;
    hydraroute-update.service) bin=hrapi-update-agent ;;
    *) exit 98 ;;
esac
p="$ROOT/etc/systemd/system/$unit"
case "$4" in
    LoadState) if [[ -f "$p" ]]; then echo loaded; else echo not-found; fi ;;
    FragmentPath) echo "$p" ;;
    ExecStart) echo "{ path=$ROOT/usr/local/libexec/hydraroute/$bin ; }" ;;
    DropInPaths) if [[ "$unit" = hydraroute-core.service ]]; then printf '%s\n' "${DROPINS-}"; else printf '%s\n' "${UPDATER_DROPINS-}"; fi ;;
    ExecStop|ExecStopPost|PropagatesStopTo|ConsistsOf|BoundBy|RequiredBy|RequisiteOf)
        if [[ "$unit" = hydraroute-core.service && "$4" = "${CUSTOM_PROP-}" ]]; then printf '%s\n' "${CUSTOM_VALUE-}"; fi ;;
    *) exit 97 ;;
esac
"""

MOCK_FINDMNT = r"""#!/bin/bash
set -eu
[[ "$*" = '--kernel --raw --noheadings --output TARGET' ]]
[[ "${FINDMNT_FAIL-}" != yes ]] || exit 1
printf '/\n%s\n' "${MOUNT_TARGET-}"
"""


class Preflight(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="hrcore-uninstall-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.env = os.environ | {"ROOT": str(self.root), "PATH": f"{self.root}/bin:{os.environ['PATH']}"}
        for path in (f"{LIB}/hrapi", f"{LIB}/hrapi-update-agent",
                     f"{STATE}/state/fixture", f"{UNITS}/{CORE}", f"{UNITS}/{UPDATER}",
                     "/opt/independent/config", "/proc/1/comm"):
            self.write(path, "systemd\n" if path == "/proc/1/comm" else "unchanged")
        self.write("/bin/systemctl", MOCK_SYSTEMCTL).chmod(0o755)
        self.write("/bin/findmnt", MOCK_FINDMNT).chmod(0o755)
        self.write("/bin/systemd-detect-virt", '#!/bin/sh\nprintf "%s\\n" "${CONTAINER:-none}"\n').chmod(0o755)
        self.path("/run/lock").mkdir(parents=True)
        # Isolate all real filesystem operations. Only the UID and owner flags
        # are adjusted so the fixture can also run without sudo.
        script = SOURCE.read_text()
        for prefix in ("/usr/local/libexec", "/var/lib", "/etc/systemd/system",
                       "/etc/sysusers.d", "/run/lock", "/run/systemd", "/var/backups", "/proc/1/comm"):
            script = script.replace(prefix, str(self.root) + prefix)
        script = script.replace("[[ $EUID = 0 ]]", "[[ $EUID = $EUID ]]").replace(" -o root -g root ", " ")
        self.script = self.write("/uninstall.sh", script)

    def path(self, suffix):
        return self.root / suffix.lstrip("/")

    def write(self, suffix, text):
        p = self.path(suffix)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(text)
        return p

    def managed(self, inactive=False, extra=""):
        candidate = (DEPLOY / "install.sh").read_text()
        marker = 'cat > "/etc/systemd/system/$unit.d/80-lan-panel.conf" <<EOF\n'
        template = candidate.split(marker, 1)[1].split("\nEOF", 1)[0] + "\n"
        for field, value in {"$lib": self.path(LIB), "$state": self.path(STATE),
                             "$lan_ip": "192.168.3.8",
                             "$tls_dir": self.path(f"{STATE}/panel-tls")}.items():
            template = template.replace(field, str(value))
        return self.write(MANAGED + (".disabled" if inactive else ""), template + extra)

    def command(self, *args, **config):
        return subprocess.run(["bash", self.script, *args], env=self.env | config,
                              text=True, capture_output=True, timeout=10)

    def unchanged(self):
        self.assertFalse(self.path("/systemctl-calls").exists())
        self.assertFalse(self.path("/var/backups/hydraroute").exists())
        self.assertEqual(self.path(f"{STATE}/state/fixture").read_text(), "unchanged")
        self.assertEqual(self.path("/opt/independent/config").read_text(), "unchanged")

    def rejects(self, msg, **config):
        # --yes demonstrates the safety guard also runs for non-interactive removal.
        result = self.command("--yes", **config)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(msg, result.stderr)
        self.unchanged()

    def test_loopback_check(self):
        result = self.command("--check")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("standard uninstall plan", result.stdout)
        self.unchanged()

    def test_standard_managed_lan_check_and_removal(self):
        dropin = str(self.managed())
        result = self.command("--check", DROPINS=dropin)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.unchanged()
        result = self.command("--yes", DROPINS=dropin)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("HydraRoute Core removed", result.stdout)
        self.assertFalse(self.path(STATE).exists())
        backups = list(self.path("/var/backups/hydraroute").glob("uninstall.*"))
        self.assertEqual(len(backups), 1)
        self.assertEqual(backups[0].stat().st_mode & 0o777, 0o700)
        self.assertTrue((backups[0] / str(self.path(MANAGED)).lstrip("/")).exists())
        self.assertEqual(self.path("/opt/independent/config").read_text(), "unchanged")
        self.assertEqual(self.path("/systemctl-calls").read_text().splitlines(),
                         ["disable --now " + UPDATER, "is-active --quiet " + UPDATER,
                          "disable --now " + CORE, "is-active --quiet " + CORE, "daemon-reload",
                          "is-active --quiet " + CORE, "is-active --quiet " + UPDATER])

    def test_disabled_managed_check(self):
        self.managed(inactive=True)
        result = self.command("--check")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.unchanged()

    def test_effective_runtime_dropin(self):
        self.rejects("Custom effective drop-in", DROPINS="/run/systemd/system/hydraroute-core.service.d/90-fixture.conf")

    def test_lxc_distrobuilder_with_managed_lan(self):
        lxc = str(self.write(LXC_SERVICE, MOCK_DISTROBUILDER))
        lan = str(self.managed())
        result = self.command("--check", CONTAINER="lxc", DROPINS=f"{lan} {lxc}", UPDATER_DROPINS=lxc)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.unchanged()

    def test_lxc_distrobuilder_not_moved_on_removal(self):
        lxc = self.write(LXC_SERVICE, "# This file was created by distrobuilder\n" + MOCK_DISTROBUILDER)
        result = self.command("--yes", CONTAINER="lxc", DROPINS=str(lxc), UPDATER_DROPINS=str(lxc))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("HydraRoute Core removed", result.stdout)
        self.assertEqual(lxc.read_text(), "# This file was created by distrobuilder\n" + MOCK_DISTROBUILDER)

    def test_lxc_distrobuilder_rejected_outside_lxc(self):
        lxc = str(self.write(LXC_SERVICE, MOCK_DISTROBUILDER))
        self.rejects("LXC service drop-in outside LXC", DROPINS=lxc)

    def test_lxc_distrobuilder_modified(self):
        lxc = str(self.write(LXC_SERVICE, MOCK_DISTROBUILDER + "TimeoutStopSec=42s\n"))
        self.rejects("Unexpected LXC service drop-in directives", CONTAINER="lxc", DROPINS=lxc)

    def test_lxc_distrobuilder_with_arbitrary_extra_dropin(self):
        lxc = str(self.write(LXC_SERVICE, MOCK_DISTROBUILDER))
        self.rejects("Custom effective drop-in", CONTAINER="lxc", DROPINS=f"{lxc} /run/example.conf")

    def test_modified_managed_lan(self):
        dropin = self.managed(extra="TimeoutStopSec=42s\n")
        self.rejects("Modified LAN drop-in", DROPINS=str(dropin))

    def test_modified_managed_lan_trailing_bytes(self):
        dropin = self.managed(extra="\n")
        self.rejects("Modified LAN drop-in", DROPINS=str(dropin))

    def test_backup_ancestor_symlink(self):
        alternate = self.path("/opt/independent")
        self.path("/var/backups").symlink_to(alternate, target_is_directory=True)
        self.rejects("Unexpected symbolic link in backup destination")
        self.assertFalse((alternate / "hydraroute").exists())

    def test_backup_final_symlink(self):
        self.path("/var/backups").mkdir()
        self.path("/var/backups/hydraroute").symlink_to(self.path("/opt/independent"), target_is_directory=True)
        result = self.command("--check")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Unexpected symbolic link in backup destination", result.stderr)
        self.assertFalse(self.path("/systemctl-calls").exists())
        self.assertEqual(self.path("/opt/independent/config").read_text(), "unchanged")

    def test_nested_mount_with_raw_escape(self):
        self.rejects("Refusing to move mounted path", MOUNT_TARGET=str(self.path(f"{STATE}/external")) + r"\x20disk")

    def test_exact_mount(self):
        self.rejects("Refusing to move mounted path", MOUNT_TARGET=str(self.path(STATE)))

    def test_not_a_prefix_collision(self):
        result = self.command("--check", MOUNT_TARGET=str(self.path(STATE + "-independent")))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.unchanged()

    def test_fail_closed_if_mount_list_is_unavailable(self):
        self.rejects("Cannot inspect mounted paths", FINDMNT_FAIL="yes")

    def test_custom_stop_properties(self):
        # No hooks or dependencies are executed: these are synthetic property values.
        for key in ("ExecStop", "ExecStopPost", "PropagatesStopTo", "ConsistsOf", "BoundBy",
                    "RequiredBy", "RequisiteOf"):
            with self.subTest(key=key):
                self.rejects("Nonstandard " + key, CUSTOM_PROP=key, CUSTOM_VALUE="fixture")

    def test_inherited_lock_required(self):
        result = self.command("--yes", "--inherit-install-lock")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Invalid inherited installer lock", result.stderr)
        self.unchanged()

    def test_inherited_lock_success(self):
        result = subprocess.run(
            ["bash", "-c", 'exec 9>"$1"; flock -n 9; bash "$2" --yes --inherit-install-lock',
             "fixture", str(self.path("/run/lock/hydraroute-install.lock")), str(self.script)],
            env=self.env, text=True, capture_output=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("HydraRoute Core removed", result.stdout)

    def test_inherited_wrong_lock(self):
        result = subprocess.run(
            ["bash", "-c", 'exec 9>"$1"; flock -n 9; bash "$2" --yes --inherit-install-lock',
             "fixture", str(self.path("/run/lock/other.lock")), str(self.script)],
            env=self.env, text=True, capture_output=True, timeout=10)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Invalid inherited installer lock", result.stderr)
        self.unchanged()

    def test_bad_path_parent(self):
        p = self.path("/var/lib")
        p.rename(self.path("/var/alternate"))
        p.symlink_to(self.path("/var/alternate"), target_is_directory=True)
        self.rejects("Unexpected symbolic link in path")


if __name__ == "__main__":
    unittest.main()
