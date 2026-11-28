"use strict";
(() => {
const el = id => document.getElementById(id);
let revision = null, busy = false;
function preview() { el("preview-title").textContent = el("title").value; el("preview-body").textContent = el("body").value; }
function state(message, error = false) { el("status").textContent = message; el("status").dataset.error = String(error); }
function lock(value) { busy = value; for (const id of ["save", "reload", "enabled", "title", "body"]) el(id).disabled = value || (id === "save" && revision === null); }
async function request(options) {
 const abort = new AbortController(); const timer = setTimeout(() => abort.abort(), 15000);
 try { const response = await fetch("/gm/api/login-notice", {cache:"no-store", credentials:"same-origin", ...options, signal:abort.signal}); const data = await response.json(); if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`); return data; }
 finally { clearTimeout(timer); }
}
async function load() {
 if (busy) return; lock(true);
 try { const n = await request(); revision = n.revision; el("enabled").checked = n.enabled; el("title").value = n.title; el("body").value = n.body; preview(); state(`已读取版本 ${revision}`); }
 catch (error) { state(`读取失败：${error.message}`, true); }
 finally { lock(false); }
}
el("notice-form").addEventListener("submit", async event => {
 event.preventDefault(); if (busy || revision === null) return;
 const size = value => new TextEncoder().encode(value).length;
 if (size(el("title").value) > 512 || size(el("body").value) > 96*1024) { state("标题或正文超过字节上限，请缩短后保存。", true); return; }
 lock(true);
 try { const n = await request({method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify({expected_revision:revision, enabled:el("enabled").checked, title:el("title").value, body:el("body").value})}); revision = n.revision; state(`已发布版本 ${revision}`); }
 catch (error) { state(`保存失败：${error.message}。编辑内容已保留；重新读取会覆盖本页编辑。`, true); }
 finally { lock(false); }
});
el("reload").addEventListener("click", () => { if (revision !== null && !confirm("重新读取会替换本页尚未保存的编辑，是否继续？")) return; load(); });
for (const id of ["title", "body"]) el(id).addEventListener("input", preview);
load();
})();
