#!/usr/bin/env python3
"""修改 QQ 堂客户端商城和大厅界面的 Python 2.3 字节码。

当前脚本负责：
1. 商城默认进入糖币支付，并把价格单位“糖块”改成“糖币”。
2. 隐藏商城的 Q 币入口、Q 币充值、成为紫钻和推荐入口。
3. 隐藏购买窗口的两组 Q 币/Q 点混合支付勾选框及提示文字。
4. 隐藏大厅顶部的“成为紫钻”按钮，并移动任务中心按钮。

The client imports uiShop.pyc directly.  The extracted uiShop.py is useful as
evidence, but changing it alone has no runtime effect.  This tool edits only
the UI_children_shop.OnInit code object's QB constant and keeps the original
pyc beside the target as a recoverable .before-sugar-default.bak file.
"""

from __future__ import annotations

import argparse
import os
import pathlib
import shutil
import sys


def configure_xdis(root: pathlib.Path) -> None:
    if not root.is_dir():
        raise RuntimeError(f"xdis directory is missing: {root}")
    sys.path.insert(0, str(root))


def code_children(code):
    for value in code.co_consts:
        if hasattr(value, "co_code"):
            yield value
            yield from code_children(value)


def patch_hidden_class(code, class_name, xdis_root):
    from xdis.op_imports import get_opcode_module

    matches = [child for child in code_children(code) if child.co_name == class_name]
    if len(matches) != 1:
        raise RuntimeError(f"expected one {class_name} class code object, found {len(matches)}")
    target = matches[0]
    names = list(target.co_names)
    constants = list(target.co_consts)
    if "visible" not in names:
        names.append("visible")
    if "enable" not in names:
        names.append("enable")
    zero_index = next((index for index, value in enumerate(constants) if value == 0), None)
    if zero_index is None:
        zero_index = len(constants)
        constants.append(0)
    opcode = get_opcode_module((2, 3)).opmap
    visible_index = names.index("visible")
    enable_index = names.index("enable")
    prefix = bytes(
        (
            opcode["LOAD_CONST"],
            zero_index & 0xFF,
            (zero_index >> 8) & 0xFF,
            opcode["STORE_NAME"],
            visible_index & 0xFF,
            (visible_index >> 8) & 0xFF,
            opcode["LOAD_CONST"],
            zero_index & 0xFF,
            (zero_index >> 8) & 0xFF,
            opcode["STORE_NAME"],
            enable_index & 0xFF,
            (enable_index >> 8) & 0xFF,
        )
    )
    if target.co_code[-14:] == prefix + target.co_code[-2:]:
        return
    target.co_names = names
    target.co_consts = constants
    target.co_code = target.co_code[:-2] + prefix + target.co_code[-2:]
    target.freeze()


def move_task_button(code, xdis_root):
    matches = [child for child in code_children(code) if child.co_name == "taskBtn"]
    if len(matches) != 1:
        raise RuntimeError(f"expected one taskBtn class code object, found {len(matches)}")
    target = matches[0]
    constants = list(target.co_consts)
    positions = [index for index, value in enumerate(constants) if value == 571]
    if len(positions) != 1:
        raise RuntimeError(f"expected taskBtn x-position constant 571, found {positions}")
    constants[positions[0]] = 447
    target.co_consts = constants
    target.freeze()


def hide_recommendation_tab(code, xdis_root):
    # 隐藏商城顶部的“推荐”入口，并禁用它，避免残留点击区域。
    patch_hidden_class(code, "adviceTab", xdis_root)


def hide_buy_mixed_payment_controls(code, xdis_root):
    """移除购买窗口中的 Q 币/Q 点混合支付控件和说明文字。"""
    # 隐藏“Q 币不足时用 Q 点补差价”和反向选项的两个勾选框。
    patch_hidden_class(code, "checkRectQB", xdis_root)
    patch_hidden_class(code, "checkRectQD", xdis_root)

    payment_texts = []
    for child in code_children(code):
        if child.co_name != "text":
            continue
        constants = list(child.co_consts)
        if any(
            isinstance(value, bytes)
            and (b"Q\xb1\xd2\xb2\xbb\xd7\xe3" in value or b"Q\xb5\xe3\xb2\xbb\xd7\xe3" in value)
            for value in constants
        ):
            payment_texts.append(child)

    if len(payment_texts) != 3:
        raise RuntimeError(
            "expected three mixed-payment labels in the purchase dialog, "
            f"found {len(payment_texts)}"
        )
    for child in payment_texts:
        # 隐藏购买窗口中对应的混合支付提示文字。
        patch_hidden_code_object(child, xdis_root)


def hide_hall_member_button(code, xdis_root):
    # 隐藏大厅顶部的“成为紫钻”按钮，并禁用它的点击区域。
    patch_hidden_class(code, "memberBtn", xdis_root)


def patch_hidden_code_object(target, xdis_root):
    from xdis.op_imports import get_opcode_module

    names = list(target.co_names)
    constants = list(target.co_consts)
    if "visible" not in names:
        names.append("visible")
    if "enable" not in names:
        names.append("enable")
    zero_index = next((index for index, value in enumerate(constants) if value == 0), None)
    if zero_index is None:
        zero_index = len(constants)
        constants.append(0)
    opcode = get_opcode_module((2, 3)).opmap
    visible_index = names.index("visible")
    enable_index = names.index("enable")
    prefix = bytes(
        (
            opcode["LOAD_CONST"],
            zero_index & 0xFF,
            (zero_index >> 8) & 0xFF,
            opcode["STORE_NAME"],
            visible_index & 0xFF,
            (visible_index >> 8) & 0xFF,
            opcode["LOAD_CONST"],
            zero_index & 0xFF,
            (zero_index >> 8) & 0xFF,
            opcode["STORE_NAME"],
            enable_index & 0xFF,
            (enable_index >> 8) & 0xFF,
        )
    )
    if target.co_code[-14:] == prefix + target.co_code[-2:]:
        return
    target.co_names = names
    target.co_consts = constants
    target.co_code = target.co_code[:-2] + prefix + target.co_code[-2:]
    target.freeze()


def move_top_tabs_left(code):
    positions = {
        "functionTab": (82, 16),
        "costumeTab": (149, 83),
        "equipTab": (216, 150),
        "petTab": (283, 217),
        "purplediamondTab": (350, 284),
    }
    for class_name, (old_x, new_x) in positions.items():
        matches = [child for child in code_children(code) if child.co_name == class_name]
        if len(matches) != 1:
            raise RuntimeError(f"expected one {class_name} class code object, found {len(matches)}")
        target = matches[0]
        constants = list(target.co_consts)
        indexes = [index for index, value in enumerate(constants) if value == old_x]
        if len(indexes) != 1:
            raise RuntimeError(f"expected one {class_name} x-position {old_x}, found {indexes}")
        constants[indexes[0]] = new_x
        target.co_consts = constants
        target.freeze()


def initialize_function_tab(code, xdis_root):
    from xdis.bytecode import Bytecode
    from xdis.op_imports import get_opcode_module

    init = find_shop_init(code)
    constants = list(init.co_consts)
    advice_indexes = [
        index for index, value in enumerate(constants)
        if str(value) == "UI.shop.adviceTab"
    ]
    if advice_indexes:
        if len(advice_indexes) != 1:
            raise RuntimeError(f"unexpected advice-tab constants: {advice_indexes}")
        constants[advice_indexes[0]] = "UI.shop.functionTab"
    opcode = get_opcode_module((2, 3))
    instructions = list(Bytecode(init, opcode))
    store = next(
        instruction for instruction in instructions
        if instruction.opname == "STORE_GLOBAL" and instruction.argval == "itemType"
    )
    previous = next(
        instruction for instruction in instructions
        if instruction.offset + (3 if instruction.arg is not None else 1) == store.offset
    )
    if previous.opname != "LOAD_CONST" or previous.argval != 1:
        raise RuntimeError("shop OnInit itemType initializer is not the expected recommendation value")
    two_indexes = [index for index, value in enumerate(constants) if value == 2]
    if not two_indexes:
        two_index = len(constants)
        constants.append(2)
    else:
        two_index = two_indexes[0]
    code_bytes = bytearray(init.co_code)
    code_bytes[previous.offset + 1] = two_index & 0xFF
    code_bytes[previous.offset + 2] = (two_index >> 8) & 0xFF
    init.co_consts = constants
    init.co_code = bytes(code_bytes)
    init.freeze()


def rename_sugar_unit(code):
    old = b" \xcc\xc7\xbf\xe9"  # 糖块
    new = b" \xcc\xc7\xb1\xd2"  # 糖币
    changed = 0
    for child in (code, *code_children(code)):
        constants = list(child.co_consts)
        replacements = sum(value == old for value in constants)
        if replacements:
            child.co_consts = [new if value == old else value for value in constants]
            child.freeze()
            changed += replacements
    if changed != 3:
        raise RuntimeError(f"expected three sugar-unit labels, changed {changed}")


def set_recommendation_tabs_visibility(code, xdis_root):
    from xdis.op_imports import get_opcode_module

    opcode = get_opcode_module((2, 3)).opmap
    for class_name, visible in (
        ("adviceTab", 0),
        ("functionTab", 1),
        ("costumeTab", 1),
        ("equipTab", 1),
        ("petTab", 1),
        ("purplediamondTab", 1),
    ):
        matches = [child for child in code_children(code) if child.co_name == class_name]
        if len(matches) != 1:
            raise RuntimeError(f"expected one {class_name} class code object, found {len(matches)}")
        class_code = matches[0]
        click = next(
            (value for value in class_code.co_consts
             if hasattr(value, "co_code") and value.co_name == "OnClick"),
            None,
        )
        if click is None:
            raise RuntimeError(f"{class_name} has no OnClick code object")
        names = list(click.co_names)
        constants = list(click.co_consts)
        for name in ("Win_ShowWidget", "Win_EnableWidget"):
            if name not in names:
                names.append(name)
        widget_indexes = []
        for widget in ("UI.shop.subTab2", "UI.shop.subTab3"):
            index = next((i for i, value in enumerate(constants) if value == widget), None)
            if index is None:
                index = len(constants)
                constants.append(widget)
            widget_indexes.append(index)
        value_index = next((i for i, value in enumerate(constants) if value == visible), None)
        if value_index is None:
            value_index = len(constants)
            constants.append(visible)
        instructions = bytearray()
        for widget_index in widget_indexes:
            for global_name, argument_index in (
                ("Win_ShowWidget", value_index),
                ("Win_EnableWidget", value_index),
            ):
                name_index = names.index(global_name)
                instructions.extend(
                    bytes((
                        opcode["LOAD_GLOBAL"], name_index & 0xFF, (name_index >> 8) & 0xFF,
                        opcode["LOAD_CONST"], widget_index & 0xFF, (widget_index >> 8) & 0xFF,
                        opcode["LOAD_CONST"], argument_index & 0xFF, (argument_index >> 8) & 0xFF,
                        opcode["CALL_FUNCTION"], 2, 0,
                        opcode["POP_TOP"],
                    )
                )
                )
        click.co_names = names
        click.co_consts = constants
        click.co_code = click.co_code[:-4] + bytes(instructions) + click.co_code[-4:]
        click.freeze()


def find_shop_init(code):
    matches = [
        child
        for child in code_children(code)
        if child.co_name == "OnInit"
        and "curMoneyType" in child.co_names
        and any("useTangBRad" in str(value) for value in child.co_consts)
        and any(str(value) in ("QB", "TangB") for value in child.co_consts)
    ]
    if len(matches) != 1:
        raise RuntimeError(
            f"expected one shop OnInit code object, found {len(matches)}"
        )
    return matches[0]


def inspect(path: pathlib.Path, xdis_root: pathlib.Path) -> tuple[bool, int, int]:
    from xdis.load import load_module

    version, _timestamp, _magic, code, *_rest = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError(f"{path} uses Python {version}, expected Python 2.3")
    init = find_shop_init(code)
    constants = list(init.co_consts)
    qb_indexes = [index for index, value in enumerate(constants) if str(value) == "QB"]
    tang_indexes = [index for index, value in enumerate(constants) if str(value) == "TangB"]
    if not qb_indexes and len(tang_indexes) == 1:
        return True, len(qb_indexes), len(tang_indexes)
    if len(qb_indexes) != 1 or tang_indexes:
        raise RuntimeError(
            f"unexpected shop OnInit constants: QB={qb_indexes}, TangB={tang_indexes}"
        )
    return False, len(qb_indexes), len(tang_indexes)


def inspect_hall(path: pathlib.Path) -> bool:
    from xdis.load import load_module

    version, _timestamp, _magic, code, *_rest = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError(f"{path} uses Python {version}, expected Python 2.3")
    matches = [child for child in code_children(code) if child.co_name == "memberBtn"]
    if len(matches) != 1:
        raise RuntimeError(
            f"expected one hall memberBtn class code object, found {len(matches)}"
        )
    return "visible" in matches[0].co_names and "enable" in matches[0].co_names


def apply_hall(path: pathlib.Path, xdis_root: pathlib.Path, *, create_backup: bool = True) -> None:
    from xdis import marsh
    from xdis.load import load_module

    version, timestamp, magic, code, *_rest = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError(f"{path} uses Python {version}, expected Python 2.3")
    # 大厅顶部“成为紫钻”按钮：隐藏并禁用整个控件。
    hide_hall_member_button(code, xdis_root)
    code.freeze()

    backup = path.with_suffix(path.suffix + ".before-shop-ui.bak")
    if create_backup and not backup.exists():
        shutil.copy2(path, backup)
    temporary = path.with_suffix(path.suffix + ".tmp")
    try:
        buffer = []
        marshaller = marsh._Marshaller(buffer.append, python_version=(2, 3))
        marshaller.dispatch = dict(marsh._Marshaller.dispatch)
        marshaller.dispatch[str] = marsh._Marshaller.dump_string
        marshaller.dump(code)

        def as_bytes(value):
            if isinstance(value, str):
                return bytes(ord(character) & 0xFF for character in value)
            return value

        payload = b"".join(as_bytes(value) for value in buffer)
        temporary.write_bytes(
            magic.to_bytes(2, "little")
            + b"\r\n"
            + timestamp.to_bytes(4, "little")
            + payload
        )
        loaded_version, *_ = load_module(str(temporary))
        if loaded_version != (2, 3):
            raise RuntimeError("rewritten uiMain.pyc failed Python 2.3 validation")
        os.replace(temporary, path)
    finally:
        if temporary.exists():
            temporary.unlink()


def apply(
    path: pathlib.Path,
    xdis_root: pathlib.Path,
    *,
    create_backup: bool = True,
) -> None:
    from xdis.load import load_module
    from xdis import marsh

    version, timestamp, magic, code, *_rest = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError(f"{path} uses Python {version}, expected Python 2.3")
    init = find_shop_init(code)
    constants = list(init.co_consts)
    qb_indexes = [index for index, value in enumerate(constants) if str(value) == "QB"]
    tang_indexes = [index for index, value in enumerate(constants) if str(value) == "TangB"]
    if not qb_indexes and len(tang_indexes) == 1:
        return
    if len(qb_indexes) != 1 or tang_indexes:
        raise RuntimeError(
            f"unexpected shop OnInit constants: QB={qb_indexes}, TangB={tang_indexes}"
        )
    constants[qb_indexes[0]] = "TangB"
    vnet_indexes = [
        index
        for index, value in enumerate(constants)
        if str(value) == "UI.shop.useVNetRad"
    ]
    if len(vnet_indexes) != 1:
        raise RuntimeError(
            "expected one local shop payment-widget constant "
            f"for hiding Q币, found {vnet_indexes}"
        )
    # The OnInit branch hides the payment option that is unavailable for the
    # current login mode. Reuse that existing call to hide Q币 locally while
    # leaving the Q币 click handler and purchase path intact.
    constants[vnet_indexes[0]] = "UI.shop.useQBRad"
    init.co_consts = constants
    # 隐藏商城里的 Q 币支付入口。
    patch_hidden_class(code, "useQBRad", xdis_root)
    # 隐藏“成为紫钻”按钮。
    patch_hidden_class(code, "joinMember", xdis_root)
    # 隐藏“Q 币充值”按钮。
    patch_hidden_class(code, "depositQB", xdis_root)
    # 把任务中心移动到原“成为紫钻”按钮的位置。
    move_task_button(code, xdis_root)
    # 把商城价格单位“糖块”改成“糖币”。
    rename_sugar_unit(code)
    hide_recommendation_tab(code, xdis_root)
    hide_buy_mixed_payment_controls(code, xdis_root)
    move_top_tabs_left(code)
    initialize_function_tab(code, xdis_root)
    init.freeze()
    code.freeze()

    backup = path.with_suffix(path.suffix + ".before-sugar-default.bak")
    if create_backup and not backup.exists():
        shutil.copy2(path, backup)
    temporary = path.with_suffix(path.suffix + ".tmp")
    try:
        # xdis 6.1's Python-3 compatibility path assumes byte iteration
        # returns one-character strings.  Python 3 returns integers, so use
        # its marshaller directly and normalize the mixed buffer types.
        buffer = []
        marshaller = marsh._Marshaller(buffer.append, python_version=(2, 3))
        # Python 3 normally marshals str as Unicode.  Python 2.3's original
        # module uses byte strings for these UI constants, so force str back
        # through the legacy string writer.
        marshaller.dispatch = dict(marsh._Marshaller.dispatch)
        marshaller.dispatch[str] = marsh._Marshaller.dump_string
        marshaller.dump(code)
        def as_bytes(value):
            if isinstance(value, str):
                # xdis represents a few legacy byte strings as a Python-3
                # string containing code points above U+00FF.  Their low
                # bytes are the original Python-2 string bytes.
                return bytes(ord(character) & 0xFF for character in value)
            return value

        payload = b"".join(as_bytes(value) for value in buffer)
        temporary.write_bytes(
            magic.to_bytes(2, "little")
            + b"\r\n"
            + timestamp.to_bytes(4, "little")
            + payload
        )
        # Load it again before replacing the live file.
        loaded_version, *_ = load_module(str(temporary))
        if loaded_version != (2, 3):
            raise RuntimeError("rewritten uiShop.pyc failed Python 2.3 validation")
        os.replace(temporary, path)
    finally:
        if temporary.exists():
            temporary.unlink()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--pyc", required=True, type=pathlib.Path)
    parser.add_argument("--xdis-root", type=pathlib.Path, default=pathlib.Path("build-assets/pytools"))
    parser.add_argument("--main-pyc", type=pathlib.Path)
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--no-backup", action="store_true")
    args = parser.parse_args()
    path = args.pyc.resolve()
    configure_xdis(args.xdis_root.resolve())
    already, _qb, _tang = inspect(path, args.xdis_root)
    if args.check:
        shop_ok = already
        hall_ok = True
        if args.main_pyc:
            hall_ok = inspect_hall(args.main_pyc.resolve())
        print("sugar default: already patched" if shop_ok else "sugar default: not patched")
        if args.main_pyc:
            print("hall member button: already hidden" if hall_ok else "hall member button: visible")
        return 0 if shop_ok and hall_ok else 1
    apply(path, args.xdis_root, create_backup=not args.no_backup)
    print(f"patched shop default payment mode: {path}")
    if not args.no_backup:
        print(f"backup: {path}.before-sugar-default.bak")
    if args.main_pyc:
        main_path = args.main_pyc.resolve()
        apply_hall(main_path, args.xdis_root, create_backup=not args.no_backup)
        print(f"patched hall member button: {main_path}")
        if not args.no_backup:
            print(f"backup: {main_path}.before-shop-ui.bak")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
