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
# The published package with the program of this branch in it.
PACKAGE = Path(sys.argv[2]).resolve()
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
    return re.sub(r"(?m)^(?:[A-Z]:\\[^>\n]*>)+", "", run.stdout + run.stderr)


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


log = Path(os.environ["RUNNER_TEMP"]) / "install.log"
if subprocess.run(["msiexec", "/i", str(PACKAGE), "/l*v", str(log),
                   "/qn", "/norestart", "FIREWALL=0", "TRUSTCERT=0", "OPENSETUP=0"]).returncode:
    lines = log.read_text(encoding="utf-16", errors="replace").splitlines()
    at = [i for i, line in enumerate(lines) if "eturn value 3" in line or "Error 1" in line]
    for i in at[:3]:
        print("\n".join(lines[max(0, i - 25):i + 3]), "\n-----")
    subprocess.run(["pwsh", "-NoProfile", "-Command",
                    "Get-WinEvent -MaxEvents 15 -FilterHashtable @{LogName='Application','System';Level=1,2,3} | "
                    "Format-List TimeCreated, ProviderName, Message"])
    print("\n".join(line for line in lines if re.search(r"^CustomAction|^Error|Product: |ExecServiceControl|ServiceInstall", line)))
    subprocess.run(["pwsh", "-NoProfile", "-Command",
                    f"Get-ChildItem '{DATA / NAME}' -Recurse -File -Filter *.log | ForEach-Object {{ $_.FullName; Get-Content $_ -Tail 40 }}"])
    fail("the earlier release's package failed")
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
    printed = [x for x in step(i, code=codes[0], package=str(PACKAGE)).split() if x.isdigit()]
    if not printed or printed[-1] not in ("0", "3010"):
        fail(f"step {i + 1} printed {printed}")
settled = step(3)

wait("RUNNING")
found = [p for p in DATA.rglob(f".{PRODUCT}-update-replaced-data") if p.is_dir()]
if len(found) != 1:
    fail(f"the copy is in {found}")
before = found[0] / "before"
copies = list(before.rglob(marker.name))
print("copy", before, sorted(p.name for p in before.iterdir()), flush=True)
checks = {
    "the earlier release is installed": installed() == OLD,
    "its program runs": OLD in program_version(),
    "the service runs": "RUNNING" in service(),
    "the data stay as they are": marker.read_text() == "after",
    "the copy holds the data from before": [p.read_text() for p in copies] == ["before"],
    "the message names the copy": str(before) in settled,
    "the message names the release": NEW in settled,
    "the account is kept": sorted(p.name for p in (folder / "auth").iterdir()) == account,
    "no attempt is left": not list(DATA.rglob("attempt.json")),
}
# The page's way back to the copy.
stop()
aside = DATA / "aside"
subprocess.run(["pwsh", "-NoProfile", "-Command",
                f"$null = New-Item -ItemType Directory '{aside}'; icacls '{aside}' /inheritance:r /grant '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-18:(OI)(CI)F'; "
                f"Get-ChildItem -Force -LiteralPath '{folder}' | Move-Item -Destination '{aside}'"], check=True)
print(prompt(f'robocopy "{copies[0].parent}" "{folder}" /E /COPYALL'))
moved = []
for kept in aside.iterdir():
    updaters = kept.name == "update.json" or kept.name.startswith("update-")
    if updaters or not (folder / kept.name).exists() and not kept.name.endswith(("-wal", "-shm")):
        moved.append(kept.name)
        subprocess.run(["pwsh", "-NoProfile", "-Command", f"Move-Item -Force -LiteralPath '{kept}' -Destination '{folder}'"], check=True)
print("moved back", sorted(moved), "from", sorted(p.name for p in before.iterdir()), flush=True)
subprocess.run(["sc", "start", NAME], check=True, stdout=subprocess.DEVNULL)
wait("RUNNING")
time.sleep(5)
checks |= {
    "after the page's steps, the data from before are back": marker.read_text() == "before",
    "and the service runs on them": "RUNNING" in service(),
    "and the account is there": sorted(p.name for p in (folder / "auth").iterdir()) == account,
}
checks["the updates stay off"] = "update.json" in moved and '"mode":"off"' in "".join((folder / "update.json").read_text().split())
for name, good in checks.items():
    print("PASS" if good else "FAIL", name)
sys.exit(not all(checks.values()))
