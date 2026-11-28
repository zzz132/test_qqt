#!/usr/bin/env python3
"""Verify isolated registration, old resource preservation and Python 2.3 imports."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))
import rainbow_crystal_registry

def literal23(value):
    if isinstance(value, bytes): return repr(value)[1:]
    if isinstance(value, str): return literal23(value.encode("gbk"))
    if isinstance(value, tuple): return "(" + ",".join(literal23(v) for v in value) + ",)"
    return repr(value)

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--client-root",type=Path,required=True)
    ap.add_argument("--output",type=Path,required=True)
    ap.add_argument("--reviewed-exclusions",type=Path)
    args=ap.parse_args()
    effect_spec=importlib.util.spec_from_file_location("rainbow_effect_policy",ROOT/"scripts/generate-avatarforge-effect-colors.py")
    effect_policy=importlib.util.module_from_spec(effect_spec);effect_spec.loader.exec_module(effect_policy)
    reviewed_exclusions=effect_policy.load_reviewed_exclusions(args.reviewed_exclusions)
    effect_policy.validate_reviewed_exclusions(args.client_root/"object/avatareffect/effect",reviewed_exclusions)
    expected_effects=1630 if reviewed_exclusions is not None else 1640
    original=args.client_root.resolve(); out=args.output.resolve()
    if out==original or original in out.parents or out in original.parents: raise ValueError("isolated output required")
    out.mkdir(parents=True,exist_ok=False); client=out/"client"
    names=[f"object/{stem}{ext}" for stem in ("itemCFG","commodityCFG") for ext in (".py",".pyc")]+["config/propdescrip.xml"]
    sha=lambda p:hashlib.sha256(p.read_bytes()).hexdigest()
    before={name:sha(original/name) for name in names}
    for name in names:
        (client/name).parent.mkdir(parents=True,exist_ok=True);shutil.copy2(original/name,client/name)
    for rel in ("object/avatareffect/effect","res/uiRes/icon/forge"):
        shutil.copytree(original/rel,client/rel)
    shutil.copy2(ROOT/"assets/client-config/avatarforge.ini",client/"config/avatarforge.ini")
    effects=client/"object/avatareffect/effect"
    native_effects={p.name:sha(p) for p in effects.glob("*.eff")}
    spec=importlib.util.spec_from_file_location("rainbow_registry_test",ROOT/"scripts/patch-python23-item-registry.py")
    registry=importlib.util.module_from_spec(spec);sys.modules[spec.name]=registry;spec.loader.exec_module(registry)
    registry.configure_xdis(ROOT/"build-assets/pytools")
    assert rainbow_crystal_registry.sync(registry,client)
    assert not rainbow_crystal_registry.sync(registry,client)
    assert not rainbow_crystal_registry.sync(registry,client,True)
    for stem in ("commodityCFG.py","commodityCFG.pyc"):
        assert sha(client/"object"/stem)==before["object/"+stem]
    for script in ("generate-avatarforge-effect-colors.py","generate-avatarforge-crystal-icon.py"):
        cmd=[sys.executable,str(ROOT/"scripts"/script),"--client-root",str(client)]
        if script=="generate-avatarforge-effect-colors.py" and args.reviewed_exclusions is not None:
            cmd += ["--reviewed-exclusions",str(args.reviewed_exclusions)]
        subprocess.run(cmd,check=True);subprocess.run(cmd+["--check"],check=True)
    assert all(sha(effects/name)==digest for name,digest in native_effects.items())
    assert effect_policy.validate_all(client,reviewed_exclusions)==expected_effects
    # A syntactically valid old colour resource must not masquerade as the
    # reviewed rainbow; output validation also runs after the release copy.
    rainbow_path=effects/"bomb5_rainbow.eff"
    rainbow_bytes=rainbow_path.read_bytes()
    try:
        rainbow_path.write_bytes((effects/"bomb5_blue.eff").read_bytes())
        try:
            effect_policy.validate_all(client,reviewed_exclusions)
        except ValueError as error:
            assert "stale reviewed rainbow" in str(error)
        else:
            raise AssertionError("stale rainbow accepted")
    finally:
        rainbow_path.write_bytes(rainbow_bytes)
    # Execute the real marshalled item table and every EFF literal in the shipped
    # 32-bit Python runtime; no game startup hooks or application code are run.
    native="import marshal\n"
    native+="f=open(%s,'rb');f.read(8);c=marshal.load(f);f.close();n={};exec c in n\n" % literal23(str(client/"object/itemCFG.pyc"))
    native+="assert n['itemList'][20065]==%s\n" % literal23(rainbow_crystal_registry.ENTRY)
    native+="files=[%s]\nassert len(files)==%d\n" % (",".join(literal23(str(p)) for p in sorted(effects.glob("*.eff"))),expected_effects)
    rainbow_assets=effect_policy.load_rainbow_assets()
    assert all((effects/name).read_bytes()==data for name,data in rainbow_assets.items())
    native+="rainbow_layers="+repr({name:len(effect_policy.parse_effect(data,max_layers=10)[1]) for name,data in rainbow_assets.items()})+"\n"
    native+="for p in files:\n e=eval(open(p,'r').read(),{'__builtins__':{}});assert e[0]==9 and len(e[1])<=rainbow_layers.get(p.replace(chr(92),'/').split('/')[-1],4)\n"
    native+="print 'PASS: activity crystal and %d forge effects in Python 2.3'\n" % expected_effects
    source=out/"native-python23.py";source.write_bytes(native.encode("ascii"))
    ps=Path(os.environ["WINDIR"])/"SysWOW64/WindowsPowerShell/v1.0/powershell.exe"
    subprocess.run([str(x) for x in (ps,"-NoProfile","-ExecutionPolicy","Bypass","-File",ROOT/"scripts/run-python23.ps1","-PythonDll",original/"python23.dll","-ScriptFile",source)],check=True)
    assert before=={name:sha(original/name) for name in names}
    result={"passed":True,"native_python23":True,"reviewed_rainbow_assets":len(rainbow_assets),"effects":expected_effects,"native_effects_unchanged":len(native_effects),"no_commodity_entries":True,"source_client_unchanged":True}
    if reviewed_exclusions is not None:
        result.update({"reviewed_excluded_effects":10,"retained_original_purple":30,"reviewed_exclusions_sha256":sha(args.reviewed_exclusions)})
    (out/"result.json").write_text(json.dumps(result,indent=2)+"\n")
    print(json.dumps(result))

if __name__=="__main__": main()
