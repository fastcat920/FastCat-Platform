"""Collect checked builds. Only the public candidate directory is archived."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile

out = Path(os.environ["FCP_CANDIDATES"])
version = os.environ["FCP_VERSION"]
build = os.environ["FCP_BUILD"]
commit = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
locks = ["go.mod", "go.sum", "apps/web/package.json", "apps/web/package-lock.json",
         "apps/android/build.gradle", "apps/android/settings.gradle", "apps/android/gradle.properties"]
targets = ["android", "ios", "tvos", "desk"] + [
    name + "-" + cpu for name in ("linux", "windows", "macvpn", "macos") for cpu in ("arm64", "amd64")
]
expected_files = {
    "android": [f"FastCat-{a}.apk" for a in ("arm64","armv7","x64","universal")],
    **{n: [n+".tar.gz"] for n in targets if n.split("-")[0] in ("ios","tvos","desk","macvpn","macos")},
    **{n+"-"+a:["FastCat-"+("x64" if a=="amd64" else a)+"."+ext]
       for n,ext in [("linux","deb"), ("windows","exe")] for a in ("amd64","arm64")}
}


def require(ok, message):
    if not ok:
        raise SystemExit(message)


def digest(file):
    sha = hashlib.sha256()
    with file.open("rb") as f:
        while chunk := f.read(1024 * 1024):
            sha.update(chunk)
    return sha.hexdigest()


def origin():
    status = subprocess.check_output(["git","status","--porcelain","--untracked-files=all"],text=True)
    require(not status or os.getenv("FCP_LOCAL_REHEARSAL")=="1", "Candidate needs clean sources")
    return dict(commit=commit, locks={f: digest(Path(f)) for f in locks},
                configuration="unsigned-check", version=version, build=build,
                dirty=bool(status), catalog=digest(Path("design/i18n/client.en.json")),
                bootstrap=digest(Path(os.environ["FCP_OSS_BOOTSTRAP"])))


def deb(cpu, binary, target):
    import tempfile
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        for folder in ("DEBIAN","usr/bin","usr/share/applications"):
            (root/folder).mkdir(parents=True,exist_ok=True)
        (root/"DEBIAN/control").write_text(
            f"Package: fastcat\nVersion: {version}-{build}\nArchitecture: {cpu}\n"
            "Maintainer: FastCat\nSection: net\nPriority: optional\n"
            "Depends: libgtk-4-1, libsecret-tools, xdg-utils\n"
            "Description: FastCat desktop client\n")
        (root/"usr/share/applications/fastcat.desktop").write_text(
            "[Desktop Entry]\nType=Application\nName=FastCat\nTerminal=false\n"
            "Exec=/usr/bin/fastcat-client\nCategories=Network;\n")
        shutil.copyfile(binary,root/"usr/bin/fastcat-client")
        (root/"usr/bin/fastcat-client").chmod(0o755)
        # A private umask is desirable for intermediates, not installed dirs.
        root.chmod(0o755)
        for p in root.rglob("*"):
            if p.is_dir():
                p.chmod(0o755)
            elif p.name!="fastcat-client":
                p.chmod(0o644)
        image=os.environ.get("FCP_DEB_IMAGE")
        if image:
            # Offline Mac rehearsal, with no mounts or connectivity.
            import io
            stream=io.BytesIO()
            with tarfile.open(fileobj=stream,mode="w") as t:
                t.add(root,arcname="pkg")
            script='cd /tmp && tar xf - && dpkg-deb --build --root-owner-group -Zgzip pkg check.deb >&2 && test "$(dpkg-deb --field check.deb Architecture)" = "$1" && cat check.deb'
            with target.open("wb") as debfile:
                subprocess.run(["docker","run","--pull=never","--rm","--network","none","--read-only","--cap-drop=ALL",
                                "--tmpfs","/tmp:size=200m,nosuid,nodev,mode=1777","--user","65532:65532","-i","--entrypoint",
                                "sh",image,"-ec",script,"sh",cpu],input=stream.getvalue(),stdout=debfile,check=True)
            return
        subprocess.run(["dpkg-deb","--build","--root-owner-group","-Zgzip",str(root),str(target)],check=True)
        arch=subprocess.check_output(["dpkg-deb","--field",str(target),"Architecture"],text=True).strip()
        require(arch==cpu,"deb architecture mismatch")


def collect(key):
    require(key in targets,"unknown target")
    folder=Path(os.environ["FCP_OSS_BOOTSTRAP"]).parent
    rec=json.loads((folder/(key+".json")).read_text())
    provenance=origin()
    require(rec["sha256"]==provenance["bootstrap"] and rec["target"]==key
            and rec["catalog_sha256"]==provenance["catalog"] and rec["build"]==build
            and rec["version"]==version,"inspection and inputs differ")
    files=out/key
    files.mkdir(parents=True)
    paths=expected_files[key]
    if key=="android":
        for arch,suffix in {"arm64":"arm64-v8a","armv7":"armeabi-v7a","x64":"x86_64","universal":"universal"}.items():
            package=Path("apps/android/build/outputs/apk/release")/("FastCat-"+suffix+"-release-unsigned.apk")
            require(rec["packages"][arch]==digest(package), "APK changed")
            shutil.copyfile(package,files/("FastCat-"+arch+".apk"))
    elif key.startswith(("windows-","linux-")):
        system,cpu=key.split("-")
        binary=Path("build/native")/key/("FastCat.exe" if system=="windows" else "FastCat")
        require(digest(binary)==rec["binary_sha256"],"desktop binary changed")
        if system=="linux":
            deb(cpu,binary,files/paths[0])
        else:
            shutil.copyfile(binary,files/paths[0])
    else:
        name=key.split("-")[0]
        sdk={"tvos":"appletvos","ios":"iphoneos","desk":"iphoneos"}.get(name,"macosx")
        product={"ios":"FastCat","desk":"FastCatDesk","tvos":"FastCatTV","macos":"FastCatMac","macvpn":"FastCatMacVPN"}[name]
        config="Release" if sdk=="macosx" else "Release-"+sdk
        app=Path("build/check-Apple-"+sdk)/"Build/Products"/config/(product+".app")
        with tarfile.open(files/paths[0],"w:gz",compresslevel=3) as tf:
            tf.add(app,arcname=app.name)
    index={path:{"size":(files/path).stat().st_size,"sha256":digest(files/path)} for path in paths}
    (files/"check.json").write_text(json.dumps(dict(source=provenance,inspection=rec,artifacts=index),indent=2)+"\n")
    print("PASS collected",key)


def verify():
    source=origin()
    require(not out.is_symlink() and out.is_dir(),"invalid candidate directory")
    require(re.fullmatch("[0-9a-f]{40,64}",commit) and re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+",version)
            and re.fullmatch("[1-9][0-9]*",build),"build metadata")
    require(sorted(p.name for p in out.iterdir() if p.name!="candidate.json")==sorted(targets),"missing or extra build")
    reports={}
    for key in targets:
        d=out/key
        require(not d.is_symlink() and d.is_dir() and sorted(p.name for p in d.iterdir())==
                sorted(expected_files[key]+["check.json"]) and all(not p.is_symlink() and p.is_file() for p in d.iterdir()),"invalid file list "+key)
        record=json.loads((d/"check.json").read_text())
        check=record["inspection"]
        require(record["source"]==source and check["target"]==key and check["sha256"]==source["bootstrap"]
                and check["catalog_sha256"]==source["catalog"] and check["build"]==build and check["version"]==version
                and check["configuration"]=="release-check","mixed input "+key)
        require(sorted(record["artifacts"])==sorted(expected_files[key]),"unexpected inventory")
        for file,values in record["artifacts"].items():
            p=d/file
            require(values["size"]==p.stat().st_size>0 and values["sha256"]==digest(p),"invalid artifact "+key)
            if key=="android":
                arch=file.removeprefix("FastCat-").removesuffix(".apk")
                require(check["packages"][arch]==values["sha256"],"changed apk")
            if key.startswith("windows-"):
                require(check["binary_sha256"]==values["sha256"],"changed executable")
        reports[key]=record["artifacts"]
    report=out/"candidate.json"
    require(not report.is_symlink(), "unsafe output")
    report.write_text(json.dumps({"source":source,"targets":reports},indent=2)+"\n")
    print("PASS candidate only",commit,len(targets),"targets",sum(map(len,reports.values())),"files")


if __name__ != "__main__":
    pass
elif sys.argv[1:] == ["verify"]:
    verify()
elif len(sys.argv)==3 and sys.argv[1]=="collect":
    collect(sys.argv[2])
else:
    raise SystemExit("Expected collect TARGET or verify")
