"""Run the Command Prompt steps of docs/update-recovery.md on a throwaway Windows runner."""
import os
import re
import secrets
import subprocess
import sys
import time
import winreg
from pathlib import Path

PRODUCT, NAME, OLD, NEW = "trellisd", "Trellis", "0.33.1", "0.33.2"
RELEASES = Path(sys.argv[1]).resolve()
PROGRAM = Path(os.environ["ProgramFiles"]) / NAME / f"{PRODUCT}.exe"
DATA = Path(os.environ["ProgramData"])
UNINSTALL = r"SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall"


def installed() -> str:
    with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, UNINSTALL) as root:
        for i in range(winreg.QueryInfoKey(root)[0]):
            with winreg.OpenKey(root, winreg.EnumKey(root, i)) as key:
                try:
                    if winreg.QueryValueEx(key, "DisplayName")[0] == NAME:
                        return str(winreg.QueryValueEx(key, "DisplayVersion")[0])
                except FileNotFoundError:
                    pass
    return ""


def processes() -> list[tuple[int, str]]:
    out = subprocess.run(["pwsh", "-NoProfile", "-Command",
                          "Get-CimInstance Win32_Process | ForEach-Object { \"$($_.ProcessId)`t$($_.CommandLine)\" }"],
                         capture_output=True, text=True, check=True).stdout
    return [(int(p), c) for p, _, c in (line.partition("\t") for line in out.splitlines()) if p.isdigit()]


def prompt(lines: str) -> str:
    """Type lines into a Command Prompt, one after the other."""
    run = subprocess.run(["cmd.exe", "/d", "/q"], input=lines + "\nexit /b\n", capture_output=True, text=True, timeout=900)
    print(run.stdout, run.stderr, flush=True)
    # The prompt itself stands in front of the output.
    return re.sub(r"(?m)^(?:[A-Z]:\\[^>\n]*>)+", "", run.stdout)


def fail(why: str) -> None:
    print("FAIL:", why)
    for p in DATA.rglob(f".{PRODUCT}-*/*"):
        print(p)
    raise SystemExit(1)


def service() -> str:
    return subprocess.run(["sc", "query", NAME], capture_output=True, text=True).stdout


def wait(state: str) -> None:
    for _ in range(60):
        if state in service():
            return
        time.sleep(1)
    print("the service did not get to", state, service(), flush=True)


def stop() -> None:
    subprocess.run(["sc", "stop", NAME], check=False, stdout=subprocess.DEVNULL)
    wait("STOPPED")


def program_version() -> str:
    return subprocess.run([str(PROGRAM), "--version"], capture_output=True, text=True).stdout.strip()


page = (Path(__file__).parent.parent / "docs/update-recovery.md").read_text(encoding="utf-8")
blocks = re.findall(r"```bat\n(.*?)```", page.split("**Windows without PowerShell**")[1], re.S)
assert len(blocks) == 4, blocks


def step(i: int, **found: str) -> str:
    text = blocks[i].replace("<Product name in Settings > Apps>", NAME)
    for key, value in {"product": PRODUCT, "version": OLD, "Product": NAME, **found}.items():
        text = text.replace(f"<{key}>", value)
    print(f"--- step {i + 1}\n{text}", flush=True)
    return prompt(text)


subprocess.run(["msiexec", "/i", str(RELEASES / f"v{OLD}" / f"{PRODUCT}-{OLD}-windows-amd64.msi"),
                "/qn", "/norestart", "FIREWALL=0", "TRUSTCERT=0", "OPENSETUP=0"], check=True)
if installed() != OLD:
    fail("the earlier release was not installed")
stop()
subprocess.run([str(PROGRAM), "setup", "--updates", "off", "--password-stdin"], input=secrets.token_urlsafe(24) + "\n",
               text=True, check=True, stdout=subprocess.DEVNULL)
subprocess.run(["sc", "start", NAME], check=True, stdout=subprocess.DEVNULL)
wait("RUNNING")
folder = next((p.parent for p in (DATA / NAME).rglob("surveys.db")), None)
if folder is None:
    fail("no data folder")
marker = folder / "recovery-marker.txt"
marker.write_text("before")
account = sorted(p.name for p in (folder / "auth").iterdir())
print("data folder", folder, account, flush=True)

updater = subprocess.Popen([str(PROGRAM), "update", "--source", str(RELEASES)])
deadline = time.time() + 600
client = None
while client is None:
    if time.time() > deadline or updater.poll() is not None:
        fail(f"the update ended before it could be cut off ({updater.returncode})")
    client = next((c for _, c in processes() if "msiexec" in c.lower() and f"{PRODUCT}-{NEW}-" in c), None)
print("installing:", client, flush=True)
# The updater and copies of itself that it started; the service runs without "update".
for pid, line in processes():
    if re.match(rf'"?[^"]*{PRODUCT}[^"\\]*"?\s+update\b', line, re.I):
        print("cut off:", pid, line, flush=True)
        subprocess.run(["taskkill", "/f", "/pid", str(pid)], check=False)
while any(f"{PRODUCT}-{NEW}-" in c and "msiexec" in c.lower() for _, c in processes()):
    if time.time() > deadline:
        fail("the package never finished")
    time.sleep(2)
if installed() != NEW:
    fail(f"{installed() or 'nothing'} is installed after the cut")
if not list(DATA.rglob(f".{PRODUCT}-update-*/attempt.json")):
    fail("no attempt.json")
# The new release's program cannot run.
stop()
PROGRAM.write_bytes(b"not a program")
marker.write_text("after")

found = step(0)
packages = re.findall(r"(?mi)^[A-Z]:\\.*\.msi\s*$", found)
codes = re.findall(r"(?m)^HKEY_LOCAL_MACHINE\\.*\\(\{[0-9A-Fa-f-]+\})\s*$", found)
if len(packages) != 1 or len(codes) != 1:
    fail(f"found {packages} and {codes}")
for i in (1, 2):
    printed = [x for x in step(i, code=codes[0], package=packages[0].strip()).split() if x.isdigit()]
    if not printed or printed[-1] not in ("0", "3010"):
        fail(f"step {i + 1} printed {printed}")
step(3)

wait("RUNNING")
checks = {
    "the earlier release is installed": installed() == OLD,
    "its program runs": OLD in program_version(),
    "the service runs": "RUNNING" in service(),
    "the data from before the update is back": marker.read_text() == "before",
    "the account is kept": sorted(p.name for p in (folder / "auth").iterdir()) == account,
    "nothing of the update is left": not list(DATA.rglob(f".{PRODUCT}-update-*")),
}
for name, good in checks.items():
    print("PASS" if good else "FAIL", name)
sys.exit(not all(checks.values()))
