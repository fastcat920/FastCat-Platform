"""Private settings generator. Keep secrets out of image layers, argv and logs."""
import base64
import getpass
import hashlib
import http.client
import json
import os
from pathlib import Path
import secrets
import sys


def check_public_key(bootstrap, *, sparkle=False):
    try:
        pinned = json.loads(Path(bootstrap).read_text())["oss"]["public_key"]
    except (OSError, ValueError, KeyError, TypeError):
        raise SystemExit("Supply a valid FastCat bootstrap file with a public key") from None
    keys = [pinned, os.getenv("FCP_UPDATE_PUBLIC_KEY", "")]
    if sparkle:
        keys.append(os.getenv("FCP_SPARKLE_PUBLIC_KEY", ""))
    try:
        decoded = [base64.b64decode(x, validate=True) for x in keys]
        if (any(len(x) != 32 or x == bytes(32) for x in decoded)
                or [base64.b64encode(x).decode() for x in decoded] != keys
                or len(set(decoded)) != len(keys)):
            raise ValueError
    except (ValueError, TypeError):
        raise SystemExit("Supply independent 32-byte base64 public keys")


def initialize(folder, port):
    if not port.isascii() or not port.isdigit() or not 1024 <= int(port) <= 65535:
        raise SystemExit("Use an unprivileged local port")
    folder.mkdir(mode=0o700, parents=True, exist_ok=False)
    (folder / "port").write_text(str(int(port)) + "\n")
    app, work = secrets.token_hex(32), secrets.token_hex(32)
    (folder / "db.env").write_text(
        "POSTGRES_DB=fastcat\n"
        f"POSTGRES_PASSWORD={secrets.token_hex(32)}\n"
        "POSTGRES_HOST_AUTH_METHOD=scram-sha-256\n"
        f"FCP_POSTGRES_APP={app}\nFCP_POSTGRES_WORKER={work}\n"
    )
    (folder / "api.env").write_text(
        f"FCP_DB=postgres://fcp_app:{app}@db/fastcat?sslmode=disable\n"
        f"FCP_ADMIN={secrets.token_hex(32)}\n"
        f"FCP_SEED={secrets.token_hex(32)}\n"
        f"FCP_CA_SEED={secrets.token_hex(32)}\n"
    )
    (folder / "worker.env").write_text(
        f"FCP_DB=postgres://fcp_worker:{work}@db/fastcat?sslmode=disable\n"
    )


def enroll(folder):
    admin = dict(line.split("=", 1) for line in (folder / "api.env").read_text().splitlines()
                 if line.startswith("FCP_ADMIN=")).get("FCP_ADMIN")
    if not admin or not sys.stdin.isatty():
        raise SystemExit("Requires a local console and a live bootstrap token")
    def read(prompt, hidden=False):
        while True:
            try:
                value = getpass.getpass(prompt) if hidden else input(prompt).strip()
                value.encode("utf-8")
                if value and value.isprintable():
                    return value
            except UnicodeError:
                pass
            except (EOFError, KeyboardInterrupt):
                raise SystemExit("输入已取消，可重新运行 manager") from None
            print("输入为空或包含无效字符，请重新输入")
    email = read("管理员邮箱 ")
    name = read("管理员名称 ")
    while True:
        password = read("密码（12 至 72 字节） ", True)
        if 12 <= len(password.encode()) <= 72 and password == read("再次输入密码 ", True):
            break
        print("请检查密码长度及确认密码")
    body = json.dumps(dict(email=email, name=name, role="manager", password=password))
    conn = http.client.HTTPConnection("127.0.0.1", int((folder / "port").read_text()), timeout=10)
    conn.request("POST", "/v1/admin/staff", body, headers={
        "Content-Type": "application/json", "Authorization": "Bearer " + admin})
    result = conn.getresponse()
    if result.status != 200 or not json.load(result).get("enabled"):
        raise SystemExit("Manager creation failed")
    print("管理员已创建。请使用新账号登录。")


def main(op, folder, *args):
    os.umask(0o077)
    folder = Path(folder)
    if op == "init":
        initialize(folder, *args)
    elif op == "check-update":
        check_public_key(folder, sparkle=args == ("macos",))
    elif op == "update-key":
        check_public_key(folder / "bootstrap.json")
        current = folder / "api.env"
        if current.is_symlink() or not current.is_file():
            raise SystemExit("Expected a private API environment file")
        lines = [line for line in current.read_text().splitlines()
                 if not line.startswith("FCP_UPDATE_PUBLIC_KEY=")]
        lines.append("FCP_UPDATE_PUBLIC_KEY=" + os.environ["FCP_UPDATE_PUBLIC_KEY"])
        tmp = folder / ("api.env." + secrets.token_hex(8))
        with tmp.open("x") as out:
            out.write("\n".join(lines) + "\n")
            out.flush()
            os.fsync(out.fileno())
        tmp.replace(current)
    elif op == "digest":
        h = hashlib.sha256(args[0].encode())
        for path in sorted(folder.iterdir()):
            h.update(path.name.encode())
            h.update(hashlib.sha256(path.read_bytes()).digest())
        print(h.hexdigest()[:20])
    elif op == "manager":
        enroll(folder)
    elif op == "disable":
        current = folder / "api.env"
        filtered = [s for s in current.read_text().splitlines() if not s.startswith("FCP_ADMIN=")]
        tmp = folder / ("api.env." + secrets.token_hex(8))
        with tmp.open("x") as out:
            out.write("\n".join(filtered) + "\n")
            out.flush()
            os.fsync(out.fileno())
        tmp.replace(current)
    else:
        raise SystemExit("Unrecognized operation")


if __name__ == "__main__":
    main(*sys.argv[1:])
