#!/usr/bin/env python3
"""Append reviewed feature UI definitions to copies of the legacy UI modules."""
from __future__ import annotations
import argparse
import importlib.util
import pathlib
import os
import runpy
import shutil
import struct
import sys
import tempfile


def ascii_gbk_source(text):
    """Keep GBK string bytes while giving the Python 2.3 parser ASCII source."""
    return ''.join(chr(byte) if byte < 128 else '\\x%02x' % byte
                   for byte in text.encode('gbk'))


def source_text_for(source):
    source_text = source.read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem in ("uiMain", "uiShop"):
        source_text = source.with_name("pet_borders_fragment.py").read_text(encoding="utf-8") + "\n" + source_text
        source_text = source.with_name("native_icon_fragment.py").read_text(encoding="ascii") + "\n" + source_text
    if source.stem in ("uiLogin", "uiMain", "uiShop", "uiSelRoom", "uiRoom", "uiGame"):
        source_text = source.with_name("dynamic_item_registry_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii") + "\n" + source_text
    if source.stem in ("uiRoom", "uiGame"):
        appearance_text = source.with_name("appearance_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text = appearance_text + "\n" + source_text
    if source.stem in ("uiRoom", "uiSelRoom"):
        source_text += "\n" + source.with_name("chat_filter_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("bugle_faces_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem in ("uiRoom", "uiSelRoom"):
        source_text += "\n" + source.with_name("newbie_roles_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiRoom":
        load_profiles = runpy.run_path(str(source.parents[1] / "stage-role-combat-profiles.py"))["load_profiles"]
        source_text = "qqtLittleShrimpCombatProfile = %r\n" % (load_profiles()[200],) + source_text
        source_text += "\n" + source.with_name("room_signup_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("adventure_difficulty_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("room_owner_transfer_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("room_pet_state_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("blast_wave_room_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("adventure_routes_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("today_adventure_room_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("today_competitive_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiMain":
        source_text += "\n" + source.with_name("match_start_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("official_website_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("team_steps_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("boss_skill_notice_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("petrification_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("jie_prince_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("today_adventure_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("friend_tracking_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("adventure_progress_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        for name in ("adventure_tier_data.py", "adventure_tier_fragment.py"):
            source_text += "\n" + source.with_name(name).read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("spectator_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("events_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("room_coin_notice_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem in ("uiMain", "uiSelRoom", "uiRoom", "uiGame"):
        source_text += "\n" + source.with_name("adventure_icons_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiGame":
        source_text += "\n" + source.with_name("boss_skill_notice_game_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("petrification_game_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("jie_prince_game_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("activity_carrier_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        for name in ("adventure_tier_data.py", "adventure_hud_fragment.py"):
            source_text += "\n" + source.with_name(name).read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiSelRoom":
        source_text += "\n" + source.with_name("bugle_badges_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("room_preview_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiMain":
        source_text += "\n" + source.with_name("adventure_profile_icon_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem in ("uiShop", "uiMain", "uiRoom", "uiSelRoom"):
        source_text += "\n" + source.with_name("shop_gift_disabled_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiMain":
        source_text += "\n" + source.with_name("item_hotkey_preset_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        # Root siblings must be declared before the native UI builder runs.
        # Read only the retail panel class, without executing the lobby module
        # or initializing its section connection before account login.
        source_text += "\n" + source.with_name("pet_declarations_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("pet_feed_batch_dialog.py").read_text(encoding="utf-8")
    if source.stem == "uiShop":
        source_text += "\n" + source.with_name("combine_batch_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("purple_subscription_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("special_activities_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        import json
        charset = json.loads((source.parents[2] / "assets/lucky-ui/charset.json").read_text(encoding="utf-8"))
        source_text += "\nqqtLuckyCharset={" + ",".join(repr(c.encode("gbk"))[1:]+":1" for c in charset) + "}\n"
        source_text += "\n" + source.with_name("lucky_text_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("lucky_star_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("bubble_lottery_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiSelRoom":
        # uiMain creates UI before uiSelRoom mounts UI.children.selRoom.
        # Install the shared pet panel only after that declaration exists,
        # keeping callbacks in the original main module's global namespace.
        pet_source = ascii_gbk_source("\n".join(source.with_name(name).read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
                                             for name in ("room_pet_fragment.py", "pet_feed_batch_fragment.py", "pet_border_home_fragment.py")))
        source_text += "\nqqtPetMainGlobals = getattr(UI.OnInit, 'im_func', UI.OnInit).func_globals\n"
        source_text += "exec " + repr(pet_source) + " in qqtPetMainGlobals, qqtPetMainGlobals\n"
    if source.stem == "uiRoom":
        source_text += "\nimport __builtin__ as qqtPetCleanupBuiltins\n"
        source_text += "if hasattr(qqtPetCleanupBuiltins, 'qqtBindRoomPetCleanup'): qqtPetCleanupBuiltins.qqtBindRoomPetCleanup()\n"
    if source.stem in ("uiSelSect", "uiLogin"):
        source_text += "\n" + source.with_name("project_notice_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        if source.stem == "uiSelSect":
            source_text += "\nqqtInstallSectionProjectFooter(UI_children_selSect)\n"
        else:
            source_text += "\nqqtInstallLoginProjectNotice(UI_children_login)\n"
    controls = source.with_name("feature_commands_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")

    if source.stem == "uiMain":
        source_text += "\n" + source.with_name("runtime_admission_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiGame":
        source_text += "\n" + source.with_name("runtime_admission_game_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiLogin":
        source_text += "\n" + source.with_name("runtime_admission_login_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiMain":
        source_text += "\n" + source.with_name("pet_inventory_sale_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiShop":
        source_text += "\n" + source.with_name("cosmetic_inventory_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("blast_wave_shop_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("inventory_pages_fragment.py").read_text(encoding="utf-8")
    if source.stem == "uiSelRoom":
        source_text += "\n" + source.with_name("cosmetic_lobby_fragment.py").read_text(encoding="utf-8")
    if source.stem == "uiRoom":
        source_text += "\n" + source.with_name("cosmetic_room_fragment.py").read_text(encoding="utf-8")
    if source.stem == "uiMain":
        source_text += "\n" + source.with_name("long_session_monitor_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
        source_text += "\n" + source.with_name("adventure_damage_fragment.py").read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    if source.stem == "uiMain":
        source_text += "\n" + source.with_name("appearance_decorations_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("practice_journal_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("practice_position_restore_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("practice_mp4_fragment.py").read_text(encoding="utf-8")
        source_text += "\n" + source.with_name("practice_bubble_buffer_fragment.py").read_text(encoding="utf-8")
    if source.stem in ("uiRoom", "uiGame"):
        screen = "room" if source.stem == "uiRoom" else "game"
        source_text += "\nUI_children_%s.children.qqtAppearanceSettings=QQTAppearanceSettings\n" % screen
    return controls + "\n" + source_text


def payload_for(source):
    payload = ascii_gbk_source(source_text_for(source)).encode('ascii')
    if b"QQT_FEATURE_UI_V1" not in payload:
        raise RuntimeError("missing feature source marker")
    return payload


def verify(path, source):
    from xdis.load import load_module
    from xdis.bytecode import Bytecode
    from xdis.op_imports import get_opcode_module
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError("requires Python 2.3")
    instructions = list(Bytecode(code, get_opcode_module(version)))
    tail = instructions[-6:]
    if [x.opname for x in tail] != ["LOAD_CONST", "LOAD_CONST", "DUP_TOP", "EXEC_STMT", "LOAD_CONST", "RETURN_VALUE"]:
        raise RuntimeError("feature UI execution suffix is missing")
    value = tail[0].argval
    if isinstance(value, str):
        value = value.encode('latin1')
    if value != payload_for(source) or tail[1].argval is not None or tail[4].argval is not None:
        raise RuntimeError("installed feature UI does not match the reviewed source")


def patch(path, source):
    from xdis.load import load_module
    from xdis.bytecode import Bytecode
    from xdis.op_imports import get_opcode_module
    helper_path = pathlib.Path(__file__).with_name("patch-python23-item-registry.py")
    spec = importlib.util.spec_from_file_location("item_patch", helper_path)
    helper = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(helper)
    if source.stem == 'uiLogo':
        # Replace the discarded splash module completely, including its old
        # image/timer code objects. Retain the native loader's screen ID only.
        from xdis.op_imports import get_opcode_module
        payload = payload_for(source)
        op = get_opcode_module((2, 3))
        code_bytes = (helper.emit(op.opmap, 'LOAD_CONST', 0)
                      + helper.emit(op.opmap, 'LOAD_CONST', 1)
                      + helper.emit(op.opmap, 'DUP_TOP')
                      + helper.emit(op.opmap, 'EXEC_STMT')
                      + helper.emit(op.opmap, 'LOAD_CONST', 1)
                      + helper.emit(op.opmap, 'RETURN_VALUE'))
        string = helper.marshal_value
        empty_tuple = b'(' + struct.pack('<i', 0)
        rewritten = (path.read_bytes()[:8] + b'c' + struct.pack('<4i', 0, 0, 3, 0)
                     + string(code_bytes) + b'(' + struct.pack('<i', 2)
                     + string(payload) + b'N' + empty_tuple * 4
                     + string(b'uiLogo.py') + string(b'<module>')
                     + struct.pack('<i', 1) + string(b''))
        path.write_bytes(rewritten)
        verify(path, source)
        return
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError("requires Python 2.3")
    installed = [c for c in code.co_consts if isinstance(c, (str, bytes)) and "QQT_FEATURE_UI_V1" in (c.decode('latin1') if isinstance(c, bytes) else c)]
    if installed:
        if len(installed) != 1:
            raise RuntimeError("feature UI payload is ambiguous")
        old = installed[0].encode('latin1') if isinstance(installed[0], str) else installed[0]
        new = payload_for(source)
        if old != new:
            serialized = b's' + struct.pack('<i', len(old)) + old
            replacement = b's' + struct.pack('<i', len(new)) + new
            original = path.read_bytes()
            if original.count(serialized) != 1:
                raise RuntimeError("installed feature UI payload cannot be located")
            temporary = path.with_suffix(path.suffix + '.tmp')
            temporary.write_bytes(original.replace(serialized, replacement, 1))
            try:
                checked_version, _, _, checked, *_ = load_module(str(temporary))
                if checked_version != (2, 3) or new not in [c.encode('latin1') if isinstance(c, str) else c for c in checked.co_consts if isinstance(c, (str, bytes))]:
                    raise RuntimeError("updated feature UI payload failed verification")
                os.replace(temporary, path)
            finally:
                if temporary.exists():
                    temporary.unlink()
        return
    op = get_opcode_module(version)
    instructions = list(Bytecode(code, op))
    if [x.opname for x in instructions[-2:]] != ["LOAD_CONST", "RETURN_VALUE"] or instructions[-2].argval is not None:
        raise RuntimeError("unknown module return layout")
    offset = instructions[-2].offset
    if any(x.is_jump_target for x in instructions[-1:]):
        raise RuntimeError("unsupported branch into module return")
    # EXEC_STMT pops source, globals and locals; None means current namespace.
    # UI strings are GBK bytes; escaped ASCII avoids requiring a codecs package
    # in the embedded client interpreter during EXEC_STMT compilation.
    payload = payload_for(source)
    injected = (helper.emit(op.opmap, "LOAD_CONST", len(code.co_consts))
                + helper.emit(op.opmap, "LOAD_CONST", instructions[-2].arg)
                + helper.emit(op.opmap, "DUP_TOP") + helper.emit(op.opmap, "EXEC_STMT"))
    if code.co_stacksize < 3:
        raise RuntimeError("module stack is too small")
    helper.rewrite_python23_module(path, offset, injected, (payload,))
    verify(path, source)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("ui_directory", type=pathlib.Path)
    parser.add_argument("--pytools", required=True, type=pathlib.Path)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    sys.path.insert(0, str(args.pytools))
    modules = ("uiRoom", "uiMain", "uiShop", "uiGame", "uiSelRoom", "uiLogin", "uiLogo", "uiSelSect")
    if args.check:
        for module in modules:
            verify(args.ui_directory / (module + ".pyc"), pathlib.Path(__file__).parent / "feature-ui" / (module + ".py"))
            print("verified", module)
    else:
        # Prepare and validate every module before replacing any target.
        # Unknown input layouts therefore cannot leave a half-patched client.
        with tempfile.TemporaryDirectory(prefix="qqt-feature-ui-", dir=args.ui_directory) as directory:
            prepared = pathlib.Path(directory)
            originals = {}
            for module in modules:
                name = module + ".pyc"
                originals[name] = (args.ui_directory / name).read_bytes()
                shutil.copy2(args.ui_directory / name, prepared / name)
                patch(prepared / name, pathlib.Path(__file__).parent / "feature-ui" / (module + ".py"))
            replaced = []
            try:
                for module in modules:
                    name = module + ".pyc"
                    os.replace(prepared / name, args.ui_directory / name)
                    replaced.append(name)
            except OSError:
                for name in replaced:
                    (args.ui_directory / name).write_bytes(originals[name])
                raise
            for module in modules:
                print("patched", module)
