#!/usr/bin/env python3
"""Verify missing registry rows in an isolated client, including real Python 2.3."""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess
import sys


ROOT = Path(__file__).resolve().parents[1]
REGISTRIES = (("itemCFG", "itemList"), ("commodityCFG", "commodityList"))


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def literal23(value):
    if isinstance(value, bytes):
        return repr(value)[1:]
    if isinstance(value, str):
        return literal23(value.encode("gbk"))
    if isinstance(value, tuple):
        return "(" + ",".join(literal23(field) for field in value) + (",)" if value else ")")
    if isinstance(value, list):
        return "[" + ",".join(literal23(field) for field in value) + "]"
    if isinstance(value, dict):
        return "{" + ",".join(literal23(key) + ":" + literal23(row) for key, row in value.items()) + "}"
    return repr(value)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client-root", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--python-dll", type=Path, required=True)
    args = parser.parse_args()
    original, output = args.client_root.resolve(), args.output.resolve()
    if output == original or original in output.parents or output in original.parents:
        raise RuntimeError("the output and input client must be separate trees")
    output.mkdir(parents=True, exist_ok=False)
    stage = output / "client"
    files = ["object/" + stem + suffix for stem, _ in REGISTRIES for suffix in (".py", ".pyc")]
    files += ["config/" + name for name in ("PetCfg.ini", "propdescrip.xml", "DealProp2.xml")]
    input_hashes = {name: digest(original / name) for name in files}
    for name in files:
        target = stage / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(original / name, target)
    spec = importlib.util.spec_from_file_location("registry", ROOT / "scripts/patch-python23-item-registry.py")
    registry = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(registry)
    registry.configure_xdis(ROOT / "build-assets/pytools")
    commands = []

    def run(arguments, name, expected=0):
        started = datetime.now(timezone.utc).isoformat()
        completed = subprocess.run([str(arg) for arg in arguments], cwd=ROOT, capture_output=True)
        finished = datetime.now(timezone.utc).isoformat()
        (output / (name + ".log")).write_bytes(completed.stdout + completed.stderr)
        commands.append({"arguments": [str(arg) for arg in arguments], "cwd": str(ROOT),
                         "started_utc": started, "finished_utc": finished, "exit_code": completed.returncode,
                         "expected_exit_code": expected, "log": name + ".log"})
        (output / "commands.json").write_text(json.dumps(commands, ensure_ascii=False, indent=2), encoding="utf-8")
        if completed.returncode != expected:
            raise RuntimeError(f"{name}: exit {completed.returncode}, expected {expected}")

    def reject_without_change(pyc, source, dictionary):
        before = digest(pyc)
        try:
            registry.sync_dictionary_pyc(pyc, source, dictionary, False)
        except (RuntimeError, ValueError, struct.error):
            pass
        else:
            raise AssertionError("unsupported input passed synchronization")
        assert digest(pyc) == before, "failed preparation modified the target"
        assert not list(pyc.parent.glob(".registry-sync-*")), "temporary files leaked"

    baseline = {}
    missing_counts = {}
    for stem, dictionary in REGISTRIES:
        source, pyc = stage / "object" / (stem + ".py"), output / (stem + "-helper.pyc")
        shutil.copy2(stage / "object" / (stem + ".pyc"), pyc)
        baseline[stem] = registry.read_python23_data(pyc)
        rows = registry.read_source_dictionary(source, dictionary)
        missing_counts[stem] = len(set(rows) - set(baseline[stem][dictionary]))
        assert missing_counts[stem] > 0, "requires a source-complete but bytecode-incomplete fixture"
        before = digest(pyc)
        try:
            registry.sync_dictionary_pyc(pyc, source, dictionary, True)
        except RuntimeError as error:
            assert "missing" in str(error)
        else:
            raise AssertionError("incomplete bytecode passed --check")
        assert digest(pyc) == before
        added = registry.sync_dictionary_pyc(pyc, source, dictionary, False)
        assert added == missing_counts[stem]
        actual = registry.read_python23_data(pyc)
        expected = dict(baseline[stem])
        expected[dictionary] = dict(baseline[stem][dictionary])
        expected[dictionary].update({key: tuple(field.encode("gbk") if isinstance(field, str) else field for field in row)
                                     for key, row in rows.items() if key not in expected[dictionary]})
        assert actual == expected, "compiled overrides or other globals changed"
        assert pyc.read_bytes()[:8] == (original / "object" / (stem + ".pyc")).read_bytes()[:8]
        before = digest(pyc)
        assert registry.sync_dictionary_pyc(pyc, source, dictionary, False) == 0
        assert registry.sync_dictionary_pyc(pyc, source, dictionary, True) == 0
        assert digest(pyc) == before

    # Start the build entry from untouched, incomplete bytecode. This verifies
    # the CLI wiring rather than letting the helper's repair mask a missing call.
    command = [sys.executable, ROOT / "scripts/patch-python23-item-registry.py", "--client-root", stage,
               "--xdis-root", ROOT / "build-assets/pytools"]
    run(command, "full-entry-first")
    output_hashes = {name: digest(stage / name) for name in files}
    run(command, "full-entry-second")
    run(command + ["--check"], "full-entry-check")
    assert output_hashes == {name: digest(stage / name) for name in files}, "full entry was not idempotent"
    bubble_plan = registry.load_bubble_bonus_plan(registry.DEFAULT_BUBBLE_BONUS_PLAN)
    pet_plan = registry.load_pet_card_plan(registry.DEFAULT_PET_CARD_PLAN)
    for stem, dictionary in REGISTRIES:
        source = stage / "object" / (stem + ".py")
        rows = registry.read_source_dictionary(source, dictionary)
        actual = registry.read_python23_data(source.with_suffix(".pyc"))[dictionary]
        assert set(rows) <= set(actual)
        for key in bubble_plan:
            assert actual[key] == tuple(field.encode("gbk") if isinstance(field, str) else field for field in rows[key])
        for key in pet_plan:
            if key in rows and rows[key][0] == "petcard":
                assert actual[key] == tuple(field.encode("gbk") if isinstance(field, str) else field for field in rows[key])

    def assert_full_entry(client, before):
        # Compare non-target globals and unreviewed rows to the input, not to a
        # second read of the output. Reviewed display migrations are explicit.
        reviewed = set(bubble_plan) | set(pet_plan) | {
            registry.SOLO_BOSS_ID, registry.COMPETITIVE_AI_ID,
            registry.LOVE_CARD_SEVEN_DAY_ID, *registry.VIP_STOCK_ENTRIES,
            *registry.PURPLE_STOCK_ENTRIES, *registry.PURPLE_STOCK_COMMODITIES,
            registry.PURPLE_CRYSTAL_BUNDLE_ID,
        }
        for stem, dictionary in REGISTRIES:
            source = client / "object" / (stem + ".py")
            rows = registry.read_source_dictionary(source, dictionary)
            namespace = registry.read_python23_data(source.with_suffix(".pyc"))
            assert {key: value for key, value in namespace.items() if key != dictionary} == {
                key: value for key, value in before[stem].items() if key != dictionary
            }, "full CLI changed another global"
            actual, previous = namespace[dictionary], before[stem][dictionary]
            assert set(rows) <= set(actual)
            for key, value in previous.items():
                if key not in reviewed:
                    assert actual[key] == value, "full CLI changed a compiled override"
            for key, value in rows.items():
                if key not in previous and key not in reviewed:
                    assert actual[key] == tuple(field.encode("gbk") if isinstance(field, str) else field for field in value)
            for key in set(bubble_plan) | set(pet_plan):
                if key in rows and (key in bubble_plan or rows[key][0] == "petcard"):
                    assert actual[key] == tuple(field.encode("gbk") if isinstance(field, str) else field for field in rows[key])
            for key, name, description in (
                (registry.SOLO_BOSS_ID, registry.SOLO_BOSS_NAME, registry.SOLO_BOSS_DESCRIPTION),
                (registry.COMPETITIVE_AI_ID, registry.COMPETITIVE_AI_NAME, registry.COMPETITIVE_AI_DESCRIPTION),
            ):
                wanted = (b"item", registry.SOLO_BOSS_RESOURCE_ID, name.encode("gbk"), description.encode("gbk"))
                if stem == "itemCFG":
                    wanted += (b"", 0)
                assert actual[key] == wanted
            if stem == "itemCFG":
                for key, value in {registry.LOVE_CARD_SEVEN_DAY_ID: registry.LOVE_CARD_SEVEN_DAY_ENTRY,
                                   **registry.VIP_STOCK_ENTRIES,
                                   **registry.PURPLE_STOCK_ENTRIES}.items():
                    assert actual[key] == tuple(field.encode("gbk") if isinstance(field, str) else field for field in value)
            else:
                for key, value in registry.PURPLE_STOCK_COMMODITIES.items():
                    assert actual[key] == tuple(field.encode("gbk") if isinstance(field, str) else field for field in value)
                assert actual[registry.PURPLE_CRYSTAL_BUNDLE_ID] == (
                    b"forge", registry.PURPLE_CRYSTAL_RESOURCE_ID,
                    registry.PURPLE_CRYSTAL_BUNDLE_NAME.encode("gbk"), registry.PURPLE_CRYSTAL_DESCRIPTION.encode("gbk"))

    assert_full_entry(stage, baseline)

    # Exercise check mode on stale inputs for BOTH migrations in BOTH tables.
    # Running it only after a successful repair cannot detect a hidden write.
    for stem, _dictionary in REGISTRIES:
        for label, current, legacy in (
            ("solo", registry.SOLO_BOSS_DESCRIPTION, registry.SOLO_BOSS_LEGACY_DESCRIPTIONS[0]),
            ("ai", registry.COMPETITIVE_AI_DESCRIPTION, registry.COMPETITIVE_AI_LEGACY_DESCRIPTIONS[0]),
        ):
            check_client = output / ("check-stale-" + stem + "-" + label)
            for name in files:
                target = check_client / name
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(stage / name, target)
            target = check_client / "object" / (stem + ".pyc")
            contents = target.read_bytes()
            marker = registry.marshal_value(current.encode("gbk"))
            assert marker in contents, "current description missing from check fixture"
            target.write_bytes(contents.replace(marker, registry.marshal_value(legacy.encode("gbk")), 1))
            before = {name: digest(check_client / name) for name in files}
            name = "full-entry-check-stale-" + stem + "-" + label
            run([sys.executable, ROOT / "scripts/patch-python23-item-registry.py", "--client-root", check_client,
                 "--xdis-root", ROOT / "build-assets/pytools", "--check"], name, expected=1)
            # Windows child stderr can use the local code page even when this
            # test process has -X utf8. Match the ASCII diagnostic as bytes.
            assert b"stale registry description" in (output / (name + ".log")).read_bytes()
            assert before == {name: digest(check_client / name) for name in files}, "--check wrote a client file"

    # A later binding discards a valid earlier dict. Only the effective binding counts.
    from xdis.bytecode import Bytecode
    from xdis.load import load_module
    from xdis.op_imports import get_opcode_module
    def append_final_binding(pyc, dictionary, rows):
        version, _, _, code, *_ = load_module(str(pyc))
        opcode = get_opcode_module(version)
        instructions = list(Bytecode(code, opcode))
        assert instructions[-1].opname == "RETURN_VALUE"
        assert instructions[-2].opname == "LOAD_CONST" and instructions[-2].argval is None
        inserted, constants = bytearray(registry.emit(opcode.opmap, "BUILD_MAP", 0)), []
        for key, row in sorted(rows.items()):
            start = len(code.co_consts) + len(constants)
            constants.extend((key,) + tuple(row))
            inserted.extend(registry.emit(opcode.opmap, "DUP_TOP"))
            for index in range(start, start + 1 + len(row)):
                inserted.extend(registry.emit(opcode.opmap, "LOAD_CONST", index))
            for name, argument in (("BUILD_TUPLE", len(row)), ("ROT_THREE", None), ("STORE_SUBSCR", None)):
                inserted.extend(registry.emit(opcode.opmap, name, argument))
        inserted.extend(registry.emit(opcode.opmap, "STORE_NAME", code.co_names.index(dictionary)))
        registry.rewrite_python23_module(pyc, instructions[-2].offset, bytes(inserted), tuple(constants))

    # The complete CLI must repair a later binding, including every existing
    # bubble/pet/card migration. Start from the untouched input PYC again.
    late_client = output / "late-full-client"
    for name in files:
        target = late_client / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(original / name, target)
    late_baseline = {}
    reviewed_ids = set(bubble_plan) | set(pet_plan) | {
        registry.SOLO_BOSS_ID, registry.COMPETITIVE_AI_ID, registry.LOVE_CARD_SEVEN_DAY_ID,
        *registry.VIP_STOCK_ENTRIES, *registry.PURPLE_STOCK_ENTRIES,
        *registry.PURPLE_STOCK_COMMODITIES, registry.PURPLE_CRYSTAL_BUNDLE_ID,
    }
    for stem, dictionary in REGISTRIES:
        pyc = late_client / "object" / (stem + ".pyc")
        rows = registry.read_python23_data(pyc)[dictionary]
        key = next(key for key in sorted(rows) if key not in reviewed_ids and len(rows[key]) >= 4)
        override = rows[key][:2] + (b"independent compiled override",) + rows[key][3:]
        append_final_binding(pyc, dictionary, {key: override})
        late_baseline[stem] = registry.read_python23_data(pyc)
    late_command = [sys.executable, ROOT / "scripts/patch-python23-item-registry.py", "--client-root", late_client,
                    "--xdis-root", ROOT / "build-assets/pytools"]
    run(late_command, "full-entry-late-first")
    assert_full_entry(late_client, late_baseline)
    late_hashes = {name: digest(late_client / name) for name in files}
    run(late_command, "full-entry-late-second")
    run(late_command + ["--check"], "full-entry-late-check")
    assert late_hashes == {name: digest(late_client / name) for name in files}

    late = output / "late-binding.pyc"
    shutil.copy2(stage / "object/itemCFG.pyc", late)
    version, _, _, code, *_ = load_module(str(late))
    opcode = get_opcode_module(version)
    instructions = list(Bytecode(code, opcode))
    constants = (10, "item", 99, "compiled override", "", "", 0)
    inserted = bytearray(registry.emit(opcode.opmap, "BUILD_MAP", 0))
    inserted.extend(registry.emit(opcode.opmap, "DUP_TOP"))
    for index in range(len(code.co_consts), len(code.co_consts) + len(constants)):
        inserted.extend(registry.emit(opcode.opmap, "LOAD_CONST", index))
    for name, argument in (("BUILD_TUPLE", 6), ("ROT_THREE", None), ("STORE_SUBSCR", None),
                           ("STORE_NAME", code.co_names.index("itemList"))):
        inserted.extend(registry.emit(opcode.opmap, name, argument))
    registry.rewrite_python23_module(late, instructions[-2].offset, bytes(inserted), constants)
    source = output / "literal-source.py"
    source.write_text("itemList={10:('item',1,'source','', '',0),20:('item',2,'added','', '',0)}\n", encoding="ascii")
    assert set(registry.read_python23_data(late)["itemList"]) == {10}
    assert registry.sync_dictionary_pyc(late, source, "itemList", False) == 1
    late_rows = registry.read_python23_data(late)["itemList"]
    assert set(late_rows) == {10, 20} and late_rows[10][1] == 99 and late_rows[20][1] == 2

    # The specialized migration helpers must inspect and update the final
    # binding too, even when an earlier dictionary already contained this ID.
    reviewed_row = (b"item", 99, b"reviewed override", b"", b"", 0)
    before = digest(late)
    try:
        registry.patch_dictionary_pyc(late, "itemList", 10, reviewed_row, True, overwrite=True)
    except RuntimeError:
        pass
    else:
        raise AssertionError("stale final override passed --check")
    assert digest(late) == before
    assert registry.patch_dictionary_pyc(late, "itemList", 10, reviewed_row, False, overwrite=True)
    assert registry.read_python23_data(late)["itemList"][10] == reviewed_row
    bubble_row = reviewed_row[:2] + (b"reviewed bubble", b"reviewed description") + reviewed_row[4:]
    assert registry.sync_bubble_bonus_pyc(late, "itemList", {10: bubble_row}, False)
    assert registry.read_python23_data(late)["itemList"][10] == bubble_row
    assert not registry.sync_bubble_bonus_pyc(late, "itemList", {10: bubble_row}, True)

    # Source expressions are inspected as AST only: this attempted side effect must not run.
    sentinel = output / "source-was-executed.txt"
    source.write_bytes(("open(" + repr(str(sentinel)) + ",'w').write('bad')\nitemList={30:('item',3,'safe','', '',0)}\n").encode("gbk"))
    assert registry.sync_dictionary_pyc(late, source, "itemList", False) == 1
    assert not sentinel.exists(), "source was executed"
    for invalid in ("True", "1.5", "1099511627776"):
        source.write_text("itemList={40:('item'," + invalid + ",'invalid','', '',0)}\n", encoding="ascii")
        reject_without_change(late, source, "itemList")
    # Literal key validation must happen before Python merges equal keys.
    for keys in ("True", "1.5", "-1", "2147483648", "1:('item',1,'first','','',0),True",
                 "1:('item',1,'first','','',0),1.0"):
        source.write_text("itemList={" + keys + ":('item',2,'invalid key','','',0)}\n", encoding="ascii")
        reject_without_change(late, source, "itemList")
    for index in (-1, 65536):
        try:
            registry.emit(opcode.opmap, "LOAD_CONST", index)
        except RuntimeError:
            pass
        else:
            raise AssertionError("invalid constant operand accepted")

    low_stack = output / "low-stack.pyc"
    shutil.copy2(late, low_stack)
    contents = bytearray(low_stack.read_bytes())
    struct.pack_into("<i", contents, 17, 2)
    low_stack.write_bytes(contents)
    source.write_text("itemList={40:('item',4,'stack','', '',0)}\n", encoding="ascii")
    reject_without_change(low_stack, source, "itemList")
    actual_rewriter = registry.rewrite_python23_module

    def corrupt_prepared(path, *arguments):
        previous = path.read_bytes()
        actual_rewriter(path, *arguments)
        path.write_bytes(previous)

    registry.rewrite_python23_module = corrupt_prepared
    try:
        reject_without_change(late, source, "itemList")
    finally:
        registry.rewrite_python23_module = actual_rewriter

    def corrupt_prepared_stack(path, *arguments):
        actual_rewriter(path, *arguments)
        contents = bytearray(path.read_bytes())
        struct.pack_into("<i", contents, 17, 2)
        path.write_bytes(contents)

    registry.rewrite_python23_module = corrupt_prepared_stack
    try:
        reject_without_change(late, source, "itemList")
    finally:
        registry.rewrite_python23_module = actual_rewriter

    source_original = source.read_bytes()
    changed_source = b"itemList={41:('item',5,'changed while preparing','','',0)}\n"

    def change_source_during_preparation(path, *arguments):
        actual_rewriter(path, *arguments)
        source.write_bytes(changed_source)

    registry.rewrite_python23_module = change_source_during_preparation
    try:
        reject_without_change(late, source, "itemList")
        assert source.read_bytes() == changed_source, "concurrent source edit was overwritten"
    finally:
        registry.rewrite_python23_module = actual_rewriter
        source.write_bytes(source_original)

    changed_pyc = bytearray(late.read_bytes())
    changed_pyc[4] ^= 1  # A concurrent writer changes the valid PYC timestamp.
    changed_pyc = bytes(changed_pyc)

    def change_target_during_preparation(path, *arguments):
        actual_rewriter(path, *arguments)
        late.write_bytes(changed_pyc)

    registry.rewrite_python23_module = change_target_during_preparation
    try:
        try:
            registry.sync_dictionary_pyc(late, source, "itemList", False)
        except RuntimeError as error:
            assert "changed while preparing" in str(error)
        else:
            raise AssertionError("concurrently changed PYC was replaced")
        assert late.read_bytes() == changed_pyc
        assert not list(late.parent.glob(".registry-sync-*"))
    finally:
        registry.rewrite_python23_module = actual_rewriter

    native = "import marshal\n"
    native_cases = [(client / "object" / (stem + ".pyc"), dictionary)
                    for client in (stage, late_client) for stem, dictionary in REGISTRIES] + [(late, "itemList")]
    for pyc, dictionary in native_cases:
        namespace = registry.read_python23_data(pyc)
        native += "f=open(%s,'rb');f.read(8);c=marshal.load(f);f.close();n={};exec c in n\n" % literal23(str(pyc))
        for name, value in namespace.items():
            native += "assert n[%s]==%s\n" % (literal23(name), literal23(value))
    native += "print 'PASS: complete registries and late binding executed in native Python 2.3'\n"
    native_script = output / "execute-registries-python23.py"
    native_script.write_bytes(native.encode("ascii"))
    powershell = Path(os.environ["WINDIR"]) / "SysWOW64/WindowsPowerShell/v1.0/powershell.exe"
    run([powershell, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ROOT / "scripts/run-python23.ps1",
         "-PythonDll", args.python_dll.resolve(), "-ScriptFile", native_script], "native-python23")
    assert input_hashes == {name: digest(original / name) for name in files}, "input client changed"
    result = {"passed": True, "missing_rows_added": missing_counts, "native_python23": True,
              "compiled_overrides_preserved": True, "full_entry_idempotent": True,
              "late_binding_repaired": True, "source_execution_disabled": True,
              "invalid_and_corrupt_preparation_preserved_original": True,
              "bubble_rows_checked": len(bubble_plan), "pet_card_plan_checked": len(pet_plan),
              "input_sha256": input_hashes, "output_sha256": output_hashes}
    (output / "verification.json").write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(result, ensure_ascii=True))


if __name__ == "__main__":
    main()
