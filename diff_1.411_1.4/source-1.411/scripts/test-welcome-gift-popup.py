"""Check the QQT Python callback bridge without claiming visual acceptance."""
import ast
import pathlib
import unittest


def callbacks():
    base = pathlib.Path(__file__).parent / "feature-ui"
    screen = ["login"]
    calls = []
    ns = {
        "Win_GetCurScreen": lambda: screen[0],
        "ui_msgBox": lambda *args: calls.append(("layout", args)),
        "Win_ShowMsgBox": lambda *args: calls.append(("popup", args)),
        "SectionChat": lambda *args: calls.append(("ack", args)),
        "ui_OnMsgBoxResult": lambda *args: calls.append(("original-result", args)),
        "qqtOriginalBroadcast": lambda *args: calls.append(("original-chat", args)),
        "qqtUpdatePetCodexMessage": lambda *args: calls.append(("codex", args)),
        "qqtReceiveAdventureProgress": lambda *args: 0,
        "qqtReceiveAdventureTier": lambda *args: 0,
        "qqtReceiveFriendTrack": lambda *args: 0,
        "qqtReceiveSpectator": lambda *args: 0,
        "GetLocalUin": lambda: 1_000_001,
    }
    main = base / "uiMain.py"
    tree = ast.parse(main.read_text(encoding="utf-8"), filename=str(main))
    wanted = {"qqtWelcomePrefix", "qqtWelcomePending", "qqtWelcomeShowing",
              "qqtWelcomeAcknowledged", "qqtOriginalMsgBoxResult"}
    functions = {"qqtTryShowWelcomeNotice", "qqtReceiveWelcomeNotice", "ui_OnMsgBoxResult"}
    nodes = [node for node in tree.body if (
        isinstance(node, ast.FunctionDef) and node.name in functions or
        isinstance(node, ast.Assign) and any(
            isinstance(target, ast.Name) and target.id in wanted for target in node.targets))]
    exec(compile(ast.Module(body=nodes, type_ignores=[]), str(main), "exec"), ns)
    lobby = base / "uiSelRoom.py"
    tree = ast.parse(lobby.read_text(encoding="utf-8"), filename=str(lobby))
    broadcast = next(node for node in tree.body if isinstance(node, ast.FunctionDef)
                     and node.name == "qqtPetCodexBroadcast")
    exec(compile(ast.Module(body=[broadcast], type_ignores=[]), str(lobby), "exec"), ns)
    return ns, screen, calls


class WelcomeGiftPopupTests(unittest.TestCase):
    def test_reserved_source_only_and_lobby_ready(self):
        ns, screen, calls = callbacks()
        nonce = "0123456789abcdef0123456789abcdef"
        message = "QQT_WELCOME_GIFT|" + nonce + "|新人礼包已发放，请查看背包。"
        ns["qqtPetCodexBroadcast"]("系统", 1_000_001, message)
        self.assertFalse(any(kind == "popup" for kind, _ in calls))
        self.assertIn(("original-chat", ("系统", 1_000_001, message)), calls)
        calls.clear()
        ns["qqtPetCodexBroadcast"]("系统", 0, message)
        self.assertEqual(calls, [])
        screen[0] = "selRoom"
        ns["qqtTryShowWelcomeNotice"]()
        self.assertEqual(calls, [
            ("layout", (2,)),
            ("popup", ("新人礼包已发放，请查看背包。", "欢迎礼包", 2, "UI.SysMsgbox", -11)),
        ])
        ns["qqtPetCodexBroadcast"]("系统", 0, message)
        self.assertEqual(len([c for c in calls if c[0] == "popup"]), 1)

    def test_native_confirmation_acks_once_and_retries_ack_without_second_popup(self):
        ns, screen, calls = callbacks()
        screen[0] = "selRoom"
        nonce = "abcdef0123456789abcdef0123456789"
        message = "QQT_WELCOME_GIFT|" + nonce + "|欢迎礼包已发放"
        ns["qqtPetCodexBroadcast"]("系统", 0, message)
        ns["ui_OnMsgBoxResult"](-11, 1)
        self.assertIn(("ack", (0, "/qqt welcome-ack " + nonce)), calls)
        ns["qqtPetCodexBroadcast"]("系统", 0, message)
        self.assertEqual(len([c for c in calls if c[0] == "popup"]), 1)
        self.assertEqual(len([c for c in calls if c[0] == "ack"]), 2)
        ns["ui_OnMsgBoxResult"](-4, 1)
        self.assertIn(("original-result", (-4, 1)), calls)

    def test_invalid_nonce_is_not_treated_as_gift(self):
        ns, _, calls = callbacks()
        invalid = "QQT_WELCOME_GIFT|" + "x" * 32 + "|伪造"
        ns["qqtPetCodexBroadcast"]("系统", 0, invalid)
        self.assertEqual(calls, [("original-chat", ("系统", 0, invalid))])


if __name__ == "__main__":
    unittest.main()
