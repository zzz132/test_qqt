"""Refresh attributed offline registration rules; never upload player IPs.

Run once daily outside the game process. Use --replace for an existing output;
the old bytes are retained by hash. A failed source keeps its original expiry.
"""
import argparse
import datetime as dt
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import sys
import urllib.request

MAX_BYTES = 8 * 1024 * 1024
REPO = Path(__file__).resolve().parent.parent


def fetch(url):
    request = urllib.request.Request(url, headers={"User-Agent": "QQTang-IP-Rules/1.0"})
    with urllib.request.urlopen(request, timeout=25) as response:
        if not response.url.startswith("https://"):
            raise ValueError("HTTPS source required")
        data = response.read(MAX_BYTES + 1)
    if len(data) > MAX_BYTES:
        raise ValueError("source exceeds size limit")
    return data


def refresh(previous, get=fetch, now=None):
    now = now or dt.datetime.now(dt.timezone.utc)
    stamp = lambda value: value.isoformat().replace("+00:00", "Z")
    old = {source["name"]: source for source in previous["sources"]}
    updated, errors = [], []
    try:
        commit = json.loads(get("https://api.github.com/repos/X4BNet/lists_vpn/commits/main"))["sha"]
        if not re.fullmatch(r"[0-9a-f]{40}", commit):
            raise ValueError("invalid X4B commit")
    except Exception as error:
        commit = None
        errors.append("X4B commit: " + str(error))
    for source in previous["sources"]:
        name = source["name"]
        try:
            if name == "tor-exits":
                url = "https://check.torproject.org/torbulkexitlist"
                raw = get(url)
                cidrs = [str(ipaddress.ip_network(ip.strip())) for ip in raw.decode("ascii").splitlines() if ip.strip()]
                attribution = "The Tor Project; public Tor exit-address list."
                valid = now + dt.timedelta(days=3)
            elif name in ("spamhaus-drop-v4", "spamhaus-drop-v6"):
                url = "https://www.spamhaus.org/drop/drop_" + name[-2:] + ".json"
                raw = get(url)
                rows = [json.loads(line) for line in raw.decode().splitlines() if line.strip()]
                meta = next(row for row in rows if row.get("type") == "metadata")
                cidrs = [row["cidr"] for row in rows if "cidr" in row]
                if meta["records"] != len(cidrs):
                    raise ValueError("DROP record count mismatch")
                attribution = json.dumps(meta, ensure_ascii=False)
                valid = min(now + dt.timedelta(days=3), dt.datetime.fromtimestamp(meta["timestamp"], dt.timezone.utc) + dt.timedelta(days=3))
            elif re.fullmatch(r"x4b-(vpn|datacenter)-ipv[46]", name):
                if commit is None:
                    raise ValueError("upstream commit unavailable")
                _, category, family = name.split("-")
                url = "https://raw.githubusercontent.com/X4BNet/lists_vpn/" + commit + "/output/" + category + "/" + family + ".txt"
                raw = get(url)
                cidrs = raw.decode("ascii").splitlines()
                attribution = "Copyright (c) 2024 X4B (Mathew Heard); MIT. Upstream commit " + commit
                valid = now + dt.timedelta(days=30)
            else:
                raise ValueError("unsupported source; explicit review needed")
            networks = sorted(set(ipaddress.ip_network(c.strip(), strict=True) for c in cidrs), key=lambda n: (n.version, int(n.network_address), n.prefixlen))
            if not networks or len(networks) > 200000 or any(n.prefixlen == 0 for n in networks) or valid <= now:
                raise ValueError("empty, oversized, invalid or expired source")
            updated.append(dict(source, url=url, sha256=hashlib.sha256(raw).hexdigest(), fetched_at=stamp(now), valid_until=stamp(valid), attribution=attribution, cidrs=[str(n) for n in networks]))
        except Exception as error:
            errors.append(name + ": " + str(error))
            updated.append(old[name])
    if sum(len(source["cidrs"]) for source in updated) > 200000:
        raise ValueError("too many prefixes")
    return dict(version=1, generated_at=stamp(now), sources=updated), errors


def publish(path, document, replace):
    raw = (json.dumps(document, ensure_ascii=False, indent=2) + "\n").encode("utf-8")
    if len(raw) > MAX_BYTES:
        raise ValueError("snapshot exceeds size limit")
    path = path.resolve()
    path.parent.mkdir(parents=True, exist_ok=True)
    lock = path.with_name(path.name + ".updating")
    with lock.open("xb") as handle:
        handle.write(str(os.getpid()).encode("ascii"))
    temporary = path.with_name(path.name + ".new-" + str(os.getpid()))
    try:
        if path.exists():
            if not replace:
                raise ValueError("output exists; use --replace to retain a backup and update")
            old = path.read_bytes()
            backup = path.with_name(path.name + ".backup-" + hashlib.sha256(old).hexdigest())
            if not backup.exists():
                with backup.open("xb") as handle:
                    handle.write(old)
            elif backup.read_bytes() != old:
                raise ValueError("backup hash/content mismatch")
        with temporary.open("xb") as handle:
            handle.write(raw)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temporary, path)
    finally:
        if temporary.exists():
            temporary.unlink()
        lock.unlink()
    return hashlib.sha256(raw).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--replace", action="store_true")
    args = parser.parse_args()
    seed = args.output if args.output.exists() else REPO / "internal/server/registrationip/default-rules.json"
    previous = json.loads(seed.read_text(encoding="utf-8"))
    # Respect upstream rate limits even when an operator reruns the command.
    generated = dt.datetime.fromisoformat(previous["generated_at"].replace("Z", "+00:00"))
    if args.output.exists() and dt.datetime.now(dt.timezone.utc) - generated < dt.timedelta(hours=24):
        raise SystemExit("snapshot was refreshed within 24 hours; no download performed")
    result, errors = refresh(previous)
    digest = publish(args.output, result, args.replace)
    print(json.dumps(dict(output=str(args.output.resolve()), sha256=digest, errors=errors), ensure_ascii=False))
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
