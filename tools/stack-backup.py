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


def main(operation, name):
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
            meta = dict(fingerprint, created=int(time.time()), image=os.environ["FCP_IMAGE_TAG"],
                        bootstrap=hashlib.sha256((directory / "bootstrap.json").read_bytes()).hexdigest())
            with manifest.open("x") as out:
                json.dump(dict(meta, mac=seal(key, meta)), out, indent=2)
                out.write("\n")
                out.flush()
                os.fsync(out.fileno())
            print(name)
            return
        check(operation == "read", "Unknown request")
        private(manifest)
        check(manifest.stat().st_size < 4096, "Invalid backup manifest")
        meta = json.loads(manifest.read_bytes())
        signature = meta.pop("mac", "")
        check(hmac.compare_digest(seal(key, meta), signature) and
              all(meta.get(k) == v for k, v in fingerprint.items()),
              "Backup integrity check failed")
        check(stat.S_ISFIFO(os.fstat(1).st_mode), "Expected isolated verifier")
        f.seek(0)
        shutil.copyfileobj(f, sys.stdout.buffer, length=1024 * 1024)


if __name__ == "__main__":
    main(*sys.argv[1:])
