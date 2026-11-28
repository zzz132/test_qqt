"""Create a standalone, explicitly offline preview of the shipped GM editor."""
import argparse
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    web = ROOT / "internal/server/gm/web"
    html = (web / "index.html").read_text(encoding="utf-8")
    start = html.index('            <section id="chatFilterTab"')
    section = html[start:html.index("</section>", start) + len("</section>")]
    section = section.replace('class="tab-content"', 'class="tab-content active"', 1)
    section = section.replace("保存后立即生效，无需重启服务端。", "正式 GM 保存后立即生效；此页仅作本地预览。")
    callbacks = (web / "chat-filter.js").read_text(encoding="utf-8")
    callbacks = callbacks.replace("服务器已立即生效", "仅更新当前预览，未写入服务器")
    callbacks = callbacks.replace("正在保存到服务器", "正在更新当前预览")
    callbacks = callbacks.replace("从服务器加载词库", "加载预览词库")
    callbacks = callbacks.replace("敏感词已写入数据库，立即生效", "仅更新当前预览词库")
    callbacks = callbacks.replace("数据库词库已加载", "预览词库已加载")
    callbacks = callbacks.replace("正在新增到数据库", "正在更新预览词库")
    callbacks = callbacks.replace("数据库中的自定义词条", "当前预览词条")
    dictionary = json.loads((ROOT / "internal/game/chatfilter/builtin.json").read_text(encoding="utf-8"))
    dictionary["custom"] = []
    dictionary.update(storage="sqlite", revision=1, entries=[])
    fixture = "const previewDictionary = " + json.dumps(dictionary, ensure_ascii=True) + ";\n" + r'''
function showToast(message) {
    document.getElementById("previewNotice").textContent = "仅本地预览：" + message.replace("敏感词已保存，立即生效", "确认成功，未修改游戏服务器词库");
}
async function fetchAPI(route, options = {}) {
    if (route !== "/chat-filter") throw new Error("预览不连接任何服务器");
    const before = previewDictionary.custom.length;
    let added = 0, removed = 0, skipped = 0;
    if (options.method === "POST" || options.method === "DELETE") {
        const input = JSON.parse(options.body);
        if (options.method === "DELETE" && input.revision !== previewDictionary.revision) throw new Error("预览词库版本已变化，请重新加载");
        const deleting = options.method === "DELETE";
        const remove = new Set(input.terms.map(word => word.toLowerCase()));
        const custom = deleting ? previewDictionary.custom.filter(word => !remove.has(word.toLowerCase())) : [...previewDictionary.custom, ...input.terms];
        const fixed = ["political", "sexual", "insults", "advertising"].flatMap(key => previewDictionary[key]);
        const seen = new Set(fixed.map(word => word.toLowerCase()));
        const normalized = [];
        for (const word of custom) {
            if ([...word].length < 1 || [...word].length > 64 || /[\r\n\0]/.test(word)) throw new Error("词条必须为 1～64 个字符，且不含换行或空字符");
            if (!seen.has(word.toLowerCase())) { seen.add(word.toLowerCase()); normalized.push(word); }
        }
        if (seen.size > 5000) throw new Error("最多允许 5000 个词条");
        previewDictionary.custom = normalized;
        added = Math.max(0, normalized.length - before);
        removed = Math.max(0, before - normalized.length);
        skipped = input.terms.length - added - removed;
        if (added + removed) previewDictionary.revision++;
        previewDictionary.entries = normalized.map(word => ({word, created_at: new Date().toISOString(), created_by: "离线预览"}));
    }
    return JSON.parse(JSON.stringify({...previewDictionary, added, removed, skipped}));
}
'''
    # The same production editor runs against an in-memory fixture. This local
    # scope supplies a preview protocol; there are no fetch/network calls.
    script = "(function(location) {\n" + fixture + callbacks + '\nloadChatFilter();\n})({protocol: "preview:"});'
    document = """<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>堂屿旧梦 · 敏感词管理离线预览</title><style>""" + (web / "app.css").read_text(encoding="utf-8") + """
.preview-banner { padding: 1rem; margin-bottom: 1.5rem; border: 1px solid var(--accent); border-radius: 8px; }
</style></head><body><div class="container"><header><h1>敏感词管理 · 离线交互预览</h1></header>
<div class="preview-banner"><strong>仅本地预览，未连接游戏服务器。</strong>
<p>可查看固定词库，试用新增、搜索、删除和导出。操作仅作用于当前页面的模拟词库，刷新后重置，不会写入游戏服务器或数据库。</p>
<p>实际管理请启动服务端，通过服务端的 /gm/ 地址进入。</p><p id="previewNotice" role="status"></p></div>
<main>""" + section + "</main></div><script>" + script + "</script></body></html>"
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(document, encoding="utf-8")
    print(args.output.resolve())


if __name__ == "__main__":
    main()
