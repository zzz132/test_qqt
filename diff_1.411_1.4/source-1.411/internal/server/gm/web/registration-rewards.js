"use strict";

// This editor only saves future-registration templates. It never calls /rewards.
const registrationRewardItems = new Map();
let registrationRewardSaving = false;
let registrationRewardRequest = 0;
let registrationRewardCatalogRequest = 0;
let registrationRewardCatalogPage = 1;
let registrationRewardCatalogPages = 1;
let registrationRewardCatalogMatches = [];
let registrationRewardSearchTimer = 0;

function renderRegistrationRewardItems() {
    const container = document.getElementById("registrationRewardItems");
    container.innerHTML = registrationRewardItems.size ? Array.from(registrationRewardItems.values(), item => `
        <article class="management-row"><div class="management-copy"><strong>${escapeHtml(item.name || `道具 #${item.item_id}`)}</strong><small>ID ${item.item_id}</small></div>
            <div class="quantity-control"><input type="number" min="1" max="99999" step="1" value="${item.quantity}" required data-registration-quantity="${item.item_id}" aria-label="道具 ${item.item_id} 每人数量"></div>
            <button type="button" class="btn-danger" data-registration-remove="${item.item_id}">移除</button></article>`).join("") : '<p class="empty-message">尚未添加道具，可只配置糖币。</p>';
    container.querySelectorAll("[data-registration-quantity]").forEach(input => input.addEventListener("input", () => {
        registrationRewardItems.get(Number(input.dataset.registrationQuantity)).quantity = Number(input.value);
    }));
    container.querySelectorAll("[data-registration-remove]").forEach(button => button.addEventListener("click", () => {
        registrationRewardItems.delete(Number(button.dataset.registrationRemove));
        renderRegistrationRewardItems();
    }));
}

function displayRegistrationReward(reward) {
    document.getElementById("registrationRewardEnabled").checked = Boolean(reward.enabled);
    document.getElementById("registrationRewardMoney").value = reward.money || 0;
    registrationRewardItems.clear();
    for (const item of reward.items || []) registrationRewardItems.set(item.item_id, { ...item });
    renderRegistrationRewardItems();
}

async function loadRegistrationReward() {
    if (registrationRewardSaving) return;
    const request = ++registrationRewardRequest;
    document.getElementById("registrationRewardFields").disabled = true;
    document.getElementById("registrationRewardResult").textContent = "正在读取模板…";
    try {
        const reward = await fetchAPI("/registration-reward");
        if (request !== registrationRewardRequest) return;
        displayRegistrationReward(reward);
        document.getElementById("registrationRewardFields").disabled = false;
        document.getElementById("registrationRewardResult").textContent = "模板已读取；保存不会向现有账号发放奖励。";
    } catch (error) {
        if (request === registrationRewardRequest) document.getElementById("registrationRewardResult").textContent = `读取失败：${error.message}。请重新读取后编辑。`;
    }
}

async function saveRegistrationReward(event) {
    event.preventDefault();
    if (registrationRewardSaving || document.getElementById("registrationRewardFields").disabled || !event.target.reportValidity()) return;
    const reward = {
        enabled: document.getElementById("registrationRewardEnabled").checked,
        money: Number(document.getElementById("registrationRewardMoney").value),
        items: Array.from(registrationRewardItems.values(), item => ({ item_id: item.item_id, quantity: item.quantity }))
    };
    if (!Number.isInteger(reward.money) || reward.money < 0 || reward.money > 99999999 || reward.items.length > 100 || reward.items.some(item => !Number.isInteger(item.quantity) || item.quantity < 1 || item.quantity > 99999) || (reward.enabled && !reward.money && !reward.items.length)) {
        document.getElementById("registrationRewardResult").textContent = "请填写有效奖励；启用时至少配置糖币或一种道具。";
        return;
    }
    registrationRewardSaving = true;
    ++registrationRewardRequest;
    document.getElementById("registrationRewardFields").disabled = true;
    document.getElementById("registrationRewardReload").disabled = true;
    document.getElementById("registrationRewardResult").textContent = "正在保存模板…";
    try {
        const saved = await fetchAPI("/registration-reward", { method: "PUT", body: JSON.stringify(reward) });
        displayRegistrationReward(saved);
        document.getElementById("registrationRewardResult").textContent = "模板已保存，仅影响之后提交的新注册申请；未向现有账号发放奖励。";
    } catch (error) {
        document.getElementById("registrationRewardResult").textContent = `保存失败：${error.message}。填写内容已保留，可重试。`;
    } finally {
        registrationRewardSaving = false;
        document.getElementById("registrationRewardFields").disabled = false;
        document.getElementById("registrationRewardReload").disabled = false;
    }
}

async function loadRegistrationRewardCatalog() {
    const request = ++registrationRewardCatalogRequest;
    const query = new URLSearchParams({ q: document.getElementById("registrationRewardSearch").value.trim(), offset: String((registrationRewardCatalogPage - 1) * ITEM_PAGE_SIZE), limit: String(ITEM_PAGE_SIZE) });
    try {
        const data = await fetchAPI(`/items?${query}`);
        if (request !== registrationRewardCatalogRequest || !document.getElementById("registrationRewardModal").open) return;
        registrationRewardCatalogPages = Math.max(1, Math.ceil((Number(data.total) || 0) / ITEM_PAGE_SIZE));
        if (registrationRewardCatalogPage > registrationRewardCatalogPages) {
            registrationRewardCatalogPage = registrationRewardCatalogPages;
            return loadRegistrationRewardCatalog();
        }
        registrationRewardCatalogMatches = data.items || [];
        renderRegistrationRewardCatalog();
    } catch (error) {
        if (request === registrationRewardCatalogRequest) document.getElementById("registrationRewardCatalog").textContent = `读取失败：${error.message}`;
    }
}

function renderRegistrationRewardCatalog() {
    const container = document.getElementById("registrationRewardCatalog");
    container.innerHTML = registrationRewardCatalogMatches.length ? registrationRewardCatalogMatches.map(item => `
        <article class="management-row"><div class="management-copy"><strong>${escapeHtml(item.name)}</strong><small>ID ${item.id}</small></div>
        <div class="quantity-control"><input type="number" min="1" max="99999" value="1" data-registration-pick-quantity="${item.id}" aria-label="${escapeAttribute(item.name)}数量" ${registrationRewardItems.has(item.id) ? "disabled" : ""}></div>
        <button type="button" class="btn-secondary" data-registration-add="${item.id}" ${registrationRewardItems.has(item.id) || item.id < 1 || item.id > 65535 ? "disabled" : ""}>${registrationRewardItems.has(item.id) ? "已添加" : "＋ 添加"}</button></article>`).join("") : '<p class="empty-message">没有找到道具。</p>';
    container.querySelectorAll("[data-registration-add]").forEach(button => button.addEventListener("click", () => {
        if (registrationRewardSaving) return;
        if (registrationRewardItems.size >= 100) { showToast("最多配置 100 种道具", "error"); return; }
        const item = registrationRewardCatalogMatches.find(candidate => candidate.id === Number(button.dataset.registrationAdd));
        const quantity = Number(button.closest("article").querySelector("[data-registration-pick-quantity]").value);
        if (!Number.isInteger(quantity) || quantity < 1 || quantity > 99999) { showToast("道具数量必须在 1 到 99999 之间", "error"); return; }
        registrationRewardItems.set(item.id, { item_id: item.id, name: item.name, quantity });
        renderRegistrationRewardItems();
        renderRegistrationRewardCatalog();
    }));
    renderRewardPagination("registrationRewardCatalog", registrationRewardCatalogPage, registrationRewardCatalogPages);
}

document.getElementById("registrationRewardForm").addEventListener("submit", saveRegistrationReward);
document.getElementById("registrationRewardReload").addEventListener("click", loadRegistrationReward);
document.getElementById("registrationRewardAdd").addEventListener("click", () => {
    document.getElementById("registrationRewardModal").showModal();
    loadRegistrationRewardCatalog();
});
document.getElementById("registrationRewardClose").addEventListener("click", () => document.getElementById("registrationRewardModal").close());
document.getElementById("registrationRewardModal").addEventListener("close", () => { ++registrationRewardCatalogRequest; });
document.getElementById("registrationRewardSearch").addEventListener("input", () => {
    clearTimeout(registrationRewardSearchTimer);
    ++registrationRewardCatalogRequest;
    registrationRewardSearchTimer = setTimeout(() => { registrationRewardCatalogPage = 1; loadRegistrationRewardCatalog(); }, 250);
});
document.getElementById("registrationRewardCatalogPrev").addEventListener("click", () => { if (registrationRewardCatalogPage > 1) { registrationRewardCatalogPage--; loadRegistrationRewardCatalog(); } });
document.getElementById("registrationRewardCatalogNext").addEventListener("click", () => { if (registrationRewardCatalogPage < registrationRewardCatalogPages) { registrationRewardCatalogPage++; loadRegistrationRewardCatalog(); } });
