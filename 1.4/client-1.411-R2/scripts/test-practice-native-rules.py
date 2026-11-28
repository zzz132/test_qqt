"""Check the free-practice rule against the installed native map headers."""
import ast
import os
import pathlib
import unittest


SOURCE = pathlib.Path(__file__).parent / "feature-ui" / "uiMain.py"
CLIENT_MAPS = pathlib.Path(os.environ.get("QQT_TEST_CLIENT_ROOT", str(
    pathlib.Path(__file__).resolve().parent.parent / "client" / "original"))) / "map"


def callbacks():
    tree = ast.parse(SOURCE.read_text(encoding="utf-8"))
    names = {"qqtPracticeNativeRule", "qqtEnterPractice", "qqtPracticeChooseRole"}
    selected = [node for node in tree.body if
                (isinstance(node, ast.FunctionDef) and node.name in names) or
                (isinstance(node, ast.Assign) and any(isinstance(target, ast.Name)
                 and target.id in {"qqtPracticeRoleIndex", "qqtPracticeRoles"}
                 for target in node.targets))]
    namespace = {}
    exec(compile(ast.Module(body=selected, type_ignores=[]), str(SOURCE), "exec"), namespace)
    return namespace


class PracticeNativeRuleTests(unittest.TestCase):
    def test_client_map_headers_choose_special_controllers(self):
        namespace = callbacks()
        original_open = open
        namespace["open"] = lambda name, mode: original_open(CLIENT_MAPS / pathlib.Path(name).name, mode)
        for name, expected in (("water01_4.map", 1), ("bun01_8.map", 3),
                               ("tank01_8.map", 13)):
            row = [0] * 13
            row[6] = name
            self.assertEqual(namespace["qqtPracticeNativeRule"](row), expected)
        row[6] = "../tank01_8.map"
        self.assertEqual(namespace["qqtPracticeNativeRule"](row), 0)

    def test_practice_entry_passes_map_rule_to_native_module(self):
        namespace = callbacks()
        calls = []
        class Native:
            def practice_character(self, role):
                calls.append(("character", role))
                return 1
            def practice_setup(self, *args):
                calls.append(args)
                return 1
        row = [0] * 13
        row[0], row[6] = 1701, "tank01_8.map"
        namespace.update({
            "qqtPracticeSelected": 0, "qqtPracticeMaps": [row],
            "qqtPracticeStages": [], "qqtPracticeStage": 0,
            "qqtPracticeCategory": 0, "qqtPracticeLevel": 20,
            "qqtNativeFeatures": Native(), "qqtPracticeNativeRule": lambda _: 13,
            "qqtPracticeObjectiveCells": lambda _: (1, 2, 3, 4),
            "Win_SetText": lambda *args: calls.append(("text", args)),
            "Win_ShowWidget": lambda *args: calls.append(("show", args)),
            "DisableEnterRoom": lambda: None, "sc_beginFreePractice": lambda: None,
        })
        namespace["qqtEnterPractice"]()
        self.assertIn((1701, 0, 20, 13, 2, 1, 2, 3, 4), calls)
        self.assertIn(("character", 1), calls)

    def test_invalid_map_stays_in_picker(self):
        namespace = callbacks()
        calls = []
        row = [0] * 13
        row[0], row[6] = 801, "missing.map"
        namespace.update({
            "qqtPracticeSelected": 0, "qqtPracticeMaps": [row],
            "qqtPracticeStages": [], "qqtPracticeCategory": 0,
            "qqtPracticeNativeRule": lambda _: 0,
            "Win_SetText": lambda *args: calls.append(args),
        })
        namespace["qqtEnterPractice"]()
        self.assertEqual(len(calls), 1)
        self.assertIn("地图规则", calls[0][1])

    def test_failed_recipe_and_missing_setup_stay_in_picker(self):
        class FailedRecipe:
            def practice_character(self, role):
                return 1
            def practice_setup(self, *args):
                return 0
        class OldModule:
            def practice_map(self, *args):
                raise AssertionError("must not fall back to old practice setup")
        for native in (FailedRecipe(), OldModule()):
            namespace = callbacks()
            calls = []
            row = [0] * 13
            row[0] = 1201
            namespace.update({
                "qqtPracticeSelected": 0, "qqtPracticeMaps": [row],
                "qqtPracticeStages": [], "qqtPracticeCategory": 0,
                "qqtPracticeLevel": 20, "qqtNativeFeatures": native,
                "qqtPracticeNativeRule": lambda _: 6,
                "qqtPracticeObjectiveCells": lambda _: (1, 2, 3, 4),
                "Win_SetText": lambda *args: calls.append(args),
                "sc_beginFreePractice": lambda: self.fail("must stay in picker"),
            })
            namespace["qqtEnterPractice"]()
            self.assertEqual(len(calls), 1)
            self.assertTrue("练习规则准备失败" in calls[0][1] or "模块不可用" in calls[0][1])

    def test_role_selector_wraps_and_passes_choice_before_entering(self):
        namespace = callbacks()
        calls = []
        namespace.update({"Win_SetImg": lambda *args: calls.append(args),
                          "Win_SetText": lambda *args: calls.append(args),
                          "Win_SetDrawWinRect": lambda *args: calls.append(args)})
        namespace["qqtPracticeChooseRole"](-1)
        self.assertEqual(namespace["qqtPracticeRoleIndex"], 17)
        self.assertIn("girl", str(calls))
        namespace["qqtPracticeChooseRole"](1)
        self.assertEqual(namespace["qqtPracticeRoleIndex"], 0)
        self.assertEqual(len(set(role for role, _ in namespace["qqtPracticeRoles"])), 18)

    def test_rejected_role_does_not_start_practice(self):
        namespace = callbacks()
        calls = []
        class Native:
            def practice_character(self, role):
                calls.append(role)
                return 0
            def practice_setup(self, *args):
                self.fail("rejected character must not change rules")
        row = [0] * 13
        row[0] = 1201
        namespace.update({"qqtPracticeSelected": 0, "qqtPracticeMaps": [row],
            "qqtPracticeStages": [], "qqtPracticeCategory": 0,
            "qqtPracticeNativeRule": lambda _: 6, "qqtNativeFeatures": Native(),
            "qqtPracticeObjectiveCells": lambda _: (1, 2, 3, 4),
            "qqtPracticeRoleIndex": 17, "Win_SetText": lambda *args: calls.append(args),
            "sc_beginFreePractice": lambda: self.fail("rejected role must stay in picker")})
        namespace["qqtEnterPractice"]()
        self.assertEqual(calls[0], 22)
        self.assertIn("角色准备失败", calls[1][1])


if __name__ == "__main__":
    unittest.main()
