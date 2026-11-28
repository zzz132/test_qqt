#!/usr/bin/env python3
"""Keep chat formatting, while leaving the editable word list on the server."""
import importlib.util
from pathlib import Path

root = Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("feature_ui_patch", root / "scripts" / "patch-python23-feature-ui.py")
patch = importlib.util.module_from_spec(spec)
spec.loader.exec_module(patch)
for module in ("uiRoom", "uiSelRoom"):
    source = patch.source_text_for(root / "scripts" / "feature-ui" / (module + ".py"))
    fragment = (root / "scripts/feature-ui/chat_filter_fragment.py").read_text(encoding="utf-8")
    assert fragment in source
    namespace = {"filterChatMsg": lambda text: text.replace("/<h>", ""), "xrange": range}
    exec(fragment, namespace)
    assert "qqtChatFilterTerms" not in namespace
    moderate = namespace["filterChatMsg"]

    def check(message, expected):
        original = message.encode("gbk").decode("latin1")
        actual = moderate(original).encode("latin1").decode("gbk")
        assert actual == expected, (module, message, actual, expected)

    check("自定义词条", "自定义词条")
    check("加VX卖号", "加VX卖号")
    check("正常聊天/<h>真开心", "正常聊天真开心")
    check("/qqt welcome-ack", "/qqt welcome-ack")
    exec(fragment, namespace)  # Both screens may share one Python namespace.
    moderate = namespace["filterChatMsg"]
    check("自定义词条", "自定义词条")

print("PASS: room/lobby formatting preserved; no baked dictionary can override live GM edits")
