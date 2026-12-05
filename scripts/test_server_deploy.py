"""Isolated deployment regression checks; never calls the real systemctl."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
BASH = os.environ.get("BASH_BIN") or (
    "C:/Program Files/Git/bin/bash.exe" if os.name == "nt" else shutil.which("bash")
)


def run(script, env):
    return subprocess.run([BASH, str(script)], env=env, text=True,
                          capture_output=True, timeout=30)


def main():
    for name in ("paper-auto-update.sh", "install_paper_auto_update.sh", "deploy_backend_systemd.sh"):
        subprocess.run([BASH, "-n", str(ROOT / "scripts" / name)], check=True)
    with tempfile.TemporaryDirectory(prefix="paper-deploy-test-") as directory:
        base = Path(directory)
        # Bash uses MSYS paths on Windows.
        posix = subprocess.check_output(
            [BASH, "-c", 'cd "$1" && pwd', "bash", directory], text=True).strip()
        mocks = base / "bin"
        mocks.mkdir()
        commands = {
            "id": "echo 0",
            "systemctl": '''echo "$*" >> "$TEST_ROOT/calls"
if [[ "$1" == start && "${MODE:-}" == start_fail && "$(cat "$DEPLOY_DIR/paper-server")" == new ]]; then exit 1; fi
exit 0''',
            "curl": '[[ "${MODE:-}" != health_fail ]]',
            "journalctl": "exit 0",
            "sleep": "exit 0",
            "chown": "exit 0",
            "install": '''args=("$@")
cp "${args[${#args[@]}-2]}" "${args[${#args[@]}-1]}"''',
        }
        for name, body in commands.items():
            path = mocks / name
            path.write_text("#!/usr/bin/env bash\n" + body + "\n", encoding="utf-8", newline="\n")
            path.chmod(0o755)
        env = os.environ.copy()
        env.update(TEST_ROOT=posix, DEPLOY_DIR=f"{posix}/app", HEALTH_RETRIES="1")
        # Set PATH inside Bash to avoid Windows colon/path-list conversion.
        original = (ROOT / "scripts/deploy_backend_systemd.sh").read_text(encoding="utf-8")
        original = original.replace("/etc/systemd/system", f"{posix}/units")
        script = base / "deploy.sh"
        script.write_text(original, encoding="utf-8", newline="\n")
        wrapper = base / "run.sh"
        wrapper.write_text(f'export PATH="{posix}/bin:$PATH"\nbash "{posix}/deploy.sh" "{posix}/artifact"\n', encoding="utf-8", newline="\n")
        (base / "app").mkdir()
        (base / "artifact").write_text("new")
        for mode in ("start_fail", "health_fail", "success"):
            (base / "app/paper-server").write_text("old")
            env["MODE"] = mode
            result = run(wrapper, env)
            assert (result.returncode == 0) == (mode == "success"), result.stdout + result.stderr
            expected = "new" if mode == "success" else "old"
            assert (base / "app/paper-server").read_text() == expected, result.stdout + result.stderr
            print(f"PASS: {mode}")
        # Up-to-date and failed builds must never invoke the deploy helper.
        for name, body in {
            "flock": "exit 0",
            "git": '''case "$*" in
*rev-parse*) echo abc123;;
*archive*) tar -cf - --files-from /dev/null;;
*) exit 0;;
esac''',
            "go": "exit 1",
        }.items():
            path = mocks / name
            path.write_text("#!/usr/bin/env bash\n" + body + "\n", encoding="utf-8", newline="\n")
            path.chmod(0o755)
        state = base / "state"
        state.mkdir()
        config = base / "update.conf"
        config.write_text(f'BACKEND_REPO=example\nBACKEND_BRANCH=main\nDEPLOY_DIR="{posix}/app"\nSTATE_DIR="{posix}/state"\n', encoding="utf-8")
        env["PAPER_UPDATE_CONFIG"] = f"{posix}/update.conf"
        update = base / "update.sh"
        update.write_text((ROOT / "scripts/paper-auto-update.sh").read_text(encoding="utf-8"), encoding="utf-8", newline="\n")
        wrapper.write_text(f'export PATH="{posix}/bin:$PATH"\nbash "{posix}/update.sh"\n', encoding="utf-8", newline="\n")
        (state / "success").write_text("abc123 disabled\n")
        result = run(wrapper, env)
        assert result.returncode == 0 and "Already up to date" in result.stdout, result.stdout + result.stderr
        print("PASS: unchanged commit skips build")
        (state / "success").write_text("old disabled\n")
        result = run(wrapper, env)
        assert result.returncode != 0, result.stdout + result.stderr
        assert (state / "success").read_text() == "old disabled\n"
        assert (base / "app/paper-server").read_text() == "new"
        assert not list(state.glob("build.*"))
        print("PASS: failed build preserves deployed version and cleans staging")


if __name__ == "__main__":
    main()
