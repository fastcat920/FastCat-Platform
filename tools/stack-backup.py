"""Authenticated local pg_dump inventory. No credentials on argv or stdout."""
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import stat
import subprocess
import sys
import time


def check(condition, message):
    if not condition:
        raise SystemExit(message)


def private(p, directory=False):
    st = p.lstat()
    kind = stat.S_ISDIR if directory else stat.S_ISREG
    check(kind(st.st_mode) and st.st_uid == os.getuid() and (st.st_mode & 0o077) == 0,
          "Expected private stack data")
    check(directory or st.st_nlink == 1, "Unexpected hardlink")


def seal(key, meta):
    body = json.dumps(meta, separators=(",", ":"), sort_keys=True).encode()
    return hmac.new(key, b"fastcat.backup.v1\0" + body, hashlib.sha256).hexdigest()


def inventory(lines):
    result = {}
    for line in lines:
        data = json.loads(line)
        table = data["table"]
        check(isinstance(table, str) and table not in result and
              isinstance(data["rows"], int) and data["rows"] >= 0 and
              re.fullmatch(r"[0-9a-f]{64}", data["sha256"]), "Invalid table inventory")
        result[table] = [data["rows"], data["sha256"]]
    check({"accounts", "orders", "money_ledger", "usage_batches", "plan_lines",
           "lines", "agents", "resource_jobs"} <= set(result), "Incomplete backup inventory")
    return result


def snapshot(path, command):
    # pg_export_snapshot is valid only while this exact transaction stays open.
    # Do not query the source a second time after pg_dump: a live payment or
    # heartbeat could otherwise produce a false mismatch.
    sql = Path('deploy/control/inventory.sql').read_text()
    session = [*command, "psql", "-XqAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "fastcat"]
    with subprocess.Popen(session, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as db:
        try:
            db.stdin.write("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\n"
                           "SELECT pg_export_snapshot();\n")
            db.stdin.flush()
            token = db.stdout.readline().strip()
            check(re.fullmatch(r"[a-fA-F0-9-]{5,80}", token), "Snapshot unavailable")
            with path.open("xb") as dest:
                subprocess.run([*command, "pg_dump", "-U", "postgres", "-d", "fastcat",
                                "--snapshot=" + token, "--format=custom", "--no-owner",
                                "--no-privileges"], stdout=dest, check=True)
            lines, _ = db.communicate(sql + "\nCOMMIT;\n")
            check(db.returncode == 0, "Database inventory failed")
            return inventory(lines.splitlines())
        finally:
            if db.poll() is None:
                db.terminate()


def capacity(size, available):
    # Round up to 256 MiB. A tmpfs limit is not a reservation.
    check(size > 0, "无法估算备份恢复空间")
    target = max(1024, ((size * 2 + 512 + 255) // 256) * 256)
    budget = min(99999, available * 3 // 4) if available is not None else 99999
    check(target <= budget,
          f"数据库 {size} MiB，预计验证需 {target} MiB，安全上限 {budget} MiB。"
          "请释放内存或评估后手动设置 FCP_VERIFY_TMPFS_MB。")
    return target


def main(operation, name, *command):
    if operation == "capacity":
        check(name.isdecimal(), "无法读取数据库大小")
        info = Path("/proc/meminfo")
        match = re.search(r"^MemAvailable:\s+(\d+) kB", info.read_text(), re.M) if info.exists() else None
        print(capacity(int(name), int(match[1]) // 1024 if match else None))
        return
    os.umask(0o077)
    directory = Path(os.environ["FCP_STACK_DIR"])
    private(directory, True)
    private(directory / "backups", True)
    check(re.fullmatch(r"backup-[A-Za-z0-9]{12}", name), "Invalid backup id")
    dest = directory / "backups" / name
    private(dest, True)
    keyfile = directory / "backup.key"
    if operation == "seal" and not keyfile.exists():
        with keyfile.open("xb") as f:
            f.write(secrets.token_bytes(32))
            f.flush()
            os.fsync(f.fileno())
    private(keyfile)
    key = keyfile.read_bytes()
    check(len(key) == 32, "Missing backup authentication key")
    dump, manifest = dest / "fastcat.dump", dest / "manifest.json"
    if operation == "seal":
        check(command and not manifest.exists(), "Use stack.sh backup")
        records = snapshot(dump, command)
    private(dump)
    with dump.open("rb") as f:
        check(f.read(5) == b"PGDMP", "Expected a PostgreSQL archive")
        f.seek(0)
        digest = hashlib.sha256()
        while chunk := f.read(1024 * 1024):
            digest.update(chunk)
        fingerprint = dict(format="fastcat.backup.v1", stack=os.environ["FCP_STACK"], id=name,
                           size=f.tell(), sha256=digest.hexdigest())
        if operation == "seal":
            os.fsync(f.fileno())
            meta = dict(fingerprint, created=int(time.time()), tables=records, image=os.environ["FCP_IMAGE_TAG"],
                        bootstrap=hashlib.sha256((directory / "bootstrap.json").read_bytes()).hexdigest())
            with manifest.open("x") as out:
                json.dump(dict(meta, mac=seal(key, meta)), out, indent=2)
                out.write("\n")
                out.flush()
                os.fsync(out.fileno())
            print(name)
            return
        check(operation in ("read", "compare"), "Unknown request")
        private(manifest)
        check(manifest.stat().st_size < 1024 * 1024, "Invalid backup manifest")
        meta = json.loads(manifest.read_bytes())
        signature = meta.pop("mac", "")
        check(hmac.compare_digest(seal(key, meta), signature) and
              all(meta.get(k) == v for k, v in fingerprint.items()),
              "Backup integrity check failed")
        if operation == "compare":
            line = sys.stdin.readline()
            check(line.strip(), "未收到恢复核验结果，请检查上方错误。")
            report = json.loads(line)
            restored = inventory(sys.stdin)
            if "tables" in meta:
                expected = meta["tables"]
                diff = sorted(table for table in set(restored) | set(expected)
                              if restored.get(table) != expected.get(table))
                check(not diff, "Restore mismatch in " + ", ".join(diff))
                report["verified_tables"] = len(restored)
            else:
                # Old signed backups can still pass their business checks but
                # must not claim or automatically authorize a full upgrade.
                report["verified_tables"] = 0
            print(json.dumps(report))
            return
        check(stat.S_ISFIFO(os.fstat(1).st_mode), "Expected isolated verifier")
        f.seek(0)
        try:
            shutil.copyfileobj(f, sys.stdout.buffer, length=1024 * 1024)
            sys.stdout.buffer.flush()
        except BrokenPipeError:
            # The restore process already reported its failure on stderr.
            with open(os.devnull, "wb") as sink:
                os.dup2(sink.fileno(), sys.stdout.fileno())
            raise SystemExit(1)


if __name__ == "__main__":
    main(*sys.argv[1:])
