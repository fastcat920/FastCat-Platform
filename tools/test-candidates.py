"""Exercise inventory rejection without modifying the candidate directory."""
import json
from pathlib import Path
import sys
import tempfile

sys.dont_write_bytecode = True
import candidates as c


def reject(message):
    try:
        c.verify()
    except SystemExit as e:
        if not str(e).startswith(message):
            raise
        return
    raise ValueError("unexpected acceptance for " + message)


with tempfile.TemporaryDirectory() as tmp:
    c.out = Path(tmp)
    source = c.origin()
    for target, files in c.expected_files.items():
        folder = c.out/target
        folder.mkdir()
        index, packages = {}, {}
        for name in files:
            p = folder/name
            p.write_bytes(name.encode())
            sha = c.digest(p)
            index[name] = dict(sha256=sha, size=p.stat().st_size)
            packages[p.stem.split("-")[-1]] = sha
        inspected = dict(target=target, sha256=source["bootstrap"], catalog_sha256=source["catalog"],
                         build=c.build, configuration="release-check", version=c.version,
                         packages=packages, binary_sha256=sha)
        (folder/"check.json").write_text(json.dumps(dict(source=source, inspection=inspected, artifacts=index)))
    c.verify()
    file = c.out/"android"/"check.json"
    original = json.loads(file.read_text())
    for group, key in (("source","commit"),("source","locks"),("inspection","sha256"),
                       ("inspection","build"),("inspection","catalog_sha256"),("inspection","configuration")):
        rec = json.loads(json.dumps(original))
        rec[group][key] = "wrong"
        file.write_text(json.dumps(rec))
        reject("mixed input")
    file.write_text(json.dumps(original))
    p = file.parent/"FastCat-armv7.apk"
    p.write_bytes(b"bad bytes")
    reject("invalid artifact")
    original["artifacts"][p.name] = dict(sha256=c.digest(p), size=p.stat().st_size)
    file.write_text(json.dumps(original))
    reject("changed apk")
    p.unlink()
    reject("invalid file list")
    p.symlink_to("FastCat-x64.apk")
    reject("invalid file list")
    (c.out/"unexpected").mkdir()
    reject("missing or extra build")
    print("PASS 11 isolated negative inventory checks")
