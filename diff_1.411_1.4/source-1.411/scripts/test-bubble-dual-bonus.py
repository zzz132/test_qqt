#!/usr/bin/env python3
"""Validate all reviewed bubble rows using an isolated retail client snapshot.

Keeps fixtures, native Python 2.3 execution and command logs under --output,
including on failure. Never writes the input client or an installed game.
"""
from __future__ import annotations

import argparse
import configparser
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

import cosmetic_equipment_registry

ROOT = Path(__file__).resolve().parents[1]
EXPECTED = {
    3992: 1, 3995: 5, 4085: 2, 4120: 2, 4167: 2, 4168: 2, 4174: 2,
    4191: 5, 4249: 5, 4259: 5, 4299: 2, 4303: 2, 4338: 5, 4357: 5,
    4358: 5, 4359: 3, 4448: 3, 4449: 3, 4481: 2, 4515: 2, 4517: 2,
    4519: 5, 4520: 5, 4521: 5, 4576: 5, 4600: 3, 4624: 3, 4652: 5,
    4655: 3, 4716: 5, 4718: 5, 13027: 5,
}


def hash_file(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def run(arguments, log):
    completed = subprocess.run([str(a) for a in arguments], cwd=ROOT, capture_output=True)
    log.write_bytes(completed.stdout + completed.stderr)
    if completed.returncode:
        raise RuntimeError(f"command failed ({completed.returncode}); see {log}")


def parse_ini(path):
    parser = configparser.ConfigParser(interpolation=None)
    parser.read_string(path.read_bytes().decode("gbk").replace("\r", "\n"))
    return {name: dict(parser[name]) for name in parser.sections()}


def literal23(value):
    if isinstance(value, bytes):
        return repr(value)[1:]
    if isinstance(value, str):
        return literal23(value.encode("gbk"))
    if isinstance(value, tuple):
        return "(" + ",".join(literal23(v) for v in value) + ",)"
    if isinstance(value, dict):
        return "{" + ",".join(literal23(k) + ":" + literal23(v) for k, v in value.items()) + "}"
    return repr(value)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client-root", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--python-dll", type=Path, required=True)
    args = parser.parse_args()
    output, original = args.output.resolve(), args.client_root.resolve()
    output.mkdir(parents=True, exist_ok=True)
    stage = output / "client"
    stage.mkdir(exist_ok=False)
    files = ["object/" + name for name in ("itemCFG.py", "itemCFG.pyc", "commodityCFG.py", "commodityCFG.pyc")]
    files += ["config/" + name for name in ("PetCfg.ini", "propdescrip.xml", "DealProp2.xml")]
    for relative in files:
        target = stage / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(original / relative, target)
    input_hashes = {name: hash_file(original / name) for name in files}
    spec = importlib.util.spec_from_file_location("registry", ROOT / "scripts/patch-python23-item-registry.py")
    registry = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(registry)
    registry.configure_xdis(ROOT / "build-assets/pytools")
    plan = registry.load_bubble_bonus_plan(registry.DEFAULT_BUBBLE_BONUS_PLAN)
    assert {item_id: row["percent"] for item_id, row in plan.items()} == EXPECTED

    commodity_command = ["go", "run", "./cmd/qqt-commodity-config", "-client-root", stage, "-out"]
    run(commodity_command + [output / "Commodity-before.ini"], output / "commodity-before.log")
    source_counts = {}
    for stem, dictionary in (("itemCFG", "itemList"), ("commodityCFG", "commodityList")):
        source, pyc = stage / "object" / (stem + ".py"), stage / "object" / (stem + ".pyc")
        _, source_before = registry.parse_python_dictionary_source(source)
        bytecode_before = registry.read_python23_data(pyc)
        header = pyc.read_bytes()[:8]
        changed, desired = registry.sync_bubble_bonus_source(source, plan, False)
        assert changed, "test requires the unpatched retail snapshot"
        assert registry.sync_bubble_bonus_pyc(pyc, dictionary, desired, False)
        _, source_after = registry.parse_python_dictionary_source(source)
        assert set(source_before) == set(source_after)
        assert {key for key in source_before if source_before[key] != source_after[key]} == set(EXPECTED)
        for item_id in EXPECTED:
            before, after = source_before[item_id], source_after[item_id]
            assert before[:2] + before[4:] == after[:2] + after[4:]
        bytecode_after = registry.read_python23_data(pyc)
        wanted = dict(bytecode_before)
        wanted[dictionary] = dict(bytecode_before[dictionary])
        wanted[dictionary].update({key: tuple(v.encode("gbk") if isinstance(v, str) else v for v in row) for key, row in desired.items()})
        assert bytecode_after == wanted
        assert pyc.read_bytes()[:8] == header
        source_counts[stem] = len(desired)
        source_hash, pyc_hash = hash_file(source), hash_file(pyc)
        assert not registry.sync_bubble_bonus_source(source, plan, False)[0]
        assert not registry.sync_bubble_bonus_pyc(pyc, dictionary, desired, False)
        registry.sync_bubble_bonus_source(source, plan, True)
        registry.sync_bubble_bonus_pyc(pyc, dictionary, desired, True)
        assert (hash_file(source), hash_file(pyc)) == (source_hash, pyc_hash)

        # A valid early assignment must not hide a later stale overwrite.
        from xdis.load import load_module
        from xdis.bytecode import Bytecode
        from xdis.op_imports import get_opcode_module
        stale = output / (stem + "-late-stale.pyc")
        shutil.copy2(pyc, stale)
        version, _, _, code, *_ = load_module(str(stale))
        opcode = get_opcode_module(version)
        store = next(i for i in Bytecode(code, opcode) if i.opname == "STORE_NAME" and i.argval == dictionary)
        old = tuple(v.encode("gbk") if isinstance(v, str) else v for v in source_before[3995])
        constants = (3995,) + old
        inserted = bytearray(registry.emit(opcode.opmap, "DUP_TOP"))
        for index in range(len(code.co_consts), len(code.co_consts) + len(constants)):
            inserted.extend(registry.emit(opcode.opmap, "LOAD_CONST", index))
        for name, arg in (("BUILD_TUPLE", len(old)), ("ROT_THREE", None), ("STORE_SUBSCR", None)):
            inserted.extend(registry.emit(opcode.opmap, name, arg))
        registry.rewrite_python23_module(stale, store.offset, inserted, constants)
        try:
            registry.sync_bubble_bonus_pyc(stale, dictionary, desired, True)
        except RuntimeError as error:
            assert "stale" in str(error)
        else:
            raise AssertionError("late stale overwrite passed check")
        assert registry.sync_bubble_bonus_pyc(stale, dictionary, desired, False)
        assert registry.read_python23_data(stale) == wanted

    # Exercise the actual build entry, including the other registry migrations.
    command = [sys.executable, ROOT / "scripts/patch-python23-item-registry.py", "--client-root", stage,
               "--xdis-root", ROOT / "build-assets/pytools"]
    run(command, output / "registry-first.log")
    patched_hashes = {name: hash_file(stage / name) for name in files}
    run(command, output / "registry-second.log")
    run(command + ["--check"], output / "registry-check.log")
    assert patched_hashes == {name: hash_file(stage / name) for name in files}, "full build pass is not byte-identical/idempotent"
    run(commodity_command + [stage / "config/Commodity.ini"], output / "commodity-after.log")
    before_ini, after_ini = parse_ini(output / "Commodity-before.ini"), parse_ini(stage / "config/Commodity.ini")
    before_products = {int(row["commodityid"]): row for row in before_ini.values() if "commodityid" in row}
    after_products = {int(row["commodityid"]): row for row in after_ini.values() if "commodityid" in row}
    for item_id, row in plan.items():
        before, after = dict(before_products[item_id]), dict(after_products[item_id])
        old_name, new_name = before.pop("commodityname"), after.pop("commodityname")
        assert old_name.startswith(row["old_name"])
        # The generator appends the unchanged duration (e.g. [180天).
        cosmetic_name, _ = cosmetic_equipment_registry.cosmetic_text(item_id)
        assert new_name == cosmetic_name + old_name[len(row["old_name"]):]
        assert before == after, f"price/duration/other shop field changed for {item_id}"

    # Execute both full pyc modules with the original embedded interpreter.
    native = "import marshal\n"
    for stem, dictionary in (("itemCFG", "itemList"), ("commodityCFG", "commodityList")):
        pyc = stage / "object" / (stem + ".pyc")
        namespace = registry.read_python23_data(pyc)
        native += "f=open(%s,'rb');f.read(8);c=marshal.load(f);f.close();n={};exec c in n\n" % literal23(str(pyc))
        native += "assert n[%s]==%s\n" % (literal23(dictionary), literal23(namespace[dictionary]))
    native += "print 'PASS: retail Python 2.3 executed both complete registries; 32 cosmetic bubbles and unrelated entries match'\n"
    native_script = output / "execute-registries-python23.py"
    # PyRun_SimpleString requires LF; Windows text newline translation is not
    # equivalent to the interpreter's file reader.
    native_script.write_bytes(native.encode("ascii"))
    powershell = Path(os.environ["WINDIR"]) / "SysWOW64/WindowsPowerShell/v1.0/powershell.exe"
    run([powershell, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ROOT / "scripts/run-python23.ps1",
         "-PythonDll", args.python_dll.resolve(), "-ScriptFile", native_script], output / "python23.log")
    assert input_hashes == {name: hash_file(original / name) for name in files}, "read-only fixture input changed"
    receipt = {"passed": True, "client": str(stage), "item_count": 32,
               "native_python23": True, "full_build_second_pass_byte_identical": True,
               "late_stale_overwrite_detected": True, "prices_and_other_properties_preserved": True,
               "input_sha256": input_hashes, "output_sha256": {name: hash_file(stage / name) for name in files}}
    (output / "verification.json").write_text(json.dumps(receipt, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({"passed": True, "items": 32, "output": str(output)}, ensure_ascii=True))


if __name__ == "__main__":
    main()
