"use strict";

const chatFilterFields = {
    political: "chatFilterPolitical", sexual: "chatFilterSexual",
    insults: "chatFilterInsults", advertising: "chatFilterAdvertising"
};
let chatFilterLoaded = false, chatFilterSaving = false, chatFilterRequest = 0;
let chatFilterSnapshot = null, chatFilterPage = 1;
const CHAT_FILTER_PAGE_SIZE = 25;
const chatFilterInput = () => document.getElementById("chatFilterCustom");
const chatFilterWords = () => chatFilterInput().value.split(/\r?\n/).map(word => word.trim()).filter(Boolean);

function chatFilterStatus(message, error = false) {
    const status = document.getElementById("chatFilterStatus");
    status.textContent = message;
    status.dataset.error = String(error);
}

function setChatFilterBusy(busy) {
    chatFilterInput().disabled = busy || !chatFilterLoaded;
    document.getElementById("saveChatFilter").disabled = busy || !chatFilterLoaded || !chatFilterWords().length;
    document.getElementById("saveChatFilter").textContent = chatFilterSaving ? "正在提交…" : "新增并生效";
    document.getElementById("retryChatFilter").disabled = busy;
    document.getElementById("exportChatFilter").disabled = busy || !chatFilterLoaded;
    document.querySelectorAll("[data-chat-filter-delete]").forEach(button => { button.disabled = busy || !chatFilterLoaded; });
    for (const id of Object.values(chatFilterFields)) document.getElementById(id).disabled = true;
}

async function requestChatFilter(options = {}) {
    if (typeof location !== "undefined" && location.protocol === "file:") throw new Error("当前是直接打开的 HTML 文件，未连接服务端；请通过服务端 /gm/ 地址管理词库");
    const controller = new AbortController(), timeout = setTimeout(() => controller.abort(), 15000);
    try {
        const value = await fetchAPI("/chat-filter", { ...options, cache: "no-store", signal: controller.signal });
        for (const category of [...Object.keys(chatFilterFields), "custom"]) {
            if (!Array.isArray(value?.[category]) || value[category].some(word => typeof word !== "string") || (category !== "custom" && !value[category].length)) throw new Error("服务器未返回完整固定词库，请更新并重启服务端");
        }
        if (value.storage !== "sqlite" || !Number.isSafeInteger(value.revision) || value.revision < 1 || !Array.isArray(value.entries) || value.entries.some(entry => typeof entry.word !== "string")) throw new Error("服务器尚未启用数据库词库，请更新并重启服务端");
        return value;
    } catch (error) {
        if (error.name === "AbortError") throw new Error("请求超时，请检查连接后重试；重复新增会自动去重");
        throw error;
    } finally { clearTimeout(timeout); }
}

function updateChatFilterPreview() {
    if (!chatFilterSnapshot) return;
    const seen = new Set([...chatFilterSnapshot.custom, ...Object.keys(chatFilterFields).flatMap(key => chatFilterSnapshot[key])].map(word => word.toLowerCase()));
    let added = 0, skipped = 0;
    for (const word of chatFilterWords()) {
        const key = word.toLowerCase();
        if (seen.has(key)) skipped++; else { seen.add(key); added++; }
    }
    document.getElementById("chatFilterPreview").textContent = added + " 条待新增，" + skipped + " 条重复或已在固定词库中；以服务端校验结果为准。";
}

function renderChatFilterTerms() {
    const list = document.getElementById("chatFilterList");
    list.replaceChildren();
    const query = document.getElementById("chatFilterSearch").value.trim().toLowerCase();
    const entries = (chatFilterSnapshot?.entries || []).filter(entry => entry.word.toLowerCase().includes(query));
    const pages = Math.max(1, Math.ceil(entries.length / CHAT_FILTER_PAGE_SIZE));
    chatFilterPage = Math.min(Math.max(1, chatFilterPage), pages);
    for (const entry of entries.slice((chatFilterPage - 1) * CHAT_FILTER_PAGE_SIZE, chatFilterPage * CHAT_FILTER_PAGE_SIZE)) {
        const row = document.createElement("tr");
        const actor = entry.created_by === "migration:legacy-json" ? "旧词库迁移" : entry.created_by || "—";
        for (const text of [entry.word, entry.created_at ? new Date(entry.created_at).toLocaleString("zh-CN", {hour12:false}) : "—", actor]) {
            const cell = document.createElement("td"); cell.textContent = text; row.append(cell);
        }
        const cell = document.createElement("td"), button = document.createElement("button");
        button.type = "button"; button.className = "btn-secondary"; button.textContent = "删除"; button.dataset.chatFilterDelete = entry.word;
        button.disabled = chatFilterSaving || !chatFilterLoaded; cell.append(button); row.append(cell); list.append(row);
    }
    if (!entries.length) { const row = document.createElement("tr"), cell = document.createElement("td"); cell.colSpan = 4; cell.textContent = query ? "没有匹配的自定义词条" : "暂无自定义词条"; row.append(cell); list.append(row); }
    document.getElementById("chatFilterPage").textContent = "第 " + chatFilterPage + " / " + pages + " 页 · " + entries.length + " 条";
    document.getElementById("chatFilterPrev").disabled = chatFilterPage <= 1;
    document.getElementById("chatFilterNext").disabled = chatFilterPage >= pages;
}

function renderChatFilter(dictionary) {
    chatFilterSnapshot = dictionary;
    let fixed = 0;
    for (const [key, id] of Object.entries(chatFilterFields)) { document.getElementById(id).value = dictionary[key].join("\n"); fixed += dictionary[key].length; }
    document.getElementById("chatFilterCount").textContent = "固定词库 " + fixed + " 条 · 数据库自定义词 " + dictionary.custom.length + " 条 · v" + dictionary.revision;
    renderChatFilterTerms(); updateChatFilterPreview();
}

async function loadChatFilter() {
    if (chatFilterSaving) return;
    const request = ++chatFilterRequest;
    chatFilterLoaded = false; setChatFilterBusy(true); chatFilterStatus("正在从数据库加载词库…");
    try {
        const dictionary = await requestChatFilter();
        if (request !== chatFilterRequest) return;
        chatFilterLoaded = true; renderChatFilter(dictionary);
        chatFilterStatus("数据库词库已加载。旧词显示在下方，新增内容每行一个；重新加载会保留尚未提交的输入。");
    } catch (error) {
        if (request === chatFilterRequest) chatFilterStatus("加载失败：" + error.message, true);
    } finally { if (request === chatFilterRequest) setChatFilterBusy(false); }
}

async function saveChatFilter(event) {
    event.preventDefault();
    if (!chatFilterLoaded || chatFilterSaving || !chatFilterWords().length) return;
    const terms = chatFilterWords(); chatFilterSaving = true; ++chatFilterRequest; setChatFilterBusy(true);
    chatFilterStatus("正在新增到数据库…");
    try {
        const result = await requestChatFilter({method:"POST", body:JSON.stringify({terms})});
        chatFilterInput().value = ""; renderChatFilter(result);
        chatFilterStatus("保存成功：新增 " + result.added + " 条，跳过重复 " + result.skipped + " 条；已立即生效。");
        showToast("敏感词已写入数据库，立即生效");
    } catch (error) { chatFilterStatus("新增未确认成功：" + error.message + "。输入已保留，可重试。", true); }
    finally { chatFilterSaving = false; setChatFilterBusy(false); }
}

async function removeChatFilter(word) {
    if (!chatFilterLoaded || chatFilterSaving) return;
    const revision = chatFilterSnapshot.revision;
    chatFilterSaving = true; ++chatFilterRequest; setChatFilterBusy(true);
    try {
        const result = await requestChatFilter({method:"DELETE", body:JSON.stringify({terms:[word], revision})});
        renderChatFilter(result); chatFilterStatus("已删除 " + result.removed + " 条自定义词并立即生效；新增输入保持不变。");
    } catch (error) {
        chatFilterLoaded = false;
        chatFilterStatus("删除未确认成功：" + error.message + "。请重新加载词库核对；输入已保留。", true);
    } finally { chatFilterSaving = false; setChatFilterBusy(false); }
}

function exportChatFilter() {
    if (!chatFilterLoaded || !chatFilterSnapshot) return;
    const value = {custom:chatFilterSnapshot.custom, revision:chatFilterSnapshot.revision, entries:chatFilterSnapshot.entries, exported_at:new Date().toISOString()};
    const url = URL.createObjectURL(new Blob([JSON.stringify(value, null, 2) + "\n"], {type:"application/json;charset=utf-8"}));
    const link = document.createElement("a"); link.href = url; link.download = "chat-filter-custom-v" + value.revision + ".json"; document.body.append(link); link.click(); link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000);
    chatFilterStatus("已导出数据库中的自定义词条；尚未提交的新增输入不包含在备份中。");
}

document.getElementById("chatFilterForm").addEventListener("submit", saveChatFilter);
document.getElementById("retryChatFilter").addEventListener("click", loadChatFilter);
chatFilterInput().addEventListener("input", () => { updateChatFilterPreview(); setChatFilterBusy(chatFilterSaving); });
document.getElementById("chatFilterSearch").addEventListener("input", () => { chatFilterPage = 1; renderChatFilterTerms(); });
document.getElementById("chatFilterPrev").addEventListener("click", () => { chatFilterPage--; renderChatFilterTerms(); });
document.getElementById("chatFilterNext").addEventListener("click", () => { chatFilterPage++; renderChatFilterTerms(); });
document.getElementById("exportChatFilter").addEventListener("click", exportChatFilter);
document.getElementById("chatFilterList").addEventListener("click", event => {
    const button = event.target.closest("[data-chat-filter-delete]");
    if (button) removeChatFilter(button.dataset.chatFilterDelete);
});
