"""Read-only temporary-server XP accounting; never credits 45.

baseline/preview/close --source file:///C:/server/players.sqlite?mode=ro --dir DIR
The readiness envelope chooses positive_net_balance_growth automatically; an
explicit --basis net-growth can opt in when no policy is set. The legacy default
counts new receipt awards. Each currency is separately doubled. Local artifacts
contain private player details. A close is immutable and has stable claim IDs.
"""
import argparse
import contextlib
import ctypes
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import sqlite3
import sys
import tempfile
import urllib.parse
import urllib.request
import uuid

SCHEMA = 'qqt-temp-play-xp-baseline-v1'
CLOSE_SCHEMA = 'qqt-temp-play-xp-accounting-v1'
NET_BASIS = 'positive_net_balance_growth'
RECEIPT_BASIS = 'positive_new_receipt_awards'
KEYS = ('run_nonce', 'game_id', 'uin')
TABLES = {'competitive_settlement_receipts': ('run_nonce', 'game_id', 'uin', 'payload'),
          'adventure_reward_ledger': KEYS + ('finalized', 'voided', 'awarded_experience',
              'deducted_experience', 'deducted_courage'),
          'local_players': ('uin', 'profile_json')}
I64 = (1 << 63) - 1


class AccountingError(Exception):
    """A public error code, deliberately without source data or account IDs."""


def require(ok, code):
    if not ok:
        raise AccountingError(code)


def utc():
    return dt.datetime.now(dt.timezone.utc).isoformat(timespec='microseconds')


def integer(value, low=0, high=I64):
    require(type(value) is int and low <= value <= high, 'INVALID_INTEGER_AMOUNT_OR_KEY')
    return value


def json_object(text):
    require(type(text) is str and bool(text), 'INVALID_JSON_STRUCTURE')
    try:
        def pairs(items):
            result = {}
            for key, value in items:
                require(key not in result, 'DUPLICATE_JSON_KEY')
                result[key] = value
            return result
        result = json.loads(text, object_pairs_hook=pairs,
                            parse_constant=lambda _: (_ for _ in ()).throw(
                                AccountingError('NONFINITE_JSON_NUMBER')))
    except (ValueError, TypeError):
        raise AccountingError('INVALID_JSON_STRUCTURE') from None
    require(type(result) is dict, 'INVALID_JSON_STRUCTURE')
    return result


def file_hash(path):
    h = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b''):
            h.update(chunk)
    return h.hexdigest()


def source_location(uri):
    parsed = urllib.parse.urlsplit(uri)
    query = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
    require(parsed.scheme == 'file' and query.get('mode') == ['ro'] and
            not parsed.fragment and set(query) == {'mode'}, 'SOURCE_MUST_BE_READ_ONLY_FILE_URI')
    require(parsed.netloc in ('', 'localhost'), 'SOURCE_MUST_BE_LOCAL')
    raw = Path(urllib.request.url2pathname(parsed.path))
    require(raw.is_absolute() and not raw.is_symlink(), 'SOURCE_NOT_ABSOLUTE_OR_SYMLINK')
    # A retry may return an already frozen artifact after the source is offline.
    path = raw.resolve(strict=False)
    canonical = os.path.normcase(str(path))
    return path, canonical


def private_dir(path, source_path, canonical, campaign_id, command):
    path = Path(path).absolute()
    require(not path.is_symlink(), 'PRIVATE_DIRECTORY_SYMLINK')
    path = path.resolve(strict=False)
    require(path != Path(path.anchor) and path != source_path.parent
            and path not in source_path.parents, 'UNSAFE_ARTIFACT_DIRECTORY')
    existed = path.exists()
    marker = path / '.exp180-owner.json'
    if existed:
        require(path.is_dir() and marker.is_file() and not marker.is_symlink(),
                'EXISTING_DIRECTORY_NOT_OWNED_BY_CAMPAIGN')
        owner = json_object(marker.read_text(encoding='utf-8'))
        require(owner.get('schema') == 'qqt-temp-play-xp-directory-v1'
                and owner.get('source_path') == canonical
                and owner.get('directory_path') == os.path.normcase(str(path.resolve())),
                'CAMPAIGN_DIRECTORY_OWNER_MISMATCH')
        require(not campaign_id or owner.get('campaign_id') == campaign_id, 'CAMPAIGN_ID_MISMATCH')
        uuid.UUID(owner['campaign_id'])
        return path, owner['campaign_id']  # never change an existing directory ACL
    require(command == 'baseline', 'BASELINE_DIRECTORY_MISSING')
    # mkdir without exist_ok prevents a racing unrelated directory being adopted.
    path.mkdir(mode=0o700, parents=True)
    require(path.is_dir(), 'PRIVATE_DIRECTORY_REQUIRED')
    if os.name == 'nt':
        # Protected DACL: SYSTEM and the file owner only, inherited by children.
        # OW is Windows' OWNER RIGHTS SID; no external command or dependency.
        adv = ctypes.WinDLL('advapi32', use_last_error=True)
        kernel = ctypes.WinDLL('kernel32', use_last_error=True)
        convert = adv.ConvertStringSecurityDescriptorToSecurityDescriptorW
        convert.argtypes = [ctypes.c_wchar_p, ctypes.c_uint32,
                            ctypes.POINTER(ctypes.c_void_p), ctypes.c_void_p]
        convert.restype = ctypes.c_int
        set_security = adv.SetFileSecurityW
        set_security.argtypes = [ctypes.c_wchar_p, ctypes.c_uint32, ctypes.c_void_p]
        set_security.restype = ctypes.c_int
        kernel.LocalFree.argtypes = [ctypes.c_void_p]
        kernel.LocalFree.restype = ctypes.c_void_p
        descriptor = ctypes.c_void_p()
        require(convert('D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;OW)', 1,
                        ctypes.byref(descriptor), None), 'PRIVATE_ACL_CREATE_FAILED')
        try:
            require(set_security(str(path), 0x80000004, descriptor), 'PRIVATE_ACL_SET_FAILED')
        finally:
            kernel.LocalFree(descriptor)
    else:
        path.chmod(0o700)
        require(path.stat().st_uid == os.getuid(), 'PRIVATE_DIRECTORY_OWNER_MISMATCH')
    campaign_id = campaign_id or str(uuid.uuid4())
    owner = {'schema': 'qqt-temp-play-xp-directory-v1', 'source_path': canonical,
             'directory_path': os.path.normcase(str(path.resolve())), 'campaign_id': campaign_id}
    with open(marker, 'x', encoding='utf-8') as stream:
        json.dump(owner, stream, separators=(',', ':'))
        stream.flush()
        os.fsync(stream.fileno())
    return path, campaign_id


@contextlib.contextmanager
def readonly(uri):
    db = sqlite3.connect(uri, uri=True, timeout=30)
    try:
        db.execute('PRAGMA query_only=ON')
        db.execute('BEGIN')
        yield db
    finally:
        db.rollback()
        db.close()


def local_uri(path):
    return Path(path).resolve().as_uri() + '?mode=ro'


def source_schema(db):
    result = {}
    for table, required in TABLES.items():
        require(db.execute('SELECT 1 FROM sqlite_master WHERE type=? AND name=?',
                           ('table', table)).fetchone(), 'SOURCE_TABLE_MISSING')
        columns = db.execute('PRAGMA main.table_info(' + table + ')').fetchall()
        require(set(required) <= {r[1] for r in columns}, 'SOURCE_COLUMNS_MISSING')
        pk = tuple(r[1] for r in sorted(columns, key=lambda r: r[5]) if r[5])
        require(pk == (('uin',) if table == 'local_players' else KEYS), 'SOURCE_PRIMARY_KEY_MISMATCH')
        result[table] = columns
    encoded = json.dumps(result, separators=(',', ':'), sort_keys=True).encode()
    return hashlib.sha256(encoded).hexdigest()


def key(row):
    nonce, game, uin = row
    require(type(nonce) is str and len(nonce) == 32, 'INVALID_RECEIPT_NONCE')
    integer(game, 1, (1 << 32) - 1)
    integer(uin, 1, (1 << 32) - 1)
    return nonce, game, uin


def historical_key(row):
    # Legacy nonces were not uniformly 32 characters. Preserve the complete
    # source text, rather than inventing an identity from rowid or timestamps.
    nonce, game, uin = row
    require(type(nonce) is str and type(game) is int and type(uin) is int,
            'INVALID_HISTORICAL_RECEIPT_KEY')
    return nonce, game, uin


def new_local(path):
    db = sqlite3.connect(path)
    db.execute('PRAGMA journal_mode=DELETE')
    db.execute('PRAGMA synchronous=FULL')
    db.execute('CREATE TABLE meta(key TEXT PRIMARY KEY,value TEXT NOT NULL) WITHOUT ROWID')
    return db


def set_meta(db, data):
    db.executemany('INSERT INTO meta VALUES(?,?)',
                   ((k, json.dumps(v, ensure_ascii=False, separators=(',', ':')))
                    for k, v in data.items()))


def get_meta(db):
    return {k: json.loads(v) for k, v in db.execute('SELECT key,value FROM meta')}


def publish(tmp, destination):
    # Hard-link creation is atomic and refuses an existing destination on both
    # Windows and POSIX. Both files are deliberately on the same volume.
    with open(tmp, 'r+b') as stream:
        os.fsync(stream.fileno())
    try:
        os.link(tmp, destination)
    except FileExistsError:
        raise AccountingError('ARTIFACT_ALREADY_PUBLISHED') from None
    Path(tmp).unlink()


@contextlib.contextmanager
def staging(directory):
    fd, tmp = tempfile.mkstemp(prefix='.xp-building-', suffix='.sqlite', dir=directory)
    os.close(fd)
    try:
        yield Path(tmp)
    finally:
        for name in (tmp, tmp + '-journal'):
            try:
                Path(name).unlink()
            except FileNotFoundError:
                pass


def validate_artifact(path, schema):
    require(path.is_file() and not path.is_symlink(), 'ARTIFACT_MISSING_OR_SYMLINK')
    with readonly(local_uri(path)) as db:
        require(db.execute('PRAGMA quick_check').fetchone() == ('ok',), 'ARTIFACT_INTEGRITY_ERROR')
        meta = get_meta(db)
        require(meta.get('schema') == schema and meta.get('state') == 'ready', 'ARTIFACT_SCHEMA_OR_STATE')
    return meta


def effective_basis(envelope, requested=None):
    configured = envelope.get('settlement_basis')
    if 'settlement_basis' in envelope:
        require(configured in (NET_BASIS, RECEIPT_BASIS), 'INVALID_SETTLEMENT_BASIS')
    if requested == 'net-growth':
        require(configured in (None, NET_BASIS), 'SETTLEMENT_BASIS_CONFLICT')
        return NET_BASIS
    if requested == 'receipts':
        require(configured in (None, RECEIPT_BASIS), 'SETTLEMENT_BASIS_CONFLICT')
        return RECEIPT_BASIS
    # Old readiness envelopes had no basis. Preserve their receipt policy.
    return NET_BASIS if configured == NET_BASIS else RECEIPT_BASIS


def check_baseline(directory, canonical, requested_id=None, requested_basis=None):
    path = directory / 'baseline.sqlite'
    meta = validate_artifact(path, SCHEMA)
    require(meta['source_path'] == canonical, 'SOURCE_PATH_CHANGED')
    require(not requested_id or requested_id == meta['campaign_id'], 'CAMPAIGN_ID_MISMATCH')
    ready = directory / 'baseline-ready.json'
    envelope = json_object(ready.read_text(encoding='utf-8')) if ready.exists() else {}
    basis = effective_basis(envelope, requested_basis)
    # Net accounting validates only the opening balance snapshot. Its source
    # accounting must not depend on the existence or contents of event tables.
    with readonly(local_uri(path)) as db:
        tables = ('opening_players',) if basis == NET_BASIS else (
            'competitive_keys', 'adventure_keys', 'adventure_committed_keys', 'opening_players')
        for table in tables:
            h, count = hashlib.sha256(), 0
            columns = 'uin,points,extended_points' if table == 'opening_players' else 'run_nonce,game_id,uin'
            order = 'uin' if table == 'opening_players' else 'run_nonce,game_id,uin'
            for row in db.execute('SELECT ' + columns + ' FROM ' + table + ' ORDER BY ' + order):
                h.update((json.dumps(row, separators=(',', ':')) + '\n').encode())
                count += 1
            require(count == meta['counts'][table] and h.hexdigest() == meta['key_hashes'][table],
                    'BASELINE_EXCLUSION_SET_CHANGED')
    digest = file_hash(path)
    if envelope:
        require(envelope.get('schema') == SCHEMA and envelope.get('state') == 'ready'
                and envelope.get('baseline_sha256') == digest,
                'BASELINE_READY_ENVELOPE_MISMATCH')
        require('campaign_id' not in envelope or envelope['campaign_id'] == meta['campaign_id'],
                'BASELINE_READY_CAMPAIGN_MISMATCH')
    meta['effective_settlement_basis'] = basis
    return meta, digest


def baseline(uri, directory, source_path, canonical, include_balances=False, campaign_id=None):
    if (directory / 'baseline.sqlite').exists():
        meta, digest = check_baseline(directory, canonical, campaign_id)
        return {'status': 'baseline_reused', 'campaign_id': meta['campaign_id'],
                'baseline_sha256': digest, 'snapshot_utc': meta['snapshot_utc'],
                'counts': meta['counts'], 'source_fingerprint': meta['source_fingerprint']}
    campaign_id = campaign_id or str(uuid.uuid4())
    require(source_path.is_file(), 'SOURCE_NOT_REGULAR_FILE')
    with staging(directory) as tmp, readonly(uri) as src:
        stamp = utc()
        schema_hash = source_schema(src)  # establishes the one source snapshot
        stat = source_path.stat()
        out = new_local(tmp)
        try:
            for name in ('competitive_keys', 'adventure_keys'):
                out.execute('CREATE TABLE ' + name + '(run_nonce TEXT NOT NULL,game_id INTEGER NOT NULL,'
                            'uin INTEGER NOT NULL,PRIMARY KEY(run_nonce,game_id,uin)) WITHOUT ROWID')
            out.execute('CREATE TABLE adventure_committed_keys(run_nonce TEXT NOT NULL,game_id INTEGER NOT NULL,'
                        'uin INTEGER NOT NULL,PRIMARY KEY(run_nonce,game_id,uin)) WITHOUT ROWID')
            out.execute('CREATE TABLE opening_players(uin INTEGER PRIMARY KEY,points INTEGER,extended_points INTEGER)')
            counts, key_hashes = {}, {}
            for table, dest in [('competitive_settlement_receipts', 'competitive_keys'),
                                ('adventure_reward_ledger', 'adventure_keys')]:
                h, count = hashlib.sha256(), 0
                for row in src.execute('SELECT run_nonce,game_id,uin FROM ' + table + ' ORDER BY run_nonce,game_id,uin'):
                    row = historical_key(row)
                    out.execute('INSERT INTO ' + dest + ' VALUES(?,?,?)', row)
                    h.update((json.dumps(row, separators=(',', ':')) + '\n').encode())
                    count += 1
                counts[dest], key_hashes[dest] = count, h.hexdigest()
            h, count = hashlib.sha256(), 0
            for row in src.execute('SELECT run_nonce,game_id,uin FROM adventure_reward_ledger '
                                   'WHERE finalized=1 ORDER BY run_nonce,game_id,uin'):
                row = historical_key(row)
                out.execute('INSERT INTO adventure_committed_keys VALUES(?,?,?)', row)
                h.update((json.dumps(row, separators=(',', ':')) + '\n').encode())
                count += 1
            counts['adventure_committed_keys'], key_hashes['adventure_committed_keys'] = count, h.hexdigest()
            query = ("SELECT uin,json_extract(profile_json,'$.game_info.points'),"
                     "json_extract(profile_json,'$.game_info.extended_points'),"
                     "json_type(profile_json,'$.game_info.points'),"
                     "json_type(profile_json,'$.game_info.extended_points') FROM local_players ORDER BY uin" if include_balances
                     else 'SELECT uin FROM local_players ORDER BY uin')
            count, h = 0, hashlib.sha256()
            for row in src.execute(query):
                uin, points, extended = integer(row[0], 1, (1 << 32) - 1), None, None
                if include_balances:
                    require(row[3] in (None, 'null', 'integer') and row[4] in (None, 'null', 'integer'),
                            'INVALID_OPENING_BALANCE_TYPE')
                    points = integer(row[1], 0, (1 << 32) - 1) if row[1] is not None else None
                    extended = integer(row[2], -I64 - 1) if row[2] is not None else None
                out.execute('INSERT INTO opening_players VALUES(?,?,?)', (uin, points, extended))
                h.update((json.dumps((uin, points, extended), separators=(',', ':')) + '\n').encode())
                count += 1
            counts['opening_players'] = count
            key_hashes['opening_players'] = h.hexdigest()
            # An empty source cannot be declared a production baseline by accident.
            require(count > 0, 'EMPTY_SOURCE_PLAYERS')
            fingerprint = hashlib.sha256(json.dumps({'schema': schema_hash,
                'counts': counts, 'key_hashes': key_hashes}, sort_keys=True).encode()).hexdigest()
            meta = {'schema': SCHEMA, 'state': 'ready', 'campaign_id': campaign_id,
                'source_path': canonical, 'source_identity': [stat.st_dev, stat.st_ino],
                'source_schema_sha256': schema_hash, 'source_fingerprint': fingerprint,
                'snapshot_utc': stamp, 'counts': counts, 'key_hashes': key_hashes,
                'include_balances': include_balances, 'multiplier': 2}
            set_meta(out, meta)
            out.commit()
        finally:
            out.close()
        publish(tmp, directory / 'baseline.sqlite')
    return {'status': 'baseline_created', 'campaign_id': campaign_id,
            'baseline_sha256': file_hash(directory / 'baseline.sqlite'),
            'snapshot_utc': stamp, 'counts': counts, 'source_fingerprint': fingerprint}


def assert_continuity(src, baseline_meta, source_path):
    stat = source_path.stat()
    require([stat.st_dev, stat.st_ino] == baseline_meta['source_identity'], 'SOURCE_FILE_IDENTITY_CHANGED')
    require(source_schema(src) == baseline_meta['source_schema_sha256'], 'SOURCE_SCHEMA_CHANGED')
    require(src.execute('SELECT 1 FROM main.local_players LIMIT 1').fetchone(), 'SOURCE_PLAYERS_BECAME_EMPTY')
    # All opening keys must remain present. Counts/max(rowid)/timestamps alone
    # cannot detect a restored, truncated, or accidentally replaced database.
    for table, old in [('competitive_settlement_receipts', 'competitive_keys'),
                       ('adventure_reward_ledger', 'adventure_committed_keys')]:
        missing = src.execute('SELECT 1 FROM base.' + old + ' b WHERE EXISTS '
            '(SELECT 1 FROM main.local_players p WHERE p.uin=b.uin) AND NOT EXISTS '
            '(SELECT 1 FROM main.' + table + ' s WHERE s.run_nonce=b.run_nonce '
            'AND s.game_id=b.game_id AND s.uin=b.uin) LIMIT 1').fetchone()
        require(missing is None, 'BASELINE_KEYS_MISSING_FROM_SOURCE')


def net_balance_growth(opening, closing, new_uin, missing_uin):
    """Return independently calculable positive deltas, plus review reasons."""
    reasons, growth = [], []
    for index, name in enumerate(('points', 'extended_points')):
        start, end = opening[index], closing[index]
        low = 0 if index == 0 else -I64 - 1
        # Net accounting audits the stored integer balances, not a replay of
        # game award limits; either currency can require overflow review.
        high = I64
        start_ok = type(start) is int and low <= start <= high
        end_ok = type(end) is int and low <= end <= high
        if not start_ok:
            reasons.append('opening_' + name + '_unknown')
        if not end_ok:
            reasons.append('closing_' + name + '_unknown')
        amount = max(0, end - start) if start_ok and end_ok else None
        if amount is not None and amount * 2 > I64:
            reasons.append(('competitive' if index == 0 else 'adventure') + '_growth_overflow')
            amount = None
        growth.append(amount)
    if new_uin:
        reasons.append('new_uin_zero_opening_provisional')
    if missing_uin:
        reasons.append('opening_uin_missing_at_close')
    return growth, reasons


def reconcile_net(uri, directory, source_path, canonical, command, base, digest):
    require(base.get('include_balances') is True, 'NET_GROWTH_REQUIRES_OPENING_BALANCES')
    stat = source_path.stat()
    require([stat.st_dev, stat.st_ino] == base['source_identity'], 'SOURCE_FILE_IDENTITY_CHANGED')
    with staging(directory) as tmp, readonly(uri) as src:
        src.execute('ATTACH DATABASE ? AS base', (local_uri(directory / 'baseline.sqlite'),))
        cutoff = utc()
        # First main-database read establishes the consistent source snapshot.
        columns = src.execute('PRAGMA main.table_info(local_players)').fetchall()
        require({'uin', 'profile_json'} <= {r[1] for r in columns}, 'SOURCE_COLUMNS_MISSING')
        pk = tuple(r[1] for r in sorted(columns, key=lambda r: r[5]) if r[5])
        require(pk == ('uin',), 'SOURCE_PRIMARY_KEY_MISMATCH')
        require(src.execute("SELECT 1 FROM main.sqlite_master WHERE name='local_players' AND type='table'")
                .fetchone(), 'SOURCE_TABLE_MISSING')
        # Only the two numeric fields cross SQLite's boundary, never profile_json.
        fields = []
        for field in ('points', 'extended_points'):
            fields.append("CASE WHEN json_valid(profile_json) THEN CASE WHEN "
                "json_type(profile_json,'$.game_info." + field + "')='integer' THEN "
                "json_extract(profile_json,'$.game_info." + field + "') END END")
        current = {}
        for uin, points, extended in src.execute('SELECT uin,' + ','.join(fields) +
                                                ' FROM main.local_players ORDER BY uin'):
            integer(uin, 1, (1 << 32) - 1)
            current[uin] = (points if type(points) is int else None,
                            extended if type(extended) is int else None)
        require(current, 'SOURCE_PLAYERS_BECAME_EMPTY')
        opening = dict((uin, (points, extended)) for uin, points, extended in
            src.execute('SELECT uin,points,extended_points FROM base.opening_players'))
        out = new_local(tmp)
        try:
            out.execute('CREATE TABLE account_audit('
                'uin INTEGER PRIMARY KEY,campaign_id TEXT NOT NULL,claim_id TEXT UNIQUE NOT NULL,'
                'opening_points INTEGER,opening_extended_points INTEGER,'
                'closing_points INTEGER,closing_extended_points INTEGER,'
                'competitive_net_growth INTEGER,adventure_net_growth INTEGER,'
                'competitive_x2 INTEGER,adventure_x2 INTEGER,'
                'new_uin INTEGER NOT NULL,missing_uin INTEGER NOT NULL,'
                'needs_identity_review INTEGER NOT NULL,review_reason TEXT NOT NULL)')
            # Keep the existing claims interface; each earned column now means
            # positive net balance growth, explicitly identified in artifact meta.
            out.execute('CREATE TABLE claims(uin INTEGER PRIMARY KEY,claim_id TEXT UNIQUE NOT NULL,'
                'competitive_earned INTEGER,adventure_earned INTEGER,'
                'competitive_x2 INTEGER,adventure_x2 INTEGER,'
                'penalty_experience INTEGER NOT NULL,penalty_courage INTEGER NOT NULL,'
                'new_uin INTEGER NOT NULL,needs_identity_review INTEGER NOT NULL)')
            summary = dict.fromkeys(('competitive_earned', 'adventure_earned',
                'competitive_x2', 'adventure_x2', 'players_to_claim', 'checked_players',
                'matched_players', 'new_uins', 'missing_opening_players', 'review_players',
                'unknown_competitive_balances', 'unknown_adventure_balances'), 0)
            summary.update(opening_players=len(opening), closing_players=len(current))
            namespace = uuid.UUID(base['campaign_id'])
            snapshot_hash = hashlib.sha256((digest + NET_BASIS).encode())
            for uin in sorted(set(opening) | set(current)):
                is_new, missing = uin not in opening, uin not in current
                before = (0, 0) if is_new else opening[uin]
                after = current.get(uin, (None, None))
                growth, reasons = net_balance_growth(before, after, is_new, missing)
                c, a = growth
                cx, ax = (c * 2 if c is not None else None), (a * 2 if a is not None else None)
                claim = str(uuid.uuid5(namespace, str(uin)))
                row = (uin, base['campaign_id'], claim, *before, *after, c, a, cx, ax,
                       int(is_new), int(missing), int(bool(reasons)), ';'.join(reasons))
                out.execute('INSERT INTO account_audit VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)', row)
                snapshot_hash.update((json.dumps(row, separators=(',', ':')) + '\n').encode())
                # Unknown fields remain NULL in the audit. A partial claim only
                # includes independently known amounts and is marked for review.
                if (c or 0) > 0 or (a or 0) > 0:
                    out.execute('INSERT INTO claims VALUES(?,?,?,?,?,?,?,?,?,?)',
                        (uin, claim, c, a, cx, ax,
                         0, 0, int(is_new), int(bool(reasons))))
                    summary['players_to_claim'] += 1
                for field, value in (('competitive_earned', c), ('adventure_earned', a),
                                     ('competitive_x2', cx), ('adventure_x2', ax)):
                    if value is not None:
                        summary[field] += value
                summary['checked_players'] += 1
                summary['matched_players'] += not is_new and not missing
                summary['new_uins'] += is_new
                summary['missing_opening_players'] += missing
                summary['review_players'] += bool(reasons)
                summary['unknown_competitive_balances'] += c is None
                summary['unknown_adventure_balances'] += a is None
            meta = {'schema': CLOSE_SCHEMA, 'state': 'ready', 'kind': command,
                'campaign_id': base['campaign_id'], 'baseline_sha256': digest,
                'source_path': canonical, 'source_identity': base['source_identity'],
                'source_fingerprint': base['source_fingerprint'],
                'snapshot_fingerprint': snapshot_hash.hexdigest(), 'cutoff_utc': cutoff,
                'summary': summary, 'multiplier': 2, 'settlement_basis': NET_BASIS,
                'policy': 'per-account max(0,closing-opening) separately x2; all balance '
                    'sources included; new accounts provisional; unknown fields require review; no 45 writes'}
            set_meta(out, meta)
            out.commit()
        finally:
            out.close()
        destination = directory / ('close.sqlite' if command == 'close' else
                                    'preview-net-' + uuid.uuid4().hex + '.sqlite')
        publish(tmp, destination)
    return {'status': 'closed' if command == 'close' else 'previewed',
            'settlement_basis': NET_BASIS, 'campaign_id': base['campaign_id'],
            'baseline_sha256': digest, 'cutoff_utc': cutoff, 'summary': summary,
            'artifact': destination.name, 'artifact_sha256': file_hash(destination)}


def reconcile(uri, directory, source_path, canonical, command, campaign_id=None, requested_basis=None):
    base, digest = check_baseline(directory, canonical, campaign_id, requested_basis)
    basis = base['effective_settlement_basis']
    close_path = directory / 'close.sqlite'
    if close_path.exists():
        frozen = validate_artifact(close_path, CLOSE_SCHEMA)
        require(frozen['baseline_sha256'] == digest and frozen['campaign_id'] == base['campaign_id'],
                'FROZEN_CAMPAIGN_MISMATCH')
        require(frozen.get('settlement_basis', RECEIPT_BASIS) == basis, 'FROZEN_SETTLEMENT_BASIS_MISMATCH')
        return {'status': 'close_reused', 'campaign_id': base['campaign_id'],
                'settlement_basis': basis,
                'baseline_sha256': digest, 'cutoff_utc': frozen['cutoff_utc'],
                'summary': frozen['summary'], 'artifact_sha256': file_hash(close_path)}
    if basis == NET_BASIS:
        return reconcile_net(uri, directory, source_path, canonical, command, base, digest)
    with staging(directory) as tmp, readonly(uri) as src:
        src.execute('ATTACH DATABASE ? AS base', (local_uri(directory / 'baseline.sqlite'),))
        cutoff = utc()
        assert_continuity(src, base, source_path)
        out = new_local(tmp)
        try:
            out.execute('CREATE TABLE competitive_events(run_nonce TEXT,game_id INTEGER,uin INTEGER,'
                        'points INTEGER NOT NULL,PRIMARY KEY(run_nonce,game_id,uin)) WITHOUT ROWID')
            out.execute('CREATE TABLE adventure_events(run_nonce TEXT,game_id INTEGER,uin INTEGER,'
                'finalized INTEGER,voided INTEGER,awarded INTEGER,deducted_experience INTEGER,'
                'deducted_courage INTEGER,PRIMARY KEY(run_nonce,game_id,uin)) WITHOUT ROWID')
            out.execute('CREATE TABLE claims(uin INTEGER PRIMARY KEY,claim_id TEXT UNIQUE NOT NULL,'
                'competitive_earned INTEGER NOT NULL,adventure_earned INTEGER NOT NULL,'
                'competitive_x2 INTEGER NOT NULL,adventure_x2 INTEGER NOT NULL,'
                'penalty_experience INTEGER NOT NULL,penalty_courage INTEGER NOT NULL,'
                'new_uin INTEGER NOT NULL,needs_identity_review INTEGER NOT NULL)')
            totals = {}
            def player(uin):
                return totals.setdefault(uin, [0, 0, 0, 0])
            summary = dict.fromkeys(('competitive_earned', 'adventure_earned', 'competitive_x2',
                'adventure_x2', 'players_to_claim', 'new_uins', 'competitive_events',
                'adventure_final_events', 'penalty_experience', 'penalty_courage',
                'adventure_unfinished_or_voided', 'zero_reward_events', 'missing_opening_players',
                'receipt_players_missing_now'), 0)
            summary['missing_opening_players'] = src.execute('SELECT count(*) FROM base.opening_players b '
                'WHERE NOT EXISTS(SELECT 1 FROM main.local_players p WHERE p.uin=b.uin)').fetchone()[0]
            new_rows = src.execute('SELECT s.run_nonce,s.game_id,s.uin,s.payload FROM '
                'main.competitive_settlement_receipts s WHERE NOT EXISTS '
                '(SELECT 1 FROM base.competitive_keys b WHERE b.run_nonce=s.run_nonce '
                'AND b.game_id=s.game_id AND b.uin=s.uin)')
            for nonce, game, uin, payload in new_rows:
                event = key((nonce, game, uin))
                obj = json_object(payload)
                amount = integer(obj.get('Points'), 0, (1 << 32) - 1)
                out.execute('INSERT INTO competitive_events VALUES(?,?,?,?)', (*event, amount))
                summary['competitive_events'] += 1
                summary['zero_reward_events'] += amount == 0
                if amount:
                    player(uin)[0] += amount
            new_rows = src.execute('SELECT s.run_nonce,s.game_id,s.uin,s.finalized,s.voided,'
                's.awarded_experience,s.deducted_experience,s.deducted_courage FROM '
                'main.adventure_reward_ledger s WHERE NOT EXISTS '
                '(SELECT 1 FROM base.adventure_keys b WHERE b.run_nonce=s.run_nonce '
                'AND b.game_id=s.game_id AND b.uin=s.uin)')
            for nonce, game, uin, final, voided, amount, dexp, dcourage in new_rows:
                event = key((nonce, game, uin))
                final, voided = integer(final, 0, 1), integer(voided, 0, 1)
                amount = integer(amount, 0, (1 << 32) - 1)
                dexp, dcourage = integer(dexp), integer(dcourage)
                out.execute('INSERT INTO adventure_events VALUES(?,?,?,?,?,?,?,?)',
                            (*event, final, voided, amount, dexp, dcourage))
                if not final or voided:
                    summary['adventure_unfinished_or_voided'] += 1
                    continue
                summary['adventure_final_events'] += 1
                summary['zero_reward_events'] += amount == 0
                if amount or dexp or dcourage:
                    earned = player(uin)
                    earned[1] += amount
                    earned[2] += dexp
                    earned[3] += dcourage
            namespace = uuid.UUID(base['campaign_id'])
            for uin, (competitive, adventure, dexp, dcourage) in totals.items():
                missing_player = not src.execute('SELECT 1 FROM main.local_players WHERE uin=?', (uin,)).fetchone()
                summary['receipt_players_missing_now'] += bool(missing_player)
                is_new = not src.execute('SELECT 1 FROM base.opening_players WHERE uin=?', (uin,)).fetchone()
                doubled_c, doubled_a = integer(competitive * 2), integer(adventure * 2)
                integer(dexp); integer(dcourage)
                # Penalty-only participants remain in adventure_events for review;
                # they must never acquire a zero-value payment claim.
                if competitive or adventure:
                    out.execute('INSERT INTO claims VALUES(?,?,?,?,?,?,?,?,?,?)',
                        (uin, str(uuid.uuid5(namespace, str(uin))), competitive, adventure,
                         doubled_c, doubled_a, dexp, dcourage, int(is_new), int(is_new or missing_player)))
                for name, value in [('competitive_earned', competitive), ('adventure_earned', adventure),
                    ('competitive_x2', doubled_c), ('adventure_x2', doubled_a),
                    ('penalty_experience', dexp), ('penalty_courage', dcourage)]:
                    summary[name] += value
                summary['players_to_claim'] += bool(competitive or adventure)
                summary['new_uins'] += bool(is_new)
            snapshot_hash = hashlib.sha256(base['source_fingerprint'].encode())
            for table in ('competitive_events', 'adventure_events'):
                snapshot_hash.update(table.encode())
                for row in out.execute('SELECT * FROM ' + table + ' ORDER BY run_nonce,game_id,uin'):
                    snapshot_hash.update((json.dumps(row, separators=(',', ':')) + '\n').encode())
            meta = {'schema': CLOSE_SCHEMA, 'state': 'ready', 'kind': command,
                'campaign_id': base['campaign_id'], 'baseline_sha256': digest,
                'source_path': canonical, 'source_fingerprint': base['source_fingerprint'],
                'snapshot_fingerprint': snapshot_hash.hexdigest(),
                'cutoff_utc': cutoff, 'summary': summary, 'multiplier': 2,
                'settlement_basis': RECEIPT_BASIS,
                'policy': 'new receipt keys; separate positive applied XP; penalties audit-only; no 45 writes'}
            set_meta(out, meta)
            out.commit()
        finally:
            out.close()
        destination = close_path if command == 'close' else directory / ('preview-' + uuid.uuid4().hex + '.sqlite')
        publish(tmp, destination)
    return {'status': 'closed' if command == 'close' else 'previewed',
            'settlement_basis': RECEIPT_BASIS,
            'campaign_id': base['campaign_id'], 'baseline_sha256': digest,
            'cutoff_utc': cutoff, 'summary': summary, 'artifact': destination.name,
            'artifact_sha256': file_hash(destination)}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('command', choices=('baseline', 'preview', 'close'))
    parser.add_argument('--source', required=True, help='local SQLite file URI with mode=ro only')
    parser.add_argument('--dir', required=True, dest='directory')
    parser.add_argument('--include-balances', action='store_true')
    parser.add_argument('--campaign-id')
    parser.add_argument('--basis', choices=('net-growth', 'receipts'),
                        help='optional explicit policy; readiness envelope takes precedence')
    args = parser.parse_args(argv)
    try:
        if args.campaign_id:
            require(str(uuid.UUID(args.campaign_id)) == args.campaign_id, 'CAMPAIGN_ID_MUST_BE_CANONICAL_UUID')
        source_path, canonical = source_location(args.source)
        directory, campaign_id = private_dir(args.directory, source_path, canonical,
                                             args.campaign_id, args.command)
        if args.command == 'baseline':
            require(args.basis is None, 'BASIS_IS_PREVIEW_CLOSE_ONLY')
            result = baseline(args.source, directory, source_path, canonical,
                              args.include_balances, campaign_id)
        else:
            require(not args.include_balances, 'INCLUDE_BALANCES_IS_BASELINE_ONLY')
            result = reconcile(args.source, directory, source_path, canonical,
                               args.command, campaign_id, args.basis)
        print(json.dumps(result, ensure_ascii=False, separators=(',', ':')))
        return 0
    except AccountingError as exc:
        code = str(exc)
    except (OSError, sqlite3.Error, ValueError, KeyError, TypeError):
        code = 'IO_SQLITE_OR_ARTIFACT_ERROR'
    # Exception text may contain source rows or SQL literals: never echo it.
    print(json.dumps({'status': 'error', 'code': code}, separators=(',', ':')))
    return 2


if __name__ == '__main__':
    sys.exit(main())
