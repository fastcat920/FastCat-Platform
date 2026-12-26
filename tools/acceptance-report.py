"""Summarize isolated tests. Emit only fixed labels, counts and public digests."""
import argparse
from collections import Counter
import hashlib
import json
from pathlib import Path
import re
import sys


def require(condition, message):
    if not condition:
        raise ValueError(message)


def digest(value):
    require(re.fullmatch(r"[a-f0-9]{64}", value), "bad public digest")
    return value


def packages(path):
    entries = json.loads(path.read_text())
    expected = {"android", "ios", "tvos", "desk"} | {
        f"{host}-{arch}" for host in ["macos", "macvpn", "windows", "linux"]
        for arch in ["amd64", "arm64"]}
    by_name = {entry["target"]: entry for entry in entries}
    require(set(by_name) == expected and len(entries) == len(expected), "missing or duplicate target")
    versions = {(r["version"], r["build"], r["sha256"]) for r in entries}
    require(len(versions) == 1 and all(r["configuration"] == "release-check" for r in entries),
            "mixed versions, bootstraps or configurations")
    version, build, bootstrap = versions.pop()
    require(re.fullmatch(r"\d+\.\d+\.\d+", version) and re.fullmatch(r"[1-9]\d*", build),
            "invalid build metadata")
    abi = ["arm64-v8a", "armeabi-v7a", "x86_64"]
    require(by_name["android"]["abi"] == abi, "incomplete Android ABIs")
    catalogs = {digest(r["catalog_sha256"]) for r in entries}
    require(len(catalogs) == 1, "mixed language resources")
    apks = by_name["android"]["packages"]
    require(set(apks) == {"arm64", "armv7", "x64", "universal"} and
            len({digest(v) for v in apks.values()}) == 4, "incomplete split packages")
    floors = {"ios": "15.0", "tvos": "17.0", "desk": "15.0", "macos": "12.0", "macvpn": "12.0"}
    extensions = []
    for target, app in by_name.items():
        host = target.split("-")[0]
        if host in floors:
            require(app["minimum_os"] == floors[host], "minimum OS drift")
        if host in {"ios", "tvos", "macvpn"}:
            require(app["extension"] == app["bundle"] + ".PacketTunnel" and
                    app["extension_minimum_os"] == floors[host], "missing or mismatched tunnel")
            extensions.append(target)
    return dict(version=version, build=int(build), bootstrap_sha256=digest(bootstrap),
                catalog_sha256=catalogs.pop(), targets=sorted(expected), android_abi=abi,
                android_archives=sorted(apks), minimum_os=floors, extensions=sorted(extensions))


def verify_file(path, check):
    require(path.is_file() and not path.is_symlink() and
            path.stat().st_size == check["size"] > 0, "artifact size or path")
    h = hashlib.sha256()
    with path.open("rb") as source:
        for block in iter(lambda: source.read(1024 * 1024), b""):
            h.update(block)
    require(h.hexdigest() == check["sha256"], "artifact digest")


def inventory(args, checked):
    # Compare the exact inspected builds with the files left in both output
    # directories. Never include personal paths or raw logs in the report.
    inventory = json.loads(args.candidate.read_text())
    src = inventory["source"]
    services = json.loads(args.services.read_text())
    require(src["dirty"] is False and re.fullmatch("[a-f0-9]{40}|[a-f0-9]{64}", src["commit"]),
            "not a clean candidate")
    require(all(src[key] == services[key] for key in ("build", "configuration", "commit", "version"))
            and src["configuration"] == "unsigned-check" and src["build"] == str(checked["build"])
            and src["version"] == checked["version"] and src["catalog"] == checked["catalog_sha256"]
            and src["bootstrap"] == checked["bootstrap_sha256"], "mixed candidates")
    targets = inventory["targets"]
    require(sorted(targets) == checked["targets"], "uninspected targets")
    for entry in json.loads(args.packages.read_text()):
        name = entry["target"]
        folder = args.candidate.parent / name
        require(not folder.is_symlink(), "redirected target")
        manifest = json.loads((folder / "check.json").read_text())
        files = targets[name]
        require(manifest["source"] == src and manifest["inspection"] == entry and
                manifest["artifacts"] == files, "mixed package inspections")
        require({f.name for f in folder.iterdir()} == set(files) | {"check.json"},
                "inexact candidate inventory")
        if name == "android":
            require(set(files) == {"FastCat-" + key + ".apk" for key in checked["android_archives"]},
                    "missing APK")
            for arch, checksum in entry["packages"].items():
                require(files[f"FastCat-{arch}.apk"]["sha256"] == checksum, "APK differs")
        else:
            require(len(files) == 1, "extra package")
        for file, info in files.items():
            require(re.fullmatch(r"[A-Za-z0-9_-]+[.](apk|exe|deb|tar[.]gz)", file), "package name")
            verify_file(folder / file, info)
    names = {f"linux-{arch}/{binary}" for arch in ("amd64", "arm64") for binary in
             ("server", "worker", "edge", "agent", "fastcat", "fcp-config", "fcp-handoff", "fcp-tun")}
    require(set(services["artifacts"]) == names, "missing server or tool")
    for file, info in services["artifacts"].items():
        item = args.services.parent / file
        require(not item.parent.is_symlink(), "redirected service")
        verify_file(item, info)
    return dict(commit=src["commit"], signed_release=False, services=len(names),
                client_artifacts=sum(map(len, targets.values())))


def upgrade(folder):
    events = (folder / "origin.log").read_text().splitlines()
    steps = []
    for line in events:
        mark = re.search(r"served (revision [123]|isolated upgrade package)$", line)
        if mark and (not steps or steps[-1] != mark[1]):
            steps.append(mark[1])
    require(steps == ["revision 1", "isolated upgrade package", "revision 2", "revision 3"] and
            sum(line.endswith("served isolated upgrade package") for line in events) == 1,
            "missing update transitions or duplicate downloads")
    runs = re.findall(r"^PASS Android System update from ([0-9]+) to ([0-9]+)$",
                      (folder / "upgrade.log").read_text(), re.MULTILINE)
    require(len(runs) == 1 and int(runs[0][0]) + 1 == int(runs[0][1]), "no confirmed upgrade")
    return dict(environment="android-emulator", previous=int(runs[0][0]), installed=int(runs[0][1]),
                served_revisions=[1, 2, 3], package_requests=1)


def clients(folder):
    log = (folder / "config.log").read_text().splitlines()
    summary, builds = {}, set()
    for step in ("fresh", "resume"):
        hashes = set()
        for host in ("android", "iphonesimulator", "appletvsimulator", "macos", "linux", "windows"):
            line = (folder / f"{host}-{step}.txt").read_text().strip()
            prefix, sep, sha = line.partition(" oss=")
            require(sep, f"missing {host} {step} result")
            if host == "linux":
                require(prefix == f"PASS Linux GTK {step}", "Linux window result")
                require(any(row.startswith(f"PASS native {step} controls=") and
                            row.endswith("purchase=ok quic=ok proxy=ok upgrade=ok")
                            for row in log), "Linux UI flow")
            elif host == "windows":
                require(prefix == f"PASS windows controller {step} paid=1 devices=1",
                        "Windows controller result")
            else:
                build, _, result = prefix.partition(" ")
                require(re.fullmatch(r"[1-9]\d*", build), "invalid client test build")
                builds.add(int(build))
                support = " support=ok" if host == "android" else ""
                require(result == f"PASS {step} paid=1 devices=1 diagnose=ok{support} quic_echo=ok",
                        f"unexpected {host} {step} result")
            hashes.add(digest(sha))
        require(len(hashes) == 1, f"clients disagree at {step}")
        summary[step] = hashes.pop()
    require(len(builds) == 1 and summary["fresh"] != summary["resume"], "no change or mixed runs")
    markers = [f"PASS 6 targets fresh {summary['fresh']}",
               "PASS signed promotion by publisher, bytes identical",
               f"PASS 6 targets resume {summary['resume']}",
               "PASS same installed apps, automatic signed refresh before manual checks"]
    require([line for line in log if line in markers] == markers, "incomplete publisher test")
    return dict(build=builds.pop(), document_digests=summary, latency=["number", "icon"],
                coverage=["android-app", "ios-simulator", "tvos-simulator", "macos-app",
                          "linux-gtk-container", "windows-controller"])


def android_vpn(path):
    lines = path.read_text().splitlines()
    sequence = [s.split("fcp=")[1] for s in lines if s.startswith("INSTRUMENTATION_RESULT: fcp=")]
    up, down = "PASS DNS A AAAA TCP4 UDP4 TCP6 UDP6", "PASS no VPN"
    require(sequence == [down, up, up, down] and lines.count("INSTRUMENTATION_CODE: -1") == 4,
            "missing dual-stack check or disconnect")
    samples = [m.groups() for s in lines if (m := re.fullmatch(
        r"(\d+) PASS (fresh|resume) paid=1 devices=1 diagnose=ok support=ok quic_echo=ok oss=([0-9a-f]{64})", s))]
    require([row[1] for row in samples] == ["fresh", "resume"] and samples[0][0] == samples[1][0]
            and samples[0][2] != samples[1][2], "Android failed to apply new configuration")
    waits = [int(m[1]) for s in lines if (m := re.fullmatch(r"PASS background signed cache changed in (\d+)s", s))]
    require(len(waits) == 1 and 0 < waits[0] <= 365 and
            lines.count("PASS signed promotion by publisher, bytes identical") == 1 and
            "PASS Android OS VPN cross-UID flow and disconnect" in lines,
            "incomplete background VPN test")
    return dict(build=int(samples[0][0]), environment="emulator-test-routes",
                probes=up.split()[1:], background_change_seconds=waits[0], disconnected=True)


def desk(path):
    lines = path.read_text().splitlines()
    builds = [int(m[1]) for s in lines if (m := re.fullmatch(
        r"(\d+) PASS fresh paid=1 devices=1 diagnose=ok quic_echo=ok oss=[0-9a-f]{64}", s))]
    steps = ["ask", "claim", "allow", "inspect", "apply", "finish"]
    require(len(builds) == 1 and [s for s in lines if s.startswith("PASS ")]
            == ["PASS " + step for step in steps], "incomplete support exchange")
    return dict(build=builds[0], environment="ios-simulator", steps=steps)


def regression(path):
    lines = path.read_text().splitlines()
    require(lines and lines[-1] == "Stage 6 local checks passed" and not any(
        line.startswith(("--- FAIL:", "--- SKIP:", "FAIL\t")) for line in lines),
        "incomplete or failing run")
    require([s for s in lines if s.startswith("Stage ")] ==
            [f"Stage {n} local checks passed" for n in range(3, 7)], "stage sequence")
    tests = """
    WebAndQR ResourceBroker ResourceLifecycle StoreLifecycle Website Enrollment
    ScopedCouponBatch RefundAndReconcile RecoverAndChange MemberLifecycle RegistrationRace
    Authz TwoDevices DisconnectedExpiry AbandonedLease NoticeRecovery LineBilling DeploymentReview
    PathBindingRevision MemberRegistration SpoolAndPeriod QuotaAndRevocation ProofBindsBodyAndPath
    ManagedPaths Publication StaffRoles NamedManagerRecovery ChatDesk TerminalSupport LegacyConversationHandoff FormalDownloads
    """.split()
    counts = Counter(m[1] for line in lines if (m := re.match(r"^--- PASS: Test(\w+) ", line)))
    require(all(counts[test] == 2 for test in tests), "missing integration checks")
    require(all(counts[name] == 1 for name in ("CampaignVolume", "PrivateStack", "Commands",
            "SwitchGate", "SwitchExtensions", "OfflineChecks", "Rollback")), "incomplete handover")
    require(counts["PoolCapacityAndDrain"] == 3 and counts["IsolatedLinuxAdapter"] == 2,
            "incomplete network tests")
    require(sum("Peak:256 Acquired:258 Released:258 " in s for s in lines) == 3, "capacity leak")
    require(sum("single=1 explicit_all=40831 " in s and s.endswith("retry_duplicates=0")
                for s in lines) == 1, "incorrect audience")
    for marker in ("Linux offline signed install", "Chrome web enrollment", "two cutovers",
                   "authenticated backup", "isolated TUN DNS", "private stack:"):
        require(sum(s.startswith("PASS " + marker) for s in lines) == 1, "missing system checks")
    runs = [json.loads(s) for s in lines if s.startswith('{"scenario":')]
    require([r["scenario"] for r in runs] == ["rollback", "release"]
            and len({r["final"]["batch"] for r in runs}) == 2, "need two independent drills")
    results = []
    n = runs[0]["initial"]["accounts"]
    require(type(n) is int and 20 <= n <= 10000 and n % 20 == 0, "invalid cohort")
    for r, key in zip(runs, ["returned_accounts", "archived_accounts"]):
        a, b = r["initial"], r["final"]
        require(n == a["accounts"] == b["count"] == r[key]
                and r["open_at_each_wave"] == [n // 10, n // 2, n]
                and type(r["restored_tables"]) is int and r["restored_tables"] >= 58
                and r["rebound_devices"] == b["changed"] == 3, "incorrect restore or staged transfer")
        deltas = (b["balance"] - a["balance_cents"], b["commission"] - a["commission_cents"],
                  b["bytes"] - a["bytes"])
        require(r["wire_bytes"] == 9216 and r["rates_bp"] == [10000, 12501, 8000]
                and deltas == (-5040, -360, 9369), "unexpected accounting result")
        require(r["recipients"] == r["refunds"] == r["resolved"] == 3 and
                r["suspended"] == 1, "incomplete business checks")
        results.append(dict(scenario=r["scenario"], accounts=n, waves=r["open_at_each_wave"],
                            restored_tables=r["restored_tables"], rebound_devices=3,
                            balance_change_cents=deltas[0], commission_change_cents=deltas[1],
                            wire_bytes=r["wire_bytes"], rates_bp=r["rates_bp"], billed_bytes=deltas[2],
                            recipients=r["recipients"], refunds=r["refunds"], resolved=r["resolved"],
                            suspended=r["suspended"], **{key: n}))
    return dict(integration_tests=tests, runs_per_test=2, web="chrome", cutovers=results,
                pool=dict(repeats=3, peak=256, acquired=258, released=258), linux_tun_runs=2,
                campaign=dict(email=1, explicit_all=40831, duplicates=0), backup_check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for option in ("packages", "clients", "vpn", "desk", "gates", "candidate", "services", "upgrade"):
        parser.add_argument("--" + option, type=Path, required=True)
    args = parser.parse_args()
    result = {"scope": "local-only"}
    try:
        for label, check, source in (
            ("packages", packages, args.packages),
            ("clients", clients, args.clients),
            ("android_vpn", android_vpn, args.vpn),
            ("desk", desk, args.desk),
            ("regression", regression, args.gates),
            ("upgrade", upgrade, args.upgrade),
        ):
            result[label] = check(source)
        label = "inventory"
        result[label] = inventory(args, result["packages"])
    except (OSError, ValueError, TypeError, KeyError, IndexError, AttributeError):
        # Private paths and lab identities must not escape through errors.
        print(f"Invalid or incomplete {label} evidence", file=sys.stderr)
        return 1
    print(json.dumps(result, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
