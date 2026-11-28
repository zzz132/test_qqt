#!/usr/bin/env python3
"""Check fixed 64/128/256/512 caps and the two independent login switches.

This is a source/wiring regression. The real x86 pacing and config migration
are exercised by practice_frame_timing_test.cpp; the native API decision is
shared through qqt_practice_frame_timing::operationApiAllows().
"""
from __future__ import annotations

import argparse
import ast
import pathlib
import re

ROOT = pathlib.Path(__file__).resolve().parents[1]
UI = ROOT / "scripts" / "feature-ui" / "uiLogin.py"
TIMING = ROOT / "native" / "qqt-features-adapted" / "practice_frame_timing.h"
PAINTER = ROOT / "native" / "qqt-scale" / "login_painter.h"
GENERATOR = ROOT / "scripts" / "build-login-panel.py"

RATES = (64, 128, 256, 512)
# 59px caps at a 66px pitch, matching the painter underline at 515+index*66.
ROWS = {64: (508, 496, 59, 29), 128: (574, 496, 59, 29),
        256: (640, 496, 59, 29), 512: (706, 496, 59, 29)}
SWITCH_ROWS = {256: (598, 535, 77, 29), 0: (688, 535, 77, 29)}


def check(ok, message):
    if not ok:
        raise SystemExit("FAIL: " + message)


def class_attributes(tree, name):
    for node in tree.body:
        if isinstance(node, ast.ClassDef) and node.name == name:
            values = {}
            for item in node.body:
                if isinstance(item, ast.Assign) and len(item.targets) == 1 and isinstance(item.targets[0], ast.Name):
                    try:
                        values[item.targets[0].id] = ast.literal_eval(item.value)
                    except ValueError:
                        pass
                if isinstance(item, ast.FunctionDef) and item.name == "OnClick":
                    call = item.body[0].value if isinstance(item.body[0], ast.Expr) else None
                    if isinstance(call, ast.Call) and isinstance(call.func, ast.Name):
                        values["OnClick"] = (call.func.id, [ast.literal_eval(arg) for arg in call.args])
            return values
    raise AssertionError("missing class " + name)


def check_ui(source, tree):
    defaults = [n for n in tree.body if isinstance(n, ast.Assign) and
                any(isinstance(t, ast.Name) and t.id == "qqtLoginFPS" for t in n.targets)]
    check(len(defaults) == 1 and ast.literal_eval(defaults[0].value) == 256, "uiLogin default FPS is fixed 256")

    for old in ("QQTLoginFPS45", "QQTLoginFPS60", "QQTLoginFPS144", "QQTLoginFPS300"):
        check(("class " + old) not in source, "retired class " + old)
    for rate in RATES:
        name = "QQTLoginFPS%d" % rate
        attrs = class_attributes(tree, name)
        check(attrs.get("rect") == ROWS[rate], name + " rect")
        check(attrs.get("caption") == str(rate), name + " caption is the fixed rate")
        check(attrs.get("OnClick") == ("qqtSetLoginFPS", [rate]), name + " click")
        check(("UI_children_login.children.fps%d = %s" % (rate, name)) in source,
              name + " is mounted")
    check("跟随屏幕" not in source, "login source does not advertise follow-display")
    sunny = re.search(r"for qqtSunnyRate in \((.*?)\):", source, re.S)
    check(sunny is not None, "sunny rate tuple")
    for rate in RATES:
        check("QQTLoginFPS%d" % rate in sunny.group(1), "sunny tuple contains %d" % rate)

    # The two independent switches keep the approved class names and rects.
    operation = class_attributes(tree, "QQTLoginOperationMode")
    check(operation.get("rect") == SWITCH_ROWS[256], "千帧 switch rect")
    check(operation.get("caption") == "千帧", "千帧 caption")
    check(operation.get("OnClick") == ("qqtSetLoginOperationHz", []), "千帧 click")
    hd = class_attributes(tree, "QQTLoginHD")
    check(hd.get("rect") == SWITCH_ROWS[0], "高清 switch rect")
    check(hd.get("caption") == "高清", "高清 caption")
    check(hd.get("OnClick") == ("qqtSetLoginHD", []), "高清 click")
    for mounted in ("UI_children_login.children.operationMode = QQTLoginOperationMode",
                    "UI_children_login.children.hdMode = QQTLoginHD"):
        check(mounted in source, "mounted switch: " + mounted)
    # The retired smooth/unlimited policy surface must stay unreachable.
    for forbidden in ("QQTLoginOperationPolicy", "UI_children_login.children.operationPolicy",
                      "qqtSetLoginOperationPolicy", "qqtLoginOperationHz",
                      "qqtLoginOperationPolicy"):
        check(forbidden not in source, "retired operation surface removed: " + forbidden)
    for call in ("login_operation_mode", "login_hd_mode"):
        check(call in source, "login source calls " + call)

    # Execute the display and switch callbacks with endpoint stubs. Each write
    # must reach the documented five-argument login_controls contract.
    names = {"qqtSyncLoginChrome", "qqtSetLoginFPS", "qqtSetLoginOperationHz", "qqtSetLoginHD"}
    callbacks = [node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name in names]
    check(len(callbacks) == len(names), "login callback definitions are unique")
    calls, notes, chrome, messages = [], [], [], []

    class Native:
        mode = 0

        def login_fps(self, value=None):
            if value is None:
                return 128
            calls.append(value)
            return value

        def login_operation_mode(self, value=None):
            if value is None:
                return self.mode
            self.mode = value
            return value

    class Renderer:
        hd = 0

        def login_controls(self, *args):
            chrome.append(args)
            return 1

        def login_hd_mode(self, value=None):
            if value is None:
                return self.hd
            self.hd = value
            return value

    env = dict(qqtLoginFPS=256, qqtLoginOperationMode=0, qqtLoginHD=0,
               qqtNativeFeatures=Native(), qqtNativeRenderer=Renderer(), qqtSunnyLogin=True,
               Win_IsChecked=lambda key: False, qqtLoginNote=notes.append,
               Win_SetText=lambda path, text: None,
               Win_ShowMsgBox=lambda *args: messages.append(args))
    exec(compile(ast.Module(body=callbacks, type_ignores=[]), str(UI), "exec"), env)
    env["qqtSetLoginFPS"](1024)
    check(not calls and env["qqtLoginFPS"] == 256, "1024 is rejected as a display cap")
    for rate in RATES:
        env["qqtSetLoginFPS"](rate)
        check(calls[-1] == rate and env["qqtLoginFPS"] == rate, "%d saves the fixed rate" % rate)
        check(chrome[-1][:2] == (rate, 0) and len(chrome[-1]) == 5,
              "%d reaches the five-argument painter contract" % rate)
        check("重启" in notes[-1], "%d reports restart semantics" % rate)
        check("跟随" not in notes[-1], "%d does not claim follow-display" % rate)
    env["qqtSetLoginOperationHz"]()
    check(chrome[-1] == (512, 0, 0, 1, 0) and env["qqtLoginOperationMode"] == 1,
          "千帧 writes only its own slot")
    check(len(messages) == 1 and "重启" in messages[0][0], "千帧 shows a restart notice")
    env["qqtSetLoginHD"]()
    check(chrome[-1] == (512, 0, 0, 1, 1) and env["qqtLoginHD"] == 1,
          "高清 writes only its own slot")
    env["qqtSetLoginOperationHz"]()
    check(chrome[-1] == (512, 0, 0, 0, 1) and env["qqtLoginOperationMode"] == 0,
          "both switches toggle independently")
    check(env["qqtLoginHD"] == 1, "closing 千帧 keeps 高清 on")


def check_timing(source):
    """Strict: the 千帧 switch is a real opt-in with a closed default."""
    check("#include \"display_refresh_rate.h\"" in source,
          "display Rate type remains available for diagnostic layout")
    for field in ("bool followDisplay = false;", "qqt_display_refresh::Rate displayRate{};",
                  "int64_t displayCheckAt = 0;", "unsigned displaySource = 0;"):
        check(field in source, "diagnostic layout field retained: " + field)
    check("kFollowDisplayChoice" not in source, "no 256 follow-display sentinel")
    check("refreshDisplayRate(" not in source, "pacing never calls the display refresh query")
    check("qqt_display_refresh::query" not in source and "qqt_display_refresh::currentMonitor" not in source,
          "fixed cap has no display-refresh dependency (60/144 Hz cannot change 256)")
    check("state.followDisplay = false;" in source, "installed state explicitly disables follow")
    check("state.fps = fps;" in source and "fixed presentation targets" in source,
          "install keeps the selected fixed cap instead of following the display")
    check("return kDefaultFramesPerSecond;" in source and "kDefaultFramesPerSecond = 256" in source,
          "unknown/missing caps fall back to fixed 256")
    # The retired smooth/unlimited policy stays unreachable in every reviewed
    # revision; only the closed/open 千帧 API is selectable.
    for signature in ("migrateOperationPolicy", "configuredOperationPolicy"):
        body = re.search(r"inline unsigned %s\([^)]*\)\s*\{(.*?)\n\}" % signature, source, re.S)
        check(body is not None and "return 0u;" in body.group(1), signature + " is pinned off")
    body = re.search(r"inline unsigned migrateOperationMode\([^)]*\)\s*\{(.*?)\n\}", source, re.S)
    check(body is not None and "return configured == 1 ? 1u : 0u;" in body.group(1),
          "migrateOperationMode accepts only the explicit on value")
    body = re.search(r"inline unsigned configuredOperationMode\([^)]*\)\s*\{(.*?)\n\}", source, re.S)
    check(body is not None and 'L"local1024Enabled", 0' in body.group(1),
          "configuredOperationMode reads the opt-in key with a closed default")
    check("return value == 0 || value == 1;" in source and "operationApiAllows" in source,
          "native API allows the switch only, never a retired mode or raw Hz")
    check("highResolutionClockEnabled" in source and
          "L\"Timing\", L\"highResolutionClock\", 1" in source,
          "missing high-resolution clock selects the fixed-256 default")


def check_painter(source):
    """Strict: only the reviewed four caps and both independent switch bits."""
    check("const int rates[]={64,128,256,512};" in source,
          "painter accepts exactly 64/128/256/512")
    check("for(int index=0;index<4;++index)" in source, "painter has four options")
    check("loginControlState=2" in source, "painter defaults to index 2 (fixed 256)")
    check("(show?4:0)|(remember?8:0)|(thousand?16:0)|(hd?32:0)" in source,
          "checkbox bits plus both independent switch bits")
    check("QqtSetLoginOptions" in source, "painter exposes the five-argument option setter")
    # The selected cap is underlined at a 66px pitch; the expression may be
    # written from the raw control bits or a decoded index.
    check(re.search(r"solid\(float\((?:515\+selected\*66|508\+\(controls&3\)\*66\+8)\),521,45,3,", source)
          is not None, "painter underline uses the 66px pitch with 59px caps")
    check("if(controls&16)solid(606,560,61,3," in source and
          "if(controls&32)solid(696,560,61,3," in source,
          "each switch paints its own row underline")
    check("fps==rates[index]" in source, "painter whitelist is rate-driven")


def check_generator(source):
    check("enumerate((64, 128, 256, 512))" in source, "generator draws 64/128/256/512")
    check("x = 508 + index * 66" in source, "generator uses the 66px cap pitch")
    check("text(str(rate), x + 29.5, 503, 12, ink, center=True)" in source,
          "generator labels each fixed cap")
    check("((598, '千帧'), (688, '高清'))" in source, "generator draws both independent switches")
    check("text(label, x + 38.5, 542, 12, ink, center=True)" in source,
          "generator labels the switch row")
    check("'跟随屏幕' if rate == 256" not in source, "generator no longer paints follow-display")
    check("--fps-fixed-existing" in source and "replace_fps_fixed_label" in source,
          "existing panels can be patched to fixed 256 without HD regeneration")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-only", action="store_true",
                        help="retained for the reviewed source-only invocation; no panel artifacts are required")
    parser.add_argument("--ui-only", action="store_true",
                        help="run only the login UI/generator checks; the native painter and "
                             "pacing headers are asserted by the native task's merged tree")
    args = parser.parse_args()
    source = UI.read_text(encoding="utf-8")
    tree = ast.parse(source.replace("4294967295L", "4294967295"))
    check_ui(source, tree)
    check_generator(GENERATOR.read_text(encoding="utf-8"))
    if args.ui_only:
        print("PASS: fixed 64/128/256/512 UI/generator with two independent switches "
              "(native painter and pacing checks skipped by --ui-only)")
        return
    check_timing(TIMING.read_text(encoding="utf-8"))
    check_painter(PAINTER.read_text(encoding="utf-8"))
    print("PASS: fixed 64/128/256/512 UI/callback/painter/generator with two independent switches")


if __name__ == "__main__":
    main()
