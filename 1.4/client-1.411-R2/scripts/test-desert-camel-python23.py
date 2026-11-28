"""Verify staged pet-card bytecode and codex callbacks in retail Python 2.3.

The DLL only hosts the interpreter. No game, network or player database runs.
"""
import argparse
import ast
import importlib.util
import os
from pathlib import Path
import subprocess


def literal(value):
    return repr(value.encode("gbk"))[1:]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client-root", type=Path, required=True)
    parser.add_argument("--python-dll", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    source = root / "scripts/feature-ui/uiMain.py"
    spec = importlib.util.spec_from_file_location("feature_patch", root / "scripts/patch-python23-feature-ui.py")
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    tree = ast.parse(source.read_text(encoding="utf-8"))
    wanted = {"qqtPetCodexCards", "qqtPetCodexPercent"}
    selected = []
    for node in tree.body:
        if isinstance(node, ast.FunctionDef) and node.name in wanted:
            selected.append(ast.get_source_segment(source.read_text(encoding="utf-8"), node))
        elif isinstance(node, ast.Assign) and any(isinstance(target, ast.Name) and target.id in wanted for target in node.targets):
            selected.append(ast.get_source_segment(source.read_text(encoding="utf-8"), node))
    callbacks = "\n\n".join(selected).encode("gbk")
    escaped = "".join(chr(value) if value < 128 else "\\x%02x" % value for value in callbacks)
    script = "import marshal\n"
    script += "f=open(%s,'rb');f.read(8);registry=marshal.load(f);f.close()\n" % literal(str(args.client_root.resolve() / "object/itemCFG.pyc"))
    script += "items={}\nexec registry in items,items\n"
    script += "card=items['itemList'][28080]\nassert card[0]=='petcard' and card[1]==28080\n"
    script += "assert card[2]==%s\n" % literal("沙漠乔驼")
    script += "assert card[3]==%s\n" % literal("来自大漠商队的小伙伴，循着驼铃陪你远行。具有天赋：积分之光10%，糖币之光10%，糖币闪耀10%。")
    script += "assert items['itemList'][28079][3]==%s\n" % literal("诞生于地底烈焰的小龙，愿用炽热双翼守护伙伴。具有天赋：糖币闪耀10%，勇气之光10%，勇气闪耀10%。")
    script += "f=open(%s,'rb');f.read(8);registry=marshal.load(f);f.close()\n" % literal(str(args.client_root.resolve() / "object/commodityCFG.pyc"))
    script += "wares={}\nexec registry in wares,wares\nassert 28080 not in wares['commodityList']\n"
    script += "compile(%r,'reviewed-uiMain','exec')\n" % patch.payload_for(source).decode("ascii")
    script += "import time as qqtPetCodexTime\nWin_Timer=lambda *args:None\nSetWisperPlayer=lambda *args:None\ncalls=[]\nWin_SetText=lambda *args:calls.append(args)\nWin_ShowWidget=lambda *args:None\nWin_SetImg=lambda *args:None\nWin_GetCurScreen=lambda:'selRoom'\nui_setCapture=lambda *args:None\nSectionChat=lambda *args:None\nRoomChat=lambda *args:None\n"
    script += "exec %r\n" % escaped
    script += "assert len(qqtPetCodexCards)==65 and qqtPetCodexCards[10][0]==28080\n"
    script += "assert qqtPetCodexCards[10][2:4]==('S',500)\n"
    script += "assert qqtPetCodexCards[10][4]==(%s,%s)\n" % (literal('勇气'),literal('材料'))
    script += "assert qqtPetCodexPercent(500)=='5%' and qqtPetCodexPercent(250)=='2.5%'\n"
    script += "print 'PASS: Python 2.3 camel card, talents, Boss-only stock and fixed codex catalog; dialog exercised by test-pet-codex-python23.py'\n"
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode("ascii"))
    powershell = Path(os.environ["WINDIR"]) / "SysWOW64/WindowsPowerShell/v1.0/powershell.exe"
    subprocess.run([str(powershell), "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", str(root / "scripts/run-python23.ps1"),
                    "-PythonDll", str(args.python_dll.resolve()), "-ScriptFile", str(args.output.resolve())], check=True)


if __name__ == "__main__":
    main()
