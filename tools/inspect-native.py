"""Check actual package resources. The report contains no configuration values."""
import base64
import hashlib
import json
import os
from pathlib import Path
import plistlib
import subprocess
import sys
import zipfile


def require(condition, reason):
    if not condition:
        raise SystemExit(reason)


def output(*args):
    return subprocess.check_output(args, text=True, stderr=subprocess.DEVNULL)


key = sys.argv[1]
bootstrap = Path(os.environ["FCP_OSS_BOOTSTRAP"])
folder = bootstrap.parent
public = bootstrap.read_bytes()
catalog = Path("design/i18n/client.en.json").read_bytes()
require(set(json.loads(public)) == {"oss"}, "Only public bootstrap data can ship")
digest = hashlib.sha256(public).hexdigest()
version = os.environ["FCP_VERSION"]
build = os.environ["FCP_BUILD"]
targets = ["android", "ios", "tvos", "desk"] + [
    f"{os_name}-{arch}" for arch in ("amd64", "arm64")
    for os_name in ("macos", "macvpn", "windows", "linux")
]
record = {"catalog_sha256": hashlib.sha256(catalog).hexdigest(), "target": key, "sha256": digest, "version": version, "build": build,
          "configuration": "release-check"}


def check_apple(bundle, expected_arch, mac=False):
    root = bundle / "Contents" if mac else bundle
    assets = root / "Resources" if mac else root
    require((assets / "client.json").read_bytes() == public, f"{bundle.name} configuration")
    require((assets / "client.en.json").read_bytes() == catalog, f"{bundle.name} language catalog")
    info = plistlib.loads((root / "Info.plist").read_bytes())
    require(info["CFBundleVersion"] == build, f"{bundle.name} build")
    require(info["CFBundleShortVersionString"] == version, f"{bundle.name} version")
    exe = (root / "MacOS" if mac else root) / info["CFBundleExecutable"]
    require(output("lipo", "-archs", exe).strip() == expected_arch, f"{bundle.name} architecture")
    if mac:
        platform, minimum = "MACOS", "12.0"
    elif key == "tvos":
        platform, minimum = "TVOS", "17.0"
    else:
        platform, minimum = "IOS", "15.0"
    field = "LSMinimumSystemVersion" if mac else "MinimumOSVersion"
    require(info.get(field) == minimum, f"{bundle.name} expected {field} {minimum}")
    # A correct plist alone does not guarantee the linked binary can load.
    lines = output("xcrun", "vtool", "-show-build", exe).splitlines()
    values = [line.split() for line in lines]
    require(["platform", platform] in values and ["minos", minimum] in values,
            f"{bundle.name} expected Mach-O {platform} {minimum}")
    # ld can warn about newer static objects and still write the requested
    # minimum to the executable. Check the linked archive once per platform.
    if bundle.suffix == ".app":
        sdk = {"IOS": "iphoneos", "TVOS": "appletvos", "MACOS": "macosx"}[platform]
        archive = Path("build/apple") / ("macvpn" if key.startswith("macvpn-") else sdk) / "libFastCat.a"
        loads = output("xcrun", "otool", "-l", archive).splitlines()
        versions = {parts[1] for line in loads if (parts := line.split())[:1] == ["minos"]}
        require(versions == {minimum}, f"{archive} expected minos {minimum}, got {sorted(versions)}")
    record["extension_minimum_os" if bundle.suffix == ".appex" else "minimum_os"] = minimum
    data = exe.read_bytes()
    for marker in (b"-FCPAcceptance", b"-FCPSupportAcceptance", b"-FCPResume"):
        require(marker not in data, f"{bundle.name} debug-only entry point")
    if bundle.suffix == ".appex":
        require(info["NSExtension"]["NSExtensionPointIdentifier"] ==
                "com.apple.networkextension.packet-tunnel", f"{bundle.name} extension type")
    return info["CFBundleIdentifier"]


if key == "summary":
    results = [json.loads((folder / (item + ".json")).read_text()) for item in targets]
    require([r["target"] for r in results] == targets and
            all(r["sha256"] == digest and r["build"] == build and r["version"] == version
                and r["configuration"] == "release-check" for r in results), "Mixed input across client builds")
    (folder / "summary.json").write_text(json.dumps(results, indent=2) + "\n")
    print(f"PASS six native targets, Release Apple tunnel extensions and support app. SHA256 {digest}")
    sys.exit(0)
require(key in targets, "Unknown client")
if key == "android":
    folder_apk = Path("apps/android/build/outputs/apk/release")
    tool = Path(os.environ["ANDROID_HOME"]) / "build-tools/35.0.0/aapt"
    abi = {"arm64": "arm64-v8a", "armv7": "armeabi-v7a", "x64": "x86_64"}
    split = os.getenv("FCP_SPLIT_APKS") == "1"
    packages = {**abi, "universal":"universal"} if split else {"universal":""}
    hashes = {}
    for arch, suffix in packages.items():
        apk = folder_apk / ("FastCat-" + (suffix + "-" if suffix else "") + "release-unsigned.apk")
        with zipfile.ZipFile(apk) as z:
            require(sorted(p for p in z.namelist() if p.startswith("assets/")) == ["assets/client.en.json", "assets/client.json"],
                    "Unexpected Android assets")
            require(z.read("assets/client.json") == public, "Android configuration")
            require(z.read("assets/client.en.json") == catalog, "Android language catalog")
            names = sorted(p.split("/")[1] for p in z.namelist() if p.endswith("/libgojni.so"))
            require(names == (sorted(abi.values()) if arch=="universal" else [suffix]), "Android architectures")
        first = output(tool, "dump", "badging", apk).splitlines()[0]
        require(first.startswith(f"package: name='com.fastcat.platform.fastcat' versionCode='{build}' "
                                 f"versionName='{version}'"), "Android metadata")
        hashes[arch] = hashlib.sha256(apk.read_bytes()).hexdigest()
    record["abi"] = sorted(abi.values())
    record["packages"] = hashes
elif key in ("ios", "tvos", "desk"):
    sdk = "appletvos" if key == "tvos" else "iphoneos"
    product = {"ios": "FastCat", "tvos": "FastCatTV", "desk": "FastCatDesk"}[key]
    app = Path(f"build/check-Apple-{sdk}/Build/Products/Release-{sdk}/{product}.app")
    record["bundle"] = check_apple(app, "arm64")
    if key != "desk":
        extension, = list((app / "PlugIns").glob("*.appex"))
        record["extension"] = check_apple(extension, "arm64")
        require(record["extension"] == record["bundle"] + ".PacketTunnel",
                f"{key} extension and host must match")
elif key.startswith(("macos-","macvpn-")):
    arch = "arm64" if key.endswith("-arm64") else "x86_64"
    product = "FastCatMacVPN" if key.startswith("macvpn-") else "FastCatMac"
    app = Path("build/check-Apple-macosx/Build/Products/Release") / (product+".app")
    record["bundle"] = check_apple(app, arch, True)
    if product=="FastCatMacVPN":
        extension, = list((app / "Contents/PlugIns").glob("*.appex"))
        record["extension"] = check_apple(extension, arch, True)
        require(record["extension"] == record["bundle"] + ".PacketTunnel",
                f"{key} extension and host must match")
else:
    host, arch = key.split("-")
    path = Path("build/native") / key / ("FastCat.exe" if host == "windows" else "FastCat")
    meta = output("go", "version", "-m", path).splitlines()
    for expected in (f"GOOS={host}", f"GOARCH={arch}"):
        require(any(row.split("\t")[-1] == expected for row in meta), f"{key} {expected}")
    binary=path.read_bytes()
    require(f"fastcat-version:{version}+{build}".encode()+b"\0" in binary, f"{key} version/build")
    require(base64.b64encode(public) in binary, f"{key} missing bootstrap")
    require(catalog in binary, f"{key} missing native translations")
    record["binary_sha256"] = hashlib.sha256(path.read_bytes()).hexdigest()
(folder / (key + ".json")).write_text(json.dumps(record) + "\n")
print(f"PASS {key} bootstrap {digest[:16]}")
