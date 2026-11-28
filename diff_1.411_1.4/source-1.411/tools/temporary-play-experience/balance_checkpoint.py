"""Save one named, transaction-consistent snapshot of both balances for every player."""
import hashlib
import json
import os
import sqlite3
import sys
import tempfile
import uuid
from contextlib import closing
from pathlib import Path

SCHEMA = "qqt-temp-play-xp-balances-v1"


def sha256(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()

def baseline_identity(directory, source, campaign):
    path = directory / "baseline.sqlite"
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db:
        meta = {k: json.loads(v) for k, v in db.execute("SELECT key,value FROM meta")}
    stat = source.stat()
    if (meta.get("schema") != "qqt-temp-play-xp-baseline-v1" or meta.get("state") != "ready"
            or meta.get("campaign_id") != campaign or meta.get("source_path") != os.path.normcase(str(source))
            or meta.get("source_identity") != [stat.st_dev, stat.st_ino]):
        raise ValueError("CAMPAIGN_SOURCE_MISMATCH")
    digest = sha256(path)
    envelope = directory / "baseline-ready.json"
    if envelope.exists():
        receipt = json.loads(envelope.read_text(encoding="utf-8-sig"))
        if (receipt.get("campaign_id") != campaign or receipt.get("state") != "ready"
                or receipt.get("baseline_sha256") != digest):
            raise ValueError("BASELINE_CHANGED")
    return digest


def capture(source, directory, campaign, checkpoint):
    source = Path(source).resolve(strict=True)
    directory = Path(directory).resolve(strict=True)
    if str(uuid.UUID(checkpoint)) != checkpoint or str(uuid.UUID(campaign)) != campaign:
        raise ValueError("INVALID_ID")
    baseline_hash = baseline_identity(directory, source, campaign)
    target = directory / ("all-player-balances-" + checkpoint + ".sqlite")
    if target.exists():
        return checked(target, campaign, checkpoint, baseline_hash)
    if (directory / "close.sqlite").exists():
        raise ValueError("CAMPAIGN_ALREADY_CLOSED")

    fd, name = tempfile.mkstemp(dir=directory, prefix=".building-balances-", suffix=".sqlite")
    os.close(fd)
    temp = Path(name)
    try:
        with closing(sqlite3.connect(source.as_uri() + "?mode=ro", uri=True, timeout=5)) as src, \
             closing(sqlite3.connect(temp)) as dst:
            src.execute("PRAGMA query_only=ON")
            src.execute("BEGIN")
            stamp, count = src.execute(
                "SELECT strftime('%Y-%m-%dT%H:%M:%fZ','now'), count(*) FROM local_players"
            ).fetchone()
            if count <= 0:
                raise ValueError("EMPTY_PLAYER_DATABASE")
            dst.executescript("""
                PRAGMA journal_mode=DELETE;
                PRAGMA synchronous=FULL;
                CREATE TABLE balances(uin INTEGER PRIMARY KEY, competitive_xp INTEGER, adventure_courage INTEGER);
                CREATE TABLE metadata(value TEXT NOT NULL);
                BEGIN;
            """)
            rows = src.execute("""
                SELECT uin, json_type(profile_json,'$.game_info.points'), json_extract(profile_json,'$.game_info.points'),
                       json_type(profile_json,'$.game_info.extended_points'), json_extract(profile_json,'$.game_info.extended_points')
                FROM local_players ORDER BY uin
            """)
            for uin, pkind, points, akind, courage in rows:
                if type(uin) is not int or uin <= 0 or pkind not in (None, "null", "integer") or akind not in (None, "null", "integer"):
                    raise ValueError("UNEXPECTED_PLAYER_BALANCE_TYPE")
                dst.execute("INSERT INTO balances VALUES(?,?,?)", (uin, points, courage))
            src.rollback()
            n, p_known, a_known, p_sum, a_sum = aggregate(dst)
            if n != count:
                raise ValueError("INCOMPLETE_SNAPSHOT")
            meta = dict(schema=SCHEMA, campaign_id=campaign, checkpoint_id=checkpoint,
                        snapshot_utc=stamp, baseline_sha256=baseline_hash, players=n,
                        competitive_known=p_known, adventure_known=a_known,
                        competitive_total=p_sum, adventure_total=a_sum)
            dst.execute("INSERT INTO metadata VALUES(?)", (json.dumps(meta, separators=(",", ":")),))
            dst.commit()
        checked(temp, campaign, checkpoint, baseline_hash)
        try:
            os.link(temp, target)
        except FileExistsError:
            pass  # A concurrent retry published the same named request.
        return checked(target, campaign, checkpoint, baseline_hash)
    finally:
        temp.unlink(missing_ok=True)
        Path(name + "-journal").unlink(missing_ok=True)


def aggregate(db):
    return db.execute("""
        SELECT count(*),count(competitive_xp),count(adventure_courage),
               coalesce(sum(competitive_xp),0),coalesce(sum(adventure_courage),0) FROM balances
    """).fetchone()


def checked(path, campaign, checkpoint, baseline_hash):
    with closing(sqlite3.connect(path.resolve().as_uri() + "?mode=ro", uri=True)) as db:
        if db.execute("PRAGMA quick_check").fetchall() != [("ok",)]:
            raise ValueError("INVALID_SNAPSHOT")
        (row,) = db.execute("SELECT value FROM metadata").fetchall()
        result = json.loads(row[0])
        if (result.get("schema"), result.get("campaign_id"), result.get("checkpoint_id"),
                result.get("baseline_sha256")) != (SCHEMA, campaign, checkpoint, baseline_hash):
            raise ValueError("SNAPSHOT_IDENTITY_MISMATCH")
        fields = ("players", "competitive_known", "adventure_known", "competitive_total", "adventure_total")
        if tuple(result[k] for k in fields) != aggregate(db):
            raise ValueError("SNAPSHOT_TOTALS_MISMATCH")
    return {**result, "artifact": path.name, "sha256": sha256(path)}


if __name__ == "__main__":
    import argparse
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("source", "dir", "campaign-id", "checkpoint-id"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args()
    try:
        result = capture(args.source, args.dir, args.campaign_id, args.checkpoint_id)
        print(json.dumps(result, separators=(",", ":")))
    except (ValueError, KeyError, OSError, sqlite3.Error) as exc:
        safe_code = str(exc) if type(exc) is ValueError and str(exc).isupper() and str(exc).replace("_", "").isalpha() else type(exc).__name__
        print(json.dumps({"status": "error", "code": safe_code}))
        sys.exit(2)
